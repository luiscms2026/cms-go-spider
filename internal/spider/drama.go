package spider

import (
	"context"
	"strings"

	"maccms_spider/internal/dramaplay"
)

// dramaType 是短剧在 xjmh_book / xjmh_chapter / xjmh_category 中使用的 type 值，经 OpenAPI /api/provide/vod 输出。
// 三个来源的 ID 互不冲突：PP短剧 为纯数字、xjmh 为 24 位十六进制 ObjectId、黄果短剧带 hg2_ 前缀（旧站为 hg_）。
const dramaType = "drama"

// dramaFilter 过滤标题、标签或简介命中关键词的短剧。
type dramaFilter struct {
	keywords []string
}

func newDramaFilter(keywords []string) dramaFilter {
	var out []string
	for _, kw := range keywords {
		if kw = strings.ToLower(strings.TrimSpace(kw)); kw != "" {
			out = append(out, kw)
		}
	}
	return dramaFilter{keywords: out}
}

// match 返回命中的关键词；未命中时返回空字符串。
func (f dramaFilter) match(texts ...string) string {
	for _, text := range texts {
		text = strings.ToLower(text)
		for _, kw := range f.keywords {
			if strings.Contains(text, kw) {
				return kw
			}
		}
	}
	return ""
}

// dramaBook 为写入 xjmh_book（type=drama）与 xjmh_drama_meta 的短剧信息。
type dramaBook struct {
	ID           string
	Title        string
	ChapterCount int
	ReadCount    string
	Score        string
	VipFree      bool
	SourceStatus int
	CategoryID   string
	CategoryIDs  []string
	CoverURL     string
	Description  string
	Tags         []string
	Actors       []string
	Duration     string
}

// saveDramaBook 写入短剧作品与扩展信息，并异步下载封面（源站封面地址带签名会过期，必须落盘）。
func (s *Service) saveDramaBook(ctx context.Context, b dramaBook) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO xjmh_book
		(id, type, create_time, update_time, title, chapter_count, read_count, score, vip_free, source_status, category_id, category_ids, source_cover_url, cover_url)
		VALUES (?, ?, NOW(), NOW(), ?, ?, ?, ?, ?, ?, ?, ?, ?, NULL)
		ON DUPLICATE KEY UPDATE update_time=NOW(), title=VALUES(title), chapter_count=VALUES(chapter_count),
		read_count=VALUES(read_count), score=VALUES(score), vip_free=VALUES(vip_free), source_status=VALUES(source_status),
		category_id=VALUES(category_id), category_ids=VALUES(category_ids), source_cover_url=VALUES(source_cover_url)`,
		b.ID, dramaType, b.Title, b.ChapterCount, nullableText(b.ReadCount), nullableText(b.Score), b.VipFree, b.SourceStatus,
		b.CategoryID, marshalStringList(b.CategoryIDs), nullableText(b.CoverURL))
	if err != nil {
		return err
	}
	if err := s.saveDramaMeta(ctx, b.ID, b.Description, b.Tags, b.Actors, b.Duration); err != nil {
		return err
	}
	s.enqueueBookCover(dramaType, b.ID, b.CoverURL)
	return nil
}

// saveDramaMeta 写入 xjmh_drama_meta；简介为空时保留已有简介（列表页可能不带简介）。
func (s *Service) saveDramaMeta(ctx context.Context, id, description string, tags, actors []string, duration string) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO xjmh_drama_meta (id, description, tags, actors, duration, update_time)
		VALUES (?, ?, ?, ?, ?, NOW())
		ON DUPLICATE KEY UPDATE description=COALESCE(VALUES(description), description), tags=COALESCE(VALUES(tags), tags),
		actors=COALESCE(VALUES(actors), actors), duration=COALESCE(VALUES(duration), duration), update_time=NOW()`,
		id, nullableText(strings.TrimSpace(description)), nullableText(joinNonEmpty(tags)), nullableText(joinNonEmpty(actors)), nullableText(duration))
	return err
}

// saveDramaCategory 写入短剧分类（type=drama）。
func (s *Service) saveDramaCategory(ctx context.Context, id, name string, sort int) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO xjmh_category
		(id, type, create_time, update_time, category_name, sort, status)
		VALUES (?, ?, NOW(), NOW(), ?, ?, 1)
		ON DUPLICATE KEY UPDATE category_name=VALUES(category_name), sort=VALUES(sort), update_time=NOW()`,
		id, dramaType, name, sort)
	return err
}

// saveDramaEpisode 写入需要按需解析播放地址的剧集：source_content 为播放引用，content 为空，
// OpenAPI 输出时生成代理地址，播放时再向源站换取新签名地址。
func (s *Service) saveDramaEpisode(ctx context.Context, bookID, chapterID, title string, sequence int, vipFree bool, ref dramaplay.Ref) error {
	flag := "免费"
	if vipFree {
		flag = "会员免费"
	}
	return s.saveV220Chapter(ctx, v220ChapterItem{
		ID:            oid{OID: chapterID},
		BookID:        oid{OID: bookID},
		Type:          dramaType,
		Title:         title,
		FreeFlag:      !vipFree,
		Free:          !vipFree,
		VipFree:       vipFree,
		Sequence:      sequence,
		Flag:          flag,
		SourceContent: ref.Encode(),
	})
}

func joinNonEmpty(values []string) string {
	out := make([]string, 0, len(values))
	for _, v := range values {
		if v = strings.TrimSpace(strings.ReplaceAll(v, ",", " ")); v != "" {
			out = append(out, v)
		}
	}
	return strings.Join(out, ",")
}
