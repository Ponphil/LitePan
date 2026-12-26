package fnosproxy

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"litepan/internal/settings"
)

type fnosMediaInfoTestItem struct {
	GUID          string
	Type          string
	Title         string
	MediaGUID     string
	Complete      bool
	NeverComplete bool
	FailStream    bool
	CompleteDelay time.Duration
}

type fnosMediaInfoTestServer struct {
	t   *testing.T
	mu  sync.Mutex
	url string

	items         []*fnosMediaInfoTestItem
	libraries     []MediaLibrary
	libraryItems  map[string][]*fnosMediaInfoTestItem
	pageSize      int
	listPages     []int
	listAncestors []string
	playCalls     []string
	streamCalls   []string
	detailCalls   []string
	streamLists   []string
	streamBlock   map[string]bool
	listFailures  map[string]bool
}

func newFnosMediaInfoTestServer(t *testing.T, items []*fnosMediaInfoTestItem, pageSize int) (*fnosMediaInfoTestServer, *httptest.Server) {
	t.Helper()
	h := &fnosMediaInfoTestServer{
		t: t, items: items, pageSize: pageSize, streamBlock: map[string]bool{},
	}
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v/api/v2/user/loginByPassword" && r.URL.Path != "/v/api/v1/login" {
			if r.Header.Get("Authorization") != "test-token" || r.Header.Get("authx") == "" {
				t.Errorf("管理接口缺少认证头: %s", r.URL.Path)
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
		}
		w.Header().Set("Content-Type", "application/json")
		write := func(data any) {
			_ = json.NewEncoder(w).Encode(map[string]any{"code": 0, "data": data})
		}
		switch {
		case r.URL.Path == "/v/api/v2/user/loginByPassword":
			write(map[string]any{"token": "test-token"})
		case r.URL.Path == "/v/api/v1/mdb/list":
			libraries := h.libraries
			if len(libraries) == 0 {
				libraries = []MediaLibrary{{ID: "lib-1", Name: "电影"}}
			}
			rows := make([]map[string]any, 0, len(libraries))
			for _, library := range libraries {
				rows = append(rows, map[string]any{"guid": library.ID, "name": library.Name})
			}
			write(rows)
		case r.URL.Path == "/v/api/v1/item/list":
			var body struct {
				AncestorGUID string `json:"ancestor_guid"`
				Page         int    `json:"page"`
				PageSize     int    `json:"page_size"`
			}
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Errorf("item/list 请求体解析失败: %v", err)
			}
			h.mu.Lock()
			h.listPages = append(h.listPages, body.Page)
			h.listAncestors = append(h.listAncestors, body.AncestorGUID)
			if h.listFailures[body.AncestorGUID] {
				h.mu.Unlock()
				http.Error(w, "模拟媒体库分页失败", http.StatusInternalServerError)
				return
			}
			items := h.items
			if h.libraryItems != nil {
				items = h.libraryItems[body.AncestorGUID]
			}
			start := (body.Page - 1) * h.pageSize
			end := min(start+h.pageSize, len(items))
			var pageItems []map[string]any
			if start >= 0 && start < len(items) {
				for _, item := range items[start:end] {
					pageItems = append(pageItems, fnosMediaInfoTestItemJSON(item, item.Complete))
				}
			}
			all := len(items)
			h.mu.Unlock()
			write(map[string]any{"list": pageItems, "total": all})
		case r.URL.Path == "/v/api/v1/play/info":
			var body struct {
				ItemGUID string `json:"item_guid"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			h.mu.Lock()
			h.playCalls = append(h.playCalls, body.ItemGUID)
			item := h.itemLocked(body.ItemGUID)
			h.mu.Unlock()
			if item == nil {
				http.Error(w, "item not found", http.StatusNotFound)
				return
			}
			write(map[string]any{"media_guid": item.MediaGUID, "video_guid": "video-" + item.GUID, "type": "Video"})
		case r.URL.Path == "/v/api/v1/stream":
			var body struct {
				MediaGUID string              `json:"media_guid"`
				IP        string              `json:"ip"`
				Header    map[string][]string `json:"header"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			if body.IP != "127.0.0.1" || len(body.Header["User-Agent"]) != 1 || body.Header["User-Agent"][0] != fnosMediaInfoUserAgent {
				t.Errorf("stream 请求体不正确: %+v", body)
			}
			h.mu.Lock()
			h.streamCalls = append(h.streamCalls, body.MediaGUID)
			item := h.itemByMediaLocked(body.MediaGUID)
			block := item != nil && h.streamBlock[item.GUID]
			fail := item != nil && item.FailStream
			h.mu.Unlock()
			if block {
				<-r.Context().Done()
				return
			}
			if fail {
				_ = json.NewEncoder(w).Encode(map[string]any{"code": 1, "msg": "模拟探测失败"})
				return
			}
			if item != nil && !item.NeverComplete {
				complete := func() {
					h.mu.Lock()
					item.Complete = true
					h.mu.Unlock()
				}
				if item.CompleteDelay > 0 {
					time.AfterFunc(item.CompleteDelay, complete)
				} else {
					complete()
				}
			}
			write(map[string]any{"video_stream": map[string]any{"width": 1920}, "audio_streams": []any{}, "qualities": []any{}})
		case strings.HasPrefix(r.URL.Path, "/v/api/v1/item/"):
			guid := strings.TrimPrefix(r.URL.Path, "/v/api/v1/item/")
			h.mu.Lock()
			h.detailCalls = append(h.detailCalls, guid)
			item := h.itemLocked(guid)
			var payload map[string]any
			if item != nil {
				payload = fnosMediaInfoTestItemJSON(item, item.Complete)
			}
			h.mu.Unlock()
			if item == nil {
				http.Error(w, "item not found", http.StatusNotFound)
				return
			}
			write(payload)
		case strings.HasPrefix(r.URL.Path, "/v/api/v1/stream/list/"):
			guid := strings.TrimPrefix(r.URL.Path, "/v/api/v1/stream/list/")
			h.mu.Lock()
			h.streamLists = append(h.streamLists, guid)
			item := h.itemLocked(guid)
			complete := item != nil && item.Complete
			h.mu.Unlock()
			if complete {
				write(map[string]any{"video_stream": map[string]any{"width": 1920}})
			} else {
				write(map[string]any{})
			}
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(upstream.Close)
	h.url = upstream.URL
	return h, upstream
}

func (h *fnosMediaInfoTestServer) itemLocked(guid string) *fnosMediaInfoTestItem {
	for _, items := range h.lookupItemsLocked() {
		for _, item := range items {
			if item.GUID == guid {
				return item
			}
		}
	}
	return nil
}

func (h *fnosMediaInfoTestServer) itemByMediaLocked(mediaGUID string) *fnosMediaInfoTestItem {
	for _, items := range h.lookupItemsLocked() {
		for _, item := range items {
			if item.MediaGUID == mediaGUID && mediaGUID != "" {
				return item
			}
		}
	}
	return nil
}

func (h *fnosMediaInfoTestServer) lookupItemsLocked() [][]*fnosMediaInfoTestItem {
	if h.libraryItems == nil {
		return [][]*fnosMediaInfoTestItem{h.items}
	}
	out := make([][]*fnosMediaInfoTestItem, 0, len(h.libraryItems))
	for _, items := range h.libraryItems {
		out = append(out, items)
	}
	return out
}

func fnosMediaInfoTestItemJSON(item *fnosMediaInfoTestItem, complete bool) map[string]any {
	stream := map[string]any{"resolutions": nil}
	if complete {
		stream["resolutions"] = []string{"1080p"}
	}
	return map[string]any{"guid": item.GUID, "type": item.Type, "title": item.Title, "media_stream": stream}
}

func newFnosMediaInfoTestService(t *testing.T, server *fnosMediaInfoTestServer) *Service {
	t.Helper()
	oldTimeout, oldInterval := fnosMediaInfoRecheckTimeout, fnosMediaInfoRecheckInterval
	fnosMediaInfoRecheckTimeout = 150 * time.Millisecond
	fnosMediaInfoRecheckInterval = 5 * time.Millisecond
	t.Cleanup(func() {
		fnosMediaInfoRecheckTimeout, fnosMediaInfoRecheckInterval = oldTimeout, oldInterval
	})
	svc := testFnosProxyService(t, server.url)
	if err := svc.settings.Update(t.Context(), map[string]string{
		settings.KeyFnosAdminUsername: "admin",
		settings.KeyFnosAdminPassword: "secret",
	}); err != nil {
		t.Fatal(err)
	}
	return svc
}

func TestCompleteMediaInfoWaitsForDelayedMediaStream(t *testing.T) {
	items := []*fnosMediaInfoTestItem{
		{GUID: "delayed", Type: "Movie", Title: "延迟完成", MediaGUID: "media-delayed", CompleteDelay: 30 * time.Millisecond},
	}
	server, _ := newFnosMediaInfoTestServer(t, items, 30)
	svc := newFnosMediaInfoTestService(t, server)

	result, err := svc.CompleteMediaInfo(t.Context(), CompleteMediaInfoRequest{LibraryID: "lib-1"})
	if err != nil {
		t.Fatal(err)
	}
	if result.Completed != 1 || result.Unchanged != 0 || result.Failed != 0 {
		t.Fatalf("延迟写入 media_stream 应被复查捕获: %+v", result)
	}
}

func TestCompleteMediaInfoProbesMissingAndReportsOutcomes(t *testing.T) {
	items := []*fnosMediaInfoTestItem{
		{GUID: "done", Type: "Movie", Title: "已完整", MediaGUID: "media-done", Complete: true},
		{GUID: "video", Type: "Video", Title: "频道", MediaGUID: "media-video"},
		{GUID: "missing", Type: "Movie", Title: "缺媒体", MediaGUID: "media-missing"},
		{GUID: "nofile", Type: "Movie", Title: "无文件"},
		{GUID: "tv", Type: "TV", Title: "剧集", MediaGUID: "media-tv"},
		{GUID: "broken", Type: "Movie", Title: "失败", MediaGUID: "media-broken", FailStream: true},
		{GUID: "stuck", Type: "Movie", Title: "未完成", MediaGUID: "media-stuck", NeverComplete: true},
	}
	server, _ := newFnosMediaInfoTestServer(t, items, 5)
	svc := newFnosMediaInfoTestService(t, server)

	result, err := svc.CompleteMediaInfo(t.Context(), CompleteMediaInfoRequest{LibraryID: "lib-1"})
	if err != nil {
		t.Fatal(err)
	}
	if result.LibraryName != "电影" || result.Scanned != 7 || result.AlreadyComplete != 1 ||
		result.Libraries != 1 || result.Missing != 5 || result.Completed != 2 || result.Unchanged != 1 ||
		result.Failed != 1 || result.TimedOut != 0 || result.Skipped != 2 ||
		len(result.FailedItems) != 1 || result.FailedItems[0] != "失败" {
		t.Fatalf("补全结果不正确: %+v", result)
	}
	server.mu.Lock()
	defer server.mu.Unlock()
	if len(server.listPages) != 2 || server.listPages[0] != 1 || server.listPages[1] != 2 {
		t.Fatalf("应读取两页条目: %v", server.listPages)
	}
	for _, ancestor := range server.listAncestors {
		if ancestor != "lib-1" {
			t.Fatalf("必须用 ancestor_guid 限定媒体库: %v", server.listAncestors)
		}
	}
	if got := strings.Join(server.playCalls, ","); got != "missing,nofile,tv,broken,stuck" {
		t.Fatalf("play/info 调用顺序不正确: %s", got)
	}
	if got := strings.Join(server.streamCalls, ","); got != "media-missing,media-tv,media-broken,media-stuck" {
		t.Fatalf("stream 调用不正确: %s", got)
	}
	if got := strings.Join(server.streamLists, ","); got != "missing,tv" {
		t.Fatalf("应只核对已补全项的 stream/list: %s", got)
	}
}

func TestCompleteMediaInfoAllLibrariesByDefault(t *testing.T) {
	server, _ := newFnosMediaInfoTestServer(t, nil, 30)
	server.libraries = []MediaLibrary{
		{ID: "lib-1", Name: "电影"},
		{ID: "lib-2", Name: "电视剧"},
		{ID: "lib-3", Name: "音乐"},
	}
	server.libraryItems = map[string][]*fnosMediaInfoTestItem{
		"lib-1": {{GUID: "movie-1", Type: "Movie", Title: "电影", MediaGUID: "media-movie-1"}},
		"lib-2": {
			{GUID: "tv-1", Type: "TV", Title: "剧集", MediaGUID: "media-tv-1"},
			{GUID: "tv-done", Type: "TV", Title: "已完整", Complete: true},
		},
		"lib-3": {{GUID: "music-1", Type: "Audio", Title: "音乐"}},
	}
	svc := newFnosMediaInfoTestService(t, server)

	result, err := svc.CompleteMediaInfo(t.Context(), CompleteMediaInfoRequest{})
	if err != nil {
		t.Fatal(err)
	}
	if result.LibraryID != "" || result.LibraryName != "全部媒体库" || result.Libraries != 3 ||
		result.Scanned != 4 || result.AlreadyComplete != 1 || result.Missing != 2 ||
		result.Completed != 2 || result.Failed != 0 || result.Skipped != 1 {
		t.Fatalf("全部媒体库补全结果不正确: %+v", result)
	}
	server.mu.Lock()
	defer server.mu.Unlock()
	if got := strings.Join(server.listAncestors, ","); got != "lib-1,lib-2,lib-3" {
		t.Fatalf("全部媒体库应依次读取每个媒体库: %s", got)
	}
}

func TestCompleteMediaInfoAllLibrariesContinuesAfterLibraryError(t *testing.T) {
	server, _ := newFnosMediaInfoTestServer(t, nil, 30)
	server.libraries = []MediaLibrary{
		{ID: "lib-1", Name: "电影"},
		{ID: "lib-2", Name: "坏库"},
		{ID: "lib-3", Name: "动漫"},
	}
	server.libraryItems = map[string][]*fnosMediaInfoTestItem{
		"lib-1": {{GUID: "movie-1", Type: "Movie", Title: "电影", MediaGUID: "media-movie-1"}},
		"lib-2": {{GUID: "tv-1", Type: "TV", Title: "剧集", MediaGUID: "media-tv-1"}},
		"lib-3": {{GUID: "tv-2", Type: "TV", Title: "动漫", MediaGUID: "media-tv-2"}},
	}
	server.listFailures = map[string]bool{"lib-2": true}
	svc := newFnosMediaInfoTestService(t, server)

	result, err := svc.CompleteMediaInfo(t.Context(), CompleteMediaInfoRequest{})
	if err == nil || !strings.Contains(err.Error(), "部分媒体库失败") || !strings.Contains(err.Error(), "坏库") {
		t.Fatalf("应汇总单库失败，得到 %v", err)
	}
	if result.Libraries != 3 || result.Scanned != 2 || result.Missing != 2 || result.Completed != 2 {
		t.Fatalf("失败库不应丢弃其它库的结果: %+v", result)
	}
	server.mu.Lock()
	defer server.mu.Unlock()
	if got := strings.Join(server.listAncestors, ","); got != "lib-1,lib-2,lib-3" {
		t.Fatalf("单库失败后应继续读取后续媒体库: %s", got)
	}
}

func TestCompleteMediaInfoTimesOutSingleItem(t *testing.T) {
	oldTimeout := fnosMediaInfoProbeTimeout
	fnosMediaInfoProbeTimeout = 30 * time.Millisecond
	t.Cleanup(func() { fnosMediaInfoProbeTimeout = oldTimeout })

	items := []*fnosMediaInfoTestItem{
		{GUID: "slow", Type: "Movie", Title: "超时", MediaGUID: "media-slow"},
		{GUID: "next", Type: "Movie", Title: "后续", MediaGUID: "media-next"},
	}
	server, _ := newFnosMediaInfoTestServer(t, items, 30)
	server.streamBlock["slow"] = true
	svc := newFnosMediaInfoTestService(t, server)

	result, err := svc.CompleteMediaInfo(t.Context(), CompleteMediaInfoRequest{LibraryID: "lib-1"})
	if err != nil {
		t.Fatal(err)
	}
	if result.TimedOut != 1 || result.Completed != 1 || result.Failed != 0 {
		t.Fatalf("超时不应阻断后续条目: %+v", result)
	}
}

func TestCompleteMediaInfoRejectsSameLibraryRunning(t *testing.T) {
	server, _ := newFnosMediaInfoTestServer(t, nil, 30)
	svc := newFnosMediaInfoTestService(t, server)
	svc.mediaInfoMu.Lock()
	if svc.mediaInfoRunning == nil {
		svc.mediaInfoRunning = map[string]struct{}{}
	}
	svc.mediaInfoRunning["lib-1"] = struct{}{}
	svc.mediaInfoMu.Unlock()
	t.Cleanup(func() { svc.endMediaInfoCompletion("lib-1") })

	_, err := svc.CompleteMediaInfo(t.Context(), CompleteMediaInfoRequest{LibraryID: "lib-1"})
	if err == nil || !strings.Contains(err.Error(), "正在进行") {
		t.Fatalf("同库运行中时应拒绝重复补全，得到 %v", err)
	}
}

func TestFNOSMediaStreamResolutions(t *testing.T) {
	tests := []struct {
		raw  string
		want bool
	}{
		{`{"resolutions":["4k"]}`, true},
		{`{"resolutions":null}`, false},
		{`{"resolutions":[]}`, false},
		{`{"other":1}`, false},
		{`null`, false},
		{`[{"media_stream":{"resolutions":["1080p"]}}]`, true},
	}
	for _, tt := range tests {
		if got := fnosMediaStreamHasResolutions(json.RawMessage(tt.raw)); got != tt.want {
			t.Errorf("fnosMediaStreamHasResolutions(%s) = %v, want %v", tt.raw, got, tt.want)
		}
	}
}
