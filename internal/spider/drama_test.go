package spider

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"maccms_spider/internal/config"
)

func TestDramaFilterMatchesCaseInsensitive(t *testing.T) {
	f := newDramaFilter([]string{" JK ", "萝莉", ""})
	if kw := f.match("清纯jk少女"); kw != "jk" {
		t.Fatalf("expected jk match, got %q", kw)
	}
	if kw := f.match("都市", "萝莉精灵"); kw != "萝莉" {
		t.Fatalf("expected 萝莉 match, got %q", kw)
	}
	if kw := f.match("霸道总裁"); kw != "" {
		t.Fatalf("unexpected match %q", kw)
	}
	if kw := newDramaFilter(nil).match("萝莉"); kw != "" {
		t.Fatalf("empty filter must not match, got %q", kw)
	}
}

func TestXJMHDramaCollectsOnlyPlayableVipFreeVideos(t *testing.T) {
	var detailIDs []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		switch r.URL.Path {
		case "/index/login":
			io.WriteString(w, `{"error":"","code":200,"data":{"token":"token-1"}}`)
		case "/index/getConfig":
			io.WriteString(w, `{"categorys":{"comic":[],"novel":[],"video":[{"_id":{"$oid":"cat-v"},"type":"video","name":"国产传媒","sort":2}]}}`)
		case "/index/searchCategory":
			var req v220SearchCategoryReq
			_ = json.Unmarshal(body, &req)
			if req.Type != "video" {
				io.WriteString(w, `{"total":0,"last_page":1,"data":[],"has_more":false}`)
				return
			}
			if req.Search.VipFree != "1" {
				t.Fatalf("video list must filter vipFree=1, got %s", body)
			}
			io.WriteString(w, `{"total":4,"last_page":1,"has_more":false,"data":[
				{"_id":{"$oid":"vid-a"},"type":"video","title":"可播放","vipFree":true},
				{"_id":{"$oid":"vid-b"},"type":"video","title":"无地址","vipFree":true},
				{"_id":{"$oid":"vid-c"},"type":"video","title":"付费","vipFree":false},
				{"_id":{"$oid":"vid-d"},"type":"video","title":"萝莉主题","vipFree":true}]}`)
		case "/user/video":
			var req map[string]string
			_ = json.Unmarshal(body, &req)
			detailIDs = append(detailIDs, req["id"])
			playURL := ""
			if req["id"] == "vid-a" {
				playURL = "/v221/index/get_play_m3u8/type/play/id/vid-a/expire/1/uid/1/hash/x"
			}
			fmt.Fprintf(w, `{"error":"","code":200,"data":{"book":{"_id":{"$oid":%q},"type":"video","title":"可播放","desc":"简介","readCount":"1万","score":8.6,
				"vipFree":true,"actors":[{"name":"演员甲"}],"tags":["剧情"],"categorys":[{"$oid":"cat-v"}],"duration":"23分43秒",
				"cover":"https://cdn.example/static/v/%s/poster.data","play_url":%q}}}`, req["id"], req["id"], playURL)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	db := newFakeDB(t)
	defer db.Close()
	service := NewService(db, NewClient(server.URL, nil, 0), config.SpiderConfig{FetchChapters: true},
		config.SourceConfig{Username: "u", Password: "p"})
	service.SetDramaConfig(config.DramaConfig{
		ExcludeKeywords: []string{"萝莉"},
		XJMH:            config.XJMHDramaConfig{Types: []string{"video"}},
	})

	if err := service.StartIncremental(context.Background()); err != nil {
		t.Fatal(err)
	}

	if strings.Join(detailIDs, ",") != "vid-a,vid-b" {
		t.Fatalf("detail should only be fetched for unfiltered vip free videos, got %v", detailIDs)
	}
	assertExecArgAt(t, "INSERT INTO xjmh_book", 1, "vid-a")
	assertExecArgAt(t, "INSERT INTO xjmh_book", 2, "drama")
	assertExecArgMissingInQuery(t, "INSERT INTO xjmh_book", "vid-b")
	assertExecArgMissingInQuery(t, "INSERT INTO xjmh_book", "vid-c")
	assertExecArgMissingInQuery(t, "INSERT INTO xjmh_book", "vid-d")
	assertExecArgAt(t, "INSERT INTO xjmh_chapter", 1, "vid-a")
	assertExecArgAt(t, "INSERT INTO xjmh_chapter", 2, "drama")
	assertExecArgAtContains(t, "INSERT INTO xjmh_chapter", 7, `"resolver":"xjmh"`)
	assertExecArgAt(t, "INSERT INTO xjmh_drama_meta", 2, "简介")
	assertExecArgAt(t, "INSERT INTO xjmh_drama_meta", 4, "演员甲")
	assertExecArgAt(t, "INSERT INTO xjmh_category", 1, "cat-v")
	assertExecArgAt(t, "INSERT INTO xjmh_category", 2, "drama")
}

func TestXJMHDramaSkippedWithoutDramaConfig(t *testing.T) {
	var videoListed bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		switch r.URL.Path {
		case "/index/login":
			io.WriteString(w, `{"error":"","code":200,"data":{"token":"token-1"}}`)
		case "/index/getConfig":
			io.WriteString(w, `{"categorys":{}}`)
		case "/index/searchCategory":
			if strings.Contains(string(body), `"type":"video"`) {
				videoListed = true
			}
			io.WriteString(w, `{"total":0,"last_page":1,"data":[],"has_more":false}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	db := newFakeDB(t)
	defer db.Close()
	service := NewService(db, NewClient(server.URL, nil, 0), config.SpiderConfig{}, config.SourceConfig{Username: "u", Password: "p"})
	if err := service.StartIncremental(context.Background()); err != nil {
		t.Fatal(err)
	}
	if videoListed {
		t.Fatal("video list must not be requested when drama config is not set")
	}
}

const huangguoListPage1 = `<html><head><link rel="next" href="https://site.example/duanju/page/2/" /></head><body>
<a href="https://site.example/ai-huanlian/">AI换脸</a>
<div class="card pm-ssp-card" data-ssp-shell></div>
<a class="card" href="https://site.example/duanju/2913-wodenvyou1/" data-track-item-id="2913" data-track-item-type="video" data-track-item-name="漂亮干姐姐">
  <div class="poster"><img class="p-img" src="data:image/gif;base64,R0lGOD" data-src="https://pic.example/2913.jpeg?auth_key=1-0-0-x">
  <span class="eps-flag">更新中 · 8集</span></div>
  <div class="card-info"><h3>漂亮干姐姐</h3><div class="meta"><span>成人短剧 · 4万热度</span><span class="score">★8.7</span></div></div>
</a>
<a class="card" href="https://site.example/duanju/5000-wanjieju/" data-track-item-id="5000" data-track-item-type="video" data-track-item-name="完结剧">
  <div class="poster"><img class="p-img" data-src="https://pic.example/5000.jpeg"><span class="eps-flag">已完结 · 3集</span></div>
  <div class="card-info"><h3>完结剧</h3><div class="meta"><span>成人短剧 · 1万热度</span></div></div>
</a>
<a class="card" href="https://site.example/duanju/117-aiqing/" data-track-item-id="117" data-track-item-type="video" data-track-item-name="爱情故事">
  <div class="poster"><img class="p-img" data-src="https://pic.example/117.jpeg"><span class="eps-flag">更新中 · 2集</span></div>
  <div class="card-info"><h3>爱情故事</h3><div class="meta"><span>成人短剧 · 1万热度</span></div></div>
</a>
<aside>
<a class="card" href="https://site.example/manju/7110-cebian/" data-track-item-id="7110" data-track-item-name="侧栏漫剧"><div class="card-info"><div class="meta"><span>成人漫剧</span></div></div></a>
<a class="card" href="https://site.example/duanju/2913-wodenvyou1/1/" data-track-item-id="2913" data-track-item-name="漂亮干姐姐"></a>
</aside>
</body></html>`

const huangguoListPage2 = `<html><body>
<a class="card" href="https://site.example/duanju/2913-wodenvyou1/" data-track-item-id="2913" data-track-item-name="漂亮干姐姐"><div class="card-info"><div class="meta"><span>成人短剧</span></div></div><span class="eps-flag">更新中 · 8集</span></a>
<a class="card" href="https://site.example/duanju/6000-danji/" data-track-item-id="6000" data-track-item-name="单集视频">
  <div class="poster"><img class="p-img" data-src="https://pic.example/6000.jpeg"></div>
  <div class="card-info"><h3>单集视频</h3><div class="meta"><span>成人短剧 · 1万热度</span></div></div>
</a>
<a href="https://site.example/duanju/">1</a>
</body></html>`

func huangguoDetailPage(title, desc, status, eps string, tags ...string) string {
	var links strings.Builder
	for _, tag := range tags {
		links.WriteString(`<a href="https://site.example/biaoqian/x/">` + tag + `</a>`)
	}
	return `<html><body><h1 class="detail-title">` + title + `</h1>
<div class="video-intro"><p class="vi-text clamp">` + desc + `《` + title + `》共 ` + eps + ` 集，成人短剧，` + status + `，完整选集可从本页进入播放。</p></div>
<div class="d-tags">` + links.String() + `</div>
<dl class="work-meta"><div><dt>分类</dt><dd>成人短剧</dd></div><div><dt>状态</dt><dd>` + status + `</dd></div><div><dt>集数</dt><dd>共 ` + eps + ` 集</dd></div></dl>
</body></html>`
}

func TestParseHuangguoListKeepsCurrentSectionCards(t *testing.T) {
	cards, hasNext, err := parseHuangguoList(huangguoListPage1, "/duanju/", 1)
	if err != nil {
		t.Fatal(err)
	}
	if !hasNext {
		t.Fatal("expected next page link")
	}
	if len(cards) != 3 {
		t.Fatalf("expected 3 section cards (other sections, episode links and ad slots dropped), got %+v", cards)
	}
	c := cards[0]
	if c.ID != "2913" || c.Title != "漂亮干姐姐" || c.TypeName != "成人短剧" || c.Episodes != 8 || !c.Serial || c.Completed {
		t.Fatalf("unexpected card: %+v", c)
	}
	if c.Cover != "https://pic.example/2913.jpeg?auth_key=1-0-0-x" || c.Score != "8.7" {
		t.Fatalf("unexpected card fields: %+v", c)
	}
	if !cards[1].Completed || cards[1].Episodes != 3 {
		t.Fatalf("expected completed 3-episode card, got %+v", cards[1])
	}
	if _, hasNext, _ := parseHuangguoList(huangguoListPage2, "/duanju/", 2); hasNext {
		t.Fatal("page 2 has no next link")
	}
}

func TestParseHuangguoDetailFillsMeta(t *testing.T) {
	card := huangguoCard{ID: "2913", Title: "漂亮干姐姐", Episodes: 8, Serial: true}
	if err := parseHuangguoDetail(huangguoDetailPage("漂亮干姐姐", "都市情感故事", "已完结", "10", "现代", "职场"), &card); err != nil {
		t.Fatal(err)
	}
	if card.Description != "都市情感故事" || strings.Join(card.Tags, ",") != "现代,职场" || !card.Completed || card.Episodes != 10 {
		t.Fatalf("unexpected card: %+v", card)
	}
	if err := parseHuangguoDetail("<html></html>", &card); err == nil {
		t.Fatal("expected error for non-detail page")
	}
}

func TestHuangguoSectionsRejectsDeepfakeSections(t *testing.T) {
	got, err := HuangguoSections(config.HuangguoDramaConfig{Sections: []string{"duanju", "/manju/"}})
	if err != nil || strings.Join(got, ",") != "/duanju/,/manju/" {
		t.Fatalf("unexpected sections %v err=%v", got, err)
	}
	for _, section := range []string{"/ai-huanlian/", "/ai-mogai/"} {
		if _, err := HuangguoSections(config.HuangguoDramaConfig{Sections: []string{section}}); err == nil {
			t.Fatalf("expected %s to be rejected", section)
		}
	}
}

type fakeHuangguoGetter struct {
	pages map[string]string
	calls []string
}

func (f *fakeHuangguoGetter) Get(_ context.Context, target string) (string, string, error) {
	f.calls = append(f.calls, target)
	html, ok := f.pages[target]
	if !ok {
		return "", "", fmt.Errorf("%s: HTTP 404", target)
	}
	return html, target, nil
}

func TestHuangguoStartSavesDramasAndEpisodeRefs(t *testing.T) {
	getter := &fakeHuangguoGetter{pages: map[string]string{
		"https://site.example/duanju/":        huangguoListPage1,
		"https://site.example/duanju/page/2/": huangguoListPage2,
		"https://site.example/duanju/2913/":   huangguoDetailPage("漂亮干姐姐", "都市情感故事", "更新中", "8", "现代"),
		"https://site.example/duanju/5000/":   huangguoDetailPage("完结剧", "顶流女星的故事", "已完结", "3"),
		"https://site.example/duanju/117/":    huangguoDetailPage("爱情故事", "高三学生", "更新中", "2"),
		"https://site.example/duanju/6000/":   huangguoDetailPage("单集视频", "简介", "更新中", "1"),
	}}
	db := newFakeDB(t)
	defer db.Close()
	service, err := NewHuangguoDramaService(db, getter, config.SpiderConfig{}, config.DramaConfig{
		ExcludeKeywords: []string{"高三"},
		Huangguo:        config.HuangguoDramaConfig{URL: "https://site.example", Sections: []string{"/duanju/"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := service.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(getter.calls) != 6 {
		t.Fatalf("expected 2 list pages and 4 detail pages, got %v", getter.calls)
	}
	assertExecArgAt(t, "INSERT INTO xjmh_category", 1, "hg2_duanju")
	assertExecArgAt(t, "INSERT INTO xjmh_category", 3, "成人短剧")
	assertExecArgAt(t, "INSERT INTO xjmh_book", 1, "hg2_2913")
	assertExecArgAt(t, "INSERT INTO xjmh_book", 2, "drama")
	assertExecArgAt(t, "INSERT INTO xjmh_book", 4, int64(8))
	assertExecArgMissingInQuery(t, "INSERT INTO xjmh_book", "hg2_117")
	assertExecArgMissingInQuery(t, "INSERT INTO xjmh_book", "hg2_7110")
	assertExecArgMissingInQuery(t, "INSERT INTO xjmh_book", "hg2_5000")
	assertExecArg(t, "hg2_2913_8")
	assertExecArg(t, "hg2_6000_1")
	assertExecArg(t, "都市情感故事")
	assertExecArgContains(t, `{"resolver":"huangguo2","id":"2913","ep":8}`)
}

func TestHuangguoIncrementalSkipsUnchangedDetail(t *testing.T) {
	getter := &fakeHuangguoGetter{pages: map[string]string{
		"https://site.example/duanju/":      huangguoListPage2,
		"https://site.example/duanju/6000/": huangguoDetailPage("单集视频", "简介", "更新中", "1"),
	}}
	db := newFakeDB(t)
	defer db.Close()
	fakeBookStates = map[string]fakeBookState{"drama|hg2_2913": {exists: true, chapterCount: 8}}
	service, err := NewHuangguoDramaService(db, getter, config.SpiderConfig{}, config.DramaConfig{
		Huangguo: config.HuangguoDramaConfig{URL: "https://site.example", Sections: []string{"/duanju/"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := service.StartIncremental(context.Background()); err != nil {
		t.Fatal(err)
	}
	if strings.Join(getter.calls, ",") != "https://site.example/duanju/,https://site.example/duanju/6000/" {
		t.Fatalf("unchanged drama must not fetch detail page, got %v", getter.calls)
	}
}

func TestHuangguoPlayURLFromPlayback(t *testing.T) {
	body := `{"data":{"n":2,"src":"https://cdn.example/b.m3u8?auth_key=2\u0026v=3","title":"第二集"},"status":1,"msg":""}`
	if got, err := huangguoPlayURLFromPlayback(body); err != nil || got != "https://cdn.example/b.m3u8?auth_key=2&v=3" {
		t.Fatalf("unexpected url %q err=%v", got, err)
	}
	for _, bad := range []string{`{"status":0,"msg":"not found"}`, `{"data":{"src":""},"status":1}`, `<html></html>`} {
		if _, err := huangguoPlayURLFromPlayback(bad); err == nil {
			t.Fatalf("expected error for %s", bad)
		}
	}
}
