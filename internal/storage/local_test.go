package storage

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type fakeFetcher struct {
	result   FetchResult
	err      error
	gotURL   string
	gotLimit int64
}

func (f *fakeFetcher) Fetch(ctx context.Context, sourceURL string, maxBytes int64) (FetchResult, error) {
	f.gotURL = sourceURL
	f.gotLimit = maxBytes
	return f.result, f.err
}

func TestLocalStoreSavesBookCoverUnderBookDirectory(t *testing.T) {
	root := t.TempDir()
	fetcher := &fakeFetcher{result: FetchResult{
		Data:        []byte("jpeg-bytes"),
		ContentType: "image/jpeg",
		FinalURL:    "https://cdn.example.test/images/cover",
	}}
	store := NewLocalStore(LocalConfig{
		Root:     root,
		MaxBytes: 1234,
	}, fetcher)

	got, err := store.SaveFromURL(context.Background(), SaveRequest{
		SourceURL: "https://cdn.example.test/images/cover",
		Kind:      KindBookCover,
		BookID:    "book-1",
	})
	if err != nil {
		t.Fatal(err)
	}

	if !strings.HasPrefix(got, filepath.ToSlash(root)+"/covers/book/book-1/") || !strings.HasSuffix(got, ".jpg") {
		t.Fatalf("unexpected full path: %q", got)
	}
	data, err := os.ReadFile(filepath.FromSlash(got))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(data, []byte("jpeg-bytes")) {
		t.Fatalf("unexpected saved data: %q", string(data))
	}
	if fetcher.gotLimit != 1234 {
		t.Fatalf("expected max bytes to be passed to fetcher, got %d", fetcher.gotLimit)
	}
}

func TestLocalStoreSavesChapterCoverUnderChapterDirectory(t *testing.T) {
	root := t.TempDir()
	store := NewLocalStore(LocalConfig{Root: root}, &fakeFetcher{result: FetchResult{
		Data:        []byte("webp-bytes"),
		ContentType: "image/webp",
		FinalURL:    "https://cdn.example.test/c.webp",
	}})

	got, err := store.SaveFromURL(context.Background(), SaveRequest{
		SourceURL: "https://cdn.example.test/c.webp",
		Kind:      KindChapterCover,
		BookID:    "book-1",
		ChapterID: "chapter-1",
	})
	if err != nil {
		t.Fatal(err)
	}

	if !strings.HasPrefix(got, filepath.ToSlash(root)+"/covers/chapter/book-1/chapter-1/") || !strings.HasSuffix(got, ".webp") {
		t.Fatalf("unexpected full path: %q", got)
	}
	if _, err := os.Stat(filepath.FromSlash(got)); err != nil {
		t.Fatal(err)
	}
}

func TestLocalStoreSavesChapterContentUnderTypeDirectory(t *testing.T) {
	tests := []struct {
		name string
		kind string
		dir  string
	}{
		{name: "comic", kind: KindComicContent, dir: "/content/comic/book-1/chapter-1/"},
		{name: "novel", kind: KindNovelContent, dir: "/content/novel/book-1/chapter-1/"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root := t.TempDir()
			store := NewLocalStore(LocalConfig{Root: root}, &fakeFetcher{result: FetchResult{
				Data:        []byte("content-bytes"),
				ContentType: "application/octet-stream",
				FinalURL:    "https://cdn.example.test/chapter.data?v=1",
			}})

			got, err := store.SaveFromURL(context.Background(), SaveRequest{
				SourceURL: "https://cdn.example.test/chapter.data?v=1",
				Kind:      tt.kind,
				BookID:    "book-1",
				ChapterID: "chapter-1",
			})
			if err != nil {
				t.Fatal(err)
			}

			wantName := "chapter-" + sourceHash("https://cdn.example.test/chapter.data?v=1") + ".data"
			if !strings.HasPrefix(got, filepath.ToSlash(root)+tt.dir) || filepath.Base(filepath.FromSlash(got)) != wantName {
				t.Fatalf("unexpected full path: %q", got)
			}
			data, err := os.ReadFile(filepath.FromSlash(got))
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(data, []byte("content-bytes")) {
				t.Fatalf("unexpected saved data: %q", string(data))
			}
		})
	}
}

func TestLocalStoreCleansBookCoverJPEGDataAndStoresAsJPG(t *testing.T) {
	root := t.TempDir()
	jpeg := []byte{0xef, 0xbf, 0xbd, 0xff, 0xd8, 0xff, 0xe0, 0x00, 0x10, 'J', 'F', 'I', 'F'}
	store := NewLocalStore(LocalConfig{Root: root}, &fakeFetcher{result: FetchResult{
		Data:        jpeg,
		ContentType: "application/octet-stream",
		FinalURL:    "https://os.example.test/static/content/book/cover/portrait.data",
	}})

	got, err := store.SaveFromURL(context.Background(), SaveRequest{
		SourceURL: "https://os.example.test/static/content/book/cover/portrait.data",
		Kind:      KindBookCover,
		BookID:    "book-1",
	})
	if err != nil {
		t.Fatal(err)
	}

	if !strings.HasSuffix(got, ".jpg") {
		t.Fatalf("expected .jpg extension, got %q", got)
	}
	data, err := os.ReadFile(filepath.FromSlash(got))
	if err != nil {
		t.Fatal(err)
	}
	want := jpeg[3:]
	if !bytes.Equal(data, want) {
		t.Fatalf("expected JPEG bytes to be cleaned, got %#v", data)
	}
}

func TestLocalStoreCleansComicContentJPEGDataAndStoresAsJPG(t *testing.T) {
	root := t.TempDir()
	jpeg := []byte{0xef, 0xbf, 0xbd, 0xff, 0xd8, 0xff, 0xe0, 0x00, 0x10, 'J', 'F', 'I', 'F'}
	store := NewLocalStore(LocalConfig{Root: root}, &fakeFetcher{result: FetchResult{
		Data:        jpeg,
		ContentType: "application/octet-stream",
		FinalURL:    "https://cdn.example.test/000001.data",
	}})

	got, err := store.SaveFromURL(context.Background(), SaveRequest{
		SourceURL: "https://cdn.example.test/000001.data",
		Kind:      KindComicContent,
		BookID:    "book-1",
		ChapterID: "chapter-1",
	})
	if err != nil {
		t.Fatal(err)
	}

	wantName := "000001-" + sourceHash("https://cdn.example.test/000001.data") + ".jpg"
	if filepath.Base(filepath.FromSlash(got)) != wantName {
		t.Fatalf("unexpected file name: %q", got)
	}
	data, err := os.ReadFile(filepath.FromSlash(got))
	if err != nil {
		t.Fatal(err)
	}
	want := jpeg[3:]
	if !bytes.Equal(data, want) {
		t.Fatalf("expected JPEG bytes to be cleaned, got %#v", data)
	}
}

func TestLocalStorePreservesNovelDataExtensionAndBytes(t *testing.T) {
	root := t.TempDir()
	store := NewLocalStore(LocalConfig{Root: root}, &fakeFetcher{result: FetchResult{
		Data:        []byte{0x01, 0x02, 0x03, 0xff, 0xd8},
		ContentType: "application/octet-stream",
		FinalURL:    "https://os.example.test/static/content/book/cover/portrait.data",
	}})

	got, err := store.SaveFromURL(context.Background(), SaveRequest{
		SourceURL: "https://os.example.test/static/content/book/cover/portrait.data",
		Kind:      KindNovelContent,
		BookID:    "book-1",
		ChapterID: "chapter-1",
	})
	if err != nil {
		t.Fatal(err)
	}

	if !strings.HasSuffix(got, ".data") {
		t.Fatalf("expected .data extension to be preserved, got %q", got)
	}
	if !strings.HasPrefix(got, filepath.ToSlash(root)+"/") {
		t.Fatalf("expected full path with root prefix, got %q", got)
	}
	data, err := os.ReadFile(filepath.FromSlash(got))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(data, []byte{0x01, 0x02, 0x03, 0xff, 0xd8}) {
		t.Fatalf("expected raw bytes to be saved unchanged, got %#v", data)
	}
}

func TestLocalStoreReturnsStoragePathEvenWhenPublicPrefixConfigured(t *testing.T) {
	// 生产环境存储根目录为相对路径（如 data/uploads），公开 URL 去掉前缀后得到的也是相对路径。
	t.Chdir(t.TempDir())
	root := "data/uploads"
	store := NewLocalStore(LocalConfig{
		Root:         root,
		PublicPrefix: "http://127.0.0.1:8081",
	}, &fakeFetcher{result: FetchResult{
		Data:        []byte("jpeg-bytes"),
		ContentType: "image/jpeg",
		FinalURL:    "https://cdn.example.test/images/cover",
	}})

	got, err := store.SaveFromURL(context.Background(), SaveRequest{
		SourceURL: "https://cdn.example.test/images/cover",
		Kind:      KindBookCover,
		BookID:    "book-1",
	})
	if err != nil {
		t.Fatal(err)
	}

	wantPrefix := filepath.ToSlash(root) + "/covers/book/book-1/"
	if strings.Contains(got, "://") {
		t.Fatalf("SaveFromURL should not embed public URL in returned path, got %q", got)
	}
	if !strings.HasPrefix(got, wantPrefix) || !strings.HasSuffix(got, ".jpg") {
		t.Fatalf("unexpected storage path: %q", got)
	}
	if _, err := os.Stat(filepath.FromSlash(got)); err != nil {
		t.Fatalf("expected file at %q: %v", got, err)
	}
	full := PublicURL("http://127.0.0.1:8081", got)
	localPath := StripPublicPrefix("http://127.0.0.1:8081", full)
	if _, err := os.Stat(filepath.FromSlash(localPath)); err != nil {
		t.Fatalf("expected file at %q: %v", localPath, err)
	}
}

func TestLocalStoreReturnsFetchErrors(t *testing.T) {
	want := errors.New("download failed")
	store := NewLocalStore(LocalConfig{Root: t.TempDir()}, &fakeFetcher{err: want})

	_, err := store.SaveFromURL(context.Background(), SaveRequest{
		SourceURL: "https://cdn.example.test/cover.jpg",
		Kind:      KindBookCover,
		BookID:    "book-1",
	})
	if !errors.Is(err, want) {
		t.Fatalf("expected fetch error, got %v", err)
	}
}

func TestLocalStoreRejectsEmptyContent(t *testing.T) {
	root := t.TempDir()
	store := NewLocalStore(LocalConfig{Root: root}, &fakeFetcher{result: FetchResult{
		ContentType: "text/plain",
		FinalURL:    "https://cdn.example.test/cover.jpg?auth=expired",
	}})

	_, err := store.SaveFromURL(context.Background(), SaveRequest{
		SourceURL: "https://cdn.example.test/cover.jpg?auth=expired",
		Kind:      KindBookCover,
		BookID:    "book-1",
	})
	if !errors.Is(err, ErrEmptyContent) {
		t.Fatalf("expected ErrEmptyContent, got %v", err)
	}
	if entries, _ := os.ReadDir(root); len(entries) != 0 {
		t.Fatalf("expected nothing written, got %v", entries)
	}
}

func TestCloudStoreReturnsNotImplemented(t *testing.T) {
	store := NewCloudStore(CloudConfig{})

	_, err := store.SaveFromURL(context.Background(), SaveRequest{
		SourceURL: "https://cdn.example.test/cover.jpg",
		Kind:      KindBookCover,
		BookID:    "book-1",
	})
	if !errors.Is(err, ErrCloudNotImplemented) {
		t.Fatalf("expected cloud unsupported error, got %v", err)
	}
}

func TestLocalStoreDecryptsAESEncryptedBookCover(t *testing.T) {
	root := t.TempDir()
	plain := []byte{0xff, 0xd8, 0xff, 0xdb, 0x00, 0x84, 0x00, 0x10, 'J', 'P', 'E', 'G', 0xff, 0xd9}
	pad := aes.BlockSize - len(plain)%aes.BlockSize
	padded := append(append([]byte{}, plain...), bytes.Repeat([]byte{byte(pad)}, pad)...)
	block, err := aes.NewCipher(encryptedImageKey)
	if err != nil {
		t.Fatal(err)
	}
	encrypted := make([]byte, len(padded))
	cipher.NewCBCEncrypter(block, encryptedImageIV).CryptBlocks(encrypted, padded)
	store := NewLocalStore(LocalConfig{Root: root}, &fakeFetcher{result: FetchResult{
		Data:        encrypted,
		ContentType: "image/jpeg",
		FinalURL:    "https://pic.example.test/upload/cover.jpg?auth_key=1",
	}})

	got, err := store.SaveFromURL(context.Background(), SaveRequest{
		SourceURL: "https://pic.example.test/upload/cover.jpg?auth_key=1",
		Kind:      KindBookCover,
		BookID:    "hg_1",
	})
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.FromSlash(got))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(data, plain) {
		t.Fatalf("expected decrypted JPEG bytes, got %#v", data)
	}
}

func TestDecryptImageDataLeavesPlainImagesAndUnknownDataAlone(t *testing.T) {
	jpeg := append([]byte{0xff, 0xd8, 0xff, 0xe0}, bytes.Repeat([]byte{1}, 12)...)
	if _, ok := decryptImageData(jpeg); ok {
		t.Fatal("plain JPEG must not be decrypted")
	}
	if _, ok := decryptImageData(bytes.Repeat([]byte{7}, 32)); ok {
		t.Fatal("unknown data must not be treated as encrypted image")
	}
}
