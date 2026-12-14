package controller

import (
	"database/sql/driver"
	"io"
	"strings"
	"testing"
	"time"

	"maccms_spider/internal/openapi/model"
	"maccms_spider/internal/openapi/repository"
)

// hiddenVodTestDB 按查询中的 LEFT(id, ?) <> ? 条件过滤作品，模拟 SQL 层排除暂停输出的来源。
func hiddenVodTestDB(t *testing.T) func(string, []driver.NamedValue) (driver.Rows, error) {
	updated := time.Date(2026, 11, 8, 10, 0, 0, 0, time.UTC)
	books := [][]driver.Value{
		{"283", "drama", "父女乌龙", int64(1), nil, nil, false, int64(0), "都市", `["都市"]`, nil, nil, updated},
		{"hg2_7006", "drama", "漂亮干姐姐", int64(1), nil, nil, false, int64(1), "hg2_duanju", `["hg2_duanju"]`, nil, nil, updated},
	}
	filter := func(args []driver.NamedValue) [][]driver.Value {
		var excluded []string
		for i := 0; i+1 < len(args); i++ {
			if n, ok := args[i].Value.(int64); ok {
				if prefix, ok := args[i+1].Value.(string); ok && int64(len([]rune(prefix))) == n {
					excluded = append(excluded, prefix)
				}
			}
		}
		var out [][]driver.Value
	next:
		for _, row := range books {
			for _, prefix := range excluded {
				if strings.HasPrefix(row[0].(string), prefix) {
					continue next
				}
			}
			out = append(out, row)
		}
		return out
	}
	return func(query string, args []driver.NamedValue) (driver.Rows, error) {
		switch {
		case strings.Contains(query, "COUNT(*) FROM xjmh_book"):
			if strings.Count(query, "LEFT(id, ?) <> ?") != 3 || !hasArg(args, "hg2_") || !hasArg(args, "hgt_") || !hasArg(args, "xye_") {
				t.Fatalf("vod must exclude hgt_, xye_ and hidden hg2_, got %s %#v", query, args)
			}
			return &openRows{columns: []string{"total"}, rows: [][]driver.Value{{int64(len(filter(args)))}}}, nil
		case strings.Contains(query, "FROM xjmh_book"):
			return &openRows{columns: dramaBookColumns, rows: filter(args)}, nil
		case strings.Contains(query, "FROM xjmh_category"):
			return &openRows{columns: []string{"id", "type", "category_name", "sort", "status", "count", "pic_url", "is_reco"}, rows: [][]driver.Value{
				{"都市", "drama", "都市", int64(1), int64(1), int64(0), nil, int64(0)},
				{"hg2_duanju", "drama", "AI成人短剧", int64(3000), int64(1), int64(0), nil, int64(0)},
			}}, nil
		case strings.Contains(query, "FROM xjmh_chapter WHERE type = ? AND book_id = ?"):
			return &openRows{columns: dramaChapterColumns, rows: [][]driver.Value{
				{"1001", "drama", "283", "第1集", int64(1), int64(1), nil, nil, "https://vvv.example/1.m3u8", nil, true, false, true, int64(1), nil, "免费", nil, int64(0)},
			}}, nil
		}
		t.Fatalf("unexpected query: %s", query)
		return nil, nil
	}
}

func TestProvideVodOmitsHiddenPrefixes(t *testing.T) {
	db := openTestDB(t, hiddenVodTestDB(t))
	repo := repository.New(db, model.Config{StorageRoot: t.TempDir(), PublicPrefix: "http://api.example", PageSize: 20, MaxPageSize: 200})
	h := NewHandlerWithOptions(repo, Options{Logger: io.Discard, HiddenVodPrefixes: []string{" hg2_ ", ""}})

	resp := getVod(t, h, "/api/provide/vod/?ac=list")
	if resp.Total != 1 || len(resp.List) != 1 || resp.List[0].VodID != "283" {
		t.Fatalf("hidden hg2_ dramas must not be listed: %+v", resp.List)
	}
	if len(resp.Class) != 1 || resp.Class[0].TypeID != "都市" {
		t.Fatalf("hidden hg2_ categories must not be listed: %+v", resp.Class)
	}
}
