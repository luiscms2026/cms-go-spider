package controller

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"maccms_spider/internal/dramaplay"
	"maccms_spider/internal/openapi/model"
	"maccms_spider/internal/openapi/repository"
	"maccms_spider/internal/storage"
)

type Handler struct {
	repo   *repository.Repository
	logger io.Writer
	plays  PlayResolver
	// hiddenVod 为暂停输出的短剧 ID 前缀（openapi.vod_hidden_id_prefixes）。
	hiddenVod []string
}

// PlayResolver 为播放地址会过期的短剧剧集换取当前可播放地址（*dramaplay.Registry 实现）。
type PlayResolver interface {
	Resolve(ctx context.Context, ref dramaplay.Ref) (string, error)
}

// Options 为 Handler 的可选依赖。
type Options struct {
	Logger io.Writer
	// PlayResolver 为空时 /play/drama/ 返回 503。
	PlayResolver PlayResolver
	// HiddenVodPrefixes 中前缀开头的短剧与分类不在任何 vod 接口输出。
	HiddenVodPrefixes []string
}

func NewHandler(repo *repository.Repository) http.Handler {
	return NewHandlerWithLogger(repo, os.Stdout)
}

func NewHandlerWithLogger(repo *repository.Repository, logger io.Writer) http.Handler {
	return NewHandlerWithOptions(repo, Options{Logger: logger})
}

func NewHandlerWithOptions(repo *repository.Repository, opts Options) http.Handler {
	logger := opts.Logger
	if logger == nil {
		logger = io.Discard
	}
	var hidden []string
	for _, prefix := range opts.HiddenVodPrefixes {
		if prefix = strings.TrimSpace(prefix); prefix != "" {
			hidden = append(hidden, prefix)
		}
	}
	return &Handler{repo: repo, logger: logger, plays: opts.PlayResolver, hiddenVod: hidden}
}

func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	start := time.Now()
	rec := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
	defer func() {
		fmt.Fprintf(h.logger, "[OpenAPI] method=%s path=%s status=%d duration=%s remote=%s\n",
			r.Method, r.URL.RequestURI(), rec.status, time.Since(start).Round(time.Millisecond), r.RemoteAddr)
	}()
	path := strings.TrimSuffix(r.URL.Path, "/")
	if path == "" {
		path = "/"
	}
	switch {
	case path == "/doc.html":
		h.handleDoc(rec, r)
	case path == "/api/provide/manga":
		h.handleProvideManga(rec, r)
	case path == "/api/provide/vod":
		h.handleProvideVod(rec, r, vodScope{exclude: append(append([]string{}, separateVodPrefixes...), h.hiddenVod...)})
	case path == "/api/provide/huangguo/vod":
		// 黄果短剧官网（huangguo.com 标签页）内容单独输出，格式与 /api/provide/vod 相同。
		h.handleProvideVod(rec, r, vodScope{only: dramaplay.HuangguoTagsIDPrefix, exclude: h.hiddenVod})
	case path == "/api/provide/xyezy/vod":
		// 星夜资源站（xyezy.com）内容单独输出，格式与 /api/provide/vod 相同。
		h.handleProvideVod(rec, r, vodScope{only: dramaplay.XyezyIDPrefix, exclude: h.hiddenVod})
	case strings.HasPrefix(path, "/play/drama/"):
		h.handlePlayDrama(rec, r, strings.TrimPrefix(path, "/play/drama/"))
	case path == "/api/provide/art":
		if !h.repo.ExposeProvideArt() {
			http.NotFound(rec, r)
			return
		}
		h.handleProvideArt(rec, r)
	default:
		if (r.Method == http.MethodGet || r.Method == http.MethodHead) &&
			(strings.HasPrefix(path, "/files/") || strings.HasPrefix(path, "/data/uploads/")) {
			h.handleFiles(rec, r)
			return
		}
		http.NotFound(rec, r)
	}
}

func (h *Handler) handleFiles(w http.ResponseWriter, r *http.Request) {
	full, ok := h.repo.LocalFilePath(r.URL.Path)
	if !ok {
		http.NotFound(w, r)
		return
	}
	// Allow MacCMS (or any reader) to fetch images with credentials omitted so
	// createImageBitmap(..., { imageOrientation: 'from-image' }) can fix EXIF rotation.
	w.Header().Set("Access-Control-Allow-Origin", "*")
	http.ServeFile(w, r, full)
}

func (h *Handler) handleProvideManga(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	q := r.URL.Query()
	ac := strings.ToLower(strings.TrimSpace(q.Get("ac")))
	if ac == "" {
		ac = "list"
	}
	if ac != "list" && ac != "detail" {
		writeError(w, http.StatusBadRequest, "ac must be list or detail")
		return
	}

	page := 1
	if pg, err := strconv.Atoi(strings.TrimSpace(q.Get("pg"))); err == nil && pg > 0 {
		page = pg
	}
	ids := strings.TrimSpace(q.Get("ids"))
	typeID := strings.TrimSpace(q.Get("t"))
	keyword := strings.TrimSpace(q.Get("wd"))
	hours := strings.TrimSpace(q.Get("h"))

	books, err := h.repo.SearchProvidedManga(r.Context(), model.BookSearchRequest{
		Type: "comic",
		Page: page,
		Search: model.BookSearchParams{
			CategoryID: typeID,
			Search:     keyword,
			Duration:   hours,
			Sort:       "update",
			IDs:        parseIDs(ids),
		},
	})
	if err != nil {
		status := http.StatusBadRequest
		if strings.Contains(err.Error(), "database is not configured") {
			status = http.StatusInternalServerError
		}
		writeError(w, status, err.Error())
		return
	}
	if books == nil || books.Manga == nil {
		writeError(w, http.StatusInternalServerError, "empty manga result")
		return
	}
	manga := books.Manga

	cats, err := h.repo.Categories(r.Context(), "comic")
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	typeNameByID := map[string]string{}
	classRows := make([]model.ProvideClassRow, 0, len(cats.Class))
	for _, c := range cats.Class {
		typeNameByID[c.TypeID] = c.TypeName
		classRows = append(classRows, model.CategoryClassToProvideClass(c))
	}

	publicPrefix := h.repo.PublicPrefix()
	items := make([]model.MangaFeedRow, 0, len(manga.List))
	for _, row := range manga.List {
		item := row
		if item.TypeName == "" {
			item.TypeName = typeNameByID[item.TypeID]
		}
		item.MangaPic = storage.PublicURL(publicPrefix, item.MangaPic)
		if ac == "detail" {
			ch, err := h.repo.SearchChapters(r.Context(), model.ChapterSearchRequest{
				Type:   "comic",
				BookID: row.MangaID,
				Page:   1,
			})
			if err != nil {
				fmt.Fprintf(h.logger, "[OpenAPI] manga detail chapters failed: manga_id=%s err=%v\n", row.MangaID, err)
			} else if ch != nil {
				item.MangaPlayFrom = ch.MangaPlayFrom
				item.MangaPlayURL = ch.MangaPlayURL
				item.MangaPlayServer = ch.MangaPlayServer
				item.MangaPlayNote = ch.MangaPlayNote
			}
		}
		items = append(items, item)
	}

	resp := model.ProvideListResponse[model.MangaFeedRow]{
		Code:      1,
		Msg:       "数据列表",
		Page:      manga.Page,
		Pagecount: manga.Pagecount,
		Limit:     manga.Limit,
		Total:     manga.Total,
		List:      items,
		Class:     classRows,
	}
	writeJSON(w, http.StatusOK, resp)
}

func (h *Handler) handleProvideArt(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	q := r.URL.Query()
	ac := strings.ToLower(strings.TrimSpace(q.Get("ac")))
	if ac == "" {
		ac = "list"
	}
	if ac != "list" && ac != "detail" {
		writeError(w, http.StatusBadRequest, "ac must be list or detail")
		return
	}
	page := 1
	if pg, err := strconv.Atoi(strings.TrimSpace(q.Get("pg"))); err == nil && pg > 0 {
		page = pg
	}
	ids := strings.TrimSpace(q.Get("ids"))
	typeID := strings.TrimSpace(q.Get("t"))
	keyword := strings.TrimSpace(q.Get("wd"))
	hours := strings.TrimSpace(q.Get("h"))

	books, err := h.repo.SearchBooks(r.Context(), model.BookSearchRequest{
		Type: "novel",
		Page: page,
		Search: model.BookSearchParams{
			CategoryID: typeID,
			Search:     keyword,
			Duration:   hours,
			Sort:       "update",
			IDs:        parseIDs(ids),
		},
	})
	if err != nil {
		status := http.StatusBadRequest
		if strings.Contains(err.Error(), "database is not configured") {
			status = http.StatusInternalServerError
		}
		writeError(w, status, err.Error())
		return
	}
	if books == nil || books.Art == nil {
		writeError(w, http.StatusInternalServerError, "empty art result")
		return
	}
	art := books.Art

	cats, err := h.repo.Categories(r.Context(), "novel")
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	typeNameByID := map[string]string{}
	classRows := make([]model.ProvideClassRow, 0, len(cats.Class))
	for _, c := range cats.Class {
		typeNameByID[c.TypeID] = c.TypeName
		classRows = append(classRows, model.CategoryClassToProvideClass(c))
	}

	publicPrefix := h.repo.PublicPrefix()
	artRows := make([]model.ProvideArtRow, 0, len(art.List))
	for _, row := range art.List {
		item := model.ArtFeedToProvideArtRow(row)
		if item.TypeName == "" {
			item.TypeName = typeNameByID[item.TypeID]
		}
		item.ArtPic = storage.PublicURL(publicPrefix, item.ArtPic)
		if ac == "detail" {
			// 单章失败时仍返回其余章节（失败章节正文为空），错误写入日志便于排查。
			titles, notes, contents, err := h.repo.ArtDetailParts(r.Context(), item.ArtID)
			if err != nil {
				fmt.Fprintf(h.logger, "[OpenAPI] art detail chapters incomplete: art_id=%s err=%v\n", item.ArtID, err)
			}
			item.ArtTitle = titles
			item.ArtNote = notes
			item.ArtContent = contents
		}
		artRows = append(artRows, item)
	}

	var classOut []model.ProvideClassRow
	if ac == "list" {
		classOut = classRows
	}
	resp := model.ProvideListResponse[model.ProvideArtRow]{
		Code:      1,
		Msg:       "数据列表",
		Page:      art.Page,
		Pagecount: art.Pagecount,
		Limit:     art.Limit,
		Total:     art.Total,
		List:      artRows,
		Class:     classOut,
	}
	writeJSON(w, http.StatusOK, resp)
}

// separateVodPrefixes 为经单独接口输出的短剧来源 ID 前缀，/api/provide/vod 不输出这些来源。
var separateVodPrefixes = []string{dramaplay.HuangguoTagsIDPrefix, dramaplay.XyezyIDPrefix}

// vodScope 按作品/分类 ID 前缀拆分短剧来源：only 只输出该前缀，exclude 排除其中任一前缀。
type vodScope struct {
	only    string
	exclude []string
}

func (s vodScope) allows(id string) bool {
	if s.only != "" && !strings.HasPrefix(id, s.only) {
		return false
	}
	for _, prefix := range s.exclude {
		if strings.HasPrefix(id, prefix) {
			return false
		}
	}
	return true
}

func (h *Handler) handleProvideVod(w http.ResponseWriter, r *http.Request, scope vodScope) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	q := r.URL.Query()
	ac := strings.ToLower(strings.TrimSpace(q.Get("ac")))
	if ac == "" {
		ac = "list"
	}
	if ac != "list" && ac != "detail" && ac != "videolist" {
		writeError(w, http.StatusBadRequest, "ac must be list or detail")
		return
	}
	// videolist 为 MacCMS 旧版采集参数，等同 detail。
	detail := ac != "list"
	page := 1
	if pg, err := strconv.Atoi(strings.TrimSpace(q.Get("pg"))); err == nil && pg > 0 {
		page = pg
	}

	books, err := h.repo.SearchBooks(r.Context(), model.BookSearchRequest{
		Type: "drama",
		Page: page,
		Search: model.BookSearchParams{
			CategoryID:        strings.TrimSpace(q.Get("t")),
			Search:            strings.TrimSpace(q.Get("wd")),
			Duration:          strings.TrimSpace(q.Get("h")),
			Sort:              "update",
			IDs:               parseIDs(strings.TrimSpace(q.Get("ids"))),
			IDPrefix:          scope.only,
			ExcludeIDPrefixes: scope.exclude,
		},
	})
	if err != nil {
		status := http.StatusBadRequest
		if strings.Contains(err.Error(), "database is not configured") {
			status = http.StatusInternalServerError
		}
		writeError(w, status, err.Error())
		return
	}
	if books == nil || books.Vod == nil {
		writeError(w, http.StatusInternalServerError, "empty vod result")
		return
	}
	vod := books.Vod

	cats, err := h.repo.Categories(r.Context(), "drama")
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	typeNameByID := map[string]string{}
	classRows := make([]model.ProvideClassRow, 0, len(cats.Class))
	for _, c := range cats.Class {
		if !scope.allows(c.TypeID) {
			continue
		}
		typeNameByID[c.TypeID] = c.TypeName
		classRows = append(classRows, model.CategoryClassToProvideClass(c))
	}

	var meta map[string]model.DramaMeta
	if detail {
		ids := make([]string, 0, len(vod.List))
		for _, row := range vod.List {
			ids = append(ids, row.VodID)
		}
		if meta, err = h.repo.DramaMeta(r.Context(), ids); err != nil {
			fmt.Fprintf(h.logger, "[OpenAPI] vod detail meta failed: err=%v\n", err)
		}
	}
	publicPrefix := h.repo.PublicPrefix()
	items := make([]model.ProvideVodRow, 0, len(vod.List))
	for _, row := range vod.List {
		item := row
		item.TypeName = typeNameByID[item.TypeID]
		item.VodPic = storage.PublicURL(publicPrefix, item.VodPic)
		// 备注 / 连载数按实际输出的可播剧集计（源站 chapter_count 含付费等无播放地址的剧集），list 与 detail 一致。
		playURL, err := h.repo.DramaPlayURL(r.Context(), item.VodID)
		if err != nil {
			fmt.Fprintf(h.logger, "[OpenAPI] vod episodes failed: vod_id=%s err=%v\n", item.VodID, err)
		} else if available := model.VodPlayURLEpisodes(playURL); available > 0 {
			item.VodRemarks = model.DramaAvailableRemarks(available, int64(item.VodTotal), int64(item.VodIsend))
			item.VodSerial = strconv.FormatInt(available, 10)
		}
		if detail {
			if m, ok := meta[item.VodID]; ok {
				item.VodContent = m.Description
				item.VodTag = m.Tags
				item.VodActor = m.Actors
				item.VodDuration = m.Duration
			}
			item.VodPlayURL = playURL
			item.VodPlayServer = "no"
		}
		items = append(items, item)
	}

	resp := model.ProvideListResponse[model.ProvideVodRow]{
		Code:      1,
		Msg:       "数据列表",
		Page:      vod.Page,
		Pagecount: vod.Pagecount,
		Limit:     vod.Limit,
		Total:     vod.Total,
		List:      items,
		Class:     classRows,
	}
	writeJSON(w, http.StatusOK, resp)
}

// handlePlayDrama 为播放地址会过期的剧集换取当前签名地址并 302 跳转；源站 m3u8 允许跨域，播放器直接从源站拉流。
func (h *Handler) handlePlayDrama(w http.ResponseWriter, r *http.Request, name string) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	w.Header().Set("Access-Control-Allow-Origin", "*")
	w.Header().Set("Cache-Control", "no-store")
	chapterID := strings.TrimSuffix(name, ".m3u8")
	if chapterID == "" || strings.Contains(chapterID, "/") {
		http.NotFound(w, r)
		return
	}
	if h.plays == nil {
		writeError(w, http.StatusServiceUnavailable, "drama play resolver is not configured")
		return
	}
	ref, err := h.repo.DramaChapterRef(r.Context(), chapterID)
	if errors.Is(err, repository.ErrChapterNotFound) {
		http.NotFound(w, r)
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	target, err := h.plays.Resolve(r.Context(), ref)
	if err != nil {
		fmt.Fprintf(h.logger, "[OpenAPI] drama play resolve failed: chapter_id=%s resolver=%s err=%v\n", chapterID, ref.Resolver, err)
		writeError(w, http.StatusBadGateway, "play url unavailable")
		return
	}
	http.Redirect(w, r, target, http.StatusFound)
}

func parseIDs(ids string) []string {
	var out []string
	seen := map[string]bool{}
	for _, id := range strings.Split(ids, ",") {
		id = strings.TrimSpace(id)
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		out = append(out, id)
	}
	return out
}

type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (r *statusRecorder) WriteHeader(status int) {
	r.status = status
	r.ResponseWriter.WriteHeader(status)
}

func (h *Handler) handleDoc(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	w.Header().Set("content-type", "text/html; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	if r.Method == http.MethodHead {
		return
	}
	_, _ = w.Write([]byte(docHTML))
}

func writeError(w http.ResponseWriter, status int, message string) {
	writeJSON(w, status, model.ErrorResponse{Code: httpErrToAPICode(status), Msg: message})
}

func httpErrToAPICode(status int) int {
	switch status {
	case http.StatusBadRequest:
		return 1001
	case http.StatusNotFound:
		return 1002
	case http.StatusMethodNotAllowed:
		return 1003
	case http.StatusInternalServerError:
		return 1999
	default:
		if status >= 400 && status < 500 {
			return 1001
		}
		return 1999
	}
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("content-type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}
