package spider

import (
	"context"
	"fmt"
)

// skipPaidOnlyV220Book 报告作品是否应跳过入库：源站全部章节均为付费（无免费/VIP免费章节）。
// 付费章节不采集，这类作品入库后只剩作品记录和封面，MacCMS 会导入为空作品。
// 本地已有章节的作品不再请求源站；源站请求失败时按原逻辑入库，避免因网络抖动漏采。
func (s *Service) skipPaidOnlyV220Book(ctx context.Context, typ, bookID string) bool {
	if !s.cfg.FetchChapters {
		return false
	}
	var local int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM xjmh_chapter WHERE type = ? AND book_id = ?`, typ, bookID).Scan(&local); err != nil {
		printCollectError("作品本地章节数读取失败：type=%s book_id=%s err=%v", typ, bookID, err)
		return false
	}
	if local > 0 {
		return false
	}
	accessible, err := s.v220BookHasAccessibleChapters(ctx, bookID)
	if err != nil {
		printCollectError("作品付费检查失败：type=%s book_id=%s err=%v", typ, bookID, err)
		return false
	}
	if !accessible {
		printCollectLog("作品跳过：type=%s book_id=%s reason=all_chapters_paid", typ, bookID)
	}
	return !accessible
}

// v220BookHasAccessibleChapters 翻页查找源站章节列表，找到第一个免费/VIP免费章节即返回 true。
func (s *Service) v220BookHasAccessibleChapters(ctx context.Context, bookID string) (bool, error) {
	pageSize := s.cfg.ChapterPageSize
	if pageSize <= 0 {
		pageSize = 100
	}
	for page := 1; ; page++ {
		var list v220ChapterListResp
		req := v220ChapterListReq{BookID: bookID, Page: page, PageSize: pageSize}
		if err := s.client.PostJSON(ctx, "/user/chapter_list_page", req, &list); err != nil {
			return false, err
		}
		if list.Code != 0 && list.Code != 200 {
			return false, fmt.Errorf("chapter_list_page returned code %d: %s", list.Code, list.Error)
		}
		for _, item := range list.Data.Data {
			if v220ChapterAccessible(item) {
				return true, nil
			}
		}
		if len(list.Data.Data) == 0 || !list.Data.HasMore || (list.Data.LastPage > 0 && page >= list.Data.LastPage) {
			return false, nil
		}
	}
}
