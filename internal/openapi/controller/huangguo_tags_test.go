package controller

import (
	"context"
	"database/sql/driver"
	"encoding/json"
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

// huangguoTagsTestDB 模拟数据库：xjmh_book 只返回符合前缀条件的作品，并记录书目查询条件。
func huangguoTagsTestDB(t *testing.T, bookQueries *[]string) func(string, []driver.NamedValue) (driver.Rows, error) {
	updated := time.Date(2026, 11, 3, 10, 0, 0, 0, time.UTC)
	books := [][]driver.Value{
		{"283", "drama", "父女乌龙", int64(1), nil, nil, false, int64(0), "都市", `["都市"]`, nil, nil, updated},
		{"hgt_6acb5db1bc28aa7e48532b8d", "drama", "下班后的队长", int64(1), nil, nil, false, int64(1), "hgt_guoguonvshen", `["hgt_guoguonvshen"]`, "data/uploads/covers/book/hgt/c.jpg", nil, updated},
	}
	filter := func(query string) [][]driver.Value {
		var out [][]driver.Value
		for _, row := range books {
			isTags := strings.HasPrefix(row[0].(string), dramaplay.HuangguoTagsIDPrefix)
			if strings.Contains(query, "LEFT(id, ?) = ?") && !isTags || strings.Contains(query, "LEFT(id, ?) <> ?") && isTags {
				continue
			}
			out = append(out, row)
		}
		return out
	}
	return func(query string, args []driver.NamedValue) (driver.Rows, error) {
		switch {
		case strings.Contains(query, "COUNT(*) FROM xjmh_book"):
			*bookQueries = append(*bookQueries, query)
			if !hasArg(args, dramaplay.HuangguoTagsIDPrefix) {
				t.Fatalf("vod query must filter by %s prefix, got %#v", dramaplay.HuangguoTagsIDPrefix, args)
			}
			return &openRows{columns: []string{"total"}, rows: [][]driver.Value{{int64(len(filter(query)))}}}, nil
		case strings.Contains(query, "FROM xjmh_book"):
			return &openRows{columns: dramaBookColumns, rows: filter(query)}, nil
		case strings.Contains(query, "FROM xjmh_category"):
			return &openRows{columns: []string{"id", "type", "category_name", "sort", "status", "count", "pic_url", "is_reco"}, rows: [][]driver.Value{
				{"都市", "drama", "都市", int64(1), int64(1), int64(0), nil, int64(0)},
				{"hgt_guoguonvshen", "drama", "果果女神", int64(4000), int64(1), int64(0), nil, int64(0)},
			}}, nil
		case strings.Contains(query, "FROM xjmh_drama_meta"):
			return &openRows{columns: []string{"id", "description", "tags", "actors", "duration"}, rows: [][]driver.Value{
				{"hgt_6acb5db1bc28aa7e48532b8d", "简介", "日常,女友", "姜汉娜 Hana", "09:41"},
			}}, nil
		case strings.Contains(query, "FROM xjmh_chapter WHERE type = ? AND book_id = ?"):
			if hasArg(args, "283") {
				return &openRows{columns: dramaChapterColumns, rows: [][]driver.Value{
					{"1001", "drama", "283", "第1集", int64(1), int64(1), nil, nil, "https://vvv.example/1.m3u8", nil, true, false, true, int64(1), nil, "免费", nil, int64(0)},
				}}, nil
			}
			return &openRows{columns: dramaChapterColumns, rows: [][]driver.Value{
				{"hgt_6acb5db1bc28aa7e48532b8d_1", "drama", "hgt_6acb5db1bc28aa7e48532b8d", "正片", int64(1), int64(1), nil, nil, nil,
					`{"resolver":"huangguo_tags","id":"6acb5db1bc28aa7e48532b8d/bktadminup/a.m3u8","ep":1}`, true, false, true, int64(1), nil, "免费", nil, int64(0)},
			}}, nil
		case strings.Contains(query, "SELECT book_id, content, source_content FROM xjmh_chapter"):
			return &openRows{columns: []string{"book_id", "content", "source_content"}, rows: [][]driver.Value{
				{"hgt_6acb5db1bc28aa7e48532b8d", nil, `{"resolver":"huangguo_tags","id":"6acb5db1bc28aa7e48532b8d/bktadminup/a.m3u8","ep":1}`},
			}}, nil
		}
		t.Fatalf("unexpected query: %s", query)
		return nil, nil
	}
}

type staticPlayResolver struct{ prefix string }

func (r staticPlayResolver) Resolve(_ context.Context, ref dramaplay.Ref) (string, error) {
	return r.prefix + ref.ID, nil
}

func getVod(t *testing.T, h http.Handler, target string) model.ProvideListResponse[model.ProvideVodRow] {
	t.Helper()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, target, nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("%s: expected 200, got %d: %s", target, rec.Code, rec.Body.String())
	}
	var resp model.ProvideListResponse[model.ProvideVodRow]
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	return resp
}

func TestProvideHuangguoVodOnlyReturnsHuangguoTagsContent(t *testing.T) {
	var queries []string
	db := openTestDB(t, huangguoTagsTestDB(t, &queries))
	repo := repository.New(db, model.Config{StorageRoot: t.TempDir(), PublicPrefix: "http://api.example", PageSize: 20, MaxPageSize: 200})
	h := NewHandlerWithOptions(repo, Options{Logger: io.Discard, PlayResolver: staticPlayResolver{prefix: "https://media.example/"}})

	resp := getVod(t, h, "/api/provide/huangguo/vod/?ac=detail")
	if resp.Code != 1 || resp.Total != 1 || len(resp.List) != 1 || len(resp.Class) != 1 {
		t.Fatalf("unexpected response: %+v", resp)
	}
	if resp.Class[0].TypeID != "hgt_guoguonvshen" || resp.Class[0].TypeName != "果果女神" {
		t.Fatalf("unexpected class: %+v", resp.Class)
	}
	item := resp.List[0]
	if item.VodID != "hgt_6acb5db1bc28aa7e48532b8d" || item.TypeName != "果果女神" || item.VodPic != "http://api.example/data/uploads/covers/book/hgt/c.jpg" {
		t.Fatalf("unexpected item: %+v", item)
	}
	if item.VodPlayURL != "正片$http://api.example/play/drama/hgt_6acb5db1bc28aa7e48532b8d_1.m3u8" || item.VodContent != "简介" || item.VodActor != "姜汉娜 Hana" {
		t.Fatalf("unexpected detail fields: play=%q content=%q actor=%q", item.VodPlayURL, item.VodContent, item.VodActor)
	}

	resp = getVod(t, h, "/api/provide/vod/?ac=list")
	if resp.Total != 1 || len(resp.List) != 1 || resp.List[0].VodID != "283" || len(resp.Class) != 1 || resp.Class[0].TypeID != "都市" {
		t.Fatalf("/api/provide/vod must exclude huangguo_tags content: %+v", resp)
	}
	if len(queries) != 2 || !strings.Contains(queries[0], "LEFT(id, ?) = ?") || !strings.Contains(queries[1], "LEFT(id, ?) <> ?") {
		t.Fatalf("unexpected book queries: %v", queries)
	}

	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/play/drama/hgt_6acb5db1bc28aa7e48532b8d_1.m3u8", nil))
	if rec.Code != http.StatusFound || rec.Header().Get("Location") != "https://media.example/6acb5db1bc28aa7e48532b8d/bktadminup/a.m3u8" {
		t.Fatalf("unexpected play redirect: %d %s", rec.Code, rec.Header().Get("Location"))
	}
}
