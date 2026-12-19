package repository

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"maccms_spider/internal/openapi/model"
	"maccms_spider/internal/storage"
)

var (
	ErrBookNotFound  = errors.New("book not found")
	ErrAmbiguousBook = errors.New("book_id is ambiguous")
)

type Repository struct {
	db  *sql.DB
	cfg model.Config
}

func New(db *sql.DB, cfg model.Config) *Repository {
	if cfg.PageSize <= 0 {
		cfg.PageSize = 20
	}
	if cfg.MaxPageSize <= 0 {
		cfg.MaxPageSize = 200
	}
	if cfg.MaxPageSize < cfg.PageSize {
		cfg.MaxPageSize = cfg.PageSize
	}
	return &Repository{db: db, cfg: cfg}
}

func (r *Repository) PageSize() int {
	return r.cfg.PageSize
}

func (r *Repository) MaxPageSize() int {
	return r.cfg.MaxPageSize
}

func (r *Repository) PublicPrefix() string {
	return strings.TrimRight(strings.TrimSpace(r.cfg.PublicPrefix), "/")
}

func expandChapterMediaForAPI(typ string, row *model.ChapterRow, publicPrefix string) {
	row.CoverURL = storage.PublicURL(publicPrefix, row.CoverURL)
	row.Content = storage.ExpandChapterContentForAPI(typ, row.Content, publicPrefix)
}

func (r *Repository) Categories(ctx context.Context, typ string) (model.CategoryListResponse, error) {
	out := model.CategoryListResponse{Code: 1, Msg: "ok", Class: []model.CategoryClassRow{}}
	if r.db == nil {
		return out, errors.New("database is not configured")
	}
	query := `SELECT id, type, category_name, sort, status, count, pic_url, is_reco FROM xjmh_category`
	args := []any{}
	if typ != "" {
		query += ` WHERE type = ?`
		args = append(args, typ)
	}
	query += ` ORDER BY type ASC, sort ASC, category_name ASC`
	rows, err := r.db.QueryContext(ctx, query, args...)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		row, err := scanCategoryRow(rows)
		if err != nil {
			return out, err
		}
		out.Class = append(out.Class, row.ToClassRow())
	}
	return out, rows.Err()
}

func (r *Repository) SearchBooks(ctx context.Context, req model.BookSearchRequest) (*model.BookSearchOutput, error) {
	return r.searchBooks(ctx, req, false)
}

// SearchProvidedManga uses newly stored, exportable chapters for the Manga feed's recent window.
func (r *Repository) SearchProvidedManga(ctx context.Context, req model.BookSearchRequest) (*model.BookSearchOutput, error) {
	return r.searchBooks(ctx, req, req.Type == "comic")
}

func (r *Repository) searchBooks(ctx context.Context, req model.BookSearchRequest, provideManga bool) (*model.BookSearchOutput, error) {
	if r.db == nil {
		return nil, errors.New("database is not configured")
	}
	if req.Type != "comic" && req.Type != "novel" && req.Type != "drama" {
		return nil, fmt.Errorf("unsupported type %q", req.Type)
	}
	page := NormalizePage(req.Page)
	pageSize := r.cfg.PageSize
	where, args, err := buildBookWhereFor(req, provideManga)
	if err != nil {
		return nil, err
	}
	total, err := queryCount(ctx, r.db, `SELECT COUNT(*) FROM xjmh_book `+where, args)
	if err != nil {
		return nil, err
	}
	order := bookOrderByFor(req, provideManga)
	query := `SELECT id, type, title, chapter_count, read_count, score, vip_free, source_status, category_id, category_ids, cover_url, source_cover_url, update_time FROM xjmh_book ` + where + " " + order + " LIMIT ? OFFSET ?"
	queryArgs := append(append([]any{}, args...), pageSize, (page-1)*pageSize)
	rows, err := r.db.QueryContext(ctx, query, queryArgs...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	base := struct {
		code      int
		msg       string
		page      int
		pagecount int
		limit     int
		total     int64
	}{
		code:      1,
		msg:       "ok",
		page:      page,
		pagecount: pageCount(total, pageSize),
		limit:     pageSize,
		total:     total,
	}
	switch req.Type {
	case "comic":
		list := []model.MangaFeedRow{}
		for rows.Next() {
			row, err := scanBookRow(rows)
			if err != nil {
				return nil, err
			}
			list = append(list, model.BookRowToMangaFeed(row))
		}
		if err := rows.Err(); err != nil {
			return nil, err
		}
		return &model.BookSearchOutput{
			Manga: &model.MangaBookListResponse{
				Code:      base.code,
				Msg:       base.msg,
				Page:      base.page,
				Pagecount: base.pagecount,
				Limit:     base.limit,
				Total:     base.total,
				List:      list,
			},
		}, nil
	case "novel":
		list := []model.ArtFeedRow{}
		for rows.Next() {
			row, err := scanBookRow(rows)
			if err != nil {
				return nil, err
			}
			list = append(list, model.BookRowToArtFeed(row))
		}
		if err := rows.Err(); err != nil {
			return nil, err
		}
		return &model.BookSearchOutput{
			Art: &model.ArtBookListResponse{
				Code:      base.code,
				Msg:       base.msg,
				Page:      base.page,
				Pagecount: base.pagecount,
				Limit:     base.limit,
				Total:     base.total,
				List:      list,
			},
		}, nil
	case "drama":
		list := []model.ProvideVodRow{}
		for rows.Next() {
			row, err := scanBookRow(rows)
			if err != nil {
				return nil, err
			}
			list = append(list, model.BookRowToProvideVod(row, r.VodPlayFrom()))
		}
		if err := rows.Err(); err != nil {
			return nil, err
		}
		return &model.BookSearchOutput{
			Vod: &model.ProvideListResponse[model.ProvideVodRow]{
				Code:      base.code,
				Msg:       base.msg,
				Page:      base.page,
				Pagecount: base.pagecount,
				Limit:     base.limit,
				Total:     base.total,
				List:      list,
			},
		}, nil
	default:
		return nil, fmt.Errorf("unsupported type %q", req.Type)
	}
}

func (r *Repository) SearchChapters(ctx context.Context, req model.ChapterSearchRequest) (*model.ChapterMangaFeedResponse, error) {
	if r.db == nil {
		return nil, errors.New("database is not configured")
	}
	typ := req.Type
	if typ == "" {
		inferred, err := r.InferBookType(ctx, req.BookID)
		if err != nil {
			return nil, err
		}
		typ = inferred
	}
	page := NormalizePage(req.Page)
	pageSize := r.NormalizePageSize(req.PageSize)
	args := []any{typ, req.BookID}
	where := `WHERE type = ? AND book_id = ?`
	total, err := queryCount(ctx, r.db, `SELECT COUNT(*) FROM xjmh_chapter `+where, args)
	if err != nil {
		return nil, err
	}
	query := `SELECT id, type, book_id, chapter_name, sequence, sort, cover_url, source_cover_url, content, source_content, free_flag, vip_free, free, need_gold, score, flag, fill, golds FROM xjmh_chapter ` + where + ` ORDER BY sort ASC, sequence ASC LIMIT ? OFFSET ?`
	queryArgs := append(append([]any{}, args...), pageSize, (page-1)*pageSize)
	rows, err := r.db.QueryContext(ctx, query, queryArgs...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	prefix := r.PublicPrefix()
	list := []model.ChapterMangaFeedRow{}
	for rows.Next() {
		row, err := scanChapterRow(rows)
		if err != nil {
			return nil, err
		}
		expandChapterMediaForAPI(typ, &row, prefix)
		list = append(list, model.ChapterRowToMangaFeedRow(row))
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	allPlay, err := r.allChaptersOrdered(ctx, typ, req.BookID)
	if err != nil {
		return nil, err
	}
	for i := range allPlay {
		expandChapterMediaForAPI(typ, &allPlay[i], prefix)
	}
	from, playURL, server, note := model.BuildMangaPlayURL(allPlay)
	pagecount := pageCount(total, pageSize)
	return &model.ChapterMangaFeedResponse{
		Code:            1,
		Msg:             "ok",
		Page:            page,
		Pagecount:       pagecount,
		Limit:           pageSize,
		Total:           total,
		MangaID:         req.BookID,
		MangaPlayFrom:   from,
		MangaPlayURL:    playURL,
		MangaPlayServer: server,
		MangaPlayNote:   note,
		List:            list,
	}, nil
}

func (r *Repository) allChaptersOrdered(ctx context.Context, typ, bookID string) ([]model.ChapterRow, error) {
	query := `SELECT id, type, book_id, chapter_name, sequence, sort, cover_url, source_cover_url, content, source_content, free_flag, vip_free, free, need_gold, score, flag, fill, golds FROM xjmh_chapter WHERE type = ? AND book_id = ? ORDER BY sort ASC, sequence ASC`
	rows, err := r.db.QueryContext(ctx, query, typ, bookID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []model.ChapterRow{}
	for rows.Next() {
		row, err := scanChapterRow(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, row)
	}
	return out, rows.Err()
}

func (r *Repository) InferBookType(ctx context.Context, bookID string) (string, error) {
	rows, err := r.db.QueryContext(ctx, `SELECT type FROM xjmh_book WHERE id = ?`, bookID)
	if err != nil {
		return "", err
	}
	defer rows.Close()
	types := []string{}
	for rows.Next() {
		var typ string
		if err := rows.Scan(&typ); err != nil {
			return "", err
		}
		types = append(types, typ)
	}
	if err := rows.Err(); err != nil {
		return "", err
	}
	if len(types) == 0 {
		return "", ErrBookNotFound
	}
	if len(types) > 1 {
		return "", ErrAmbiguousBook
	}
	return types[0], nil
}

func (r *Repository) LocalFilePath(rawPath string) (string, bool) {
	root := strings.TrimSpace(r.cfg.StorageRoot)
	if root == "" {
		return "", false
	}
	rel := strings.TrimPrefix(rawPath, "/files/")
	if rel == "" || rel == rawPath {
		rel = rawPath
	}
	rel = storage.StripPublicPrefix(r.PublicPrefix(), rel)
	if rel == "" || strings.Contains(rel, "..") {
		return "", false
	}
	rel = stripStorageRootPrefix(root, rel)
	cleanRel := filepath.Clean(filepath.FromSlash(rel))
	if cleanRel == "." || strings.HasPrefix(cleanRel, ".."+string(filepath.Separator)) || filepath.IsAbs(cleanRel) {
		return "", false
	}
	rootAbs, err := filepath.Abs(root)
	if err != nil {
		return "", false
	}
	fullAbs, err := filepath.Abs(filepath.Join(rootAbs, cleanRel))
	if err != nil {
		return "", false
	}
	inside, err := pathInside(rootAbs, fullAbs)
	if err != nil || !inside {
		return "", false
	}
	info, err := os.Stat(fullAbs)
	if err != nil || info.IsDir() {
		return "", false
	}
	return fullAbs, true
}

func stripStorageRootPrefix(root, rel string) string {
	root = filepath.ToSlash(filepath.Clean(root))
	rel = strings.TrimLeft(filepath.ToSlash(rel), "/")
	for _, prefix := range storageRootPrefixes(root) {
		if rel == prefix {
			return ""
		}
		if strings.HasPrefix(rel, prefix+"/") {
			return strings.TrimPrefix(rel, prefix+"/")
		}
	}
	return rel
}

func storageRootPrefixes(root string) []string {
	root = strings.Trim(root, "/")
	if root == "" || root == "." {
		return nil
	}
	parts := strings.Split(root, "/")
	prefixes := []string{root}
	for i := 1; i < len(parts); i++ {
		suffix := strings.Join(parts[i:], "/")
		if suffix != "" {
			prefixes = append(prefixes, suffix)
		}
	}
	return prefixes
}

func NormalizePage(page int) int {
	if page < 1 {
		return 1
	}
	return page
}

func (r *Repository) NormalizePageSize(pageSize int) int {
	if pageSize <= 0 {
		pageSize = r.cfg.PageSize
	}
	if pageSize > r.cfg.MaxPageSize {
		return r.cfg.MaxPageSize
	}
	return pageSize
}

func pageCount(total int64, pageSize int) int {
	if pageSize <= 0 {
		return 0
	}
	return int(math.Ceil(float64(total) / float64(pageSize)))
}

func buildBookWhere(req model.BookSearchRequest) (string, []any, error) {
	return buildBookWhereFor(req, false)
}

func buildBookWhereFor(req model.BookSearchRequest, provideManga bool) (string, []any, error) {
	clauses := []string{"type = ?"}
	args := []any{req.Type}
	if value := strings.TrimSpace(req.Search.VipFree); value != "" {
		parsed, err := parseBoolFilter(value)
		if err != nil {
			return "", nil, fmt.Errorf("invalid vipFree")
		}
		clauses = append(clauses, "vip_free = ?")
		args = append(args, parsed)
	}
	if value := strings.TrimSpace(req.Search.Status); value != "" {
		parsed, err := strconv.Atoi(value)
		if err != nil {
			return "", nil, fmt.Errorf("invalid status")
		}
		clauses = append(clauses, "source_status = ?")
		args = append(args, parsed)
	}
	if value := strings.TrimSpace(req.Search.CategoryID); value != "" {
		clauses = append(clauses, "(category_id = ? OR JSON_CONTAINS(category_ids, JSON_QUOTE(?)))")
		args = append(args, value, value)
	}
	if value := strings.TrimSpace(req.Search.Search); value != "" {
		clauses = append(clauses, "title LIKE ?")
		args = append(args, "%"+value+"%")
	}
	if value := strings.TrimSpace(req.Search.Duration); value != "" {
		hours, err := strconv.Atoi(value)
		if err != nil || hours <= 0 {
			return "", nil, fmt.Errorf("invalid duration")
		}
		if provideManga && req.Type == "comic" {
			clauses = append(clauses, `id IN (SELECT DISTINCT c.book_id FROM xjmh_chapter c WHERE c.type = 'comic' AND c.create_time >= DATE_SUB(NOW(), INTERVAL ? HOUR) AND c.create_time <= NOW() AND c.need_gold IN (1, 3) AND c.status = 1 AND LEFT(JSON_UNQUOTE(JSON_EXTRACT(IF(JSON_VALID(c.content), c.content, '{}'), '$.data[0].image')), CHAR_LENGTH(CONCAT('data/uploads/content/comic/', c.book_id, '/', c.id, '/'))) = CONCAT('data/uploads/content/comic/', c.book_id, '/', c.id, '/') AND JSON_TYPE(JSON_EXTRACT(IF(JSON_VALID(c.content), c.content, '{}'), '$.data')) = 'ARRAY' AND NOT EXISTS (SELECT 1 FROM JSON_TABLE(IF(JSON_VALID(c.content), c.content, '{}'), '$.data[*]' COLUMNS(img VARCHAR(1024) PATH '$.image' NULL ON EMPTY NULL ON ERROR)) p WHERE p.img IS NULL OR LEFT(p.img, CHAR_LENGTH(CONCAT('data/uploads/content/comic/', c.book_id, '/', c.id, '/'))) <> CONCAT('data/uploads/content/comic/', c.book_id, '/', c.id, '/') OR NOT REGEXP_LIKE(SUBSTRING(p.img, CHAR_LENGTH(CONCAT('data/uploads/content/comic/', c.book_id, '/', c.id, '/')) + 1), '^[0-9]+_[0-9A-Fa-f-]+[.]jpg$', 'c')))`)
		} else {
			clauses = append(clauses, "update_time >= DATE_SUB(NOW(), INTERVAL ? HOUR)")
		}
		args = append(args, hours)
	}
	if len(req.Search.IDs) > 0 {
		clauses = append(clauses, "id IN (?"+strings.Repeat(",?", len(req.Search.IDs)-1)+")")
		for _, id := range req.Search.IDs {
			args = append(args, id)
		}
	}
	// LEFT() 比较而不用 LIKE，避免前缀中的 _ 被当作通配符。
	if prefix := req.Search.IDPrefix; prefix != "" {
		clauses = append(clauses, "LEFT(id, ?) = ?")
		args = append(args, len([]rune(prefix)), prefix)
	}
	for _, prefix := range req.Search.ExcludeIDPrefixes {
		if prefix == "" {
			continue
		}
		clauses = append(clauses, "LEFT(id, ?) <> ?")
		args = append(args, len([]rune(prefix)), prefix)
	}
	return "WHERE " + strings.Join(clauses, " AND "), args, nil
}

func parseBoolFilter(value string) (bool, error) {
	switch strings.ToLower(value) {
	case "1", "true":
		return true, nil
	case "0", "false":
		return false, nil
	default:
		return false, errors.New("invalid bool")
	}
}

func bookOrderByFor(req model.BookSearchRequest, provideManga bool) string {
	order := bookOrderBy(req.Search.Sort)
	if provideManga && req.Type == "comic" && strings.TrimSpace(req.Search.Duration) != "" {
		// Keep page boundaries deterministic when multiple books have the same sort keys.
		order += ", id DESC"
	}
	return order
}

func bookOrderBy(sort string) string {
	switch strings.ToLower(strings.TrimSpace(sort)) {
	case "chapter", "chapter_count":
		return "ORDER BY chapter_count DESC, update_time DESC"
	case "score":
		return "ORDER BY score DESC, update_time DESC"
	case "title":
		return "ORDER BY title ASC, update_time DESC"
	default:
		return "ORDER BY update_time DESC"
	}
}

func scanCategoryRow(rows interface{ Scan(...any) error }) (model.CategoryRow, error) {
	var row model.CategoryRow
	var name, pic sql.NullString
	var sort, status, count, isReco sql.NullInt64
	if err := rows.Scan(&row.ID, &row.Type, &name, &sort, &status, &count, &pic, &isReco); err != nil {
		return row, err
	}
	row.CategoryName = name.String
	row.Sort = sort.Int64
	row.Status = status.Int64
	row.Count = count.Int64
	row.PicURL = pic.String
	row.IsReco = isReco.Int64
	return row, nil
}

func scanBookRow(rows interface{ Scan(...any) error }) (model.BookRow, error) {
	var item model.BookRow
	var title, readCount, score, categoryID, categoryIDs, coverURL, sourceCoverURL sql.NullString
	var chapterCount, sourceStatus sql.NullInt64
	var vipFree sql.NullBool
	var updateTime sql.NullTime
	if err := rows.Scan(&item.ID, &item.Type, &title, &chapterCount, &readCount, &score, &vipFree, &sourceStatus, &categoryID, &categoryIDs, &coverURL, &sourceCoverURL, &updateTime); err != nil {
		return item, err
	}
	item.Title = title.String
	item.ChapterCount = chapterCount.Int64
	item.ReadCount = readCount.String
	item.Score = score.String
	item.VipFree = vipFree.Bool
	item.SourceStatus = sourceStatus.Int64
	item.CategoryID = categoryID.String
	if categoryIDs.Valid && json.Valid([]byte(categoryIDs.String)) {
		item.CategoryIDs = json.RawMessage(categoryIDs.String)
	}
	item.CoverURL = coverURL.String
	if updateTime.Valid {
		item.UpdateTime = updateTime.Time.Format(time.RFC3339)
	}
	return item, nil
}

func scanChapterRow(rows interface{ Scan(...any) error }) (model.ChapterRow, error) {
	var item model.ChapterRow
	var chapterName, coverURL, sourceCoverURL, content, sourceContent, score, flag, fill sql.NullString
	var sequence, sort, needGold, golds sql.NullInt64
	var freeFlag, vipFree, free sql.NullBool
	if err := rows.Scan(&item.ID, &item.Type, &item.BookID, &chapterName, &sequence, &sort, &coverURL, &sourceCoverURL, &content, &sourceContent, &freeFlag, &vipFree, &free, &needGold, &score, &flag, &fill, &golds); err != nil {
		return item, err
	}
	item.ChapterName = chapterName.String
	item.Sequence = sequence.Int64
	item.Sort = sort.Int64
	item.CoverURL = coverURL.String
	item.Content = content.String
	item.SourceContent = sourceContent.String
	item.FreeFlag = freeFlag.Bool
	item.VipFree = vipFree.Bool
	item.Free = free.Bool
	item.NeedGold = needGold.Int64
	item.Score = score.String
	item.Flag = flag.String
	item.Fill = fill.String
	item.Golds = golds.Int64
	return item, nil
}

func queryCount(ctx context.Context, db *sql.DB, query string, args []any) (int64, error) {
	rows, err := db.QueryContext(ctx, query, args...)
	if err != nil {
		return 0, err
	}
	defer rows.Close()
	if !rows.Next() {
		return 0, nil
	}
	var total int64
	if err := rows.Scan(&total); err != nil {
		return 0, err
	}
	return total, rows.Err()
}

func pathInside(root, target string) (bool, error) {
	rel, err := filepath.Rel(root, target)
	if err != nil {
		return false, err
	}
	return rel == "." || (!strings.HasPrefix(rel, ".."+string(filepath.Separator)) && rel != ".."), nil
}
