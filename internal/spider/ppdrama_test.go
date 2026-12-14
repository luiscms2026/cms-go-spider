package spider

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"maccms_spider/internal/config"
)

// fakePPDramaServer 模拟 PP短剧加密接口：校验签名、解密请求体、加密响应 data。
type fakePPDramaServer struct {
	t        *testing.T
	cfg      config.PPDramaConfig
	mu       sync.Mutex
	calls    []string
	bodies   map[string][]map[string]any
	handlers map[string]func(body map[string]any) (int, any)
}

func newFakePPDramaServer(t *testing.T) (*fakePPDramaServer, *httptest.Server) {
	f := &fakePPDramaServer{
		t:        t,
		cfg:      config.DefaultPPDramaConfig(),
		bodies:   map[string][]map[string]any{},
		handlers: map[string]func(map[string]any) (int, any){},
	}
	f.handlers["/s-d/users/deviceLogin"] = func(map[string]any) (int, any) {
		return ppDramaCodeOK, map[string]any{"userId": "2777057", "sessionId": "sess-1"}
	}
	return f, httptest.NewServer(http.HandlerFunc(f.serve))
}

func (f *fakePPDramaServer) serve(w http.ResponseWriter, r *http.Request) {
	raw, _ := io.ReadAll(r.Body)
	t := r.Header.Get("t")
	deviceID := r.Header.Get("deviceId")
	if len(t) < 6 || len(deviceID) < 6 || r.Header.Get("encrypt") != "true" {
		http.Error(w, "bad headers", http.StatusBadRequest)
		return
	}
	key := []byte(f.cfg.SignKey[:4] + f.cfg.BundleID[:6] + t[len(t)-6:])
	iv := []byte(deviceID[:6] + f.cfg.SignKey[len(f.cfg.SignKey)-4:] + f.cfg.BundleID[len(f.cfg.BundleID)-6:])
	plain, err := ppDramaDecrypt(string(raw), key, iv)
	if err != nil {
		f.t.Errorf("decrypt request %s: %v", r.URL.Path, err)
		http.Error(w, "bad body", http.StatusBadRequest)
		return
	}
	var body map[string]any
	if err := json.Unmarshal(plain, &body); err != nil {
		f.t.Errorf("request json %s: %v", r.URL.Path, err)
		return
	}
	sign, _ := body["sign"].(string)
	delete(body, "sign")
	if want := ppDramaSign(body, f.cfg.SignKey, r.URL.Path); sign != want {
		f.t.Errorf("bad sign for %s: got %s want %s", r.URL.Path, sign, want)
	}
	f.mu.Lock()
	f.calls = append(f.calls, r.URL.Path)
	f.bodies[r.URL.Path] = append(f.bodies[r.URL.Path], body)
	handler := f.handlers[r.URL.Path]
	f.mu.Unlock()
	if handler == nil {
		http.NotFound(w, r)
		return
	}
	code, data := handler(body)
	resp := map[string]any{"code": code, "msg": "成功"}
	if data != nil {
		payload, _ := json.Marshal(data)
		enc, _ := ppDramaEncrypt(payload, key, iv)
		resp["data"] = enc
	}
	_ = json.NewEncoder(w).Encode(resp)
}

func (f *fakePPDramaServer) called(path string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for _, c := range f.calls {
		if c == path {
			n++
		}
	}
	return n
}

const testPPDramaList = `[
 {"vod_id":232,"vod_name":"假太监真龙尊","vod_pic":"https://img.test/232.jpeg","vod_hits":270781,"coins":20,"hasPreview":1,"startFeeEpisode":2,"unlockType":4,"extra":{"totalEpisodes":3,"genres":"悬疑剧情","serialFlag":2,"desc":"d"}},
 {"vod_id":274,"vod_name":"连载短剧","vod_pic":"https://img.test/274.webp","vod_hits":40693,"coins":0,"hasPreview":0,"startFeeEpisode":2,"unlockType":2,"extra":{"totalEpisodes":2,"genres":"人妻熟女","serialFlag":1,"desc":"d"}}
]`

func registerTestPPDramaCatalog(f *fakePPDramaServer) {
	f.handlers["/s-d/users/appConfig"] = func(map[string]any) (int, any) {
		return ppDramaCodeOK, map[string]any{"appConfig": map[string]any{"filterGenresList": []string{"悬疑剧情", "人妻熟女"}}}
	}
	f.handlers["/s-d/content/filterVideo"] = func(body map[string]any) (int, any) {
		var list []any
		if body["pageNo"] == float64(0) {
			_ = json.Unmarshal([]byte(testPPDramaList), &list)
		}
		return ppDramaCodeOK, map[string]any{"filterVideoList": list}
	}
	f.handlers["/s-d/content/queryDramaDetail"] = func(body map[string]any) (int, any) {
		switch body["contentId"] {
		case "232":
			return ppDramaCodeOK, map[string]any{
				"videoEpisodeList": []any{
					map[string]any{"episodeId": 1250, "playUrls": []any{map[string]any{"playUrl": "https://v.test/1250/playlist.m3u8", "rztName": "1080P"}}},
					map[string]any{"episodeId": 1251},
					map[string]any{"episodeId": 1252},
				},
				"videoRes": map[string]any{"vod_id": 232, "vod_name": "假太监真龙尊", "coins": 20, "hasPreview": 1, "startFeeEpisode": 2, "extra": map[string]any{"totalEpisodes": 3, "genres": "悬疑剧情", "serialFlag": 2}},
			}
		case "274":
			return ppDramaCodeOK, map[string]any{
				"videoEpisodeList": []any{
					map[string]any{"episodeId": 2001, "playUrls": []any{map[string]any{"playUrl": "https://v.test/2001/playlist.m3u8", "rztName": "720P"}}},
					map[string]any{"episodeId": 2002},
				},
			}
		}
		return 20000, nil
	}
}

func newTestPPDramaService(t *testing.T, url string) *PPDramaService {
	client := NewPPDramaClient(url, nil, 0, config.PPDramaConfig{PageSize: 30})
	return NewPPDramaService(newFakeDB(t), client, config.SpiderConfig{FetchChapters: true})
}

func TestPPDramaCryptoRoundTripMatchesZeroPadding(t *testing.T) {
	key, iv := []byte("L09ocom.dr123456"), []byte("H5-vWNakik5.dj77")
	for _, text := range []string{"{}", `{"a":"中文"}`, strings.Repeat("x", 16)} {
		enc, err := ppDramaEncrypt([]byte(text), key, iv)
		if err != nil {
			t.Fatal(err)
		}
		dec, err := ppDramaDecrypt(enc, key, iv)
		if err != nil {
			t.Fatal(err)
		}
		if string(dec) != text {
			t.Fatalf("round trip: got %q want %q", dec, text)
		}
	}
	// 16 字节整块时不追加填充块（CryptoJS ZeroPadding 行为）。
	enc, _ := ppDramaEncrypt(bytes.Repeat([]byte("x"), 16), key, iv)
	if len(enc) != 24 {
		t.Fatalf("expected one block ciphertext, got %d base64 chars", len(enc))
	}
}

func TestPPDramaSignMatchesFrontendRule(t *testing.T) {
	// 取自真实请求：/s-d/users/appConfig，t=1790411094989。
	params := map[string]any{"timezone": "Asia/Karachi", "version": "1.0.0", "channelId": 102, "channelId2": "www.cfdstu.cc:7788", "t": "1790411094989"}
	if got := ppDramaSign(params, "L09oo_9oR#^pakik", "/s-d/users/appConfig"); got != "8AC037890F3AC7D123E0A595D7A30C00" {
		t.Fatalf("unexpected sign %s", got)
	}
}

func TestPPDramaDecodeImageRestoresReversedAndXoredBytes(t *testing.T) {
	jpeg := []byte{0xFF, 0xD8, 0xFF, 0xE0, 1, 2, 3, 0xFF, 0xD9}
	reversed := make([]byte, len(jpeg))
	xored := make([]byte, len(jpeg))
	for i, b := range jpeg {
		reversed[len(jpeg)-1-i] = b
		xored[i] = b ^ 136
	}
	for name, in := range map[string][]byte{"plain": jpeg, "reversed": reversed, "xored": xored} {
		if got := ppDramaDecodeImage(in); !bytes.Equal(got, jpeg) {
			t.Fatalf("%s: got %x want %x", name, got, jpeg)
		}
	}
}

func TestPPDramaFetchDecodesObfuscatedCover(t *testing.T) {
	webp := append([]byte("RIFF\x10\x00\x00\x00WEBPVP8 "), 1, 2, 3)
	reversed := make([]byte, len(webp))
	for i, b := range webp {
		reversed[len(webp)-1-i] = b
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("content-type", "image/webp")
		w.Write(reversed)
	}))
	defer server.Close()
	client := NewPPDramaClient("http://example.test", nil, 0, config.PPDramaConfig{})
	res, err := client.Fetch(context.Background(), server.URL+"/c.webp", 0)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(res.Data, webp) || res.ContentType != "image/webp" {
		t.Fatalf("unexpected fetch result %q %s", res.Data, res.ContentType)
	}
}

func TestPPDramaStartSavesGenresDramasAndEpisodes(t *testing.T) {
	f, server := newFakePPDramaServer(t)
	defer server.Close()
	registerTestPPDramaCatalog(f)
	service := newTestPPDramaService(t, server.URL)

	if err := service.Start(context.Background()); err != nil {
		t.Fatal(err)
	}

	if f.called("/s-d/users/deviceLogin") != 1 || f.called("/s-d/content/queryDramaDetail") != 2 {
		t.Fatalf("unexpected calls %v", f.calls)
	}
	body := f.bodies["/s-d/content/filterVideo"][0]
	if body["sort"] != "new" || body["pageSize"] != float64(30) || body["channelId2"] != strings.TrimPrefix(server.URL, "http://") {
		t.Fatalf("unexpected filterVideo body %#v", body)
	}
	// 题材 → xjmh_category
	assertExecContains(t, "INSERT INTO xjmh_category")
	assertExecArg(t, "悬疑剧情")
	// 短剧 → xjmh_book：id、type、标题、集数、播放量、vip_free、完结状态、题材、封面
	assertExecArgAt(t, "INSERT INTO xjmh_book", 1, "232")
	assertExecArgAt(t, "INSERT INTO xjmh_book", 2, "drama")
	assertExecArgAt(t, "INSERT INTO xjmh_book", 3, "假太监真龙尊")
	assertExecArgAt(t, "INSERT INTO xjmh_book", 4, int64(3))
	assertExecArgAt(t, "INSERT INTO xjmh_book", 5, "270781")
	assertExecArgAt(t, "INSERT INTO xjmh_book", 6, false)
	assertExecArgAt(t, "INSERT INTO xjmh_book", 7, int64(1))
	assertExecArgAt(t, "INSERT INTO xjmh_book", 8, "悬疑剧情")
	assertExecArgAt(t, "INSERT INTO xjmh_book", 9, `["悬疑剧情"]`)
	assertExecArgAt(t, "INSERT INTO xjmh_book", 10, "https://img.test/232.jpeg")
	// 剧集 → xjmh_chapter
	assertExecContains(t, "INSERT INTO xjmh_chapter")
	assertExecArg(t, "1250")
	assertExecArg(t, "预告")
	assertExecArg(t, "第1集")
	assertExecArgContains(t, `"playUrl":"https://v.test/1250/playlist.m3u8"`)
	assertExecArg(t, "https://v.test/1250/playlist.m3u8")
	assertExecArg(t, "2001")
	// 付费/会员剧集没有播放地址，不入库。
	assertExecArgMissing(t, "1251")
	assertExecArgMissing(t, "1252")
	assertExecArgMissing(t, "2002")
	assertExecContains(t, "app_cj_log")
}

func TestPPDramaSkipsDramaWithoutPlayableEpisode(t *testing.T) {
	f, server := newFakePPDramaServer(t)
	defer server.Close()
	registerTestPPDramaCatalog(f)
	catalogDetail := f.handlers["/s-d/content/queryDramaDetail"]
	f.handlers["/s-d/content/queryDramaDetail"] = func(body map[string]any) (int, any) {
		if body["contentId"] == "274" {
			return ppDramaCodeOK, map[string]any{
				"videoEpisodeList": []any{map[string]any{"episodeId": 2001}, map[string]any{"episodeId": 2002}},
			}
		}
		return catalogDetail(body)
	}
	service := newTestPPDramaService(t, server.URL)

	if err := service.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	assertExecArgAt(t, "INSERT INTO xjmh_book", 1, "232")
	assertExecArgMissingInQuery(t, "INSERT INTO xjmh_book", "274")
	assertExecArgMissing(t, "2001")

	if err := service.CollectOne(context.Background(), "comic", "274", ""); err == nil || !strings.Contains(err.Error(), "no playable episode") {
		t.Fatalf("expected no playable episode error, got %v", err)
	}
}

func TestPPDramaEpisodeAccessMapping(t *testing.T) {
	paid := ppDramaVideo{Coins: 20, HasPreview: 1, StartFeeEpisode: 2}
	preview := ppDramaChapterItem(paid, 0, ppDramaEpisode{EpisodeID: "1", PlayURLs: []ppDramaPlayURL{{PlayURL: "u"}}})
	if preview.Title != "预告" || !preview.FreeFlag || v220NeedGold(preview) != 1 || !strings.Contains(preview.SourceContent, `"playUrl":"u"`) || preview.Content != "u" {
		t.Fatalf("unexpected preview item %#v", preview)
	}
	locked := ppDramaChapterItem(paid, 1, ppDramaEpisode{EpisodeID: "2"})
	if locked.Title != "第1集" || locked.FreeFlag || v220NeedGold(locked) != 2 || locked.SourceContent != "" || locked.Content != "" {
		t.Fatalf("unexpected paid item %#v", locked)
	}
	vip := ppDramaChapterItem(ppDramaVideo{Coins: 0, StartFeeEpisode: 2}, 1, ppDramaEpisode{EpisodeID: "3"})
	if vip.Title != "第2集" || v220NeedGold(vip) != 3 {
		t.Fatalf("unexpected vip item %#v", vip)
	}
	free := ppDramaChapterItem(ppDramaVideo{Coins: 20, LimitedTimeFree: true}, 3, ppDramaEpisode{EpisodeID: "4"})
	if v220NeedGold(free) != 1 {
		t.Fatalf("expected limited-time free episode, got %#v", free)
	}
}

func TestPPDramaIncrementalSkipsCompletedLocalDrama(t *testing.T) {
	f, server := newFakePPDramaServer(t)
	defer server.Close()
	registerTestPPDramaCatalog(f)
	client := NewPPDramaClient(server.URL, nil, 0, config.PPDramaConfig{})
	db := newFakeDBWithBookStates(t, map[string]fakeBookState{
		"drama|232": {exists: true, chapterCount: 3, sourceStatus: 1},
	})
	service := NewPPDramaService(db, client, config.SpiderConfig{FetchChapters: true})

	if err := service.StartIncremental(context.Background()); err != nil {
		t.Fatal(err)
	}

	for _, body := range f.bodies["/s-d/content/queryDramaDetail"] {
		if body["contentId"] == "232" {
			t.Fatal("completed local drama should not be re-fetched")
		}
	}
	if f.called("/s-d/content/queryDramaDetail") != 1 {
		t.Fatalf("expected detail only for new drama, calls %v", f.calls)
	}
	assertExecArgMissingInQuery(t, "INSERT INTO xjmh_book", "232")
}

func TestPPDramaCollectOneSavesRequestedEpisodeOnly(t *testing.T) {
	f, server := newFakePPDramaServer(t)
	defer server.Close()
	registerTestPPDramaCatalog(f)
	service := newTestPPDramaService(t, server.URL)

	if err := service.CollectOne(context.Background(), "drama", "232", "1250"); err != nil {
		t.Fatal(err)
	}
	assertExecArg(t, "1250")
	assertExecArgMissing(t, "1251")
	assertExecArgMissing(t, "1252")

	if err := service.CollectOne(context.Background(), "drama", "232", "1251"); err == nil || !strings.Contains(err.Error(), "no play url") {
		t.Fatalf("expected no play url error, got %v", err)
	}

	if err := service.CollectOne(context.Background(), "novel", "232", ""); err == nil {
		t.Fatal("expected unsupported type error")
	}
	if err := service.CollectOne(context.Background(), "comic", "232", "9999"); err == nil {
		t.Fatal("expected chapter not found error")
	}
}

func TestPPDramaCallReloginsWhenSessionExpires(t *testing.T) {
	f, server := newFakePPDramaServer(t)
	defer server.Close()
	expired := true
	f.handlers["/s-d/users/appConfig"] = func(map[string]any) (int, any) {
		if expired {
			expired = false
			return ppDramaCodeSessionInvalid, nil
		}
		return ppDramaCodeOK, map[string]any{"appConfig": map[string]any{}}
	}
	client := NewPPDramaClient(server.URL, nil, 0, config.PPDramaConfig{})
	var out ppDramaAppConfig
	if err := client.Call(context.Background(), "/s-d/users/appConfig", map[string]any{}, &out); err != nil {
		t.Fatal(err)
	}
	if f.called("/s-d/users/deviceLogin") != 1 || f.called("/s-d/users/appConfig") != 2 {
		t.Fatalf("expected relogin and retry, calls %v", f.calls)
	}
}
