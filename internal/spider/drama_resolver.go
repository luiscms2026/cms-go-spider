package spider

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"maccms_spider/internal/dramaplay"
)

// XJMHPlayResolver 按需登录 xjmh 并通过 /user/video 换取视频的签名播放地址（约 1 小时过期）。
type XJMHPlayResolver struct {
	client   *Client
	username string
	password string
	mu       sync.Mutex
	loggedIn bool
}

// NewXJMHPlayResolver 创建 xjmh 播放地址解析器；首次解析时才登录。
func NewXJMHPlayResolver(client *Client, username, password string) *XJMHPlayResolver {
	return &XJMHPlayResolver{client: client, username: username, password: password}
}

// Resolve 返回视频当前的 m3u8 地址；会话失效时重新登录重试一次。
func (r *XJMHPlayResolver) Resolve(ctx context.Context, ref dramaplay.Ref) (string, error) {
	// Client 的 token 等状态不是并发安全的，解析请求串行执行（结果由 Registry 缓存）。
	r.mu.Lock()
	defer r.mu.Unlock()
	svc := &Service{client: r.client}
	for attempt := 0; attempt < 2; attempt++ {
		if !r.loggedIn || attempt > 0 {
			if err := r.client.Login(ctx, r.username, r.password); err != nil {
				return "", err
			}
			r.loggedIn = true
		}
		book, err := svc.fetchXJMHVideo(ctx, ref.ID)
		if err == nil && book.PlayURL != "" {
			return r.absolute(book.PlayURL)
		}
		if attempt == 1 {
			if err != nil {
				return "", err
			}
			return "", fmt.Errorf("xjmh video %s has no play url (not vip free or not purchased)", ref.ID)
		}
	}
	return "", fmt.Errorf("xjmh video %s: resolve failed", ref.ID)
}

// absolute 把源站返回的 /v221/index/get_play_m3u8/... 解析为登录所用域名下的完整地址。
func (r *XJMHPlayResolver) absolute(playURL string) (string, error) {
	base := firstNonEmpty(r.client.authBaseURL, r.client.lastBaseURL, r.client.baseURL)
	baseURL, err := url.Parse(strings.TrimRight(base, "/") + "/")
	if err != nil {
		return "", err
	}
	ref, err := url.Parse(playURL)
	if err != nil {
		return "", err
	}
	return baseURL.ResolveReference(ref).String(), nil
}

// HuangguoPlayResolver 向黄果短剧站点的剧集播放接口换取当前签名的 m3u8 地址。
type HuangguoPlayResolver struct {
	baseURL   string
	userAgent string
	http      *http.Client
}

// NewHuangguoPlayResolver 创建黄果短剧播放地址解析器；baseURL 可为会跳转到当前域名的入口地址。
func NewHuangguoPlayResolver(baseURL, userAgent string, timeout time.Duration) *HuangguoPlayResolver {
	if timeout <= 0 {
		timeout = 30 * time.Second
	}
	if userAgent == "" {
		userAgent = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/120.0 Safari/537.36"
	}
	return &HuangguoPlayResolver{
		baseURL:   strings.TrimRight(strings.TrimSpace(baseURL), "/"),
		userAgent: userAgent,
		http:      &http.Client{Timeout: timeout},
	}
}

// huangguoPlayback 为播放接口 /videos/{id}/episodes/{n}/playback 的响应。
type huangguoPlayback struct {
	Status int    `json:"status"`
	Msg    string `json:"msg"`
	Data   *struct {
		N   int    `json:"n"`
		Src string `json:"src"`
	} `json:"data"`
}

// Resolve 返回剧集当前的 m3u8 地址；源站偶发超时，失败时重试一次。
func (r *HuangguoPlayResolver) Resolve(ctx context.Context, ref dramaplay.Ref) (string, error) {
	if _, err := strconv.Atoi(ref.ID); err != nil {
		return "", fmt.Errorf("invalid huangguo id: %q", ref.ID)
	}
	target := fmt.Sprintf("%s/videos/%s/episodes/%d/playback", r.baseURL, ref.ID, max(ref.Ep, 1))
	var lastErr error
	for attempt := 0; attempt < 2; attempt++ {
		body, err := r.fetch(ctx, target)
		if err != nil {
			lastErr = err
			if ctx.Err() != nil {
				break
			}
			continue
		}
		return huangguoPlayURLFromPlayback(body)
	}
	return "", lastErr
}

func (r *HuangguoPlayResolver) fetch(ctx context.Context, target string) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", r.userAgent)
	req.Header.Set("Accept", "application/json")
	resp, err := r.http.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 5_000_000))
	if err != nil {
		return "", err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", fmt.Errorf("%s returned %s", target, resp.Status)
	}
	return string(data), nil
}

// huangguoPlayURLFromPlayback 从播放接口响应中取出播放地址。
func huangguoPlayURLFromPlayback(body string) (string, error) {
	var resp huangguoPlayback
	if err := json.Unmarshal([]byte(body), &resp); err != nil {
		return "", fmt.Errorf("huangguo playback: %w", err)
	}
	if resp.Status != 1 || resp.Data == nil || strings.TrimSpace(resp.Data.Src) == "" {
		return "", fmt.Errorf("huangguo playback has no play url: status=%d msg=%q", resp.Status, resp.Msg)
	}
	return strings.TrimSpace(resp.Data.Src), nil
}
