package model

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"
)

// Config 保存开放查询接口运行所需配置。
type Config struct {
	StorageRoot      string
	PublicPrefix     string
	PageSize         int
	MaxPageSize      int
	ExposeProvideArt bool
	// VodPlayFrom 为 /api/provide/vod 的 vod_play_from，缺省 dplayer。
	VodPlayFrom string
}

// CategoryListResponse 对齐 MacCMS 采集 JSON 中的分类列表（class）与通用 code/msg。
type CategoryListResponse struct {
	Code  int                `json:"code"`
	Msg   string             `json:"msg"`
	Class []CategoryClassRow `json:"class"`
}

// CategoryClassRow 对应 MacCMS 采集接口 class 项：type_id、type_name（及可选 type_pid）。
type CategoryClassRow struct {
	TypeID     string `json:"type_id"`
	TypeName   string `json:"type_name"`
	TypePID    string `json:"type_pid,omitempty"`
	SpiderType string `json:"spider_type,omitempty"` // comic|novel，便于入库脚本区分模块
}

// categoryRow 为库表扫描用的内部行（与 xjmh_category 一致）。
type CategoryRow struct {
	ID           string
	Type         string
	CategoryName string
	Sort         int64
	Status       int64
	Count        int64
	PicURL       string
	IsReco       int64
}

func (r CategoryRow) ToClassRow() CategoryClassRow {
	return CategoryClassRow{
		TypeID:     r.ID,
		TypeName:   r.CategoryName,
		TypePID:    "0",
		SpiderType: r.Type,
	}
}

type BookSearchRequest struct {
	Type   string           `json:"type"`
	Page   int              `json:"page"`
	Search BookSearchParams `json:"search"`
}

type BookSearchParams struct {
	VipFree    string `json:"vipFree"`
	Status     string `json:"status"`
	CategoryID string `json:"category_id"`
	Tags       string `json:"tags"`
	Search     string `json:"search"`
	Duration   string `json:"duration"`
	Sort       string `json:"sort"`
	// IDs 按作品 ID 精确筛选（MacCMS ids= 参数），在 SQL 分页之前生效。
	IDs []string `json:"ids"`
	// IDPrefix 只返回 ID 以该前缀开头的作品；ExcludeIDPrefixes 排除 ID 以其中任一前缀开头的作品（按来源拆分或暂停输出）。
	IDPrefix          string   `json:"-"`
	ExcludeIDPrefixes []string `json:"-"`
}

// BookRow 为 xjmh_book 扫描行（内部使用）。
type BookRow struct {
	ID           string
	Type         string
	Title        string
	ChapterCount int64
	ReadCount    string
	Score        string
	VipFree      bool
	SourceStatus int64
	CategoryID   string
	CategoryIDs  json.RawMessage
	CoverURL     string
	UpdateTime   string
}

// MangaBookListResponse 对齐 MacCMS 模型 listData / 采集 manga_json 所期望的远程 JSON：page、pagecount、limit、total、list。
type MangaBookListResponse struct {
	Code      int            `json:"code"`
	Msg       string         `json:"msg"`
	Page      int            `json:"page"`
	Pagecount int            `json:"pagecount"`
	Limit     int            `json:"limit"`
	Total     int64          `json:"total"`
	List      []MangaFeedRow `json:"list"`
}

// MangaFeedRow 对齐 MacCMS 漫画采集字段（与 Collect::manga_xml 中 array_data 项一致，便于绑定入库）。
type MangaFeedRow struct {
	MangaID         string `json:"manga_id"`
	MangaName       string `json:"manga_name"`
	MangaSub        string `json:"manga_sub,omitempty"`
	MangaRemarks    string `json:"manga_remarks,omitempty"`
	TypeID          string `json:"type_id"`
	TypeName        string `json:"type_name,omitempty"`
	MangaPic        string `json:"manga_pic,omitempty"`
	MangaLang       string `json:"manga_lang,omitempty"`
	MangaArea       string `json:"manga_area,omitempty"`
	MangaYear       string `json:"manga_year,omitempty"`
	MangaSerial     string `json:"manga_serial,omitempty"`
	MangaAuthor     string `json:"manga_author,omitempty"`
	MangaArtist     string `json:"manga_artist,omitempty"`
	MangaContent    string `json:"manga_content,omitempty"`
	MangaStatus     int    `json:"manga_status,omitempty"`
	MangaTime       string `json:"manga_time,omitempty"`
	MangaTotal      int    `json:"manga_total,omitempty"`
	MangaIsend      int    `json:"manga_isend,omitempty"`
	MangaPlayFrom   string `json:"manga_play_from,omitempty"`
	MangaPlayURL    string `json:"manga_play_url,omitempty"`
	MangaPlayServer string `json:"manga_play_server,omitempty"`
	MangaPlayNote   string `json:"manga_play_note,omitempty"`
}

// ArtBookListResponse 对齐 MacCMS 文章采集 art_json 的 list 分页结构（小说 type=novel 时使用）。
type ArtBookListResponse struct {
	Code      int          `json:"code"`
	Msg       string       `json:"msg"`
	Page      int          `json:"page"`
	Pagecount int          `json:"pagecount"`
	Limit     int          `json:"limit"`
	Total     int64        `json:"total"`
	List      []ArtFeedRow `json:"list"`
}

// ArtFeedRow 对齐 MacCMS 文章采集字段（站外入库 / 采集 art_data 常用项）。
type ArtFeedRow struct {
	ArtID      string `json:"art_id,omitempty"`
	ArtName    string `json:"art_name"`
	TypeID     string `json:"type_id"`
	TypeName   string `json:"type_name,omitempty"`
	ArtEn      string `json:"art_en,omitempty"`
	ArtPic     string `json:"art_pic,omitempty"`
	ArtBlurb   string `json:"art_blurb,omitempty"`
	ArtRemarks string `json:"art_remarks,omitempty"`
	ArtAuthor  string `json:"art_author,omitempty"`
	ArtFrom    string `json:"art_from,omitempty"`
	ArtScore   string `json:"art_score,omitempty"`
	ArtContent string `json:"art_content,omitempty"`
	ArtTitle   string `json:"art_title,omitempty"`
	ArtNote    string `json:"art_note,omitempty"`
	ArtTime    string `json:"art_time,omitempty"`
}

type ChapterSearchRequest struct {
	Type     string `json:"type"`
	BookID   string `json:"book_id"`
	Page     int    `json:"page"`
	PageSize int    `json:"pageSize"`
}

// ChapterRow 为 xjmh_chapter 扫描行（内部使用）。
type ChapterRow struct {
	ID            string
	Type          string
	BookID        string
	ChapterName   string
	Sequence      int64
	Sort          int64
	CoverURL      string
	Content       string
	SourceContent string
	FreeFlag      bool
	VipFree       bool
	Free          bool
	NeedGold      int64
	Score         string
	Flag          string
	Fill          string
	Golds         int64
}

// ChapterMangaFeedResponse 章节分页 + MacCMS 漫画播放串（manga_play_from / manga_play_url），便于直接写入 receive 或二次组装。
type ChapterMangaFeedResponse struct {
	Code            int                   `json:"code"`
	Msg             string                `json:"msg"`
	Page            int                   `json:"page"`
	Pagecount       int                   `json:"pagecount"`
	Limit           int                   `json:"limit"`
	Total           int64                 `json:"total"`
	MangaID         string                `json:"manga_id"`
	MangaPlayFrom   string                `json:"manga_play_from"`
	MangaPlayURL    string                `json:"manga_play_url"`
	MangaPlayServer string                `json:"manga_play_server,omitempty"`
	MangaPlayNote   string                `json:"manga_play_note,omitempty"`
	List            []ChapterMangaFeedRow `json:"list"`
}

// ChapterMangaFeedRow 单章字段，命名贴近 manga 模块；同时保留 spider 侧 content 路径供 /files 拉取。
type ChapterMangaFeedRow struct {
	MangaChapterID      string `json:"manga_chapter_id"`
	MangaChapterName    string `json:"manga_chapter_name"`
	Sort                int64  `json:"sort"`
	Sequence            int64  `json:"sequence"`
	MangaChapterPic     string `json:"manga_chapter_pic,omitempty"`
	MangaChapterContent string `json:"manga_chapter_content,omitempty"`
}

type ErrorResponse struct {
	Code int    `json:"code"`
	Msg  string `json:"msg"`
}

// ProvideClassRow 为 MacCMS provide 接口中的 class 行。
type ProvideClassRow struct {
	TypeID   string `json:"type_id"`
	TypePID  string `json:"type_pid"`
	TypeName string `json:"type_name"`
}

// ProvideVodRow 为 /api.php/provide/vod 的 list/detail 行（MacCMS 视频采集字段）。
type ProvideVodRow struct {
	VodID         string `json:"vod_id"`
	VodName       string `json:"vod_name"`
	TypeID        string `json:"type_id"`
	TypeName      string `json:"type_name,omitempty"`
	VodEn         string `json:"vod_en,omitempty"`
	VodTime       string `json:"vod_time,omitempty"`
	VodRemarks    string `json:"vod_remarks,omitempty"`
	VodPic        string `json:"vod_pic,omitempty"`
	VodPlayFrom   string `json:"vod_play_from,omitempty"`
	VodPlayServer string `json:"vod_play_server,omitempty"`
	VodPlayNote   string `json:"vod_play_note,omitempty"`
	VodPlayURL    string `json:"vod_play_url,omitempty"`
	// VodContent / VodTag 即使为空也输出：MacCMS 新增入库时缺少这两个字段会中断整页采集。
	VodContent  string `json:"vod_content"`
	VodActor    string `json:"vod_actor,omitempty"`
	VodTag      string `json:"vod_tag"`
	VodScore    string `json:"vod_score,omitempty"`
	VodDuration string `json:"vod_duration,omitempty"`
	VodSerial   string `json:"vod_serial,omitempty"`
	VodTotal    int    `json:"vod_total,omitempty"`
	VodIsend    int    `json:"vod_isend"`
}

// DramaMeta 为 xjmh_drama_meta 行。
type DramaMeta struct {
	Description string
	Tags        string
	Actors      string
	Duration    string
}

// BookRowToProvideVod 将短剧（type=drama）作品行转为 MacCMS vod list 项。
func BookRowToProvideVod(b BookRow, playFrom string) ProvideVodRow {
	isEnd := 0
	if b.SourceStatus == 1 {
		isEnd = 1
	}
	return ProvideVodRow{
		VodID:       b.ID,
		VodName:     b.Title,
		TypeID:      strings.TrimSpace(b.CategoryID),
		VodEn:       b.ID,
		VodTime:     macTimeFromRFC3339(b.UpdateTime),
		VodRemarks:  DramaRemarks(b.ChapterCount, b.SourceStatus),
		VodPic:      b.CoverURL,
		VodPlayFrom: playFrom,
		VodScore:    strings.TrimSpace(b.Score),
		VodSerial:   fmt.Sprintf("%d", b.ChapterCount),
		VodTotal:    int(b.ChapterCount),
		VodIsend:    isEnd,
	}
}

// DramaRemarks 生成 vod_remarks：单集完结为「正片」，完结为「全N集」，连载为「更新至N集」。
func DramaRemarks(episodes, sourceStatus int64) string {
	switch {
	case sourceStatus == 1 && episodes <= 1:
		return "正片"
	case sourceStatus == 1:
		return fmt.Sprintf("全%d集", episodes)
	default:
		return fmt.Sprintf("更新至%d集", episodes)
	}
}

// DramaAvailableRemarks 按实际可播放集数生成 vod_remarks：可播集数少于源站集数（付费 / 无播放地址的剧集不输出）时
// 标为「更新至N集」，避免「全N集」与播放列表集数不符；可播集数不少于源站集数时按可播集数、没有可播剧集时按源站集数走 DramaRemarks。
func DramaAvailableRemarks(available, total, sourceStatus int64) string {
	if available <= 0 {
		return DramaRemarks(total, sourceStatus)
	}
	if available >= total {
		return DramaRemarks(available, sourceStatus)
	}
	return fmt.Sprintf("更新至%d集", available)
}

// VodPlayURLEpisodes 统计单播放组 vod_play_url 的集数（# 分隔，空段不计）。
func VodPlayURLEpisodes(playURL string) int64 {
	var n int64
	for _, part := range strings.Split(playURL, "#") {
		if strings.TrimSpace(part) != "" {
			n++
		}
	}
	return n
}

// BuildVodPlayURL 按 MacCMS 规则拼接单播放组 vod_play_url：多集以 # 分隔，标题与地址以 $ 连接。
// playURL 返回剧集的播放地址，为空时跳过该集（没有可播放地址的剧集不输出）。
func BuildVodPlayURL(rows []ChapterRow, playURL func(ChapterRow) string) string {
	parts := make([]string, 0, len(rows))
	for i, r := range rows {
		u := strings.TrimSpace(playURL(r))
		if u == "" {
			continue
		}
		title := sanitizeMangaEpisodeTitle(r.ChapterName)
		if title == "" {
			title = fmt.Sprintf("第%d集", i+1)
		}
		parts = append(parts, title+"$"+u)
	}
	return strings.Join(parts, "#")
}

// ProvideArtRow 为 /api.php/provide/art 的 list/detail 行。
type ProvideArtRow struct {
	ArtID      string `json:"art_id"`
	ArtName    string `json:"art_name"`
	TypeID     string `json:"type_id"`
	TypeName   string `json:"type_name,omitempty"`
	ArtEn      string `json:"art_en,omitempty"`
	ArtTime    string `json:"art_time,omitempty"`
	ArtAuthor  string `json:"art_author,omitempty"`
	ArtFrom    string `json:"art_from,omitempty"`
	ArtRemarks string `json:"art_remarks,omitempty"`
	ArtBlurb   string `json:"art_blurb,omitempty"`
	ArtScore   string `json:"art_score,omitempty"`
	ArtPic     string `json:"art_pic,omitempty"`
	ArtContent string `json:"art_content,omitempty"`
	ArtTitle   string `json:"art_title,omitempty"`
	ArtNote    string `json:"art_note,omitempty"`
}

// ProvideListResponse 兼容 MacCMS provide/list 与 provide/detail 的分页结构。
type ProvideListResponse[T any] struct {
	Code      int               `json:"code"`
	Msg       string            `json:"msg"`
	Page      int               `json:"page"`
	Pagecount int               `json:"pagecount"`
	Limit     int               `json:"limit"`
	Total     int64             `json:"total"`
	List      []T               `json:"list"`
	Class     []ProvideClassRow `json:"class,omitempty"`
}

// BookRowToMangaFeed 将本地 book 行转为 MacCMS 漫画 list 项。
func BookRowToMangaFeed(b BookRow) MangaFeedRow {
	serial := "连载"
	isEnd := 0
	if b.SourceStatus == 1 {
		serial = "已完结"
		isEnd = 1
	}
	// 只保留章节数：源站阅读数是写死的，与 MacCMS 端真实统计的阅读次数对不上。
	remarks := fmt.Sprintf("共%d话", b.ChapterCount)
	mt := macTimeFromRFC3339(b.UpdateTime)
	return MangaFeedRow{
		MangaID:      b.ID,
		MangaName:    b.Title,
		MangaRemarks: remarks,
		TypeID:       strings.TrimSpace(b.CategoryID),
		MangaPic:     b.CoverURL,
		MangaSerial:  serial,
		MangaStatus:  1,
		MangaTime:    mt,
		MangaTotal:   int(b.ChapterCount),
		MangaIsend:   isEnd,
	}
}

func CategoryClassToProvideClass(c CategoryClassRow) ProvideClassRow {
	pid := strings.TrimSpace(c.TypePID)
	if pid == "" {
		pid = "0"
	}
	return ProvideClassRow{
		TypeID:   strings.TrimSpace(c.TypeID),
		TypePID:  pid,
		TypeName: strings.TrimSpace(c.TypeName),
	}
}

func MangaFeedToProvideVodRow(m MangaFeedRow) ProvideVodRow {
	return ProvideVodRow{
		VodID:      strings.TrimSpace(m.MangaID),
		VodName:    strings.TrimSpace(m.MangaName),
		TypeID:     strings.TrimSpace(m.TypeID),
		TypeName:   strings.TrimSpace(m.TypeName),
		VodEn:      strings.TrimSpace(m.MangaID),
		VodTime:    strings.TrimSpace(m.MangaTime),
		VodRemarks: strings.TrimSpace(m.MangaRemarks),
		VodPic:     strings.TrimSpace(m.MangaPic),
		VodContent: strings.TrimSpace(m.MangaContent),
	}
}

func ArtFeedToProvideArtRow(a ArtFeedRow) ProvideArtRow {
	return ProvideArtRow{
		ArtID:      strings.TrimSpace(a.ArtID),
		ArtName:    strings.TrimSpace(a.ArtName),
		TypeID:     strings.TrimSpace(a.TypeID),
		TypeName:   strings.TrimSpace(a.TypeName),
		ArtEn:      strings.TrimSpace(a.ArtEn),
		ArtTime:    strings.TrimSpace(a.ArtTime),
		ArtAuthor:  strings.TrimSpace(a.ArtAuthor),
		ArtFrom:    strings.TrimSpace(a.ArtFrom),
		ArtRemarks: strings.TrimSpace(a.ArtRemarks),
		ArtBlurb:   strings.TrimSpace(a.ArtBlurb),
		ArtScore:   strings.TrimSpace(a.ArtScore),
		ArtPic:     strings.TrimSpace(a.ArtPic),
		ArtContent: strings.TrimSpace(a.ArtContent),
		ArtTitle:   strings.TrimSpace(a.ArtTitle),
		ArtNote:    strings.TrimSpace(a.ArtNote),
	}
}

// BookRowToArtFeed 将本地 book 行转为 MacCMS 文章 list 项（小说）。
func BookRowToArtFeed(b BookRow) ArtFeedRow {
	// 只保留章节数：源站阅读数是写死的，与 MacCMS 端真实统计的阅读次数对不上。
	// 不输出 art_blurb：留空时 MacCMS 采集会自动截取正文前 100 字作为简介。
	remarks := fmt.Sprintf("共%d章", b.ChapterCount)
	return ArtFeedRow{
		ArtID:      b.ID,
		ArtName:    b.Title,
		ArtEn:      b.ID,
		TypeID:     strings.TrimSpace(b.CategoryID),
		ArtPic:     b.CoverURL,
		ArtRemarks: remarks,
		ArtFrom:    "maccms_spider",
		ArtScore:   strings.TrimSpace(b.Score),
		ArtTime:    macTimeFromRFC3339(b.UpdateTime),
	}
}

const artPartSeparator = "$$$"

// BuildArtDetailFromChapters 将小说章节拼成 MacCMS art_data 所需的 art_title / art_note / art_content（$$$ 分隔）。
func BuildArtDetailFromChapters(chapters []ChapterRow, bodies []string) (title, note, content string) {
	if len(chapters) == 0 {
		return "", "", ""
	}
	if len(bodies) < len(chapters) {
		bodies = append(bodies, make([]string, len(chapters)-len(bodies))...)
	}
	titles := make([]string, 0, len(chapters))
	notes := make([]string, 0, len(chapters))
	contents := make([]string, 0, len(chapters))
	for i, ch := range chapters {
		t := sanitizeArtSegment(ch.ChapterName)
		if t == "" {
			t = fmt.Sprintf("第%d章", i+1)
		}
		titles = append(titles, t)
		notes = append(notes, sanitizeArtSegment(ch.Score))
		contents = append(contents, sanitizeArtSegment(bodies[i]))
	}
	return strings.Join(titles, artPartSeparator), strings.Join(notes, artPartSeparator), strings.Join(contents, artPartSeparator)
}

// LeadingContiguousChapters 只保留从首章起 sequence 连续的章节。
// 源站通常只免费开放前若干章，外加末尾零散的免费章（评论占位、卷简介、作者公告等），
// 全部输出会让 MacCMS 阅读器从「第9章」直接跳到「第2443章」，因此在第一个断档处截断。
// 任一章节缺少 sequence（<=0）时无法判断连续性，原样返回。
func LeadingContiguousChapters(chapters []ChapterRow) []ChapterRow {
	for _, ch := range chapters {
		if ch.Sequence <= 0 {
			return chapters
		}
	}
	for i := 1; i < len(chapters); i++ {
		if chapters[i].Sequence != chapters[i-1].Sequence+1 {
			return chapters[:i]
		}
	}
	return chapters
}

// novelPlaceholderMarkers 为源站占位/公告章节的特征文案（无正文，只提示读者跳过或求票请假）。
var novelPlaceholderMarkers = []string{"本章节暂时没有内容", "无须理会", "正在手打中", "月票", "请假", "新书已发"}

// novelPlaceholderMaxRunes 占位章节去标签、去空白后的最大字数；正常章节远超此长度，避免误删含上述字样的正文。
const novelPlaceholderMaxRunes = 300

var htmlTagPattern = regexp.MustCompile(`<[^>]*>`)

// IsNovelPlaceholderBody 判断章节正文是否为源站占位/公告（短且含特征文案）。
func IsNovelPlaceholderBody(body string) bool {
	text := htmlTagPattern.ReplaceAllString(body, "")
	text = strings.Join(strings.Fields(text), "")
	if utf8.RuneCountInString(text) > novelPlaceholderMaxRunes {
		return false
	}
	for _, m := range novelPlaceholderMarkers {
		if strings.Contains(text, m) {
			return true
		}
	}
	return false
}

func sanitizeArtSegment(s string) string {
	s = strings.ReplaceAll(s, artPartSeparator, " ")
	return strings.TrimSpace(s)
}

func macTimeFromRFC3339(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return time.Now().Format("2006-01-02 15:04:05")
	}
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		return time.Now().Format("2006-01-02 15:04:05")
	}
	return t.Format("2006-01-02 15:04:05")
}

// comicChapterContentToMaccmsPlayPart turns comic xjmh_chapter.content (imageList JSON) into the
// string MacCMS expects after "title$" in manga_play_url: comma-separated image URLs.
// See maccms10 template/default/html/manga/play.html: explode(',', $mangaEp['url']).
// If content is not comic JSON, it is returned unchanged (e.g. already comma-separated URLs).
func comicChapterContentToMaccmsPlayPart(typ, content string) string {
	content = strings.TrimSpace(content)
	if content == "" {
		return ""
	}
	if typ != "" && typ != "comic" {
		return content
	}
	if typ == "" && !strings.HasPrefix(content, "{") {
		return content
	}
	var wrapper struct {
		Data []json.RawMessage `json:"data"`
	}
	if err := json.Unmarshal([]byte(content), &wrapper); err != nil || len(wrapper.Data) == 0 {
		return content
	}
	var urls []string
	for _, raw := range wrapper.Data {
		var m map[string]interface{}
		if err := json.Unmarshal(raw, &m); err != nil {
			continue
		}
		img, _ := m["image"].(string)
		img = strings.TrimSpace(img)
		if img != "" {
			urls = append(urls, img)
			continue
		}
		iu, _ := m["image_url"].(string)
		iu = strings.TrimSpace(iu)
		if iu != "" {
			urls = append(urls, iu)
		}
	}
	if len(urls) == 0 {
		return content
	}
	return strings.Join(urls, ",")
}

// BuildMangaPlayURL 按 MacCMS 规则拼接单播放组的 url：多集以 # 分隔，标题与地址以 $ 连接。
func BuildMangaPlayURL(rows []ChapterRow) (from string, playURL string, server string, note string) {
	from = "maccms_spider"
	server = "no"
	note = ""
	if len(rows) == 0 {
		return from, "", server, note
	}
	parts := make([]string, 0, len(rows))
	for _, r := range rows {
		title := sanitizeMangaEpisodeTitle(r.ChapterName)
		u := strings.TrimSpace(r.Content)
		u = comicChapterContentToMaccmsPlayPart(r.Type, u)
		if title == "" {
			title = "episode"
		}
		parts = append(parts, title+"$"+u)
	}
	return from, strings.Join(parts, "#"), server, note
}

func sanitizeMangaEpisodeTitle(s string) string {
	s = strings.TrimSpace(s)
	s = strings.ReplaceAll(s, "#", " ")
	s = strings.ReplaceAll(s, "$", " ")
	return s
}

func ChapterRowToMangaFeedRow(r ChapterRow) ChapterMangaFeedRow {
	return ChapterMangaFeedRow{
		MangaChapterID:      r.ID,
		MangaChapterName:    r.ChapterName,
		Sort:                r.Sort,
		Sequence:            r.Sequence,
		MangaChapterPic:     r.CoverURL,
		MangaChapterContent: r.Content,
	}
}

// BookSearchOutput 为作品查询结果：comic 走 Manga，novel 走 Art，drama 走 Vod。
type BookSearchOutput struct {
	Manga *MangaBookListResponse
	Art   *ArtBookListResponse
	Vod   *ProvideListResponse[ProvideVodRow]
}
