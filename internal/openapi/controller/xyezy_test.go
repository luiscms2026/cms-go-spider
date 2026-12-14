package controller

import (
	"database/sql/driver"
	"io"
	"strings"
	"testing"
	"time"

	"maccms_spider/internal/dramaplay"
	"maccms_spider/internal/openapi/model"
	"maccms_spider/internal/openapi/repository"
)

// xyezyTestDB 模拟数据库：xjmh_book 按查询中的 ID 前缀条件（= 只保留、<> 排除）过滤三个来源的作品。
func xyezyTestDB(t *testing.T) func(string, []driver.NamedValue) (driver.Rows, error) {
	updated := time.Date(2026, 11, 8, 10, 0, 0, 0, time.UTC)
	books := [][]driver.Value{
		{"283", "drama", "父女乌龙", int64(1), nil, nil, false, int64(0), "都市", `["都市"]`, nil, nil, updated},
		{"hgt_6acb5db1bc28aa7e48532b8d", "drama", "下班后的队长", int64(1), nil, nil, false, int64(1), "hgt_guoguonvshen", `["hgt_guoguonvshen"]`, nil, nil, updated},
		{"xye_38609", "drama", "星夜作品", int64(1), "8.0", nil, false, int64(1), "xye_1", `["xye_1"]`, "data/uploads/covers/book/xye/c.jpg", nil, updated},
	}
	prefixes := []string{dramaplay.HuangguoTagsIDPrefix, dramaplay.XyezyIDPrefix}
	filter := func(query string, args []driver.NamedValue) [][]driver.Value {
		var used []string
		for _, p := range prefixes {
			if hasArg(args, p) {
				used = append(used, p)
			}
		}
		only := strings.Contains(query, "LEFT(id, ?) = ?")
		var out [][]driver.Value
		for _, row := range books {
			id := row[0].(string)
			match := false
			for _, p := range used {
				match = match || strings.HasPrefix(id, p)
			}
			if only && !match || !only && match {
				continue
			}
			out = append(out, row)
		}
		return out
	}
	return func(query string, args []driver.NamedValue) (driver.Rows, error) {
		switch {
		case strings.Contains(query, "COUNT(*) FROM xjmh_book"):
			return &openRows{columns: []string{"total"}, rows: [][]driver.Value{{int64(len(filter(query, args)))}}}, nil
		case strings.Contains(query, "FROM xjmh_book"):
			return &openRows{columns: dramaBookColumns, rows: filter(query, args)}, nil
		case strings.Contains(query, "FROM xjmh_category"):
			return &openRows{columns: []string{"id", "type", "category_name", "sort", "status", "count", "pic_url", "is_reco"}, rows: [][]driver.Value{
				{"都市", "drama", "都市", int64(1), int64(1), int64(0), nil, int64(0)},
				{"hgt_guoguonvshen", "drama", "果果女神", int64(4000), int64(1), int64(0), nil, int64(0)},
				{"xye_1", "drama", "国产视频", int64(5000), int64(1), int64(0), nil, int64(0)},
			}}, nil
		case strings.Contains(query, "FROM xjmh_drama_meta"):
			return &openRows{columns: []string{"id", "description", "tags", "actors", "duration"}, rows: [][]driver.Value{
				{"xye_38609", "简介", "剧情,家庭", "", "12:47"},
			}}, nil
		case strings.Contains(query, "FROM xjmh_chapter WHERE type = ? AND book_id = ?"):
			bookID := "283"
			for _, row := range books {
				if hasArg(args, row[0]) {
					bookID = row[0].(string)
				}
			}
			return &openRows{columns: dramaChapterColumns, rows: [][]driver.Value{
				{bookID + "_1", "drama", bookID, "正片", int64(1), int64(1), nil, nil, "https://m.example/" + bookID + "/index.m3u8", nil, true, false, true, int64(1), nil, "免费", nil, int64(0)},
			}}, nil
		}
		t.Fatalf("unexpected query: %s", query)
		return nil, nil
	}
}

func TestProvideXyezyVodSeparatesSources(t *testing.T) {
	db := openTestDB(t, xyezyTestDB(t))
	repo := repository.New(db, model.Config{StorageRoot: t.TempDir(), PublicPrefix: "http://api.example", PageSize: 20, MaxPageSize: 200})
	h := NewHandlerWithOptions(repo, Options{Logger: io.Discard})

	resp := getVod(t, h, "/api/provide/xyezy/vod/?ac=detail")
	if resp.Code != 1 || resp.Total != 1 || len(resp.List) != 1 || len(resp.Class) != 1 || resp.Class[0].TypeID != "xye_1" {
		t.Fatalf("unexpected xyezy response: %+v", resp)
	}
	item := resp.List[0]
	if item.VodID != "xye_38609" || item.TypeName != "国产视频" || item.VodPic != "http://api.example/data/uploads/covers/book/xye/c.jpg" {
		t.Fatalf("unexpected item: %+v", item)
	}
	if item.VodPlayURL != "正片$https://m.example/xye_38609/index.m3u8" || item.VodContent != "简介" || item.VodDuration != "12:47" {
		t.Fatalf("unexpected detail fields: play=%q content=%q duration=%q", item.VodPlayURL, item.VodContent, item.VodDuration)
	}

	resp = getVod(t, h, "/api/provide/vod/?ac=list")
	if resp.Total != 1 || len(resp.List) != 1 || resp.List[0].VodID != "283" || len(resp.Class) != 1 || resp.Class[0].TypeID != "都市" {
		t.Fatalf("/api/provide/vod must exclude huangguo_tags and xyezy content: %+v", resp)
	}

	resp = getVod(t, h, "/api/provide/huangguo/vod/?ac=list")
	if resp.Total != 1 || resp.List[0].VodID != "hgt_6acb5db1bc28aa7e48532b8d" || len(resp.Class) != 1 || resp.Class[0].TypeID != "hgt_guoguonvshen" {
		t.Fatalf("/api/provide/huangguo/vod must only return huangguo_tags content: %+v", resp)
	}
}
