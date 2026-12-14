package cmd

import (
	"context"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"maccms_spider/internal/config"
	"maccms_spider/internal/db"
	"maccms_spider/internal/dramaplay"
	openapicontroller "maccms_spider/internal/openapi/controller"
	"maccms_spider/internal/spider"
)

const (
	// xjmhPlayCacheTTL 远小于 xjmh 签名有效期（约 1 小时）。
	xjmhPlayCacheTTL = 10 * time.Minute
	// huangguoPlayCacheTTL 黄果短剧签名有效期未公开，保守缓存。
	huangguoPlayCacheTTL = 3 * time.Minute
)

// newDramaPlayRegistry 为 OpenAPI /play/drama/ 注册播放地址解析器（PP短剧 签名器始终可用）。
func newDramaPlayRegistry(cfg config.Config) openapicontroller.PlayResolver {
	timeout := time.Duration(cfg.API.TimeoutSecs) * time.Second
	registry := dramaplay.NewRegistry()
	if source, err := config.LoadSourceConfig(cfg); err == nil && source.Type == config.SourceXJMH && cfg.API.Drama.XJMH.On() {
		client := spider.NewClient(source.URL, cfg.API.BackupURLs, timeout)
		registry.Register(spider.XJMHDramaResolver, spider.NewXJMHPlayResolver(client, source.Username, source.Password), xjmhPlayCacheTTL)
	}
	if url := strings.TrimSpace(cfg.API.Drama.Huangguo.URL); url != "" {
		registry.Register(spider.HuangguoDramaResolver, spider.NewHuangguoPlayResolver(url, "", timeout), huangguoPlayCacheTTL)
	}
	// 黄果短剧官网 m3u8 地址不带签名，只按配置的接口域名拼接，无需缓存。
	registry.Register(spider.HuangguoTagsDramaResolver, spider.NewHuangguoTagsPlayResolver(cfg.API.Drama.HuangguoTags.MediaURL), 0)
	// PP短剧 播放地址在本地加签，无需请求源站，始终注册；不缓存，每次播放现签。
	registry.Register(dramaplay.PPDramaResolver, spider.NewPPDramaPlayResolver(cfg.API.PPDrama.PlaySignKey), 0)
	return registry
}

// migrateDramaPPSQL 匹配旧版按 comic 入库的 PP短剧：ID 为纯数字（XJMH 为 24 位十六进制 ObjectId）。
const migrateDramaPPSQL = `type = 'comic' AND %s NOT ` + purgeXJMHBookIDSQL

type migrateDramaStep struct {
	label string
	table string
	idCol string
}

var migrateDramaSteps = []migrateDramaStep{
	{"分类", "xjmh_category", "id"},
	{"短剧", "xjmh_book", "id"},
	{"剧集", "xjmh_chapter", "book_id"},
}

func runMigrateDrama(ctx context.Context, args []string) error {
	fset := flag.NewFlagSet(string(CommandMigrateDrama), flag.ExitOnError)
	configPath := fset.String("config", DefaultConfigPath, "path to config.json")
	apply := fset.Bool("apply", false, "actually UPDATE rows; without it only preview")
	fset.Usage = func() {
		exe := "maccms_spider"
		if len(os.Args) > 0 {
			exe = filepath.Base(os.Args[0])
		}
		fmt.Fprintf(fset.Output(), "用法: %s %s [选项]\n\n", exe, CommandMigrateDrama)
		fmt.Fprintf(fset.Output(), "将旧版按漫画（type=comic）入库的 PP短剧（纯数字 ID）分类、短剧与剧集迁移为 type=drama，\n")
		fmt.Fprintf(fset.Output(), "迁移后只在 /api/provide/vod 输出，不再出现在 /api/provide/manga。本地封面路径与 type 无关，无需移动。\n")
		fmt.Fprintf(fset.Output(), "默认仅预览；加 -apply 才执行。执行前请先停止采集服务。\n\n")
		fset.PrintDefaults()
	}
	if err := fset.Parse(args); err != nil {
		return err
	}
	cfg, err := config.Load(*configPath)
	if err != nil {
		return err
	}
	conn, err := db.Open(cfg.DSN())
	if err != nil {
		return err
	}
	defer conn.Close()

	for _, step := range migrateDramaSteps {
		var n int64
		query := `SELECT COUNT(*) FROM ` + step.table + ` WHERE ` + fmt.Sprintf(migrateDramaPPSQL, step.idCol)
		if err := conn.QueryRowContext(ctx, query).Scan(&n); err != nil {
			return fmt.Errorf("统计%s: %w", step.label, err)
		}
		fmt.Fprintf(os.Stderr, "待迁移%s: %d\n", step.label, n)
	}
	if !*apply {
		fmt.Fprintln(os.Stderr, "[预览] 未修改任何数据，加 -apply 执行")
		return nil
	}

	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	for _, step := range migrateDramaSteps {
		where := fmt.Sprintf(migrateDramaPPSQL, step.idCol)
		// 新版采集可能已写入同 ID 的 drama 行：UPDATE IGNORE 跳过主键冲突，剩余的旧 comic 行是重复数据，直接删除。
		if _, err := tx.ExecContext(ctx, `UPDATE IGNORE `+step.table+` SET type = 'drama' WHERE `+where); err != nil {
			_ = tx.Rollback()
			return fmt.Errorf("迁移%s: %w", step.label, err)
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM `+step.table+` WHERE `+where); err != nil {
			_ = tx.Rollback()
			return fmt.Errorf("清理重复%s: %w", step.label, err)
		}
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	fmt.Fprintln(os.Stderr, "[已执行] PP短剧 已迁移为 type=drama")
	return nil
}
