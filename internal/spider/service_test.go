package spider

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"maccms_spider/internal/config"
	"maccms_spider/internal/storage"
)

func TestCollectTypeUsesV220ComicPagination(t *testing.T) {
	var calls []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls = append(calls, r.URL.String())
		switch r.URL.Path {
		case "/index/searchCategory":
			body, err := io.ReadAll(r.Body)
			if err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(string(body), `"type":"comic"`) || !strings.Contains(string(body), `"page":1`) {
				t.Fatalf("unexpected searchCategory body: %s", string(body))
			}
			io.WriteString(w, `{"total":1,"per_page":12,"current_page":1,"last_page":1,"data":[{"_id":{"$oid":"comic-1"},"type":"comic","title":"Title","chapterCount":7,"readCount":"44.6万","score":"8.7","vipFree":true,"status":0,"categorys":[{"$oid":"cat-1"}],"cover":"cover.jpg"}],"has_more":false}`)
		case "/user/chapter_list_page":
			body, err := io.ReadAll(r.Body)
			if err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(string(body), `"book_id":"comic-1"`) || !strings.Contains(string(body), `"pageSize":100`) {
				t.Fatalf("unexpected chapter_list_page body: %s", string(body))
			}
			io.WriteString(w, `{"error":"","code":200,"data":{"total":1,"per_page":100,"current_page":1,"last_page":1,"data":[{"_id":{"$oid":"chapter-1"},"book_id":{"$oid":"comic-1"},"title":"第1话","freeFlag":true,"vipFree":false,"sequence":1,"cover_url":"cover.data","type":"comic","free":true,"cover":"cover.jpg","score":7.5,"flag":"免费","fill":"outline"}],"has_more":false}}`)
		case "/user/chapter":
			writeTestV220ChapterDetail(t, w, r)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	db := newFakeDB(t)
	defer db.Close()
	service := NewService(db, NewClient(server.URL, nil, 0), config.SpiderConfig{
		ChapterPageSize: 100,
		FetchChapters:   true,
	})

	if err := service.collectType(context.Background(), "comic"); err != nil {
		t.Fatal(err)
	}

	assertCalled(t, calls, "/index/searchCategory")
	assertCalled(t, calls, "/user/chapter_list_page")
	assertExecContains(t, "xjmh_book")
	assertExecContains(t, "xjmh_chapter")
	assertExecArg(t, "comic-1")
	assertExecArg(t, "chapter-1")
	assertExecArg(t, "comic")
	assertExecArg(t, "Title")
	assertExecArg(t, true)
}

func TestCollectTypeContinuesUntilNoMore(t *testing.T) {
	searchCalls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/index/searchCategory":
			searchCalls++
			if searchCalls == 1 {
				io.WriteString(w, `{"total":2,"per_page":1,"current_page":1,"last_page":2,"data":[{"_id":{"$oid":"comic-1"},"type":"comic","title":"First","chapterCount":1,"status":0}],"has_more":true}`)
				return
			}
			if searchCalls == 2 {
				io.WriteString(w, `{"total":2,"per_page":1,"current_page":2,"last_page":2,"data":[{"_id":{"$oid":"comic-2"},"type":"comic","title":"Second","chapterCount":1,"status":0}],"has_more":false}`)
				return
			}
			t.Fatalf("unexpected page call: %d", searchCalls)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	db := newFakeDB(t)
	defer db.Close()
	service := NewService(db, NewClient(server.URL, nil, 0), config.SpiderConfig{
		FetchChapters: false,
	})

	if err := service.collectType(context.Background(), "comic"); err != nil {
		t.Fatal(err)
	}

	if searchCalls != 2 {
		t.Fatalf("expected collection to continue until no_more, got %d search calls", searchCalls)
	}
	assertExecArg(t, "comic-1")
	assertExecArg(t, "comic-2")
}

func TestCollectTypePrintsBookLogsWithoutChapterDetails(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/index/searchCategory":
			io.WriteString(w, `{"total":1,"per_page":12,"current_page":1,"last_page":1,"data":[{"_id":{"$oid":"comic-1"},"type":"comic","title":"Title","chapterCount":1,"status":0}],"has_more":false}`)
		case "/user/chapter_list_page":
			io.WriteString(w, `{"error":"","code":200,"data":{"total":1,"per_page":100,"current_page":1,"last_page":1,"data":[{"_id":{"$oid":"chapter-1"},"book_id":{"$oid":"comic-1"},"title":"第1话","freeFlag":true,"sequence":1,"type":"comic"}],"has_more":false}}`)
		case "/user/chapter":
			writeTestV220ChapterDetail(t, w, r)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	db := newFakeDB(t)
	defer db.Close()
	client := NewClient(server.URL, nil, 0)
	client.postRetryBaseDelay = time.Millisecond
	service := NewService(db, client, config.SpiderConfig{
		FetchChapters: true,
	})

	output := captureStdout(t, func() {
		if err := service.collectType(context.Background(), "comic"); err != nil {
			t.Fatal(err)
		}
	})

	if !strings.Contains(output, "作品采集开始：type=comic") {
		t.Fatalf("expected book collection log, got %q", output)
	}
	if !strings.Contains(output, "作品已保存：type=comic book_id=comic-1 title=Title chapter_count=1") {
		t.Fatalf("expected saved book log, got %q", output)
	}
	if strings.Contains(output, "章节分页开始") || strings.Contains(output, "章节已保存") {
		t.Fatalf("expected no chapter detail logs, got %q", output)
	}
}

func TestCollectTypePrintsErrorsWithoutPersistingThem(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/index/searchCategory":
			io.WriteString(w, `{"total":1,"per_page":12,"current_page":1,"last_page":1,"data":[{"_id":{"$oid":"comic-1"},"type":"comic","title":"Title","chapterCount":1,"status":0}],"has_more":false}`)
		case "/user/chapter_list_page":
			http.Error(w, "chapter failed", http.StatusInternalServerError)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	db := newFakeDB(t)
	defer db.Close()
	client := NewClient(server.URL, nil, 0)
	client.postRetryBaseDelay = time.Millisecond
	service := NewService(db, client, config.SpiderConfig{
		FetchChapters: true,
	})

	output := captureStdout(t, func() {
		if err := service.collectType(context.Background(), "comic"); err != nil {
			t.Fatal(err)
		}
	})

	if !strings.Contains(output, "[采集][ERROR] comic comic-1 章节采集失败") {
		t.Fatalf("expected chapter collection error log, got %q", output)
	}
	assertExecArgMissing(t, "comic comic-1 章节采集失败")
}

func TestStartLogsInBeforeCollecting(t *testing.T) {
	var calls []string
	var authHeaders []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls = append(calls, r.URL.Path)
		authHeaders = append(authHeaders, r.Header.Get("authorization"))
		switch r.URL.Path {
		case "/index/login":
			body, err := io.ReadAll(r.Body)
			if err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(string(body), `"username":"user-1"`) || !strings.Contains(string(body), `"password":"pass-1"`) {
				t.Fatalf("unexpected login body: %s", string(body))
			}
			io.WriteString(w, `{"error":"","code":200,"data":{"token":"token-1"}}`)
		case "/index/getConfig":
			if r.Header.Get("authorization") != "token-1" {
				t.Fatalf("missing authorization header: %q", r.Header.Get("authorization"))
			}
			io.WriteString(w, `{"categorys":{"comic":[],"novel":[]}}`)
		case "/index/searchCategory":
			if r.Header.Get("authorization") != "token-1" {
				t.Fatalf("missing authorization header: %q", r.Header.Get("authorization"))
			}
			io.WriteString(w, `{"total":0,"per_page":12,"current_page":1,"last_page":1,"data":[],"has_more":false}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	db := newFakeDB(t)
	defer db.Close()
	service := NewService(db, NewClient(server.URL, nil, 0), config.SpiderConfig{
		FetchChapters: true,
	}, config.SourceConfig{
		Username: "user-1",
		Password: "pass-1",
	})

	if err := service.Start(context.Background()); err != nil {
		t.Fatal(err)
	}

	if len(calls) == 0 || calls[0] != "/index/login" {
		t.Fatalf("expected login first, got %#v", calls)
	}
	if len(authHeaders) < 2 || authHeaders[0] != "" || authHeaders[1] != "token-1" {
		t.Fatalf("unexpected auth headers: %#v", authHeaders)
	}
}

func TestStartUsesVersionFromBaseURL(t *testing.T) {
	var calls []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls = append(calls, r.URL.Path)
		switch r.URL.Path {
		case "/v221/index/login":
			io.WriteString(w, `{"error":"","code":200,"data":{"token":"token-1"}}`)
		case "/v221/index/getConfig":
			io.WriteString(w, `{"categorys":{"comic":[],"novel":[]}}`)
		case "/v221/index/searchCategory":
			io.WriteString(w, `{"total":0,"per_page":12,"current_page":1,"last_page":1,"data":[],"has_more":false}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	db := newFakeDB(t)
	defer db.Close()
	service := NewService(db, NewClient(server.URL+"/v221", nil, 0), config.SpiderConfig{}, config.SourceConfig{
		Username: "user-1",
		Password: "pass-1",
	})

	if err := service.Start(context.Background()); err != nil {
		t.Fatal(err)
	}

	assertCalled(t, calls, "/v221/index/login")
	assertCalled(t, calls, "/v221/index/getConfig")
	assertCalled(t, calls, "/v221/index/searchCategory")
}

func TestStartDoesNotCollectMissingComicChapters(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/index/login":
			io.WriteString(w, `{"error":"","code":200,"data":{"token":"token-1"}}`)
		case "/index/getConfig":
			io.WriteString(w, `{"categorys":{"comic":[],"novel":[]}}`)
		case "/index/searchCategory":
			io.WriteString(w, `{"total":0,"per_page":12,"current_page":1,"last_page":1,"data":[],"has_more":false}`)
		case "/user/chapter_list_page":
			t.Fatal("full start should not collect missing comic chapters")
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	db := newFakeDBWithComicIDs(t, []string{"comic-missing"})
	defer db.Close()
	service := NewService(db, NewClient(server.URL, nil, 0), config.SpiderConfig{
		FetchChapters: true,
	}, config.SourceConfig{
		Username: "user-1",
		Password: "pass-1",
	})

	if err := service.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
}

func TestStartRequiresLoginCredentials(t *testing.T) {
	db := newFakeDB(t)
	defer db.Close()
	service := NewService(db, NewClient("http://example.test", nil, 0), config.SpiderConfig{}, config.SourceConfig{})

	err := service.Start(context.Background())
	if err == nil {
		t.Fatal("expected missing login credentials error")
	}
	if !strings.Contains(err.Error(), "api.cj_user_name and api.cj_pwd are required") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestRunExclusiveSkipsWhenCollectionIsRunning(t *testing.T) {
	db := newFakeDB(t)
	defer db.Close()
	service := NewService(db, NewClient("http://example.test", nil, 0), config.SpiderConfig{})

	started := make(chan struct{})
	release := make(chan struct{})
	done := make(chan error, 1)
	go func() {
		done <- service.runExclusive(context.Background(), "完整", func(context.Context) error {
			close(started)
			<-release
			return nil
		})
	}()
	<-started

	if err := service.runExclusive(context.Background(), "增量", func(context.Context) error {
		t.Fatal("overlapping collection should be skipped")
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	close(release)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	assertExecArgMissing(t, "采集任务跳过：mode=增量 reason=running")
}

func TestSaveCategoriesUsesUnifiedXJMHCategoryTable(t *testing.T) {
	db := newFakeDB(t)
	defer db.Close()
	service := NewService(db, NewClient("http://example.test", nil, 0), config.SpiderConfig{})

	var cfg siteConfig
	if err := json.Unmarshal([]byte(`{"categorys":{"comic":[{"_id":{"$oid":"comic-cat"},"type":"comic","name":"韩漫","sort":1}],"cartoon":[{"_id":{"$oid":"cartoon-cat"},"type":"cartoon","name":"里番","sort":2}],"video":[{"_id":{"$oid":"video-cat"},"type":"video","name":"中文字幕","sort":3}],"novel":[{"_id":{"$oid":"novel-cat"},"type":"novel","name":"武侠仙侠","sort":4}]}}`), &cfg); err != nil {
		t.Fatal(err)
	}

	if err := service.saveCategories(context.Background(), cfg); err != nil {
		t.Fatal(err)
	}

	assertExecContains(t, "xjmh_category")
	assertExecArg(t, "comic-cat")
	assertExecArg(t, "comic")
	assertExecArg(t, "韩漫")
	assertExecArg(t, "novel-cat")
	assertExecArg(t, "novel")
	assertExecArg(t, "武侠仙侠")
	assertExecArgMissing(t, "cartoon-cat")
	assertExecArgMissing(t, "video-cat")
}

func TestSaveV220BooksUseUnifiedXJMHBookTable(t *testing.T) {
	db := newFakeDB(t)
	defer db.Close()
	service := NewService(db, NewClient("http://example.test", nil, 0), config.SpiderConfig{})

	if err := service.saveV220Comic(context.Background(), v220ListItem{
		ID:           oid{OID: "comic-1"},
		Type:         "comic",
		Title:        "Comic",
		ChapterCount: 3,
		CategoryIDs:  []oid{{OID: "comic-cat"}},
	}); err != nil {
		t.Fatal(err)
	}
	if err := service.saveV220Novel(context.Background(), v220ListItem{
		ID:             oid{OID: "novel-1"},
		Type:           "novel",
		Title:          "Novel",
		ChapterCount:   5,
		CategoryIDs:    []oid{{OID: "novel-cat"}},
		SourceCoverURL: "cover.data",
	}); err != nil {
		t.Fatal(err)
	}

	assertExecContains(t, "xjmh_book")
	assertExecArg(t, "comic")
	assertExecArg(t, "comic-1")
	assertExecArg(t, "comic-cat")
	assertExecArg(t, "novel")
	assertExecArg(t, "novel-1")
	assertExecArg(t, "novel-cat")
}

func TestSaveV220BookStoresSourceCoverAndLeavesLocalCoverEmpty(t *testing.T) {
	t.Run("comic", func(t *testing.T) {
		db := newFakeDB(t)
		defer db.Close()
		service := NewService(db, NewClient("http://example.test", nil, 0), config.SpiderConfig{})

		if err := service.saveV220Comic(context.Background(), v220ListItem{
			ID:             oid{OID: "comic-1"},
			Type:           "comic",
			Title:          "Comic",
			SourceCoverURL: "cover.data",
			CoverPortSmall: "small.jpg",
			Cover:          "https://cdn.example.test/comic-cover.jpg",
		}); err != nil {
			t.Fatal(err)
		}

		assertExecArgAt(t, "xjmh_book", 12, "https://cdn.example.test/comic-cover.jpg")
		assertExecArgAt(t, "xjmh_book", 13, nil)
		assertExecArgMissing(t, "cover.data")
	})

	t.Run("novel", func(t *testing.T) {
		db := newFakeDB(t)
		defer db.Close()
		service := NewService(db, NewClient("http://example.test", nil, 0), config.SpiderConfig{})

		if err := service.saveV220Novel(context.Background(), v220ListItem{
			ID:             oid{OID: "novel-1"},
			Type:           "novel",
			Title:          "Novel",
			SourceCoverURL: "cover.data",
			Cover:          "https://cdn.example.test/novel-cover.jpg",
		}); err != nil {
			t.Fatal(err)
		}

		assertExecArgAt(t, "xjmh_book", 11, "https://cdn.example.test/novel-cover.jpg")
		assertExecArgAt(t, "xjmh_book", 12, nil)
		assertExecArgMissing(t, "cover.data")
	})
}

func TestSaveV220ChapterStoresComicCoverAsSourceURLBeforeDownloadAndContentCollection(t *testing.T) {
	db := newFakeDB(t)
	defer db.Close()
	service := NewService(db, NewClient("http://example.test", nil, 0), config.SpiderConfig{})

	err := service.saveV220Chapter(context.Background(), v220ChapterItem{
		ID:             oid{OID: "chapter-1"},
		Type:           "comic",
		BookID:         oid{OID: "comic-1"},
		Title:          "第1话",
		Sequence:       1,
		FreeFlag:       true,
		VipFree:        false,
		SourceCoverURL: "cover.data",
		Free:           true,
		Cover:          "https://cdn.example.test/full-cover.jpg",
		Score:          flexString("7.5"),
		Flag:           "免费",
		Fill:           "outline",
	})
	if err != nil {
		t.Fatal(err)
	}

	assertExecContains(t, "xjmh_chapter")
	assertExecContains(t, "source_cover_url")
	assertExecContains(t, "cover_url")
	assertExecNotContains(t, "img_url")
	assertExecContains(t, "free_flag")
	assertExecContains(t, "vip_free")
	assertExecContains(t, "free")
	assertExecContains(t, "sequence")
	assertExecContains(t, "score")
	assertExecContains(t, "flag")
	assertExecContains(t, "fill")
	assertExecNotContains(t, "has_purchased")
	assertExecArg(t, "comic")
	assertExecArg(t, "comic-1")
	assertExecArgAt(t, "xjmh_chapter", 5, "https://cdn.example.test/full-cover.jpg")
	assertExecArgMissing(t, "cover.data")
	assertExecArg(t, nil)
	assertExecArg(t, true)
	assertExecArg(t, false)
	assertExecArg(t, "免费")
}

func TestCollectOneStoresComicChapterImageListAsSourceContent(t *testing.T) {
	var calls []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls = append(calls, r.URL.Path)
		switch r.URL.Path {
		case "/user/chapter_list_page":
			io.WriteString(w, `{"error":"","code":200,"data":{"total":1,"per_page":100,"current_page":1,"last_page":1,"data":[{"_id":{"$oid":"chapter-1"},"type":"comic","book_id":{"$oid":"comic-1"},"title":"第1话","freeFlag":true,"sequence":1}]}}`)
		case "/user/chapter":
			body, err := io.ReadAll(r.Body)
			if err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(string(body), `"book_id":"comic-1"`) || !strings.Contains(string(body), `"chapter_id":"chapter-1"`) || !strings.Contains(string(body), `"page":1`) {
				t.Fatalf("unexpected chapter detail body: %s", string(body))
			}
			io.WriteString(w, `{"error":"","code":200,"data":{"chapter":{"type":"comic","imageList":{"total":1,"per_page":8,"current_page":1,"last_page":1,"data":[{"image":"https://cdn.example.test/000001.data","image_url":"000001.data"}],"has_more":false}}}}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	db := newFakeDB(t)
	defer db.Close()
	service := NewService(db, NewClient(server.URL, nil, 0), config.SpiderConfig{})

	if err := service.collectV220Chapters(context.Background(), "comic", "comic-1", "chapter-1"); err != nil {
		t.Fatal(err)
	}

	assertCalled(t, calls, "/user/chapter")
	assertExecContains(t, "source_content")
	assertExecArgContains(t, `"total":1`)
	assertExecArgContains(t, "https://cdn.example.test/000001.data")
	assertExecArgAt(t, "xjmh_chapter", 8, nil)
}

func TestCollectOneFetchesAllComicImageListPages(t *testing.T) {
	// 源站漫画章节图片分页返回（last_page=3 / has_more）。采集必须翻页拉全，
	// 否则会出现“很多话只有几张图片”，与采集来源不一致。
	var detailPages []int
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/user/chapter_list_page":
			io.WriteString(w, `{"error":"","code":200,"data":{"total":1,"per_page":100,"current_page":1,"last_page":1,"data":[{"_id":{"$oid":"chapter-1"},"type":"comic","book_id":{"$oid":"comic-1"},"title":"第1话","freeFlag":true,"sequence":1}]}}`)
		case "/user/chapter":
			body, _ := io.ReadAll(r.Body)
			page := 1
			switch {
			case strings.Contains(string(body), `"page":3`):
				page = 3
			case strings.Contains(string(body), `"page":2`):
				page = 2
			}
			detailPages = append(detailPages, page)
			switch page {
			case 1:
				io.WriteString(w, `{"error":"","code":200,"data":{"chapter":{"type":"comic","imageList":{"total":6,"per_page":2,"current_page":1,"last_page":3,"data":[{"image":"https://cdn.example.test/000001.data","image_url":"000001.data"},{"image":"https://cdn.example.test/000002.data","image_url":"000002.data"}],"has_more":true}}}}`)
			case 2:
				io.WriteString(w, `{"error":"","code":200,"data":{"chapter":{"type":"comic","imageList":{"total":6,"per_page":2,"current_page":2,"last_page":3,"data":[{"image":"https://cdn.example.test/000003.data","image_url":"000003.data"},{"image":"https://cdn.example.test/000004.data","image_url":"000004.data"}],"has_more":true}}}}`)
			case 3:
				io.WriteString(w, `{"error":"","code":200,"data":{"chapter":{"type":"comic","imageList":{"total":6,"per_page":2,"current_page":3,"last_page":3,"data":[{"image":"https://cdn.example.test/000005.data","image_url":"000005.data"},{"image":"https://cdn.example.test/000006.data","image_url":"000006.data"}],"has_more":false}}}}`)
			}
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	db := newFakeDB(t)
	defer db.Close()
	service := NewService(db, NewClient(server.URL, nil, 0), config.SpiderConfig{})

	if err := service.collectV220Chapters(context.Background(), "comic", "comic-1", "chapter-1"); err != nil {
		t.Fatal(err)
	}

	if len(detailPages) != 3 {
		t.Fatalf("expected 3 chapter detail page fetches, got %d (%v)", len(detailPages), detailPages)
	}
	// 三页图片都应合并进 source_content。
	for _, img := range []string{"000001.data", "000002.data", "000003.data", "000004.data", "000005.data", "000006.data"} {
		assertExecArgContains(t, img)
	}
}

func TestCollectOneDownloadsComicChapterImagesIntoContent(t *testing.T) {
	const image1 = "https://cdn.example.test/000001.data"
	const image2 = "https://cdn.example.test/000002.data"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/user/chapter_list_page":
			io.WriteString(w, `{"error":"","code":200,"data":{"total":1,"per_page":100,"current_page":1,"last_page":1,"data":[{"_id":{"$oid":"chapter-1"},"type":"comic","book_id":{"$oid":"comic-1"},"title":"第1话","freeFlag":true,"sequence":1}]}}`)
		case "/user/chapter":
			io.WriteString(w, `{"error":"","code":200,"data":{"chapter":{"type":"comic","imageList":{"total":2,"per_page":8,"current_page":1,"last_page":1,"data":[{"image":"`+image1+`","image_url":"000001.data"},{"image":"`+image2+`","image_url":"000002.data"}],"has_more":false}}}}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	db := newFakeDB(t)
	defer db.Close()
	store := &fakeContentStore{paths: map[string]string{
		image1: "data/uploads/content/comic/comic-1/chapter-1/000001-a111.data",
		image2: "data/uploads/content/comic/comic-1/chapter-1/000002-b222.data",
	}}
	service := NewService(db, NewClient(server.URL, nil, 0), config.SpiderConfig{})
	service.SetContentStore(store)

	if err := service.collectV220Chapters(context.Background(), "comic", "comic-1", "chapter-1"); err != nil {
		t.Fatal(err)
	}

	assertExecArgAtContains(t, "xjmh_chapter", 7, image1)
	assertExecArgAtContains(t, "xjmh_chapter", 7, image2)
	assertExecArgAtContains(t, "xjmh_chapter", 8, `"image":"data/uploads/content/comic/comic-1/chapter-1/000001-a111.data"`)
	assertExecArgAtContains(t, "xjmh_chapter", 8, `"image":"data/uploads/content/comic/comic-1/chapter-1/000002-b222.data"`)
	assertExecArgAtContains(t, "xjmh_chapter", 8, `"image_url":"000001-a111.data"`)
	assertExecArgAtContains(t, "xjmh_chapter", 8, `"image_url":"000002-b222.data"`)
	store.assertRequested(t, image1, image2)
}

func TestCollectOneKeepsFailedComicImageURLInContent(t *testing.T) {
	const image1 = "https://cdn.example.test/000001.data"
	const image2 = "https://cdn.example.test/000002.data"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/user/chapter_list_page":
			io.WriteString(w, `{"error":"","code":200,"data":{"total":1,"per_page":100,"current_page":1,"last_page":1,"data":[{"_id":{"$oid":"chapter-1"},"type":"comic","book_id":{"$oid":"comic-1"},"title":"第1话","freeFlag":true,"sequence":1}]}}`)
		case "/user/chapter":
			io.WriteString(w, `{"error":"","code":200,"data":{"chapter":{"type":"comic","imageList":{"total":2,"per_page":8,"current_page":1,"last_page":1,"data":[{"image":"`+image1+`","image_url":"000001.data"},{"image":"`+image2+`","image_url":"000002.data"}],"has_more":false}}}}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	db := newFakeDB(t)
	defer db.Close()
	store := &fakeContentStore{
		paths: map[string]string{
			image1: "data/uploads/content/comic/comic-1/chapter-1/000001-a111.data",
		},
		errs: map[string]error{
			image2: errors.New("download failed"),
		},
	}
	service := NewService(db, NewClient(server.URL, nil, 0), config.SpiderConfig{})
	service.SetContentStore(store)

	if err := service.collectV220Chapters(context.Background(), "comic", "comic-1", "chapter-1"); err != nil {
		t.Fatal(err)
	}

	assertExecArgAtContains(t, "xjmh_chapter", 8, `"image":"data/uploads/content/comic/comic-1/chapter-1/000001-a111.data"`)
	assertExecArgAtContains(t, "xjmh_chapter", 8, `"image_url":"000001-a111.data"`)
	assertExecArgAtContains(t, "xjmh_chapter", 8, image2)
	assertExecArgAtContains(t, "xjmh_chapter", 8, `"image_url":"000002.data"`)
	store.assertRequested(t, image1, image2)
}

func TestCollectLogsCollectedImageCountPerComicChapter(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/user/chapter_list_page":
			io.WriteString(w, `{"error":"","code":200,"data":{"total":1,"per_page":100,"current_page":1,"last_page":1,"data":[{"_id":{"$oid":"chapter-1"},"type":"comic","book_id":{"$oid":"comic-1"},"title":"第1话","freeFlag":true,"sequence":1}]}}`)
		case "/user/chapter":
			io.WriteString(w, `{"error":"","code":200,"data":{"chapter":{"type":"comic","imageList":{"total":3,"per_page":8,"current_page":1,"last_page":1,"data":[{"image":"https://cdn.example.test/000001.data"},{"image":"https://cdn.example.test/000002.data"},{"image":"https://cdn.example.test/000003.data"}],"has_more":false}}}}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	db := newFakeDB(t)
	defer db.Close()
	// 第 3 张没有 fake 路径 → 下载失败 → 不计入 downloaded。
	store := &fakeContentStore{paths: map[string]string{
		"https://cdn.example.test/000001.data": "data/uploads/content/comic/comic-1/chapter-1/000001-a.data",
		"https://cdn.example.test/000002.data": "data/uploads/content/comic/comic-1/chapter-1/000002-b.data",
	}}
	service := NewService(db, NewClient(server.URL, nil, 0), config.SpiderConfig{})
	service.SetContentStore(store)
	service.imageRetryBaseDelay = time.Millisecond

	output := captureStdout(t, func() {
		if err := service.collectV220Chapters(context.Background(), "comic", "comic-1", "chapter-1"); err != nil {
			t.Fatal(err)
		}
	})

	if !strings.Contains(output, "漫画章节图片采集：book_id=comic-1 chapter_id=chapter-1 live=3 collected=3 downloaded=2 free=true") {
		t.Fatalf("expected per-chapter live/collected/downloaded image count log, got %q", output)
	}
}

func TestCollectWarnsWhenCollectedImagesFallShortOfLiveCount(t *testing.T) {
	// 源站自报 total=5，但翻页因 has_more 提前为 false 只给了 2 张 → 应记录“疑似缺失”告警。
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/user/chapter_list_page":
			io.WriteString(w, `{"error":"","code":200,"data":{"total":1,"per_page":100,"current_page":1,"last_page":1,"data":[{"_id":{"$oid":"chapter-1"},"type":"comic","book_id":{"$oid":"comic-1"},"title":"第1话","freeFlag":true,"sequence":1}]}}`)
		case "/user/chapter":
			// total=5 但 last_page=1/has_more=false，只返回 2 张：模拟源站分页头不一致导致的丢图。
			io.WriteString(w, `{"error":"","code":200,"data":{"chapter":{"type":"comic","imageList":{"total":5,"per_page":2,"current_page":1,"last_page":1,"data":[{"image":"https://cdn.example.test/000001.data"},{"image":"https://cdn.example.test/000002.data"}],"has_more":false}}}}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	db := newFakeDB(t)
	defer db.Close()
	service := NewService(db, NewClient(server.URL, nil, 0), config.SpiderConfig{})

	output := captureStdout(t, func() {
		if err := service.collectV220Chapters(context.Background(), "comic", "comic-1", "chapter-1"); err != nil {
			t.Fatal(err)
		}
	})

	if !strings.Contains(output, "漫画章节图片采集：book_id=comic-1 chapter_id=chapter-1 live=5 collected=2 downloaded=0 free=true") {
		t.Fatalf("expected live=5 collected=2 log, got %q", output)
	}
	// 该测试章节 freeFlag=true（可访问），采不全应判为真正的异常告警。
	if !strings.Contains(output, "漫画章节图片疑似缺失：book_id=comic-1 chapter_id=chapter-1 live=5 collected=2 missing=3") {
		t.Fatalf("expected missing-images warning, got %q", output)
	}
}

func TestCollectSkipsPaidChapter(t *testing.T) {
	// 付费/锁定章节源站只返回预览图：不请求章节详情、不下载、不入库。
	var chapterCalls int
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/user/chapter_list_page":
			io.WriteString(w, `{"error":"","code":200,"data":{"total":2,"per_page":100,"current_page":1,"last_page":1,"data":[{"_id":{"$oid":"chapter-paid"},"type":"comic","book_id":{"$oid":"comic-1"},"title":"第3话","freeFlag":false,"vipFree":false,"free":false,"flag":"付费","sequence":3},{"_id":{"$oid":"chapter-vip"},"type":"comic","book_id":{"$oid":"comic-1"},"title":"第4话","freeFlag":false,"vipFree":true,"free":false,"sequence":4}]}}`)
		case "/user/chapter":
			chapterCalls++
			io.WriteString(w, `{"error":"","code":200,"data":{"chapter":{"type":"comic","imageList":{"total":1,"per_page":8,"current_page":1,"last_page":1,"data":[{"image":"https://cdn.example.test/000001.data"}],"has_more":false}}}}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	db := newFakeDB(t)
	defer db.Close()
	service := NewService(db, NewClient(server.URL, nil, 0), config.SpiderConfig{})

	if err := service.collectV220Chapters(context.Background(), "comic", "comic-1", "chapter-paid"); err == nil || !strings.Contains(err.Error(), "chapter is paid") {
		t.Fatalf("expected paid chapter error, got %v", err)
	}
	if chapterCalls != 0 {
		t.Fatalf("paid chapter should not fetch detail, got %d calls", chapterCalls)
	}
	assertExecNotContains(t, "xjmh_chapter")

	if err := service.collectV220Chapters(context.Background(), "comic", "comic-1", ""); err != nil {
		t.Fatal(err)
	}
	if chapterCalls != 1 {
		t.Fatalf("only the VIP-free chapter should be fetched, got %d calls", chapterCalls)
	}
	assertExecArg(t, "chapter-vip")
	for _, exec := range fakeExecs {
		for _, arg := range exec.args {
			if arg.Value == "chapter-paid" {
				t.Fatalf("paid chapter should not be stored, got %#v", exec)
			}
		}
	}
}

func TestCollectTypeSkipsBookWithOnlyPaidChapters(t *testing.T) {
	// 全部章节付费的作品不入库（否则只剩作品记录和封面，MacCMS 会导入为空作品）。
	var detailCalls int
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/index/searchCategory":
			io.WriteString(w, `{"total":2,"per_page":12,"current_page":1,"last_page":1,"data":[{"_id":{"$oid":"comic-paid"},"type":"comic","title":"Paid","chapterCount":1,"status":0},{"_id":{"$oid":"comic-free"},"type":"comic","title":"Free","chapterCount":2,"status":0}],"has_more":false}`)
		case "/user/chapter_list_page":
			body, _ := io.ReadAll(r.Body)
			if strings.Contains(string(body), "comic-paid") {
				io.WriteString(w, `{"error":"","code":200,"data":{"total":1,"per_page":100,"current_page":1,"last_page":1,"data":[{"_id":{"$oid":"chapter-paid"},"type":"comic","book_id":{"$oid":"comic-paid"},"title":"第1话","freeFlag":false,"vipFree":false,"free":false,"sequence":1}],"has_more":false}}`)
				return
			}
			io.WriteString(w, `{"error":"","code":200,"data":{"total":2,"per_page":100,"current_page":1,"last_page":1,"data":[{"_id":{"$oid":"chapter-locked"},"type":"comic","book_id":{"$oid":"comic-free"},"title":"第1话","freeFlag":false,"sequence":1},{"_id":{"$oid":"chapter-free"},"type":"comic","book_id":{"$oid":"comic-free"},"title":"第2话","freeFlag":true,"sequence":2}],"has_more":false}}`)
		case "/user/chapter":
			detailCalls++
			writeTestV220ChapterDetail(t, w, r)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	for _, incremental := range []bool{false, true} {
		detailCalls = 0
		db := newFakeDB(t)
		service := NewService(db, NewClient(server.URL, nil, 0), config.SpiderConfig{FetchChapters: true, ChapterPageSize: 100})
		var err error
		if incremental {
			err = service.collectTypeIncremental(context.Background(), "comic")
		} else {
			err = service.collectType(context.Background(), "comic")
		}
		if err != nil {
			t.Fatal(err)
		}
		assertExecArgMissing(t, "comic-paid")
		assertExecArgMissing(t, "chapter-paid")
		assertExecArgAt(t, "INSERT INTO xjmh_book", 1, "comic-free")
		assertExecArg(t, "chapter-free")
		if detailCalls != 1 {
			t.Fatalf("incremental=%v: expected detail only for the free chapter, got %d", incremental, detailCalls)
		}
		db.Close()
	}
}

func TestCollectOneStoresNovelChapterPathAsFullSourceContentURL(t *testing.T) {
	var calls []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls = append(calls, r.URL.Path)
		switch r.URL.Path {
		case "/user/chapter_list_page":
			io.WriteString(w, `{"error":"","code":200,"data":{"total":1,"per_page":100,"current_page":1,"last_page":1,"data":[{"_id":{"$oid":"chapter-1"},"type":"novel","book_id":{"$oid":"novel-1"},"title":"第1章","freeFlag":true,"sequence":1}]}}`)
		case "/user/chapter":
			io.WriteString(w, `{"error":"","code":200,"data":{"chapter":{"type":"novel","path":"20250106050353huoqas.data","imageList":{"total":0,"per_page":8,"current_page":1,"last_page":0,"data":[],"has_more":false}}}}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	db := newFakeDB(t)
	defer db.Close()
	service := NewService(db, NewClient(server.URL, nil, 0), config.SpiderConfig{})

	if err := service.collectV220Chapters(context.Background(), "novel", "novel-1", "chapter-1"); err != nil {
		t.Fatal(err)
	}

	assertCalled(t, calls, "/user/chapter")
	assertExecArg(t, "https://os.bqpwlw.com/static/novel/novel-1/20250106050353huoqas.data")
	assertExecArgAt(t, "xjmh_chapter", 8, nil)
}

func TestCollectOneDownloadsNovelChapterContent(t *testing.T) {
	const encodedBody = "44CA44CA5Lit5paH5rWL6K+V"
	var server *httptest.Server
	server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/user/chapter_list_page":
			io.WriteString(w, `{"error":"","code":200,"data":{"total":1,"per_page":100,"current_page":1,"last_page":1,"data":[{"_id":{"$oid":"chapter-1"},"type":"novel","book_id":{"$oid":"novel-1"},"title":"第1章","freeFlag":true,"sequence":1}]}}`)
		case "/user/chapter":
			chURL := server.URL + "/static/novel/novel-1/chapter.data"
			io.WriteString(w, `{"error":"","code":200,"data":{"chapter":{"type":"novel","content":"`+chURL+`"}}}`)
		case "/static/novel/novel-1/chapter.data":
			io.WriteString(w, encodedBody)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	sourceURL := server.URL + "/static/novel/novel-1/chapter.data"

	db := newFakeDB(t)
	defer db.Close()
	store := &fakeContentStore{}
	service := NewService(db, NewClient(server.URL, nil, 0), config.SpiderConfig{})
	service.SetContentStore(store)

	if err := service.collectV220Chapters(context.Background(), "novel", "novel-1", "chapter-1"); err != nil {
		t.Fatal(err)
	}

	assertExecArgAt(t, "xjmh_chapter", 7, sourceURL)
	assertExecArgAt(t, "xjmh_chapter", 8, "data/uploads/content/novel/novel-1/chapter-1/content.txt")
}

func TestCollectOneLeavesNovelContentEmptyWhenDownloadFails(t *testing.T) {
	const sourceURL = "https://cdn.example.test/static/novel/novel-1/chapter.data"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/user/chapter_list_page":
			io.WriteString(w, `{"error":"","code":200,"data":{"total":1,"per_page":100,"current_page":1,"last_page":1,"data":[{"_id":{"$oid":"chapter-1"},"type":"novel","book_id":{"$oid":"novel-1"},"title":"第1章","freeFlag":true,"sequence":1}]}}`)
		case "/user/chapter":
			io.WriteString(w, `{"error":"","code":200,"data":{"chapter":{"type":"novel","content":"`+sourceURL+`"}}}`)
		case "/static/novel/novel-1/chapter.data":
			http.Error(w, "fail", http.StatusInternalServerError)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	db := newFakeDB(t)
	defer db.Close()
	store := &fakeContentStore{}
	service := NewService(db, NewClient(server.URL, nil, 0), config.SpiderConfig{})
	service.SetContentStore(store)

	if err := service.collectV220Chapters(context.Background(), "novel", "novel-1", "chapter-1"); err != nil {
		t.Fatal(err)
	}

	assertExecArgAt(t, "xjmh_chapter", 7, sourceURL)
	assertExecArgAt(t, "xjmh_chapter", 8, nil)
}

func TestCollectOneUsesUnversionedChapterDetailPath(t *testing.T) {
	var calls []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls = append(calls, r.URL.Path)
		switch r.URL.Path {
		case "/user/chapter_list_page":
			io.WriteString(w, `{"error":"","code":200,"data":{"total":1,"per_page":100,"current_page":1,"last_page":1,"data":[{"_id":{"$oid":"chapter-1"},"type":"novel","book_id":{"$oid":"novel-1"},"title":"第1章","freeFlag":true,"sequence":1}]}}`)
		case "/user/chapter":
			io.WriteString(w, `{"error":"","code":200,"data":{"chapter":{"type":"novel","path":"chapter.data"}}}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	db := newFakeDB(t)
	defer db.Close()
	service := NewService(db, NewClient(server.URL, nil, 0), config.SpiderConfig{})

	if err := service.collectV220Chapters(context.Background(), "novel", "novel-1", "chapter-1"); err != nil {
		t.Fatal(err)
	}

	assertCalled(t, calls, "/user/chapter")
	assertExecArg(t, "https://os.bqpwlw.com/static/novel/novel-1/chapter.data")
}

func TestCollectOneStoresNovelChapterContentWhenPathIsMissing(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/user/chapter_list_page":
			io.WriteString(w, `{"error":"","code":200,"data":{"total":1,"per_page":100,"current_page":1,"last_page":1,"data":[{"_id":{"$oid":"chapter-1"},"type":"novel","book_id":{"$oid":"novel-1"},"title":"第1章","freeFlag":true,"sequence":1}]}}`)
		case "/user/chapter":
			io.WriteString(w, `{"error":"","code":200,"data":{"chapter":{"type":"novel","content":"https://cdn.example.test/static/novel/novel-1/chapter.data"}}}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	db := newFakeDB(t)
	defer db.Close()
	service := NewService(db, NewClient(server.URL, nil, 0), config.SpiderConfig{})

	if err := service.collectV220Chapters(context.Background(), "novel", "novel-1", "chapter-1"); err != nil {
		t.Fatal(err)
	}

	assertExecArg(t, "https://cdn.example.test/static/novel/novel-1/chapter.data")
	assertExecArgAt(t, "xjmh_chapter", 8, nil)
}

func TestCollectOneStoresNovelChapterWhenContentIsMissing(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/user/chapter_list_page":
			io.WriteString(w, `{"error":"","code":200,"data":{"total":1,"per_page":100,"current_page":1,"last_page":1,"data":[{"_id":{"$oid":"chapter-1"},"type":"novel","book_id":{"$oid":"novel-1"},"title":"第1章","freeFlag":true,"sequence":1}]}}`)
		case "/user/chapter":
			io.WriteString(w, `{"error":"","code":200,"data":{"chapter":{"type":"novel"}}}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	db := newFakeDB(t)
	defer db.Close()
	service := NewService(db, NewClient(server.URL, nil, 0), config.SpiderConfig{})

	if err := service.collectV220Chapters(context.Background(), "novel", "novel-1", "chapter-1"); err != nil {
		t.Fatal(err)
	}

	assertExecContains(t, "xjmh_chapter")
	assertExecArg(t, "chapter-1")
	assertExecArgAt(t, "xjmh_chapter", 7, nil)
	assertExecArgAt(t, "xjmh_chapter", 8, nil)
}

func TestSaveV220ComicEnqueuesBookCoverDownloadWithoutBlocking(t *testing.T) {
	db := newFakeDB(t)
	defer db.Close()
	started := make(chan storage.SaveRequest, 1)
	release := make(chan struct{})
	store := &fakeAsyncCoverStore{
		path:    "covers/book/comic-1/cover.jpg",
		started: started,
		release: release,
	}
	downloader := NewCoverDownloader(db, store, CoverDownloaderConfig{Workers: 1, QueueSize: 10})
	defer downloader.Close()
	service := NewService(db, NewClient("http://example.test", nil, 0), config.SpiderConfig{})
	service.SetCoverDownloader(downloader)

	if err := service.saveV220Comic(context.Background(), v220ListItem{
		ID:    oid{OID: "comic-1"},
		Type:  "comic",
		Title: "Comic",
		Cover: "https://cdn.example.test/comic-cover.jpg",
	}); err != nil {
		t.Fatal(err)
	}

	select {
	case req := <-started:
		if req.Kind != storage.KindBookCover || req.BookID != "comic-1" || req.SourceURL != "https://cdn.example.test/comic-cover.jpg" {
			t.Fatalf("unexpected download request: %#v", req)
		}
	case <-time.After(time.Second):
		t.Fatal("expected async cover download to start")
	}
	assertExecArgMissing(t, "covers/book/comic-1/cover.jpg")

	close(release)
	if err := downloader.Wait(context.Background()); err != nil {
		t.Fatal(err)
	}
	assertExecArg(t, "covers/book/comic-1/cover.jpg")
}

func TestSaveV220ChapterEnqueuesOnlyComicChapterCoverDownload(t *testing.T) {
	db := newFakeDB(t)
	defer db.Close()
	started := make(chan storage.SaveRequest, 2)
	store := &fakeAsyncCoverStore{
		path:    "covers/chapter/comic-1/chapter-1/cover.jpg",
		started: started,
	}
	downloader := NewCoverDownloader(db, store, CoverDownloaderConfig{Workers: 1, QueueSize: 10})
	defer downloader.Close()
	service := NewService(db, NewClient("http://example.test", nil, 0), config.SpiderConfig{})
	service.SetCoverDownloader(downloader)

	if err := service.saveV220Chapter(context.Background(), v220ChapterItem{
		ID:     oid{OID: "chapter-1"},
		Type:   "comic",
		BookID: oid{OID: "comic-1"},
		Title:  "第1话",
		Cover:  "https://cdn.example.test/chapter-cover.jpg",
	}); err != nil {
		t.Fatal(err)
	}
	if err := downloader.Wait(context.Background()); err != nil {
		t.Fatal(err)
	}

	select {
	case req := <-started:
		if req.Kind != storage.KindChapterCover || req.BookID != "comic-1" || req.ChapterID != "chapter-1" {
			t.Fatalf("unexpected download request: %#v", req)
		}
	default:
		t.Fatal("expected comic chapter cover download")
	}
	assertExecArg(t, "covers/chapter/comic-1/chapter-1/cover.jpg")

	if err := service.saveV220Chapter(context.Background(), v220ChapterItem{
		ID:             oid{OID: "novel-chapter"},
		Type:           "novel",
		BookID:         oid{OID: "novel-1"},
		Title:          "第1章",
		SourceCoverURL: "https://cdn.example.test/novel-cover.jpg",
	}); err != nil {
		t.Fatal(err)
	}
	if err := downloader.Wait(context.Background()); err != nil {
		t.Fatal(err)
	}

	select {
	case req := <-started:
		t.Fatalf("novel chapter should not enqueue cover download: %#v", req)
	default:
	}
}

func TestCoverDownloaderRejectsWhenQueueIsFull(t *testing.T) {
	db := newFakeDB(t)
	defer db.Close()
	started := make(chan storage.SaveRequest, 2)
	release := make(chan struct{})
	store := &fakeAsyncCoverStore{
		path:    "covers/book/book/cover.jpg",
		started: started,
		release: release,
	}
	downloader := NewCoverDownloader(db, store, CoverDownloaderConfig{Workers: 1, QueueSize: 1})
	defer downloader.Close()

	first := coverJob{
		kind:      storage.KindBookCover,
		typ:       "comic",
		id:        "book-1",
		bookID:    "book-1",
		sourceURL: "https://cdn.example.test/1.data",
	}
	if err := downloader.Enqueue(first); err != nil {
		t.Fatalf("first enqueue should succeed: %v", err)
	}

	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("expected worker to start first download")
	}

	second := coverJob{
		kind:      storage.KindBookCover,
		typ:       "comic",
		id:        "book-2",
		bookID:    "book-2",
		sourceURL: "https://cdn.example.test/2.data",
	}
	if err := downloader.Enqueue(second); err != nil {
		t.Fatalf("second enqueue should fill queue: %v", err)
	}

	third := coverJob{
		kind:      storage.KindBookCover,
		typ:       "comic",
		id:        "book-3",
		bookID:    "book-3",
		sourceURL: "https://cdn.example.test/3.data",
	}
	err := downloader.Enqueue(third)
	if err == nil || !strings.Contains(err.Error(), "cover download queue is full") {
		t.Fatalf("expected queue full error, got %v", err)
	}

	close(release)
	if err := downloader.Wait(context.Background()); err != nil {
		t.Fatal(err)
	}
}

func TestCollectOneCollectsChaptersWithoutPersistingProgressLogs(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/index/login":
			io.WriteString(w, `{"error":"","code":200,"data":{"token":"token-1"}}`)
		case "/user/chapter_list_page":
			io.WriteString(w, `{"error":"","code":200,"data":{"total":1,"per_page":100,"current_page":1,"last_page":1,"data":[{"_id":{"$oid":"chapter-1"},"type":"comic","book_id":{"$oid":"comic-1"},"title":"第1话","freeFlag":true,"vipFree":false,"sequence":1,"free":true,"score":7.5,"flag":"免费"}],"has_more":false}}`)
		case "/user/chapter":
			writeTestV220ChapterDetail(t, w, r)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	db := newFakeDB(t)
	defer db.Close()
	service := NewService(db, NewClient(server.URL, nil, 0), config.SpiderConfig{
		ChapterPageSize: 100,
	}, config.SourceConfig{
		Username: "user-1",
		Password: "pass-1",
	})

	if err := service.CollectOne(context.Background(), "comic", "comic-1", ""); err != nil {
		t.Fatal(err)
	}

	assertExecArg(t, "chapter-1")
	assertExecArgMissing(t, "章节分页开始：type=comic book_id=comic-1 page=1 page_size=100")
	assertExecArgMissing(t, "章节已保存：type=comic book_id=comic-1 chapter_id=chapter-1 title=第1话 sequence=1")
	assertExecArgMissing(t, "章节采集完成：type=comic book_id=comic-1 count=1")
}

func TestCollectChaptersSkipsFailedChapterDetailAndContinues(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/user/chapter_list_page":
			io.WriteString(w, `{"error":"","code":200,"data":{"total":2,"per_page":100,"current_page":1,"last_page":1,"data":[{"_id":{"$oid":"chapter-bad"},"type":"comic","book_id":{"$oid":"comic-1"},"title":"Bad","freeFlag":true,"sequence":1},{"_id":{"$oid":"chapter-good"},"type":"comic","book_id":{"$oid":"comic-1"},"title":"Good","freeFlag":true,"sequence":2}],"has_more":false}}`)
		case "/user/chapter":
			body, err := io.ReadAll(r.Body)
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(string(body), "chapter-bad") {
				http.Error(w, "chapter blocked", http.StatusBadGateway)
				return
			}
			writeTestV220ChapterDetail(t, w, r)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	db := newFakeDB(t)
	defer db.Close()
	client := NewClient(server.URL, nil, 0)
	client.postRetryBaseDelay = time.Millisecond
	service := NewService(db, client, config.SpiderConfig{
		ChapterPageSize: 100,
	})

	if err := service.collectV220Chapters(context.Background(), "comic", "comic-1", ""); err != nil {
		t.Fatal(err)
	}

	assertExecArg(t, "chapter-good")
	assertExecArgMissing(t, "chapter-bad")
}

func TestPostJSONPrefersRawJSONBeforeURLUnescape(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, `{"value":"%22quoted%22","ok":true}`)
	}))
	defer server.Close()

	client := NewClient(server.URL, nil, 0)
	var resp struct {
		Value string `json:"value"`
		OK    bool   `json:"ok"`
	}

	if err := client.PostJSON(context.Background(), "/test", map[string]string{}, &resp); err != nil {
		t.Fatal(err)
	}
	if resp.Value != "%22quoted%22" || !resp.OK {
		t.Fatalf("unexpected response: %#v", resp)
	}
}

func TestPostJSONInvalidJSONIncludesResponsePreview(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("content-type", "text/plain")
		io.WriteString(w, `token expired`)
	}))
	defer server.Close()

	client := NewClient(server.URL, nil, 0)
	var resp struct {
		OK bool `json:"ok"`
	}

	err := client.PostJSON(context.Background(), "/test", map[string]string{}, &resp)
	if err == nil {
		t.Fatal("expected invalid json error")
	}
	if !strings.Contains(err.Error(), "content_type=text/plain") || !strings.Contains(err.Error(), "body_preview=token ***") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestPostJSONSendsTokenCookieAfterLogin(t *testing.T) {
	var gotCookie string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/index/login":
			io.WriteString(w, `{"error":"","code":200,"data":{"token":"token/with+chars=="}}`)
		case "/user/chapter_list_page":
			if r.Header.Get("authorization") != "token/with+chars==" {
				t.Fatalf("missing authorization header: %q", r.Header.Get("authorization"))
			}
			gotCookie = r.Header.Get("cookie")
			io.WriteString(w, `{"error":"","code":200,"data":{"data":[],"has_more":false}}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	client := NewClient(server.URL, nil, 0)
	if err := client.Login(context.Background(), "user-1", "pass-1"); err != nil {
		t.Fatal(err)
	}
	var resp v220ChapterListResp
	if err := client.PostJSON(context.Background(), "/user/chapter_list_page", v220ChapterListReq{BookID: "book-1", Page: 1, PageSize: 100}, &resp); err != nil {
		t.Fatal(err)
	}

	if gotCookie != "token=token%2Fwith%2Bchars%3D%3D" {
		t.Fatalf("unexpected cookie: %q", gotCookie)
	}
}

func TestFetchResolvesRelativeURLAndSendsTokenCookie(t *testing.T) {
	var gotCookie string
	var gotAuth string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/index/login":
			io.WriteString(w, `{"error":"","code":200,"data":{"token":"token-1"}}`)
		case "/images/cover.jpg":
			gotAuth = r.Header.Get("authorization")
			gotCookie = r.Header.Get("cookie")
			w.Header().Set("content-type", "image/jpeg")
			io.WriteString(w, "image-bytes")
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	client := NewClient(server.URL, nil, 0)
	if err := client.Login(context.Background(), "user-1", "pass-1"); err != nil {
		t.Fatal(err)
	}
	result, err := client.Fetch(context.Background(), "/images/cover.jpg", 1024)
	if err != nil {
		t.Fatal(err)
	}

	if string(result.Data) != "image-bytes" || result.ContentType != "image/jpeg" {
		t.Fatalf("unexpected fetch result: %#v", result)
	}
	if gotAuth != "token-1" || gotCookie != "token=token-1" {
		t.Fatalf("missing auth headers: auth=%q cookie=%q", gotAuth, gotCookie)
	}
}

func TestPostJSONSendsMobileFingerprintHeaders(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("withcredentials") != "true" {
			t.Fatalf("missing withcredentials header: %q", r.Header.Get("withcredentials"))
		}
		if r.Header.Get("x-build") == "" || r.Header.Get("x-fp") == "" || r.Header.Get("x-uuid") == "" {
			t.Fatalf("missing fingerprint headers: x-build=%q x-fp=%q x-uuid=%q",
				r.Header.Get("x-build"), r.Header.Get("x-fp"), r.Header.Get("x-uuid"))
		}
		if !strings.Contains(r.Header.Get("user-agent"), "Mobile Safari") {
			t.Fatalf("unexpected user-agent: %q", r.Header.Get("user-agent"))
		}
		io.WriteString(w, `{"ok":true}`)
	}))
	defer server.Close()

	client := NewClient(server.URL, nil, 0)
	var resp struct {
		OK bool `json:"ok"`
	}
	if err := client.PostJSON(context.Background(), "/test", map[string]string{}, &resp); err != nil {
		t.Fatal(err)
	}
	if !resp.OK {
		t.Fatalf("unexpected response: %#v", resp)
	}
}

func TestLoginPinsSuccessfulBackupURL(t *testing.T) {
	primaryCalls := 0
	primary := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		primaryCalls++
		if r.URL.Path == "/index/login" {
			http.Error(w, "primary unavailable", http.StatusBadGateway)
			return
		}
		t.Fatalf("request after login should not use primary: %s", r.URL.Path)
	}))
	defer primary.Close()

	backupCalls := 0
	backup := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		backupCalls++
		switch r.URL.Path {
		case "/index/login":
			io.WriteString(w, `{"error":"","code":200,"data":{"token":"token-1"}}`)
		case "/user/chapter_list_page":
			if r.Header.Get("authorization") != "token-1" {
				t.Fatalf("missing authorization header: %q", r.Header.Get("authorization"))
			}
			io.WriteString(w, `{"error":"","code":200,"data":{"data":[],"has_more":false}}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer backup.Close()

	client := NewClient(primary.URL, []string{backup.URL}, 0)
	if err := client.Login(context.Background(), "user-1", "pass-1"); err != nil {
		t.Fatal(err)
	}
	var resp v220ChapterListResp
	if err := client.PostJSON(context.Background(), "/user/chapter_list_page", v220ChapterListReq{BookID: "book-1", Page: 1, PageSize: 100}, &resp); err != nil {
		t.Fatal(err)
	}

	if primaryCalls != 1 {
		t.Fatalf("expected primary only for login attempt, got %d calls", primaryCalls)
	}
	if backupCalls != 2 {
		t.Fatalf("expected backup login and chapter calls, got %d calls", backupCalls)
	}
}

func TestNewClientUsesSlowPostRetryDelay(t *testing.T) {
	client := NewClient("http://example.test", nil, 0)

	if client.postRetryBaseDelay != 5*time.Minute {
		t.Fatalf("expected slow post retry delay, got %s", client.postRetryBaseDelay)
	}
	if got := postAttempts(1); got != 2 {
		t.Fatalf("expected one retry for single URL, got %d attempts", got)
	}
}

func TestPostJSONRetriesTransientErrorOnPinnedURL(t *testing.T) {
	chapterCalls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/index/login":
			io.WriteString(w, `{"error":"","code":200,"data":{"token":"token-1"}}`)
		case "/user/chapter_list_page":
			chapterCalls++
			if chapterCalls < 2 {
				http.Error(w, "temporary bad gateway", http.StatusBadGateway)
				return
			}
			io.WriteString(w, `{"error":"","code":200,"data":{"data":[],"has_more":false}}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	client := NewClient(server.URL, nil, 0)
	client.postRetryBaseDelay = time.Millisecond
	if err := client.Login(context.Background(), "user-1", "pass-1"); err != nil {
		t.Fatal(err)
	}
	var resp v220ChapterListResp
	if err := client.PostJSON(context.Background(), "/user/chapter_list_page", v220ChapterListReq{BookID: "book-1", Page: 1, PageSize: 100}, &resp); err != nil {
		t.Fatal(err)
	}

	if chapterCalls != 2 {
		t.Fatalf("expected transient request to be retried, got %d calls", chapterCalls)
	}
}

func TestCollectTypeUsesV220NovelPagination(t *testing.T) {
	var calls []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls = append(calls, r.URL.String())
		switch r.URL.Path {
		case "/index/searchCategory":
			body, err := io.ReadAll(r.Body)
			if err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(string(body), `"type":"novel"`) || !strings.Contains(string(body), `"page":1`) {
				t.Fatalf("unexpected searchCategory body: %s", string(body))
			}
			io.WriteString(w, `{"total":1,"per_page":12,"current_page":1,"last_page":1,"data":[{"_id":{"$oid":"novel-1"},"type":"novel","title":"Novel","chapterCount":2,"readCount":"11.2万","score":"8.5","vipFree":false,"status":1,"categorys":[{"$oid":"novel-cat"}],"cover":"cover.jpg","cover_url":"cover.data"}],"has_more":false}`)
		case "/user/chapter_list_page":
			body, err := io.ReadAll(r.Body)
			if err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(string(body), `"book_id":"novel-1"`) {
				t.Fatalf("unexpected chapter_list_page body: %s", string(body))
			}
			io.WriteString(w, `{"error":"","code":200,"data":{"total":1,"per_page":100,"current_page":1,"last_page":1,"data":[{"_id":{"$oid":"novel-chapter"},"type":"novel","book_id":{"$oid":"novel-1"},"title":"第1章","freeFlag":true,"vipFree":false,"sequence":1,"free":true,"score":7.5,"flag":"免费","fill":"outline"}],"has_more":false}}`)
		case "/user/chapter":
			writeTestV220ChapterDetail(t, w, r)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	db := newFakeDB(t)
	defer db.Close()
	service := NewService(db, NewClient(server.URL, nil, 0), config.SpiderConfig{
		FetchChapters: true,
	})

	if err := service.collectType(context.Background(), "novel"); err != nil {
		t.Fatal(err)
	}

	assertCalled(t, calls, "/index/searchCategory")
	assertCalled(t, calls, "/user/chapter_list_page")
	assertExecContains(t, "xjmh_book")
	assertExecContains(t, "xjmh_chapter")
	assertExecArg(t, "novel-1")
	assertExecArg(t, "novel-chapter")
	assertExecArg(t, "novel")
	assertExecArg(t, "Novel")
	assertExecArg(t, "cover.jpg")
	assertExecArgAt(t, "xjmh_book", 12, nil)
	assertExecArgMissing(t, "cover.data")
}

func TestCollectTypeIncrementalSkipsCompletedLocalBook(t *testing.T) {
	var calls []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls = append(calls, r.URL.Path)
		switch r.URL.Path {
		case "/index/searchCategory":
			io.WriteString(w, `{"total":1,"per_page":12,"current_page":1,"last_page":1,"data":[{"_id":{"$oid":"comic-complete"},"type":"comic","title":"Complete","chapterCount":9,"status":1}],"has_more":false}`)
		case "/user/chapter_list_page":
			t.Fatal("completed local book should not collect chapters")
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	db := newFakeDBWithBookStates(t, map[string]fakeBookState{
		"comic|comic-complete": {chapterCount: 9, sourceStatus: 1, exists: true},
	})
	defer db.Close()
	service := NewService(db, NewClient(server.URL, nil, 0), config.SpiderConfig{
		FetchChapters: true,
	})

	if err := service.collectTypeIncremental(context.Background(), "comic"); err != nil {
		t.Fatal(err)
	}

	assertCalled(t, calls, "/index/searchCategory")
	assertExecArgMissing(t, "chapter_list_page")
	assertExecArgMissing(t, "增量作品跳过：type=comic book_id=comic-complete reason=completed")
}

func TestCollectTypeIncrementalMarksSourceCompletedBookAndCollectsMissingChapters(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/index/searchCategory":
			io.WriteString(w, `{"total":1,"per_page":12,"current_page":1,"last_page":1,"data":[{"_id":{"$oid":"comic-finished"},"type":"comic","title":"Finished","chapterCount":10,"status":1}],"has_more":false}`)
		case "/user/chapter_list_page":
			io.WriteString(w, `{"error":"","code":200,"data":{"total":2,"per_page":100,"current_page":1,"last_page":1,"data":[{"_id":{"$oid":"chapter-existing"},"type":"comic","book_id":{"$oid":"comic-finished"},"title":"Existing","freeFlag":true,"sequence":1},{"_id":{"$oid":"chapter-missing"},"type":"comic","book_id":{"$oid":"comic-finished"},"title":"Missing","freeFlag":true,"sequence":2}],"has_more":false}}`)
		case "/user/chapter":
			writeTestV220ChapterDetail(t, w, r)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	db := newFakeDBWithBookStates(t, map[string]fakeBookState{
		"comic|comic-finished": {chapterCount: 8, sourceStatus: 0, exists: true},
	})
	// chapter-existing 已有完整（整页合并后归一化）的图片内容，增量应跳过它。
	fakeChapterContents = map[string]string{
		"comic|chapter-existing": `{"total":1,"per_page":1,"current_page":1,"last_page":1,"data":[{"image":"x"}],"has_more":false}`,
	}
	defer db.Close()
	service := NewService(db, NewClient(server.URL, nil, 0), config.SpiderConfig{
		FetchChapters:   true,
		ChapterPageSize: 100,
	})

	if err := service.collectTypeIncremental(context.Background(), "comic"); err != nil {
		t.Fatal(err)
	}

	assertExecArg(t, "comic-finished")
	assertExecArg(t, int64(1))
	assertExecArg(t, "chapter-missing")
	assertExecArgMissingInQuery(t, "xjmh_chapter", "chapter-existing")
	assertExecArgMissing(t, "增量章节采集开始：type=comic book_id=comic-finished reason=completed_source source_chapter_count=10 local_chapter_count=8")
}

func TestCollectTypeIncrementalContinuesPastUnchangedBooks(t *testing.T) {
	searchCalls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/index/searchCategory":
			searchCalls++
			if searchCalls == 1 {
				var b strings.Builder
				b.WriteString(`{"total":22,"per_page":21,"current_page":1,"last_page":2,"data":[`)
				for i := 1; i <= 21; i++ {
					if i > 1 {
						b.WriteString(",")
					}
					fmt.Fprintf(&b, `{"_id":{"$oid":"comic-%d"},"type":"comic","title":"Unchanged %d","chapterCount":%d,"status":0}`, i, i, i)
				}
				b.WriteString(`],"has_more":true}`)
				io.WriteString(w, b.String())
				return
			}
			if searchCalls == 2 {
				io.WriteString(w, `{"total":3,"per_page":2,"current_page":2,"last_page":2,"data":[{"_id":{"$oid":"comic-3"},"type":"comic","title":"Changed","chapterCount":6,"status":0}],"has_more":false}`)
				return
			}
			t.Fatalf("unexpected page call: %d", searchCalls)
		case "/user/chapter_list_page":
			io.WriteString(w, `{"error":"","code":200,"data":{"total":1,"per_page":100,"current_page":1,"last_page":1,"data":[{"_id":{"$oid":"chapter-3"},"type":"comic","book_id":{"$oid":"comic-3"},"title":"Chapter 3","freeFlag":true,"sequence":6}],"has_more":false}}`)
		case "/user/chapter":
			writeTestV220ChapterDetail(t, w, r)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	states := map[string]fakeBookState{
		"comic|comic-3": {chapterCount: 4, sourceStatus: 0, exists: true},
	}
	for i := 1; i <= 21; i++ {
		states[fmt.Sprintf("comic|comic-%d", i)] = fakeBookState{chapterCount: int64(i), sourceStatus: 0, exists: true}
	}
	db := newFakeDBWithBookStates(t, states)
	defer db.Close()
	service := NewService(db, NewClient(server.URL, nil, 0), config.SpiderConfig{
		FetchChapters:   true,
		ChapterPageSize: 100,
	})

	if err := service.collectTypeIncremental(context.Background(), "comic"); err != nil {
		t.Fatal(err)
	}

	if searchCalls != 2 {
		t.Fatalf("expected incremental collection to continue to page 2, got %d search calls", searchCalls)
	}
	assertExecArg(t, "chapter-3")
	assertExecArgMissing(t, "增量章节跳过：type=comic book_id=comic-1 reason=unchanged source_chapter_count=1 local_chapter_count=1")
	assertExecArgMissing(t, "reason=unchanged_limit")
}

func TestCollectTypeIncrementalStopsCurrentTypeWithoutErrorOnPageFailure(t *testing.T) {
	searchCalls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/index/searchCategory":
			searchCalls++
			if searchCalls == 1 {
				io.WriteString(w, `{"total":2,"per_page":1,"current_page":1,"last_page":2,"data":[{"_id":{"$oid":"comic-1"},"type":"comic","title":"First","chapterCount":1,"status":0}],"has_more":true}`)
				return
			}
			http.Error(w, "upstream bad gateway", http.StatusBadGateway)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	db := newFakeDB(t)
	defer db.Close()
	client := NewClient(server.URL, nil, 0)
	client.postRetryBaseDelay = time.Millisecond
	service := NewService(db, client, config.SpiderConfig{})

	if err := service.collectTypeIncremental(context.Background(), "comic"); err != nil {
		t.Fatal(err)
	}

	assertExecArg(t, "comic-1")
}

func TestCollectTypeIncrementalCollectsNewAndChangedBooks(t *testing.T) {
	var calls []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls = append(calls, r.URL.String())
		switch r.URL.Path {
		case "/index/searchCategory":
			io.WriteString(w, `{"total":2,"per_page":12,"current_page":1,"last_page":1,"data":[{"_id":{"$oid":"comic-new"},"type":"comic","title":"New","chapterCount":1,"status":0},{"_id":{"$oid":"comic-changed"},"type":"comic","title":"Changed","chapterCount":4,"status":0}],"has_more":false}`)
		case "/user/chapter_list_page":
			body, err := io.ReadAll(r.Body)
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(string(body), "comic-new") {
				io.WriteString(w, `{"error":"","code":200,"data":{"total":1,"per_page":100,"current_page":1,"last_page":1,"data":[{"_id":{"$oid":"chapter-new"},"type":"comic","book_id":{"$oid":"comic-new"},"title":"New Chapter","freeFlag":true,"sequence":1}],"has_more":false}}`)
				return
			}
			if strings.Contains(string(body), "comic-changed") {
				io.WriteString(w, `{"error":"","code":200,"data":{"total":1,"per_page":100,"current_page":1,"last_page":1,"data":[{"_id":{"$oid":"chapter-changed"},"type":"comic","book_id":{"$oid":"comic-changed"},"title":"Changed Chapter","freeFlag":true,"sequence":4}],"has_more":false}}`)
				return
			}
			t.Fatalf("unexpected chapter body: %s", string(body))
		case "/user/chapter":
			writeTestV220ChapterDetail(t, w, r)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	db := newFakeDBWithBookStates(t, map[string]fakeBookState{
		"comic|comic-changed": {chapterCount: 2, sourceStatus: 0, exists: true},
	})
	defer db.Close()
	service := NewService(db, NewClient(server.URL, nil, 0), config.SpiderConfig{
		FetchChapters:   true,
		ChapterPageSize: 100,
	})

	if err := service.collectTypeIncremental(context.Background(), "comic"); err != nil {
		t.Fatal(err)
	}

	assertCalled(t, calls, "/index/searchCategory")
	assertCalled(t, calls, "/user/chapter_list_page")
	assertExecArg(t, "comic-new")
	assertExecArg(t, "chapter-new")
	assertExecArg(t, "comic-changed")
	assertExecArg(t, "chapter-changed")
	assertExecArgMissing(t, "增量章节采集开始：type=comic book_id=comic-changed reason=chapter_count_changed source_chapter_count=4 local_chapter_count=2")
}

func TestCollectOneChapterOnlySavesRequestedV220Chapter(t *testing.T) {
	var calls []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls = append(calls, r.URL.String())
		switch r.URL.Path {
		case "/index/login":
			io.WriteString(w, `{"error":"","code":200,"data":{"token":"token-1"}}`)
		case "/user/chapter_list_page":
			if r.Header.Get("authorization") != "token-1" {
				t.Fatalf("missing authorization header: %q", r.Header.Get("authorization"))
			}
			io.WriteString(w, `{"error":"","code":200,"data":{"total":2,"per_page":100,"current_page":1,"last_page":1,"data":[{"_id":{"$oid":"skip"},"type":"comic","book_id":{"$oid":"comic-1"},"title":"Skip","freeFlag":true,"vipFree":false,"sequence":1,"free":true,"score":7.5,"flag":"免费"},{"_id":{"$oid":"target"},"type":"comic","book_id":{"$oid":"comic-1"},"title":"Target","freeFlag":false,"vipFree":true,"sequence":2,"free":false,"score":7.5,"flag":"付费"}],"has_more":false}}`)
		case "/user/chapter":
			writeTestV220ChapterDetail(t, w, r)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	db := newFakeDB(t)
	defer db.Close()
	service := NewService(db, NewClient(server.URL, nil, 0), config.SpiderConfig{
		FetchChapters: true,
	}, config.SourceConfig{
		Username: "user-1",
		Password: "pass-1",
	})

	if err := service.CollectOne(context.Background(), "comic", "comic-1", "target"); err != nil {
		t.Fatal(err)
	}

	assertCalled(t, calls, "/user/chapter_list_page")
	assertExecContains(t, "xjmh_chapter")
	assertExecArg(t, "comic")
	assertExecArg(t, "target")
	assertExecArgMissing(t, "skip")
	assertExecArg(t, int64(3))
}

func TestCollectOneWithoutChapterUsesV220ChapterListPage(t *testing.T) {
	var calls []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls = append(calls, r.URL.String())
		switch r.URL.Path {
		case "/index/login":
			io.WriteString(w, `{"error":"","code":200,"data":{"token":"token-1"}}`)
		case "/user/chapter_list_page":
			if r.Header.Get("authorization") != "token-1" {
				t.Fatalf("missing authorization header: %q", r.Header.Get("authorization"))
			}
			io.WriteString(w, `{"error":"","code":200,"data":{"total":1,"per_page":100,"current_page":1,"last_page":1,"data":[{"_id":{"$oid":"chapter-1"},"type":"novel","book_id":{"$oid":"novel-1"},"title":"Chapter 1","freeFlag":true,"vipFree":false,"sequence":1,"free":true,"score":7.5,"flag":"免费"}],"has_more":false}}`)
		case "/user/chapter":
			writeTestV220ChapterDetail(t, w, r)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	db := newFakeDB(t)
	defer db.Close()
	service := NewService(db, NewClient(server.URL, nil, 0), config.SpiderConfig{
		FetchChapters: true,
	}, config.SourceConfig{
		Username: "user-1",
		Password: "pass-1",
	})

	if err := service.CollectOne(context.Background(), "novel", "novel-1", ""); err != nil {
		t.Fatal(err)
	}

	assertCalled(t, calls, "/user/chapter_list_page")
	assertExecContains(t, "xjmh_chapter")
	assertExecArg(t, "novel")
	assertExecArg(t, "chapter-1")
}

func TestStartDoesNotRequireV220ConfigForJavaComicCollection(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/index/login":
			io.WriteString(w, `{"error":"","code":200,"data":{"token":"token-1"}}`)
		case "/index/searchCategory":
			if r.Header.Get("authorization") != "token-1" {
				t.Fatalf("missing authorization header: %q", r.Header.Get("authorization"))
			}
			io.WriteString(w, `{"total":0,"per_page":12,"current_page":1,"last_page":1,"data":[],"has_more":false}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	db := newFakeDB(t)
	defer db.Close()
	service := NewService(db, NewClient(server.URL, nil, 0), config.SpiderConfig{
		FetchChapters: true,
	}, config.SourceConfig{
		Username: "user-1",
		Password: "pass-1",
	})

	if err := service.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	assertExecContains(t, "app_cj_log")
}

func TestInsertLogPersistsWhenCalled(t *testing.T) {
	db := newFakeDB(t)
	defer db.Close()
	service := NewService(db, NewClient("http://example.test", nil, 0), config.SpiderConfig{})

	if err := service.insertLog(context.Background(), "章节已保存：type=comic book_id=book-1 chapter_id=chapter-1", 1); err != nil {
		t.Fatal(err)
	}
	if err := service.insertLog(context.Background(), "采集服务启动：mode=完整", 1); err != nil {
		t.Fatal(err)
	}
	if err := service.insertLog(context.Background(), "采集服务完成一轮采集：mode=完整", 1); err != nil {
		t.Fatal(err)
	}

	if len(fakeExecs) != 3 {
		t.Fatalf("expected every direct insertLog call to insert, got %#v", fakeExecs)
	}
	if !strings.Contains(fakeExecs[0].query, "INSERT INTO app_cj_log") {
		t.Fatalf("expected first exec to insert app_cj_log, got %q", fakeExecs[0].query)
	}
	if !strings.Contains(fakeExecs[1].query, "INSERT INTO app_cj_log") {
		t.Fatalf("expected second exec to insert app_cj_log, got %q", fakeExecs[1].query)
	}
	if !strings.Contains(fakeExecs[2].query, "INSERT INTO app_cj_log") {
		t.Fatalf("expected third exec to insert app_cj_log, got %q", fakeExecs[2].query)
	}
	assertExecArg(t, "章节已保存：type=comic book_id=book-1 chapter_id=chapter-1")
	assertExecArg(t, "采集服务启动：mode=完整")
	assertExecArg(t, "采集服务完成一轮采集：mode=完整")
}

func TestIncrementalRefetchesTruncatedComicChapterImages(t *testing.T) {
	// 历史截断章节（source_content 分页头仍指向后续页）即便已入库，增量也必须重采补齐图片；
	// 已是整页合并的完整章节则跳过，避免无谓重采。
	var detailCalls int
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/user/chapter_list_page":
			io.WriteString(w, `{"error":"","code":200,"data":{"total":2,"per_page":100,"current_page":1,"last_page":1,"data":[{"_id":{"$oid":"chapter-truncated"},"type":"comic","book_id":{"$oid":"comic-1"},"title":"Truncated","freeFlag":true,"sequence":1},{"_id":{"$oid":"chapter-complete"},"type":"comic","book_id":{"$oid":"comic-1"},"title":"Complete","freeFlag":true,"sequence":2}],"has_more":false}}`)
		case "/user/chapter":
			detailCalls++
			io.WriteString(w, `{"error":"","code":200,"data":{"chapter":{"type":"comic","imageList":{"total":1,"per_page":8,"current_page":1,"last_page":1,"data":[{"image":"https://cdn.example.test/refetched.data","image_url":"refetched.data"}],"has_more":false}}}}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	db := newFakeDB(t)
	defer db.Close()
	fakeChapterContents = map[string]string{
		// 旧的截断数据：last_page=3 / has_more 仍指向后续页。
		"comic|chapter-truncated": `{"total":6,"per_page":2,"current_page":1,"last_page":3,"data":[{"image":"a"},{"image":"b"}],"has_more":true}`,
		// 修复后的完整数据：单页归一化。
		"comic|chapter-complete": `{"total":1,"per_page":1,"current_page":1,"last_page":1,"data":[{"image":"c"}],"has_more":false}`,
	}
	service := NewService(db, NewClient(server.URL, nil, 0), config.SpiderConfig{ChapterPageSize: 100})

	if err := service.collectV220MissingChapters(context.Background(), "comic", "comic-1"); err != nil {
		t.Fatal(err)
	}

	if detailCalls != 1 {
		t.Fatalf("expected only the truncated chapter to be re-fetched, got %d chapter detail calls", detailCalls)
	}
	assertExecArg(t, "chapter-truncated")
	assertExecArgContains(t, "refetched.data")
	assertExecArgMissingInQuery(t, "xjmh_chapter", "chapter-complete")
}

func TestRecollectComicsRefetchesEveryComicBookFully(t *testing.T) {
	// recollect-comics 必须遍历所有漫画书并全量重采章节（含已存章节），用于历史缺图回填。
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/index/login":
			io.WriteString(w, `{"error":"","code":200,"data":{"token":"token-1"}}`)
		case "/user/chapter_list_page":
			body, err := io.ReadAll(r.Body)
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(string(body), "comic-1") {
				io.WriteString(w, `{"error":"","code":200,"data":{"total":1,"per_page":100,"current_page":1,"last_page":1,"data":[{"_id":{"$oid":"chapter-1"},"type":"comic","book_id":{"$oid":"comic-1"},"title":"C1","freeFlag":true,"sequence":1}]}}`)
				return
			}
			io.WriteString(w, `{"error":"","code":200,"data":{"total":1,"per_page":100,"current_page":1,"last_page":1,"data":[{"_id":{"$oid":"chapter-2"},"type":"comic","book_id":{"$oid":"comic-2"},"title":"C2","freeFlag":true,"sequence":1}]}}`)
		case "/user/chapter":
			writeTestV220ChapterDetail(t, w, r)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	db := newFakeDBWithComicIDs(t, []string{"comic-1", "comic-2"})
	defer db.Close()
	service := NewService(db, NewClient(server.URL, nil, 0), config.SpiderConfig{ChapterPageSize: 100}, config.SourceConfig{
		Username: "user-1",
		Password: "pass-1",
	})

	if err := service.RecollectComics(context.Background()); err != nil {
		t.Fatal(err)
	}

	assertExecArg(t, "chapter-1")
	assertExecArg(t, "chapter-2")
}

func TestCollectOneRetriesTransientComicImageDownloadFailure(t *testing.T) {
	// 单张图片瞬时下载失败时应重试，避免源站突发限流导致整页缺图。
	const image1 = "https://cdn.example.test/000001.data"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/user/chapter_list_page":
			io.WriteString(w, `{"error":"","code":200,"data":{"total":1,"per_page":100,"current_page":1,"last_page":1,"data":[{"_id":{"$oid":"chapter-1"},"type":"comic","book_id":{"$oid":"comic-1"},"title":"第1话","freeFlag":true,"sequence":1}]}}`)
		case "/user/chapter":
			io.WriteString(w, `{"error":"","code":200,"data":{"chapter":{"type":"comic","imageList":{"total":1,"per_page":8,"current_page":1,"last_page":1,"data":[{"image":"`+image1+`","image_url":"000001.data"}],"has_more":false}}}}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	db := newFakeDB(t)
	defer db.Close()
	store := &flakyContentStore{
		failuresLeft: map[string]int{image1: 2},
		attempts:     map[string]int{},
		path:         "data/uploads/content/comic/comic-1/chapter-1/000001-a111.data",
	}
	service := NewService(db, NewClient(server.URL, nil, 0), config.SpiderConfig{})
	service.SetContentStore(store)
	service.imageRetryBaseDelay = time.Millisecond

	if err := service.collectV220Chapters(context.Background(), "comic", "comic-1", "chapter-1"); err != nil {
		t.Fatal(err)
	}

	if got := store.attemptsFor(image1); got != 3 {
		t.Fatalf("expected 3 download attempts (2 transient failures + success), got %d", got)
	}
	assertExecArgAtContains(t, "xjmh_chapter", 8, `"image":"data/uploads/content/comic/comic-1/chapter-1/000001-a111.data"`)
	assertExecArgAtContains(t, "xjmh_chapter", 8, `"image_url":"000001-a111.data"`)
}

func TestCollectOneStopsImageDownloadRetriesAfterAttemptLimit(t *testing.T) {
	// 超过重试上限仍失败时保留源站 URL（图片条目不丢失），与单次失败行为一致。
	const image1 = "https://cdn.example.test/000001.data"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/user/chapter_list_page":
			io.WriteString(w, `{"error":"","code":200,"data":{"total":1,"per_page":100,"current_page":1,"last_page":1,"data":[{"_id":{"$oid":"chapter-1"},"type":"comic","book_id":{"$oid":"comic-1"},"title":"第1话","freeFlag":true,"sequence":1}]}}`)
		case "/user/chapter":
			io.WriteString(w, `{"error":"","code":200,"data":{"chapter":{"type":"comic","imageList":{"total":1,"per_page":8,"current_page":1,"last_page":1,"data":[{"image":"`+image1+`","image_url":"000001.data"}],"has_more":false}}}}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	db := newFakeDB(t)
	defer db.Close()
	store := &flakyContentStore{
		failuresLeft: map[string]int{image1: 99},
		attempts:     map[string]int{},
		path:         "unused",
	}
	service := NewService(db, NewClient(server.URL, nil, 0), config.SpiderConfig{})
	service.SetContentStore(store)
	service.imageRetryBaseDelay = time.Millisecond

	if err := service.collectV220Chapters(context.Background(), "comic", "comic-1", "chapter-1"); err != nil {
		t.Fatal(err)
	}

	if got := store.attemptsFor(image1); got != v220ImageDownloadAttempts {
		t.Fatalf("expected attempts capped at %d, got %d", v220ImageDownloadAttempts, got)
	}
	assertExecArgAtContains(t, "xjmh_chapter", 8, image1)
}

func assertCalled(t *testing.T, calls []string, path string) {
	t.Helper()
	for _, call := range calls {
		if strings.HasPrefix(call, path) {
			return
		}
	}
	t.Fatalf("expected call to %s, got %#v", path, calls)
}

func writeTestV220ChapterDetail(t *testing.T, w http.ResponseWriter, r *http.Request) {
	t.Helper()
	body, err := io.ReadAll(r.Body)
	if err != nil {
		t.Fatal(err)
	}
	bodyText := string(body)
	if strings.Contains(bodyText, "novel") {
		io.WriteString(w, `{"error":"","code":200,"data":{"chapter":{"type":"novel","path":"chapter.data","imageList":{"total":0,"per_page":8,"current_page":1,"last_page":0,"data":[],"has_more":false}}}}`)
		return
	}
	io.WriteString(w, `{"error":"","code":200,"data":{"chapter":{"type":"comic","imageList":{"total":1,"per_page":8,"current_page":1,"last_page":1,"data":[{"image":"https://cdn.example.test/chapter.data","image_url":"chapter.data"}],"has_more":false}}}}`)
}

func captureStdout(t *testing.T, fn func()) string {
	t.Helper()
	old := os.Stdout
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	os.Stdout = w
	defer func() {
		os.Stdout = old
	}()

	fn()

	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	out, err := io.ReadAll(r)
	if err != nil {
		t.Fatal(err)
	}
	return string(out)
}

var fakeDriverCounter atomic.Int64
var fakeExecs []fakeExec
var fakeComicIDs []string
var fakeLogCount int64
var fakeBookStates map[string]fakeBookState
var fakeChapterStates map[string]bool
var fakeChapterContents map[string]string

type fakeExec struct {
	query string
	args  []driver.NamedValue
}

type fakeAsyncCoverStore struct {
	path    string
	err     error
	started chan storage.SaveRequest
	release <-chan struct{}
}

func (s *fakeAsyncCoverStore) SaveFromURL(ctx context.Context, req storage.SaveRequest) (string, error) {
	if s.started != nil {
		s.started <- req
	}
	if s.release != nil {
		select {
		case <-s.release:
		case <-ctx.Done():
			return "", ctx.Err()
		}
	}
	return s.path, s.err
}

type fakeContentStore struct {
	mu       sync.Mutex
	paths    map[string]string
	errs     map[string]error
	requests []storage.SaveRequest
}

func (s *fakeContentStore) SaveFromURL(_ context.Context, req storage.SaveRequest) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.requests = append(s.requests, req)
	if err := s.errs[req.SourceURL]; err != nil {
		return "", err
	}
	if path := s.paths[req.SourceURL]; path != "" {
		return path, nil
	}
	return "", fmt.Errorf("missing fake path for %s", req.SourceURL)
}

func (s *fakeContentStore) SavePlaintext(_ context.Context, req storage.SaveRequest, data []byte) (string, error) {
	if len(data) == 0 {
		return "", fmt.Errorf("empty plaintext")
	}
	return fmt.Sprintf("data/uploads/content/novel/%s/%s/content.txt", req.BookID, req.ChapterID), nil
}

func (s *fakeContentStore) assertRequested(t *testing.T, sourceURLs ...string) {
	t.Helper()
	s.mu.Lock()
	defer s.mu.Unlock()
	got := make(map[string]bool, len(s.requests))
	for _, req := range s.requests {
		got[req.SourceURL] = true
	}
	for _, sourceURL := range sourceURLs {
		if !got[sourceURL] {
			t.Fatalf("expected content download for %s, got %#v", sourceURL, s.requests)
		}
	}
}

// flakyContentStore 按 URL 模拟前 N 次下载失败、之后成功，用于验证图片下载重试。
type flakyContentStore struct {
	mu           sync.Mutex
	failuresLeft map[string]int
	attempts     map[string]int
	path         string
}

func (s *flakyContentStore) SaveFromURL(_ context.Context, req storage.SaveRequest) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.attempts[req.SourceURL]++
	if s.failuresLeft[req.SourceURL] > 0 {
		s.failuresLeft[req.SourceURL]--
		return "", errors.New("transient download failure")
	}
	return s.path, nil
}

func (s *flakyContentStore) SavePlaintext(_ context.Context, _ storage.SaveRequest, _ []byte) (string, error) {
	return "", fmt.Errorf("not supported")
}

func (s *flakyContentStore) attemptsFor(sourceURL string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.attempts[sourceURL]
}

type fakeBookState struct {
	chapterCount   int64
	sourceStatus   int64
	exists         bool
	coverURL       string
	sourceCoverURL string
}

func newFakeDB(t *testing.T) *sql.DB {
	return newFakeDBWithComicIDs(t, nil)
}

func newFakeDBWithComicIDs(t *testing.T, comicIDs []string) *sql.DB {
	t.Helper()
	fakeExecs = nil
	fakeComicIDs = comicIDs
	fakeLogCount = 0
	fakeBookStates = nil
	fakeChapterStates = nil
	fakeChapterContents = nil
	return newNamedFakeDB(t)
}

func newFakeDBWithLogCount(t *testing.T, count int64) *sql.DB {
	t.Helper()
	fakeExecs = nil
	fakeComicIDs = nil
	fakeLogCount = count
	fakeBookStates = nil
	fakeChapterStates = nil
	fakeChapterContents = nil
	return newNamedFakeDB(t)
}

func newFakeDBWithBookStates(t *testing.T, states map[string]fakeBookState) *sql.DB {
	t.Helper()
	fakeExecs = nil
	fakeComicIDs = nil
	fakeLogCount = 0
	fakeBookStates = states
	fakeChapterStates = nil
	fakeChapterContents = nil
	return newNamedFakeDB(t)
}

func newNamedFakeDB(t *testing.T) *sql.DB {
	t.Helper()
	name := fmt.Sprintf("fake-spider-%d", fakeDriverCounter.Add(1))
	sql.Register(name, fakeDriver{})
	db, err := sql.Open(name, "")
	if err != nil {
		t.Fatal(err)
	}
	return db
}

func assertExecContains(t *testing.T, needle string) {
	t.Helper()
	for _, exec := range fakeExecs {
		if strings.Contains(exec.query, needle) {
			return
		}
	}
	t.Fatalf("expected SQL containing %q, got %#v", needle, fakeExecs)
}

func assertExecNotContains(t *testing.T, needle string) {
	t.Helper()
	for _, exec := range fakeExecs {
		if strings.Contains(exec.query, needle) {
			t.Fatalf("unexpected SQL containing %q, got %#v", needle, fakeExecs)
		}
	}
}

func assertExecArg(t *testing.T, want any) {
	t.Helper()
	for _, exec := range fakeExecs {
		for _, arg := range exec.args {
			if arg.Value == want {
				return
			}
		}
	}
	t.Fatalf("expected exec arg %#v, got %#v", want, fakeExecs)
}

func assertExecArgAt(t *testing.T, queryNeedle string, ordinal int, want any) {
	t.Helper()
	for _, exec := range fakeExecs {
		if !strings.Contains(exec.query, queryNeedle) {
			continue
		}
		for _, arg := range exec.args {
			if arg.Ordinal == ordinal {
				if arg.Value != want {
					t.Fatalf("expected arg %d to be %#v, got %#v in %#v", ordinal, want, arg.Value, exec.args)
				}
				return
			}
		}
		t.Fatalf("expected arg ordinal %d in %#v", ordinal, exec.args)
	}
	t.Fatalf("expected SQL containing %q, got %#v", queryNeedle, fakeExecs)
}

func assertExecArgAtContains(t *testing.T, queryNeedle string, ordinal int, needle string) {
	t.Helper()
	for _, exec := range fakeExecs {
		if !strings.Contains(exec.query, queryNeedle) {
			continue
		}
		for _, arg := range exec.args {
			if arg.Ordinal == ordinal {
				text, ok := arg.Value.(string)
				if !ok || !strings.Contains(text, needle) {
					t.Fatalf("expected arg %d to contain %q, got %#v in %#v", ordinal, needle, arg.Value, exec.args)
				}
				return
			}
		}
		t.Fatalf("expected arg ordinal %d in %#v", ordinal, exec.args)
	}
	t.Fatalf("expected SQL containing %q, got %#v", queryNeedle, fakeExecs)
}

func assertExecArgContains(t *testing.T, needle string) {
	t.Helper()
	for _, exec := range fakeExecs {
		for _, arg := range exec.args {
			if text, ok := arg.Value.(string); ok && strings.Contains(text, needle) {
				return
			}
		}
	}
	t.Fatalf("expected exec arg containing %q, got %#v", needle, fakeExecs)
}

func assertExecArgMissing(t *testing.T, want any) {
	t.Helper()
	for _, exec := range fakeExecs {
		for _, arg := range exec.args {
			if arg.Value == want {
				t.Fatalf("unexpected exec arg %#v in %#v", want, fakeExecs)
			}
		}
	}
}

func assertExecArgMissingInQuery(t *testing.T, queryNeedle string, want any) {
	t.Helper()
	for _, exec := range fakeExecs {
		if !strings.Contains(exec.query, queryNeedle) {
			continue
		}
		for _, arg := range exec.args {
			if arg.Value == want {
				t.Fatalf("unexpected exec arg %#v in SQL containing %q: %#v", want, queryNeedle, exec)
			}
		}
	}
}

type fakeDriver struct{}

func (fakeDriver) Open(string) (driver.Conn, error) { return fakeConn{}, nil }

type fakeConn struct{}

func (fakeConn) Prepare(string) (driver.Stmt, error) { return nil, nil }
func (fakeConn) Close() error                        { return nil }
func (fakeConn) Begin() (driver.Tx, error)           { return nil, nil }

func (fakeConn) ExecContext(_ context.Context, query string, args []driver.NamedValue) (driver.Result, error) {
	fakeExecs = append(fakeExecs, fakeExec{query: query, args: args})
	return driver.RowsAffected(1), nil
}

func (fakeConn) QueryContext(_ context.Context, query string, args []driver.NamedValue) (driver.Rows, error) {
	if strings.Contains(query, "app_cj_log") && strings.Contains(query, "COUNT(*)") {
		return &fakeRows{columns: []string{"count"}, rows: [][]driver.Value{{fakeLogCount}}}, nil
	}
	if strings.Contains(query, "SELECT chapter_count, source_status FROM xjmh_book") {
		if len(args) < 2 {
			return &fakeRows{columns: []string{"chapter_count", "source_status"}}, nil
		}
		key := fmt.Sprintf("%v|%v", args[0].Value, args[1].Value)
		state, ok := fakeBookStates[key]
		if !ok || !state.exists {
			return &fakeRows{columns: []string{"chapter_count", "source_status"}}, nil
		}
		return &fakeRows{
			columns: []string{"chapter_count", "source_status"},
			rows:    [][]driver.Value{{state.chapterCount, state.sourceStatus}},
		}, nil
	}
	if strings.Contains(query, "SELECT cover_url, source_cover_url FROM xjmh_book") {
		columns := []string{"cover_url", "source_cover_url"}
		if len(args) < 2 {
			return &fakeRows{columns: columns}, nil
		}
		state, ok := fakeBookStates[fmt.Sprintf("%v|%v", args[0].Value, args[1].Value)]
		if !ok || !state.exists {
			return &fakeRows{columns: columns}, nil
		}
		return &fakeRows{columns: columns, rows: [][]driver.Value{{state.coverURL, state.sourceCoverURL}}}, nil
	}
	if strings.Contains(query, "SELECT source_content FROM xjmh_chapter") {
		if len(args) < 2 {
			return &fakeRows{columns: []string{"source_content"}}, nil
		}
		key := fmt.Sprintf("%v|%v", args[0].Value, args[1].Value)
		content, ok := fakeChapterContents[key]
		if !ok {
			// 无记录 → 返回空结果集，触发 sql.ErrNoRows（章节不存在）。
			return &fakeRows{columns: []string{"source_content"}}, nil
		}
		return &fakeRows{columns: []string{"source_content"}, rows: [][]driver.Value{{content}}}, nil
	}
	if strings.Contains(query, "SELECT COUNT(*) FROM xjmh_chapter") {
		if len(args) < 2 {
			return &fakeRows{columns: []string{"count"}, rows: [][]driver.Value{{int64(0)}}}, nil
		}
		key := fmt.Sprintf("%v|%v", args[0].Value, args[1].Value)
		count := int64(0)
		if fakeChapterStates[key] {
			count = 1
		}
		return &fakeRows{columns: []string{"count"}, rows: [][]driver.Value{{count}}}, nil
	}
	if strings.Contains(query, "FROM xjmh_book") {
		rows := make([][]driver.Value, 0, len(fakeComicIDs))
		for _, id := range fakeComicIDs {
			rows = append(rows, []driver.Value{id})
		}
		return &fakeRows{columns: []string{"id"}, rows: rows}, nil
	}
	return &fakeRows{}, nil
}

type fakeRows struct {
	columns []string
	rows    [][]driver.Value
	idx     int
}

func (r *fakeRows) Columns() []string {
	if len(r.columns) == 0 {
		return []string{"id"}
	}
	return r.columns
}
func (*fakeRows) Close() error { return nil }
func (r *fakeRows) Next(dest []driver.Value) error {
	if r.idx >= len(r.rows) {
		return io.EOF
	}
	copy(dest, r.rows[r.idx])
	r.idx++
	return nil
}
