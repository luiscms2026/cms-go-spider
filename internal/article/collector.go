// Package article 抓取普通文章站点的列表页与正文，供 spider 以小说形式入库。
package article

import (
	"context"
	"fmt"
	"io"
	"net/url"
	"strings"

	"maccms_spider/internal/config"
)

// pageCap 为未配置 max_pages 时的列表页数安全上限，防止翻页链接异常时无限循环。
const pageCap = 100000

// Sources 校验配置并返回启用的来源（已补齐默认值）。
func Sources(cfg config.ArticleConfig) ([]config.ArticleSource, error) {
	var out []config.ArticleSource
	names := map[string]bool{}
	for _, src := range cfg.Sources {
		src.Name = strings.TrimSpace(src.Name)
		src.Category = strings.TrimSpace(src.Category)
		if src.Name == "" {
			return nil, fmt.Errorf("api.article.sources[].name 不能为空")
		}
		if names[src.Name] {
			return nil, fmt.Errorf("api.article.sources 名称重复: %s", src.Name)
		}
		names[src.Name] = true
		if _, err := Normalize(src.URL); err != nil {
			return nil, fmt.Errorf("article source %s: %w", src.Name, err)
		}
		if src.Limit < 0 || src.MaxPages < 0 {
			return nil, fmt.Errorf("article source %s: limit / max_pages 不能为负数", src.Name)
		}
		for _, sel := range []string{src.LinkSelector, src.ContentSelector, src.NextSelector, src.ContentLinkSelector} {
			if err := checkSelector(sel); err != nil {
				return nil, fmt.Errorf("article source %s: 无效的选择器 %q: %w", src.Name, sel, err)
			}
		}
		if src.On() {
			out = append(out, src)
		}
	}
	return out, nil
}

// Getter 抓取页面，返回 UTF-8 HTML 与最终 URL（*Fetcher 实现）。
type Getter interface {
	Get(ctx context.Context, target string) (html, finalURL string, err error)
}

// Store 保存一篇文章；path 为忽略域名的去重键（URL 路径 + 查询串）。
type Store interface {
	Save(ctx context.Context, src config.ArticleSource, pageURL, path string, item Item) error
}

// Result 为单个来源一次采集的统计。
type Result struct {
	Source                 string
	Pages, Found           int
	Saved, Skipped, Failed int
}

func (r Result) String() string {
	return fmt.Sprintf("source=%s pages=%d found=%d saved=%d skipped=%d failed=%d", r.Source, r.Pages, r.Found, r.Saved, r.Skipped, r.Failed)
}

// Collector 采集文章来源：首页 →（分类列表页）→ 逐页翻页 → 文章链接 → 正文 → Store。
type Collector struct {
	Get   Getter
	Store Store
	// Skip 返回 true 时跳过该文章（不请求正文），用于增量采集跳过已入库文章。
	Skip func(ctx context.Context, src config.ArticleSource, path string) (bool, error)
	Log  io.Writer
}

// Collect 采集一个来源；单篇失败只记日志并计数，列表页失败返回错误。
func (c *Collector) Collect(ctx context.Context, src config.ArticleSource) (Result, error) {
	res := Result{Source: src.Name}
	html, pageURL, err := c.Get.Get(ctx, src.URL)
	if err != nil {
		return res, err
	}
	if src.Category != "" {
		category, err := FindCategory(html, pageURL, src.Category)
		if err != nil {
			return res, err
		}
		if html, pageURL, err = c.Get.Get(ctx, category); err != nil {
			return res, err
		}
	}
	maxPages := src.MaxPages
	if maxPages <= 0 {
		maxPages = pageCap
	}
	seenPages := map[string]bool{}
	seenLinks := map[string]bool{}
	for page := 1; ; page++ {
		seenPages[pageURL] = true
		res.Pages = page
		links, err := Discover(html, pageURL, src.LinkSelector, 0)
		if err != nil {
			return res, err
		}
		if page == 1 && len(links) == 0 {
			return res, fmt.Errorf("%s 未找到文章链接，请调整 link_selector", pageURL)
		}
		printf(c.Log, "[采集] 文章列表页：source=%s page=%d url=%s links=%d", src.Name, page, pageURL, len(links))
		for _, link := range links {
			// 侧栏「热门/推荐」等链接每页都会出现，跨页去重。
			if seenLinks[link] {
				continue
			}
			seenLinks[link] = true
			if src.Limit > 0 && res.Found >= src.Limit {
				return res, nil
			}
			res.Found++
			if err := c.handle(ctx, src, link, &res); err != nil {
				return res, err
			}
		}
		if page >= maxPages {
			return res, nil
		}
		next, err := NextPage(html, pageURL, src.NextSelector, page)
		if err != nil {
			return res, err
		}
		if next == "" || seenPages[next] {
			return res, nil
		}
		nextHTML, nextURL, err := c.Get.Get(ctx, next)
		if err != nil {
			// 翻页失败时保留已采集结果，记录日志后结束本来源。
			c.logf("文章列表页抓取失败：source=%s page=%d url=%s err=%v", src.Name, page+1, next, err)
			return res, nil
		}
		if seenPages[nextURL] {
			return res, nil
		}
		html, pageURL = nextHTML, nextURL
	}
}

// handle 采集单篇文章；只有 ctx 取消或 Skip 查询失败时返回错误。
func (c *Collector) handle(ctx context.Context, src config.ArticleSource, link string, res *Result) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if c.Skip != nil {
		skip, err := c.Skip(ctx, src, PathKey(link))
		if err != nil {
			return err
		}
		if skip {
			res.Skipped++
			return nil
		}
	}
	if err := c.one(ctx, src, link); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		res.Failed++
		c.logf("文章采集失败：source=%s url=%s err=%v", src.Name, link, err)
		return nil
	}
	res.Saved++
	return nil
}

func (c *Collector) one(ctx context.Context, src config.ArticleSource, link string) error {
	html, final, err := c.Get.Get(ctx, link)
	if err != nil {
		return err
	}
	var title, image string
	if strings.TrimSpace(src.ContentLinkSelector) != "" {
		// 文章页为简介页：标题、封面取自这里，正文在其链接的阅读页。
		title, image = PageMeta(html, final)
		links, err := sameHostLinks(html, final, src.ContentLinkSelector)
		if err != nil {
			return err
		}
		if len(links) == 0 {
			return fmt.Errorf("content_link_selector 未匹配到正文链接")
		}
		if html, final, err = c.Get.Get(ctx, links[0].target); err != nil {
			return err
		}
	}
	item, err := Extract(html, final, src.ContentSelector)
	if err != nil {
		return err
	}
	if title != "" {
		item.Title = title
	}
	if image != "" {
		item.Image = image
	}
	// 去重键取列表页上的链接而非重定向后的地址，与 Skip 判断保持一致。
	return c.Store.Save(ctx, src, final, PathKey(link), item)
}

func (c *Collector) logf(format string, args ...any) {
	printf(c.Log, "[采集][ERROR] "+format, args...)
}

func printf(w io.Writer, format string, args ...any) {
	if w != nil {
		fmt.Fprintf(w, format+"\n", args...)
	}
}

// PathKey 取 URL 的路径与查询串作为去重键，忽略源站轮换的域名。
func PathKey(u string) string {
	p, err := url.Parse(u)
	if err != nil {
		return u
	}
	return p.RequestURI()
}
