package spider

import (
	"context"
	"errors"
	"regexp"
	"strings"
	"testing"

	"maccms_spider/internal/config"
)

var articleBody = strings.Repeat("这是一段足够长的文章正文，用于验证文章来源按小说入库的流程是否正确。", 4)

var articleTestPages = map[string]string{
	"https://example.org/":         `<a href="/cat/news">新闻</a>`,
	"https://example.org/cat/news": `<a href="/p/1">一篇足够长的文章标题在这里</a>`,
	"https://example.org/p/1": `<html><head><title>文章一</title><meta property="og:image" content="https://example.org/c.jpg"></head>` +
		`<body><article><h1>文章一</h1><p>` + articleBody + `</p><p>` + articleBody + `</p></article></body></html>`,
}

type articleTestGetter map[string]string

func (g articleTestGetter) Get(_ context.Context, u string) (string, string, error) {
	if html, ok := g[u]; ok {
		return html, u, nil
	}
	return "", "", errors.New("not found")
}

func newTestArticleService(t *testing.T, states map[string]fakeBookState) *ArticleService {
	t.Helper()
	s := NewArticleService(newFakeDBWithBookStates(t, states), articleTestGetter(articleTestPages), config.SpiderConfig{},
		[]config.ArticleSource{{Name: "新闻站", URL: "https://example.org/", Category: "新闻", Limit: 20}})
	s.SetContentStore(&fakeContentStore{})
	return s
}

func TestArticleServiceSavesArticleAsNovel(t *testing.T) {
	s := newTestArticleService(t, nil)
	if err := s.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	bookID := articleBookID("新闻站", "/p/1")
	assertExecContains(t, "INSERT INTO xjmh_category")
	assertExecArgAt(t, "INSERT INTO xjmh_category", 1, articleCategoryID("新闻站"))
	assertExecArgAt(t, "INSERT INTO xjmh_category", 3, "新闻")
	assertExecArgAt(t, "INSERT INTO xjmh_book", 1, bookID)
	assertExecArgAt(t, "INSERT INTO xjmh_book", 2, "novel")
	assertExecArgAt(t, "INSERT INTO xjmh_book", 3, "文章一")
	assertExecArgAt(t, "INSERT INTO xjmh_book", 6, "https://example.org/c.jpg")
	assertExecArgAt(t, "INSERT INTO xjmh_chapter", 1, bookID+"_1")
	assertExecArgAt(t, "INSERT INTO xjmh_chapter", 2, "novel")
	assertExecArgAt(t, "INSERT INTO xjmh_chapter", 7, "https://example.org/p/1")
	assertExecArgAt(t, "INSERT INTO xjmh_chapter", 8, "data/uploads/content/novel/"+bookID+"/"+bookID+"_1/content.txt")
	assertExecArgAt(t, "INSERT INTO xjmh_chapter", 12, int64(1)) // need_gold=1 免费
}

func TestArticleServiceIncrementalSkipsExisting(t *testing.T) {
	bookID := articleBookID("新闻站", "/p/1")
	s := newTestArticleService(t, map[string]fakeBookState{"novel|" + bookID: {exists: true, chapterCount: 1, sourceStatus: 1,
		coverURL: "data/uploads/covers/book/" + bookID + "/c.jpg", sourceCoverURL: "https://example.org/c.jpg"}})
	if err := s.StartIncremental(context.Background()); err != nil {
		t.Fatal(err)
	}
	assertExecNotContains(t, "INSERT INTO xjmh_book")
	assertExecNotContains(t, "INSERT INTO xjmh_chapter")
}

func TestArticleServiceIncrementalRetriesMissingCover(t *testing.T) {
	bookID := articleBookID("新闻站", "/p/1")
	s := newTestArticleService(t, map[string]fakeBookState{"novel|" + bookID: {exists: true, chapterCount: 1, sourceStatus: 1,
		sourceCoverURL: "https://example.org/c.jpg"}})
	if err := s.StartIncremental(context.Background()); err != nil {
		t.Fatal(err)
	}
	assertExecArgAt(t, "INSERT INTO xjmh_book", 1, bookID)
}

func TestArticleIDsNeverMatchOtherSources(t *testing.T) {
	// purge-paid 以 24 位十六进制识别 XJMH、以纯数字识别 PP短剧，文章 ID 必须两者都不匹配。
	xjmh := regexp.MustCompile(`^[0-9a-f]{24}$`)
	numeric := regexp.MustCompile(`^[0-9]+$`)
	for _, id := range []string{articleBookID("a", "/p/1"), articleCategoryID("a")} {
		if xjmh.MatchString(id) || numeric.MatchString(id) || !strings.HasPrefix(id, articleIDPrefix) {
			t.Fatalf("unexpected article id %q", id)
		}
	}
	if articleBookID("a", "/p/1") == articleBookID("b", "/p/1") || articleBookID("a", "/p/1") != articleBookID("a", "/p/1") {
		t.Fatal("article book id must be stable per source and path")
	}
}
