package storage

import (
	"strings"
	"testing"
)

func TestExpandChapterContentForAPI_NovelPath(t *testing.T) {
	got := ExpandChapterContentForAPI("novel", "data/uploads/content/novel/b1/c1/content.txt", "https://cdn.example.com")
	want := "https://cdn.example.com/data/uploads/content/novel/b1/c1/content.txt"
	if got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func TestExpandChapterContentForAPI_ComicImageList(t *testing.T) {
	in := `{"total":1,"per_page":8,"current_page":1,"last_page":1,"data":[{"image":"data/uploads/content/comic/b1/c1/page-hash.data","image_url":"page-hash.data"}],"has_more":false}`
	got := ExpandChapterContentForAPI("comic", in, "https://cdn.example.com")
	if !strings.Contains(got, `"image":"https://cdn.example.com/data/uploads/content/comic/b1/c1/page-hash.data"`) {
		t.Fatalf("expected expanded image URL in JSON, got %s", got)
	}
	if !strings.Contains(got, `"image_url":"https://cdn.example.com/data/uploads/content/comic/b1/c1/page-hash.data"`) {
		t.Fatalf("expected expanded image_url in JSON, got %s", got)
	}
}

func TestExpandChapterContentForAPI_RemoteUnchanged(t *testing.T) {
	in := "https://other.example/img.jpg"
	if got := ExpandChapterContentForAPI("novel", in, "https://cdn.example.com"); got != in {
		t.Fatalf("got %q", got)
	}
}
