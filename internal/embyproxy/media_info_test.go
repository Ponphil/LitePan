package embyproxy

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sort"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestCompleteMediaInfoOnlyProbesIncompleteItems(t *testing.T) {
	var mu sync.Mutex
	var completed atomic.Bool
	probed := make([]string, 0, 2)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("ApiKey") != "test-key" || r.Header.Get("Authorization") != `MediaBrowser Token="test-key"` {
			http.Error(w, "Jellyfin v12 auth required", http.StatusUnauthorized)
			return
		}
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/Items":
			if r.URL.Query().Get("Fields") != "MediaStreams,MediaSources,Path" {
				t.Fatalf("Fields=%q", r.URL.Query().Get("Fields"))
			}
			missingOKStreams := []map[string]any{}
			if completed.Load() {
				missingOKStreams = []map[string]any{{"Type": "Video"}, {"Type": "Audio"}}
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"TotalRecordCount": 3,
				"Items": []map[string]any{
					{"Id": "complete", "Name": "完整", "MediaStreams": []map[string]any{{"Type": "Video"}, {"Type": "Audio"}}},
					{"Id": "missing-ok", "Name": "待补全", "MediaStreams": missingOKStreams},
					{"Id": "missing-fail", "Name": "补全失败", "MediaStreams": []map[string]any{{"Type": "Subtitle"}}},
				},
			})
		case r.Method == http.MethodPost && r.URL.Path == "/Items/missing-ok/PlaybackInfo":
			mu.Lock()
			probed = append(probed, "missing-ok")
			mu.Unlock()
			completed.Store(true)
			w.WriteHeader(http.StatusOK)
		case r.Method == http.MethodPost && r.URL.Path == "/Items/missing-fail/PlaybackInfo":
			mu.Lock()
			probed = append(probed, "missing-fail")
			mu.Unlock()
			http.Error(w, "failed", http.StatusBadGateway)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	result, err := testEmbyProxyService(t, server.URL).CompleteMediaInfo(context.Background(), CompleteMediaInfoRequest{})
	if err != nil {
		t.Fatal(err)
	}
	if result.Scanned != 3 || result.Missing != 2 || result.Completed != 1 || result.Failed != 1 {
		t.Fatalf("结果异常：%+v", result)
	}
	if len(result.FailedItems) != 1 || result.FailedItems[0] != "补全失败" {
		t.Fatalf("失败条目=%v", result.FailedItems)
	}
	mu.Lock()
	defer mu.Unlock()
	sort.Strings(probed)
	if len(probed) != 2 || probed[0] != "missing-fail" || probed[1] != "missing-ok" {
		t.Fatalf("探测条目=%v", probed)
	}
}

func TestCompleteMediaInfoProbesAndRechecksSelectedVersion(t *testing.T) {
	for _, name := range []string{"列表包含全部版本", "列表只返回主版本", "复查只返回主版本"} {
		t.Run(name, func(t *testing.T) {
			var posted atomic.Int32
			showOnlyPrimary := name == "列表只返回主版本"
			ready := name != "复查只返回主版本"
			primary := `{"Id":"1080p","Path":"/media/1080p.strm","MediaStreams":[{"Type":"Video"},{"Type":"Audio"}]}`
			sources := func() string {
				streams := `[]`
				if ready && posted.Load() > 0 {
					streams = `[{"Type":"Video"},{"Type":"Audio"}]`
				}
				return `[` + primary + `,{"Id":"4K","Name":"4K","Path":"/media/4k.strm","MediaStreams":` + streams +
					`},{"Id":"iso","Path":"/media/bonus.iso.strm","MediaStreams":[]}]`
			}
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch {
				case r.Method == http.MethodGet && r.URL.Path == "/Items":
					versions := sources()
					if showOnlyPrimary || (r.URL.Query().Get("Ids") != "" && !ready) {
						versions = `[` + primary + `]`
					}
					_, _ = w.Write([]byte(`{"Items":[{"Id":"movie","Name":"电影","Path":"/media/1080p.strm","MediaSources":` + versions + `}],"TotalRecordCount":1}`))
				case r.Method == http.MethodGet && r.URL.Path == "/Items/movie/PlaybackInfo":
					versions := sources()
					if !ready && posted.Load() > 0 {
						versions = `[` + primary + `]`
					}
					_, _ = w.Write([]byte(`{"MediaSources":` + versions + `}`))
				case r.Method == http.MethodPost && r.URL.Path == "/Items/movie/PlaybackInfo":
					var body struct{ MediaSourceId string }
					if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body.MediaSourceId != "4K" || r.URL.Query().Get("MediaSourceId") != "4K" {
						t.Errorf("探测了错误的版本：body=%+v query=%q err=%v", body, r.URL.Query().Get("MediaSourceId"), err)
						w.WriteHeader(http.StatusBadRequest)
						return
					}
					posted.Add(1)
					w.WriteHeader(http.StatusOK)
				default:
					http.NotFound(w, r)
				}
			}))
			defer server.Close()
			result, err := testEmbyProxyService(t, server.URL).CompleteMediaInfo(t.Context(), CompleteMediaInfoRequest{})
			if err != nil || result.Scanned != 3 || result.Missing != 1 || posted.Load() != 1 || result.Failed != 0 {
				t.Fatalf("结果=%+v，探测次数=%d，错误=%v", result, posted.Load(), err)
			}
			if (ready && result.Completed != 1) || (!ready && (result.Completed != 0 || result.Unchanged != 1)) {
				t.Fatalf("版本复查结果不符：%+v", result)
			}
		})
	}
}

func TestCompleteMediaInfoRechecksCompletedTimeout(t *testing.T) {
	var completed atomic.Bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == "/Items" {
			streams := `[]`
			if completed.Load() {
				streams = `[{"Type":"Video"},{"Type":"Audio"}]`
			}
			_, _ = w.Write([]byte(`{"Items":[{"Id":"slow-ok","Name":"后台完成","MediaStreams":` + streams + `}],"TotalRecordCount":1}`))
			return
		}
		if r.Method == http.MethodPost && r.URL.Path == "/Items/slow-ok/PlaybackInfo" {
			time.Sleep(60 * time.Millisecond)
			completed.Store(true)
			w.WriteHeader(http.StatusOK)
			return
		}
		http.NotFound(w, r)
	}))
	defer server.Close()

	svc := testEmbyProxyService(t, server.URL)
	svc.client.Timeout = 20 * time.Millisecond
	result, err := svc.CompleteMediaInfo(context.Background(), CompleteMediaInfoRequest{})
	if err != nil {
		t.Fatal(err)
	}
	if result.TimedOut != 0 || result.Failed != 0 || result.Completed != 1 {
		t.Fatalf("超时复查未纠正结果：%+v", result)
	}
}

func TestCompleteMediaInfoSeparatesProbeTimeout(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == "/Items" {
			_, _ = w.Write([]byte(`{"Items":[{"Id":"slow","Name":"慢媒体","MediaStreams":[]}],"TotalRecordCount":1}`))
			return
		}
		if r.Method == http.MethodPost && r.URL.Path == "/Items/slow/PlaybackInfo" {
			time.Sleep(80 * time.Millisecond)
			w.WriteHeader(http.StatusOK)
			return
		}
		http.NotFound(w, r)
	}))
	defer server.Close()

	svc := testEmbyProxyService(t, server.URL)
	svc.client.Timeout = 20 * time.Millisecond
	result, err := svc.CompleteMediaInfo(context.Background(), CompleteMediaInfoRequest{})
	if err != nil {
		t.Fatal(err)
	}
	if result.TimedOut != 1 || result.Failed != 0 || result.Completed != 0 {
		t.Fatalf("超时分类异常：%+v", result)
	}
}

func TestCompleteMediaInfoSkipsRemoteISO(t *testing.T) {
	var postCount atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == "/Items" {
			_, _ = w.Write([]byte(`{"Items":[{"Id":"iso","Name":"远端ISO","Path":"/media/demo.iso.strm","MediaStreams":[],"MediaSources":[{"Path":"https://example.test/demo.iso","MediaStreams":[]}]}],"TotalRecordCount":1}`))
			return
		}
		if r.Method == http.MethodPost {
			postCount.Add(1)
		}
		http.NotFound(w, r)
	}))
	defer server.Close()

	result, err := testEmbyProxyService(t, server.URL).CompleteMediaInfo(context.Background(), CompleteMediaInfoRequest{})
	if err != nil {
		t.Fatal(err)
	}
	if result.Missing != 0 || result.Completed != 0 || postCount.Load() != 0 {
		t.Fatalf("ISO 跳过结果异常：%+v，POST=%d", result, postCount.Load())
	}
}

func TestCompleteMediaInfoLimitsScanToSelectedLibrary(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/Library/SelectableMediaFolders":
			_, _ = w.Write([]byte(`[{"Id":"lib-1","Name":"电影"}]`))
		case "/Items":
			if got := r.URL.Query().Get("ParentId"); got != "lib-1" {
				t.Fatalf("ParentId=%q", got)
			}
			_, _ = w.Write([]byte(`{"Items":[],"TotalRecordCount":0}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	result, err := testEmbyProxyService(t, server.URL).CompleteMediaInfo(context.Background(), CompleteMediaInfoRequest{Mode: "library", LibraryID: "lib-1"})
	if err != nil {
		t.Fatal(err)
	}
	if result.LibraryName != "电影" || result.LibraryID != "lib-1" {
		t.Fatalf("媒体库结果异常：%+v", result)
	}
}
