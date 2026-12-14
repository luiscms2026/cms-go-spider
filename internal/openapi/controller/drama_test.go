package controller

import (
	"context"
	"database/sql/driver"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"maccms_spider/internal/dramaplay"
	"maccms_spider/internal/openapi/model"
	"maccms_spider/internal/openapi/repository"
)

var dramaBookColumns = []string{"id", "type", "title", "chapter_count", "read_count", "score", "vip_free", "source_status", "category_id", "category_ids", "cover_url", "source_cover_url", "update_time"}

var dramaChapterColumns = []string{"id", "type", "book_id", "chapter_name", "sequence", "sort", "cover_url", "source_cover_url", "content", "source_content", "free_flag", "vip_free", "free", "need_gold", "score", "flag", "fill", "golds"}

func dramaTestDB(t *testing.T) func(string, []driver.NamedValue) (driver.Rows, error) {
	return func(query string, args []driver.NamedValue) (driver.Rows, error) {
		switch {
		case strings.Contains(query, "COUNT(*) FROM xjmh_book"):
			if !hasArg(args, "drama") {
				t.Fatalf("vod must query type=drama, got %#v", args)
			}
			return &openRows{columns: []string{"total"}, rows: [][]driver.Value{{int64(2)}}}, nil
		case strings.Contains(query, "FROM xjmh_book"):
			updated := time.Date(2026, 9, 28, 10, 0, 0, 0, time.UTC)
			return &openRows{columns: dramaBookColumns, rows: [][]driver.Value{
				{"283", "drama", "父女乌龙", int64(2), "1万", nil, true, int64(0), "都市", `["都市"]`, "data/uploads/covers/book/283/c.jpg", nil, updated},
				{"hg_7012", "drama", "漂亮干姐姐", int64(1), nil, "8.7", false, int64(1), "hg_24", `["hg_24"]`, nil, nil, updated},
			}}, nil
		case strings.Contains(query, "FROM xjmh_category"):
			return &openRows{columns: []string{"id", "type", "category_name", "sort", "status", "count", "pic_url", "is_reco"}, rows: [][]driver.Value{
				{"都市", "drama", "都市", int64(1), int64(1), int64(0), nil, int64(0)},
				{"hg_24", "drama", "AI成人短剧", int64(3000), int64(1), int64(0), nil, int64(0)},
			}}, nil
		case strings.Contains(query, "FROM xjmh_drama_meta"):
			return &openRows{columns: []string{"id", "description", "tags", "actors", "duration"}, rows: [][]driver.Value{
				{"283", "父女误会", "都市,喜剧", nil, nil},
			}}, nil
		case strings.Contains(query, "FROM xjmh_chapter WHERE type = ? AND book_id = ?"):
			if hasArg(args, "283") {
				return &openRows{columns: dramaChapterColumns, rows: [][]driver.Value{
					{"1001", "drama", "283", "第1集", int64(1), int64(1), nil, nil, "https://vvv.example/1/playlist.m3u8", `[{"playUrl":"https://vvv.example/1/playlist.m3u8"}]`, true, false, true, int64(1), nil, "免费", nil, int64(0)},
					{"1002", "drama", "283", "第2集", int64(2), int64(2), nil, nil, nil, nil, false, false, false, int64(2), nil, "付费", nil, int64(0)},
				}}, nil
			}
			return &openRows{columns: dramaChapterColumns, rows: [][]driver.Value{
				{"hg_7012_1", "drama", "hg_7012", "正片", int64(1), int64(1), nil, nil, nil, `{"resolver":"huangguo","id":"7012","ep":1}`, true, false, true, int64(1), nil, "免费", nil, int64(0)},
			}}, nil
		case strings.Contains(query, "SELECT book_id, content, source_content FROM xjmh_chapter"):
			cols := []string{"book_id", "content", "source_content"}
			switch {
			case hasArg(args, "hg_7012_1"):
				return &openRows{columns: cols, rows: [][]driver.Value{{"hg_7012", nil, `{"resolver":"huangguo","id":"7012","ep":1}`}}}, nil
			case hasArg(args, "1001"):
				return &openRows{columns: cols, rows: [][]driver.Value{{"283", "https://vvv.example/1/playlist.m3u8", `[{"playUrl":"https://vvv.example/1/playlist.m3u8"}]`}}}, nil
			case hasArg(args, "x9"):
				return &openRows{columns: cols, rows: [][]driver.Value{{"x9book", "https://fixed.example/x.m3u8", nil}}}, nil
			}
			return &openRows{columns: cols}, nil
		}
		t.Fatalf("unexpected query: %s", query)
		return nil, nil
	}
}

func newDramaTestHandler(t *testing.T, resolver PlayResolver) http.Handler {
	db := openTestDB(t, dramaTestDB(t))
	repo := repository.New(db, model.Config{StorageRoot: t.TempDir(), PublicPrefix: "http://api.example", PageSize: 20, MaxPageSize: 200})
	return NewHandlerWithOptions(repo, Options{Logger: io.Discard, PlayResolver: resolver})
}

func TestProvideVodListReturnsMacCMSVodRows(t *testing.T) {
	rec := httptest.NewRecorder()
	newDramaTestHandler(t, nil).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/provide/vod/?ac=list&pg=1", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	var resp model.ProvideListResponse[model.ProvideVodRow]
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if resp.Code != 1 || resp.Total != 2 || len(resp.List) != 2 || len(resp.Class) != 2 {
		t.Fatalf("unexpected response: %s", rec.Body.String())
	}
	first := resp.List[0]
	if first.VodID != "283" || first.TypeName != "都市" || first.VodRemarks != "更新至1集" || first.VodSerial != "1" || first.VodTotal != 2 || first.VodPlayFrom != "dplayer" ||
		first.VodPic != "http://api.example/data/uploads/covers/book/283/c.jpg" || first.VodTime != "2026-09-28 10:00:00" {
		t.Fatalf("unexpected first row: %+v", first)
	}
	if first.VodPlayURL != "" {
		t.Fatalf("list must not include play url, got %q", first.VodPlayURL)
	}
	if second := resp.List[1]; second.VodRemarks != "正片" || second.VodIsend != 1 || second.TypeName != "AI成人短剧" {
		t.Fatalf("unexpected second row: %+v", second)
	}
}

func TestProvideVodDetailBuildsPlayURLsAndMeta(t *testing.T) {
	rec := httptest.NewRecorder()
	newDramaTestHandler(t, nil).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/provide/vod/?ac=detail&ids=283,hg_7012", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	var resp model.ProvideListResponse[model.ProvideVodRow]
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	pp, hg := resp.List[0], resp.List[1]
	// 付费剧集没有播放地址，不输出。
	// PP短剧 CDN 需播放时加签，同样输出代理地址。
	if pp.VodPlayURL != "第1集$http://api.example/play/drama/1001.m3u8" {
		t.Fatalf("unexpected pp play url %q", pp.VodPlayURL)
	}
	// 源站 2 集中 1 集付费无地址：备注 / 连载数与播放列表一致，vod_total 保留源站集数。
	if pp.VodRemarks != "更新至1集" || pp.VodSerial != "1" || pp.VodTotal != 2 {
		t.Fatalf("remarks must follow playable episodes: %+v", pp)
	}
	if hg.VodRemarks != "正片" || hg.VodSerial != "1" {
		t.Fatalf("unexpected hg remarks: %+v", hg)
	}
	if pp.VodContent != "父女误会" || pp.VodTag != "都市,喜剧" {
		t.Fatalf("unexpected pp meta: %+v", pp)
	}
	if hg.VodPlayURL != "正片$http://api.example/play/drama/hg_7012_1.m3u8" {
		t.Fatalf("unexpected proxied play url %q", hg.VodPlayURL)
	}
}

type stubPlayResolver struct {
	url  string
	err  error
	refs []dramaplay.Ref
}

func (s *stubPlayResolver) Resolve(_ context.Context, ref dramaplay.Ref) (string, error) {
	s.refs = append(s.refs, ref)
	return s.url, s.err
}

func TestPlayDramaRedirectsToResolvedURL(t *testing.T) {
	resolver := &stubPlayResolver{url: "https://cdn.example/a.m3u8?auth_key=1"}
	rec := httptest.NewRecorder()
	newDramaTestHandler(t, resolver).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/play/drama/hg_7012_1.m3u8", nil))
	if rec.Code != http.StatusFound || rec.Header().Get("Location") != resolver.url {
		t.Fatalf("expected redirect, got %d %q: %s", rec.Code, rec.Header().Get("Location"), rec.Body.String())
	}
	if rec.Header().Get("Access-Control-Allow-Origin") != "*" {
		t.Fatal("expected CORS header for browser players")
	}
	if len(resolver.refs) != 1 || resolver.refs[0] != (dramaplay.Ref{Resolver: "huangguo", ID: "7012", Ep: 1}) {
		t.Fatalf("unexpected refs %+v", resolver.refs)
	}
}

func TestPlayDramaSignsPPDramaURL(t *testing.T) {
	resolver := &stubPlayResolver{url: "https://vvv.example/1/playlist.m3u8?sign=s&t=1"}
	rec := httptest.NewRecorder()
	newDramaTestHandler(t, resolver).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/play/drama/1001.m3u8", nil))
	if rec.Code != http.StatusFound || rec.Header().Get("Location") != resolver.url {
		t.Fatalf("expected redirect, got %d %q: %s", rec.Code, rec.Header().Get("Location"), rec.Body.String())
	}
	want := dramaplay.Ref{Resolver: dramaplay.PPDramaResolver, ID: "https://vvv.example/1/playlist.m3u8"}
	if len(resolver.refs) != 1 || resolver.refs[0] != want {
		t.Fatalf("unexpected refs %+v", resolver.refs)
	}
}

func TestPlayDramaErrors(t *testing.T) {
	cases := []struct {
		name     string
		resolver PlayResolver
		path     string
		want     int
	}{
		{"no resolver", nil, "/play/drama/hg_7012_1.m3u8", http.StatusServiceUnavailable},
		{"unknown chapter", &stubPlayResolver{url: "x"}, "/play/drama/missing.m3u8", http.StatusNotFound},
		{"fixed url chapter of non-pp book is not proxied", &stubPlayResolver{url: "x"}, "/play/drama/x9.m3u8", http.StatusNotFound},
		{"resolver failure", &stubPlayResolver{err: errors.New("source down")}, "/play/drama/hg_7012_1.m3u8", http.StatusBadGateway},
	}
	for _, tc := range cases {
		rec := httptest.NewRecorder()
		newDramaTestHandler(t, tc.resolver).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, tc.path, nil))
		if rec.Code != tc.want {
			t.Fatalf("%s: expected %d, got %d: %s", tc.name, tc.want, rec.Code, rec.Body.String())
		}
	}
}

func TestProvideVodDetailAlwaysOutputsContentAndTag(t *testing.T) {
	rec := httptest.NewRecorder()
	newDramaTestHandler(t, nil).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/provide/vod/?ac=detail&ids=hg_7012", nil))
	var resp struct {
		List []map[string]any `json:"list"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	var hg map[string]any
	for _, row := range resp.List {
		if row["vod_id"] == "hg_7012" {
			hg = row
		}
	}
	if hg == nil {
		t.Fatalf("hg_7012 missing: %s", rec.Body.String())
	}
	// MacCMS 新增入库时缺少 vod_content / vod_tag 会中断采集，空值也必须输出。
	for _, key := range []string{"vod_content", "vod_tag"} {
		if _, ok := hg[key]; !ok {
			t.Fatalf("expected %s key in %s", key, rec.Body.String())
		}
	}
}
