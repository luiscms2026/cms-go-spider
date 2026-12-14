package cmd

import (
	"context"
	"database/sql"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"maccms_spider/internal/config"
	"maccms_spider/internal/db"
	"maccms_spider/internal/storage"
)

// stripOneCoverURL returns the normalized store path and whether it differs from the DB value.
func stripOneCoverURL(prefix, cover string) (next string, changed bool) {
	cur := filepath.ToSlash(strings.TrimSpace(cover))
	next = filepath.ToSlash(strings.TrimSpace(storage.CoverURLToStorePath(prefix, cover)))
	if next == cur {
		return "", false
	}
	return next, true
}

func runStripCoverURLs(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet(string(CommandStripCoverURLs), flag.ExitOnError)
	configPath := fs.String("config", DefaultConfigPath, "path to config.json")
	dryRun := fs.Bool("dry-run", false, "print rows that would change; do not UPDATE")
	prefixOverride := fs.String("public-prefix", "", "override config storage.local.public_prefix")

	fs.Usage = func() {
		exe := "maccms_spider"
		if len(os.Args) > 0 {
			exe = filepath.Base(os.Args[0])
		}
		fmt.Fprintf(fs.Output(), "用法: %s %s [选项]\n\n", exe, CommandStripCoverURLs)
		fmt.Fprintf(fs.Output(), "将 xjmh_book、xjmh_chapter 表中 cover_url 从「public_prefix + 存储路径」还原为仅存储路径。\n")
		fmt.Fprintf(fs.Output(), "使用 config 中的 storage.local.public_prefix（可用 -public-prefix 覆盖）。\n\n")
		fs.PrintDefaults()
	}

	if err := fs.Parse(args); err != nil {
		return err
	}

	cfg, err := config.Load(*configPath)
	if err != nil {
		return err
	}

	prefix := strings.TrimSpace(*prefixOverride)
	if prefix == "" {
		prefix = cfg.Storage.Local.PublicPrefix
	}
	prefix = strings.TrimRight(strings.TrimSpace(prefix), "/")
	if prefix == "" {
		return fmt.Errorf("public_prefix 为空：请在 config 中配置 storage.local.public_prefix，或使用 -public-prefix")
	}

	conn, err := db.Open(cfg.DSN())
	if err != nil {
		return err
	}
	defer conn.Close()

	var tx *sql.Tx
	if !*dryRun {
		tx, err = conn.BeginTx(ctx, nil)
		if err != nil {
			return err
		}
	}
	abortTx := func() {
		if tx != nil {
			_ = tx.Rollback()
		}
	}

	exec := func(q string, args ...any) (sql.Result, error) {
		if tx != nil {
			return tx.ExecContext(ctx, q, args...)
		}
		return nil, nil
	}

	var bookChanged, chapterChanged int

	bookRows, err := conn.QueryContext(ctx, `SELECT id, type, cover_url FROM xjmh_book WHERE cover_url IS NOT NULL AND TRIM(cover_url) != ''`)
	if err != nil {
		return fmt.Errorf("xjmh_book: %w", err)
	}
	defer bookRows.Close()
	for bookRows.Next() {
		var id, typ, cover string
		if err := bookRows.Scan(&id, &typ, &cover); err != nil {
			return err
		}
		next, ok := stripOneCoverURL(prefix, cover)
		if !ok {
			continue
		}
		bookChanged++
		if *dryRun {
			fmt.Printf("xjmh_book\t%s\t%s\n  %s\n  -> %s\n", typ, id, cover, next)
			continue
		}
		if _, err := exec(`UPDATE xjmh_book SET cover_url = ?, update_time = NOW() WHERE type = ? AND id = ?`, next, typ, id); err != nil {
			abortTx()
			return fmt.Errorf("update book %s/%s: %w", typ, id, err)
		}
	}
	if err := bookRows.Err(); err != nil {
		return err
	}

	chRows, err := conn.QueryContext(ctx, `SELECT id, type, cover_url FROM xjmh_chapter WHERE cover_url IS NOT NULL AND TRIM(cover_url) != ''`)
	if err != nil {
		return fmt.Errorf("xjmh_chapter: %w", err)
	}
	defer chRows.Close()
	for chRows.Next() {
		var id, typ, cover string
		if err := chRows.Scan(&id, &typ, &cover); err != nil {
			return err
		}
		next, ok := stripOneCoverURL(prefix, cover)
		if !ok {
			continue
		}
		chapterChanged++
		if *dryRun {
			fmt.Printf("xjmh_chapter\t%s\t%s\n  %s\n  -> %s\n", typ, id, cover, next)
			continue
		}
		if _, err := exec(`UPDATE xjmh_chapter SET cover_url = ?, update_time = NOW() WHERE type = ? AND id = ?`, next, typ, id); err != nil {
			abortTx()
			return fmt.Errorf("update chapter %s/%s: %w", typ, id, err)
		}
	}
	if err := chRows.Err(); err != nil {
		return err
	}

	if tx != nil {
		if err := tx.Commit(); err != nil {
			abortTx()
			return err
		}
	}

	mode := "已提交"
	if *dryRun {
		mode = "预览（未写入）"
	}
	fmt.Fprintf(os.Stderr, "[%s] public_prefix=%q\n", mode, prefix)
	fmt.Fprintf(os.Stderr, "xjmh_book 变更行数: %d\n", bookChanged)
	fmt.Fprintf(os.Stderr, "xjmh_chapter 变更行数: %d\n", chapterChanged)
	return nil
}
