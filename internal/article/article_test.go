package article

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"maccms_spider/internal/config"
)

var body = strings.Repeat("这是一段关于花园种植香草的文章内容，阳光充足时要适量浇水，给植物留出生长空间。", 4)

var articleHTML = `<html><head><title>花园笔记</title></head><body><nav>菜单噪音</nav>
<article><h1>花园笔记</h1><p>` + body + `</p><p>` + body + `</p><img data-src="/img/a.jpg" src="/blank.gif"></article>
<footer>页脚噪音</footer></body></html>`

func TestFindCategory(t *testing.T) {
	home := `<nav><a href="/">首页</a><a href="/cat/hg">热门文章</a><a href="/cat/x">热门文章合集</a><a href="https://other.org/y">热门文章</a></nav>`
	got, err := FindCategory(home, "https://example.org/", "热门文章")
	if err != nil || got != "https://example.org/cat/hg" {
		t.Fatalf("FindCategory = %q, %v", got, err)
	}
	if _, err := FindCategory(home, "https://example.org/", "不存在"); err == nil {
		t.Fatal("expected error for missing category")
	}
}

func TestDiscover(t *testing.T) {
	listing := `<a href="/cat/hg?page=2">2</a><a href="/p/1#top">一篇足够长的文章标题在这里</a>` +
		`<a href="/p/1">一篇足够长的文章标题在这里</a><a href="/p/2" title="another long article title"><img></a>` +
		`<a href="https://elsewhere.org/p/3">一篇外站的足够长的文章标题</a><a href="javascript:alert(1)">一篇足够长的坏链接标题</a>`
	got, _ := Discover(listing, "https://example.org/cat/hg", "", 20)
	if strings.Join(got, ",") != "https://example.org/p/1,https://example.org/p/2" {
		t.Fatalf("auto Discover = %v", got)
	}
	got, _ = Discover(listing, "https://example.org/cat/hg", "a[href]", 1)
	if len(got) != 1 || got[0] != "https://example.org/cat/hg?page=2" {
		t.Fatalf("selector Discover = %v", got)
	}
}

func TestExtract(t *testing.T) {
	item, err := Extract(articleHTML, "https://example.org/p/1", "")
	if err != nil || !strings.Contains(item.Text, "花园种植香草") || strings.Contains(item.Text, "菜单噪音") {
		t.Fatalf("auto Extract = %+v, %v", item, err)
	}
	item, err = Extract(articleHTML, "https://example.org/p/1", "article")
	if err != nil || item.Title != "花园笔记" || strings.Contains(item.Text, "页脚噪音") ||
		!strings.Contains(item.Content, `src="https://example.org/img/a.jpg"`) || item.Image != "https://example.org/img/a.jpg" {
		t.Fatalf("selector Extract = %+v, %v", item, err)
	}
	if _, err := Extract(articleHTML, "https://example.org/p/1", ".missing"); err == nil {
		t.Fatal("expected error for unmatched selector")
	}
	if _, err := Extract(`<article><p>太短</p></article>`, "https://example.org/p/2", "article"); err == nil {
		t.Fatal("expected error for short text")
	}
}

type fakeGetter map[string]string

func (f fakeGetter) Get(_ context.Context, u string) (string, string, error) {
	if html, ok := f[u]; ok {
		return html, u, nil
	}
	return "", "", errors.New("not found")
}

type memStore map[string]string

func (m memStore) Save(_ context.Context, src config.ArticleSource, _, path string, item Item) error {
	m[src.Name+path] = item.Text
	return nil
}

func TestCollectFollowsCategoryAndSkips(t *testing.T) {
	get := fakeGetter{
		"https://example.org/":       `<a href="/cat/hg">热门文章</a>`,
		"https://example.org/cat/hg": `<a href="/p/1">一篇足够长的文章标题在这里</a><a href="/p/2">另一篇足够长的文章标题在此</a>`,
		"https://example.org/p/1":    articleHTML,
	}
	store := memStore{}
	c := &Collector{Get: get, Store: store, Log: io.Discard}
	src := config.ArticleSource{Name: "热门文章", URL: "https://example.org/", Category: "热门文章", Limit: 20}
	res, err := c.Collect(context.Background(), src)
	if err != nil || res.Found != 2 || res.Saved != 1 || res.Failed != 1 {
		t.Fatalf("first Collect = %+v, %v", res, err)
	}
	if _, ok := store["热门文章/p/1"]; !ok {
		t.Fatalf("store keys = %v", store)
	}
	c.Skip = func(_ context.Context, src config.ArticleSource, path string) (bool, error) {
		_, ok := store[src.Name+path]
		return ok, nil
	}
	res, _ = c.Collect(context.Background(), src)
	if res.Skipped != 1 || res.Saved != 0 || res.Failed != 1 {
		t.Fatalf("incremental Collect = %+v", res)
	}
}

func TestNextPage(t *testing.T) {
	cases := []struct{ html, want string }{
		{`<head><link rel="next" href="/list/3"></head><a href="/list/9">下一页</a>`, "https://example.org/list/3"},
		{`<a href="/list/1">上一页</a><a href="/list/3">下一页</a>`, "https://example.org/list/3"},
		{`<a href="/list/3" class="page-next"><i></i></a>`, "https://example.org/list/3"},
		{`<a href="/list/1">1</a><span>2</span><a href="/list/3">3</a><a href="/list/4">4</a>`, "https://example.org/list/3"},
		{`<a href="/list/1">1</a><span>2</span>`, ""},
		{`<a href="https://other.org/list/3">下一页</a>`, ""},
	}
	for _, c := range cases {
		got, err := NextPage(c.html, "https://example.org/list/2", "", 2)
		if err != nil || got != c.want {
			t.Fatalf("NextPage(%s) = %q, %v; want %q", c.html, got, err, c.want)
		}
	}
	got, _ := NextPage(`<a href="/a">下一页</a><a class="more" href="/b">x</a>`, "https://example.org/list/2", "a.more", 2)
	if got != "https://example.org/b" {
		t.Fatalf("selector NextPage = %q", got)
	}
}

func TestCollectPaginates(t *testing.T) {
	side := `<aside><a href="/p/1">一篇足够长的文章标题在这里</a></aside>`
	get := fakeGetter{
		"https://example.org/":         `<a href="/cat/hg">热门文章</a>`,
		"https://example.org/cat/hg":   side + `<a href="/p/2">第二篇足够长的文章标题在此</a><a href="/cat/hg/2">2</a>`,
		"https://example.org/cat/hg/2": side + `<a href="/p/3">第三篇足够长的文章标题在此</a><a href="/cat/hg">1</a><a href="/cat/hg/3">下一页</a>`,
		"https://example.org/cat/hg/3": side + `<a href="/p/4">第四篇足够长的文章标题在此</a><a href="/cat/hg/2">上一页</a>`,
	}
	for _, p := range []string{"/p/1", "/p/2", "/p/3", "/p/4"} {
		get["https://example.org"+p] = articleHTML
	}
	store := memStore{}
	c := &Collector{Get: get, Store: store, Log: io.Discard}
	src := config.ArticleSource{Name: "热门文章", URL: "https://example.org/", Category: "热门文章"}
	res, err := c.Collect(context.Background(), src)
	if err != nil || res.Pages != 3 || res.Found != 4 || res.Saved != 4 {
		t.Fatalf("Collect = %+v, %v", res, err)
	}
	src.MaxPages = 2
	res, _ = c.Collect(context.Background(), src)
	if res.Pages != 2 || res.Found != 3 {
		t.Fatalf("max_pages Collect = %+v", res)
	}
	src.MaxPages, src.Limit = 0, 2
	res, _ = c.Collect(context.Background(), src)
	if res.Found != 2 {
		t.Fatalf("limit Collect = %+v", res)
	}
}

type itemStore map[string]Item

func (m itemStore) Save(_ context.Context, _ config.ArticleSource, pageURL, path string, item Item) error {
	item.Author = pageURL
	m[path] = item
	return nil
}

func TestCollectFollowsContentLink(t *testing.T) {
	detail := `<html><head><title>小说名 最新章节</title><meta property="og:image" content="/cover/1.jpg"></head><body>` +
		`<h1 class="detail-title">小说名</h1><p>简介太短</p><a href="/xs/1/1/">▶ 开始阅读</a></body></html>`
	get := fakeGetter{
		"https://example.org/":        `<a href="/xs/">成人小说</a>`,
		"https://example.org/xs/":     `<a href="/xs/1/">一篇足够长的小说标题在这里</a><a href="/xs/2/">另一篇足够长的小说标题在此</a>`,
		"https://example.org/xs/1/":   detail,
		"https://example.org/xs/1/1/": articleHTML,
		"https://example.org/xs/2/":   `<h1>没有阅读链接</h1>`,
	}
	store := itemStore{}
	c := &Collector{Get: get, Store: store, Log: io.Discard}
	src := config.ArticleSource{Name: "小说", URL: "https://example.org/", Category: "成人小说", ContentLinkSelector: `a[href$="/1/"]`}
	res, err := c.Collect(context.Background(), src)
	if err != nil || res.Found != 2 || res.Saved != 1 || res.Failed != 1 {
		t.Fatalf("Collect = %+v, %v", res, err)
	}
	item, ok := store["/xs/1/"]
	if !ok || item.Title != "小说名" || item.Image != "https://example.org/cover/1.jpg" ||
		!strings.Contains(item.Text, "花园种植香草") || item.Author != "https://example.org/xs/1/1/" {
		t.Fatalf("stored = %v", store)
	}
}

func TestPageMeta(t *testing.T) {
	page := `<head><title>书名 最新章节</title><meta property="og:image" content="https://cdn.org/expired.jpg"></head>` +
		`<h1 class="detail-title"> 书名 </h1><img alt="书名" src="data:image/gif;base64,R0lG" data-src="/real.jpg">` +
		`<img alt="别的书" data-src="/other.jpg">`
	title, image := PageMeta(page, "https://example.org/xs/1/")
	if title != "书名" || image != "https://example.org/real.jpg" {
		t.Fatalf("PageMeta = %q, %q", title, image)
	}
	_, image = PageMeta(`<h1>书名</h1><meta property="og:image" content="/og.jpg">`, "https://example.org/xs/1/")
	if image != "https://example.org/og.jpg" {
		t.Fatalf("og:image fallback = %q", image)
	}
}

func newTestFetcher() *Fetcher {
	f := NewFetcher(5*time.Second, "ArticleCollector/1.0")
	f.sleep = func(context.Context, time.Duration) error { return nil }
	return f
}

func TestFetcherRobotsAndRedirect(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/robots.txt":
			io.WriteString(w, "User-agent: *\nDisallow: /private\n")
		case "/old":
			http.Redirect(w, r, "/new", http.StatusFound)
		case "/new":
			w.Header().Set("Content-Type", "text/html; charset=gbk")
			w.Write([]byte{0xc4, 0xe3, 0xba, 0xc3}) // “你好”的 GBK 编码
		case "/bin":
			w.Header().Set("Content-Type", "image/png")
		}
	}))
	defer srv.Close()
	f := newTestFetcher()
	ctx := context.Background()
	html, final, err := f.Get(ctx, srv.URL+"/old")
	if err != nil || final != srv.URL+"/new" || html != "你好" {
		t.Fatalf("Get = %q %q %v", html, final, err)
	}
	if _, _, err := f.Get(ctx, srv.URL+"/private"); err == nil || !strings.Contains(err.Error(), "robots.txt") {
		t.Fatalf("expected robots error, got %v", err)
	}
	if _, _, err := f.Get(ctx, srv.URL+"/bin"); err == nil {
		t.Fatal("expected non-HTML error")
	}
}

func TestSources(t *testing.T) {
	off := false
	cfg := config.ArticleConfig{Sources: []config.ArticleSource{
		{Name: " a ", URL: "https://example.org/"},
		{Name: "b", URL: "https://example.org/", Enabled: &off},
	}}
	got, err := Sources(cfg)
	if err != nil || len(got) != 1 || got[0].Name != "a" || got[0].Limit != 0 {
		t.Fatalf("Sources = %+v, %v", got, err)
	}
	for _, bad := range []config.ArticleSource{
		{Name: "a", URL: "file:///etc/passwd"},
		{Name: "", URL: "https://example.org/"},
		{Name: "a", URL: "https://example.org/", Limit: -1},
		{Name: "a", URL: "https://example.org/", NextSelector: "a["},
		{Name: "a", URL: "https://example.org/", LinkSelector: "a["},
	} {
		if _, err := Sources(config.ArticleConfig{Sources: []config.ArticleSource{bad}}); err == nil {
			t.Fatalf("expected validation error for %+v", bad)
		}
	}
	dup := config.ArticleConfig{Sources: []config.ArticleSource{{Name: "a", URL: "https://x.org/"}, {Name: "a", URL: "https://y.org/"}}}
	if _, err := Sources(dup); err == nil {
		t.Fatal("expected duplicate name error")
	}
	if PathKey("https://a.cc/detail/5941/?x=1") != "/detail/5941/?x=1" {
		t.Fatal("PathKey")
	}
}
