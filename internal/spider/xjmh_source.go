package spider

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"strings"
	"sync"
	"time"

	"maccms_spider/internal/novelcontent"
	"maccms_spider/internal/storage"
)

func (s *Service) collectType(ctx context.Context, typ string) error {
	// 当前只接入漫画和小说，其它类型先显式拒绝。
	if typ == "comic" || typ == "novel" {
		return s.collectV220Books(ctx, typ)
	}
	return fmt.Errorf("unsupported collect type: %s", typ)
}

func (s *Service) collectTypeIncremental(ctx context.Context, typ string) error {
	if typ == "comic" || typ == "novel" {
		return s.collectV220BooksIncremental(ctx, typ)
	}
	return fmt.Errorf("unsupported collect type: %s", typ)
}

// CollectOne 采集整本书或指定章节。
// chapterID 为空时刷新该书的全部章节。
func (s *Service) CollectOne(ctx context.Context, typ, bookID, chapterID string) error {
	fmt.Printf("[采集] 单本采集登录开始：type=%s book_id=%s chapter_id=%s\n", typ, bookID, chapterID)
	if err := s.ensureLogin(ctx); err != nil {
		return err
	}
	if typ == dramaType {
		if bookID == "" {
			return fmt.Errorf("book_id is required")
		}
		return s.collectXJMHDramaOne(ctx, bookID)
	}
	if typ != "comic" && typ != "novel" {
		return fmt.Errorf("unsupported collect type: %s", typ)
	}
	if bookID == "" {
		return fmt.Errorf("book_id is required")
	}
	return s.collectV220Chapters(ctx, typ, bookID, chapterID)
}

func (s *Service) collectV220Books(ctx context.Context, typ string) error {
	printCollectLog("作品采集开始：type=%s", typ)
	page := 1
	count := 0
	for {
		list, done, err := s.fetchV220BookListPage(ctx, typ, page, false)
		if err != nil {
			return err
		}
		count += s.processV220BookListPage(ctx, typ, list, false)
		if done {
			break
		}
		page++
	}
	printCollectLog("作品采集完成：type=%s count=%d", typ, count)
	return nil
}

func (s *Service) collectV220BooksIncremental(ctx context.Context, typ string) error {
	printCollectLog("增量作品采集开始：type=%s", typ)
	page := 1
	count := 0
	for {
		list, done, err := s.fetchV220BookListPage(ctx, typ, page, true)
		if err != nil {
			if ctxErr := ctx.Err(); ctxErr != nil {
				return ctxErr
			}
			break
		}
		count += s.processV220BookListPage(ctx, typ, list, true)
		if done {
			break
		}
		page++
	}
	printCollectLog("增量作品采集完成：type=%s count=%d", typ, count)
	return nil
}

func (s *Service) saveV220Book(ctx context.Context, typ string, item v220ListItem) error {
	// 列表结构相同，但漫画和小说入库字段略有差异。
	if typ == "novel" {
		return s.saveV220Novel(ctx, item)
	}
	return s.saveV220Comic(ctx, item)
}

func (s *Service) collectV220Chapters(ctx context.Context, typ, bookID, chapterID string) error {
	return s.collectV220ChaptersWithMode(ctx, typ, bookID, chapterID, false)
}

func (s *Service) collectV220MissingChapters(ctx context.Context, typ, bookID string) error {
	return s.collectV220ChaptersWithMode(ctx, typ, bookID, "", true)
}

// localComicChapterRefreshNeeded 判断增量模式下漫画章节是否需要（重新）采集：
// 章节不存在 → 需要；已存但内容为空或图片是旧的截断分页 → 需要；已存且完整 → 跳过。
func (s *Service) localComicChapterRefreshNeeded(ctx context.Context, typ, id string) (bool, error) {
	var sourceContent sql.NullString
	err := s.db.QueryRowContext(ctx,
		`SELECT source_content FROM xjmh_chapter WHERE type = ? AND id = ?`, typ, id).
		Scan(&sourceContent)
	if errors.Is(err, sql.ErrNoRows) {
		return true, nil
	}
	if err != nil {
		return false, err
	}
	if !sourceContent.Valid || strings.TrimSpace(sourceContent.String) == "" {
		return true, nil
	}
	return !v220ComicSourceContentComplete(sourceContent.String), nil
}

// RecollectComics 重新采集所有漫画书的全部章节，用整页合并逻辑覆盖历史截断数据。
// 它绕过增量模式对“已完结作品”和“已存章节”的跳过，是修复历史缺图的一次性回填入口。
func (s *Service) RecollectComics(ctx context.Context) error {
	fmt.Println("[采集] 漫画整书回填登录开始")
	if err := s.ensureLogin(ctx); err != nil {
		return err
	}
	ids, err := s.listComicBookIDs(ctx)
	if err != nil {
		return err
	}
	printCollectLog("漫画整书回填开始：books=%d", len(ids))
	var done, failed int
	for _, bookID := range ids {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return ctxErr
		}
		if err := s.collectV220Chapters(ctx, "comic", bookID, ""); err != nil {
			failed++
			printCollectError("漫画整书回填失败：book_id=%s err=%v", bookID, err)
			continue
		}
		done++
		printCollectLog("漫画整书回填完成：book_id=%s progress=%d/%d", bookID, done+failed, len(ids))
	}
	printCollectLog("漫画整书回填结束：success=%d failed=%d total=%d", done, failed, len(ids))
	return nil
}

// RecollectNovels 补采所有存在「正文为空」章节的小说（历史正文下载失败，如旧 CDN 域名失效；源站未下发正文的付费章节不计）。
// 只重采缺正文的章节，已有正文的章节跳过；绕过增量模式对已完结作品的跳过。
func (s *Service) RecollectNovels(ctx context.Context) error {
	fmt.Println("[采集] 小说正文补采登录开始")
	if err := s.ensureLogin(ctx); err != nil {
		return err
	}
	ids, err := s.listNovelBookIDsMissingContent(ctx)
	if err != nil {
		return err
	}
	printCollectLog("小说正文补采开始：books=%d", len(ids))
	var done, failed int
	for _, bookID := range ids {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return ctxErr
		}
		if err := s.collectV220MissingChapters(ctx, "novel", bookID); err != nil {
			failed++
			printCollectError("小说正文补采失败：book_id=%s err=%v", bookID, err)
			continue
		}
		done++
		printCollectLog("小说正文补采完成：book_id=%s progress=%d/%d", bookID, done+failed, len(ids))
	}
	printCollectLog("小说正文补采结束：success=%d failed=%d total=%d", done, failed, len(ids))
	return nil
}

func (s *Service) listNovelBookIDsMissingContent(ctx context.Context) ([]string, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT DISTINCT book_id FROM xjmh_chapter WHERE type = 'novel' AND `+novelContentRetryableSQL+` ORDER BY book_id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

func (s *Service) listComicBookIDs(ctx context.Context) ([]string, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id FROM xjmh_book WHERE type = 'comic' ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

func (s *Service) collectV220ChaptersWithMode(ctx context.Context, typ, bookID, chapterID string, missingOnly bool) error {
	// 章节接口分页大小可配置，配置缺失时使用源站较稳妥的 100。
	pageSize := s.cfg.ChapterPageSize
	if pageSize <= 0 {
		pageSize = 100
	}
	page := 1
	count := 0
	for {
		var list v220ChapterListResp
		req := v220ChapterListReq{
			BookID:   bookID,
			Page:     page,
			PageSize: pageSize,
		}
		if err := s.client.PostJSON(ctx, "/user/chapter_list_page", req, &list); err != nil {
			return err
		}
		if list.Code != 0 && list.Code != 200 {
			if list.Error != "" {
				return fmt.Errorf("chapter_list_page returned code %d: %s", list.Code, list.Error)
			}
			return fmt.Errorf("chapter_list_page returned code %d", list.Code)
		}
		if len(list.Data.Data) == 0 {
			break
		}
		for _, item := range list.Data.Data {
			if item.ID.OID == "" {
				continue
			}
			if chapterID != "" && item.ID.OID != chapterID {
				continue
			}
			// 源站部分章节缺少 type 或 book_id，使用调用上下文补齐。
			if item.Type == "" {
				item.Type = typ
			}
			if item.BookID.OID == "" {
				item.BookID.OID = bookID
			}
			// 付费/锁定章节源站只返回预览图，不采集、不下载也不入库，避免预览图占用磁盘并在增量时反复重采。
			if !v220ChapterAccessible(item) {
				if chapterID != "" {
					return fmt.Errorf("chapter is paid, skipped: %s", chapterID)
				}
				continue
			}
			if missingOnly {
				// 漫画章节除了“是否存在”，还要判断已存图片是否完整：历史截断章节即便已入库也需重采。
				if item.Type == "comic" {
					needs, err := s.localComicChapterRefreshNeeded(ctx, item.Type, item.ID.OID)
					if err != nil {
						return err
					}
					if !needs {
						continue
					}
				} else if item.Type == "novel" {
					// 小说章节以“已有落盘正文”为准：正文下载失败的章节即便已入库也需重采。
					has, err := s.localChapterHasContent(ctx, item.Type, item.ID.OID)
					if err != nil {
						return err
					}
					if has {
						continue
					}
				} else {
					exists, err := s.localChapterExists(ctx, item.Type, item.ID.OID)
					if err != nil {
						return err
					}
					if exists {
						continue
					}
				}
			}
			sourceContent, liveImages, err := s.fetchV220ChapterSourceContent(ctx, item.Type, item.BookID.OID, item.ID.OID)
			if err != nil {
				if chapterID != "" {
					return err
				}
				if ctxErr := ctx.Err(); ctxErr != nil {
					return ctxErr
				}
				printCollectError("章节跳过：type=%s book_id=%s chapter_id=%s err=%v", item.Type, item.BookID.OID, item.ID.OID, err)
				continue
			}
			item.SourceContent = sourceContent
			item.Content = s.downloadV220ChapterContent(ctx, item.Type, item.BookID.OID, item.ID.OID, sourceContent)
			if item.Type == "comic" {
				collected, downloaded := v220ComicImageCounts(item.SourceContent, item.Content)
				accessible := v220ChapterAccessible(item)
				printCollectLog("漫画章节图片采集：book_id=%s chapter_id=%s live=%d collected=%d downloaded=%d free=%v",
					item.BookID.OID, item.ID.OID, liveImages, collected, downloaded, accessible)
				if liveImages > collected {
					// 付费章节已在上方跳过，免费/VIP免费章节没采全 → 真正的采集异常（翻页/去重丢图），需重点排查。
					printCollectError("漫画章节图片疑似缺失：book_id=%s chapter_id=%s live=%d collected=%d missing=%d",
						item.BookID.OID, item.ID.OID, liveImages, collected, liveImages-collected)
				}
			}
			if err := s.saveV220Chapter(ctx, item); err != nil {
				return err
			}
			count++
			if chapterID != "" {
				return nil
			}
		}
		if !list.Data.HasMore || (list.Data.LastPage > 0 && page >= list.Data.LastPage) {
			break
		}
		page++
	}
	if chapterID != "" {
		return fmt.Errorf("chapter not found: %s", chapterID)
	}
	return nil
}

// v220MaxChapterImagePages 限制单章图片翻页的最大页数，防止源站异常（has_more 恒为真）导致死循环。
const v220MaxChapterImagePages = 500

// fetchV220ChapterSourceContent 返回章节的 source_content，以及漫画章节源站自报的图片总数（小说为 0）。
func (s *Service) fetchV220ChapterSourceContent(ctx context.Context, typ, bookID, chapterID string) (string, int, error) {
	chapter, err := s.fetchV220ChapterDetailPage(ctx, bookID, chapterID, 1)
	if err != nil {
		return "", 0, err
	}
	if typ == "" {
		typ = chapter.Type
	}
	if typ == "novel" {
		// 小说章节是单个完整内容文件，源站不分页（imageList 为空、has_more=false），第 1 页即全文。
		// 优先使用源站下发的完整地址（content，含当前 CDN 域名，域名会轮换）；
		// path 仅为文件名，拼接写死域名只作兜底（旧域名 os.bqpwlw.com 已失效，导致小说正文全部下载失败）。
		contentURL := ""
		if isAbsoluteHTTPURL(chapter.Content) {
			contentURL = strings.TrimSpace(chapter.Content)
		}
		if contentURL == "" {
			contentURL = v220NovelContentURL(bookID, chapter.Path)
		}
		if contentURL == "" {
			contentURL = v220NovelContentURL(bookID, chapter.Content)
		}
		return contentURL, 0, nil
	}
	if typ == "comic" {
		imageList, liveTotal, err := s.fetchAllV220ComicChapterImages(ctx, bookID, chapterID, chapter.ImageList)
		if err != nil {
			return "", 0, err
		}
		data, err := json.Marshal(imageList)
		if err != nil {
			return "", 0, err
		}
		return string(data), liveTotal, nil
	}
	return "", 0, nil
}

// fetchV220ChapterDetailPage 拉取章节详情的指定页（漫画图片、小说正文都走同一接口）。
func (s *Service) fetchV220ChapterDetailPage(ctx context.Context, bookID, chapterID string, page int) (v220ChapterDetail, error) {
	if page <= 0 {
		page = 1
	}
	var detail v220ChapterDetailResp
	req := v220ChapterDetailReq{
		BookID:    bookID,
		ChapterID: chapterID,
		Page:      page,
	}
	if err := s.client.PostJSON(ctx, "/user/chapter", req, &detail); err != nil {
		return v220ChapterDetail{}, err
	}
	if detail.Code != 0 && detail.Code != 200 {
		if detail.Error != "" {
			return v220ChapterDetail{}, fmt.Errorf("chapter returned code %d: %s", detail.Code, detail.Error)
		}
		return v220ChapterDetail{}, fmt.Errorf("chapter returned code %d", detail.Code)
	}
	return detail.Data.Chapter, nil
}

// fetchAllV220ComicChapterImages 翻页拉取并合并漫画章节的全部图片。
// 源站漫画章节图片是分页返回的（has_more / last_page / current_page）；只取第 1 页会丢图，
// 表现为“很多话只有几张图片”。这里按分页拉全并合并，保证采集内容与采集来源一致。
// 第二个返回值是源站自报的图片总数（各页 total 的最大值，至少不小于实际合并数），用于采集日志比对“源站/采集/下载”。
func (s *Service) fetchAllV220ComicChapterImages(ctx context.Context, bookID, chapterID string, first v220ImageList) (v220ImageList, int, error) {
	merged := first
	liveTotal := first.Total
	seen := make(map[string]struct{}, len(merged.Data))
	for _, img := range merged.Data {
		seen[v220ImageKey(img)] = struct{}{}
	}
	page := merged.CurrentPage
	if page <= 0 {
		page = 1
	}
	latest := first
	for v220ImageListHasMore(latest, page) {
		page++
		if page > v220MaxChapterImagePages {
			printCollectError("漫画章节图片翻页超过上限，可能未采全：book_id=%s chapter_id=%s pages=%d", bookID, chapterID, page-1)
			break
		}
		next, err := s.fetchV220ChapterDetailPage(ctx, bookID, chapterID, page)
		if err != nil {
			return v220ImageList{}, 0, err
		}
		latest = next.ImageList
		if latest.Total > liveTotal {
			liveTotal = latest.Total
		}
		if len(latest.Data) == 0 {
			break
		}
		added := 0
		for _, img := range latest.Data {
			key := v220ImageKey(img)
			if _, ok := seen[key]; ok {
				continue
			}
			seen[key] = struct{}{}
			merged.Data = append(merged.Data, img)
			added++
		}
		if added == 0 {
			// 源站重复返回同一页，停止以避免死循环。
			break
		}
	}
	// 源站未自报 total（或报得比实际还少）时，以实际合并数兜底，避免日志出现 live<collected 的反常值。
	if liveTotal < len(merged.Data) {
		liveTotal = len(merged.Data)
	}
	// 归一化分页头：source_content 现在表示合并后的完整图片集合（单页）。
	merged.Total = len(merged.Data)
	merged.PerPage = len(merged.Data)
	merged.CurrentPage = 1
	merged.LastPage = 1
	merged.HasMore = false
	return merged, liveTotal, nil
}

// v220ImageListHasMore 判断章节图片是否还有下一页：优先用 last_page，其次 has_more。
func v220ImageListHasMore(il v220ImageList, currentPage int) bool {
	if il.LastPage > 0 {
		if currentPage <= 0 {
			currentPage = il.CurrentPage
		}
		return currentPage < il.LastPage
	}
	return il.HasMore
}

// v220ImageKey 为图片生成去重键，避免源站重复返回造成图片重复或翻页死循环。
func v220ImageKey(img v220ImageItem) string {
	switch {
	case img.ID.OID != "":
		return "id:" + img.ID.OID
	case img.Image != "":
		return "img:" + img.Image
	default:
		return "url:" + img.ImageURL
	}
}

// v220ChapterAccessible 判断章节是否对当前账号开放完整内容（免费或 VIP 免费）。
// 付费/锁定章节源站只返回预览图（每页前几张 + 末张），采集“缺图”属预期而非采集 bug。
func v220ChapterAccessible(item v220ChapterItem) bool {
	return item.FreeFlag || item.Free || item.VipFree
}

// v220ComicImageCounts 统计漫画章节采集到的图片总数，以及其中成功下载到本地的数量（用于采集日志）。
// total 取自 source_content（合并后的源站图片集）；downloaded 统计 content 中已落地为本地路径的图片，
// 仍为绝对 URL 的（下载失败）不计入。
func v220ComicImageCounts(sourceContent, content string) (total, downloaded int) {
	var src v220ImageList
	if json.Unmarshal([]byte(sourceContent), &src) == nil {
		total = len(src.Data)
	}
	var local v220ImageList
	if json.Unmarshal([]byte(content), &local) == nil {
		for _, img := range local.Data {
			image := strings.TrimSpace(img.Image)
			if image == "" {
				continue
			}
			if strings.HasPrefix(image, "http://") || strings.HasPrefix(image, "https://") || strings.HasPrefix(image, "//") {
				continue
			}
			downloaded++
		}
	}
	return total, downloaded
}

// v220ComicSourceContentComplete 判断已入库的漫画 source_content 是否为整页合并后的完整图片集。
// 历史数据（整页合并修复前）只存了第 1 页 imageList，分页头仍指向后续页
// （has_more / last_page>1 / total>已存数量）；据此识别截断章节并在增量时触发重采。
// 修复后写入的 source_content 已归一化为单页（last_page=1、has_more=false、total=len(data)），判定为完整。
func v220ComicSourceContentComplete(sourceContent string) bool {
	var il v220ImageList
	if err := json.Unmarshal([]byte(sourceContent), &il); err != nil {
		// 无法解析的内容按未完成处理，让增量采集有机会修复。
		return false
	}
	if len(il.Data) == 0 {
		return false
	}
	if v220ImageListHasMore(il, il.CurrentPage) {
		return false
	}
	return il.Total <= len(il.Data)
}

func (s *Service) downloadV220ChapterContent(ctx context.Context, typ, bookID, chapterID, sourceContent string) string {
	if s.content == nil || strings.TrimSpace(sourceContent) == "" {
		return ""
	}
	switch typ {
	case "comic":
		return s.downloadV220ComicChapterContent(ctx, bookID, chapterID, sourceContent)
	case "novel":
		return s.downloadV220NovelChapterContent(ctx, bookID, chapterID, sourceContent)
	default:
		return ""
	}
}

// 漫画章节图片下载相关参数：源站对单 IP 的并发与突发请求较敏感，无限并发会触发限流/断连，
// 导致整页丢图。这里用有界协程池限制并发，并对单张图片做有限重试，缓解瞬时失败造成的缺图。
const (
	defaultImageWorkers        = 6
	v220ImageDownloadAttempts  = 3
	defaultImageRetryBaseDelay = 300 * time.Millisecond
)

func (s *Service) downloadV220ComicChapterContent(ctx context.Context, bookID, chapterID, sourceContent string) string {
	var imageList v220ImageList
	if err := json.Unmarshal([]byte(sourceContent), &imageList); err != nil {
		printCollectError("漫画章节内容解析失败：book_id=%s chapter_id=%s err=%v", bookID, chapterID, err)
		return ""
	}
	paths := make([]string, len(imageList.Data))
	workers := s.cfg.ImageWorkers
	if workers <= 0 {
		workers = defaultImageWorkers
	}
	// 有界并发：sem 在启动 goroutine 前获取，把同时下载数限制在 workers 以内。
	sem := make(chan struct{}, workers)
	var wg sync.WaitGroup
loop:
	for i, image := range imageList.Data {
		sourceURL := strings.TrimSpace(image.Image)
		if sourceURL == "" {
			continue
		}
		select {
		case sem <- struct{}{}:
		case <-ctx.Done():
			break loop
		}
		wg.Add(1)
		go func(index int, sourceURL string) {
			defer wg.Done()
			defer func() { <-sem }()
			localPath, err := s.saveComicImageWithRetry(ctx, bookID, chapterID, sourceURL)
			if err != nil {
				printCollectError("漫画章节图片下载失败：book_id=%s chapter_id=%s image=%s err=%v", bookID, chapterID, sourceURL, err)
				return
			}
			paths[index] = localPath
		}(i, sourceURL)
	}
	wg.Wait()
	for i, localPath := range paths {
		if localPath != "" {
			imageList.Data[i].Image = localPath
			imageList.Data[i].ImageURL = path.Base(localPath)
		}
	}
	data, err := json.Marshal(imageList)
	if err != nil {
		printCollectError("漫画章节本地内容编码失败：book_id=%s chapter_id=%s err=%v", bookID, chapterID, err)
		return ""
	}
	return string(data)
}

// saveComicImageWithRetry 下载并保存单张漫画图片，瞬时失败时按线性退避重试，减少源站突发限流导致的缺图。
func (s *Service) saveComicImageWithRetry(ctx context.Context, bookID, chapterID, sourceURL string) (string, error) {
	delay := s.imageRetryBaseDelay
	if delay <= 0 {
		delay = defaultImageRetryBaseDelay
	}
	var lastErr error
	for attempt := 1; attempt <= v220ImageDownloadAttempts; attempt++ {
		localPath, err := s.content.SaveFromURL(ctx, storage.SaveRequest{
			SourceURL: sourceURL,
			Kind:      storage.KindComicContent,
			BookID:    bookID,
			ChapterID: chapterID,
		})
		if err == nil {
			return localPath, nil
		}
		lastErr = err
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		if attempt < v220ImageDownloadAttempts {
			timer := time.NewTimer(time.Duration(attempt) * delay)
			select {
			case <-ctx.Done():
				timer.Stop()
				return "", ctx.Err()
			case <-timer.C:
			}
		}
	}
	return "", lastErr
}

func (s *Service) downloadV220NovelChapterContent(ctx context.Context, bookID, chapterID, sourceContent string) string {
	if s.content == nil || s.client == nil || strings.TrimSpace(sourceContent) == "" {
		return ""
	}
	// 源站 CDN 对海外线路偶发 TLS/连接超时：与漫画图片一致按线性退避重试。
	delay := s.imageRetryBaseDelay
	if delay <= 0 {
		delay = defaultImageRetryBaseDelay
	}
	var result storage.FetchResult
	var err error
	for attempt := 1; attempt <= v220ImageDownloadAttempts; attempt++ {
		result, err = s.client.Fetch(ctx, sourceContent, 8<<20)
		if err == nil {
			break
		}
		if ctx.Err() != nil {
			return ""
		}
		if attempt < v220ImageDownloadAttempts {
			timer := time.NewTimer(time.Duration(attempt) * delay)
			select {
			case <-ctx.Done():
				timer.Stop()
				return ""
			case <-timer.C:
			}
		}
	}
	if err != nil {
		printCollectError("小说章节内容下载失败：book_id=%s chapter_id=%s url=%s err=%v", bookID, chapterID, sourceContent, err)
		return ""
	}
	plain, err := novelcontent.Decode(result.Data)
	if err != nil {
		printCollectError("小说章节内容解码失败：book_id=%s chapter_id=%s err=%v", bookID, chapterID, err)
		return ""
	}
	path, err := s.content.SavePlaintext(ctx, storage.SaveRequest{
		Kind:      storage.KindNovelContent,
		BookID:    bookID,
		ChapterID: chapterID,
	}, plain)
	if err != nil {
		printCollectError("小说章节内容保存失败：book_id=%s chapter_id=%s err=%v", bookID, chapterID, err)
		return ""
	}
	return path
}

func isAbsoluteHTTPURL(raw string) bool {
	raw = strings.ToLower(strings.TrimSpace(raw))
	return strings.HasPrefix(raw, "http://") || strings.HasPrefix(raw, "https://")
}

func v220NovelContentURL(bookID, path string) string {
	path = strings.TrimSpace(path)
	if path == "" {
		return ""
	}
	if strings.HasPrefix(path, "http://") || strings.HasPrefix(path, "https://") {
		return path
	}
	return "https://os.bqpwlw.com/static/novel/" + bookID + "/" + strings.TrimLeft(path, "/")
}
