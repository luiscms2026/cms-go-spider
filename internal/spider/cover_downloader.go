package spider

import (
	"context"
	"database/sql"
	"fmt"
	"sync"

	"maccms_spider/internal/storage"
)

type coverStore interface {
	SaveFromURL(context.Context, storage.SaveRequest) (string, error)
}

type CoverDownloaderConfig struct {
	Workers   int
	QueueSize int
}

type coverJob struct {
	kind      string
	typ       string
	id        string
	bookID    string
	chapterID string
	sourceURL string
}

type CoverDownloader struct {
	db     *sql.DB
	store  coverStore
	jobs   chan coverJob
	ctx    context.Context
	cancel context.CancelFunc
	wg     sync.WaitGroup
	mu     sync.Mutex
	closed bool
}

func NewCoverDownloader(db *sql.DB, store coverStore, cfg CoverDownloaderConfig) *CoverDownloader {
	if cfg.Workers <= 0 {
		cfg.Workers = 2
	}
	if cfg.QueueSize <= 0 {
		cfg.QueueSize = 1000
	}
	ctx, cancel := context.WithCancel(context.Background())
	d := &CoverDownloader{
		db:     db,
		store:  store,
		jobs:   make(chan coverJob, cfg.QueueSize),
		ctx:    ctx,
		cancel: cancel,
	}
	for i := 0; i < cfg.Workers; i++ {
		go d.worker()
	}
	return d
}

func (d *CoverDownloader) Enqueue(job coverJob) error {
	if d == nil || d.store == nil {
		return nil
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.closed {
		return fmt.Errorf("cover downloader is closed")
	}
	if job.sourceURL == "" || job.id == "" || job.bookID == "" {
		return nil
	}
	if job.kind == storage.KindChapterCover && job.chapterID == "" {
		return nil
	}
	d.wg.Add(1)
	select {
	case d.jobs <- job:
		return nil
	default:
		d.wg.Done()
		return fmt.Errorf("cover download queue is full")
	}
}

func (d *CoverDownloader) Wait(ctx context.Context) error {
	done := make(chan struct{})
	go func() {
		d.wg.Wait()
		close(done)
	}()
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (d *CoverDownloader) Close() {
	if d == nil {
		return
	}
	d.mu.Lock()
	if d.closed {
		d.mu.Unlock()
		return
	}
	d.closed = true
	d.cancel()
	close(d.jobs)
	d.mu.Unlock()
	_ = d.Wait(context.Background())
}

func (d *CoverDownloader) worker() {
	for job := range d.jobs {
		d.handle(job)
		d.wg.Done()
	}
}

func (d *CoverDownloader) handle(job coverJob) {
	path, err := d.store.SaveFromURL(d.ctx, storage.SaveRequest{
		SourceURL: job.sourceURL,
		Kind:      job.kind,
		BookID:    job.bookID,
		ChapterID: job.chapterID,
	})
	if err != nil {
		printCollectError("封面下载失败：type=%s id=%s source=%s err=%v", job.typ, job.id, maskSensitiveText(job.sourceURL), err)
		return
	}
	if path == "" {
		return
	}
	if err := d.updateCoverURL(d.ctx, job, path); err != nil {
		printCollectError("封面路径更新失败：type=%s id=%s path=%s err=%v", job.typ, job.id, path, err)
	}
}

func (d *CoverDownloader) updateCoverURL(ctx context.Context, job coverJob, path string) error {
	switch job.kind {
	case storage.KindBookCover:
		_, err := d.db.ExecContext(ctx, `UPDATE xjmh_book SET cover_url = ?, update_time = NOW() WHERE type = ? AND id = ?`,
			path, job.typ, job.id)
		return err
	case storage.KindChapterCover:
		_, err := d.db.ExecContext(ctx, `UPDATE xjmh_chapter SET cover_url = ?, update_time = NOW() WHERE type = ? AND id = ?`,
			path, job.typ, job.id)
		return err
	default:
		return fmt.Errorf("unsupported cover job kind: %s", job.kind)
	}
}
