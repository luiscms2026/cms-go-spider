package repository

import (
	"reflect"
	"strings"
	"testing"

	"maccms_spider/internal/openapi/model"
)

func TestMangaTodayScopeAndStableOrder(t *testing.T) {
	for _, tc := range []struct {
		kind, duration  string
		provide, recent bool
	}{
		{"comic", "24", true, true}, {"comic", "24", false, false}, {"comic", "", true, false},
		{"novel", "24", true, false}, {"drama", "24", true, false},
	} {
		req := model.BookSearchRequest{Type: tc.kind, Search: model.BookSearchParams{Duration: tc.duration, Sort: "score"}}
		where, args, err := buildBookWhereFor(req, tc.provide)
		if err != nil {
			t.Fatal(err)
		}
		var want []any
		switch {
		case tc.recent:
			want = []any{"comic", 24}
			for _, fragment := range []string{"SELECT DISTINCT c.book_id", "c.type = 'comic'", "c.create_time >=", "c.create_time <= NOW()", "c.need_gold IN (1, 3)", "c.status = 1", "JSON_TABLE", "REGEXP_LIKE"} {
				if !strings.Contains(where, fragment) {
					t.Fatalf("comic recent missing %q: %s", fragment, where)
				}
			}
		case tc.duration != "":
			want = []any{tc.kind, 24}
			if where != "WHERE type = ? AND update_time >= DATE_SUB(NOW(), INTERVAL ? HOUR)" {
				t.Fatalf("changed ordinary duration query for %s: %s", tc.kind, where)
			}
		default:
			want = []any{tc.kind}
			if where != "WHERE type = ?" {
				t.Fatalf("changed no-duration query: %s", where)
			}
		}
		if !reflect.DeepEqual(args, want) {
			t.Fatalf("got params %v want %v", args, want)
		}
		order := "ORDER BY score DESC, update_time DESC"
		if tc.recent {
			order += ", id DESC"
		}
		if got := bookOrderByFor(req, tc.provide); got != order {
			t.Fatalf("got order %q want %q", got, order)
		}
	}
}
