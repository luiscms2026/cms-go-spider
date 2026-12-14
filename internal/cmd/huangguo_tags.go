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

// runStartHuangguoTags 采集黄果短剧官网标签页（type=drama，ID 前缀 hgt_），抓取遵守 robots.txt 与每站点抓取间隔。
func runStartHuangguoTags(ctx context.Context, conn *sql.DB, cfg config.Config) error {
	timeout := time.Duration(cfg.API.TimeoutSecs) * time.Second
	service, err := spider.NewHuangguoTagsDramaService(conn, article.NewFetcher(timeout, articleUserAgent(cfg)), cfg.Spider, cfg.API.Drama)
	if err != nil {
		return err
	}
	// 官网封面经异或混淆，下载时还原后再落盘。
	fetcher := spider.PlainFetcher{Client: &http.Client{Timeout: timeout}, UserAgent: articleUserAgent(cfg)}
	store, err := assetstorage.NewStore(cfg.Storage, spider.HuangguoImageFetcher{Fetcher: fetcher})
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
