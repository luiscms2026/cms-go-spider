package spider

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"testing"

	"maccms_spider/internal/config"
	"maccms_spider/internal/dramaplay"
	"maccms_spider/internal/storage"
)

// nextFlightHTML 把 RSC 行按站点的方式分块写入 self.__next_f.push。
func nextFlightHTML(rows ...string) string {
	flight := []rune(strings.Join(rows, "\n") + "\n")
	var b strings.Builder
	b.WriteString("<html><body>")
	for len(flight) > 0 {
		n := min(len(flight), 40)
		chunk, _ := json.Marshal(string(flight[:n]))
		b.WriteString(`<script>self.__next_f.push([1,` + string(chunk) + `])</script>`)
		flight = flight[n:]
	}
	b.WriteString("</body></html>")
	return b.String()
}

func TestParseHuangguoTagPage(t *testing.T) {
	html := nextFlightHTML(
		`5:[null,[["$","script","CollectionPage-0",{"type":"application/ld+json"}]],"$L17"]`,
		`17:["$","$L18",null,{"title":"果果女神","path":"/tags/guoguonvshen","page":1,"videos":[`+
			`{"id":"6acb5db1bc28aa7e48532b8d","seoSlug":"xiabanhoudeduizhang","title":"下班后的队长","cover":"cf230705/image/a.jpg","actors":["姜汉娜 Hana"],"status":"completed","totalEpisode":1,"currentEpisode":1,"tags":[{"name":"日常"},{"name":"黄果原创"}]},`+
			`{"id":"6ae1ef6db350f61bce4b9abe","seoSlug":"jxjlsyj","title":"驾校教练 - 黄果短剧(huangguo.com)","status":"updating","totalEpisode":9,"currentEpisode":9}`+
			`],"hasNext":true,"totalPages":"$undefined"}]`,
	)
	list, err := parseHuangguoTagPage(html)
	if err != nil {
		t.Fatal(err)
	}
	if list.Title != "果果女神" || !list.HasNext || len(list.Videos) != 2 {
		t.Fatalf("unexpected list: %+v", list)
	}
	v := list.Videos[0]
	if v.ID != "6acb5db1bc28aa7e48532b8d" || v.SeoSlug != "xiabanhoudeduizhang" || v.Cover != "cf230705/image/a.jpg" || v.Actors[0] != "姜汉娜 Hana" {
		t.Fatalf("unexpected video: %+v", v)
	}
	if got := strings.Join(v.tagNames(), ","); got != "日常" {
		t.Fatalf("expected brand tag removed, got %q", got)
	}
	if list.Videos[1].episodeCount() != 9 {
		t.Fatalf("unexpected episode count: %d", list.Videos[1].episodeCount())
	}
}

func TestParseHuangguoVideoPage(t *testing.T) {
	html := nextFlightHTML(
		`1a:["$","$L18",null,{"videoId":"jxjlsyj","initialVideo":{"id":"6ae1ef6db350f61bce4b9abe","seoSlug":"jxjlsyj","title":"驾校教练","description":"简介","playTime":93,` +
			`"episodes":[{"chapterId":"c1","episode":1,"title":"驾校教练","url":"bktappupdata/sp/uz/a.m3u8"}],"relatedVideos":[{"id":"other"}]},"from":"$undefined"}]`,
	)
	v, err := parseHuangguoVideoPage(html)
	if err != nil {
		t.Fatal(err)
	}
	if v.ID != "6ae1ef6db350f61bce4b9abe" || v.Description != "简介" || v.PlayTime != 93 || len(v.Episodes) != 1 || v.Episodes[0].URL != "bktappupdata/sp/uz/a.m3u8" {
		t.Fatalf("unexpected detail: %+v", v)
	}
	if _, err := parseHuangguoVideoPage("<html></html>"); err == nil {
		t.Fatal("expected error for page without flight data")
	}
}

func TestHuangguoTagsConfig(t *testing.T) {
	tags, err := HuangguoTags(config.HuangguoTagsDramaConfig{URLs: []string{"https://huangguo.com/tags/guoguonvshen", "https://huangguo.com/tags/guoguonvshen/", " "}})
	if err != nil {
		t.Fatal(err)
	}
	if len(tags) != 1 || tags[0].Origin != "https://huangguo.com" || tags[0].Path != "/tags/guoguonvshen" || tags[0].Slug != "guoguonvshen" {
		t.Fatalf("unexpected tags: %+v", tags)
	}
	if huangguoTagsCategoryID(tags[0].Slug) != "hgt_guoguonvshen" {
		t.Fatalf("unexpected category id: %s", huangguoTagsCategoryID(tags[0].Slug))
	}
	for _, bad := range []string{"https://huangguo.com/videos/abc", "huangguo.com/tags/x", "https://huangguo.com/tags/huanlian"} {
		if _, err := HuangguoTags(config.HuangguoTagsDramaConfig{URLs: []string{bad}}); err == nil {
			t.Fatalf("expected error for %s", bad)
		}
	}
}

func TestHuangguoTagsHelpers(t *testing.T) {
	if got := huangguoTagsTitle("梦境同居 - VR虚拟女友 - 黄果短剧(huangguo.com)"); got != "梦境同居 - VR虚拟女友" {
		t.Fatalf("unexpected title: %q", got)
	}
	if got := huangguoTagsTitle("下班后的队长"); got != "下班后的队长" {
		t.Fatalf("unexpected title: %q", got)
	}
	if huangguoTagsDuration(581) != "09:41" || huangguoTagsDuration(3725) != "1:02:05" || huangguoTagsDuration(0) != "" {
		t.Fatal("unexpected duration format")
	}
	for path, want := range map[string]bool{
		"bktadminup/sp/os/a.m3u8": true,
		"":                        false,
		"https://x.com/a.m3u8":    false,
		"../a.m3u8":               false,
		"a.m3u8?x=1":              false,
		"bktadminup/sp/os/a.ts":   false,
	} {
		if huangguoTagsValidPath(path) != want {
			t.Fatalf("huangguoTagsValidPath(%q) != %v", path, want)
		}
	}
	if huangguoTagsBlockedActor([]string{"倪妮 Nini"}) != "倪妮" || huangguoTagsBlockedActor([]string{"林浅浅 Ashle Lin"}) != "" {
		t.Fatal("unexpected blocked actor result")
	}
}

func TestHuangguoTagsPlayResolver(t *testing.T) {
	r := NewHuangguoTagsPlayResolver("https://media.example.com/")
	got, err := r.Resolve(context.Background(), dramaplay.Ref{Resolver: HuangguoTagsDramaResolver, ID: "6acb5db1bc28aa7e48532b8d/bktadminup/sp/a.m3u8", Ep: 1})
	if err != nil {
		t.Fatal(err)
	}
	if got != "https://media.example.com/officialWebsite/video/6acb5db1bc28aa7e48532b8d/m3u8/bktadminup/sp/a.m3u8" {
		t.Fatalf("unexpected url: %s", got)
	}
	for _, id := range []string{"noslash", "/a.m3u8", "id/../a.m3u8", "id/https://evil/a.m3u8"} {
		if _, err := r.Resolve(context.Background(), dramaplay.Ref{Resolver: HuangguoTagsDramaResolver, ID: id}); err == nil {
			t.Fatalf("expected error for %q", id)
		}
	}
}

type staticFetcher struct{ data []byte }

func (f staticFetcher) Fetch(context.Context, string, int64) (storage.FetchResult, error) {
	return storage.FetchResult{Data: append([]byte(nil), f.data...), ContentType: "application/octet-stream"}, nil
}

func TestHuangguoImageFetcherDecodesXOR(t *testing.T) {
	plain := append([]byte{0xFF, 0xD8, 0xFF, 0xE1}, bytes.Repeat([]byte{0x42}, 200)...)
	encoded := append([]byte(nil), plain...)
	for i := 0; i < 100; i++ {
		encoded[i] ^= huangguoImageXORKey[i%len(huangguoImageXORKey)]
	}
	got, err := HuangguoImageFetcher{Fetcher: staticFetcher{data: encoded}}.Fetch(context.Background(), "https://img/a.jpg", 0)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got.Data, plain) || got.ContentType != "image/jpeg" {
		t.Fatalf("image not decoded: ct=%s head=%x", got.ContentType, got.Data[:4])
	}
	// 未混淆的图片原样返回。
	got, err = HuangguoImageFetcher{Fetcher: staticFetcher{data: plain}}.Fetch(context.Background(), "https://img/a.jpg", 0)
	if err != nil || !bytes.Equal(got.Data, plain) || got.ContentType != "application/octet-stream" {
		t.Fatalf("plain image must pass through unchanged")
	}
}
