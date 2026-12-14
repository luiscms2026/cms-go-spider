package spider

import (
	"bufio"
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"

	"maccms_spider/internal/article"
	"maccms_spider/internal/config"
	"maccms_spider/internal/dramaplay"
	"maccms_spider/internal/storage"
)

// HuangguoTagsDramaResolver 为黄果短剧官网（huangguo.com）剧集播放引用的解析器名称。
const HuangguoTagsDramaResolver = "huangguo_tags"

// HuangguoTagsIDPrefix 区分黄果短剧官网的作品/剧集/分类 ID；OpenAPI 据此把该站内容单独输出到 /api/provide/huangguo/vod。
const HuangguoTagsIDPrefix = dramaplay.HuangguoTagsIDPrefix

// huangguoTagsBlockedActors 为与真实明星同名的演员署名（AI 生成内容疑似深度伪造真人），始终不采集。
var huangguoTagsBlockedActors = []string{"倪妮"}

// HuangguoTagsDramaService 采集黄果短剧官网（Next.js 站点）标签页中的作品：列表页与详情页的数据均来自页面内嵌的
// RSC 数据（self.__next_f），详情页给出简介与官网开放剧集的 m3u8 路径；m3u8 地址不带签名，剧集保存播放引用，
// 播放时按配置的接口域名拼出地址，站点更换线路时只需修改配置。
type HuangguoTagsDramaService struct {
	*Service
	get      article.Getter
	tags     []huangguoTag
	maxPages int
	imageURL string
}

// huangguoTag 为一个标签页：Origin 为站点地址，Path 为 /tags/{slug}。
type huangguoTag struct {
	Origin string
	Path   string
	Slug   string
}

// HuangguoTags 校验并解析标签页地址。
func HuangguoTags(cfg config.HuangguoTagsDramaConfig) ([]huangguoTag, error) {
	var out []huangguoTag
	seen := map[string]bool{}
	for _, raw := range cfg.URLs {
		if strings.TrimSpace(raw) == "" {
			continue
		}
		norm, err := article.Normalize(raw)
		if err != nil {
			return nil, fmt.Errorf("api.drama.huangguo_tags.urls: %w", err)
		}
		u, _ := url.Parse(norm)
		path := "/" + strings.Trim(u.Path, "/")
		slug, ok := strings.CutPrefix(path, "/tags/")
		if !ok || slug == "" || strings.Contains(slug, "/") {
			return nil, fmt.Errorf("api.drama.huangguo_tags.urls: %s 不是标签页地址（/tags/{标签}）", raw)
		}
		if huangguoBlocked(slug) {
			return nil, fmt.Errorf("api.drama.huangguo_tags.urls: %s 为真实人物深度伪造内容，不支持采集", raw)
		}
		tag := huangguoTag{Origin: u.Scheme + "://" + u.Host, Path: path, Slug: slug}
		if !seen[tag.Origin+tag.Path] {
			seen[tag.Origin+tag.Path] = true
			out = append(out, tag)
		}
	}
	return out, nil
}

// NewHuangguoTagsDramaService 组合数据库、页面抓取器（遵守 robots.txt 与抓取间隔）和短剧配置。
func NewHuangguoTagsDramaService(db *sql.DB, getter article.Getter, cfg config.SpiderConfig, drama config.DramaConfig) (*HuangguoTagsDramaService, error) {
	tags, err := HuangguoTags(drama.HuangguoTags)
	if err != nil {
		return nil, err
	}
	imageURL, err := article.Normalize(drama.HuangguoTags.ImageURL)
	if err != nil {
		return nil, fmt.Errorf("api.drama.huangguo_tags.image_url: %w", err)
	}
	maxPages := drama.HuangguoTags.MaxPages
	if maxPages <= 0 {
		maxPages = huangguoMaxPages
	}
	s := &HuangguoTagsDramaService{
		Service:  NewService(db, nil, cfg),
		get:      getter,
		tags:     tags,
		maxPages: maxPages,
		imageURL: strings.TrimRight(imageURL, "/"),
	}
	s.SetDramaConfig(drama)
	return s, nil
}

// Start 执行一轮完整采集：每部作品都抓取详情页。
func (s *HuangguoTagsDramaService) Start(ctx context.Context) error {
	return s.runExclusive(ctx, "完整", func(ctx context.Context) error { return s.start(ctx, false) })
}

// StartIncremental 执行一轮增量采集：本地已有且集数未变的作品不再抓取详情页。
func (s *HuangguoTagsDramaService) StartIncremental(ctx context.Context) error {
	return s.runExclusive(ctx, "增量", func(ctx context.Context) error { return s.start(ctx, true) })
}

// CollectOne 实现 HTTP /collect：按 book_id 单部采集暂不支持。
func (s *HuangguoTagsDramaService) CollectOne(context.Context, string, string, string) error {
	return fmt.Errorf("single collect is not supported for huangguo_tags source")
}

func (s *HuangguoTagsDramaService) start(ctx context.Context, incremental bool) error {
	mode := "完整"
	if incremental {
		mode = "增量"
	}
	if err := s.insertLog(ctx, fmt.Sprintf("采集服务启动：mode=%s source=huangguo_tags", mode), 1); err != nil {
		return err
	}
	// 同一作品可能出现在多个标签中，每轮只处理一次，分类记为首个出现的标签。
	done := map[string]bool{}
	for i, tag := range s.tags {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := s.collectTag(ctx, tag, i, incremental, done); err != nil {
			if logErr := s.insertLog(ctx, fmt.Sprintf("黄果官网标签采集失败：tag=%s err=%v", tag.Path, err), 2); logErr != nil {
				return logErr
			}
		}
	}
	return s.insertLog(ctx, fmt.Sprintf("采集服务完成一轮采集：mode=%s source=huangguo_tags", mode), 1)
}

func (s *HuangguoTagsDramaService) collectTag(ctx context.Context, tag huangguoTag, index int, incremental bool, done map[string]bool) error {
	printCollectLog("黄果官网标签采集开始：tag=%s", tag.Path)
	categoryID := huangguoTagsCategoryID(tag.Slug)
	seen, saved, skipped := 0, 0, 0
	categorySaved := false
	for page := 1; page <= s.maxPages; page++ {
		if err := ctx.Err(); err != nil {
			return err
		}
		target := tag.Origin + tag.Path
		if page > 1 {
			target = fmt.Sprintf("%s?page=%d", target, page)
		}
		html, _, err := s.get.Get(ctx, target)
		if err != nil {
			if page == 1 {
				return err
			}
			printCollectError("黄果官网列表页失败：tag=%s page=%d err=%v", tag.Path, page, err)
			break
		}
		list, err := parseHuangguoTagPage(html)
		if err != nil {
			return err
		}
		if !categorySaved {
			name := strings.TrimSpace(list.Title)
			if name == "" {
				name = tag.Slug
			}
			if err := s.saveDramaCategory(ctx, categoryID, name, 4000+index); err != nil {
				return err
			}
			categorySaved = true
		}
		fresh := 0
		for _, video := range list.Videos {
			if err := ctx.Err(); err != nil {
				return err
			}
			if video.ID == "" || video.SeoSlug == "" || done[video.ID] {
				continue
			}
			done[video.ID] = true
			fresh++
			seen++
			if incremental && s.huangguoTagsUnchanged(ctx, video) {
				skipped++
				continue
			}
			if s.collectHuangguoTagsVideo(ctx, tag, categoryID, video) {
				saved++
			}
		}
		printCollectLog("黄果官网列表页完成：tag=%s page=%d videos=%d", tag.Path, page, fresh)
		if !list.HasNext || len(list.Videos) == 0 {
			break
		}
	}
	printCollectLog("黄果官网标签采集完成：tag=%s videos=%d saved=%d unchanged=%d", tag.Path, seen, saved, skipped)
	return nil
}

// huangguoTagsUnchanged 报告本地是否已有该作品且集数未变（增量采集据此跳过详情页）。
func (s *HuangguoTagsDramaService) huangguoTagsUnchanged(ctx context.Context, video huangguoVideo) bool {
	state, err := s.localBookState(ctx, dramaType, HuangguoTagsIDPrefix+video.ID)
	return err == nil && state.exists && state.chapterCount == video.episodeCount()
}

// collectHuangguoTagsVideo 抓取详情页取得简介与开放剧集后保存；详情页失败时不保存，避免简介缺失时漏过关键词过滤。
func (s *HuangguoTagsDramaService) collectHuangguoTagsVideo(ctx context.Context, tag huangguoTag, categoryID string, video huangguoVideo) bool {
	html, _, err := s.get.Get(ctx, tag.Origin+"/videos/"+url.PathEscape(video.SeoSlug))
	if err != nil {
		printCollectError("黄果官网详情页失败：id=%s slug=%s err=%v", video.ID, video.SeoSlug, err)
		return false
	}
	detail, err := parseHuangguoVideoPage(html)
	if err != nil {
		printCollectError("黄果官网详情页解析失败：id=%s slug=%s err=%v", video.ID, video.SeoSlug, err)
		return false
	}
	if detail.ID != "" && detail.ID != video.ID {
		printCollectError("黄果官网详情页与列表不一致：id=%s detail_id=%s", video.ID, detail.ID)
		return false
	}
	return s.saveHuangguoTagsVideo(ctx, categoryID, video, detail)
}

func (s *HuangguoTagsDramaService) saveHuangguoTagsVideo(ctx context.Context, categoryID string, video, detail huangguoVideo) bool {
	title := huangguoTagsTitle(firstNonEmpty(detail.Title, video.Title))
	tags := detail.tagNames()
	if len(tags) == 0 {
		tags = video.tagNames()
	}
	actors := detail.Actors
	if len(actors) == 0 {
		actors = video.Actors
	}
	texts := append(append([]string{title, detail.Description}, tags...), actors...)
	if kw := huangguoRealPerson(texts...); kw != "" {
		printCollectLog("黄果官网跳过：id=%s reason=real_person keyword=%s", video.ID, kw)
		return false
	}
	if kw := huangguoTagsBlockedActor(actors); kw != "" {
		printCollectLog("黄果官网跳过：id=%s reason=real_person actor=%s", video.ID, kw)
		return false
	}
	for _, t := range tags {
		if huangguoBlocked(t) {
			printCollectLog("黄果官网跳过：id=%s reason=deepfake_tag tag=%s", video.ID, t)
			return false
		}
	}
	if kw := s.dramaFilter.match(texts...); kw != "" {
		printCollectLog("黄果官网跳过：id=%s reason=exclude_keyword keyword=%s", video.ID, kw)
		return false
	}
	// 只保存官网开放（带 m3u8 地址）的剧集；付费剧集详情页不给地址。
	var episodes []huangguoEpisode
	for _, ep := range detail.Episodes {
		if ep.Episode > 0 && huangguoTagsValidPath(ep.URL) {
			episodes = append(episodes, ep)
		}
	}
	if len(episodes) == 0 {
		printCollectLog("黄果官网跳过：id=%s reason=no_free_episode", video.ID)
		return false
	}
	bookID := HuangguoTagsIDPrefix + video.ID
	status := 0
	if firstNonEmpty(detail.Status, video.Status) == "completed" {
		status = 1
	}
	cover := firstNonEmpty(detail.Cover, video.Cover)
	if cover != "" && !strings.HasPrefix(cover, "http://") && !strings.HasPrefix(cover, "https://") {
		cover = s.imageURL + "/" + strings.TrimLeft(cover, "/")
	}
	total := max(video.episodeCount(), detail.episodeCount())
	if err := s.saveDramaBook(ctx, dramaBook{
		ID:           bookID,
		Title:        title,
		ChapterCount: total,
		SourceStatus: status,
		CategoryID:   categoryID,
		CategoryIDs:  []string{categoryID},
		CoverURL:     cover,
		Description:  detail.Description,
		Tags:         tags,
		Actors:       actors,
		Duration:     huangguoTagsDuration(detail.PlayTime),
	}); err != nil {
		printCollectError("黄果官网保存失败：id=%s err=%v", video.ID, err)
		return false
	}
	for _, ep := range episodes {
		epTitle := fmt.Sprintf("第%d集", ep.Episode)
		if total == 1 {
			epTitle = "正片"
		}
		chapterID := fmt.Sprintf("%s%s_%d", HuangguoTagsIDPrefix, video.ID, ep.Episode)
		ref := dramaplay.Ref{Resolver: HuangguoTagsDramaResolver, ID: video.ID + "/" + strings.TrimLeft(ep.URL, "/"), Ep: ep.Episode}
		if err := s.saveDramaEpisode(ctx, bookID, chapterID, epTitle, ep.Episode, false, ref); err != nil {
			printCollectError("黄果官网剧集保存失败：id=%s ep=%d err=%v", video.ID, ep.Episode, err)
			return false
		}
	}
	return true
}

// huangguoTagsCategoryID 以标签生成分类 ID，例如 guoguonvshen → hgt_guoguonvshen。
func huangguoTagsCategoryID(slug string) string {
	return HuangguoTagsIDPrefix + slug
}

func huangguoTagsBlockedActor(actors []string) string {
	for _, actor := range actors {
		for _, name := range huangguoTagsBlockedActors {
			if strings.Contains(actor, name) {
				return name
			}
		}
	}
	return ""
}

// huangguoTagsTitleSuffixRe 匹配部分标题末尾附带的站点 SEO 后缀「 - 黄果短剧(huangguo.com)」。
var huangguoTagsTitleSuffixRe = regexp.MustCompile(`\s*[-–—|]\s*黄果短剧\s*[(（][^)）]*[)）]\s*$`)

func huangguoTagsTitle(title string) string {
	return strings.TrimSpace(huangguoTagsTitleSuffixRe.ReplaceAllString(strings.TrimSpace(title), ""))
}

// huangguoTagsDuration 把秒数格式化为 mm:ss（超过 1 小时为 h:mm:ss）。
func huangguoTagsDuration(seconds int) string {
	if seconds <= 0 {
		return ""
	}
	if seconds >= 3600 {
		return fmt.Sprintf("%d:%02d:%02d", seconds/3600, seconds%3600/60, seconds%60)
	}
	return fmt.Sprintf("%02d:%02d", seconds/60, seconds%60)
}

// huangguoTagsValidPath 校验详情页给出的 m3u8 相对路径，拒绝绝对地址与路径穿越。
func huangguoTagsValidPath(p string) bool {
	p = strings.TrimSpace(p)
	return p != "" && strings.HasSuffix(strings.ToLower(p), ".m3u8") && !strings.Contains(p, "://") &&
		!strings.Contains(p, "..") && !strings.ContainsAny(p, "?#\\")
}

// huangguoVideo 为页面内嵌数据中的作品（列表页卡片与详情页 initialVideo 字段相同，详情页多出简介与剧集）。
type huangguoVideo struct {
	ID               string            `json:"id"`
	SeoSlug          string            `json:"seoSlug"`
	Title            string            `json:"title"`
	Cover            string            `json:"cover"`
	Actors           []string          `json:"actors"`
	Status           string            `json:"status"`
	TotalEpisode     int               `json:"totalEpisode"`
	CurrentEpisode   int               `json:"currentEpisode"`
	FreeEpisodeCount int               `json:"freeEpisodeCount"`
	Description      string            `json:"description"`
	PlayTime         int               `json:"playTime"`
	Tags             []huangguoTagRef  `json:"tags"`
	Episodes         []huangguoEpisode `json:"episodes"`
}

type huangguoTagRef struct {
	Name    string `json:"name"`
	SeoSlug string `json:"seoSlug"`
}

type huangguoEpisode struct {
	Episode int    `json:"episode"`
	Title   string `json:"title"`
	URL     string `json:"url"`
}

// episodeCount 取总集数与已更新集数中较大者（连载中作品的 totalEpisode 可能小于 currentEpisode）。
func (v huangguoVideo) episodeCount() int {
	return max(v.TotalEpisode, v.CurrentEpisode, 1)
}

// tagNames 返回标签名，去掉站点自身的品牌标签「黄果原创」。
func (v huangguoVideo) tagNames() []string {
	var out []string
	for _, t := range v.Tags {
		if name := strings.TrimSpace(t.Name); name != "" && name != "黄果原创" {
			out = append(out, name)
		}
	}
	return out
}

// huangguoTagList 为标签页的列表组件属性。
type huangguoTagList struct {
	Title   string          `json:"title"`
	Path    string          `json:"path"`
	Videos  []huangguoVideo `json:"videos"`
	HasNext bool            `json:"hasNext"`
}

// parseHuangguoTagPage 从标签页内嵌数据中取出作品列表与是否有下一页。
func parseHuangguoTagPage(html string) (huangguoTagList, error) {
	var out huangguoTagList
	raw, err := findNextProps(html, "videos")
	if err != nil {
		return out, err
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return out, fmt.Errorf("parse tag list: %w", err)
	}
	return out, nil
}

// parseHuangguoVideoPage 从详情页内嵌数据中取出作品详情（initialVideo）。
func parseHuangguoVideoPage(html string) (huangguoVideo, error) {
	var out struct {
		InitialVideo *huangguoVideo `json:"initialVideo"`
	}
	raw, err := findNextProps(html, "initialVideo")
	if err != nil {
		return huangguoVideo{}, err
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return huangguoVideo{}, fmt.Errorf("parse video detail: %w", err)
	}
	if out.InitialVideo == nil {
		return huangguoVideo{}, fmt.Errorf("page has no video detail")
	}
	return *out.InitialVideo, nil
}

var nextFlightPushRe = regexp.MustCompile(`self\.__next_f\.push\(\[1,("(?:[^"\\]|\\.)*")\]\)`)
var nextFlightRowRe = regexp.MustCompile(`^[0-9a-f]+:`)

// findNextProps 拼接 Next.js RSC 数据（self.__next_f），逐行解析 JSON，返回第一个包含 key 的对象。
func findNextProps(html, key string) (json.RawMessage, error) {
	var flight strings.Builder
	for _, m := range nextFlightPushRe.FindAllStringSubmatch(html, -1) {
		var chunk string
		if err := json.Unmarshal([]byte(m[1]), &chunk); err == nil {
			flight.WriteString(chunk)
		}
	}
	if flight.Len() == 0 {
		return nil, fmt.Errorf("page has no next.js flight data")
	}
	sc := bufio.NewScanner(strings.NewReader(flight.String()))
	sc.Buffer(make([]byte, 0, 1<<20), 16<<20)
	for sc.Scan() {
		line := sc.Text()
		loc := nextFlightRowRe.FindStringIndex(line)
		if loc == nil {
			continue
		}
		body := line[loc[1]:]
		if !strings.Contains(body, `"`+key+`"`) {
			continue
		}
		var row any
		if err := json.Unmarshal([]byte(body), &row); err != nil {
			continue
		}
		if obj := findObjectWithKey(row, key); obj != nil {
			return json.Marshal(obj)
		}
	}
	if err := sc.Err(); err != nil {
		return nil, err
	}
	return nil, fmt.Errorf("page has no %q data", key)
}

func findObjectWithKey(v any, key string) map[string]any {
	switch t := v.(type) {
	case map[string]any:
		if _, ok := t[key]; ok {
			return t
		}
		for _, child := range t {
			if obj := findObjectWithKey(child, key); obj != nil {
				return obj
			}
		}
	case []any:
		for _, child := range t {
			if obj := findObjectWithKey(child, key); obj != nil {
				return obj
			}
		}
	}
	return nil
}

// huangguoImageXORKey 为黄果短剧官网图片混淆密钥（前端 JS 的 imgKey）：文件前 100 字节与密钥循环异或。
var huangguoImageXORKey = []byte("2019ysapp7527")

// PlainFetcher 以普通 GET 下载资源（不带 xjmh 的 origin/referer 等请求头，图片线路会拒绝其他站点来源）。
type PlainFetcher struct {
	Client    *http.Client
	UserAgent string
}

// Fetch 下载资源，超过 maxBytes 时报错。
func (f PlainFetcher) Fetch(ctx context.Context, sourceURL string, maxBytes int64) (storage.FetchResult, error) {
	if maxBytes <= 0 {
		maxBytes = 20 * 1024 * 1024
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimSpace(sourceURL), nil)
	if err != nil {
		return storage.FetchResult{}, err
	}
	if f.UserAgent != "" {
		req.Header.Set("User-Agent", f.UserAgent)
	}
	client := f.Client
	if client == nil {
		client = http.DefaultClient
	}
	resp, err := client.Do(req)
	if err != nil {
		return storage.FetchResult{}, err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxBytes+1))
	if err != nil {
		return storage.FetchResult{}, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return storage.FetchResult{}, fmt.Errorf("%s returned %s", sourceURL, resp.Status)
	}
	if int64(len(data)) > maxBytes {
		return storage.FetchResult{}, fmt.Errorf("%s exceeded max download size %d bytes", sourceURL, maxBytes)
	}
	return storage.FetchResult{Data: data, ContentType: resp.Header.Get("Content-Type"), FinalURL: resp.Request.URL.String()}, nil
}

// HuangguoImageFetcher 包装封面下载器，还原黄果短剧官网混淆的图片；其他图片原样返回。
type HuangguoImageFetcher struct {
	storage.Fetcher
}

// Fetch 下载图片，若数据不是可识别的图片且异或还原后是，则返回还原后的数据。
func (f HuangguoImageFetcher) Fetch(ctx context.Context, sourceURL string, maxBytes int64) (storage.FetchResult, error) {
	result, err := f.Fetcher.Fetch(ctx, sourceURL, maxBytes)
	if err != nil {
		return result, err
	}
	if decoded, contentType, ok := decodeHuangguoImage(result.Data); ok {
		result.Data = decoded
		result.ContentType = contentType
	}
	return result, nil
}

func decodeHuangguoImage(data []byte) ([]byte, string, bool) {
	if len(data) < 4 || imageContentType(data) != "" {
		return data, "", false
	}
	out := append([]byte(nil), data...)
	for i := 0; i < len(out) && i < 100; i++ {
		out[i] ^= huangguoImageXORKey[i%len(huangguoImageXORKey)]
	}
	contentType := imageContentType(out)
	if contentType == "" {
		return data, "", false
	}
	return out, contentType, true
}

func imageContentType(data []byte) string {
	switch {
	case bytes.HasPrefix(data, []byte{0xFF, 0xD8, 0xFF}):
		return "image/jpeg"
	case bytes.HasPrefix(data, []byte("\x89PNG")):
		return "image/png"
	case bytes.HasPrefix(data, []byte("GIF8")):
		return "image/gif"
	case len(data) >= 12 && bytes.HasPrefix(data, []byte("RIFF")) && string(data[8:12]) == "WEBP":
		return "image/webp"
	}
	return ""
}

// HuangguoTagsPlayResolver 按配置的接口域名拼出官网剧集的 m3u8 地址（地址不带签名，无需请求源站）。
type HuangguoTagsPlayResolver struct {
	mediaURL string
}

// NewHuangguoTagsPlayResolver 创建黄果短剧官网播放地址解析器。
func NewHuangguoTagsPlayResolver(mediaURL string) *HuangguoTagsPlayResolver {
	return &HuangguoTagsPlayResolver{mediaURL: strings.TrimRight(strings.TrimSpace(mediaURL), "/")}
}

// Resolve 由 Ref.ID（{作品 ID}/{m3u8 相对路径}）生成 {media_url}/officialWebsite/video/{作品 ID}/m3u8/{路径}。
func (r *HuangguoTagsPlayResolver) Resolve(_ context.Context, ref dramaplay.Ref) (string, error) {
	videoID, path, ok := strings.Cut(ref.ID, "/")
	if !ok || videoID == "" || !huangguoTagsValidPath(path) {
		return "", fmt.Errorf("invalid huangguo_tags ref: %q", ref.ID)
	}
	if r.mediaURL == "" {
		return "", fmt.Errorf("huangguo_tags media_url is not configured")
	}
	return r.mediaURL + "/officialWebsite/video/" + url.PathEscape(videoID) + "/m3u8/" + path, nil
}
