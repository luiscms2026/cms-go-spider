package storage

import "testing"

func TestPublicURL(t *testing.T) {
	tests := []struct {
		name   string
		prefix string
		path   string
		want   string
	}{
		{
			name:   "local prefix",
			prefix: "http://127.0.0.1:8081",
			path:   "data/uploads/covers/book/book-1/cover.jpg",
			want:   "http://127.0.0.1:8081/data/uploads/covers/book/book-1/cover.jpg",
		},
		{
			name:   "remote prefix",
			prefix: "https://remote.example.com",
			path:   "data/uploads/content/comic/book-1/chapter-1/page.data",
			want:   "https://remote.example.com/data/uploads/content/comic/book-1/chapter-1/page.data",
		},
		{
			name: "already absolute",
			path: "https://cdn.example.test/a.jpg",
			want: "https://cdn.example.test/a.jpg",
		},
		{
			name: "empty prefix keeps relative path",
			path: "data/uploads/covers/book/book-1/cover.jpg",
			want: "data/uploads/covers/book/book-1/cover.jpg",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := PublicURL(tt.prefix, tt.path); got != tt.want {
				t.Fatalf("PublicURL() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestStripPublicPrefix(t *testing.T) {
	prefix := "http://127.0.0.1:8081"
	raw := "http://127.0.0.1:8081/data/uploads/covers/book/book-1/cover.jpg"
	if got := StripPublicPrefix(prefix, raw); got != "data/uploads/covers/book/book-1/cover.jpg" {
		t.Fatalf("StripPublicPrefix() = %q", got)
	}
}

func TestCoverURLToStorePath(t *testing.T) {
	prefix := "https://manga.ngrok.pro"
	raw := prefix + "/data/uploads/covers/book/b1/cover.jpg"
	if got := CoverURLToStorePath(prefix, raw); got != "data/uploads/covers/book/b1/cover.jpg" {
		t.Fatalf("CoverURLToStorePath() = %q", got)
	}
	if got := CoverURLToStorePath(prefix, "data/uploads/covers/book/b1/cover.jpg"); got != "data/uploads/covers/book/b1/cover.jpg" {
		t.Fatalf("plain path should be unchanged, got %q", got)
	}
}
