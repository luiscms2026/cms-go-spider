package spider

import "context"

// saveV220Comic 将源站漫画条目转换为本地书籍记录。
func (s *Service) saveV220Comic(ctx context.Context, item v220ListItem) error {
	categoryIDs := v220CategoryIDList(item.CategoryIDs)
	categoryID := ""
	if len(categoryIDs) > 0 {
		categoryID = categoryIDs[0]
	}
	sourceCoverURL := firstNonEmpty(item.Cover, item.SourceCoverURL, item.CoverPortSmall)
	if err := s.upsertComic(ctx, item.ID.OID, item.Type, item.Title, item.ChapterCount, item.ReadCount, item.Score.String(),
		item.VipFree, item.Status, categoryID, categoryIDs, item.CoverPortSmall, sourceCoverURL, nil); err != nil {
		return err
	}
	s.enqueueBookCover(item.Type, item.ID.OID, sourceCoverURL)
	return nil
}

func (s *Service) upsertComic(ctx context.Context, id, sourceType, title string, chapterCount int, readCount, score string, vipFree bool, sourceStatus int, categoryID string, categoryIDs []string, coverPortSmall, sourceCoverURL string, coverURL any) error {
	// 同一个源站 id 重复采集时更新可变字段，保留原创建时间。
	_, err := s.db.ExecContext(ctx, `INSERT INTO xjmh_book
		(id, type, create_time, update_time, title, chapter_count, read_count, score, vip_free, source_status, category_id, category_ids, cover_port_small, source_cover_url, cover_url)
		VALUES (?, ?, NOW(), NOW(), ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON DUPLICATE KEY UPDATE update_time=NOW(), type=VALUES(type), title=VALUES(title),
		chapter_count=VALUES(chapter_count), read_count=VALUES(read_count), score=VALUES(score), vip_free=VALUES(vip_free),
		source_status=VALUES(source_status), category_id=VALUES(category_id), category_ids=VALUES(category_ids),
		cover_port_small=VALUES(cover_port_small), source_cover_url=VALUES(source_cover_url), cover_url=COALESCE(VALUES(cover_url), cover_url)`,
		id, sourceType, title, chapterCount, readCount, score, vipFree, sourceStatus, categoryID, marshalStringList(categoryIDs),
		coverPortSmall, sourceCoverURL, coverURL)
	return err
}
