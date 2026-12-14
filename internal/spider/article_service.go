package spider

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"time"

	"maccms_spider/internal/article"
	"maccms_spider/internal/config"
	"maccms_spider/internal/storage"
)

// articleType 为文章来源入库的内容类型：按小说保存，经 OpenAPI /api/provide/art 输出给 MacCMS。
const articleType = "novel"

// articleIDPrefix 用于区分文章来源的作品/分类 ID：XJMH 为 24 位十六进制 ObjectId、PP短剧为纯数字，
// 带下划线前缀的 ID 不会被 purge-paid / recollect-novels 按 XJMH 规则处理。
const articleIDPrefix = "art_"

// ArticleService 采集普通文章站点：每篇文章写入 xjmh_book（type=novel）并生成唯一一个章节，
// 正文 HTML 通过内容存储落盘到 xjmh_chapter.content，来源写入 xjmh_category。
// 复用 Service 的入库、日志、封面下载与互斥运行逻辑。
type ArticleService struct {
	*Service
	collector *article.Collector
	sources   []config.ArticleSource
	now       func() time.Time
}

// NewArticleService 组合数据库、文章抓取器和已启用的来源。
func NewArticleService(db *sql.DB, getter article.Getter, cfg config.SpiderConfig, sources []config.ArticleSource) *ArticleService {
	s := &ArticleService{
		Service: NewService(db, nil, cfg),
		sources: sources,
		now:     time.Now,
	}
	s.collector = &article.Collector{Get: getter, Store: s, Log: os.Stdout}
	return s
}

// Start 执行一轮完整采集：重新抓取列表页上的全部文章并更新正文。
func (s *ArticleService) Start(ctx context.Context) error {
	return s.runExclusive(ctx, "完整", func(ctx context.Context) error {
		return s.start(ctx, false)
	})
}

// StartIncremental 执行一轮增量采集：跳过已入库的文章，只采集新文章。
func (s *ArticleService) StartIncremental(ctx context.Context) error {
	return s.runExclusive(ctx, "增量", func(ctx context.Context) error {
		return s.start(ctx, true)
	})
}

func (s *ArticleService) start(ctx context.Context, incremental bool) error {
	mode := "完整"
	s.collector.Skip = nil
	if incremental {
		mode = "增量"
		s.collector.Skip = s.exists
	}
	if err := s.insertLog(ctx, fmt.Sprintf("采集服务启动：mode=%s source=article", mode), 1); err != nil {
		return err
	}
	for i, src := range s.sources {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err := s.saveArticleCategory(ctx, src, i); err != nil {
			return err
		}
		printCollectLog("文章采集开始：mode=%s source=%s url=%s", mode, src.Name, src.URL)
		res, err := s.collector.Collect(ctx, src)
		if err != nil {
			// 单个来源失败（列表页不可用等）不影响其他来源。
			if logErr := s.insertLog(ctx, fmt.Sprintf("文章来源采集失败：source=%s err=%v", src.Name, err), 2); logErr != nil {
				return logErr
			}
			continue
		}
		printCollectLog("文章采集完成：mode=%s %s", mode, res)
	}
	return s.insertLog(ctx, fmt.Sprintf("采集服务完成一轮采集：mode=%s source=article", mode), 1)
}

// exists 判断文章是否已入库；源站有封面而本地封面缺失（下载失败）时视为未入库，重采以重新下载封面。
func (s *ArticleService) exists(ctx context.Context, src config.ArticleSource, path string) (bool, error) {
	var cover, sourceCover sql.NullString
	err := s.db.QueryRowContext(ctx, `SELECT cover_url, source_cover_url FROM xjmh_book WHERE type = ? AND id = ?`,
		articleType, articleBookID(src.Name, path)).Scan(&cover, &sourceCover)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return cover.String != "" || sourceCover.String == "", nil
}

// Save 实现 article.Store：正文先落盘，再写作品与章节，避免出现无正文的章节被 recollect-novels 误判。
func (s *ArticleService) Save(ctx context.Context, src config.ArticleSource, pageURL, path string, item article.Item) error {
	bookID := articleBookID(src.Name, path)
	chapterID := bookID + "_1"
	content := item.Content
	if s.content != nil {
		stored, err := s.content.SavePlaintext(ctx, storage.SaveRequest{
			Kind:      storage.KindNovelContent,
			BookID:    bookID,
			ChapterID: chapterID,
		}, []byte(item.Content))
		if err != nil {
			return fmt.Errorf("正文保存失败: %w", err)
		}
		content = stored
	}
	categoryID := articleCategoryID(src.Name)
	_, err := s.db.ExecContext(ctx, `INSERT INTO xjmh_book
		(id, type, create_time, update_time, title, chapter_count, read_count, score, vip_free, source_status, category_id, category_ids, source_cover_url, cover_url)
		VALUES (?, ?, NOW(), NOW(), ?, 1, NULL, NULL, 0, 1, ?, ?, ?, NULL)
		ON DUPLICATE KEY UPDATE update_time=NOW(), title=VALUES(title), chapter_count=VALUES(chapter_count),
		source_status=VALUES(source_status), category_id=VALUES(category_id), category_ids=VALUES(category_ids),
		source_cover_url=VALUES(source_cover_url)`,
		bookID, articleType, item.Title, categoryID, marshalStringList([]string{categoryID}), nullableText(item.Image))
	if err != nil {
		return err
	}
	s.enqueueBookCover(articleType, bookID, item.Image)
	if err := s.saveV220Chapter(ctx, v220ChapterItem{
		ID:            oid{OID: chapterID},
		BookID:        oid{OID: bookID},
		Type:          articleType,
		Title:         item.Title,
		FreeFlag:      true,
		Free:          true,
		Sequence:      1,
		Flag:          "免费",
		SourceContent: pageURL,
		Content:       content,
	}); err != nil {
		return err
	}
	printCollectLog("文章已保存：source=%s book_id=%s title=%s", src.Name, bookID, item.Title)
	return nil
}

// saveArticleCategory 把来源写入 xjmh_category（type=novel），分类名取 category，未设置时取 name。
func (s *ArticleService) saveArticleCategory(ctx context.Context, src config.ArticleSource, index int) error {
	name := src.Category
	if name == "" {
		name = src.Name
	}
	_, err := s.db.ExecContext(ctx, `INSERT INTO xjmh_category
		(id, type, create_time, update_time, category_name, sort, status)
		VALUES (?, ?, NOW(), NOW(), ?, ?, 1)
		ON DUPLICATE KEY UPDATE category_name=VALUES(category_name), sort=VALUES(sort), update_time=NOW()`,
		articleCategoryID(src.Name), articleType, name, 1000+index)
	return err
}

// articleBookID 由来源名与 URL 路径生成稳定作品 ID（源站轮换域名时不变）。
func articleBookID(source, path string) string {
	return articleIDPrefix + shortHash(source+"\x00"+path, 20)
}

func articleCategoryID(source string) string {
	return articleIDPrefix + shortHash(source, 12)
}

func shortHash(s string, n int) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])[:n]
}
