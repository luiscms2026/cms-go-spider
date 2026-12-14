package spider

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/md5"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"maccms_spider/internal/config"
	"maccms_spider/internal/storage"
)

// PP短剧接口返回码：10000 成功；20100/20101 会话失效需重新登录。
const (
	ppDramaCodeOK             = 10000
	ppDramaCodeSessionInvalid = 20100
	ppDramaCodeSessionExpired = 20101
)

// PPDramaClient 封装 PP短剧（com.drama.h5.*）加密接口：
// 请求体为 AES-128-CBC(ZeroPadding) 加密的 JSON 并带 MD5 签名，响应 data 字段同样加密。
type PPDramaClient struct {
	baseURL string
	backups []string
	http    *http.Client
	cfg     config.PPDramaConfig

	mu          sync.Mutex
	userID      string
	sessionID   string
	lastBaseURL string
}

type ppDramaEnvelope struct {
	Code int             `json:"code"`
	Msg  string          `json:"msg"`
	Data json.RawMessage `json:"data"`
}

// ppDramaAPIError 表示源站返回了非成功业务码。
type ppDramaAPIError struct {
	Path string
	Code int
	Msg  string
}

func (e ppDramaAPIError) Error() string {
	return fmt.Sprintf("%s returned code %d: %s", e.Path, e.Code, e.Msg)
}

// NewPPDramaClient 创建 PP短剧客户端；cfg 缺省字段使用内置默认值。
func NewPPDramaClient(baseURL string, backups []string, timeout time.Duration, cfg config.PPDramaConfig) *PPDramaClient {
	if timeout <= 0 {
		timeout = 30 * time.Second
	}
	def := config.DefaultPPDramaConfig()
	if cfg.SignKey == "" {
		cfg.SignKey = def.SignKey
	}
	if cfg.BundleID == "" {
		cfg.BundleID = def.BundleID
	}
	if cfg.ChannelID == "" {
		cfg.ChannelID = def.ChannelID
	}
	if cfg.PageSize <= 0 {
		cfg.PageSize = def.PageSize
	}
	if len(cfg.DeviceID) < 6 {
		cfg.DeviceID = randomPPDramaDeviceID()
	}
	return &PPDramaClient{
		baseURL: strings.TrimRight(baseURL, "/"),
		backups: backups,
		http:    &http.Client{Timeout: timeout},
		cfg:     cfg,
		// 前端初始化时的默认游客 userId，设备登录后替换为源站分配的 userId。
		userID: "U11336548",
	}
}

func randomPPDramaDeviceID() string {
	buf := make([]byte, 16)
	_, _ = rand.Read(buf)
	return "H5-" + base64.RawURLEncoding.EncodeToString(buf)[:21]
}

// Login 以游客设备身份登录，获取后续请求使用的 userId / sessionId。
func (c *PPDramaClient) Login(ctx context.Context) error {
	var resp struct {
		UserID    flexString `json:"userId"`
		SessionID string     `json:"sessionId"`
	}
	if err := c.call(ctx, "/s-d/users/deviceLogin", map[string]any{}, &resp); err != nil {
		return err
	}
	if resp.SessionID == "" {
		return fmt.Errorf("deviceLogin returned empty sessionId")
	}
	c.mu.Lock()
	c.userID = resp.UserID.String()
	c.sessionID = resp.SessionID
	base := c.lastBaseURL
	c.mu.Unlock()
	fmt.Printf("[采集] 登录源站成功：base_url=%s user_id=%s\n", base, resp.UserID.String())
	return nil
}

// Call 调用加密接口，会话失效时自动重新登录并重试一次。
func (c *PPDramaClient) Call(ctx context.Context, path string, params map[string]any, out any) error {
	err := c.call(ctx, path, params, out)
	var apiErr ppDramaAPIError
	if asPPDramaAPIError(err, &apiErr) && (apiErr.Code == ppDramaCodeSessionInvalid || apiErr.Code == ppDramaCodeSessionExpired) {
		if loginErr := c.Login(ctx); loginErr != nil {
			return loginErr
		}
		return c.call(ctx, path, params, out)
	}
	return err
}

func asPPDramaAPIError(err error, target *ppDramaAPIError) bool {
	if e, ok := err.(ppDramaAPIError); ok {
		*target = e
		return true
	}
	return false
}

func (c *PPDramaClient) call(ctx context.Context, path string, params map[string]any, out any) error {
	var lastErr error
	for _, base := range c.urls() {
		err := c.callBase(ctx, base, path, params, out)
		if err == nil {
			c.mu.Lock()
			c.lastBaseURL = base
			c.mu.Unlock()
			return nil
		}
		// 业务错误说明源站可达，换备用域名也无意义。
		if _, ok := err.(ppDramaAPIError); ok {
			return err
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		lastErr = err
	}
	return lastErr
}

func (c *PPDramaClient) callBase(ctx context.Context, base, path string, params map[string]any, out any) error {
	t := strconv.FormatInt(time.Now().UnixMilli(), 10)
	key, iv := c.keyIV(t)
	body := map[string]any{
		"timezone":   "Asia/Karachi",
		"version":    "1.0.0",
		"channelId":  c.cfg.ChannelID,
		"channelId2": hostOf(base),
		"t":          t,
	}
	for k, v := range params {
		body[k] = v
	}
	body["sign"] = ppDramaSign(body, c.cfg.SignKey, path)
	plain, err := json.Marshal(body)
	if err != nil {
		return err
	}
	encrypted, err := ppDramaEncrypt(plain, key, iv)
	if err != nil {
		return err
	}

	fullURL := base + path
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, fullURL, strings.NewReader(encrypted))
	if err != nil {
		return err
	}
	c.mu.Lock()
	userID, sessionID := c.userID, c.sessionID
	c.mu.Unlock()
	req.Header.Set("content-type", "text/plain")
	req.Header.Set("accept", "application/json, text/plain, */*")
	req.Header.Set("t", t)
	req.Header.Set("userId", userID)
	req.Header.Set("sessionId", sessionID)
	req.Header.Set("deviceId", c.cfg.DeviceID)
	req.Header.Set("bundleId", c.cfg.BundleID)
	req.Header.Set("encrypt", "true")
	req.Header.Set("deviceType", "H5-pc")
	req.Header.Set("lang", "cn")
	req.Header.Set("origin", base)
	req.Header.Set("referer", base+"/")
	req.Header.Set("user-agent", "Mozilla/5.0 (Linux; Android 6.0; Nexus 5 Build/MRA58N) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/148.0.0.0 Mobile Safari/537.36")

	resp, err := c.http.Do(req)
	if err != nil {
		return err
	}
	data, err := io.ReadAll(resp.Body)
	resp.Body.Close()
	if err != nil {
		return err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("%s returned %s: %s", fullURL, resp.Status, responsePreview(data, 200))
	}
	var env ppDramaEnvelope
	if err := json.Unmarshal(data, &env); err != nil {
		return fmt.Errorf("%s invalid json: %v body_preview=%s", fullURL, err, responsePreview(data, 200))
	}
	if env.Code != ppDramaCodeOK {
		return ppDramaAPIError{Path: path, Code: env.Code, Msg: env.Msg}
	}
	if out == nil {
		return nil
	}
	payload := []byte(env.Data)
	var cipherText string
	if json.Unmarshal(env.Data, &cipherText) == nil {
		if cipherText == "" {
			return nil
		}
		payload, err = ppDramaDecrypt(cipherText, key, iv)
		if err != nil {
			return fmt.Errorf("%s decrypt failed: %w", fullURL, err)
		}
	}
	if err := json.Unmarshal(payload, out); err != nil {
		return fmt.Errorf("%s invalid data json: %v data_preview=%s", fullURL, err, responsePreview(payload, 200))
	}
	return nil
}

// keyIV 按前端规则生成 AES key/iv：key 随请求时间戳变化，iv 由设备号决定。
func (c *PPDramaClient) keyIV(t string) (key, iv []byte) {
	k := c.cfg.SignKey[:4] + c.cfg.BundleID[:6] + t[len(t)-6:]
	v := c.cfg.DeviceID[:6] + c.cfg.SignKey[len(c.cfg.SignKey)-4:] + c.cfg.BundleID[len(c.cfg.BundleID)-6:]
	return []byte(k), []byte(v)
}

// Fetch 下载封面等资源；源站图片做了字节翻转/异或混淆，这里还原为原始图片字节。
func (c *PPDramaClient) Fetch(ctx context.Context, sourceURL string, maxBytes int64) (storage.FetchResult, error) {
	sourceURL = strings.TrimSpace(sourceURL)
	if sourceURL == "" {
		return storage.FetchResult{}, fmt.Errorf("source url is required")
	}
	if strings.HasPrefix(sourceURL, "//") {
		sourceURL = "https:" + sourceURL
	}
	if maxBytes <= 0 {
		maxBytes = 20 * 1024 * 1024
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, sourceURL, nil)
	if err != nil {
		return storage.FetchResult{}, err
	}
	req.Header.Set("user-agent", "Mozilla/5.0 (Linux; Android 6.0; Nexus 5 Build/MRA58N) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/148.0.0.0 Mobile Safari/537.36")
	req.Header.Set("referer", c.baseURL+"/")
	resp, err := c.http.Do(req)
	if err != nil {
		return storage.FetchResult{}, err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxBytes+1))
	if err != nil {
		return storage.FetchResult{}, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return storage.FetchResult{}, fmt.Errorf("%s returned %s: %s", sourceURL, resp.Status, responsePreview(data, 200))
	}
	if int64(len(data)) > maxBytes {
		return storage.FetchResult{}, fmt.Errorf("%s exceeded max download size %d bytes", sourceURL, maxBytes)
	}
	decoded := ppDramaDecodeImage(data)
	contentType := resp.Header.Get("content-type")
	if !bytes.Equal(decoded, data) {
		contentType = http.DetectContentType(decoded)
	}
	return storage.FetchResult{Data: decoded, ContentType: contentType, FinalURL: resp.Request.URL.String()}, nil
}

func (c *PPDramaClient) urls() []string {
	urls := []string{c.baseURL}
	for _, item := range c.backups {
		if item = strings.TrimRight(strings.TrimSpace(item), "/"); item != "" {
			urls = append(urls, item)
		}
	}
	// 上次成功的域名优先。
	c.mu.Lock()
	last := c.lastBaseURL
	c.mu.Unlock()
	if last != "" && last != urls[0] {
		ordered := []string{last}
		for _, u := range urls {
			if u != last {
				ordered = append(ordered, u)
			}
		}
		return ordered
	}
	return urls
}

func hostOf(base string) string {
	if parsed, err := url.Parse(base); err == nil && parsed.Host != "" {
		return parsed.Host
	}
	return base
}

// ppDramaSign 复刻前端签名：按 key 排序拼接参数值，追加 signKey 与接口路径后取 MD5 大写。
func ppDramaSign(params map[string]any, signKey, path string) string {
	keys := make([]string, 0, len(params))
	for k := range params {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var b strings.Builder
	for _, k := range keys {
		b.WriteString(ppDramaValueString(params[k]))
	}
	b.WriteString(signKey)
	b.WriteString(path)
	sum := md5.Sum([]byte(b.String()))
	return strings.ToUpper(hex.EncodeToString(sum[:]))
}

// ppDramaValueString 与 JS 的 value.toString() 保持一致。
func ppDramaValueString(v any) string {
	switch value := v.(type) {
	case string:
		return value
	case bool:
		return strconv.FormatBool(value)
	case int:
		return strconv.Itoa(value)
	case int64:
		return strconv.FormatInt(value, 10)
	case float64:
		return strconv.FormatFloat(value, 'f', -1, 64)
	default:
		return fmt.Sprint(value)
	}
}

func ppDramaEncrypt(plain, key, iv []byte) (string, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return "", err
	}
	// ZeroPadding：长度已对齐时不追加填充块（与 CryptoJS 一致）。
	if rem := len(plain) % aes.BlockSize; rem != 0 {
		plain = append(plain, make([]byte, aes.BlockSize-rem)...)
	}
	out := make([]byte, len(plain))
	cipher.NewCBCEncrypter(block, iv).CryptBlocks(out, plain)
	return base64.StdEncoding.EncodeToString(out), nil
}

func ppDramaDecrypt(text string, key, iv []byte) ([]byte, error) {
	raw, err := base64.StdEncoding.DecodeString(strings.Join(strings.Fields(text), ""))
	if err != nil {
		return nil, err
	}
	if len(raw) == 0 || len(raw)%aes.BlockSize != 0 {
		return nil, fmt.Errorf("invalid ciphertext length %d", len(raw))
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	out := make([]byte, len(raw))
	cipher.NewCBCDecrypter(block, iv).CryptBlocks(out, raw)
	return bytes.TrimRight(out, "\x00"), nil
}

// ppDramaDecodeImage 还原混淆图片：前端 decryptImage 默认整体字节翻转，另一模式为逐字节异或 136。
// 已是正常图片格式的数据原样返回。
func ppDramaDecodeImage(data []byte) []byte {
	if len(data) < 4 || isKnownImage(data) {
		return data
	}
	reversed := make([]byte, len(data))
	for i, b := range data {
		reversed[len(data)-1-i] = b
	}
	if isKnownImage(reversed) {
		return reversed
	}
	xored := make([]byte, len(data))
	for i, b := range data {
		xored[i] = b ^ 136
	}
	if isKnownImage(xored) {
		return xored
	}
	return data
}

func isKnownImage(data []byte) bool {
	switch {
	case bytes.HasPrefix(data, []byte{0xFF, 0xD8, 0xFF}):
		return true
	case bytes.HasPrefix(data, []byte("\x89PNG")):
		return true
	case bytes.HasPrefix(data, []byte("GIF8")):
		return true
	case len(data) >= 12 && bytes.HasPrefix(data, []byte("RIFF")) && string(data[8:12]) == "WEBP":
		return true
	}
	return false
}
