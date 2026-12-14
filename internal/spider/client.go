package spider

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"maccms_spider/internal/storage"
)

// Client 封装源站 HTTP 请求、备用域名和登录 token。
type Client struct {
	baseURL     string
	backups     []string
	http        *http.Client
	token       string
	authBaseURL string
	lastBaseURL string

	postRetryBaseDelay time.Duration
}

type loginResp struct {
	Error string `json:"error"`
	Code  int    `json:"code"`
	Data  struct {
		Token string `json:"token"`
	} `json:"data"`
}

type invalidJSONError struct {
	err         error
	contentType string
	preview     string
}

const (
	maxSingleURLPostAttempts = 2
	defaultPostRetryDelay    = 5 * time.Minute
)

func (e invalidJSONError) Error() string {
	return fmt.Sprintf("%v content_type=%s body_preview=%s", e.err, e.contentType, e.preview)
}

// NewClient 创建源站客户端，并在未配置超时时使用默认 30 秒。
func NewClient(baseURL string, backups []string, timeout time.Duration) *Client {
	if timeout <= 0 {
		timeout = 30 * time.Second
	}
	return &Client{
		baseURL:            strings.TrimRight(baseURL, "/"),
		backups:            backups,
		http:               &http.Client{Timeout: timeout},
		postRetryBaseDelay: defaultPostRetryDelay,
	}
}

// PostJSON 向源站 POST JSON 请求并解析 JSON 响应。
func (c *Client) PostJSON(ctx context.Context, path string, payload any, out any) error {
	body, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	return c.post(ctx, path, body, out)
}

func (c *Client) Fetch(ctx context.Context, sourceURL string, maxBytes int64) (storage.FetchResult, error) {
	sourceURL = strings.TrimSpace(sourceURL)
	if sourceURL == "" {
		return storage.FetchResult{}, fmt.Errorf("source url is required")
	}
	if maxBytes <= 0 {
		maxBytes = 20 * 1024 * 1024
	}
	var lastErr error
	for _, fullURL := range c.resourceURLs(sourceURL) {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, fullURL, nil)
		if err != nil {
			return storage.FetchResult{}, err
		}
		c.setBrowserHeaders(req)
		if c.token != "" {
			req.Header.Set("authorization", c.token)
			req.Header.Set("cookie", "token="+url.QueryEscape(c.token))
		}
		resp, err := c.http.Do(req)
		if err != nil {
			lastErr = err
			continue
		}
		reader := io.LimitReader(resp.Body, maxBytes+1)
		data, readErr := io.ReadAll(reader)
		resp.Body.Close()
		if readErr != nil {
			lastErr = readErr
			continue
		}
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			lastErr = fmt.Errorf("%s returned %s: %s", fullURL, resp.Status, responsePreview(data, 200))
			continue
		}
		if int64(len(data)) > maxBytes {
			lastErr = fmt.Errorf("%s exceeded max download size %d bytes", fullURL, maxBytes)
			continue
		}
		return storage.FetchResult{
			Data:        data,
			ContentType: resp.Header.Get("content-type"),
			FinalURL:    resp.Request.URL.String(),
		}, nil
	}
	return storage.FetchResult{}, lastErr
}

// Login 使用配置中的账号密码登录源站，并缓存后续请求使用的 token。
func (c *Client) Login(ctx context.Context, username, password string) error {
	var resp loginResp
	if err := c.PostJSON(ctx, "/index/login", map[string]string{
		"username": username,
		"password": password,
	}, &resp); err != nil {
		return err
	}
	if resp.Code != 0 && resp.Code != 200 {
		if resp.Error != "" {
			return fmt.Errorf("login returned code %d: %s", resp.Code, resp.Error)
		}
		return fmt.Errorf("login returned code %d", resp.Code)
	}
	if resp.Data.Token == "" {
		return fmt.Errorf("login returned empty token")
	}
	c.token = resp.Data.Token
	c.authBaseURL = c.lastBaseURL
	fmt.Printf("[采集] 登录源站成功：base_url=%s\n", c.authBaseURL)
	return nil
}

func (c *Client) post(ctx context.Context, path string, body []byte, out any) error {
	var lastErr error
	urls := c.urls()
	attempts := postAttempts(len(urls))
	for _, base := range urls {
		// 逐个尝试主域名和备用域名，只有全部失败才返回最后一次错误。
		fullURL := strings.TrimRight(base, "/") + path
		for attempt := 1; attempt <= attempts; attempt++ {
			var reqBody io.Reader
			if body != nil {
				reqBody = bytes.NewReader(body)
			}
			req, err := http.NewRequestWithContext(ctx, http.MethodPost, fullURL, reqBody)
			if err != nil {
				return err
			}
			if body != nil {
				req.Header.Set("content-type", "application/json")
			}
			c.setBrowserHeaders(req)
			if c.token != "" {
				req.Header.Set("authorization", c.token)
				req.Header.Set("cookie", "token="+url.QueryEscape(c.token))
			}

			resp, err := c.http.Do(req)
			if err != nil {
				lastErr = err
				if shouldRetryPost(ctx, attempt, attempts, 0, err) {
					sleepBeforePostRetry(ctx, attempt, c.postRetryBaseDelay)
					continue
				}
				break
			}
			data, readErr := io.ReadAll(resp.Body)
			resp.Body.Close()
			if readErr != nil {
				lastErr = readErr
				if shouldRetryPost(ctx, attempt, attempts, 0, readErr) {
					sleepBeforePostRetry(ctx, attempt, c.postRetryBaseDelay)
					continue
				}
				break
			}
			if resp.StatusCode < 200 || resp.StatusCode >= 300 {
				lastErr = fmt.Errorf("%s returned %s: %s", fullURL, resp.Status, string(data))
				if shouldRetryPost(ctx, attempt, attempts, resp.StatusCode, nil) {
					sleepBeforePostRetry(ctx, attempt, c.postRetryBaseDelay)
					continue
				}
				break
			}
			if err := decodeJSONResponse(data, out); err != nil {
				lastErr = fmt.Errorf("%s invalid json: %w", fullURL, invalidJSONError{
					err:         err,
					contentType: resp.Header.Get("content-type"),
					preview:     responsePreview(data, 200),
				})
				break
			}
			c.lastBaseURL = strings.TrimRight(base, "/")
			return nil
		}
	}
	return lastErr
}

func postAttempts(urlCount int) int {
	if urlCount == 1 {
		return maxSingleURLPostAttempts
	}
	return 1
}

func shouldRetryPost(ctx context.Context, attempt, attempts, statusCode int, err error) bool {
	if attempt >= attempts || ctx.Err() != nil {
		return false
	}
	if err != nil {
		return true
	}
	return isTransientHTTPStatus(statusCode)
}

func isTransientHTTPStatus(statusCode int) bool {
	switch statusCode {
	case http.StatusTooManyRequests, http.StatusInternalServerError, http.StatusBadGateway, http.StatusServiceUnavailable, http.StatusGatewayTimeout:
		return true
	default:
		return false
	}
}

func sleepBeforePostRetry(ctx context.Context, attempt int, baseDelay time.Duration) {
	if baseDelay <= 0 {
		baseDelay = defaultPostRetryDelay
	}
	timer := time.NewTimer(time.Duration(attempt) * baseDelay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
	case <-timer.C:
	}
}

func (c *Client) setBrowserHeaders(req *http.Request) {
	req.Header.Set("accept", "application/json, text/plain, */*")
	req.Header.Set("accept-language", "zh-CN,zh;q=0.9")
	req.Header.Set("cache-control", "no-cache")
	req.Header.Set("origin", "https://xjmh1.com")
	req.Header.Set("pragma", "no-cache")
	req.Header.Set("referer", "https://xjmh1.com/html/")
	req.Header.Set("sec-ch-ua", `"Chromium";v="148", "Google Chrome";v="148", "Not/A)Brand";v="99"`)
	req.Header.Set("sec-ch-ua-mobile", "?1")
	req.Header.Set("sec-ch-ua-platform", `"Android"`)
	req.Header.Set("sec-fetch-dest", "empty")
	req.Header.Set("sec-fetch-mode", "cors")
	req.Header.Set("sec-fetch-site", "same-origin")
	req.Header.Set("user-agent", "Mozilla/5.0 (Linux; Android 6.0; Nexus 5 Build/MRA58N) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/148.0.0.0 Mobile Safari/537.36")
	req.Header.Set("withcredentials", "true")
	req.Header.Set("x-build", "May 17, 2026, 4:55:27 PM")
	req.Header.Set("x-fp", "fd778807960490ff63844d3f0a881fa4")
	req.Header.Set("x-pid", "")
	req.Header.Set("x-sid", "")
	req.Header.Set("x-uuid", "ac6f8a7e-a906-fb71-551d-64c11a0b7855")
	req.Header.Set("x-version", "")
}

func decodeJSONResponse(data []byte, out any) error {
	// 优先按原始 JSON 解析；只有原始响应不是 JSON 时，才兼容 URL 编码后的 JSON。
	if err := json.Unmarshal(data, out); err == nil {
		return nil
	}
	decoded, decodeErr := url.QueryUnescape(string(data))
	if decodeErr != nil || decoded == string(data) {
		return json.Unmarshal(data, out)
	}
	return json.Unmarshal([]byte(decoded), out)
}

func responsePreview(data []byte, limit int) string {
	text := strings.TrimSpace(string(data))
	text = strings.ReplaceAll(text, "\n", " ")
	text = strings.ReplaceAll(text, "\r", " ")
	text = maskSensitiveText(text)
	if limit > 0 && len(text) > limit {
		return text[:limit] + "..."
	}
	return text
}

func maskSensitiveText(text string) string {
	tokenPatterns := []*regexp.Regexp{
		regexp.MustCompile(`(?i)(token["'=:\s]+)[^"',;\s]+`),
		regexp.MustCompile(`(?i)(authorization["'=:\s]+)[^"',;\s]+`),
	}
	for _, pattern := range tokenPatterns {
		text = pattern.ReplaceAllString(text, `${1}***`)
	}
	return text
}

func (c *Client) urls() []string {
	// baseURL 始终优先，backup 只作为失败后的兜底。
	if c.token != "" && c.authBaseURL != "" {
		return []string{c.authBaseURL}
	}
	urls := []string{c.baseURL}
	for _, item := range c.backups {
		if item = strings.TrimSpace(item); item != "" {
			urls = append(urls, strings.TrimRight(item, "/"))
		}
	}
	return urls
}

func (c *Client) resourceURLs(sourceURL string) []string {
	if strings.HasPrefix(sourceURL, "//") {
		sourceURL = "https:" + sourceURL
	}
	if parsed, err := url.Parse(sourceURL); err == nil && parsed.Scheme != "" && parsed.Host != "" {
		return []string{sourceURL}
	}
	urls := c.urls()
	result := make([]string, 0, len(urls))
	for _, base := range urls {
		baseURL, err := url.Parse(strings.TrimRight(base, "/") + "/")
		if err != nil {
			continue
		}
		ref, err := url.Parse(sourceURL)
		if err != nil {
			continue
		}
		result = append(result, baseURL.ResolveReference(ref).String())
	}
	return result
}
