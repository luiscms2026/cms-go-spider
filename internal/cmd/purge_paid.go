package cmd

import (
	"context"
	"database/sql"
	"flag"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"maccms_spider/internal/config"
	"maccms_spider/internal/db"
	"maccms_spider/internal/storage"
)

// 旧版 PP短剧 以 type=comic 入库，但作品 ID 为纯数字（vod_id），XJMH 作品 ID 为 24 位十六进制 ObjectId；
// 两个来源的“付费”判定不同，按作品 ID 格式区分。新版短剧统一为 type=drama（见 migrate-drama）。
const purgeXJMHBookIDSQL = `REGEXP '^[0-9a-f]{24}$'`

// purgeDramaPlayableSQL 匹配短剧（type=drama）中可播放的剧集：有固定播放地址，或有按需解析的播放引用。
const purgeDramaPlayableSQL = `((content IS NOT NULL AND content <> '') OR source_content LIKE '{"resolver"%')`

// purgeDramaPlayableChapterSQL 与 purgeDramaPlayableSQL 相同，用于别名为 c 的章节子查询。
const purgeDramaPlayableChapterSQL = `((c.content IS NOT NULL AND c.content <> '') OR c.source_content LIKE '{"resolver"%')`

// purgePaidChapterSQL 匹配付费章节：
// XJMH 为非免费且非 VIP 免费（与采集侧 v220ChapterAccessible 相反）；
// PP短剧为没有播放地址的剧集（付费/会员剧集源站不下发播放地址，与采集侧 ppDramaEpisodePlayable 相反）；
// 短剧（type=drama）为既无播放地址又无播放引用的剧集。
const purgePaidChapterSQL = `((type IN ('comic', 'novel') AND book_id ` + purgeXJMHBookIDSQL + ` AND free_flag = 0 AND free = 0 AND vip_free = 0)
	OR (type = 'comic' AND book_id NOT ` + purgeXJMHBookIDSQL + ` AND (content IS NULL OR content = ''))
	OR (type = 'drama' AND NOT ` + purgeDramaPlayableSQL + `))`

// purgeEmptyBookSQL 匹配清理后不再有任何章节可看的作品：
// XJMH 为没有免费/VIP免费章节，PP短剧为没有可播放剧集。
const purgeEmptyBookSQL = `((b.type IN ('comic', 'novel') AND b.id ` + purgeXJMHBookIDSQL + ` AND NOT EXISTS (
	SELECT 1 FROM xjmh_chapter c WHERE c.type = b.type AND c.book_id = b.id AND NOT (c.free_flag = 0 AND c.free = 0 AND c.vip_free = 0)))
	OR (b.type = 'comic' AND b.id NOT ` + purgeXJMHBookIDSQL + ` AND NOT EXISTS (
	SELECT 1 FROM xjmh_chapter c WHERE c.type = b.type AND c.book_id = b.id AND c.content IS NOT NULL AND c.content <> ''))
	OR (b.type = 'drama' AND NOT EXISTS (
	SELECT 1 FROM xjmh_chapter c WHERE c.type = b.type AND c.book_id = b.id AND ` + purgeDramaPlayableChapterSQL + `)))`

type purgeTarget struct {
	typ    string
	bookID string
	id     string
}

func runPurgePaid(ctx context.Context, args []string) error {
	fset := flag.NewFlagSet(string(CommandPurgePaid), flag.ExitOnError)
	configPath := fset.String("config", DefaultConfigPath, "path to config.json")
	apply := fset.Bool("apply", false, "actually DELETE rows and files; without it only preview")
	rootOverride := fset.String("root", "", "override config storage.local.root")
	verbose := fset.Bool("v", false, "print every chapter/book to be removed")

	fset.Usage = func() {
		exe := "maccms_spider"
		if len(os.Args) > 0 {
			exe = filepath.Base(os.Args[0])
		}
		fmt.Fprintf(fset.Output(), "用法: %s %s [选项]\n\n", exe, CommandPurgePaid)
		fmt.Fprintf(fset.Output(), "删除 XJMH（comic/novel）付费章节的库记录与本地资源（章节封面、图片、正文），\n")
		fmt.Fprintf(fset.Output(), "并删除不再有任何免费/VIP免费章节的作品（库记录、封面及全部资源）。\n")
		fmt.Fprintf(fset.Output(), "PP短剧（纯数字作品 ID）与短剧（drama）删除没有播放地址的剧集，以及没有任何可播放剧集的短剧。\n")
		fmt.Fprintf(fset.Output(), "默认仅预览；加 -apply 才真正删除。执行前请先停止采集服务，避免误删采集中的作品。\n\n")
		fset.PrintDefaults()
	}
	if err := fset.Parse(args); err != nil {
		return err
	}

	cfg, err := config.Load(*configPath)
	if err != nil {
		return err
	}
	root := strings.TrimSpace(*rootOverride)
	if root == "" {
		root = cfg.Storage.Local.Root
	}
	if root == "" {
		return fmt.Errorf("storage.local.root 为空：请在 config 中配置或使用 -root")
	}
	// 根目录不存在通常是工作目录不对，直接报错，避免“删除成功”却没释放任何文件。
	if info, err := os.Stat(root); err != nil || !info.IsDir() {
		return fmt.Errorf("存储根目录不可用：%s（请在项目目录下执行，或使用 -root）", root)
	}

	conn, err := db.Open(cfg.DSN())
	if err != nil {
		return err
	}
	defer conn.Close()

	chapters, err := queryPurgeTargets(ctx, conn, `SELECT type, book_id, id FROM xjmh_chapter WHERE `+purgePaidChapterSQL)
	if err != nil {
		return fmt.Errorf("查询付费章节: %w", err)
	}
	books, err := queryPurgeTargets(ctx, conn, `SELECT b.type, b.id, b.id FROM xjmh_book b WHERE `+purgeEmptyBookSQL)
	if err != nil {
		return fmt.Errorf("查询无可看章节作品: %w", err)
	}

	// 作品目录会整体删除，其下付费章节目录无需重复处理。
	removedBooks := make(map[string]bool, len(books))
	var bookDirs, chapterDirs []string
	for _, b := range books {
		removedBooks[b.typ+"/"+b.bookID] = true
		bookDirs = append(bookDirs, storage.BookAssetDirs(b.typ, b.bookID)...)
		if *verbose {
			fmt.Printf("book\t%s\t%s\n", b.typ, b.bookID)
		}
	}
	for _, c := range chapters {
		if *verbose {
			fmt.Printf("chapter\t%s\t%s\t%s\n", c.typ, c.bookID, c.id)
		}
		if removedBooks[c.typ+"/"+c.bookID] {
			continue
		}
		chapterDirs = append(chapterDirs, storage.ChapterAssetDirs(c.typ, c.bookID, c.id)...)
	}

	var files, bytes int64
	for _, dir := range append(append([]string{}, chapterDirs...), bookDirs...) {
		n, size := dirUsage(filepath.Join(root, filepath.FromSlash(dir)))
		files += n
		bytes += size
	}

	fmt.Fprintf(os.Stderr, "root=%s\n", root)
	fmt.Fprintf(os.Stderr, "付费章节: %d\n", len(chapters))
	fmt.Fprintf(os.Stderr, "无可看章节的作品: %d\n", len(books))
	fmt.Fprintf(os.Stderr, "资源文件: %d（%s）\n", files, humanBytes(bytes))
	if !*apply {
		fmt.Fprintln(os.Stderr, "[预览] 未删除任何数据，加 -apply 执行")
		return nil
	}

	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM xjmh_chapter WHERE `+purgePaidChapterSQL); err != nil {
		_ = tx.Rollback()
		return fmt.Errorf("删除付费章节: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `DELETE b FROM xjmh_book b WHERE `+purgeEmptyBookSQL); err != nil {
		_ = tx.Rollback()
		return fmt.Errorf("删除无可看章节作品: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return err
	}

	// 库记录已删除后再删文件：删文件失败只会残留孤儿文件，不会出现库记录指向缺失文件。
	var failed int
	remove := func(dir string) bool {
		full := filepath.Join(root, filepath.FromSlash(dir))
		if err := os.RemoveAll(full); err != nil {
			failed++
			fmt.Fprintf(os.Stderr, "删除目录失败：%s err=%v\n", full, err)
			return false
		}
		return true
	}
	for _, dir := range chapterDirs {
		if remove(dir) {
			// 作品下若已无其它章节，顺带清理空的作品目录（非空时 Remove 会失败，忽略即可）。
			_ = os.Remove(filepath.Join(root, filepath.FromSlash(filepath.Dir(dir))))
		}
	}
	for _, dir := range bookDirs {
		remove(dir)
	}
	if failed > 0 {
		return fmt.Errorf("%d 个目录删除失败", failed)
	}
	fmt.Fprintln(os.Stderr, "[已执行] 付费章节与无可看章节作品已删除")
	return nil
}

func queryPurgeTargets(ctx context.Context, conn *sql.DB, query string) ([]purgeTarget, error) {
	rows, err := conn.QueryContext(ctx, query)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []purgeTarget
	for rows.Next() {
		var t purgeTarget
		if err := rows.Scan(&t.typ, &t.bookID, &t.id); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// dirUsage 统计目录下的文件数与字节数；目录不存在时返回 0。
func dirUsage(dir string) (files, bytes int64) {
	_ = filepath.WalkDir(dir, func(_ string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		if info, err := d.Info(); err == nil {
			files++
			bytes += info.Size()
		}
		return nil
	})
	return files, bytes
}

func humanBytes(n int64) string {
	const unit = 1024
	if n < unit {
		return fmt.Sprintf("%d B", n)
	}
	div, exp := int64(unit), 0
	for m := n / unit; m >= unit; m /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %ciB", float64(n)/float64(div), "KMGTPE"[exp])
}
