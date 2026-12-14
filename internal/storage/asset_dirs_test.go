package storage

import (
	"reflect"
	"testing"
)

func TestChapterAssetDirsMatchStoreLayout(t *testing.T) {
	got := ChapterAssetDirs("novel", "book-1", "ch-1")
	want := []string{"covers/chapter/book-1/ch-1", "content/novel/book-1/ch-1"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	if got := ChapterAssetDirs("comic", "b", "c")[1]; got != "content/comic/b/c" {
		t.Fatalf("comic content dir = %q", got)
	}
}

func TestBookAssetDirsMatchStoreLayout(t *testing.T) {
	got := BookAssetDirs("comic", "../evil")
	want := []string{"covers/book/___evil", "covers/chapter/___evil", "content/comic/___evil"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}
