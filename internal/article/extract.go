package article

import (
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/PuerkitoBio/goquery"
	"github.com/andybalholm/cascadia"
	readability "github.com/go-shiori/go-readability"
)

// minTextRunes 为正文最少字数，过短通常说明页面依赖 JS 或需要登录。
const minTextRunes = 80

// Item 是提取出的一篇文章。
type Item struct {
	Title   string
	Author  string
	Content string // 正文 HTML，图片等链接已转为绝对地址
	Text    string // 纯文本正文，用于去重摘要与简介
	Image   string
}

func checkSelector(sel string) error {
	if strings.TrimSpace(sel) == "" {
		return nil
	}
	_, err := cascadia.ParseGroup(sel)
	return err
}

type link struct {
	text   string
	title  string
	target string
}

// sameHostLinks 返回选择器匹配到的同站链接（已规范化，排除当前页）。
func sameHostLinks(html, pageURL, selector string) ([]link, error) {
	doc, err := goquery.NewDocumentFromReader(strings.NewReader(html))
	if err != nil {
		return nil, err
	}
	base, err := url.Parse(pageURL)
	if err != nil {
		return nil, err
	}
	var links []link
	doc.Find(selector).Each(func(_ int, a *goquery.Selection) {
		href, ok := a.Attr("href")
		if !ok || strings.TrimSpace(href) == "" {
			return
		}
		ref, err := base.Parse(strings.TrimSpace(href))
		if err != nil {
			return
		}
		target, err := Normalize(ref.String())
		if err != nil || ref.Host != base.Host || target == pageURL {
			return
		}
		title, _ := a.Attr("title")
		links = append(links, link{
			text:   strings.Join(strings.Fields(a.Text()), " "),
			title:  strings.TrimSpace(title),
			target: target,
		})
	})
	return links, nil
}

// FindCategory 在页面中查找文字为（或包含）name 的分类链接。
func FindCategory(html, pageURL, name string) (string, error) {
	links, err := sameHostLinks(html, pageURL, "a[href]")
	if err != nil {
		return "", err
	}
	for _, l := range links {
		if l.text == name {
			return l.target, nil
		}
	}
	for _, l := range links {
		if strings.Contains(l.text, name) {
			return l.target, nil
		}
	}
	return "", fmt.Errorf("%s 上未找到「%s」分类链接", pageURL, name)
}

// Discover 返回列表页中的文章链接（去重、限量）。
// selector 为空时，把链接文字或 title 不少于 8 个字的同站链接视为文章，跳过导航、分类与分页。
func Discover(html, pageURL, selector string, limit int) ([]string, error) {
	auto := strings.TrimSpace(selector) == ""
	if auto {
		selector = "a[href]"
	}
	links, err := sameHostLinks(html, pageURL, selector)
	if err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	var out []string
	for _, l := range links {
		if auto && utf8.RuneCountInString(l.text) < 8 && utf8.RuneCountInString(l.title) < 8 {
			continue
		}
		if seen[l.target] {
			continue
		}
		seen[l.target] = true
		out = append(out, l.target)
		if len(out) == limit {
			break
		}
	}
	return out, nil
}

// nextTexts 为常见「下一页」链接文字（小写比较）。
var nextTexts = map[string]bool{
	"下一页": true, "下一頁": true, "下页": true, "下頁": true, "后页": true, "後頁": true,
	"next": true, "next page": true, "next »": true, "next ›": true,
	"›": true, "»": true, ">": true, ">>": true, "下一页»": true, "下一页 »": true, "下一页>": true, "下一页 >": true,
}

// NextPage 返回列表页的下一页地址，没有下一页时返回空串；page 为当前页码（从 1 开始）。
// selector 为空时依次尝试：rel=next、「下一页」类文字、class 含 next 的链接、文字为 page+1 的页码链接。
func NextPage(html, pageURL, selector string, page int) (string, error) {
	if strings.TrimSpace(selector) != "" {
		links, err := sameHostLinks(html, pageURL, selector)
		if err != nil || len(links) == 0 {
			return "", err
		}
		return links[0].target, nil
	}
	links, err := sameHostLinks(html, pageURL, "link[rel~=next], a[rel~=next]")
	if err != nil {
		return "", err
	}
	if len(links) > 0 {
		return links[0].target, nil
	}
	all, err := sameHostLinks(html, pageURL, "a[href]")
	if err != nil {
		return "", err
	}
	for _, l := range all {
		if nextTexts[strings.ToLower(l.text)] || nextTexts[strings.ToLower(l.title)] {
			return l.target, nil
		}
	}
	links, err = sameHostLinks(html, pageURL, `a[class~=next], [class~=next] > a, a[class*="next"]`)
	if err != nil {
		return "", err
	}
	if len(links) > 0 {
		return links[0].target, nil
	}
	want := strconv.Itoa(page + 1)
	for _, l := range all {
		if l.text == want {
			return l.target, nil
		}
	}
	return "", nil
}

// Extract 提取文章正文：有选择器时按选择器截取，否则使用 readability 自动识别。
func Extract(html, pageURL, selector string) (Item, error) {
	var (
		item Item
		err  error
	)
	if strings.TrimSpace(selector) != "" {
		item, err = extractBySelector(html, pageURL, selector)
	} else {
		item, err = extractAuto(html, pageURL)
	}
	if err != nil {
		return Item{}, err
	}
	item.Title = strings.TrimSpace(item.Title)
	if item.Title == "" {
		item.Title = pageURL
	}
	if utf8.RuneCountInString(strings.TrimSpace(item.Text)) < minTextRunes {
		return Item{}, errors.New("正文过短，页面可能依赖 JavaScript 或需要登录")
	}
	return item, nil
}

func extractAuto(html, pageURL string) (Item, error) {
	u, err := url.Parse(pageURL)
	if err != nil {
		return Item{}, err
	}
	a, err := readability.FromReader(strings.NewReader(html), u)
	if err != nil || strings.TrimSpace(a.Content) == "" {
		return Item{}, errors.New("未识别到文章正文，可在配置中设置 content_selector")
	}
	return Item{
		Title:   a.Title,
		Author:  a.Byline,
		Content: a.Content,
		Text:    normalizeText(a.TextContent),
		Image:   a.Image,
	}, nil
}

func extractBySelector(html, pageURL, selector string) (Item, error) {
	doc, err := goquery.NewDocumentFromReader(strings.NewReader(html))
	if err != nil {
		return Item{}, err
	}
	parts := doc.Find(selector)
	if parts.Length() == 0 {
		return Item{}, errors.New("content_selector 未匹配到任何内容")
	}
	parts.Find("script,style,nav,aside,footer,form").Remove()
	absolutize(parts, pageURL)
	var htmlParts, textParts []string
	parts.Each(func(_ int, s *goquery.Selection) {
		if h, err := goquery.OuterHtml(s); err == nil {
			htmlParts = append(htmlParts, h)
		}
		textParts = append(textParts, normalizeText(s.Text()))
	})
	title := doc.Find("h1").First().Text()
	if strings.TrimSpace(title) == "" {
		title = doc.Find("title").First().Text()
	}
	image, _ := parts.Find("img[src]").First().Attr("src")
	return Item{
		Title:   strings.Join(strings.Fields(title), " "),
		Content: strings.Join(htmlParts, "\n"),
		Text:    strings.Join(textParts, "\n\n"),
		Image:   image,
	}, nil
}

// PageMeta 返回页面标题（首个 h1，缺省取 title）与封面（转为绝对地址）。
// 封面优先取 alt 与标题相同的图片（懒加载取 data-src），其次 og:image：
// 部分站点 og:image 为缓存的过期签名地址，返回空内容。
func PageMeta(html, pageURL string) (title, image string) {
	doc, err := goquery.NewDocumentFromReader(strings.NewReader(html))
	if err != nil {
		return "", ""
	}
	title = strings.Join(strings.Fields(doc.Find("h1").First().Text()), " ")
	if title == "" {
		title = strings.Join(strings.Fields(doc.Find("title").First().Text()), " ")
	}
	doc.Find("img[alt]").EachWithBreak(func(_ int, img *goquery.Selection) bool {
		if alt, _ := img.Attr("alt"); title == "" || strings.Join(strings.Fields(alt), " ") != title {
			return true
		}
		for _, attr := range []string{"data-src", "data-original", "src"} {
			if v, _ := img.Attr(attr); strings.TrimSpace(v) != "" && !strings.HasPrefix(strings.TrimSpace(v), "data:") {
				image = v
				return false
			}
		}
		return true
	})
	if image == "" {
		image, _ = doc.Find(`meta[property="og:image"]`).First().Attr("content")
	}
	if image = strings.TrimSpace(image); image != "" {
		if base, err := url.Parse(pageURL); err == nil {
			if ref, err := base.Parse(image); err == nil {
				image = ref.String()
			}
		}
	}
	return title, image
}

// absolutize 把正文中的相对链接/图片地址转为绝对地址，懒加载图片使用 data-src。
func absolutize(s *goquery.Selection, pageURL string) {
	base, err := url.Parse(pageURL)
	if err != nil {
		return
	}
	s.Find("img").Each(func(_ int, img *goquery.Selection) {
		for _, attr := range []string{"data-src", "data-original"} {
			if v, ok := img.Attr(attr); ok && strings.TrimSpace(v) != "" {
				img.SetAttr("src", v)
				break
			}
		}
	})
	for _, attr := range []string{"src", "href"} {
		s.Find("[" + attr + "]").Each(func(_ int, el *goquery.Selection) {
			v, _ := el.Attr(attr)
			if ref, err := base.Parse(strings.TrimSpace(v)); err == nil {
				el.SetAttr(attr, ref.String())
			}
		})
	}
}

// normalizeText 去掉多余空白，保留段落换行。
func normalizeText(s string) string {
	var lines []string
	for _, line := range strings.Split(s, "\n") {
		if line = strings.Join(strings.Fields(line), " "); line != "" {
			lines = append(lines, line)
		}
	}
	return strings.Join(lines, "\n")
}
