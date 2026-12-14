package repository

import (
	"os"
	"path/filepath"
	"testing"

	"maccms_spider/internal/openapi/model"
)

func TestLocalFilePathAcceptsPathWithStorageRootPrefix(t *testing.T) {
	root := filepath.Join(t.TempDir(), "data", "uploads")
	rel := filepath.Join("content", "comic", "book-1", "chapter-1", "000001.jpg")
	fullPath := filepath.Join(root, rel)
	if err := os.MkdirAll(filepath.Dir(fullPath), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(fullPath, []byte("image"), 0644); err != nil {
		t.Fatal(err)
	}

	repo := New(nil, model.Config{StorageRoot: root, PageSize: 20, MaxPageSize: 200})
	got, ok := repo.LocalFilePath("/files/data/uploads/content/comic/book-1/chapter-1/000001.jpg")

	if !ok {
		t.Fatal("expected file path to resolve")
	}
	if got != fullPath {
		t.Fatalf("resolved path = %q, want %q", got, fullPath)
	}
}
