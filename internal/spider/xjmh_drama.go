package spider

import (
	"context"
	"fmt"

	"maccms_spider/internal/dramaplay"
)

// XJMHDramaResolver 为 xjmh 视频播放引用的解析器名称。
const XJMHDramaResolver = "xjmh"

// xjmhDramaMaxPages 限制视频列表翻页上限，防止源站异常时死循环。
const xjmhDramaMaxPages = 2000

// xjmhVideoListResp 是 /index/searchCategory 视频类型（video/cartoon）的分页响应。
type xjmhVideoListResp struct {
	Total    int             `json:"total"`
	LastPage int             `json:"last_page"`
	HasMore  bool            `json:"has_more"`
	Data     []xjmhVideoItem `json:"data"`
}

// xjmhVideoItem 是视频列表条目。
type xjmhVideoItem struct {
	ID      oid    `json:"_id"`
	Type    string `json:"type"`
	Title   string `json:"title"`
	VipFree bool   `json:"vipFree"`
}

// xjmhVideoDetailResp 是 /user/video 响应；play_url 只对账号可播放（VIP 免费或已购买）的视频下发，带签名约 1 小时过期。
type xjmhVideoDetailResp struct {
	Error string `json:"error"`
	Code  int    `json:"code"`
	Data  struct {
		Book xjmhVideoBook `json:"book"`
	} `json:"data"`
}

type xjmhVideoBook struct {
	ID        oid        `json:"_id"`
	Type      string     `json:"type"`
	Title     string     `json:"title"`
	Desc      string     `json:"desc"`
	ReadCount string     `json:"readCount"`
	Score     flexString `json:"score"`
	VipFree   bool       `json:"vipFree"`
	Actors    []struct {
		Name string `json:"name"`
	} `json:"actors"`
	Tags       []string   `json:"tags"`
	Categories []oid      `json:"categorys"`
	Duration   flexString `json:"duration"`
	Cover      string     `json:"cover"`
	CoverURL   string     `json:"cover_url"`
	PlayURL    string     `json:"play_url"`
}

// saveXJMHDramaCategories 把视频类型分类写入 xjmh_category（type=drama）。
func (s *Service) saveXJMHDramaCategories(ctx context.Context, cfg siteConfig) error {
	if len(s.drama.XJMH.Types) == 0 || !s.drama.XJMH.On() {
		return nil
	}
	lists := map[string][]category{"video": cfg.Categories.Video, "cartoon": cfg.Categories.Cartoon}
	for i, typ := range s.drama.XJMH.Types {
		for _, item := range lists[typ] {
			if item.ID.OID == "" {
				continue
			}
			if err := s.saveDramaCategory(ctx, item.ID.OID, item.Name, (i+1)*1000+item.Sort); err != nil {
				return err
			}
		}
	}
	return nil
}

// collectXJMHDramas 采集 VIP 免费视频作为单集短剧；付费视频账号无法播放，不采集。
// 未调用 SetDramaConfig（Types 为空）或配置关闭时不采集。
func (s *Service) collectXJMHDramas(ctx context.Context, incremental bool) error {
	if len(s.drama.XJMH.Types) == 0 || !s.drama.XJMH.On() {
		return nil
	}
	for _, typ := range s.drama.XJMH.Types {
		if err := ctx.Err(); err != nil {
			return err
		}
		count := 0
		printCollectLog("视频短剧采集开始：source=xjmh video_type=%s incremental=%t", typ, incremental)
		for page := 1; page <= xjmhDramaMaxPages; page++ {
			var list xjmhVideoListResp
			err := s.client.PostJSON(ctx, "/index/searchCategory", v220SearchCategoryReq{
				Search: v220SearchFilters{VipFree: "1"},
				Type:   typ,
				Page:   page,
			}, &list)
			if err != nil {
				// 单个视频类型失败不影响漫画/小说与其他类型。
				printCollectError("视频短剧分页失败：video_type=%s page=%d err=%v", typ, page, err)
				if ctxErr := ctx.Err(); ctxErr != nil {
					return ctxErr
				}
				break
			}
			for _, item := range list.Data {
				if err := ctx.Err(); err != nil {
					return err
				}
				if s.processXJMHDrama(ctx, item, incremental) {
					count++
				}
			}
			if len(list.Data) == 0 || !list.HasMore || (list.LastPage > 0 && page >= list.LastPage) {
				break
			}
		}
		printCollectLog("视频短剧采集完成：source=xjmh video_type=%s count=%d", typ, count)
	}
	return nil
}

func (s *Service) processXJMHDrama(ctx context.Context, item xjmhVideoItem, incremental bool) bool {
	id := item.ID.OID
	if id == "" || !item.VipFree {
		return false
	}
	if kw := s.dramaFilter.match(item.Title); kw != "" {
		printCollectLog("视频短剧跳过：book_id=%s reason=exclude_keyword keyword=%s", id, kw)
		return false
	}
	if incremental {
		// 单个视频入库后不再变化，增量只采集新视频。
		state, err := s.localBookState(ctx, dramaType, id)
		if err != nil {
			printCollectError("视频短剧本地状态读取失败：book_id=%s err=%v", id, err)
			return false
		}
		if state.exists {
			return false
		}
	}
	if err := s.collectXJMHDramaOne(ctx, id); err != nil {
		printCollectError("视频短剧采集失败：book_id=%s err=%v", id, err)
		return false
	}
	return true
}

// collectXJMHDramaOne 获取视频详情并保存为单集短剧。
func (s *Service) collectXJMHDramaOne(ctx context.Context, id string) error {
	book, err := s.fetchXJMHVideo(ctx, id)
	if err != nil {
		return err
	}
	if book.PlayURL == "" {
		return fmt.Errorf("video is not playable for this account (paid), skipped")
	}
	if kw := s.dramaFilter.match(append([]string{book.Title, book.Desc}, book.Tags...)...); kw != "" {
		printCollectLog("视频短剧跳过：book_id=%s reason=exclude_keyword keyword=%s", id, kw)
		return nil
	}
	categoryIDs := v220CategoryIDList(book.Categories)
	categoryID := ""
	if len(categoryIDs) > 0 {
		categoryID = categoryIDs[0]
	}
	actors := make([]string, 0, len(book.Actors))
	for _, a := range book.Actors {
		actors = append(actors, a.Name)
	}
	if err := s.saveDramaBook(ctx, dramaBook{
		ID:           id,
		Title:        book.Title,
		ChapterCount: 1,
		ReadCount:    book.ReadCount,
		Score:        book.Score.String(),
		VipFree:      true,
		SourceStatus: 1,
		CategoryID:   categoryID,
		CategoryIDs:  categoryIDs,
		CoverURL:     firstNonEmpty(book.Cover, book.CoverURL),
		Description:  book.Desc,
		Tags:         book.Tags,
		Actors:       actors,
		Duration:     book.Duration.String(),
	}); err != nil {
		return err
	}
	if err := s.saveDramaEpisode(ctx, id, id, "正片", 1, true, dramaplay.Ref{Resolver: XJMHDramaResolver, ID: id, Ep: 1}); err != nil {
		return err
	}
	printCollectLog("视频短剧已保存：book_id=%s title=%s", id, book.Title)
	return nil
}

func (s *Service) fetchXJMHVideo(ctx context.Context, id string) (xjmhVideoBook, error) {
	var resp xjmhVideoDetailResp
	if err := s.client.PostJSON(ctx, "/user/video", map[string]string{"id": id}, &resp); err != nil {
		return xjmhVideoBook{}, err
	}
	if resp.Code != 0 && resp.Code != 200 {
		return xjmhVideoBook{}, fmt.Errorf("/user/video returned code %d: %s", resp.Code, resp.Error)
	}
	return resp.Data.Book, nil
}
