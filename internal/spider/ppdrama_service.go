package spider

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"strconv"

	"maccms_spider/internal/config"
)

// ppDramaMaxListPages 限制列表翻页上限，防止源站异常时死循环。
const ppDramaMaxListPages = 1000

// PPDramaService 采集 PP短剧：短剧写入 xjmh_book，剧集写入 xjmh_chapter，题材写入 xjmh_category（type=drama）。
// 复用 Service 的入库、日志、封面下载与互斥运行逻辑，与 xjmh 采集源共用同一套表结构和调度方式。
type PPDramaService struct {
	*Service
	client   *PPDramaClient
	pageSize int
}

// NewPPDramaService 组合数据库、PP短剧客户端和采集配置。
func NewPPDramaService(db *sql.DB, client *PPDramaClient, cfg config.SpiderConfig) *PPDramaService {
	pageSize := client.cfg.PageSize
	if pageSize <= 0 {
		pageSize = config.DefaultPPDramaConfig().PageSize
	}
	return &PPDramaService{
		Service:  NewService(db, nil, cfg),
		client:   client,
		pageSize: pageSize,
	}
}

// Start 执行一轮完整采集。
func (s *PPDramaService) Start(ctx context.Context) error {
	return s.runExclusive(ctx, "完整", func(ctx context.Context) error {
		return s.start(ctx, false)
	})
}

// StartIncremental 执行一轮增量采集：跳过本地已完结的短剧，只补采新增剧集。
func (s *PPDramaService) StartIncremental(ctx context.Context) error {
	return s.runExclusive(ctx, "增量", func(ctx context.Context) error {
		return s.start(ctx, true)
	})
}

// CollectOne 采集单部短剧；chapterID（剧集 episodeId）为空时刷新全部剧集。
func (s *PPDramaService) CollectOne(ctx context.Context, typ, bookID, chapterID string) error {
	fmt.Printf("[采集] 单本采集登录开始：type=%s book_id=%s chapter_id=%s\n", typ, bookID, chapterID)
	// comic 为旧版本入库类型，保留兼容。
	if typ != ppDramaType && typ != "comic" {
		return fmt.Errorf("unsupported collect type: %s", typ)
	}
	if bookID == "" {
		return fmt.Errorf("book_id is required")
	}
	if err := s.client.Login(ctx); err != nil {
		return err
	}
	detail, err := s.fetchDetail(ctx, bookID)
	if err != nil {
		return err
	}
	if detail.VideoRes.VodID.String() == "" {
		detail.VideoRes.VodID = flexString(bookID)
	}
	if !ppDramaHasPlayableEpisode(detail.VideoEpisodeList) {
		return fmt.Errorf("drama has no playable episode, skipped: %s", bookID)
	}
	if kw := s.ppDramaExcluded(detail.VideoRes); kw != "" {
		return fmt.Errorf("drama matches exclude keyword %q, skipped: %s", kw, bookID)
	}
	if err := s.saveDrama(ctx, detail.VideoRes); err != nil {
		return err
	}
	return s.saveEpisodes(ctx, detail.VideoRes, detail.VideoEpisodeList, chapterID, false)
}

func (s *PPDramaService) start(ctx context.Context, incremental bool) error {
	fmt.Println("[采集] 登录源站开始")
	if err := s.client.Login(ctx); err != nil {
		return err
	}
	mode := "完整"
	if incremental {
		mode = "增量"
	}
	if err := s.insertLog(ctx, fmt.Sprintf("采集服务启动：mode=%s source=ppdrama", mode), 1); err != nil {
		return err
	}
	var appCfg ppDramaAppConfig
	if err := s.client.Call(ctx, "/s-d/users/appConfig", map[string]any{}, &appCfg); err != nil {
		// 站点配置失败不阻断主采集流程。
		printCollectError("站点配置获取失败：%v", err)
	} else if err := s.saveGenres(ctx, appCfg.AppConfig.FilterGenresList); err != nil {
		return err
	}
	if err := s.collectDramas(ctx, incremental); err != nil {
		return err
	}
	return s.insertLog(ctx, fmt.Sprintf("采集服务完成一轮采集：mode=%s source=ppdrama", mode), 1)
}

// saveGenres 把源站题材列表写入 xjmh_category；源站题材没有 id，以题材名作为 id。
func (s *PPDramaService) saveGenres(ctx context.Context, genres []string) error {
	for i, name := range genres {
		if name == "" {
			continue
		}
		if _, err := s.db.ExecContext(ctx, `INSERT INTO xjmh_category
			(id, type, create_time, update_time, category_name, sort, status)
			VALUES (?, ?, NOW(), NOW(), ?, ?, 1)
			ON DUPLICATE KEY UPDATE type=VALUES(type), category_name=VALUES(category_name), sort=VALUES(sort), update_time=NOW()`,
			name, ppDramaType, name, i+1); err != nil {
			return err
		}
	}
	return nil
}

func (s *PPDramaService) collectDramas(ctx context.Context, incremental bool) error {
	mode := "完整"
	if incremental {
		mode = "增量"
	}
	printCollectLog("作品采集开始：mode=%s type=%s", mode, ppDramaType)
	count := 0
	for page := 0; page < ppDramaMaxListPages; page++ {
		var list ppDramaFilterResp
		err := s.client.Call(ctx, "/s-d/content/filterVideo", map[string]any{
			"genres":     "",
			"serialFlag": "",
			"sort":       "new",
			"pageNo":     page,
			"pageSize":   s.pageSize,
		}, &list)
		if err != nil {
			if incremental {
				printCollectError("增量作品分页失败：type=%s page=%d err=%v", ppDramaType, page, err)
				if ctxErr := ctx.Err(); ctxErr != nil {
					return ctxErr
				}
				break
			}
			printCollectError("作品分页失败：type=%s page=%d err=%v", ppDramaType, page, err)
			return err
		}
		printCollectLog("作品分页完成：type=%s page=%d count=%d", ppDramaType, page, len(list.FilterVideoList))
		for _, item := range list.FilterVideoList {
			if ctxErr := ctx.Err(); ctxErr != nil {
				return ctxErr
			}
			if s.processDrama(ctx, item, incremental) {
				count++
			}
		}
		if len(list.FilterVideoList) < s.pageSize {
			break
		}
	}
	printCollectLog("作品采集完成：mode=%s type=%s count=%d", mode, ppDramaType, count)
	return nil
}

// processDrama 保存单部短剧并按需采集剧集，返回是否处理（未跳过）。
func (s *PPDramaService) processDrama(ctx context.Context, item ppDramaVideo, incremental bool) bool {
	id := item.VodID.String()
	if id == "" {
		printCollectLog("作品跳过：type=%s reason=empty_id title=%s", ppDramaType, item.VodName)
		return false
	}
	if kw := s.ppDramaExcluded(item); kw != "" {
		printCollectLog("作品跳过：type=%s book_id=%s reason=exclude_keyword keyword=%s", ppDramaType, id, kw)
		return false
	}
	collectChapters := s.cfg.FetchChapters
	missingOnly := false
	if incremental {
		state, err := s.localBookState(ctx, ppDramaType, id)
		if err != nil {
			printCollectError("增量作品本地状态读取失败：type=%s book_id=%s err=%v", ppDramaType, id, err)
			return false
		}
		if state.exists && state.sourceStatus == 1 {
			printCollectLog("增量作品跳过：type=%s book_id=%s reason=completed", ppDramaType, id)
			return false
		}
		completed := ppDramaSourceStatus(item) == 1
		collectChapters = collectChapters && (!state.exists || completed || item.Extra.TotalEpisodes > state.chapterCount)
		missingOnly = true
	}
	// 先取剧集再保存短剧：没有任何可播放剧集（全部付费/会员）的短剧不入库，避免 MacCMS 导入空作品。
	// 详情请求失败时仍按原逻辑保存短剧，避免因网络抖动漏采。
	var detail ppDramaDetailResp
	var detailErr error
	if collectChapters {
		detail, detailErr = s.fetchDetail(ctx, id)
		if detailErr == nil && !ppDramaHasPlayableEpisode(detail.VideoEpisodeList) {
			printCollectLog("作品跳过：type=%s book_id=%s reason=no_playable_episode", ppDramaType, id)
			return false
		}
	}
	if err := s.saveDrama(ctx, item); err != nil {
		printCollectError("%s %s 采集失败：%v", ppDramaType, id, err)
		return false
	}
	printCollectLog("作品已保存：type=%s book_id=%s title=%s chapter_count=%d", ppDramaType, id, item.VodName, item.Extra.TotalEpisodes)
	if collectChapters {
		if detailErr != nil {
			printCollectError("%s %s 章节采集失败：%v", ppDramaType, id, detailErr)
			return true
		}
		if err := s.saveEpisodes(ctx, item, detail.VideoEpisodeList, "", missingOnly); err != nil {
			printCollectError("%s %s 章节采集失败：%v", ppDramaType, id, err)
		}
	}
	return true
}

// ppDramaExcluded 返回短剧命中的过滤关键词（标题、题材、简介）。
func (s *PPDramaService) ppDramaExcluded(item ppDramaVideo) string {
	return s.dramaFilter.match(item.VodName, item.Extra.Genres, item.Extra.Desc)
}

// ppDramaHasPlayableEpisode 报告是否至少有一集源站下发了播放地址。
func ppDramaHasPlayableEpisode(episodes []ppDramaEpisode) bool {
	for _, ep := range episodes {
		if ppDramaEpisodePlayable(ep) {
			return true
		}
	}
	return false
}

// ppDramaEpisodePlayable 报告剧集是否有可播放地址；付费/会员剧集源站不下发播放地址。
func ppDramaEpisodePlayable(ep ppDramaEpisode) bool {
	return len(ep.PlayURLs) > 0 && ep.PlayURLs[0].PlayURL != ""
}

func (s *PPDramaService) fetchDetail(ctx context.Context, id string) (ppDramaDetailResp, error) {
	var detail ppDramaDetailResp
	err := s.client.Call(ctx, "/s-d/content/queryDramaDetail", map[string]any{"contentId": id}, &detail)
	return detail, err
}

// saveDrama 将短剧写入 xjmh_book，字段映射与漫画一致：
// read_count=vod_hits，vip_free=无需金币（仅会员可看），source_status=完结(1)/连载(0)，category_id=题材名。
func (s *PPDramaService) saveDrama(ctx context.Context, item ppDramaVideo) error {
	id := item.VodID.String()
	var categoryIDs []string
	if item.Extra.Genres != "" {
		categoryIDs = []string{item.Extra.Genres}
	}
	_, err := s.db.ExecContext(ctx, `INSERT INTO xjmh_book
		(id, type, create_time, update_time, title, chapter_count, read_count, score, vip_free, source_status, category_id, category_ids, source_cover_url, cover_url)
		VALUES (?, ?, NOW(), NOW(), ?, ?, ?, NULL, ?, ?, ?, ?, ?, NULL)
		ON DUPLICATE KEY UPDATE update_time=NOW(), type=VALUES(type), title=VALUES(title),
		chapter_count=VALUES(chapter_count), read_count=VALUES(read_count), vip_free=VALUES(vip_free),
		source_status=VALUES(source_status), category_id=VALUES(category_id), category_ids=VALUES(category_ids),
		source_cover_url=VALUES(source_cover_url)`,
		id, ppDramaType, item.VodName, item.Extra.TotalEpisodes, item.VodHits.String(), item.Coins == 0,
		ppDramaSourceStatus(item), item.Extra.Genres, marshalStringList(categoryIDs), nullableText(item.VodPic))
	if err != nil {
		return err
	}
	if err := s.saveDramaMeta(ctx, id, item.Extra.Desc, categoryIDs, nil, ""); err != nil {
		return err
	}
	s.enqueueBookCover(ppDramaType, id, item.VodPic)
	return nil
}

// saveEpisodes 将剧集写入 xjmh_chapter：source_content 为源站下发的播放地址 JSON，
// content 为首选播放地址（m3u8），OpenAPI 据此拼接 vod_play_url。
// 未解锁（付费/会员）剧集源站不下发播放地址，不入库，避免 MacCMS 导入无法播放的剧集。
func (s *PPDramaService) saveEpisodes(ctx context.Context, drama ppDramaVideo, episodes []ppDramaEpisode, chapterID string, missingOnly bool) error {
	bookID := drama.VodID.String()
	saved, skipped := 0, 0
	for i, ep := range episodes {
		id := ep.EpisodeID.String()
		if id == "" {
			continue
		}
		if chapterID != "" && id != chapterID {
			continue
		}
		if !ppDramaEpisodePlayable(ep) {
			if chapterID != "" {
				return fmt.Errorf("episode has no play url, skipped: %s", chapterID)
			}
			skipped++
			continue
		}
		if missingOnly {
			exists, err := s.localChapterExists(ctx, ppDramaType, id)
			if err != nil {
				return err
			}
			if exists {
				continue
			}
		}
		item := ppDramaChapterItem(drama, i, ep)
		item.BookID = oid{OID: bookID}
		if err := s.saveV220Chapter(ctx, item); err != nil {
			return err
		}
		saved++
		if chapterID != "" {
			return nil
		}
	}
	if chapterID != "" {
		return fmt.Errorf("chapter not found: %s", chapterID)
	}
	printCollectLog("短剧剧集采集完成：book_id=%s episodes=%d saved=%d skipped_no_play_url=%d", bookID, len(episodes), saved, skipped)
	return nil
}

// ppDramaChapterItem 将剧集映射为通用章节结构。
// 有预告片时第 1 条为「预告」；序号 < startFeeEpisode、限免或源站已下发播放地址的剧集视为免费，
// 其余剧集若短剧不需金币则为会员免费，否则为付费。
func ppDramaChapterItem(drama ppDramaVideo, index int, ep ppDramaEpisode) v220ChapterItem {
	title := "第" + strconv.Itoa(index+1) + "集"
	if drama.HasPreview == 1 {
		title = "第" + strconv.Itoa(index) + "集"
		if index == 0 {
			title = "预告"
		}
	}
	free := len(ep.PlayURLs) > 0 || drama.LimitedTimeFree || (drama.StartFeeEpisode > 0 && index+1 < drama.StartFeeEpisode)
	vipFree := !free && drama.Coins == 0
	flag := "付费"
	if free {
		flag = "免费"
	}
	sourceContent, content := "", ""
	if len(ep.PlayURLs) > 0 {
		data, _ := json.Marshal(ep.PlayURLs)
		sourceContent = string(data)
		content = ep.PlayURLs[0].PlayURL
	}
	return v220ChapterItem{
		ID:            oid{OID: ep.EpisodeID.String()},
		Type:          ppDramaType,
		Title:         title,
		FreeFlag:      free,
		VipFree:       vipFree,
		Free:          free,
		Sequence:      index + 1,
		Flag:          flag,
		SourceContent: sourceContent,
		Content:       content,
	}
}

// ppDramaSourceStatus 将源站 serialFlag（1 连载，2 完结）映射为本地 source_status（0 未完结，1 已完结）。
func ppDramaSourceStatus(item ppDramaVideo) int {
	if item.Extra.SerialFlag == 2 {
		return 1
	}
	return 0
}
