package spider

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"sync"
	"time"

	"maccms_spider/internal/config"
	"maccms_spider/internal/storage"
)

// Service 编排源站请求、数据入库和采集日志。
type Service struct {
	db                  *sql.DB
	client              *Client
	cfg                 config.SpiderConfig
	source              config.SourceConfig
	covers              *CoverDownloader
	content             storage.Store
	imageRetryBaseDelay time.Duration
	drama               config.DramaConfig
	dramaFilter         dramaFilter
	runMu               sync.Mutex
	running             bool
}

// NewService 组合数据库、源站客户端和采集配置。
func NewService(db *sql.DB, client *Client, cfg config.SpiderConfig, source ...config.SourceConfig) *Service {
	service := &Service{db: db, client: client, cfg: cfg, imageRetryBaseDelay: defaultImageRetryBaseDelay}
	if len(source) > 0 {
		service.source = source[0]
	}
	return service
}

func (s *Service) SetCoverDownloader(downloader *CoverDownloader) {
	s.covers = downloader
}

func (s *Service) SetContentStore(store storage.Store) {
	s.content = store
}

// SetDramaConfig 设置短剧采集配置（过滤关键词、xjmh 视频采集开关）。
func (s *Service) SetDramaConfig(cfg config.DramaConfig) {
	s.drama = cfg
	s.dramaFilter = newDramaFilter(cfg.ExcludeKeywords)
}

// Start 按当前配置执行一轮完整采集。
func (s *Service) Start(ctx context.Context) error {
	return s.runExclusive(ctx, "完整", func(ctx context.Context) error {
		return s.start(ctx, false)
	})
}

func (s *Service) StartIncremental(ctx context.Context) error {
	return s.runExclusive(ctx, "增量", func(ctx context.Context) error {
		return s.start(ctx, true)
	})
}

func (s *Service) runExclusive(ctx context.Context, mode string, run func(context.Context) error) error {
	s.runMu.Lock()
	if s.running {
		s.runMu.Unlock()
		return nil
	}
	s.running = true
	s.runMu.Unlock()

	defer func() {
		s.runMu.Lock()
		s.running = false
		s.runMu.Unlock()
	}()
	return run(ctx)
}

func (s *Service) start(ctx context.Context, incremental bool) error {
	fmt.Println("[采集] 登录源站开始")
	if err := s.ensureLogin(ctx); err != nil {
		return err
	}
	mode := "完整"
	if incremental {
		mode = "增量"
	}
	if err := s.insertLog(ctx, fmt.Sprintf("采集服务启动：mode=%s", mode), 1); err != nil {
		return err
	}
	var cfg siteConfig
	if err := s.client.PostJSON(ctx, "/index/getConfig", map[string]any{}, &cfg); err != nil {
		// 站点配置失败不阻断主采集流程。
		printCollectError("站点配置获取失败：%v", err)
	} else if err := s.saveCategories(ctx, cfg); err != nil {
		return err
	} else if err := s.saveXJMHDramaCategories(ctx, cfg); err != nil {
		return err
	}
	// 按页交替采集 comic / novel，避免漫画目录过大时长时间采不到小说。
	if err := s.collectV220BooksMixed(ctx, incremental); err != nil {
		return err
	}
	// VIP 免费视频按短剧（type=drama）入库。
	if err := s.collectXJMHDramas(ctx, incremental); err != nil {
		return err
	}
	return s.insertLog(ctx, fmt.Sprintf("采集服务完成一轮采集：mode=%s", mode), 1)
}

func (s *Service) ensureLogin(ctx context.Context) error {
	// 源站接口需要登录 token，缺少账号密码时直接返回可诊断错误。
	if s.source.Username == "" || s.source.Password == "" {
		return fmt.Errorf("api.cj_user_name and api.cj_pwd are required")
	}
	return s.client.Login(ctx, s.source.Username, s.source.Password)
}

func (s *Service) saveCategories(ctx context.Context, cfg siteConfig) error {
	// 当前项目只落库 comic 和 novel 分类，忽略 video/cartoon 等其它类型。
	for _, item := range append(cfg.Categories.Comic, cfg.Categories.Novel...) {
		if item.ID.OID == "" || item.Type == "" {
			continue
		}
		if item.Type != "comic" && item.Type != "novel" {
			continue
		}
		if _, err := s.db.ExecContext(ctx, `INSERT INTO xjmh_category
			(id, type, create_time, update_time, category_name, sort, status)
			VALUES (?, ?, NOW(), NOW(), ?, ?, 1)
			ON DUPLICATE KEY UPDATE type=VALUES(type), category_name=VALUES(category_name), sort=VALUES(sort), update_time=NOW()`,
			item.ID.OID, item.Type, item.Name, item.Sort); err != nil {
			return err
		}
	}
	return nil
}

type localBookState struct {
	exists       bool
	chapterCount int
	sourceStatus int
}

func (s *Service) localBookState(ctx context.Context, typ, id string) (localBookState, error) {
	var state localBookState
	err := s.db.QueryRowContext(ctx, `SELECT chapter_count, source_status FROM xjmh_book WHERE type = ? AND id = ?`, typ, id).
		Scan(&state.chapterCount, &state.sourceStatus)
	if errors.Is(err, sql.ErrNoRows) {
		return state, nil
	}
	if err != nil {
		return state, err
	}
	state.exists = true
	return state, nil
}

func (s *Service) localChapterExists(ctx context.Context, typ, id string) (bool, error) {
	var count int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM xjmh_chapter WHERE type = ? AND id = ?`, typ, id).Scan(&count); err != nil {
		return false, err
	}
	return count > 0, nil
}

// novelContentRetryableSQL 匹配「需补采正文」的小说章节：正文为空，且源站下发过正文地址（下载失败）或章节免费。
// 付费章节（need_gold=2/3）源站不下发正文地址，重采也拿不到，不能算作缺失，否则每轮增量都会重请求全部付费章节。
const novelContentRetryableSQL = `(content IS NULL OR content = '') AND ((source_content IS NOT NULL AND source_content <> '') OR need_gold = 1)`

// localChapterHasContent 报告章节是否无需再采正文：已有落盘正文，或是源站未下发正文的付费章节。
// 正文下载失败的章节需在后续采集中重试。
func (s *Service) localChapterHasContent(ctx context.Context, typ, id string) (bool, error) {
	var count int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM xjmh_chapter WHERE type = ? AND id = ? AND NOT (`+novelContentRetryableSQL+`)`, typ, id).Scan(&count); err != nil {
		return false, err
	}
	return count > 0, nil
}

// localBookMissingContent 报告作品是否存在需补采正文的章节（下载失败待补采，付费章节不计）。
func (s *Service) localBookMissingContent(ctx context.Context, typ, bookID string) (bool, error) {
	var count int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM xjmh_chapter WHERE type = ? AND book_id = ? AND `+novelContentRetryableSQL, typ, bookID).Scan(&count); err != nil {
		return false, err
	}
	return count > 0, nil
}

func (s *Service) saveV220Chapter(ctx context.Context, item v220ChapterItem) error {
	// 章节入库时把源站免费标记映射到本地 need_gold 枚举。
	// content 为空（本次下载失败）时保留库中已有正文/图片，避免重采失败把历史成功数据清空。
	needGold := v220NeedGold(item)
	score := nullableFlexString(item.Score)
	sourceCoverURL := item.SourceCoverURL
	if item.Type == "comic" {
		sourceCoverURL = item.Cover
	}
	_, err := s.db.ExecContext(ctx, `INSERT INTO xjmh_chapter
		(id, type, create_time, update_time, chapter_name, book_id, source_cover_url, cover_url, source_content, content,
		free_flag, vip_free, free, need_gold, score, flag, fill, sequence, sort, status)
		VALUES (?, ?, NOW(), NOW(), ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 1)
		ON DUPLICATE KEY UPDATE update_time=NOW(), chapter_name=VALUES(chapter_name), book_id=VALUES(book_id),
		source_cover_url=VALUES(source_cover_url), cover_url=COALESCE(VALUES(cover_url), cover_url),
		source_content=VALUES(source_content), content=COALESCE(VALUES(content), content),
		free_flag=VALUES(free_flag), vip_free=VALUES(vip_free), free=VALUES(free), need_gold=VALUES(need_gold),
		score=VALUES(score), flag=VALUES(flag), fill=VALUES(fill), sequence=VALUES(sequence), sort=VALUES(sort)`,
		item.ID.OID, item.Type, item.Title, item.BookID.OID, nullableText(sourceCoverURL), nil, nullableText(item.SourceContent), nullableText(item.Content),
		item.FreeFlag, item.VipFree, item.Free, needGold, score, item.Flag, item.Fill, item.Sequence, item.Sequence)
	if err != nil {
		return err
	}
	if item.Type == "comic" {
		s.enqueueChapterCover(item.Type, item.ID.OID, item.BookID.OID, sourceCoverURL)
	}
	return nil
}

func (s *Service) enqueueBookCover(typ, id, sourceURL string) {
	if s.covers == nil || sourceURL == "" || id == "" {
		return
	}
	if err := s.covers.Enqueue(coverJob{
		kind:      storage.KindBookCover,
		typ:       typ,
		id:        id,
		bookID:    id,
		sourceURL: sourceURL,
	}); err != nil {
		printCollectError("封面下载入队失败：type=%s id=%s err=%v", typ, id, err)
	}
}

func (s *Service) enqueueChapterCover(typ, id, bookID, sourceURL string) {
	if s.covers == nil || sourceURL == "" || id == "" || bookID == "" {
		return
	}
	if err := s.covers.Enqueue(coverJob{
		kind:      storage.KindChapterCover,
		typ:       typ,
		id:        id,
		bookID:    bookID,
		chapterID: id,
		sourceURL: sourceURL,
	}); err != nil {
		printCollectError("章节封面下载入队失败：type=%s chapter_id=%s err=%v", typ, id, err)
	}
}

func nullableText(text string) any {
	if text == "" {
		return nil
	}
	return text
}

func nullableFlexString(value flexString) any {
	// 空字符串写入 NULL，避免把未知评分误存成有效空文本。
	text := value.String()
	if text == "" {
		return nil
	}
	return text
}

func v220NeedGold(item v220ChapterItem) int {
	// 本地约定：1 免费，2 付费，3 VIP 免费。
	if item.FreeFlag || item.Free {
		return 1
	}
	if item.VipFree {
		return 3
	}
	return 2
}

func (s *Service) insertLog(ctx context.Context, content string, status int) error {
	if status == 2 {
		fmt.Printf("[采集][ERROR] %s\n", content)
	} else {
		fmt.Printf("[采集] %s\n", content)
	}
	// 日志表 id 没有自增约束，使用纳秒时间戳生成简单唯一值。
	var count int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM app_cj_log`).Scan(&count); err != nil {
		return err
	}
	if count >= 10000 {
		if _, err := s.db.ExecContext(ctx, `DELETE FROM app_cj_log`); err != nil {
			return err
		}
	}
	_, err := s.db.ExecContext(ctx, `INSERT INTO app_cj_log (id, content, create_time, status) VALUES (?, ?, NOW(), ?)`,
		fmt.Sprintf("%d", time.Now().UnixNano()), content, status)
	return err
}

func printCollectLog(format string, args ...any) {
	fmt.Printf("[采集] "+format+"\n", args...)
}

func printCollectError(format string, args ...any) {
	fmt.Printf("[采集][ERROR] "+format+"\n", args...)
}
