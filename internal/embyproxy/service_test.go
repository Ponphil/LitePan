package embyproxy

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"litepan/internal/domain"
	"litepan/internal/playback"
	"litepan/internal/settings"
	"litepan/internal/store"
	"litepan/internal/strm"
)

func (s *Service) handle(w http.ResponseWriter, r *http.Request) {
	s.handleConfig("", w, r)
}

func TestOptionalURLAndSavedConfigValidation(t *testing.T) {
	in := UpdateRequest{Name: "媒体库", APIKey: "key", Port: "8097"}
	if cfg, err := ConfigFromUpdate(in); err != nil || cfg.EmbyURL != "" {
		t.Fatalf("空地址归一化：%+v，%v", cfg, err)
	}
	svc := testEmbyProxyService(t, "http://example.test")
	_, err := svc.Replace(t.Context(), true, []UpdateRequest{in})
	if ae, ok := domain.AsAppError(err); !ok || ae.Code != domain.CodeValidation {
		t.Fatalf("保存缺地址的配置应报校验错误：%v", err)
	}
	in.EmbyURL = "not-a-url"
	_, err = ConfigFromUpdate(in)
	if ae, ok := domain.AsAppError(err); !ok || ae.Code != domain.CodeValidation {
		t.Fatalf("地址格式错误应报校验错误：%v", err)
	}
}

func TestUpdateRequestAcceptsNumericPort(t *testing.T) {
	var in UpdateRequest
	if err := json.Unmarshal([]byte(`{"proxy_port":18097}`), &in); err != nil {
		t.Fatal(err)
	}
	if in.Port.String() != "18097" {
		t.Fatalf("端口=%q", in.Port.String())
	}
}

func TestServeLitePanPlaybackResolvesPathReference(t *testing.T) {
	var got playback.Request
	svc := &Service{
		resolvePath: func(_ context.Context, accountID int64, rootID, relativePath string) (string, error) {
			if accountID != 12 || rootID != "root-id" || relativePath != "电影/测试.mkv" {
				t.Fatalf("路径参数不符: account=%d root=%q path=%q", accountID, rootID, relativePath)
			}
			return "file-id", nil
		},
		servePlayback: func(_ http.ResponseWriter, _ *http.Request, req playback.Request, _ playback.Intent) error {
			got = req
			return nil
		},
	}
	playURL := strm.BuildPathPlayURL("http://litepan.test", 12, "root-id", "电影/测试.mkv", "测试.mkv", "token", false, nil)
	if !svc.serveLitePanPlayback(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/", nil), playURL) {
		t.Fatal("路径型 STRM 未被 Emby 反代识别")
	}
	if got.AccountID != 12 || got.FileID != "file-id" {
		t.Fatalf("播放参数=%#v", got)
	}
}

func testEmbyProxyService(t *testing.T, embyURL string) *Service {
	t.Helper()
	ctx := context.Background()
	db, err := store.Open(ctx, store.Options{Memory: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if err := db.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	repos := store.New(db)
	settingsSvc, err := settings.New(ctx, repos.Configs)
	if err != nil {
		t.Fatal(err)
	}
	if err := settingsSvc.Update(ctx, map[string]string{
		settings.KeyEmbyEnabled: "true",
		settings.KeyEmbyProxyInstances: fmt.Sprintf(
			`[{"id":"default","name":"Emby","emby_url":%q,"api_key":"test-key","proxy_port":"8097"}]`,
			embyURL,
		),
	}); err != nil {
		t.Fatal(err)
	}
	return New(Options{Settings: settingsSvc})
}

func mockPlaybackAccess(w http.ResponseWriter, r *http.Request) bool {
	switch {
	case strings.HasSuffix(r.URL.Path, "/Sessions"):
		fmt.Fprint(w, "[{\"UserId\":\"viewer\",\"DeviceId\":\"tv\"}]")
	case strings.HasSuffix(r.URL.Path, "/Users/viewer"):
		fmt.Fprint(w, "{\"Policy\":{\"EnableMediaPlayback\":true}}")
	default:
		return false
	}
	return true
}

func TestRedirectSTRMStreamResolvesLitePanSTRMOnServer(t *testing.T) {
	for _, base := range []string{"http://192.168.60.8:5211", "https://proxy.example/litepan"} {
		t.Run(base, func(t *testing.T) { testRedirectSTRMStream(t, base) })
	}
}

func testRedirectSTRMStream(t *testing.T, base string) {
	fileID := "file-1"
	litepanURL := strm.BuildPlayURL(base, 12, fileID, "demo.mkv", "token", false, nil)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if mockPlaybackAccess(w, r) {
			return
		}
		if !strings.HasSuffix(r.URL.Path, "/Items") {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, fmt.Sprintf(`{"Items":[{"Id":"123","MediaSources":[{"Id":"ms1","Path":%q}]}]}`, litepanURL))
	}))
	defer upstream.Close()

	svc := testEmbyProxyService(t, upstream.URL)
	var gotAccountID int64
	var gotFileID string
	var gotUA string
	svc.servePlayback = func(w http.ResponseWriter, r *http.Request, req playback.Request, intent playback.Intent) error {
		gotAccountID = req.AccountID
		gotFileID = req.FileID
		gotUA = r.UserAgent()
		w.Header().Set("Location", "https://cdn.example/video.mkv")
		w.WriteHeader(http.StatusFound)
		return nil
	}

	req := httptest.NewRequest(http.MethodGet, "http://litepan.test:8097/Videos/123/stream?MediaSourceId=ms1&api_key=test-key", nil)
	req.Header.Set("User-Agent", "MediaClient/8.5")
	rec := httptest.NewRecorder()
	svc.handle(rec, req)

	resp := rec.Result()
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusFound {
		t.Fatalf("状态码=%d，响应=%s", resp.StatusCode, rec.Body.String())
	}
	if got := resp.Header.Get("Location"); got != "https://cdn.example/video.mkv" {
		t.Fatalf("Location=%q", got)
	}
	if gotAccountID != 12 || gotFileID != fileID {
		t.Fatalf("播放请求解析错误：account=%d file=%q", gotAccountID, gotFileID)
	}
	if gotUA != "MediaClient/8.5" {
		t.Fatalf("播放请求 UA=%q，期望透传 MediaClient/8.5", gotUA)
	}
}

func TestRedirectSTRMStreamMatchedClientReadsOriginalSTRM(t *testing.T) {
	fileID := "file-direct-client"
	litepanURL := fmt.Sprintf("https://litepan.example:8888/api/strm/play/12/%s/t/token/n/demo.mkv", strm.EncodeFileKey(fileID))
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if mockPlaybackAccess(w, r) {
			return
		}
		if !strings.HasSuffix(r.URL.Path, "/Items") {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, fmt.Sprintf(`{"Items":[{"Id":"123","MediaSources":[{"Id":"ms1","Path":%q}]}]}`, litepanURL))
	}))
	defer upstream.Close()

	svc := testEmbyProxyService(t, upstream.URL)
	svc.servePlayback = func(w http.ResponseWriter, r *http.Request, req playback.Request, intent playback.Intent) error {
		t.Fatal("命中的 STRM 直读客户端不应由 LitePan 代取地址")
		return nil
	}
	req := httptest.NewRequest(http.MethodGet, "http://litepan.test:8097/Videos/123/stream?MediaSourceId=ms1&api_key=test-key", nil)
	req.Header.Set("User-Agent", "XXXPlay/1.0")
	req.Header.Set("Range", "bytes=0-")
	rec := httptest.NewRecorder()
	svc.redirectSTRMStream(rec, req, Config{EmbyURL: upstream.URL, APIKey: "test-key", DirectSTRMClients: "XXXPlay"}, strings.TrimPrefix(req.URL.Path, "/"))

	resp := rec.Result()
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusPartialContent {
		t.Fatalf("状态码=%d，期望 206", resp.StatusCode)
	}
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := string(body), litepanURL+"\n"; got != want {
		t.Fatalf("STRM 文本=%q，期望 %q", got, want)
	}
}

func TestRedirectSTRMStreamUsesPlaybackResponseForProxyMode(t *testing.T) {
	litepanURL := fmt.Sprintf("http://192.168.60.8:5211/api/strm/play/9/%s/t/token/n/demo.mkv", strm.EncodeFileKey("file-9"))
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if mockPlaybackAccess(w, r) {
			return
		}
		if !strings.HasSuffix(r.URL.Path, "/Items") {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, fmt.Sprintf(`{"Items":[{"Id":"123","MediaSources":[{"Id":"ms1","Path":%q}]}]}`, litepanURL))
	}))
	defer upstream.Close()

	svc := testEmbyProxyService(t, upstream.URL)
	svc.servePlayback = func(w http.ResponseWriter, r *http.Request, req playback.Request, intent playback.Intent) error {
		w.Header().Set("Content-Type", "video/mp4")
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, "proxied")
		return nil
	}

	req := httptest.NewRequest(http.MethodGet, "http://litepan.test:8097/Videos/123/stream?MediaSourceId=ms1&api_key=test-key", nil)
	rec := httptest.NewRecorder()
	svc.handle(rec, req)

	resp := rec.Result()
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("状态码=%d，响应=%s", resp.StatusCode, string(body))
	}
	if got := resp.Header.Get("Location"); got != "" {
		t.Fatalf("Location=%q，期望为空", got)
	}
	if got := string(body); got != "proxied" {
		t.Fatalf("响应体=%q", got)
	}
}

func TestEmbyMediaSourceCacheKeyIncludesServerAddress(t *testing.T) {
	cfg := Config{ID: "same-config", EmbyURL: "https://a.example.com/"}
	first := embyMediaSourceCacheKey(cfg, "media-source-1")

	if got := embyMediaSourceCacheKey(Config{ID: cfg.ID, EmbyURL: "https://a.example.com"}, "media-source-1"); got != first {
		t.Fatalf("末尾斜杠不应改变缓存键：%q != %q", got, first)
	}

	changed := embyMediaSourceCacheKey(Config{ID: cfg.ID, EmbyURL: "https://b.example.com/"}, "media-source-1")
	if changed == first {
		t.Fatalf("修改服务器地址后缓存键不应相同：%q", first)
	}

	withoutID := embyMediaSourceCacheKey(Config{EmbyURL: cfg.EmbyURL}, "media-source-1")
	if withoutID == first {
		t.Fatalf("缺少配置 ID 时也应保留服务器地址：%q", first)
	}
}

func TestPlaybackInfoCacheKeepsSelectedMultiVersionSource(t *testing.T) {
	firstURL := fmt.Sprintf("http://192.168.60.8:5211/api/strm/play/3/%s/t/token/n/1080p.mkv", strm.EncodeFileKey("file-1080p"))
	secondURL := fmt.Sprintf("http://192.168.60.8:5211/api/strm/play/3/%s/t/token/n/2160p.mkv", strm.EncodeFileKey("file-2160p"))
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case mockPlaybackAccess(w, r):
			return
		case strings.HasSuffix(r.URL.Path, "/Items/2257/PlaybackInfo"):
			_, _ = io.WriteString(w, fmt.Sprintf(`{"MediaSources":[{"Id":"mediasource_2257","Path":%q},{"Id":"mediasource_2258","Path":%q},{"Id":"2259","Path":"/local.mkv"}]}`, firstURL, secondURL))
		case strings.HasSuffix(r.URL.Path, "/Items"):
			// Emby 的条目查询在合并版本场景下可能只返回主版本。
			_, _ = io.WriteString(w, fmt.Sprintf(`{"Items":[{"Id":"2257","Path":%q,"MediaSources":[{"Id":"mediasource_2257","Path":%q}]}]}`, firstURL, firstURL))
		default:
			http.NotFound(w, r)
		}
	}))
	defer upstream.Close()

	svc := testEmbyProxyService(t, upstream.URL)
	var gotFileID string
	svc.servePlayback = func(w http.ResponseWriter, r *http.Request, req playback.Request, intent playback.Intent) error {
		gotFileID = req.FileID
		w.WriteHeader(http.StatusFound)
		return nil
	}
	cfg := Config{ID: "default", EmbyURL: upstream.URL, APIKey: "test-key"}

	playbackReq := httptest.NewRequest(http.MethodPost, "http://litepan.test:8097/Items/2257/PlaybackInfo?api_key=test-key", nil)
	playbackReq.Header.Set("X-Emby-Token", "test-key")
	playbackRec := httptest.NewRecorder()
	svc.modifyPlaybackInfo(playbackRec, playbackReq, cfg, "Items/2257/PlaybackInfo")
	if playbackRec.Code != http.StatusOK {
		t.Fatalf("PlaybackInfo 状态码=%d，响应=%s", playbackRec.Code, playbackRec.Body.String())
	}

	streamReq := httptest.NewRequest(http.MethodGet, "http://litepan.test:8097/emby/Videos/2257/stream?MediaSourceId=mediasource_2258&api_key=test-key", nil)
	streamRec := httptest.NewRecorder()
	svc.redirectSTRMStream(streamRec, streamReq, cfg, strings.TrimPrefix(streamReq.URL.Path, "/"))
	if gotFileID != "file-2160p" {
		t.Fatalf("切换第二版本后 file_id=%q，期望 file-2160p", gotFileID)
	}
	var info struct {
		MediaSources []struct{ DirectStreamURL string }
	}
	if err := json.Unmarshal(playbackRec.Body.Bytes(), &info); err != nil || len(info.MediaSources) != 3 || info.MediaSources[2].DirectStreamURL != "" {
		t.Fatalf("普通版本被错误改写为主版本：%s", playbackRec.Body.String())
	}
	for _, query := range []string{"MediaSourceId=2259&api_key=test-key", "MediaSourceId=2258&api_key=other"} {
		req := httptest.NewRequest(http.MethodGet, "/Videos/2257/stream?"+query, nil)
		out := httptest.NewRecorder()
		svc.handle(out, req)
		if out.Code != http.StatusNotFound {
			t.Errorf("指定版本缺失应透传上游，实际状态 %d", out.Code)
		}
	}
}

func TestStreamSelectsRequestedVersionWithoutPlaybackInfo(t *testing.T) {
	const hd = "https://litepan.example/api/strm/play/3/YQ/t/t/n/hd.mp4"
	const uhd = "https://litepan.example/api/strm/play/3/Yg/t/t/n/uhd.mp4"
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case mockPlaybackAccess(w, r):
		case strings.HasSuffix(r.URL.Path, "/Items"):
			if r.URL.Query().Get("Ids") == "single" {
				fmt.Fprintf(w, `{"Items":[{"Id":"single","Path":%q}]}`, hd)
				return
			}
			fmt.Fprintf(w, `{"Items":[{"Id":"42","Path":%q,"MediaSources":[{"Path":%q},{"Id":"uhd","Path":%q},{"Id":"local","Path":"/local.mkv"}]}]}`, hd, hd, uhd)
		default:
			fmt.Fprint(w, "上游")
		}
	}))
	defer up.Close()
	s := testEmbyProxyService(t, up.URL)
	cfg := Config{EmbyURL: up.URL, APIKey: "server-key", DirectSTRMClients: "Infuse"}
	for _, tc := range []struct{ item, source, want string }{
		{"42", "mediasource_uhd", uhd}, {"42", "unknown", "上游"}, {"42", "local", "上游"}, {"single", "ms1", hd},
	} {
		r := httptest.NewRequest(http.MethodGet, "/Videos/"+tc.item+"/stream?api_key=viewer&MediaSourceId="+tc.source, nil)
		r.Header.Set("User-Agent", "Infuse")
		w := httptest.NewRecorder()
		s.handleWithConfig(cfg, w, r)
		if w.Code != http.StatusOK || strings.TrimSpace(w.Body.String()) != tc.want {
			t.Errorf("媒体源 %s 的响应错误：%d %s", tc.source, w.Code, w.Body.String())
		}
	}
}

func TestRedirectSTRMStreamAcceptsLitePanURLWithSpaces(t *testing.T) {
	fileID := "file-with-spaces"
	fileName := "10间敢死队 (2026) [2160p].mkv"
	litepanURL := fmt.Sprintf("http://192.168.60.8:5211/api/strm/play/12/%s/t/token/n/%s", strm.EncodeFileKey(fileID), url.PathEscape(fileName))
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if mockPlaybackAccess(w, r) {
			return
		}
		if !strings.HasSuffix(r.URL.Path, "/Items") {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, fmt.Sprintf(`{"Items":[{"Id":"123","MediaSources":[{"Id":"ms1","Path":%q}]}]}`, litepanURL))
	}))
	defer upstream.Close()

	svc := testEmbyProxyService(t, upstream.URL)
	var gotReq playback.Request
	svc.servePlayback = func(w http.ResponseWriter, r *http.Request, req playback.Request, intent playback.Intent) error {
		gotReq = req
		w.WriteHeader(http.StatusFound)
		return nil
	}

	req := httptest.NewRequest(http.MethodGet, "http://litepan.test:8097/Videos/123/stream?MediaSourceId=ms1&api_key=test-key", nil)
	rec := httptest.NewRecorder()
	svc.handle(rec, req)

	resp := rec.Result()
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusFound {
		t.Fatalf("状态码=%d，响应=%s", resp.StatusCode, rec.Body.String())
	}
	if gotReq.AccountID != 12 || gotReq.FileID != fileID {
		t.Fatalf("带空格文件名的 LitePan URL 解析错误：account=%d file=%q", gotReq.AccountID, gotReq.FileID)
	}
}

func TestListLibrariesAndRefreshSpecificLibrary(t *testing.T) {
	var gotSelectable bool
	var gotRefreshPath string
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/Library/SelectableMediaFolders"):
			gotSelectable = true
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `[{"Id":"lib-1","Name":"电影"},{"Id":"lib-2","Name":"剧集"}]`)
		case strings.HasSuffix(r.URL.Path, "/Items/lib-2/Refresh"):
			gotRefreshPath = r.URL.RequestURI()
			w.WriteHeader(http.StatusNoContent)
		default:
			http.NotFound(w, r)
		}
	}))
	defer upstream.Close()

	svc := testEmbyProxyService(t, upstream.URL)
	libraries, err := svc.ListLibraries(context.Background())
	if err != nil {
		t.Fatalf("ListLibraries 返回错误: %v", err)
	}
	if !gotSelectable {
		t.Fatalf("未请求 SelectableMediaFolders")
	}
	if len(libraries) != 2 || libraries[1].ID != "lib-2" {
		t.Fatalf("媒体库列表异常: %#v", libraries)
	}
	result, err := svc.RefreshLibrary(context.Background(), RefreshRequest{Mode: "library", LibraryID: "lib-2"})
	if err != nil {
		t.Fatalf("RefreshLibrary 返回错误: %v", err)
	}
	if !strings.Contains(gotRefreshPath, "/Items/lib-2/Refresh?") {
		t.Fatalf("指定库刷新路径异常: %q", gotRefreshPath)
	}
	if result.Mode != "library" || result.LibraryID != "lib-2" || result.LibraryName != "剧集" {
		t.Fatalf("刷新结果异常: %#v", result)
	}
}

func TestJellyfinV12AuthAndVirtualFolderFallback(t *testing.T) {
	var refreshed bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("ApiKey") != "test-key" {
			http.Error(w, "missing ApiKey", http.StatusUnauthorized)
			return
		}
		if got := r.Header.Get("Authorization"); got != `MediaBrowser Token="test-key"` {
			http.Error(w, "missing MediaBrowser authorization", http.StatusUnauthorized)
			return
		}
		switch {
		case r.URL.Path == "/Library/SelectableMediaFolders":
			http.NotFound(w, r)
		case r.URL.Path == "/Library/VirtualFolders":
			_ = json.NewEncoder(w).Encode([]map[string]any{{
				"Name": "Jellyfin 电影", "ItemId": "jf-lib", "CollectionType": "movies",
			}})
		case r.URL.Path == "/Items/jf-lib/Refresh" && r.Method == http.MethodPost:
			refreshed = true
			w.WriteHeader(http.StatusNoContent)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	svc := testEmbyProxyService(t, server.URL)
	libraries, err := svc.ListLibraries(context.Background())
	if err != nil {
		t.Fatalf("列出 Jellyfin v12 媒体库: %v", err)
	}
	if len(libraries) != 1 || libraries[0].ID != "jf-lib" || libraries[0].Name != "Jellyfin 电影" {
		t.Fatalf("Jellyfin 媒体库解析错误: %+v", libraries)
	}
	if _, err := svc.RefreshLibrary(context.Background(), RefreshRequest{Mode: "library", LibraryID: "jf-lib"}); err != nil {
		t.Fatalf("刷新 Jellyfin v12 媒体库: %v", err)
	}
	if !refreshed {
		t.Fatal("Jellyfin 媒体库刷新接口未调用")
	}
}

func TestReplaceConfigsKeepsFirstAndMaskedSecret(t *testing.T) {
	svc := testEmbyProxyService(t, "http://emby.test:8096")
	state, err := svc.Replace(context.Background(), false, []UpdateRequest{
		{Name: "主 Emby", EmbyURL: "http://primary.test:8096", APIKey: "primary-secret"},
		{Name: "备用 Emby", EmbyURL: "http://backup.test:8096", APIKey: "backup-secret"},
	})
	if err != nil {
		t.Fatalf("保存多条 Emby 配置: %v", err)
	}
	configs := state.Items
	if state.Enabled || len(configs) != 2 || configs[0].ID == "" || configs[1].ID == "" {
		t.Fatalf("配置状态异常: %#v", state)
	}
	if configs[0].APIKey == "primary-secret" || !strings.Contains(configs[0].APIKey, "****") {
		t.Fatalf("API Key 未脱敏: %q", configs[0].APIKey)
	}

	configs[0].Name = "家庭 Emby"
	updated, err := svc.Replace(context.Background(), false, []UpdateRequest{
		{ID: configs[0].ID, Name: configs[0].Name, EmbyURL: configs[0].EmbyURL, APIKey: configs[0].APIKey},
		{ID: configs[1].ID, Name: configs[1].Name, EmbyURL: configs[1].EmbyURL, APIKey: configs[1].APIKey},
	})
	if err != nil {
		t.Fatalf("使用脱敏 Key 更新配置: %v", err)
	}
	raw, err := svc.resolveConfig(updated.Items[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	if raw.APIKey != "primary-secret" || raw.Name != "家庭 Emby" {
		t.Fatalf("更新后配置=%#v", raw)
	}
}

func TestRefreshWithoutConfigIDUsesFirst(t *testing.T) {
	var firstCalls, secondCalls atomic.Int32
	primary := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		firstCalls.Add(1)
		w.WriteHeader(http.StatusNoContent)
	}))
	defer primary.Close()
	secondary := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		secondCalls.Add(1)
		w.WriteHeader(http.StatusNoContent)
	}))
	defer secondary.Close()

	svc := testEmbyProxyService(t, primary.URL)
	state, err := svc.Replace(context.Background(), false, []UpdateRequest{
		{Name: "Emby A", EmbyURL: primary.URL, APIKey: "key-a"},
		{Name: "Emby B", EmbyURL: secondary.URL, APIKey: "key-b"},
	})
	if err != nil {
		t.Fatal(err)
	}
	result, err := svc.RefreshLibrary(context.Background(), RefreshRequest{Mode: "global"})
	if err != nil {
		t.Fatal(err)
	}
	if result.ConfigID != state.Items[0].ID || result.ConfigName != "Emby A" {
		t.Fatalf("旧自动联动未使用第一条配置: %#v", result)
	}
	if firstCalls.Load() == 0 || secondCalls.Load() != 0 {
		t.Fatalf("请求分发错误: first=%d second=%d", firstCalls.Load(), secondCalls.Load())
	}
}

func TestReplaceConfigsRejectsDuplicateEnabledPort(t *testing.T) {
	svc := testEmbyProxyService(t, "http://emby.test:8096")
	_, err := svc.Replace(context.Background(), true, []UpdateRequest{
		{Name: "Emby A", EmbyURL: "http://a.test:8096", APIKey: "a", Port: "18097"},
		{Name: "Emby B", EmbyURL: "http://b.test:8096", APIKey: "b", Port: "18097"},
	})
	if err == nil || !strings.Contains(err.Error(), "同一个端口") {
		t.Fatalf("重复端口错误=%v", err)
	}
}

func TestReplaceConfigsRejectsMissingPortWhenEnabled(t *testing.T) {
	svc := testEmbyProxyService(t, "http://emby.test:8096")
	_, err := svc.Replace(context.Background(), true, []UpdateRequest{
		{Name: "Emby A", EmbyURL: "http://a.test:8096", APIKey: "a"},
	})
	if err == nil || !strings.Contains(err.Error(), "所有配置填写反代端口") {
		t.Fatalf("缺少端口错误=%v", err)
	}
}

func TestIsExpectedClientDisconnect(t *testing.T) {
	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	if !isExpectedClientDisconnect(canceled, context.Canceled) {
		t.Fatal("context canceled 应识别为客户端取消")
	}
	for _, err := range []error{
		fmt.Errorf("write tcp: broken pipe"),
		fmt.Errorf("readfrom tcp: connection reset by peer"),
		fmt.Errorf("use of closed network connection"),
	} {
		if !isExpectedClientDisconnect(context.Background(), err) {
			t.Fatalf("%q 应识别为客户端取消", err)
		}
	}
	if isExpectedClientDisconnect(context.Background(), fmt.Errorf("upstream returned 401")) {
		t.Fatal("真实上游错误不应被当成客户端取消")
	}
}

func TestEmbyForKodiDoubleSlashStreamPathRedirects(t *testing.T) {
	fileID := "file-double-slash"
	litepanURL := fmt.Sprintf("http://192.168.60.8:5211/api/strm/play/12/%s/t/token/n/demo.mkv", strm.EncodeFileKey(fileID))
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if mockPlaybackAccess(w, r) {
			return
		}
		if !strings.HasSuffix(r.URL.Path, "/Items") {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, fmt.Sprintf(`{"Items":[{"Id":"123","MediaSources":[{"Id":"ms1","Path":%q}]}]}`, litepanURL))
	}))
	defer upstream.Close()

	svc := testEmbyProxyService(t, upstream.URL)
	var gotAccountID int64
	var gotFileID string
	svc.servePlayback = func(w http.ResponseWriter, _ *http.Request, req playback.Request, _ playback.Intent) error {
		gotAccountID = req.AccountID
		gotFileID = req.FileID
		w.Header().Set("Location", "https://cdn.example/double-slash.mkv")
		w.WriteHeader(http.StatusFound)
		return nil
	}

	for _, requestPath := range []string{"//emby/Videos/123/stream", "/emby//Videos/123/stream"} {
		req := httptest.NewRequest(http.MethodGet, "http://litepan.test:8097"+requestPath+"?MediaSourceId=ms1&api_key=test-key", nil)
		rec := httptest.NewRecorder()
		svc.handle(rec, req)
		if rec.Code != http.StatusFound {
			t.Fatalf("%q 状态码=%d，响应=%s", requestPath, rec.Code, rec.Body.String())
		}
		if gotAccountID != 12 || gotFileID != fileID {
			t.Fatalf("%q 播放参数错误：account=%d file=%q", requestPath, gotAccountID, gotFileID)
		}
	}
}

func TestProxyRequestUpstreamResetReturnsBadGateway(t *testing.T) {
	svc := New(Options{})
	svc.client.Transport = &http.Transport{
		DialContext: func(context.Context, string, string) (net.Conn, error) {
			return nil, fmt.Errorf("connection reset by peer")
		},
	}
	req := httptest.NewRequest(http.MethodGet, "/emby/Items", nil)
	rec := httptest.NewRecorder()
	svc.proxyRequest(rec, req, Config{EmbyURL: "http://emby.test"}, "emby/Items")
	if rec.Code != http.StatusBadGateway {
		t.Fatalf("客户端仍在线时，上游重置连接应返回 502，实际为 %d", rec.Code)
	}
}

func TestProxyRequestForwardsBodyHeadersQueryLocationAndErrors(t *testing.T) {
	cancelReached := make(chan struct{}, 1)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/emby/Items/Bulk":
			body, _ := io.ReadAll(r.Body)
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]string{
				"method":    r.Method,
				"body":      string(body),
				"raw_query": r.URL.RawQuery,
				"host":      r.Host,
				"custom":    r.Header.Get("X-Custom-Header"),
				"forwarded": r.Header.Get("X-Forwarded-Host"),
			})
		case "/emby/Redirect":
			w.Header().Set("Location", "http://"+r.Host+"/emby/web/index.html?x=1")
			w.WriteHeader(http.StatusFound)
		case "/emby/SlowHeader":
			select {
			case <-time.After(300 * time.Millisecond):
				w.WriteHeader(http.StatusOK)
			case <-r.Context().Done():
			}
		case "/emby/Cancel":
			<-r.Context().Done()
			select {
			case cancelReached <- struct{}{}:
			default:
			}
		case "/emby/Truncated":
			hj, ok := w.(http.Hijacker)
			if !ok {
				http.Error(w, "no hijack", http.StatusInternalServerError)
				return
			}
			conn, rw, err := hj.Hijack()
			if err != nil {
				return
			}
			_, _ = rw.WriteString("HTTP/1.1 200 OK\r\nContent-Length: 100\r\n\r\nhello")
			_ = rw.Flush()
			_ = conn.Close()
		default:
			http.NotFound(w, r)
		}
	}))
	defer upstream.Close()

	svc := testEmbyProxyService(t, upstream.URL)
	proxySrv := httptest.NewServer(http.HandlerFunc(svc.handle))
	defer proxySrv.Close()

	upstreamHost := strings.TrimPrefix(upstream.URL, "http://")
	proxyClient := &http.Client{
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}

	// DELETE 与 POST 请求体、自定义头、原始查询串、Host 与 X-Forwarded-Host。
	for _, tc := range []struct {
		method string
		body   string
	}{
		{method: http.MethodDelete, body: `{"ids":["1","2"]}`},
		{method: http.MethodPost, body: `{"name":"demo"}`},
	} {
		req, err := http.NewRequest(tc.method, proxySrv.URL+"/emby/Items/Bulk?a=1&raw=%20x", strings.NewReader(tc.body))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("X-Custom-Header", "keep-me")
		resp, err := proxyClient.Do(req)
		if err != nil {
			t.Fatalf("%s 请求失败：%v", tc.method, err)
		}
		var got map[string]string
		if err := json.NewDecoder(resp.Body).Decode(&got); err != nil {
			_ = resp.Body.Close()
			t.Fatalf("%s 解析响应失败：%v", tc.method, err)
		}
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusOK || got["method"] != tc.method || got["body"] != tc.body ||
			got["raw_query"] != "a=1&raw=%20x" || got["host"] != upstreamHost ||
			got["custom"] != "keep-me" || got["forwarded"] == "" {
			t.Fatalf("%s 转发结果不符：code=%d got=%+v", tc.method, resp.StatusCode, got)
		}
	}

	// Location 重定向改写到代理对外地址。
	req, err := http.NewRequest(http.MethodGet, proxySrv.URL+"/emby/Redirect", nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := proxyClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if want := "http://127.0.0.1:8097/emby/web/index.html?x=1"; resp.StatusCode != http.StatusFound || resp.Header.Get("Location") != want {
		t.Fatalf("Location 改写错误：code=%d loc=%q want=%q", resp.StatusCode, resp.Header.Get("Location"), want)
	}

	// 上游响应体中途断流时，代理必须中断响应，不能伪装完整返回。
	resp, err = proxyClient.Get(proxySrv.URL + "/emby/Truncated")
	if err == nil {
		_, readErr := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		if readErr == nil {
			t.Fatal("上游断流时客户端应收到读取错误")
		}
	}

	// 客户端主动取消请求时，上游上下文应随之取消。
	cancelCtx, cancel := context.WithCancel(context.Background())
	cancelReq, err := http.NewRequestWithContext(cancelCtx, http.MethodGet, proxySrv.URL+"/emby/Cancel", nil)
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		r, doErr := proxyClient.Do(cancelReq)
		if r != nil {
			_ = r.Body.Close()
		}
		done <- doErr
	}()
	time.Sleep(30 * time.Millisecond)
	cancel()
	if doErr := <-done; doErr == nil {
		t.Fatal("取消后的请求不应返回成功")
	}
	select {
	case <-cancelReached:
	case <-time.After(time.Second):
		t.Fatal("客户端取消未传递到上游")
	}

	// 上游响应头超时应返回 502（独立实例设置短超时，避免与并发连接竞争修改 Transport）。
	timeoutSvc := testEmbyProxyService(t, upstream.URL)
	timeoutSvc.client.Transport.(*http.Transport).ResponseHeaderTimeout = 40 * time.Millisecond
	timeoutProxy := httptest.NewServer(http.HandlerFunc(timeoutSvc.handle))
	defer timeoutProxy.Close()
	resp, err = proxyClient.Get(timeoutProxy.URL + "/emby/SlowHeader")
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusBadGateway {
		t.Fatalf("上游响应头超时应返回 502，got=%d", resp.StatusCode)
	}
}

func TestDirectPathOnlyKeepsViewerQuery(t *testing.T) {
	for _, query := range []string{"", "api_key=viewer", "ApiKey=viewer"} {
		r := httptest.NewRequest(http.MethodPost, "/Items/1/PlaybackInfo?"+query, nil)
		r.Header.Set("X-Emby-Token", "viewer")
		u, err := url.Parse(proxiedVideoPath(r, "1", "ms1"))
		if err != nil {
			t.Fatal(err)
		}
		for _, k := range []string{"api_key", "ApiKey"} {
			if u.Query().Get(k) != r.URL.Query().Get(k) {
				t.Fatal("播放地址不应补入服务端密钥")
			}
		}
	}
}

func TestStreamRequiresViewerAndDoesNotUseServerKey(t *testing.T) {
	const playURL = "https://litepan.example/api/strm/play/3/f/t/t/n/a.mp4"
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.RawQuery, "server-key") || strings.Contains(r.Header.Get("Authorization"), "server-key") {
			t.Error("取流代入了管理密钥")
		}
		if mockPlaybackAccess(w, r) {
			return
		}
		if strings.HasSuffix(r.URL.Path, "/Items") && r.URL.Query().Get("api_key") == "viewer" {
			_, _ = io.WriteString(w, fmt.Sprintf("{\"Items\":[{\"Id\":\"42\",\"MediaSources\":[{\"Id\":\"ms1\",\"Path\":%q}]}]}", playURL))
			return
		}
		w.WriteHeader(http.StatusForbidden)
	}))
	defer up.Close()
	s := testEmbyProxyService(t, up.URL)
	cfg := Config{EmbyURL: up.URL, APIKey: "server-key", DirectSTRMClients: "Infuse"}
	for _, k := range []string{"viewer", "other", ""} {
		r := httptest.NewRequest(http.MethodGet, "/Videos/42/stream?MediaSourceId=ms1", nil)
		if k != "" {
			r.URL.RawQuery += "&api_key=" + k
		}
		r.Header.Set("User-Agent", "Infuse")
		w := httptest.NewRecorder()
		s.redirectSTRMStream(w, r, cfg, "Videos/42/stream")
		if (k == "viewer") != strings.Contains(w.Body.String(), playURL) || k != "viewer" && w.Code != http.StatusForbidden {
			t.Fatalf("身份隔离失败 %q %d", k, w.Code)
		}
	}
}

func TestPlainMediaUsesEmbyPolicy(t *testing.T) {
	const sources = `[{"Id":"ms1","Path":"/library/main.mkv"}]`
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/PlaybackInfo"):
			fmt.Fprintf(w, `{"MediaSources":%s}`, sources)
		case strings.HasSuffix(r.URL.Path, "/Items"):
			fmt.Fprintf(w, `{"Items":[{"Id":"42","MediaSources":%s}]}`, sources)
		case strings.HasSuffix(r.URL.Path, "/stream"):
			if r.Header.Get("Range") != "bytes=0-2" {
				t.Error("普通媒体未保留 Range")
			}
			w.WriteHeader(http.StatusPartialContent)
			fmt.Fprint(w, "abc")
		default:
			t.Errorf("普通媒体不应额外访问 %s", r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	defer up.Close()
	s := testEmbyProxyService(t, up.URL)
	for _, user := range []string{"", "&UserId=viewer"} {
		for _, path := range []string{"/Items/42/PlaybackInfo", "/Videos/42/stream"} {
			r := httptest.NewRequest(http.MethodGet, path+"?api_key=viewer&MediaSourceId=ms1"+user, nil)
			w := httptest.NewRecorder()
			if strings.HasSuffix(path, "/stream") {
				r.Header.Set("Range", "bytes=0-2")
			}
			s.handle(w, r)
			if path == "/Items/42/PlaybackInfo" {
				if w.Code != 200 || w.Body.String() != `{"MediaSources":`+sources+`}` {
					t.Fatalf("普通影片播放信息被修改 %d %s", w.Code, w.Body.String())
				}
			} else if w.Code != 206 || w.Body.String() != "abc" {
				t.Fatalf("普通影片取流失败 %d %s", w.Code, w.Body.String())
			}
		}
	}
}

func TestPlaybackInfoRequiresVisibleItem(t *testing.T) {
	const secret = "https://litepan.example/api/strm/play/1/ZmlsZQ/t/private/n/movie.mp4"
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case strings.HasSuffix(r.URL.Path, "/PlaybackInfo"):
			if r.URL.Query().Get("api_key") == "mixed" {
				fmt.Fprintf(w, `{"MediaSources":[{"Id":"ms1","Path":"/main.mkv"},{"Id":"ms2","Path":%q}]}`, strings.Replace(secret, "/api/", "/litepan/api/", 1))
				return
			}
			fmt.Fprintf(w, "{\"MediaSources\":[{\"Id\":\"ms1\",\"Path\":%q}]}", secret)
		case strings.HasSuffix(r.URL.Path, "/Items"):
			switch r.URL.Query().Get("api_key") {
			case "mixed":
				fmt.Fprint(w, `{"Items":[{"Id":"42","Path":"/main.mkv"}]}`)
			case "limited":
				fmt.Fprint(w, "{\"Items\":[{\"Id\":\"42\"}]}")
			default:
				fmt.Fprint(w, "{\"Items\":[]}")
			}
		case strings.HasSuffix(r.URL.Path, "/Sessions"):
			fmt.Fprint(w, "[{\"UserId\":\"1\"}]")
		case strings.HasSuffix(r.URL.Path, "/Users/1"):
			fmt.Fprint(w, "{\"Policy\":{\"EnableMediaPlayback\":false}}")
		default:
			http.NotFound(w, r)
		}
	}))
	defer up.Close()
	s := testEmbyProxyService(t, up.URL)
	w := httptest.NewRecorder()
	s.handle(w, httptest.NewRequest("GET", "/Items/42/PlaybackInfo?api_key=mixed&UserId=1", nil))
	if w.Code != http.StatusForbidden || strings.Contains(w.Body.String(), "private") {
		t.Fatalf("混合版本的子路径 STRM 未受播放权限保护 %d", w.Code)
	}
	for _, viewer := range []string{"hidden", "limited"} {
		for _, path := range []string{"/Items/42/PlaybackInfo?UserId=1", "/Videos/42/stream?"} {
			r := httptest.NewRequest(http.MethodGet, path+"&api_key="+viewer+"&MediaSourceId=ms1", nil)
			w := httptest.NewRecorder()
			s.handle(w, r)
			if w.Code != http.StatusForbidden || strings.Contains(w.Body.String(), secret) {
				t.Fatalf("未阻止不可播放项目 %s %s %d", viewer, path, w.Code)
			}
		}
	}
}

func TestPlaybackAccessMultipleUsers(t *testing.T) {
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/Sessions":
			fmt.Fprint(w, `[{"UserId":"limited","DeviceId":"phone"},{"UserId":"viewer","DeviceId":"tv"}]`)
		case "/Users/viewer":
			fmt.Fprint(w, `{"Policy":{"EnableMediaPlayback":true}}`)
		case "/Users/limited":
			fmt.Fprint(w, `{"Policy":{"EnableMediaPlayback":false}}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer up.Close()
	s := &Service{client: up.Client()}
	req, _ := http.NewRequest(http.MethodGet, up.URL+"/Items", nil)
	for _, device := range []string{"tv", "phone", ""} {
		r := httptest.NewRequest(http.MethodGet, "/Videos/1/stream?api_key=viewer", nil)
		r.Header.Set("X-Emby-Authorization", fmt.Sprintf(`MediaBrowser Client="App", DeviceId="%s"`, device))
		if ok, denied := s.playbackAccess(req, r); ok != (device == "tv") || denied != (device == "phone") {
			t.Fatalf("设备 %q 播放授权错误，允许 %v，拒绝 %v", device, ok, denied)
		}
	}
}
