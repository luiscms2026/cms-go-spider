package spider

import (
	"context"
	"fmt"
	"net/url"
	"strings"
	"testing"
	"time"

	"maccms_spider/internal/config"
)

// xyezyFakeGetter 按请求参数返回接口数据，并记录请求过的地址。
type xyezyFakeGetter struct {
	pages map[string]string
	urls  []string
}

func (g *xyezyFakeGetter) Get(_ context.Context, target string) (string, string, error) {
	g.urls = append(g.urls, target)
	u, err := url.Parse(target)
	if err != nil {
		return "", "", err
	}
	q := u.Query()
	key := q.Get("ac") + ":" + q.Get("pg")
	body, ok := g.pages[key]
	if !ok {
		return "", "", fmt.Errorf("unexpected request %s", target)
	}
	return body, target, nil
}

func xyezyExecHasArg(query string, want any) bool {
	for _, exec := range fakeExecs {
		if !strings.Contains(exec.query, query) {
			continue
		}
		for _, arg := range exec.args {
			if arg.Value == want {
				return true
			}
		}
	}
	return false
}

func TestXyezyAPIURL(t *testing.T) {
	for _, raw := range []string{"https://xyezy.com", "https://XYEZY.com/", "https://xyezy.com/index.php/label/help.html"} {
		got, err := XyezyAPIURL(config.XyezyDramaConfig{URL: raw})
		if err != nil || got != "https://xyezy.com/api.php/provide/vod/" {
			t.Fatalf("XyezyAPIURL(%q) = %q, %v", raw, got, err)
		}
	}
	if _, err := XyezyAPIURL(config.XyezyDramaConfig{URL: "xyezy.com"}); err == nil {
		t.Fatal("expected error for url without scheme")
	}
}

func TestParseXyezyPlayURL(t *testing.T) {
	eps := parseXyezyPlayURL("xyem3u8", "HD$https://m.example/a/index.m3u8")
	if len(eps) != 1 || eps[0].Name != "HD" || eps[0].URL != "https://m.example/a/index.m3u8" {
		t.Fatalf("unexpected episodes: %+v", eps)
	}
	eps = parseXyezyPlayURL("other$$$xyem3u8", "第1集$https://o.example/1.m3u8$$$第1集$https://m.example/1.m3u8#第2集$https://m.example/2.m3u8#坏$javascript:x")
	if len(eps) != 2 || eps[1].URL != "https://m.example/2.m3u8" {
		t.Fatalf("expected xyem3u8 source to win, got %+v", eps)
	}
	eps = parseXyezyPlayURL("foo", "https://m.example/x.m3u8")
	if len(eps) != 1 || eps[0].Name != "" {
		t.Fatalf("expected fallback source without name, got %+v", eps)
	}
	if eps := parseXyezyPlayURL("xyem3u8", "HD$https://m.example/a.mp4"); len(eps) != 0 {
		t.Fatalf("non-m3u8 url must be ignored: %+v", eps)
	}
}

func TestXyezyDramaCollect(t *testing.T) {
	list := `{"code":1,"msg":"数据列表","page":1,"pagecount":1,"limit":"30","total":2,"list":[],"class":[
		{"type_id":1,"type_pid":0,"type_name":"国产视频"},
		{"type_id":19,"type_pid":0,"type_name":"萝莉少女"},
		{"type_id":38,"type_pid":0,"type_name":"换脸明星"}]}`
	page := `{"code":1,"msg":"数据列表","page":1,"pagecount":1,"limit":"30","total":4,"list":[
		{"vod_id":101,"type_id":1,"vod_name":"可采集","vod_pic":"https://img.example/1.jpg","vod_tag":"剧情,家庭","vod_actor":"",
		 "vod_blurb":"短简介","vod_content":"<p>完整&amp;简介</p>","vod_duration":"12:47","vod_score":"8.0","vod_total":1,"vod_isend":1,
		 "vod_play_from":"xyem3u8","vod_play_url":"HD$https://m.example/101/index.m3u8"},
		{"vod_id":102,"type_id":19,"vod_name":"分类屏蔽","vod_play_from":"xyem3u8","vod_play_url":"HD$https://m.example/102/index.m3u8"},
		{"vod_id":103,"type_id":1,"vod_name":"偷拍某某","vod_play_from":"xyem3u8","vod_play_url":"HD$https://m.example/103/index.m3u8"},
		{"vod_id":104,"type_id":1,"vod_name":"无地址","vod_play_from":"xyem3u8","vod_play_url":""}]}`
	getter := &xyezyFakeGetter{pages: map[string]string{"list:": list, "detail:1": page}}
	db := newFakeDB(t)
	defer db.Close()
	service, err := NewXyezyDramaService(db, getter, config.SpiderConfig{}, config.DramaConfig{Xyezy: config.XyezyDramaConfig{URL: "https://xyezy.com"}})
	if err != nil {
		t.Fatal(err)
	}
	var slept []time.Duration
	service.sleep = func(_ context.Context, d time.Duration) error { slept = append(slept, d); return nil }

	if err := service.StartIncremental(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(getter.urls) != 2 || strings.Contains(getter.urls[1], "h=") {
		t.Fatalf("first round must be a full scan, got %v", getter.urls)
	}
	if len(slept) != 1 || slept[0] <= 0 || slept[0] > xyezyMinInterval {
		t.Fatalf("requests must be spaced by the minimum interval, slept %v", slept)
	}
	if !xyezyExecHasArg("INSERT INTO xjmh_category", "xye_1") || xyezyExecHasArg("INSERT INTO xjmh_category", "xye_19") || xyezyExecHasArg("INSERT INTO xjmh_category", "xye_38") {
		t.Fatal("unexpected categories saved")
	}
	if !xyezyExecHasArg("INSERT INTO xjmh_book", "xye_101") {
		t.Fatal("expected xye_101 saved")
	}
	for _, id := range []string{"xye_102", "xye_103", "xye_104"} {
		if xyezyExecHasArg("INSERT INTO xjmh_book", id) {
			t.Fatalf("%s must be skipped", id)
		}
	}
	if !xyezyExecHasArg("INSERT INTO xjmh_chapter", "xye_101_1") || !xyezyExecHasArg("INSERT INTO xjmh_chapter", "https://m.example/101/index.m3u8") || !xyezyExecHasArg("INSERT INTO xjmh_chapter", "正片") {
		t.Fatal("expected chapter with direct m3u8 content")
	}
	if !xyezyExecHasArg("INSERT INTO xjmh_drama_meta", "完整&简介") || !xyezyExecHasArg("INSERT INTO xjmh_drama_meta", "12:47") {
		t.Fatal("expected cleaned description and duration in meta")
	}

	// 第二轮为增量：带 h= 参数只取上一轮以来更新的作品。
	getter.urls = nil
	if err := service.StartIncremental(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(getter.urls) != 2 || !strings.Contains(getter.urls[1], "&h=") {
		t.Fatalf("second round must be incremental with h=, got %v", getter.urls)
	}
}
