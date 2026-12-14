package repository

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"

	"maccms_spider/internal/novelcontent"
	"maccms_spider/internal/openapi/model"
)

// errNovelChapterNotDownloaded 表示章节正文尚未由采集器落盘到本地（content 为空，只有源站地址）。
var errNovelChapterNotDownloaded = errors.New("chapter content not downloaded")

// errNovelChapterFileMissing 表示 content 指向的本地正文文件不存在。
var errNovelChapterFileMissing = errors.New("chapter content file missing")

// ArtDetailParts loads novel chapters and returns MacCMS-style art_title / art_note / art_content ($$$ joined).
// A chapter whose body cannot be read keeps its title with empty content instead of blanking the whole book;
// such failures are returned joined in err alongside the partial result.
func (r *Repository) ArtDetailParts(ctx context.Context, bookID string) (title, note, content string, err error) {
	chapters, err := r.allChaptersOrdered(ctx, "novel", bookID)
	if err != nil {
		return "", "", "", err
	}
	// 只下发首章起连续的章节，末尾零散的免费章会让阅读器跳章。
	chapters = model.LeadingContiguousChapters(chapters)
	kept := make([]model.ChapterRow, 0, len(chapters))
	bodies := make([]string, 0, len(chapters))
	var chapterErrs []error
	for _, ch := range chapters {
		body, err := r.readNovelChapterBody(ch)
		if err != nil {
			chapterErrs = append(chapterErrs, fmt.Errorf("chapter %s: %w", ch.ID, err))
		}
		// 源站占位/公告章节（「本章节暂时没有内容」、求月票、请假等）不作为章节下发。
		if model.IsNovelPlaceholderBody(body) {
			continue
		}
		kept = append(kept, ch)
		bodies = append(bodies, body)
	}
	title, note, content = model.BuildArtDetailFromChapters(kept, bodies)
	return title, note, content, errors.Join(chapterErrs...)
}

// readNovelChapterBody reads only locally stored content. Remote source URLs are never fetched here:
// doing so per chapter inside an API request made ac=detail take minutes and time out MacCMS.
func (r *Repository) readNovelChapterBody(ch model.ChapterRow) (string, error) {
	raw := strings.TrimSpace(ch.Content)
	if raw == "" {
		raw = strings.TrimSpace(ch.SourceContent)
	}
	if raw == "" {
		return "", nil
	}
	lower := strings.ToLower(raw)
	if strings.HasPrefix(lower, "http://") || strings.HasPrefix(lower, "https://") {
		return "", errNovelChapterNotDownloaded
	}
	if full, ok := r.LocalFilePath(raw); ok {
		data, err := os.ReadFile(full)
		if err != nil {
			return "", err
		}
		return r.decodeNovelBody(data), nil
	}
	if full, ok := r.LocalFilePath("/files/" + strings.TrimPrefix(raw, "/")); ok {
		data, err := os.ReadFile(full)
		if err != nil {
			return "", err
		}
		return r.decodeNovelBody(data), nil
	}
	if looksLikeStoredContentPath(raw) {
		// 落盘路径但文件不存在（被清理或 storage.root 配置不一致），不能把路径本身当正文输出。
		return "", fmt.Errorf("%w: %s", errNovelChapterFileMissing, raw)
	}
	return r.decodeNovelBody([]byte(raw)), nil
}

func looksLikeStoredContentPath(raw string) bool {
	if strings.ContainsAny(raw, " \t\r\n") {
		return false
	}
	lower := strings.ToLower(raw)
	return strings.HasSuffix(lower, ".txt") || strings.HasSuffix(lower, ".data")
}

func (r *Repository) decodeNovelBody(data []byte) string {
	if len(data) == 0 {
		return ""
	}
	if !novelcontent.NeedsDecode(data) {
		return string(data)
	}
	plain, err := novelcontent.Decode(data)
	if err != nil {
		return string(data)
	}
	return string(plain)
}

// ExposeProvideArt reports whether /api/provide/art is enabled.
func (r *Repository) ExposeProvideArt() bool {
	return r.cfg.ExposeProvideArt
}
