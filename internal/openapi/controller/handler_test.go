package controller

import (
	"bytes"
	"context"
	"database/sql"
	"database/sql/driver"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"maccms_spider/internal/openapi/model"
	"maccms_spider/internal/openapi/repository"
)

func TestCategoriesReturnsLocalCategories(t *testing.T) {
	db := openTestDB(t, func(query string, args []driver.NamedValue) (driver.Rows, error) {
		if !strings.Contains(query, "FROM xjmh_category") {
			t.Fatalf("unexpected query: %s", query)
		}
		if len(args) != 1 || args[0].Value != "comic" {
			t.Fatalf("unexpected category args: %#v", args)
		}
		return &openRows{
			columns: []string{"id", "type", "category_name", "sort", "status", "count", "pic_url", "is_reco"},
			rows: [][]driver.Value{{
				"cat-1", "comic", "热血", int64(1), int64(1), int64(12), "cover.jpg", int64(0),
			}},
		}, nil
	})

	req := httptest.NewRequest(http.MethodGet, "/api/categories?type=comic", nil)
	rec := httptest.NewRecorder()

	NewHandler(repository.New(db, model.Config{StorageRoot: t.TempDir(), PageSize: 20, MaxPageSize: 200})).ServeHTTP(rec, req)

	if rec.Code != http.StatusNotFound {
		t.Fatalf("expected 404, got %d: %s", rec.Code, rec.Body.String())
	}
}

func TestBookSearchReturnsPaginatedBooks(t *testing.T) {
	db := openTestDB(t, func(query string, args []driver.NamedValue) (driver.Rows, error) {
		if !strings.Contains(query, "FROM xjmh_book") {
			t.Fatalf("unexpected query: %s", query)
		}
		if !hasArg(args, "comic") || !hasArg(args, "cat-1") || !hasArg(args, "%英雄%") {
			t.Fatalf("expected type, category and title search args, got %#v", args)
		}
		if strings.Contains(query, "COUNT(*)") {
			return &openRows{columns: []string{"total"}, rows: [][]driver.Value{{int64(1)}}}, nil
		}
		return &openRows{
			columns: []string{"id", "type", "title", "chapter_count", "read_count", "score", "vip_free", "source_status", "category_id", "category_ids", "cover_url", "source_cover_url", "update_time"},
			rows: [][]driver.Value{{
				"book-1", "comic", "英雄", int64(9), "1万", "8.5", true, int64(0), "cat-1", `["cat-1"]`, "data/uploads/covers/book/book-1/cover.jpg", "cover.jpg", time.Date(2026, 5, 21, 1, 2, 3, 0, time.UTC),
			}},
		}, nil
	})
	body := `{"type":"comic","page":1,"search":{"category_id":"cat-1","search":"英雄","sort":"update"}}`
	req := httptest.NewRequest(http.MethodPost, "/api/books/search", strings.NewReader(body))
	rec := httptest.NewRecorder()

	NewHandler(repository.New(db, model.Config{StorageRoot: t.TempDir(), PageSize: 20, MaxPageSize: 200})).ServeHTTP(rec, req)

	if rec.Code != http.StatusNotFound {
		t.Fatalf("expected 404, got %d: %s", rec.Code, rec.Body.String())
	}
}

func TestChapterSearchInfersTypeFromBook(t *testing.T) {
	db := openTestDB(t, func(query string, args []driver.NamedValue) (driver.Rows, error) {
		switch {
		case strings.Contains(query, "FROM xjmh_book"):
			if !hasArg(args, "book-1") {
				t.Fatalf("expected book id arg, got %#v", args)
			}
			return &openRows{columns: []string{"type"}, rows: [][]driver.Value{{"comic"}}}, nil
		case strings.Contains(query, "FROM xjmh_chapter") && strings.Contains(query, "COUNT(*)"):
			return &openRows{columns: []string{"total"}, rows: [][]driver.Value{{int64(1)}}}, nil
		case strings.Contains(query, "FROM xjmh_chapter"):
			if !hasArg(args, "comic") || !hasArg(args, "book-1") {
				t.Fatalf("expected inferred type and book id args, got %#v", args)
			}
			return &openRows{
				columns: []string{"id", "type", "book_id", "chapter_name", "sequence", "sort", "cover_url", "source_cover_url", "content", "source_content", "free_flag", "vip_free", "free", "need_gold", "score", "flag", "fill", "golds"},
				rows: [][]driver.Value{{
					"chapter-1", "comic", "book-1", "第1话", int64(1), int64(1), "cover.jpg", "source-cover.jpg", "content.json", "source-content", true, false, true, int64(1), "7.5", "免费", "outline", int64(0),
				}},
			}, nil
		default:
			t.Fatalf("unexpected query: %s", query)
		}
		return &openRows{}, nil
	})
	req := httptest.NewRequest(http.MethodPost, "/api/chapters/search", strings.NewReader(`{"book_id":"book-1","page":1,"pageSize":100}`))
	rec := httptest.NewRecorder()

	NewHandler(repository.New(db, model.Config{StorageRoot: t.TempDir(), PageSize: 20, MaxPageSize: 200})).ServeHTTP(rec, req)

	if rec.Code != http.StatusNotFound {
		t.Fatalf("expected 404, got %d: %s", rec.Code, rec.Body.String())
	}
}

func TestChapterSearchRejectsAmbiguousBookID(t *testing.T) {
	db := openTestDB(t, func(query string, args []driver.NamedValue) (driver.Rows, error) {
		if !strings.Contains(query, "FROM xjmh_book") {
			t.Fatalf("unexpected query: %s", query)
		}
		return &openRows{columns: []string{"type"}, rows: [][]driver.Value{{"comic"}, {"novel"}}}, nil
	})
	req := httptest.NewRequest(http.MethodPost, "/api/chapters/search", strings.NewReader(`{"book_id":"book-1"}`))
	rec := httptest.NewRecorder()

	NewHandler(repository.New(db, model.Config{StorageRoot: t.TempDir(), PageSize: 20, MaxPageSize: 200})).ServeHTTP(rec, req)

	if rec.Code != http.StatusNotFound {
		t.Fatalf("expected 404, got %d: %s", rec.Code, rec.Body.String())
	}
}

func TestFilesRejectPathTraversal(t *testing.T) {
	root := t.TempDir()
	outside := filepath.Join(root, "..", "secret.txt")
	if err := os.WriteFile(outside, []byte("secret"), 0644); err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodGet, "/files/../secret.txt", nil)
	rec := httptest.NewRecorder()

	NewHandler(repository.New(nil, model.Config{StorageRoot: root, PageSize: 20, MaxPageSize: 200})).ServeHTTP(rec, req)

	if rec.Code != http.StatusNotFound {
		t.Fatalf("expected 404, got %d: %s", rec.Code, rec.Body.String())
	}
}

func TestFilesServesCoverUnderDataUploadsPath(t *testing.T) {
	root := filepath.Join(t.TempDir(), "data", "uploads")
	rel := filepath.Join("covers", "book", "book-1", "cover.jpg")
	full := filepath.Join(root, rel)
	if err := os.MkdirAll(filepath.Dir(full), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(full, []byte("jpeg-bytes"), 0644); err != nil {
		t.Fatal(err)
	}

	handler := NewHandler(repository.New(nil, model.Config{
		StorageRoot:  root,
		PublicPrefix: "http://127.0.0.1:8081",
		PageSize:     20,
		MaxPageSize:  200,
	}))

	for _, path := range []string{
		"/data/uploads/covers/book/book-1/cover.jpg",
		"/files/data/uploads/covers/book/book-1/cover.jpg",
	} {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("path %s: expected 200, got %d", path, rec.Code)
		}
		if got := rec.Body.String(); got != "jpeg-bytes" {
			t.Fatalf("path %s: unexpected body %q", path, got)
		}
	}
}

func TestDocHTMLReturnsOpenAPIDocument(t *testing.T) {
	req := httptest.NewRequest(http.MethodGet, "/doc.html", nil)
	rec := httptest.NewRecorder()

	NewHandler(repository.New(nil, model.Config{StorageRoot: t.TempDir(), PageSize: 20, MaxPageSize: 200})).ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	contentType := rec.Header().Get("content-type")
	if !strings.Contains(contentType, "text/html") {
		t.Fatalf("expected html content type, got %q", contentType)
	}
	body := rec.Body.String()
	for _, want := range []string{
		"/api/provide/manga",
		"/api/provide/art",
		"ac=list",
		"请求参数",
		"type_id",
		"total",
		"class",
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("expected doc to contain %q, got %s", want, body)
		}
	}
}

func TestProvideArtReturnsNotFoundWhenHidden(t *testing.T) {
	req := httptest.NewRequest(http.MethodGet, "/api/provide/art/?ac=list&pg=1", nil)
	rec := httptest.NewRecorder()

	NewHandler(repository.New(nil, model.Config{
		StorageRoot:      t.TempDir(),
		PageSize:         20,
		MaxPageSize:      200,
		ExposeProvideArt: false,
	})).ServeHTTP(rec, req)

	if rec.Code != http.StatusNotFound {
		t.Fatalf("expected 404, got %d: %s", rec.Code, rec.Body.String())
	}
}

func TestProvideArtListReturnsMacCMSShape(t *testing.T) {
	db := openTestDB(t, func(query string, args []driver.NamedValue) (driver.Rows, error) {
		switch {
		case strings.Contains(query, "FROM xjmh_book") && strings.Contains(query, "COUNT(*)"):
			return &openRows{columns: []string{"total"}, rows: [][]driver.Value{{int64(1)}}}, nil
		case strings.Contains(query, "FROM xjmh_book"):
			return &openRows{
				columns: []string{"id", "type", "title", "chapter_count", "read_count", "score", "vip_free", "source_status", "category_id", "category_ids", "cover_url", "source_cover_url", "update_time"},
				rows: [][]driver.Value{{
					"novel-1", "novel", "测试小说", int64(3), "1万", "9.0", true, int64(1), "cat-n1", `["cat-n1"]`, "data/uploads/covers/book/novel-1/cover.jpg", "cover.jpg", time.Date(2026, 5, 21, 1, 2, 3, 0, time.UTC),
				}},
			}, nil
		case strings.Contains(query, "FROM xjmh_category"):
			return &openRows{
				columns: []string{"id", "type", "category_name", "sort", "status", "count", "pic_url", "is_reco"},
				rows:    [][]driver.Value{{"cat-n1", "novel", "玄幻", int64(1), int64(1), int64(5), "cover.jpg", int64(0)}},
			}, nil
		default:
			t.Fatalf("unexpected query: %s", query)
		}
		return &openRows{}, nil
	})
	req := httptest.NewRequest(http.MethodGet, "/api/provide/art/?ac=list&pg=1", nil)
	rec := httptest.NewRecorder()

	NewHandler(repository.New(db, model.Config{
		StorageRoot:      t.TempDir(),
		PageSize:         20,
		MaxPageSize:      200,
		ExposeProvideArt: true,
	})).ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	resp := rec.Body.String()
	for _, want := range []string{`"code":1`, `"art_id":"novel-1"`, `"art_name":"测试小说"`, `"art_remarks":"共3章`, `"class"`} {
		if !strings.Contains(resp, want) {
			t.Fatalf("expected response to contain %q, got %s", want, resp)
		}
	}
}

func TestProvideArtDetailJoinsChapterBodies(t *testing.T) {
	root := t.TempDir()
	contentRel := "data/uploads/content/novel/novel-1/chapter-1/content.data"
	contentPath := filepath.Join(root, filepath.FromSlash(contentRel))
	if err := os.MkdirAll(filepath.Dir(contentPath), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(contentPath, []byte("44CA44CA5Lit5paH5rWL6K+V"), 0644); err != nil {
		t.Fatal(err)
	}

	db := openTestDB(t, func(query string, args []driver.NamedValue) (driver.Rows, error) {
		switch {
		case strings.Contains(query, "FROM xjmh_book") && strings.Contains(query, "COUNT(*)"):
			return &openRows{columns: []string{"total"}, rows: [][]driver.Value{{int64(1)}}}, nil
		case strings.Contains(query, "FROM xjmh_book"):
			return &openRows{
				columns: []string{"id", "type", "title", "chapter_count", "read_count", "score", "vip_free", "source_status", "category_id", "category_ids", "cover_url", "source_cover_url", "update_time"},
				rows: [][]driver.Value{{
					"novel-1", "novel", "测试小说", int64(1), "", "9.0", true, int64(1), "cat-n1", `["cat-n1"]`, "cover.jpg", "cover.jpg", time.Date(2026, 5, 21, 1, 2, 3, 0, time.UTC),
				}},
			}, nil
		case strings.Contains(query, "FROM xjmh_category"):
			return &openRows{
				columns: []string{"id", "type", "category_name", "sort", "status", "count", "pic_url", "is_reco"},
				rows:    [][]driver.Value{{"cat-n1", "novel", "玄幻", int64(1), int64(1), int64(5), "cover.jpg", int64(0)}},
			}, nil
		case strings.Contains(query, "FROM xjmh_chapter"):
			return &openRows{
				columns: []string{"id", "type", "book_id", "chapter_name", "sequence", "sort", "cover_url", "source_cover_url", "content", "source_content", "free_flag", "vip_free", "free", "need_gold", "score", "flag", "fill", "golds"},
				rows: [][]driver.Value{{
					"ch-1", "novel", "novel-1", "第一章", int64(1), int64(1), "", "", contentRel, "", true, true, true, int64(0), "", "", "", int64(0),
				}},
			}, nil
		default:
			t.Fatalf("unexpected query: %s", query)
		}
		return &openRows{}, nil
	})
	req := httptest.NewRequest(http.MethodGet, "/api/provide/art/?ac=detail&pg=1", nil)
	rec := httptest.NewRecorder()

	NewHandler(repository.New(db, model.Config{
		StorageRoot:      root,
		PageSize:         20,
		MaxPageSize:      200,
		ExposeProvideArt: true,
	})).ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	resp := rec.Body.String()
	for _, want := range []string{`"art_title":"第一章"`, `"art_content":"中文测试"`} {
		if !strings.Contains(resp, want) {
			t.Fatalf("expected response to contain %q, got %s", want, resp)
		}
	}
	if strings.Contains(resp, `"class"`) {
		t.Fatalf("detail response should omit class, got %s", resp)
	}
}

func TestProvideArtDetailKeepsOtherChaptersWhenOneFails(t *testing.T) {
	root := t.TempDir()
	contentRel := "data/uploads/content/novel/novel-1/chapter-1/content.txt"
	contentPath := filepath.Join(root, filepath.FromSlash(contentRel))
	if err := os.MkdirAll(filepath.Dir(contentPath), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(contentPath, []byte("第一章正文"), 0644); err != nil {
		t.Fatal(err)
	}
	var remoteHits int
	remote := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		remoteHits++
		_, _ = w.Write([]byte("remote body"))
	}))
	defer remote.Close()

	db := openTestDB(t, func(query string, args []driver.NamedValue) (driver.Rows, error) {
		switch {
		case strings.Contains(query, "FROM xjmh_book") && strings.Contains(query, "COUNT(*)"):
			return &openRows{columns: []string{"total"}, rows: [][]driver.Value{{int64(1)}}}, nil
		case strings.Contains(query, "FROM xjmh_book"):
			return &openRows{
				columns: []string{"id", "type", "title", "chapter_count", "read_count", "score", "vip_free", "source_status", "category_id", "category_ids", "cover_url", "source_cover_url", "update_time"},
				rows: [][]driver.Value{{
					"novel-1", "novel", "测试小说", int64(3), "1万", "9.0", true, int64(1), "cat-n1", `["cat-n1"]`, "cover.jpg", "cover.jpg", time.Date(2026, 5, 21, 1, 2, 3, 0, time.UTC),
				}},
			}, nil
		case strings.Contains(query, "FROM xjmh_category"):
			return &openRows{
				columns: []string{"id", "type", "category_name", "sort", "status", "count", "pic_url", "is_reco"},
				rows:    [][]driver.Value{{"cat-n1", "novel", "玄幻", int64(1), int64(1), int64(5), "cover.jpg", int64(0)}},
			}, nil
		case strings.Contains(query, "FROM xjmh_chapter"):
			cols := []string{"id", "type", "book_id", "chapter_name", "sequence", "sort", "cover_url", "source_cover_url", "content", "source_content", "free_flag", "vip_free", "free", "need_gold", "score", "flag", "fill", "golds"}
			return &openRows{
				columns: cols,
				rows: [][]driver.Value{
					{"ch-1", "novel", "novel-1", "第一章", int64(1), int64(1), "", "", contentRel, "", true, true, true, int64(0), "", "", "", int64(0)},
					// 未下载：只有源站地址，不应在请求中远程拉取。
					{"ch-2", "novel", "novel-1", "第二章", int64(2), int64(2), "", "", "", remote.URL + "/ch-2.data", true, true, true, int64(0), "", "", "", int64(0)},
					// 已落盘路径但文件丢失：不能把路径当正文输出。
					{"ch-3", "novel", "novel-1", "第三章", int64(3), int64(3), "", "", "data/uploads/content/novel/novel-1/ch-3/content.txt", "", true, true, true, int64(0), "", "", "", int64(0)},
				},
			}, nil
		default:
			t.Fatalf("unexpected query: %s", query)
		}
		return &openRows{}, nil
	})
	var logs bytes.Buffer
	req := httptest.NewRequest(http.MethodGet, "/api/provide/art/?ac=detail&pg=1", nil)
	rec := httptest.NewRecorder()

	NewHandlerWithLogger(repository.New(db, model.Config{
		StorageRoot:      root,
		PageSize:         20,
		MaxPageSize:      200,
		ExposeProvideArt: true,
	}), &logs).ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	resp := rec.Body.String()
	for _, want := range []string{`"art_title":"第一章$$$第二章$$$第三章"`, `"art_content":"第一章正文$$$$$$"`, `"art_remarks":"共3章"`} {
		if !strings.Contains(resp, want) {
			t.Fatalf("expected response to contain %q, got %s", want, resp)
		}
	}
	if strings.Contains(resp, `"art_blurb"`) {
		t.Fatalf("art_blurb should be omitted so MacCMS derives it from content, got %s", resp)
	}
	if remoteHits != 0 {
		t.Fatalf("detail request must not fetch remote chapter content, got %d hits", remoteHits)
	}
	got := logs.String()
	for _, want := range []string{"art_id=novel-1", "ch-2", "chapter content not downloaded", "ch-3", "chapter content file missing"} {
		if !strings.Contains(got, want) {
			t.Fatalf("expected log to contain %q, got %q", want, got)
		}
	}
}

func TestProvideFiltersIDsInSQLBeforePaging(t *testing.T) {
	for _, path := range []string{"/api/provide/manga/?ac=detail&ids=book-9,book-7", "/api/provide/art/?ac=detail&ids=book-9,book-7"} {
		t.Run(path, func(t *testing.T) {
			typ := "comic"
			if strings.Contains(path, "/art/") {
				typ = "novel"
			}
			var sawIDFilter bool
			db := openTestDB(t, func(query string, args []driver.NamedValue) (driver.Rows, error) {
				switch {
				case strings.Contains(query, "FROM xjmh_book"):
					if strings.Contains(query, "id IN (?,?)") && hasArg(args, "book-9") && hasArg(args, "book-7") {
						sawIDFilter = true
					}
					if strings.Contains(query, "COUNT(*)") {
						return &openRows{columns: []string{"total"}, rows: [][]driver.Value{{int64(1)}}}, nil
					}
					return &openRows{
						columns: []string{"id", "type", "title", "chapter_count", "read_count", "score", "vip_free", "source_status", "category_id", "category_ids", "cover_url", "source_cover_url", "update_time"},
						rows: [][]driver.Value{{
							"book-9", typ, "第九本", int64(0), "", "", true, int64(0), "cat-1", `["cat-1"]`, "cover.jpg", "cover.jpg", time.Date(2026, 5, 21, 1, 2, 3, 0, time.UTC),
						}},
					}, nil
				case strings.Contains(query, "FROM xjmh_category"):
					return &openRows{
						columns: []string{"id", "type", "category_name", "sort", "status", "count", "pic_url", "is_reco"},
						rows:    [][]driver.Value{{"cat-1", typ, "热血", int64(1), int64(1), int64(12), "cover.jpg", int64(0)}},
					}, nil
				case strings.Contains(query, "FROM xjmh_chapter") && strings.Contains(query, "COUNT(*)"):
					return &openRows{columns: []string{"total"}, rows: [][]driver.Value{{int64(0)}}}, nil
				case strings.Contains(query, "FROM xjmh_chapter"):
					return &openRows{columns: []string{"id", "type", "book_id", "chapter_name", "sequence", "sort", "cover_url", "source_cover_url", "content", "source_content", "free_flag", "vip_free", "free", "need_gold", "score", "flag", "fill", "golds"}}, nil
				default:
					t.Fatalf("unexpected query: %s", query)
				}
				return &openRows{}, nil
			})
			req := httptest.NewRequest(http.MethodGet, path, nil)
			rec := httptest.NewRecorder()

			NewHandler(repository.New(db, model.Config{StorageRoot: t.TempDir(), PageSize: 20, MaxPageSize: 200, ExposeProvideArt: true})).ServeHTTP(rec, req)

			if rec.Code != http.StatusOK {
				t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
			}
			if !sawIDFilter {
				t.Fatal("expected ids to be filtered in SQL")
			}
			if !strings.Contains(rec.Body.String(), `"total":1`) || !strings.Contains(rec.Body.String(), "book-9") {
				t.Fatalf("expected book-9 in response, got %s", rec.Body.String())
			}
		})
	}
}

func TestProvideMangaListUsesPublicPrefixForMangaPic(t *testing.T) {
	db := openTestDB(t, func(query string, args []driver.NamedValue) (driver.Rows, error) {
		switch {
		case strings.Contains(query, "FROM xjmh_book") && strings.Contains(query, "COUNT(*)"):
			return &openRows{columns: []string{"total"}, rows: [][]driver.Value{{int64(1)}}}, nil
		case strings.Contains(query, "FROM xjmh_book"):
			return &openRows{
				columns: []string{"id", "type", "title", "chapter_count", "read_count", "score", "vip_free", "source_status", "category_id", "category_ids", "cover_url", "source_cover_url", "update_time"},
				rows: [][]driver.Value{{
					"book-1", "comic", "英雄", int64(9), "1万", "8.5", true, int64(0), "cat-1", `["cat-1"]`, "data/uploads/covers/book/book-1/cover.jpg", "cover.jpg", time.Date(2026, 5, 21, 1, 2, 3, 0, time.UTC),
				}},
			}, nil
		case strings.Contains(query, "FROM xjmh_category"):
			return &openRows{
				columns: []string{"id", "type", "category_name", "sort", "status", "count", "pic_url", "is_reco"},
				rows:    [][]driver.Value{{"cat-1", "comic", "热血", int64(1), int64(1), int64(12), "cover.jpg", int64(0)}},
			}, nil
		default:
			t.Fatalf("unexpected query: %s", query)
		}
		return &openRows{}, nil
	})
	req := httptest.NewRequest(http.MethodGet, "/api/provide/manga/?ac=list&pg=1", nil)
	rec := httptest.NewRecorder()

	NewHandler(repository.New(db, model.Config{
		StorageRoot:  t.TempDir(),
		PublicPrefix: "http://127.0.0.1:8081",
		PageSize:     20,
		MaxPageSize:  200,
	})).ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	resp := rec.Body.String()
	if !strings.Contains(resp, `"manga_pic":"http://127.0.0.1:8081/data/uploads/covers/book/book-1/cover.jpg"`) {
		t.Fatalf("expected response to contain full manga_pic url, got %s", resp)
	}
}

func TestProvideMangaListReturnsMacCMSShape(t *testing.T) {
	db := openTestDB(t, func(query string, args []driver.NamedValue) (driver.Rows, error) {
		switch {
		case strings.Contains(query, "FROM xjmh_book") && strings.Contains(query, "COUNT(*)"):
			return &openRows{columns: []string{"total"}, rows: [][]driver.Value{{int64(1)}}}, nil
		case strings.Contains(query, "FROM xjmh_book"):
			return &openRows{
				columns: []string{"id", "type", "title", "chapter_count", "read_count", "score", "vip_free", "source_status", "category_id", "category_ids", "cover_url", "source_cover_url", "update_time"},
				rows: [][]driver.Value{{
					"book-1", "comic", "英雄", int64(9), "1万", "8.5", true, int64(0), "cat-1", `["cat-1"]`, "data/uploads/covers/book/book-1/cover.jpg", "cover.jpg", time.Date(2026, 5, 21, 1, 2, 3, 0, time.UTC),
				}},
			}, nil
		case strings.Contains(query, "FROM xjmh_category"):
			return &openRows{
				columns: []string{"id", "type", "category_name", "sort", "status", "count", "pic_url", "is_reco"},
				rows:    [][]driver.Value{{"cat-1", "comic", "热血", int64(1), int64(1), int64(12), "cover.jpg", int64(0)}},
			}, nil
		default:
			t.Fatalf("unexpected query: %s", query)
		}
		return &openRows{}, nil
	})
	req := httptest.NewRequest(http.MethodGet, "/api/provide/manga/?ac=list&pg=1", nil)
	rec := httptest.NewRecorder()

	NewHandler(repository.New(db, model.Config{StorageRoot: t.TempDir(), PageSize: 20, MaxPageSize: 200})).ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	resp := rec.Body.String()
	for _, want := range []string{`"code":1`, `"manga_id":"book-1"`, `"manga_name":"英雄"`, `"manga_remarks":"共9话"`, `"class"`} {
		if !strings.Contains(resp, want) {
			t.Fatalf("expected response to contain %q, got %s", want, resp)
		}
	}
}

func TestProvideMangaSupportsWdAndHFilters(t *testing.T) {
	db := openTestDB(t, func(query string, args []driver.NamedValue) (driver.Rows, error) {
		if strings.Contains(query, "FROM xjmh_category") {
			return &openRows{
				columns: []string{"id", "type", "category_name", "sort", "status", "count", "pic_url", "is_reco"},
				rows:    [][]driver.Value{{"cat-1", "comic", "热血", int64(1), int64(1), int64(12), "cover.jpg", int64(0)}},
			}, nil
		}
		if !strings.Contains(query, "FROM xjmh_book") {
			t.Fatalf("unexpected query: %s", query)
		}
		if !hasArg(args, "%英雄%") || !hasArgText(args, "24") {
			t.Fatalf("expected wd and h args, got %#v", args)
		}
		if strings.Contains(query, "COUNT(*)") {
			return &openRows{columns: []string{"total"}, rows: [][]driver.Value{{int64(1)}}}, nil
		}
		return &openRows{
			columns: []string{"id", "type", "title", "chapter_count", "read_count", "score", "vip_free", "source_status", "category_id", "category_ids", "cover_url", "source_cover_url", "update_time"},
			rows: [][]driver.Value{{
				"book-1", "comic", "英雄", int64(9), "1万", "8.5", true, int64(0), "cat-1", `["cat-1"]`, "cover.jpg", "cover.jpg", time.Date(2026, 5, 21, 1, 2, 3, 0, time.UTC),
			}},
		}, nil
	})
	req := httptest.NewRequest(http.MethodGet, "/api/provide/manga/?ac=list&pg=1&wd=英雄&h=24", nil)
	rec := httptest.NewRecorder()

	NewHandler(repository.New(db, model.Config{StorageRoot: t.TempDir(), PageSize: 20, MaxPageSize: 200})).ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
}

func TestHandlerLogsRequestStatus(t *testing.T) {
	var logs bytes.Buffer
	req := httptest.NewRequest(http.MethodGet, "/missing", nil)
	req.RemoteAddr = "127.0.0.1:12345"
	rec := httptest.NewRecorder()

	NewHandlerWithLogger(repository.New(nil, model.Config{StorageRoot: t.TempDir(), PageSize: 20, MaxPageSize: 200}), &logs).ServeHTTP(rec, req)

	if rec.Code != http.StatusNotFound {
		t.Fatalf("expected 404, got %d", rec.Code)
	}
	got := logs.String()
	for _, want := range []string{"[OpenAPI]", "method=GET", "path=/missing", "status=404", "remote=127.0.0.1:12345"} {
		if !strings.Contains(got, want) {
			t.Fatalf("expected log to contain %q, got %q", want, got)
		}
	}
}

func hasArg(args []driver.NamedValue, want any) bool {
	for _, arg := range args {
		if arg.Value == want {
			return true
		}
	}
	return false
}

func hasArgText(args []driver.NamedValue, want string) bool {
	for _, arg := range args {
		if fmt.Sprint(arg.Value) == want {
			return true
		}
	}
	return false
}

func openTestDB(t *testing.T, query func(string, []driver.NamedValue) (driver.Rows, error)) *sql.DB {
	t.Helper()
	openDriverOnce.Do(func() {
		sql.Register("openapi-controller-test", openDriver{})
	})
	dsn := t.Name()
	openMu.Lock()
	openQueries[dsn] = query
	openMu.Unlock()
	t.Cleanup(func() {
		openMu.Lock()
		delete(openQueries, dsn)
		openMu.Unlock()
	})
	db, err := sql.Open("openapi-controller-test", dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

var (
	openDriverOnce sync.Once
	openMu         sync.Mutex
	openQueries    = map[string]func(string, []driver.NamedValue) (driver.Rows, error){}
)

type openDriver struct{}

func (openDriver) Open(name string) (driver.Conn, error) {
	return openConn{dsn: name}, nil
}

type openConn struct {
	dsn string
}

func (openConn) Prepare(string) (driver.Stmt, error) { return nil, nil }
func (openConn) Close() error                        { return nil }
func (openConn) Begin() (driver.Tx, error)           { return nil, nil }

func (c openConn) QueryContext(_ context.Context, query string, args []driver.NamedValue) (driver.Rows, error) {
	openMu.Lock()
	fn := openQueries[c.dsn]
	openMu.Unlock()
	if fn == nil {
		return &openRows{}, nil
	}
	return fn(query, args)
}

type openRows struct {
	columns []string
	rows    [][]driver.Value
	idx     int
}

func (r *openRows) Columns() []string { return r.columns }
func (*openRows) Close() error        { return nil }
func (r *openRows) Next(dest []driver.Value) error {
	if r.idx >= len(r.rows) {
		return io.EOF
	}
	copy(dest, r.rows[r.idx])
	r.idx++
	return nil
}
