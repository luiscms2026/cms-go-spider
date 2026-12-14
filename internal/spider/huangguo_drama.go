package spider

import (
	"context"
	"database/sql"
	"fmt"
	"net/url"
	"regexp"
	"strconv"
	"strings"

	"github.com/PuerkitoBio/goquery"

	"maccms_spider/internal/article"
	"maccms_spider/internal/config"
	"maccms_spider/internal/dramaplay"
)

// HuangguoDramaResolver 为黄果短剧播放引用的解析器名称。旧站（解析器 huangguo、ID 前缀 hg_）已下线，
// 新站（91成人短剧）的作品 ID 与旧站不同，换用新名称避免旧引用被解析到新站的其他作品。
const HuangguoDramaResolver = "huangguo2"

// huangguoIDPrefix 区分黄果短剧的作品/剧集/分类 ID（PP短剧为纯数字，xjmh 为 ObjectId，旧站为 hg_）。
const huangguoIDPrefix = "hg2_"

// huangguoMaxPages 为未配置 max_pages 时的列表页数安全上限。
const huangguoMaxPages = 1000

// huangguoBlockedSections 为 AI换脸 / AI魔改 栏目：内容为真实人物的深度伪造色情视频，不采集。
var huangguoBlockedSections = []string{"huanlian", "mogai", "换脸", "魔改"}

// HuangguoSections 校验并规范化栏目路径，拒绝深度伪造栏目。
func HuangguoSections(cfg config.HuangguoDramaConfig) ([]string, error) {
	sections := cfg.Sections
	if len(sections) == 0 {
		sections = config.DefaultHuangguoSections
	}
	out := make([]string, 0, len(sections))
	for _, section := range sections {
		section = "/" + strings.Trim(strings.TrimSpace(section), "/") + "/"
		if section == "//" {
			continue
		}
		if huangguoBlocked(section) {
			return nil, fmt.Errorf("api.drama.huangguo.sections: %s 为真实人物深度伪造内容，不支持采集", section)
		}
		out = append(out, section)
	}
	return out, nil
}

// huangguoRealPersonKeywords 匹配以真实明星为主角的色情短剧（标题、简介或标签），与配置的 exclude_keywords 无关，始终不采集。
var huangguoRealPersonKeywords = []string{"换脸", "明星", "女星", "景甜", "张继科"}

// huangguoRealPerson 返回命中的真实人物关键词。
func huangguoRealPerson(texts ...string) string {
	for _, text := range texts {
		for _, kw := range huangguoRealPersonKeywords {
			if strings.Contains(text, kw) {
				return kw
			}
		}
	}
	return ""
}

func huangguoBlocked(text string) bool {
	text = strings.ToLower(text)
	for _, kw := range huangguoBlockedSections {
		if strings.Contains(text, kw) {
			return true
		}
	}
	return false
}

// HuangguoDramaService 采集黄果短剧站点（91成人短剧）的短剧：列表页提供标题、封面、评分与集数，
// 详情页提供简介、标签与完结状态；剧集页地址固定（/{栏目}/{id}/{n}/ 会跳转到带拼音的规范地址），
// 播放地址带签名会过期，因此剧集只保存播放引用。
type HuangguoDramaService struct {
	*Service
	get      article.Getter
	baseURL  string
	sections []string
	maxPages int
}

// NewHuangguoDramaService 组合数据库、页面抓取器（遵守 robots.txt 与抓取间隔）和短剧配置。
func NewHuangguoDramaService(db *sql.DB, getter article.Getter, cfg config.SpiderConfig, drama config.DramaConfig) (*HuangguoDramaService, error) {
	base, err := article.Normalize(drama.Huangguo.URL)
	if err != nil {
		return nil, fmt.Errorf("api.drama.huangguo.url: %w", err)
	}
	sections, err := HuangguoSections(drama.Huangguo)
	if err != nil {
		return nil, err
	}
	maxPages := drama.Huangguo.MaxPages
	if maxPages <= 0 {
		maxPages = huangguoMaxPages
	}
	s := &HuangguoDramaService{
		Service:  NewService(db, nil, cfg),
		get:      getter,
		baseURL:  strings.TrimRight(base, "/"),
		sections: sections,
		maxPages: maxPages,
	}
	s.SetDramaConfig(drama)
	return s, nil
}

// Start 执行一轮完整采集：每部短剧都抓取详情页。
func (s *HuangguoDramaService) Start(ctx context.Context) error {
	return s.runExclusive(ctx, "完整", func(ctx context.Context) error { return s.start(ctx, false) })
}

// StartIncremental 执行一轮增量采集：本地已有且集数未变的短剧不再抓取详情页。
func (s *HuangguoDramaService) StartIncremental(ctx context.Context) error {
	return s.runExclusive(ctx, "增量", func(ctx context.Context) error { return s.start(ctx, true) })
}

func (s *HuangguoDramaService) start(ctx context.Context, incremental bool) error {
	mode := "完整"
	if incremental {
		mode = "增量"
	}
	if err := s.insertLog(ctx, fmt.Sprintf("采集服务启动：mode=%s source=huangguo", mode), 1); err != nil {
		return err
	}
	for i, section := range s.sections {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := s.collectSection(ctx, section, i, incremental); err != nil {
			// 单个栏目失败（列表页不可用等）不影响其他栏目。
			if logErr := s.insertLog(ctx, fmt.Sprintf("黄果短剧栏目采集失败：section=%s err=%v", section, err), 2); logErr != nil {
				return logErr
			}
		}
	}
	return s.insertLog(ctx, fmt.Sprintf("采集服务完成一轮采集：mode=%s source=huangguo", mode), 1)
}

func (s *HuangguoDramaService) collectSection(ctx context.Context, section string, index int, incremental bool) error {
	printCollectLog("黄果短剧栏目采集开始：section=%s", section)
	seen := map[string]bool{}
	saved, skipped := 0, 0
	categorySaved := false
	for page := 1; page <= s.maxPages; page++ {
		if err := ctx.Err(); err != nil {
			return err
		}
		pagePath := section
		if page > 1 {
			pagePath = fmt.Sprintf("%spage/%d/", section, page)
		}
		html, _, err := s.get.Get(ctx, s.baseURL+pagePath)
		if err != nil {
			if page == 1 {
				return err
			}
			printCollectError("黄果短剧列表页失败：section=%s page=%d err=%v", section, page, err)
			break
		}
		cards, hasNext, err := parseHuangguoList(html, section, page)
		if err != nil {
			return err
		}
		fresh := 0
		for _, card := range cards {
			if err := ctx.Err(); err != nil {
				return err
			}
			if seen[card.ID] {
				continue
			}
			seen[card.ID] = true
			fresh++
			if !categorySaved {
				if err := s.saveDramaCategory(ctx, huangguoCategoryID(section), card.TypeName, 3000+index); err != nil {
					return err
				}
				categorySaved = true
			}
			if incremental && s.huangguoUnchanged(ctx, card) {
				skipped++
				continue
			}
			if s.collectHuangguoCard(ctx, section, card) {
				saved++
			}
		}
		printCollectLog("黄果短剧列表页完成：section=%s page=%d cards=%d", section, page, fresh)
		if fresh == 0 || !hasNext {
			break
		}
	}
	printCollectLog("黄果短剧栏目采集完成：section=%s dramas=%d saved=%d unchanged=%d", section, len(seen), saved, skipped)
	return nil
}

// huangguoUnchanged 报告本地是否已有该短剧且集数未变（增量采集据此跳过详情页）。
func (s *HuangguoDramaService) huangguoUnchanged(ctx context.Context, card huangguoCard) bool {
	state, err := s.localBookState(ctx, dramaType, huangguoIDPrefix+card.ID)
	return err == nil && state.exists && state.chapterCount == card.Episodes
}

// collectHuangguoCard 抓取详情页补全简介、标签与状态后保存；详情页失败时不保存，避免简介/标签缺失时漏过关键词过滤。
func (s *HuangguoDramaService) collectHuangguoCard(ctx context.Context, section string, card huangguoCard) bool {
	html, _, err := s.get.Get(ctx, fmt.Sprintf("%s%s%s/", s.baseURL, section, card.ID))
	if err != nil {
		printCollectError("黄果短剧详情页失败：id=%s err=%v", card.ID, err)
		return false
	}
	if err := parseHuangguoDetail(html, &card); err != nil {
		printCollectError("黄果短剧详情页解析失败：id=%s err=%v", card.ID, err)
		return false
	}
	return s.saveHuangguoCard(ctx, section, card)
}

func (s *HuangguoDramaService) saveHuangguoCard(ctx context.Context, section string, card huangguoCard) bool {
	if kw := huangguoRealPerson(append([]string{card.Title, card.Description}, card.Tags...)...); kw != "" {
		printCollectLog("黄果短剧跳过：id=%s reason=real_person keyword=%s", card.ID, kw)
		return false
	}
	if kw := s.dramaFilter.match(append([]string{card.Title, card.Description}, card.Tags...)...); kw != "" {
		printCollectLog("黄果短剧跳过：id=%s reason=exclude_keyword keyword=%s", card.ID, kw)
		return false
	}
	bookID := huangguoIDPrefix + card.ID
	status := 0
	if card.Completed {
		status = 1
	}
	categoryID := huangguoCategoryID(section)
	if err := s.saveDramaBook(ctx, dramaBook{
		ID:           bookID,
		Title:        card.Title,
		ChapterCount: card.Episodes,
		Score:        card.Score,
		SourceStatus: status,
		CategoryID:   categoryID,
		CategoryIDs:  []string{categoryID},
		CoverURL:     card.Cover,
		Description:  card.Description,
		Tags:         card.Tags,
	}); err != nil {
		printCollectError("黄果短剧保存失败：id=%s err=%v", card.ID, err)
		return false
	}
	for ep := 1; ep <= card.Episodes; ep++ {
		title := fmt.Sprintf("第%d集", ep)
		if card.Episodes == 1 && !card.Serial {
			title = "正片"
		}
		chapterID := fmt.Sprintf("%s%s_%d", huangguoIDPrefix, card.ID, ep)
		ref := dramaplay.Ref{Resolver: HuangguoDramaResolver, ID: card.ID, Ep: ep}
		if err := s.saveDramaEpisode(ctx, bookID, chapterID, title, ep, false, ref); err != nil {
			printCollectError("黄果短剧剧集保存失败：id=%s ep=%d err=%v", card.ID, ep, err)
			return false
		}
	}
	return true
}

// CollectOne 实现 HTTP /collect：黄果短剧单部采集需要列表页信息，按 book_id 暂不支持。
func (s *HuangguoDramaService) CollectOne(context.Context, string, string, string) error {
	return fmt.Errorf("single collect is not supported for huangguo source")
}

// huangguoCategoryID 以栏目路径生成分类 ID，例如 /duanju/ → hg2_duanju。
func huangguoCategoryID(section string) string {
	return huangguoIDPrefix + strings.ReplaceAll(strings.Trim(section, "/"), "/", "_")
}

// huangguoCard 为列表页短剧卡片，简介、标签与完结状态由详情页补全。
type huangguoCard struct {
	ID          string
	Title       string
	TypeName    string
	Cover       string
	Score       string
	Description string
	Tags        []string
	Episodes    int
	// Serial 表示卡片带集数标记（「更新中 · N集」）；单个视频没有该标记。
	Serial    bool
	Completed bool
}

var (
	huangguoEpisodeRe = regexp.MustCompile(`(\d+)\s*集`)
	huangguoScoreRe   = regexp.MustCompile(`\d+(?:\.\d+)?`)
	huangguoCardIDRe  = regexp.MustCompile(`^(\d+)(?:-[^/]*)?/$`)
)

// parseHuangguoList 解析列表页卡片。页面推荐区也会出现其他栏目的卡片，只保留链接位于当前栏目下的卡片，
// 并排除深度伪造栏目；hasNext 表示页面存在下一页链接。
func parseHuangguoList(html, section string, page int) ([]huangguoCard, bool, error) {
	doc, err := goquery.NewDocumentFromReader(strings.NewReader(html))
	if err != nil {
		return nil, false, err
	}
	var cards []huangguoCard
	doc.Find("a.card[data-track-item-id]").Each(func(_ int, sel *goquery.Selection) {
		u, err := url.Parse(sel.AttrOr("href", ""))
		if err != nil || !strings.HasPrefix(u.Path, section) {
			return
		}
		m := huangguoCardIDRe.FindStringSubmatch(strings.TrimPrefix(u.Path, section))
		if m == nil || m[1] != strings.TrimSpace(sel.AttrOr("data-track-item-id", "")) {
			return
		}
		card := huangguoCard{
			ID:    m[1],
			Title: strings.TrimSpace(sel.AttrOr("data-track-item-name", "")),
		}
		if card.Title == "" {
			card.Title = strings.TrimSpace(sel.Find(".card-info h3").First().Text())
		}
		meta := sel.Find(".card-info .meta span").First().Text()
		card.TypeName = strings.TrimSpace(strings.Split(meta, "·")[0])
		if card.Title == "" || huangguoBlocked(card.TypeName) {
			return
		}
		img := sel.Find("img.p-img").First()
		card.Cover = strings.TrimSpace(img.AttrOr("data-src", ""))
		if card.Cover == "" && !strings.HasPrefix(img.AttrOr("src", ""), "data:") {
			card.Cover = strings.TrimSpace(img.AttrOr("src", ""))
		}
		card.Score = huangguoScoreRe.FindString(sel.Find(".score").First().Text())
		card.Episodes = 1
		if flag := strings.TrimSpace(sel.Find(".eps-flag").First().Text()); flag != "" {
			if m := huangguoEpisodeRe.FindStringSubmatch(flag); m != nil {
				if n, err := strconv.Atoi(m[1]); err == nil && n > 0 {
					card.Episodes = n
					card.Serial = true
				}
			}
			card.Completed = strings.Contains(flag, "完结")
		}
		cards = append(cards, card)
	})
	next := fmt.Sprintf("%spage/%d/", section, page+1)
	hasNext := false
	doc.Find(`a[href], link[rel="next"]`).EachWithBreak(func(_ int, a *goquery.Selection) bool {
		if u, err := url.Parse(a.AttrOr("href", "")); err == nil && u.Path == next {
			hasNext = true
			return false
		}
		return true
	})
	return cards, hasNext, nil
}

// parseHuangguoDetail 从详情页补全简介、标签、完结状态与集数（集数取列表页与详情页中较大者）。
func parseHuangguoDetail(html string, card *huangguoCard) error {
	doc, err := goquery.NewDocumentFromReader(strings.NewReader(html))
	if err != nil {
		return err
	}
	if doc.Find("h1.detail-title").Length() == 0 {
		return fmt.Errorf("page has no detail title")
	}
	desc := strings.TrimSpace(doc.Find(".video-intro .vi-text").First().Text())
	// 简介末尾附带站点生成的「《标题》共 N 集，…」说明，去掉。
	if i := strings.Index(desc, "《"+card.Title+"》共"); i >= 0 {
		desc = strings.TrimSpace(desc[:i])
	}
	card.Description = desc
	card.Tags = nil
	doc.Find(".d-tags a").Each(func(_ int, a *goquery.Selection) {
		if name := strings.TrimSpace(a.Text()); name != "" {
			card.Tags = append(card.Tags, name)
		}
	})
	doc.Find("dl.work-meta div").Each(func(_ int, item *goquery.Selection) {
		value := strings.TrimSpace(item.Find("dd").Text())
		switch strings.TrimSpace(item.Find("dt").Text()) {
		case "状态":
			card.Completed = strings.Contains(value, "完结")
		case "集数":
			if m := huangguoEpisodeRe.FindStringSubmatch(value); m != nil {
				if n, err := strconv.Atoi(m[1]); err == nil && n > card.Episodes {
					card.Episodes = n
					card.Serial = true
				}
			}
		}
	})
	return nil
}
