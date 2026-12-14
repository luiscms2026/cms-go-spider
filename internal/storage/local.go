package storage

import (
	"context"
	"crypto/sha1"
	"encoding/hex"
	"fmt"
	"mime"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strings"
	"unicode"
)

type LocalStore struct {
	cfg     LocalConfig
	fetcher Fetcher
}

func NewLocalStore(cfg LocalConfig, fetcher Fetcher) *LocalStore {
	if cfg.Root == "" {
		cfg.Root = defaultRoot
	}
	if cfg.MaxBytes <= 0 {
		cfg.MaxBytes = defaultMaxBytes
	}
	return &LocalStore{cfg: cfg, fetcher: fetcher}
}

func (s *LocalStore) SaveFromURL(ctx context.Context, req SaveRequest) (string, error) {
	if err := validateSaveRequest(req); err != nil {
		return "", err
	}
	result, err := s.fetcher.Fetch(ctx, req.SourceURL, s.cfg.MaxBytes)
	if err != nil {
		return "", err
	}
	if len(result.Data) == 0 {
		return "", ErrEmptyContent
	}
	ext := detectExt(result.ContentType, result.FinalURL)
	data := result.Data
	if isImageKind(req.Kind) {
		if decrypted, ok := decryptImageData(data); ok {
			data = decrypted
			ext = imageExt(data)
		}
	}
	if cleaned, ok := cleanImageData(req.Kind, data); ok {
		data = cleaned
		ext = ".jpg"
	}
	// Do not decode/re-encode JPEGs to apply EXIF rotation on save: many CDNs already
	// ship display-correct pixels with missing or inconsistent EXIF; re-encoding would
	// bake in a wrong rotation. Display-time handling stays in MacCMS (e.g. manga-play-exif.js).
	relDir := relativeDir(req)
	name := fileName(req, result, ext)
	relPath := filepath.ToSlash(filepath.Join(relDir, name))
	fullPath := filepath.Join(s.cfg.Root, filepath.FromSlash(relPath))
	if err := os.MkdirAll(filepath.Dir(fullPath), 0755); err != nil {
		return "", err
	}
	tmp, err := os.CreateTemp(filepath.Dir(fullPath), ".download-*")
	if err != nil {
		return "", err
	}
	tmpName := tmp.Name()
	_, writeErr := tmp.Write(data)
	closeErr := tmp.Close()
	if writeErr != nil {
		_ = os.Remove(tmpName)
		return "", writeErr
	}
	if closeErr != nil {
		_ = os.Remove(tmpName)
		return "", closeErr
	}
	if err := os.Rename(tmpName, fullPath); err != nil {
		_ = os.Remove(tmpName)
		return "", err
	}
	storedPath := filepath.ToSlash(fullPath)
	// DB stores filesystem path only; OpenAPI joins storage.local.public_prefix when responding.
	return storedPath, nil
}

func (s *LocalStore) SavePlaintext(ctx context.Context, req SaveRequest, data []byte) (string, error) {
	_ = ctx
	if strings.TrimSpace(req.BookID) == "" || strings.TrimSpace(req.ChapterID) == "" {
		return "", ErrInvalidRequest
	}
	if req.Kind != KindNovelContent {
		return "", fmt.Errorf("%w: SavePlaintext only supports novel content", ErrInvalidRequest)
	}
	if len(data) == 0 {
		return "", ErrInvalidRequest
	}
	relDir := relativeDir(req)
	relPath := filepath.ToSlash(filepath.Join(relDir, "content.txt"))
	fullPath := filepath.Join(s.cfg.Root, filepath.FromSlash(relPath))
	if err := os.MkdirAll(filepath.Dir(fullPath), 0755); err != nil {
		return "", err
	}
	tmp, err := os.CreateTemp(filepath.Dir(fullPath), ".novel-*")
	if err != nil {
		return "", err
	}
	tmpName := tmp.Name()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
		return "", err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName)
		return "", err
	}
	if err := os.Rename(tmpName, fullPath); err != nil {
		_ = os.Remove(tmpName)
		return "", err
	}
	return filepath.ToSlash(fullPath), nil
}

func cleanImageData(kind string, data []byte) ([]byte, bool) {
	if !isImageKind(kind) {
		return data, false
	}
	if offset := jpegStartOffset(data); offset >= 0 {
		return data[offset:], true
	}
	return data, false
}

func isImageKind(kind string) bool {
	return kind == KindBookCover || kind == KindChapterCover || kind == KindComicContent
}

func jpegStartOffset(data []byte) int {
	limit := len(data) - 1
	if limit > 16 {
		limit = 16
	}
	for i := 0; i < limit; i++ {
		if data[i] == 0xff && data[i+1] == 0xd8 {
			return i
		}
	}
	return -1
}

func fileName(req SaveRequest, result FetchResult, ext string) string {
	hash := sourceHash(req.SourceURL)
	if req.Kind == KindComicContent || req.Kind == KindNovelContent {
		return safeFileStem(sourceFileStem(req.SourceURL, result.FinalURL)) + "-" + hash + ext
	}
	return "cover-" + hash + ext
}

func sourceFileStem(sourceURL, finalURL string) string {
	for _, rawURL := range []string{finalURL, sourceURL} {
		if parsed, err := url.Parse(rawURL); err == nil {
			base := filepath.Base(parsed.Path)
			if base != "." && base != "/" && base != "" {
				if ext := filepath.Ext(base); ext != "" {
					base = strings.TrimSuffix(base, ext)
				}
				return base
			}
		}
	}
	return "content"
}

func validateSaveRequest(req SaveRequest) error {
	if strings.TrimSpace(req.SourceURL) == "" || strings.TrimSpace(req.BookID) == "" {
		return ErrInvalidRequest
	}
	if (req.Kind == KindChapterCover || req.Kind == KindComicContent || req.Kind == KindNovelContent) && strings.TrimSpace(req.ChapterID) == "" {
		return ErrInvalidRequest
	}
	if req.Kind != KindBookCover && req.Kind != KindChapterCover && req.Kind != KindComicContent && req.Kind != KindNovelContent {
		return fmt.Errorf("%w: unsupported kind %s", ErrInvalidRequest, req.Kind)
	}
	return nil
}

func relativeDir(req SaveRequest) string {
	switch req.Kind {
	case KindChapterCover:
		return filepath.ToSlash(filepath.Join("covers", "chapter", safeSegment(req.BookID), safeSegment(req.ChapterID)))
	case KindComicContent:
		return filepath.ToSlash(filepath.Join("content", "comic", safeSegment(req.BookID), safeSegment(req.ChapterID)))
	case KindNovelContent:
		return filepath.ToSlash(filepath.Join("content", "novel", safeSegment(req.BookID), safeSegment(req.ChapterID)))
	default:
		return filepath.ToSlash(filepath.Join("covers", "book", safeSegment(req.BookID)))
	}
}

// ChapterAssetDirs 返回章节资源（章节封面、正文/图片）在存储根目录下的相对目录。
func ChapterAssetDirs(typ, bookID, chapterID string) []string {
	contentKind := KindComicContent
	if typ == "novel" {
		contentKind = KindNovelContent
	}
	return []string{
		relativeDir(SaveRequest{Kind: KindChapterCover, BookID: bookID, ChapterID: chapterID}),
		relativeDir(SaveRequest{Kind: contentKind, BookID: bookID, ChapterID: chapterID}),
	}
}

// BookAssetDirs 返回作品全部资源（作品封面、全部章节封面与正文/图片）在存储根目录下的相对目录。
func BookAssetDirs(typ, bookID string) []string {
	dirs := []string{relativeDir(SaveRequest{Kind: KindBookCover, BookID: bookID})}
	for _, chapterDir := range ChapterAssetDirs(typ, bookID, "_") {
		dirs = append(dirs, path.Dir(chapterDir))
	}
	return dirs
}

func detectExt(contentType, finalURL string) string {
	if parsed, err := url.Parse(finalURL); err == nil {
		if ext := allowedExt(filepath.Ext(parsed.Path)); ext != "" {
			return ext
		}
	}
	contentType = strings.ToLower(strings.TrimSpace(strings.Split(contentType, ";")[0]))
	switch contentType {
	case "image/jpeg", "image/jpg":
		return ".jpg"
	case "image/png":
		return ".png"
	case "image/webp":
		return ".webp"
	case "image/gif":
		return ".gif"
	}
	if exts, _ := mime.ExtensionsByType(contentType); len(exts) > 0 {
		if ext := allowedExt(exts[0]); ext != "" {
			return ext
		}
	}
	return ".jpg"
}

func allowedExt(ext string) string {
	switch strings.ToLower(ext) {
	case ".jpg", ".jpeg":
		return ".jpg"
	case ".png", ".webp", ".gif", ".data":
		return strings.ToLower(ext)
	default:
		return ""
	}
}

func sourceHash(sourceURL string) string {
	sum := sha1.Sum([]byte(sourceURL))
	return hex.EncodeToString(sum[:])[:12]
}

func safeSegment(value string) string {
	value = strings.TrimSpace(value)
	var b strings.Builder
	for _, r := range value {
		if r == '-' || r == '_' || unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
			continue
		}
		b.WriteByte('_')
	}
	if b.Len() == 0 {
		return "unknown"
	}
	return b.String()
}

func safeFileStem(value string) string {
	value = strings.TrimSpace(value)
	var b strings.Builder
	for _, r := range value {
		if r == '-' || r == '_' || r == '.' || unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
			continue
		}
		b.WriteByte('_')
	}
	stem := strings.Trim(b.String(), ".")
	if stem == "" {
		return "content"
	}
	return stem
}
