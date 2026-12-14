package cmd

import "testing"

func TestStripOneCoverURL(t *testing.T) {
	prefix := "https://manga.ngrok.pro"
	next, ok := stripOneCoverURL(prefix, prefix+"/data/uploads/covers/book/b1/cover.jpg")
	if !ok || next != "data/uploads/covers/book/b1/cover.jpg" {
		t.Fatalf("strip public url: ok=%v next=%q", ok, next)
	}
	_, ok = stripOneCoverURL(prefix, "data/uploads/covers/book/b1/cover.jpg")
	if ok {
		t.Fatal("already store path should not change")
	}
}
