package cmd

import (
	"context"
	"database/sql"
	"fmt"
	"net/http"
	"os"
	"time"

	"maccms_spider/internal/config"
	"maccms_spider/internal/db"
	collecthttp "maccms_spider/internal/http"
	openapicontroller "maccms_spider/internal/openapi/controller"
	openapimodel "maccms_spider/internal/openapi/model"
	openapirepository "maccms_spider/internal/openapi/repository"
	"maccms_spider/internal/spider"
	assetstorage "maccms_spider/internal/storage"
)

const DefaultConfigPath = "config.json"

// Command 表示命令行支持的子命令。
type Command string

const (
	CommandCreate          Command = "create"
	CommandInit            Command = "init"
	CommandStart           Command = "start"
	CommandServe           Command = "serve"
	CommandOpenAPI         Command = "openapi"
	CommandStripCoverURLs  Command = "strip-cover-urls"
	CommandPurgePaid       Command = "purge-paid"
	CommandRecollectComics Command = "recollect-comics"
	CommandRecollectNovels Command = "recollect-novels"
	CommandMigrateDrama    Command = "migrate-drama"
	CommandHelp            Command = "help"
)

// CommandFromArgs 从 os.Args 风格参数中解析子命令。
func CommandFromArgs(args []string) Command {
	if len(args) < 2 {
		return CommandHelp
	}
	switch Command(args[1]) {
	case CommandCreate, CommandInit, CommandStart, CommandServe, CommandOpenAPI, CommandStripCoverURLs, CommandPurgePaid, CommandRecollectComics, CommandRecollectNovels, CommandMigrateDrama:
		return Command(args[1])
	default:
		return CommandHelp
	}
}

// Run 根据命令行参数执行对应的采集、初始化或 HTTP 服务逻辑。
func Run(ctx context.Context, args []string) error {
	switch CommandFromArgs(args) {
	case CommandCreate:
		return runCreate()
	case CommandInit:
		return runInit(ctx)
	case CommandStart:
		return runStart(ctx)
	case CommandServe:
		return runServe(ctx)
	case CommandOpenAPI:
		return runOpenAPI(ctx)
	case CommandStripCoverURLs:
		return runStripCoverURLs(ctx, args[2:])
	case CommandPurgePaid:
		return runPurgePaid(ctx, args[2:])
	case CommandRecollectComics:
		return runRecollectComics(ctx)
	case CommandRecollectNovels:
		return runRecollectNovels(ctx)
	case CommandMigrateDrama:
		return runMigrateDrama(ctx, args[2:])
	default:
		printUsage()
		return nil
	}
}

func runCreate() error {
	// create 只负责生成默认配置，不连接数据库或远端 API。
	if err := config.CreateDefault(DefaultConfigPath); err != nil {
		return err
	}
	fmt.Printf("配置文件已生成: %s\n", DefaultConfigPath)
	return nil
}

func runInit(ctx context.Context) error {
	// init 使用配置文件中的 DSN 执行本地 sql/init.sql 建表脚本。
	cfg, err := config.Load(DefaultConfigPath)
	if err != nil {
		return err
	}
	conn, err := db.Open(cfg.DSN())
	if err != nil {
		return err
	}
	defer conn.Close()

	script, err := os.ReadFile("sql/init.sql")
	if err != nil {
		return err
	}
	if err := db.ExecuteSQL(ctx, conn, string(script)); err != nil {
		return err
	}
	fmt.Println("数据库表初始化完成")
	return nil
}

func runStart(ctx context.Context) error {
	// start 先执行一次增量采集，然后常驻到每天凌晨 1 点继续执行增量采集。
	cfg, err := config.Load(DefaultConfigPath)
	if err != nil {
		return err
	}
	conn, err := db.Open(cfg.DSN())
	if err != nil {
		return err
	}
	defer conn.Close()

	source, err := config.LoadSourceConfig(cfg)
	if err != nil {
		return err
	}
	if source.Type == config.SourcePPDrama {
		return withExtraTasks(ctx, conn, cfg,
			namedTask{"ppdrama", func(ctx context.Context) error { return runStartPPDrama(ctx, conn, cfg, source) }})
	}
	client := spider.NewClient(source.URL, cfg.API.BackupURLs, time.Duration(cfg.API.TimeoutSecs)*time.Second)
	service := spider.NewService(conn, client, cfg.Spider, source)
	// xjmh 的 VIP 免费视频按短剧（type=drama）入库。
	service.SetDramaConfig(cfg.API.Drama)
	downloader, err := attachCoverDownloader(service, conn, client, cfg.Storage)
	if err != nil {
		return err
	}
	defer downloader.Close()
	tasks := []namedTask{{"xjmh", func(ctx context.Context) error { return runStartScheduler(ctx, service) }}}
	if extra, ok := config.LoadExtraPPDramaSource(cfg); ok {
		// 配置了 api.ppdrama.cj_url 时，xjmh 与 PP短剧同时采集，互不影响。
		tasks = append(tasks, namedTask{"ppdrama", func(ctx context.Context) error { return runStartPPDrama(ctx, conn, cfg, extra) }})
	}
	// 配置了 api.article.sources / api.drama.huangguo.url 时，文章与黄果短剧与上述来源同时采集。
	return withExtraTasks(ctx, conn, cfg, tasks...)
}

type scheduledCollector interface {
	Start(context.Context) error
	StartIncremental(context.Context) error
}

func runStartScheduler(ctx context.Context, collector scheduledCollector) error {
	if err := collector.StartIncremental(ctx); err != nil {
		return err
	}
	for {
		next := nextDailyRunAtOne(time.Now())
		timer := time.NewTimer(time.Until(next))
		select {
		case <-ctx.Done():
			if !timer.Stop() {
				select {
				case <-timer.C:
				default:
				}
			}
			return nil
		case <-timer.C:
			if err := collector.StartIncremental(ctx); err != nil {
				fmt.Fprintf(os.Stderr, "增量采集失败: %v\n", err)
			}
		}
	}
}

func nextDailyRunAtOne(now time.Time) time.Time {
	next := time.Date(now.Year(), now.Month(), now.Day(), 1, 0, 0, 0, now.Location())
	if !now.Before(next) {
		next = next.Add(24 * time.Hour)
	}
	return next
}

func runServe(ctx context.Context) error {
	// serve 暴露 HTTP 接口，允许按书籍或章节触发采集。
	cfg, err := config.Load(DefaultConfigPath)
	if err != nil {
		return err
	}
	conn, err := db.Open(cfg.DSN())
	if err != nil {
		return err
	}
	defer conn.Close()

	source, err := config.LoadSourceConfig(cfg)
	if err != nil {
		return err
	}
	if source.Type == config.SourcePPDrama {
		return runServePPDrama(ctx, conn, cfg, source)
	}
	client := spider.NewClient(source.URL, cfg.API.BackupURLs, time.Duration(cfg.API.TimeoutSecs)*time.Second)
	service := spider.NewService(conn, client, cfg.Spider, source)
	service.SetDramaConfig(cfg.API.Drama)
	downloader, err := attachCoverDownloader(service, conn, client, cfg.Storage)
	if err != nil {
		return err
	}
	defer downloader.Close()
	if extra, ok := config.LoadExtraPPDramaSource(cfg); ok {
		// 配置了 api.ppdrama.cj_url 时，PP短剧 serve 监听 api.ppdrama.server_addr，与 xjmh 同时提供服务。
		ppCfg := cfg
		ppCfg.Server.Addr = extra.PPDrama.ServerAddr
		return runConcurrently(ctx,
			namedTask{"xjmh", func(ctx context.Context) error { return runServeXJMH(ctx, cfg, service) }},
			namedTask{"ppdrama", func(ctx context.Context) error { return runServePPDrama(ctx, conn, ppCfg, extra) }},
		)
	}
	return runServeXJMH(ctx, cfg, service)
}

func runServeXJMH(ctx context.Context, cfg config.Config, service *spider.Service) error {
	server := &http.Server{
		Addr:    cfg.Server.Addr,
		Handler: collecthttp.NewHandler(service),
	}
	go func() {
		// 调用方取消 ctx 时，给服务最多 5 秒完成优雅关闭。
		<-ctx.Done()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = server.Shutdown(shutdownCtx)
	}()
	fmt.Printf("HTTP 服务已启动: %s\n", cfg.Server.Addr)
	if err := server.ListenAndServe(); err != nil && err != http.ErrServerClosed {
		return err
	}
	return nil
}

func runRecollectComics(ctx context.Context) error {
	// recollect-comics 一次性重采所有漫画的全部章节，用整页合并逻辑回填历史缺图，绕过增量跳过。
	cfg, err := config.Load(DefaultConfigPath)
	if err != nil {
		return err
	}
	conn, err := db.Open(cfg.DSN())
	if err != nil {
		return err
	}
	defer conn.Close()

	source, err := config.LoadSourceConfig(cfg)
	if err != nil {
		return err
	}
	if source.Type == config.SourcePPDrama {
		return unsupportedForSource(CommandRecollectComics, source)
	}
	client := spider.NewClient(source.URL, cfg.API.BackupURLs, time.Duration(cfg.API.TimeoutSecs)*time.Second)
	service := spider.NewService(conn, client, cfg.Spider, source)
	downloader, err := attachCoverDownloader(service, conn, client, cfg.Storage)
	if err != nil {
		return err
	}
	defer downloader.Close()
	return service.RecollectComics(ctx)
}

func runRecollectNovels(ctx context.Context) error {
	// recollect-novels 一次性补采所有「正文为空」的小说章节（历史下载失败），绕过增量对已完结作品的跳过。
	cfg, err := config.Load(DefaultConfigPath)
	if err != nil {
		return err
	}
	conn, err := db.Open(cfg.DSN())
	if err != nil {
		return err
	}
	defer conn.Close()

	source, err := config.LoadSourceConfig(cfg)
	if err != nil {
		return err
	}
	if source.Type == config.SourcePPDrama {
		return unsupportedForSource(CommandRecollectNovels, source)
	}
	client := spider.NewClient(source.URL, cfg.API.BackupURLs, time.Duration(cfg.API.TimeoutSecs)*time.Second)
	service := spider.NewService(conn, client, cfg.Spider, source)
	downloader, err := attachCoverDownloader(service, conn, client, cfg.Storage)
	if err != nil {
		return err
	}
	defer downloader.Close()
	return service.RecollectNovels(ctx)
}

func runOpenAPI(ctx context.Context) error {
	// openapi 只查询本地数据库和本地文件，不连接采集源。
	cfg, err := config.Load(DefaultConfigPath)
	if err != nil {
		return err
	}
	conn, err := db.Open(cfg.DSN())
	if err != nil {
		return err
	}
	defer conn.Close()

	repo := openapirepository.New(conn, openapimodel.Config{
		StorageRoot:      cfg.Storage.Local.Root,
		PublicPrefix:     cfg.Storage.Local.PublicPrefix,
		PageSize:         cfg.OpenAPI.PageSize,
		MaxPageSize:      cfg.OpenAPI.MaxPageSize,
		ExposeProvideArt: cfg.OpenAPI.ArtExposed(),
		VodPlayFrom:      cfg.OpenAPI.VodPlayFrom,
	})
	server := &http.Server{
		Addr: cfg.OpenAPI.Addr,
		Handler: openapicontroller.NewHandlerWithOptions(repo, openapicontroller.Options{
			Logger:            os.Stdout,
			PlayResolver:      newDramaPlayRegistry(cfg),
			HiddenVodPrefixes: cfg.OpenAPI.VodHiddenIDPrefixes,
		}),
	}
	go func() {
		<-ctx.Done()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = server.Shutdown(shutdownCtx)
	}()
	fmt.Printf("OpenAPI 服务已启动: %s\n", cfg.OpenAPI.Addr)
	if err := server.ListenAndServe(); err != nil && err != http.ErrServerClosed {
		return err
	}
	return nil
}

func attachCoverDownloader(service *spider.Service, conn *sql.DB, client *spider.Client, cfg assetstorage.Config) (*spider.CoverDownloader, error) {
	store, err := assetstorage.NewStore(cfg, client)
	if err != nil {
		return nil, err
	}
	downloader := spider.NewCoverDownloader(conn, store, spider.CoverDownloaderConfig{
		Workers:   cfg.AsyncWorkers,
		QueueSize: cfg.QueueSize,
	})
	service.SetContentStore(store)
	service.SetCoverDownloader(downloader)
	return downloader, nil
}

func printUsage() {
	fmt.Println("用法:")
	fmt.Println("  go run . create  生成 config.json 配置文件")
	fmt.Println("  go run . init    根据 config.json 初始化 MySQL 表")
	fmt.Println("  go run . start   根据 config.json 启动采集服务")
	fmt.Println("  go run . serve   启动 HTTP 采集接口服务")
	fmt.Println("  go run . openapi           启动对外开放查询接口服务")
	fmt.Println("  go run . strip-cover-urls  将库中 cover_url 从「公网前缀+路径」还原为存储路径（见 -help）")
	fmt.Println("  go run . purge-paid        删除 XJMH 付费章节及无免费章节的作品（库记录+本地资源，默认预览，见 -help）")
	fmt.Println("  go run . recollect-comics  重采所有漫画章节，回填历史缺图（整页合并）")
	fmt.Println("  go run . recollect-novels  补采所有正文为空的小说章节（历史下载失败）")
	fmt.Println("  go run . migrate-drama     将旧版按漫画（comic）入库的 PP短剧 迁移为短剧（drama，默认预览，见 -help）")
}
