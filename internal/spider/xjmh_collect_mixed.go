package spider

import "context"

// collectV220BooksMixed 按页交替采集 comic 与 novel，避免漫画目录过大时长时间采不到小说。
func (s *Service) collectV220BooksMixed(ctx context.Context, incremental bool) error {
	mode := "完整"
	if incremental {
		mode = "增量"
	}
	printCollectLog("混合作品采集开始：mode=%s types=comic,novel", mode)

	runners := []struct {
		typ   string
		page  int
		done  bool
		total int
	}{
		{typ: "comic", page: 1},
		{typ: "novel", page: 1},
	}

	for {
		active := false
		for i := range runners {
			r := &runners[i]
			if r.done {
				continue
			}
			active = true

			list, pageDone, err := s.fetchV220BookListPage(ctx, r.typ, r.page, incremental)
			if err != nil {
				if incremental {
					printCollectError("增量作品分页失败：type=%s page=%d err=%v", r.typ, r.page, err)
					if ctxErr := ctx.Err(); ctxErr != nil {
						return ctxErr
					}
					r.done = true
					continue
				}
				return err
			}

			r.total += s.processV220BookListPage(ctx, r.typ, list, incremental)
			if pageDone {
				if incremental {
					printCollectLog("增量作品采集完成：type=%s count=%d", r.typ, r.total)
				} else {
					printCollectLog("作品采集完成：type=%s count=%d", r.typ, r.total)
				}
				r.done = true
			} else {
				r.page++
			}
		}
		if !active {
			break
		}
	}

	printCollectLog("混合作品采集完成：mode=%s", mode)
	return nil
}
