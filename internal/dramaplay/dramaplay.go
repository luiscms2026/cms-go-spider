// Package dramaplay 处理「播放地址会过期」的短剧剧集：采集时只保存播放引用（Ref），
// OpenAPI 在播放时经 Resolver 向源站换取新签名地址并 302 跳转。
package dramaplay

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"
)

// Ref 为写入 xjmh_chapter.source_content 的播放引用；content 保持为空，由 OpenAPI 生成代理地址。
type Ref struct {
	// Resolver 为解析器名称，例如 xjmh、huangguo。
	Resolver string `json:"resolver"`
	// ID 为源站作品/视频 ID。
	ID string `json:"id"`
	// Ep 为剧集序号（从 1 开始），单集视频为 1。
	Ep int `json:"ep,omitempty"`
}

// Encode 返回 Ref 的 JSON 文本。
func (r Ref) Encode() string {
	data, _ := json.Marshal(r)
	return string(data)
}

// Parse 从 source_content 解析播放引用；不是播放引用（如 PP短剧 的播放地址 JSON 数组）时 ok=false。
func Parse(sourceContent string) (Ref, bool) {
	text := strings.TrimSpace(sourceContent)
	if !strings.HasPrefix(text, `{"resolver"`) {
		return Ref{}, false
	}
	var ref Ref
	if err := json.Unmarshal([]byte(text), &ref); err != nil || ref.Resolver == "" || ref.ID == "" {
		return Ref{}, false
	}
	return ref, true
}

// PPDramaResolver 为 PP短剧 播放地址签名解析器名称。PP短剧 剧集保存固定 m3u8 地址，
// 但 CDN 只接受播放时现签的 ?sign=&t= 地址（约 10~30 分钟过期），因此同样经 OpenAPI 代理。
const PPDramaResolver = "ppdrama"

// PPDramaRef 为 PP短剧 剧集（作品 ID 为纯数字、content 为 http(s) 播放地址）生成签名引用；ID 为原始播放地址。
func PPDramaRef(bookID, content string) (Ref, bool) {
	bookID = strings.TrimSpace(bookID)
	content = strings.TrimSpace(content)
	if bookID == "" || strings.Trim(bookID, "0123456789") != "" {
		return Ref{}, false
	}
	lower := strings.ToLower(content)
	if !strings.HasPrefix(lower, "http://") && !strings.HasPrefix(lower, "https://") {
		return Ref{}, false
	}
	return Ref{Resolver: PPDramaResolver, ID: content}, true
}

// HuangguoTagsIDPrefix 为黄果短剧官网（huangguo.com 标签页）作品、剧集与分类 ID 的前缀；
// 该站内容只经 OpenAPI /api/provide/huangguo/vod 输出，不出现在 /api/provide/vod。
const HuangguoTagsIDPrefix = "hgt_"

// XyezyIDPrefix 为星夜资源站（xyezy.com）作品、剧集与分类 ID 的前缀；
// 该站内容只经 OpenAPI /api/provide/xyezy/vod 输出，不出现在 /api/provide/vod。
const XyezyIDPrefix = "xye_"

// Resolver 向源站换取剧集当前可播放的 m3u8 地址。
type Resolver interface {
	Resolve(ctx context.Context, ref Ref) (string, error)
}

// ErrUnknownResolver 表示没有为 Ref.Resolver 注册解析器（例如 openapi 未配置对应源站）。
var ErrUnknownResolver = errors.New("unknown drama play resolver")

// Registry 按名称分发解析请求，并在各自的有效期内缓存解析结果，避免每次播放都请求源站。
type Registry struct {
	now     func() time.Time
	mu      sync.Mutex
	entries map[string]registryEntry
	cache   map[Ref]cachedURL
}

type registryEntry struct {
	resolver Resolver
	ttl      time.Duration
}

type cachedURL struct {
	url     string
	expires time.Time
}

// NewRegistry 创建空的解析器注册表。
func NewRegistry() *Registry {
	return &Registry{now: time.Now, entries: map[string]registryEntry{}, cache: map[Ref]cachedURL{}}
}

// Register 注册解析器；ttl 为解析结果的缓存时长，需明显短于源站签名有效期。
func (r *Registry) Register(name string, resolver Resolver, ttl time.Duration) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.entries[name] = registryEntry{resolver: resolver, ttl: ttl}
}

// Resolve 返回缓存中未过期的地址，否则调用对应解析器并缓存。
func (r *Registry) Resolve(ctx context.Context, ref Ref) (string, error) {
	r.mu.Lock()
	entry, ok := r.entries[ref.Resolver]
	cached, hit := r.cache[ref]
	now := r.now()
	if hit && now.After(cached.expires) {
		delete(r.cache, ref)
		hit = false
	}
	r.mu.Unlock()
	if !ok {
		return "", fmt.Errorf("%w: %s", ErrUnknownResolver, ref.Resolver)
	}
	if hit {
		return cached.url, nil
	}
	url, err := entry.resolver.Resolve(ctx, ref)
	if err != nil {
		return "", err
	}
	if entry.ttl > 0 {
		r.mu.Lock()
		r.cache[ref] = cachedURL{url: url, expires: now.Add(entry.ttl)}
		r.mu.Unlock()
	}
	return url, nil
}
