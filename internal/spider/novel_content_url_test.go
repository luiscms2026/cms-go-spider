package spider

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"maccms_spider/internal/config"
)

// 源站 content 为含当前 CDN 域名的完整地址时，必须优先使用它，而不是用 path 拼接写死的旧域名。
func TestFetchV220NovelSourceContentPrefersAbsoluteContentURL(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, `{"error":"","code":200,"data":{"chapter":{"type":"novel","path":"20260919ola4xr.data","content":"https://ws0924.cdn.example/static/novel/book-1/20260919ola4xr.data","imageList":{"total":0,"per_page":8,"current_page":1,"last_page":0,"data":[],"has_more":false}}}}`)
	}))
	defer server.Close()

	service := NewService(nil, NewClient(server.URL, nil, 0), config.SpiderConfig{})
	got, _, err := service.fetchV220ChapterSourceContent(context.Background(), "novel", "book-1", "chapter-1")
	if err != nil {
		t.Fatal(err)
	}
	if want := "https://ws0924.cdn.example/static/novel/book-1/20260919ola4xr.data"; got != want {
		t.Fatalf("expected source content %q, got %q", want, got)
	}
}

// 源站未下发完整地址时仍回退 path 拼接，保持兼容。
func TestFetchV220NovelSourceContentFallsBackToPath(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, `{"error":"","code":200,"data":{"chapter":{"type":"novel","path":"chapter.data","imageList":{"total":0,"per_page":8,"current_page":1,"last_page":0,"data":[],"has_more":false}}}}`)
	}))
	defer server.Close()

	service := NewService(nil, NewClient(server.URL, nil, 0), config.SpiderConfig{})
	got, _, err := service.fetchV220ChapterSourceContent(context.Background(), "novel", "book-1", "chapter-1")
	if err != nil {
		t.Fatal(err)
	}
	if want := v220NovelContentURL("book-1", "chapter.data"); got != want {
		t.Fatalf("expected fallback %q, got %q", want, got)
	}
}
