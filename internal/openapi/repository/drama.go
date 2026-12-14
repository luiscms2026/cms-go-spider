package repository

import (
	"context"
	"database/sql"
	"errors"
	"net/url"
	"strings"

	"maccms_spider/internal/dramaplay"
	"maccms_spider/internal/openapi/model"
)

// dramaType 为短剧在 xjmh_book / xjmh_chapter / xjmh_category 中的 type 值。
const dramaType = "drama"

// ErrChapterNotFound 表示剧集不存在或不是需要按需解析的剧集。
var ErrChapterNotFound = errors.New("chapter not found")

// VodPlayFrom 返回 /api/provide/vod 输出的 vod_play_from。
func (r *Repository) VodPlayFrom() string {
	if from := strings.TrimSpace(r.cfg.VodPlayFrom); from != "" {
		return from
	}
	return "dplayer"
}

// DramaMeta 批量读取短剧扩展信息（简介、标签、演员、时长）。
func (r *Repository) DramaMeta(ctx context.Context, ids []string) (map[string]model.DramaMeta, error) {
	out := map[string]model.DramaMeta{}
	if len(ids) == 0 {
		return out, nil
	}
	args := make([]any, 0, len(ids))
	for _, id := range ids {
		args = append(args, id)
	}
	rows, err := r.db.QueryContext(ctx, `SELECT id, description, tags, actors, duration FROM xjmh_drama_meta WHERE id IN (?`+strings.Repeat(",?", len(ids)-1)+`)`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		var desc, tags, actors, duration sql.NullString
		if err := rows.Scan(&id, &desc, &tags, &actors, &duration); err != nil {
			return nil, err
		}
		out[id] = model.DramaMeta{Description: desc.String, Tags: tags.String, Actors: actors.String, Duration: duration.String}
	}
	return out, rows.Err()
}

// DramaPlayURL 拼接短剧全部剧集的 vod_play_url：播放地址需签名或会过期的剧集（PP短剧、xjmh、黄果）
// 输出 OpenAPI 代理地址 /play/drama/{chapter_id}.m3u8，其余固定播放地址直接输出。
func (r *Repository) DramaPlayURL(ctx context.Context, bookID string) (string, error) {
	chapters, err := r.allChaptersOrdered(ctx, dramaType, bookID)
	if err != nil {
		return "", err
	}
	prefix := r.PublicPrefix()
	return model.BuildVodPlayURL(chapters, func(ch model.ChapterRow) string {
		content := strings.TrimSpace(ch.Content)
		if _, ok := dramaplay.PPDramaRef(bookID, content); ok {
			return DramaProxyURL(prefix, ch.ID)
		}
		lower := strings.ToLower(content)
		if strings.HasPrefix(lower, "http://") || strings.HasPrefix(lower, "https://") {
			return content
		}
		if _, ok := dramaplay.Parse(ch.SourceContent); ok {
			return DramaProxyURL(prefix, ch.ID)
		}
		return ""
	}), nil
}

// DramaProxyURL 返回剧集代理播放地址；以 .m3u8 结尾，便于 MacCMS 播放器按 HLS 播放。
func DramaProxyURL(publicPrefix, chapterID string) string {
	return strings.TrimRight(publicPrefix, "/") + "/play/drama/" + url.PathEscape(chapterID) + ".m3u8"
}

// DramaChapterRef 读取剧集的播放引用，供代理播放接口换取新签名地址。
func (r *Repository) DramaChapterRef(ctx context.Context, chapterID string) (dramaplay.Ref, error) {
	if r.db == nil {
		return dramaplay.Ref{}, errors.New("database is not configured")
	}
	var bookID, content, sourceContent sql.NullString
	err := r.db.QueryRowContext(ctx, `SELECT book_id, content, source_content FROM xjmh_chapter WHERE type = ? AND id = ?`, dramaType, chapterID).Scan(&bookID, &content, &sourceContent)
	if errors.Is(err, sql.ErrNoRows) {
		return dramaplay.Ref{}, ErrChapterNotFound
	}
	if err != nil {
		return dramaplay.Ref{}, err
	}
	if ref, ok := dramaplay.Parse(sourceContent.String); ok {
		return ref, nil
	}
	if ref, ok := dramaplay.PPDramaRef(bookID.String, content.String); ok {
		return ref, nil
	}
	return dramaplay.Ref{}, ErrChapterNotFound
}
