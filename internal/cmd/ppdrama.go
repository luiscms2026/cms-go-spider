package cmd

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"os"
	"sync"
	"time"

	"maccms_spider/internal/config"
	collecthttp "maccms_spider/internal/http"
	"maccms_spider/internal/spider"
	assetstorage "maccms_spider/internal/storage"
)

// newPPDramaService 按配置创建 PP短剧采集服务，并挂载封面下载（使用 PP短剧客户端下载以还原混淆图片）。
func newPPDramaService(conn *sql.DB, cfg config.Config, source config.SourceConfig) (*spider.PPDramaService, *spider.CoverDownloader, error) {
	client := spider.NewPPDramaClient(source.URL, source.BackupURLs, time.Duration(cfg.API.TimeoutSecs)*time.Second, source.PPDrama)
	service := spider.NewPPDramaService(conn, client, cfg.Spider)
	service.SetDramaConfig(cfg.API.Drama)
	store, err := assetstorage.NewStore(cfg.Storage, client)
	if err != nil {
		return nil, nil, err
	}
	downloader := spider.NewCoverDownloader(conn, store, spider.CoverDownloaderConfig{
		Workers:   cfg.Storage.AsyncWorkers,
		QueueSize: cfg.Storage.QueueSize,
	})
	service.SetContentStore(store)
	service.SetCoverDownloader(downloader)
	return service, downloader, nil
}

func runStartPPDrama(ctx context.Context, conn *sql.DB, cfg config.Config, source config.SourceConfig) error {
	service, downloader, err := newPPDramaService(conn, cfg, source)
	if err != nil {
		return err
	}
	defer downloader.Close()
	return runStartScheduler(ctx, service)
}

func runServePPDrama(ctx context.Context, conn *sql.DB, cfg config.Config, source config.SourceConfig) error {
	service, downloader, err := newPPDramaService(conn, cfg, source)
	if err != nil {
		return err
	}
	defer downloader.Close()
	server := &http.Server{
		Addr:    cfg.Server.Addr,
		Handler: collecthttp.NewHandler(service),
	}
	go func() {
		<-ctx.Done()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = server.Shutdown(shutdownCtx)
	}()
	fmt.Printf("HTTP 服务已启动: %s source=%s\n", cfg.Server.Addr, source.Type)
	if err := server.ListenAndServe(); err != nil && err != http.ErrServerClosed {
		return err
	}
	return nil
}

func unsupportedForSource(command Command, source config.SourceConfig) error {
	return fmt.Errorf("%s is not supported for api.source=%s", command, source.Type)
}

type namedTask struct {
	name string
	run  func(context.Context) error
}

// runConcurrently 并发运行多个采集源；某个源出错只记录日志，不中断其他源，全部结束后汇总返回错误。
func runConcurrently(ctx context.Context, tasks ...namedTask) error {
	var (
		wg   sync.WaitGroup
		mu   sync.Mutex
		errs []error
	)
	for _, task := range tasks {
		wg.Add(1)
		go func(task namedTask) {
			defer wg.Done()
			if err := task.run(ctx); err != nil {
				fmt.Fprintf(os.Stderr, "[%s] 运行失败: %v\n", task.name, err)
				mu.Lock()
				errs = append(errs, fmt.Errorf("%s: %w", task.name, err))
				mu.Unlock()
			}
		}(task)
	}
	wg.Wait()
	return errors.Join(errs...)
}
