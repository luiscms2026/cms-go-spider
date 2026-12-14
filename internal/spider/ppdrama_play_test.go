package spider

import (
	"context"
	"testing"
	"time"

	"maccms_spider/internal/dramaplay"
)

// 签名样例取自 PP短剧 网页播放器的真实请求。
func TestPPDramaPlayResolverMatchesFrontendSign(t *testing.T) {
	r := NewPPDramaPlayResolver("")
	r.now = func() time.Time { return time.Unix(1790818201, 0) }
	got, err := r.Resolve(context.Background(), dramaplay.Ref{Resolver: dramaplay.PPDramaResolver,
		ID: "https://vvv.hdgpjs.cn/pltnres/20260918/6aacda5ce8098841d89c133a/playlist.m3u8"})
	if err != nil {
		t.Fatal(err)
	}
	want := "https://vvv.hdgpjs.cn/pltnres/20260918/6aacda5ce8098841d89c133a/playlist.m3u8?sign=43cebd15c4a931520811dcba2513f376&t=1790818201"
	if got != want {
		t.Fatalf("got %q want %q", got, want)
	}
	if _, err := r.Resolve(context.Background(), dramaplay.Ref{ID: "not a url"}); err == nil {
		t.Fatal("expected error for invalid url")
	}
}

func TestPPDramaRefOnlyForNumericBooksWithHTTPContent(t *testing.T) {
	if _, ok := dramaplay.PPDramaRef("240", "https://cdn.example/p.m3u8"); !ok {
		t.Fatal("expected pp ref")
	}
	for _, c := range [][2]string{{"hg_1", "https://x/p.m3u8"}, {"66a60f8278482033ec270620", "https://x/p.m3u8"}, {"240", ""}, {"240", `{"resolver":"x"}`}} {
		if _, ok := dramaplay.PPDramaRef(c[0], c[1]); ok {
			t.Fatalf("unexpected pp ref for %v", c)
		}
	}
}
