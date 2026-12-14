package spider

import "context"

func (s *Service) fetchV220BookListPage(ctx context.Context, typ string, page int, incremental bool) (v220SearchCategoryResp, bool, error) {
	if incremental {
		printCollectLog("增量作品分页开始：type=%s page=%d", typ, page)
	} else {
		printCollectLog("作品分页开始：type=%s page=%d", typ, page)
	}

	var list v220SearchCategoryResp
	req := v220SearchCategoryReq{
		Search: v220SearchFilters{},
		Type:   typ,
		Page:   page,
	}
	if err := s.client.PostJSON(ctx, "/index/searchCategory", req, &list); err != nil {
		if incremental {
			return list, true, err
		}
		printCollectError("作品分页失败：type=%s page=%d err=%v", typ, page, err)
		return list, false, err
	}

	if incremental {
		printCollectLog("增量作品分页完成：type=%s page=%d count=%d has_more=%t last_page=%d", typ, page, len(list.Data), list.HasMore, list.LastPage)
	} else {
		printCollectLog("作品分页完成：type=%s page=%d count=%d has_more=%t last_page=%d", typ, page, len(list.Data), list.HasMore, list.LastPage)
	}

	if len(list.Data) == 0 {
		if incremental {
			printCollectLog("增量作品采集停止：type=%s reason=empty_page", typ)
		} else {
			printCollectLog("作品采集停止：type=%s reason=empty_page", typ)
		}
		return list, true, nil
	}

	done := !list.HasMore || (list.LastPage > 0 && page >= list.LastPage)
	if done {
		if incremental {
			printCollectLog("增量作品采集停止：type=%s reason=no_more page=%d has_more=%t last_page=%d", typ, page, list.HasMore, list.LastPage)
		} else {
			printCollectLog("作品采集停止：type=%s reason=no_more page=%d has_more=%t last_page=%d", typ, page, list.HasMore, list.LastPage)
		}
	}
	return list, done, nil
}

func (s *Service) processV220BookListPage(ctx context.Context, typ string, list v220SearchCategoryResp, incremental bool) int {
	count := 0
	for _, item := range list.Data {
		if item.ID.OID == "" {
			if incremental {
				printCollectLog("增量作品跳过：type=%s reason=empty_id title=%s", typ, item.Title)
			} else {
				printCollectLog("作品跳过：type=%s reason=empty_id title=%s", typ, item.Title)
			}
			continue
		}

		if incremental {
			state, err := s.localBookState(ctx, typ, item.ID.OID)
			if err != nil {
				printCollectError("增量作品本地状态读取失败：type=%s book_id=%s err=%v", typ, item.ID.OID, err)
				continue
			}
			missingContent := false
			if state.exists && typ == "novel" {
				// 已完结小说若仍有正文为空的章节（历史下载失败），不能跳过，需补采正文。
				missing, err := s.localBookMissingContent(ctx, typ, item.ID.OID)
				if err != nil {
					printCollectError("增量作品正文状态读取失败：type=%s book_id=%s err=%v", typ, item.ID.OID, err)
				}
				missingContent = missing
			}
			if state.exists && state.sourceStatus == 1 && !missingContent {
				printCollectLog("增量作品跳过：type=%s book_id=%s reason=completed", typ, item.ID.OID)
				continue
			}
			if s.skipPaidOnlyV220Book(ctx, typ, item.ID.OID) {
				continue
			}
			if err := s.saveV220Book(ctx, typ, item); err != nil {
				printCollectError("%s %s 增量采集失败：%v", typ, item.ID.OID, err)
				continue
			}
			printCollectLog("增量作品已保存：type=%s book_id=%s title=%s chapter_count=%d", typ, item.ID.OID, item.Title, item.ChapterCount)
			shouldCollectChapters := !state.exists || item.Status == 1 || item.ChapterCount > state.chapterCount || missingContent
			if s.cfg.FetchChapters && shouldCollectChapters {
				if err := s.collectV220MissingChapters(ctx, typ, item.ID.OID); err != nil {
					printCollectError("%s %s 增量章节采集失败：%v", typ, item.ID.OID, err)
				}
			}
			count++
			continue
		}

		if s.skipPaidOnlyV220Book(ctx, typ, item.ID.OID) {
			continue
		}
		if err := s.saveV220Book(ctx, typ, item); err != nil {
			printCollectError("%s %s 采集失败：%v", typ, item.ID.OID, err)
			continue
		}
		printCollectLog("作品已保存：type=%s book_id=%s title=%s chapter_count=%d", typ, item.ID.OID, item.Title, item.ChapterCount)
		if s.cfg.FetchChapters {
			if err := s.collectV220Chapters(ctx, typ, item.ID.OID, ""); err != nil {
				printCollectError("%s %s 章节采集失败：%v", typ, item.ID.OID, err)
			}
		}
		count++
	}
	return count
}
