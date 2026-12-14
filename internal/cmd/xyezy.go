package cmd

import (
	"context"
	"database/sql"
	"net/http"
	"time"

	"maccms_spider/internal/article"
	"maccms_spider/internal/config"
	"maccms_spider/internal/spider"
	assetstorage "maccms_spider/internal/storage"
)

// runStartXyezy 采集星夜资源站（type=drama，ID 前缀 xye_），接口请求遵守 robots.txt 与站点要求的 5 秒间隔。
func runStartXyezy(ctx context.Context, conn *sql.DB, cfg config.Config) error {
	timeout := time.Duration(cfg.API.TimeoutSecs) * time.Second
	service, err := spider.NewXyezyDramaService(conn, article.NewFetcher(timeout, articleUserAgent(cfg)), cfg.Spider, cfg.API.Drama)
	if err != nil {
		return err
	}
	// 封面为普通图片地址，以普通 GET 下载（不带 xjmh 的来源请求头）。
	fetcher := spider.PlainFetcher{Client: &http.Client{Timeout: timeout}, UserAgent: articleUserAgent(cfg)}
	store, err := assetstorage.NewStore(cfg.Storage, fetcher)
	if err != nil {
		return err
	}
	downloader := spider.NewCoverDownloader(conn, store, spider.CoverDownloaderConfig{
		Workers:   cfg.Storage.AsyncWorkers,
		QueueSize: cfg.Storage.QueueSize,
	})
	defer downloader.Close()
	service.SetContentStore(store)
	service.SetCoverDownloader(downloader)
	return runStartScheduler(ctx, service)
}
