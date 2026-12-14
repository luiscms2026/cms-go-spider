package cmd

import (
	"context"
	"database/sql"
	"strings"
	"time"

	"maccms_spider/internal/article"
	"maccms_spider/internal/config"
	"maccms_spider/internal/spider"
	assetstorage "maccms_spider/internal/storage"
)

// withExtraTasks 在配置了 api.article.sources 时追加文章采集任务、配置了 api.drama.huangguo.url 时追加黄果短剧采集任务、
// 配置了 api.drama.huangguo_tags.urls 时追加黄果短剧官网标签采集任务、配置了 api.drama.xyezy.url 时追加星夜资源站采集任务，
// 与其他来源并发运行；均未配置时保持原有单来源运行方式不变。
func withExtraTasks(ctx context.Context, conn *sql.DB, cfg config.Config, tasks ...namedTask) error {
	sources, err := article.Sources(cfg.API.Article)
	if err != nil {
		return err
	}
	if len(sources) > 0 {
		tasks = append(tasks, namedTask{"article", func(ctx context.Context) error {
			return runStartArticle(ctx, conn, cfg, sources)
		}})
	}
	if strings.TrimSpace(cfg.API.Drama.Huangguo.URL) != "" {
		// 提前校验栏目配置，配置错误时直接报错而不是在并发任务中失败。
		if _, err := spider.HuangguoSections(cfg.API.Drama.Huangguo); err != nil {
			return err
		}
		tasks = append(tasks, namedTask{"huangguo", func(ctx context.Context) error {
			return runStartHuangguo(ctx, conn, cfg)
		}})
	}
	if len(cfg.API.Drama.HuangguoTags.URLs) > 0 {
		if _, err := spider.HuangguoTags(cfg.API.Drama.HuangguoTags); err != nil {
			return err
		}
		tasks = append(tasks, namedTask{"huangguo_tags", func(ctx context.Context) error {
			return runStartHuangguoTags(ctx, conn, cfg)
		}})
	}
	if strings.TrimSpace(cfg.API.Drama.Xyezy.URL) != "" {
		if _, err := spider.XyezyAPIURL(cfg.API.Drama.Xyezy); err != nil {
			return err
		}
		tasks = append(tasks, namedTask{"xyezy", func(ctx context.Context) error {
			return runStartXyezy(ctx, conn, cfg)
		}})
	}
	if len(tasks) == 1 {
		return tasks[0].run(ctx)
	}
	return runConcurrently(ctx, tasks...)
}

func runStartArticle(ctx context.Context, conn *sql.DB, cfg config.Config, sources []config.ArticleSource) error {
	timeout := time.Duration(cfg.API.TimeoutSecs) * time.Second
	service := spider.NewArticleService(conn, article.NewFetcher(timeout, articleUserAgent(cfg)), cfg.Spider, sources)
	downloader, err := attachAbsoluteCoverDownloader(service.Service, conn, cfg)
	if err != nil {
		return err
	}
	defer downloader.Close()
	return runStartScheduler(ctx, service)
}

// runStartHuangguo 采集黄果短剧（type=drama），抓取遵守 robots.txt 与每站点抓取间隔。
func runStartHuangguo(ctx context.Context, conn *sql.DB, cfg config.Config) error {
	timeout := time.Duration(cfg.API.TimeoutSecs) * time.Second
	service, err := spider.NewHuangguoDramaService(conn, article.NewFetcher(timeout, articleUserAgent(cfg)), cfg.Spider, cfg.API.Drama)
	if err != nil {
		return err
	}
	// 源站封面地址带签名会过期，必须下载到本地。
	downloader, err := attachAbsoluteCoverDownloader(service.Service, conn, cfg)
	if err != nil {
		return err
	}
	defer downloader.Close()
	return runStartScheduler(ctx, service)
}

func articleUserAgent(cfg config.Config) string {
	if cfg.API.Article.UserAgent != "" {
		return cfg.API.Article.UserAgent
	}
	return "ArticleCollector/1.0"
}

// attachAbsoluteCoverDownloader 挂载按绝对地址下载封面的存储与下载器（客户端不需要源站 baseURL）。
func attachAbsoluteCoverDownloader(service *spider.Service, conn *sql.DB, cfg config.Config) (*spider.CoverDownloader, error) {
	client := spider.NewClient("", nil, time.Duration(cfg.API.TimeoutSecs)*time.Second)
	store, err := assetstorage.NewStore(cfg.Storage, client)
	if err != nil {
		return nil, err
	}
	downloader := spider.NewCoverDownloader(conn, store, spider.CoverDownloaderConfig{
		Workers:   cfg.Storage.AsyncWorkers,
		QueueSize: cfg.Storage.QueueSize,
	})
	service.SetContentStore(store)
	service.SetCoverDownloader(downloader)
	return downloader, nil
}
