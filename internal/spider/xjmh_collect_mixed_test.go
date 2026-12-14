package spider

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"

	"maccms_spider/internal/config"
)

func TestCollectV220BooksMixedAlternatesTypesByPage(t *testing.T) {
	var pageHits []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/index/login":
			io.WriteString(w, `{"error":"","code":200,"data":{"token":"token-1"}}`)
		case "/index/searchCategory":
			body, _ := io.ReadAll(r.Body)
			var req v220SearchCategoryReq
			if err := json.Unmarshal(body, &req); err != nil {
				t.Fatal(err)
			}
			pageHits = append(pageHits, req.Type+":p"+strconv.Itoa(req.Page))
			switch req.Type {
			case "comic":
				if req.Page == 1 {
					io.WriteString(w, `{"total":2,"per_page":1,"current_page":1,"last_page":2,"data":[{"_id":{"$oid":"comic-1"},"type":"comic","title":"C1","chapterCount":1,"status":0}],"has_more":true}`)
					return
				}
				io.WriteString(w, `{"total":2,"per_page":1,"current_page":2,"last_page":2,"data":[{"_id":{"$oid":"comic-2"},"type":"comic","title":"C2","chapterCount":1,"status":0}],"has_more":false}`)
			case "novel":
				if req.Page == 1 {
					io.WriteString(w, `{"total":1,"per_page":1,"current_page":1,"last_page":1,"data":[{"_id":{"$oid":"novel-1"},"type":"novel","title":"N1","chapterCount":1,"status":0}],"has_more":false}`)
					return
				}
				io.WriteString(w, `{"total":0,"per_page":1,"current_page":1,"last_page":1,"data":[],"has_more":false}`)
			default:
				t.Fatalf("unexpected type %q", req.Type)
			}
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	db := newFakeDB(t)
	defer db.Close()
	service := NewService(db, NewClient(server.URL, nil, 0), config.SpiderConfig{
		FetchChapters: false,
	}, config.SourceConfig{
		Username: "user-1",
		Password: "pass-1",
	})
	if err := service.ensureLogin(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := service.collectV220BooksMixed(context.Background(), false); err != nil {
		t.Fatal(err)
	}

	want := []string{"comic:p1", "novel:p1", "comic:p2"}
	if len(pageHits) < len(want) {
		t.Fatalf("page hits=%v want prefix %v", pageHits, want)
	}
	for i, w := range want {
		if pageHits[i] != w {
			t.Fatalf("page hits=%v want prefix %v", pageHits, want)
		}
	}
	assertExecArg(t, "comic-1")
	assertExecArg(t, "novel-1")
	assertExecArg(t, "comic-2")
}
