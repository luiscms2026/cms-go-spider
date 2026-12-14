package spider

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"html"
	"math"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"maccms_spider/internal/article"
	"maccms_spider/internal/config"
	"maccms_spider/internal/dramaplay"
)

// XyezyIDPrefix 区分星夜资源站的作品/剧集/分类 ID；OpenAPI 据此把该站内容单独输出到 /api/provide/xyezy/vod。
const XyezyIDPrefix = dramaplay.XyezyIDPrefix

// xyezyAPIPath 为 MacCMS 资源站的视频采集接口。
const xyezyAPIPath = "/api.php/provide/vod/"

// xyezyMinInterval 为两次接口请求的最小间隔：站点帮助页要求采集间隔不低于 5 秒。
const xyezyMinInterval = 5 * time.Second

// xyezyPlayFrom 为站点唯一的播放来源（M3U8 线路）。
const xyezyPlayFrom = "xyem3u8"

// xyezyBlockedKeywords 匹配始终不采集的分类与作品（与 exclude_keywords 无关）：疑似未成年人、
// 真实人物深度伪造（换脸）、偷拍与网曝等未经当事人同意传播的内容。分类名命中时整个分类跳过，
// 标题、标签或简介命中时跳过该作品。
var xyezyBlockedKeywords = []string{"萝莉", "幼女", "换脸", "偷拍", "偷窥", "网曝", "吃瓜", "迷奸", "下药"}

// XyezyDramaService 采集星夜资源站（MacCMS 资源站）的视频：经 /api.php/provide/vod/?ac=detail 分页获取作品详情
// （每页 30 部，含简介、标签与播放地址）。播放地址为固定 m3u8，直接保存在剧集 content 中原样输出。
type XyezyDramaService struct {
	*Service
	get      article.Getter
	apiURL   string
	maxPages int

	mu       sync.Mutex
	lastReq  time.Time
	lastRun  time.Time
	interval time.Duration
	sleep    func(context.Context, time.Duration) error
	now      func() time.Time
}

// XyezyAPIURL 校验站点地址并返回其采集接口地址。
func XyezyAPIURL(cfg config.XyezyDramaConfig) (string, error) {
	norm, err := article.Normalize(cfg.URL)
	if err != nil {
		return "", fmt.Errorf("api.drama.xyezy.url: %w", err)
	}
	u, _ := url.Parse(norm)
	return u.Scheme + "://" + u.Host + xyezyAPIPath, nil
}

// NewXyezyDramaService 组合数据库、页面抓取器（遵守 robots.txt）和短剧配置。
func NewXyezyDramaService(db *sql.DB, getter article.Getter, cfg config.SpiderConfig, drama config.DramaConfig) (*XyezyDramaService, error) {
	apiURL, err := XyezyAPIURL(drama.Xyezy)
	if err != nil {
		return nil, err
	}
	maxPages := drama.Xyezy.MaxPages
	if maxPages <= 0 {
		maxPages = math.MaxInt
	}
	s := &XyezyDramaService{
		Service:  NewService(db, nil, cfg),
		get:      getter,
		apiURL:   apiURL,
		maxPages: maxPages,
		interval: xyezyMinInterval,
		sleep:    sleepContext,
		now:      time.Now,
	}
	s.SetDramaConfig(drama)
	return s, nil
}

// Start 执行一轮完整采集：翻阅全部接口页。
func (s *XyezyDramaService) Start(ctx context.Context) error {
	return s.runExclusive(ctx, "完整", func(ctx context.Context) error { return s.start(ctx, false) })
}

// StartIncremental 执行一轮增量采集：只请求上一轮开始以来更新的作品（接口 h=小时数）；
// 进程内首轮没有上一轮时间，按完整采集处理。
func (s *XyezyDramaService) StartIncremental(ctx context.Context) error {
	return s.runExclusive(ctx, "增量", func(ctx context.Context) error { return s.start(ctx, true) })
}

// CollectOne 实现 HTTP /collect：按 book_id 单部采集暂不支持。
func (s *XyezyDramaService) CollectOne(context.Context, string, string, string) error {
	return fmt.Errorf("single collect is not supported for xyezy source")
}

func (s *XyezyDramaService) start(ctx context.Context, incremental bool) error {
	started := s.now()
	hours := 0
	if incremental && !s.lastRun.IsZero() {
		// 多取 1 小时，覆盖接口按整点小时计算与时钟误差。
		hours = int(math.Ceil(started.Sub(s.lastRun).Hours())) + 1
	}
	mode := "完整"
	if hours > 0 {
		mode = fmt.Sprintf("增量(h=%d)", hours)
	}
	if err := s.insertLog(ctx, fmt.Sprintf("采集服务启动：mode=%s source=xyezy", mode), 1); err != nil {
		return err
	}
	blocked, err := s.saveXyezyCategories(ctx)
	if err != nil {
		return err
	}
	if err := s.collectPages(ctx, hours, blocked); err != nil {
		return err
	}
	s.lastRun = started
	return s.insertLog(ctx, fmt.Sprintf("采集服务完成一轮采集：mode=%s source=xyezy", mode), 1)
}

// saveXyezyCategories 保存接口分类（ID 为 xye_{type_id}），返回不采集的分类。
func (s *XyezyDramaService) saveXyezyCategories(ctx context.Context) (map[int]bool, error) {
	var resp xyezyResponse
	if err := s.fetch(ctx, url.Values{"ac": {"list"}}, &resp); err != nil {
		return nil, fmt.Errorf("星夜资源分类获取失败：%w", err)
	}
	blocked := map[int]bool{}
	for i, c := range resp.Class {
		name := strings.TrimSpace(c.TypeName)
		if kw := xyezyBlocked(name); kw != "" {
			blocked[c.TypeID] = true
			printCollectLog("星夜资源跳过分类：type_id=%d name=%s keyword=%s", c.TypeID, name, kw)
			continue
		}
		if err := s.saveDramaCategory(ctx, xyezyCategoryID(c.TypeID), name, 5000+i); err != nil {
			return nil, err
		}
	}
	return blocked, nil
}

func (s *XyezyDramaService) collectPages(ctx context.Context, hours int, blocked map[int]bool) error {
	seen, saved := 0, 0
	for page := 1; page <= s.maxPages; page++ {
		if err := ctx.Err(); err != nil {
			return err
		}
		params := url.Values{"ac": {"detail"}, "pg": {strconv.Itoa(page)}}
		if hours > 0 {
			params.Set("h", strconv.Itoa(hours))
		}
		var resp xyezyResponse
		if err := s.fetch(ctx, params, &resp); err != nil {
			if page == 1 {
				return fmt.Errorf("星夜资源接口失败：%w", err)
			}
			printCollectError("星夜资源接口页失败：page=%d err=%v", page, err)
			break
		}
		for _, vod := range resp.List {
			if err := ctx.Err(); err != nil {
				return err
			}
			seen++
			if blocked[vod.TypeID] {
				continue
			}
			if s.saveXyezyVod(ctx, vod) {
				saved++
			}
		}
		printCollectLog("星夜资源接口页完成：page=%d/%d videos=%d", page, resp.PageCount, len(resp.List))
		if len(resp.List) == 0 || page >= resp.PageCount {
			break
		}
	}
	printCollectLog("星夜资源采集完成：videos=%d saved=%d", seen, saved)
	return nil
}

// fetch 请求采集接口并解析 JSON；两次请求至少间隔 xyezyMinInterval。
func (s *XyezyDramaService) fetch(ctx context.Context, params url.Values, out *xyezyResponse) error {
	s.mu.Lock()
	wait := s.interval - s.now().Sub(s.lastReq)
	s.mu.Unlock()
	if wait > 0 {
		if err := s.sleep(ctx, wait); err != nil {
			return err
		}
	}
	body, _, err := s.get.Get(ctx, s.apiURL+"?"+params.Encode())
	s.mu.Lock()
	s.lastReq = s.now()
	s.mu.Unlock()
	if err != nil {
		return err
	}
	if err := json.Unmarshal([]byte(body), out); err != nil {
		return fmt.Errorf("parse xyezy response: %w", err)
	}
	if out.Code != 1 {
		return fmt.Errorf("xyezy api returned code=%d msg=%s", out.Code, out.Msg)
	}
	return nil
}

func (s *XyezyDramaService) saveXyezyVod(ctx context.Context, vod xyezyVod) bool {
	if vod.ID <= 0 || strings.TrimSpace(vod.Name) == "" {
		return false
	}
	title := strings.TrimSpace(vod.Name)
	description := xyezyText(firstNonEmpty(strings.TrimSpace(vod.Content), strings.TrimSpace(vod.Blurb)))
	tags := splitXyezyList(vod.Tag)
	actors := splitXyezyList(vod.Actor)
	texts := append(append([]string{title, description}, tags...), actors...)
	if kw := xyezyBlocked(texts...); kw != "" {
		printCollectLog("星夜资源跳过：id=%d reason=blocked keyword=%s", vod.ID, kw)
		return false
	}
	if kw := huangguoRealPerson(texts...); kw != "" {
		printCollectLog("星夜资源跳过：id=%d reason=real_person keyword=%s", vod.ID, kw)
		return false
	}
	if kw := s.dramaFilter.match(texts...); kw != "" {
		printCollectLog("星夜资源跳过：id=%d reason=exclude_keyword keyword=%s", vod.ID, kw)
		return false
	}
	episodes := parseXyezyPlayURL(vod.PlayFrom, vod.PlayURL)
	if len(episodes) == 0 {
		printCollectLog("星夜资源跳过：id=%d reason=no_play_url", vod.ID)
		return false
	}
	bookID := fmt.Sprintf("%s%d", XyezyIDPrefix, vod.ID)
	categoryID := xyezyCategoryID(vod.TypeID)
	status := 0
	if int(vod.IsEnd) == 1 {
		status = 1
	}
	cover := strings.TrimSpace(vod.Pic)
	if !strings.HasPrefix(cover, "http://") && !strings.HasPrefix(cover, "https://") {
		cover = ""
	}
	total := max(int(vod.Total), len(episodes))
	if err := s.saveDramaBook(ctx, dramaBook{
		ID:           bookID,
		Title:        title,
		ChapterCount: total,
		Score:        xyezyScore(vod.Score),
		SourceStatus: status,
		CategoryID:   categoryID,
		CategoryIDs:  []string{categoryID},
		CoverURL:     cover,
		Description:  description,
		Tags:         tags,
		Actors:       actors,
		Duration:     strings.TrimSpace(vod.Duration),
	}); err != nil {
		printCollectError("星夜资源保存失败：id=%d err=%v", vod.ID, err)
		return false
	}
	for i, ep := range episodes {
		seq := i + 1
		epTitle := ep.Name
		if len(episodes) == 1 {
			epTitle = "正片"
		} else if epTitle == "" {
			epTitle = fmt.Sprintf("第%d集", seq)
		}
		if err := s.saveV220Chapter(ctx, v220ChapterItem{
			ID:       oid{OID: fmt.Sprintf("%s_%d", bookID, seq)},
			BookID:   oid{OID: bookID},
			Type:     dramaType,
			Title:    epTitle,
			FreeFlag: true,
			Free:     true,
			Sequence: seq,
			Flag:     "免费",
			Content:  ep.URL,
		}); err != nil {
			printCollectError("星夜资源剧集保存失败：id=%d ep=%d err=%v", vod.ID, seq, err)
			return false
		}
	}
	return true
}

// xyezyCategoryID 以接口分类 ID 生成本地分类 ID，例如 34 → xye_34。
func xyezyCategoryID(typeID int) string {
	return XyezyIDPrefix + strconv.Itoa(typeID)
}

func xyezyBlocked(texts ...string) string {
	for _, text := range texts {
		for _, kw := range xyezyBlockedKeywords {
			if strings.Contains(text, kw) {
				return kw
			}
		}
	}
	return ""
}

type xyezyEpisode struct {
	Name string
	URL  string
}

// parseXyezyPlayURL 解析 MacCMS 播放地址：多个来源以 $$$ 分隔（与 vod_play_from 对应），
// 来源内剧集以 # 分隔，每集为「名称$地址」。优先取 xyem3u8 来源，否则取第一个有 m3u8 地址的来源。
func parseXyezyPlayURL(playFrom, playURL string) []xyezyEpisode {
	froms := strings.Split(playFrom, "$$$")
	groups := strings.Split(playURL, "$$$")
	var fallback []xyezyEpisode
	for i, group := range groups {
		var eps []xyezyEpisode
		for _, item := range strings.Split(group, "#") {
			name, link, ok := strings.Cut(strings.TrimSpace(item), "$")
			if !ok {
				name, link = "", name
			}
			link = strings.TrimSpace(link)
			if xyezyValidPlayURL(link) {
				eps = append(eps, xyezyEpisode{Name: strings.TrimSpace(name), URL: link})
			}
		}
		if len(eps) == 0 {
			continue
		}
		if i < len(froms) && strings.TrimSpace(froms[i]) == xyezyPlayFrom {
			return eps
		}
		if fallback == nil {
			fallback = eps
		}
	}
	return fallback
}

func xyezyValidPlayURL(link string) bool {
	u, err := url.Parse(link)
	return err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Host != "" &&
		strings.HasSuffix(strings.ToLower(u.Path), ".m3u8")
}

func splitXyezyList(raw string) []string {
	var out []string
	seen := map[string]bool{}
	for _, part := range strings.FieldsFunc(raw, func(r rune) bool { return r == ',' || r == '，' || r == '/' || r == '|' }) {
		if part = strings.TrimSpace(part); part != "" && !seen[part] {
			seen[part] = true
			out = append(out, part)
		}
	}
	return out
}

var xyezyTagRe = regexp.MustCompile(`<[^>]*>`)

// xyezyText 去掉简介中的 HTML 标签与实体。
func xyezyText(s string) string {
	return strings.TrimSpace(html.UnescapeString(xyezyTagRe.ReplaceAllString(s, "")))
}

func xyezyScore(score string) string {
	score = strings.TrimSpace(score)
	if v, err := strconv.ParseFloat(score, 64); err != nil || v <= 0 {
		return ""
	}
	return score
}

// xyezyResponse 为 MacCMS 采集接口响应（ac=list 带分类，ac=detail 带完整作品信息）。
type xyezyResponse struct {
	Code      int          `json:"code"`
	Msg       string       `json:"msg"`
	Page      flexInt      `json:"page"`
	PageCount int          `json:"pagecount"`
	Total     int          `json:"total"`
	List      []xyezyVod   `json:"list"`
	Class     []xyezyClass `json:"class"`
}

type xyezyClass struct {
	TypeID   int    `json:"type_id"`
	TypeName string `json:"type_name"`
}

type xyezyVod struct {
	ID       int     `json:"vod_id"`
	TypeID   int     `json:"type_id"`
	Name     string  `json:"vod_name"`
	Pic      string  `json:"vod_pic"`
	Tag      string  `json:"vod_tag"`
	Actor    string  `json:"vod_actor"`
	Blurb    string  `json:"vod_blurb"`
	Content  string  `json:"vod_content"`
	Duration string  `json:"vod_duration"`
	Score    string  `json:"vod_score"`
	Total    flexInt `json:"vod_total"`
	IsEnd    flexInt `json:"vod_isend"`
	PlayFrom string  `json:"vod_play_from"`
	PlayURL  string  `json:"vod_play_url"`
}

// flexInt 兼容 MacCMS 接口中数字与字符串两种写法的整数字段。
type flexInt int

func (f *flexInt) UnmarshalJSON(data []byte) error {
	s := strings.Trim(strings.TrimSpace(string(data)), `"`)
	if s == "" || s == "null" {
		*f = 0
		return nil
	}
	v, err := strconv.Atoi(s)
	if err != nil {
		*f = 0
		return nil
	}
	*f = flexInt(v)
	return nil
}

func sleepContext(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}
