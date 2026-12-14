package article

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/temoto/robotstxt"
	"golang.org/x/net/html/charset"
)

const (
	maxPageBytes = 5_000_000
	maxRedirects = 6
	minDelay     = 2 * time.Second
)

// Normalize 校验并规范化 http(s) URL，去掉 fragment 与登录信息。
func Normalize(raw string) (string, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" || u.User != nil {
		return "", fmt.Errorf("需要完整的 http:// 或 https:// 地址（不含登录信息）: %q", raw)
	}
	u.Scheme = strings.ToLower(u.Scheme)
	u.Host = strings.ToLower(u.Host)
	if u.Path == "" {
		u.Path = "/"
	}
	u.Fragment = ""
	u.RawFragment = ""
	return u.String(), nil
}

// Fetcher 按 robots.txt 规则、每站点至少 2 秒间隔抓取 HTML 页面。
type Fetcher struct {
	client *http.Client
	ua     string
	mu     sync.Mutex
	robots map[string]*robotstxt.Group
	last   map[string]time.Time
	sleep  func(context.Context, time.Duration) error
}

// NewFetcher 创建抓取器；重定向由 Get 手动跟随，以便每一跳都校验 robots.txt。
func NewFetcher(timeout time.Duration, userAgent string) *Fetcher {
	return &Fetcher{
		client: &http.Client{
			Timeout:       timeout,
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
		ua:     userAgent,
		robots: map[string]*robotstxt.Group{},
		last:   map[string]time.Time{},
		sleep:  sleepCtx,
	}
}

func sleepCtx(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return nil
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

// Get 抓取页面并返回 UTF-8 HTML 与最终 URL。
func (f *Fetcher) Get(ctx context.Context, target string) (string, string, error) {
	for range maxRedirects {
		u, err := Normalize(target)
		if err != nil {
			return "", "", err
		}
		if err := f.wait(ctx, u); err != nil {
			return "", "", err
		}
		body, next, err := f.raw(ctx, u, true)
		if err != nil {
			return "", "", err
		}
		if next == "" {
			return body, u, nil
		}
		target = next
	}
	return "", "", errors.New("页面重定向次数过多")
}

// raw 发起单次请求；遇到重定向时返回下一跳地址。
func (f *Fetcher) raw(ctx context.Context, u string, htmlOnly bool) (string, string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return "", "", err
	}
	req.Header.Set("User-Agent", f.ua)
	resp, err := f.client.Do(req)
	if err != nil {
		return "", "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 && resp.StatusCode < 400 {
		loc, err := resp.Location()
		if err != nil {
			return "", "", fmt.Errorf("%s: 重定向缺少 Location", u)
		}
		return "", loc.String(), nil
	}
	if resp.StatusCode >= 400 {
		return "", "", &StatusError{URL: u, Code: resp.StatusCode}
	}
	ct := strings.ToLower(resp.Header.Get("Content-Type"))
	if htmlOnly && ct != "" && !strings.Contains(ct, "html") && !strings.Contains(ct, "text/plain") {
		return "", "", fmt.Errorf("%s: 返回的不是 HTML 页面 (%s)", u, ct)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxPageBytes+1))
	if err != nil {
		return "", "", err
	}
	if len(data) > maxPageBytes {
		return "", "", fmt.Errorf("%s: 页面超过 5 MB 下载上限", u)
	}
	return decode(data, ct), "", nil
}

// decode 按 Content-Type / meta 声明把页面转为 UTF-8（兼容 GBK 等编码）。
func decode(data []byte, contentType string) string {
	r, err := charset.NewReader(strings.NewReader(string(data)), contentType)
	if err != nil {
		return string(data)
	}
	out, err := io.ReadAll(r)
	if err != nil {
		return string(data)
	}
	return string(out)
}

// StatusError 表示非 2xx/3xx 响应。
type StatusError struct {
	URL  string
	Code int
}

func (e *StatusError) Error() string { return fmt.Sprintf("%s: HTTP %d", e.URL, e.Code) }

// wait 校验 robots.txt，并保证同一站点两次请求至少间隔 crawl-delay（最少 2 秒）。
func (f *Fetcher) wait(ctx context.Context, target string) error {
	u, _ := url.Parse(target)
	origin := u.Scheme + "://" + u.Host
	group, err := f.policy(ctx, origin)
	if err != nil {
		return err
	}
	if !group.Test(u.RequestURI()) {
		return fmt.Errorf("%s: 被网站 robots.txt 禁止抓取", target)
	}
	delay := max(minDelay, group.CrawlDelay)
	f.mu.Lock()
	wait := delay - time.Since(f.last[origin])
	f.last[origin] = time.Now().Add(max(wait, 0))
	f.mu.Unlock()
	return f.sleep(ctx, wait)
}

func (f *Fetcher) policy(ctx context.Context, origin string) (*robotstxt.Group, error) {
	f.mu.Lock()
	group, ok := f.robots[origin]
	f.mu.Unlock()
	if ok {
		return group, nil
	}
	data, err := f.robotsTxt(ctx, origin+"/robots.txt")
	if err != nil {
		return nil, err
	}
	parsed, err := robotstxt.FromString(data)
	if err != nil {
		parsed, _ = robotstxt.FromString("")
	}
	group = parsed.FindGroup(f.ua)
	f.mu.Lock()
	f.robots[origin] = group
	f.mu.Unlock()
	return group, nil
}

// robotsTxt 读取 robots.txt：404/410 视为全部允许，401/403 视为全部禁止。
func (f *Fetcher) robotsTxt(ctx context.Context, target string) (string, error) {
	for range maxRedirects {
		body, next, err := f.raw(ctx, target, false)
		var status *StatusError
		switch {
		case errors.As(err, &status) && (status.Code == 404 || status.Code == 410):
			return "", nil
		case errors.As(err, &status) && (status.Code == 401 || status.Code == 403):
			return "User-agent: *\nDisallow: /\n", nil
		case err != nil:
			return "", fmt.Errorf("读取 robots.txt 失败: %w", err)
		case next == "":
			return body, nil
		}
		if target, err = Normalize(next); err != nil {
			return "", err
		}
	}
	return "", errors.New("robots.txt 重定向次数过多")
}
