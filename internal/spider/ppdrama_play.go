package spider

import (
	"context"
	"crypto/md5"
	"encoding/hex"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"

	"maccms_spider/internal/dramaplay"
)

// defaultPPDramaPlaySignKey 为 PP短剧 前端播放器（initPlayer）给 m3u8 加签所用的固定密钥。
const defaultPPDramaPlaySignKey = "7ifPR0cs5jbVjMfc3QaPV1"

// PPDramaPlayResolver 复刻 PP短剧 前端加签：{playUrl}?sign=md5(key+path+t)&t={unix 秒}。
// CDN 只校验签名与时间（无需 Referer/Cookie），签名约 10~30 分钟内有效，因此播放时现签。
type PPDramaPlayResolver struct {
	signKey string
	now     func() time.Time
}

// NewPPDramaPlayResolver 创建 PP短剧 播放地址签名器；signKey 为空时使用前端内置密钥。
func NewPPDramaPlayResolver(signKey string) *PPDramaPlayResolver {
	if strings.TrimSpace(signKey) == "" {
		signKey = defaultPPDramaPlaySignKey
	}
	return &PPDramaPlayResolver{signKey: signKey, now: time.Now}
}

// Resolve 返回带当前签名的播放地址；ref.ID 为采集时保存的原始 m3u8 地址。
func (r *PPDramaPlayResolver) Resolve(_ context.Context, ref dramaplay.Ref) (string, error) {
	u, err := url.Parse(strings.TrimSpace(ref.ID))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return "", fmt.Errorf("invalid ppdrama play url: %q", ref.ID)
	}
	t := strconv.FormatInt(r.now().Unix(), 10)
	sum := md5.Sum([]byte(r.signKey + u.Path + t))
	q := u.Query()
	q.Set("sign", hex.EncodeToString(sum[:]))
	q.Set("t", t)
	u.RawQuery = q.Encode()
	return u.String(), nil
}
