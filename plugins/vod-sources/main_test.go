package main

import (
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strings"
	"sync"
	"testing"
)

func TestConcurrentStateWriters(t *testing.T) {
	if id := os.Getenv("LITEPAN_TEST_WRITER_ID"); id != "" {
		result := handleManage(map[string]any{"op": "add-source", "name": id, "url": "https://example.com/" + id})
		if !result.OK {
			t.Fatal(result.Summary)
		}
		return
	}
	setupTestState(t)
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for i := range 6 {
		wg.Go(func() {
			cmd := exec.CommandContext(t.Context(), exe, "-test.run=^TestConcurrentStateWriters$")
			cmd.Env = append(os.Environ(), fmt.Sprintf("LITEPAN_TEST_WRITER_ID=%d", i))
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Errorf("子进程失败：%v %s", err, out)
			}
		})
	}
	wg.Wait()
	state, err := loadState()
	if err != nil || len(state.Sources) != 6 {
		t.Fatalf("并发写入发生丢失：%+v，%v", state, err)
	}
}

func setupTestState(t *testing.T) {
	t.Helper()
	t.Setenv("LITEPAN_PLUGIN_DATA_DIR", t.TempDir())
}

type mockCMS struct {
	server         *httptest.Server
	mu             sync.Mutex
	playURL1       string
	playURL2       string
	searchRequests int
	detailRequests int
}

func newMockCMS(t *testing.T) *mockCMS {
	t.Helper()
	m := &mockCMS{playURL1: "https://cdn.example.com/play-1.m3u8", playURL2: "https://cdn.example.com/play-2.m3u8"}
	m.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		if q.Get("ac") != "videolist" {
			http.Error(w, "bad ac", http.StatusBadRequest)
			return
		}
		if ids := q.Get("ids"); ids != "" {
			m.mu.Lock()
			m.detailRequests++
			play1, play2 := m.playURL1, m.playURL2
			m.mu.Unlock()
			if ids != "123456789012345678" {
				_, _ = w.Write([]byte(`{"list":[]}`))
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"list": []any{map[string]any{
				"vod_id": json.Number(ids), "vod_name": "测试片", "vod_year": "2026", "type_name": "电影",
				"vod_play_url": fmt.Sprintf("第1集$%s#第2集$%s", play1, play2),
			}}})
			return
		}
		m.mu.Lock()
		m.searchRequests++
		m.mu.Unlock()
		_ = json.NewEncoder(w).Encode(map[string]any{"list": []any{map[string]any{
			"vod_id": json.Number("123456789012345678"), "vod_name": "测试片", "vod_year": "2026",
			"type_name": "电影", "vod_remarks": "HD",
		}}})
	}))
	t.Cleanup(m.server.Close)
	return m
}

func setPlayURLs(m *mockCMS, one, two string) {
	m.mu.Lock()
	m.playURL1, m.playURL2 = one, two
	m.mu.Unlock()
}

func resultData(t *testing.T, result toolResult) map[string]any {
	t.Helper()
	raw, err := json.Marshal(result.Data)
	if err != nil {
		t.Fatal(err)
	}
	var out map[string]any
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestSearchAddToLibraryAndReResolve(t *testing.T) {
	setupTestState(t)
	mock := newMockCMS(t)

	if got := handleManage(map[string]any{"op": "add-source", "name": "测试源", "url": mock.server.URL + "/api.php/provide/vod"}); !got.OK {
		t.Fatalf("add-source: %+v", got)
	}
	state, err := loadState()
	if err != nil || len(state.Sources) != 1 || !state.Sources[0].Enabled {
		t.Fatalf("source state: %+v, %v", state, err)
	}
	searched := handleManage(map[string]any{"op": "search", "keyword": "测试片"})
	if !searched.OK {
		t.Fatalf("search: %+v", searched)
	}
	data := resultData(t, searched)
	results, ok := data["results"].([]any)
	if !ok || len(results) != 1 {
		t.Fatalf("search results: %#v", data)
	}
	hit := results[0].(map[string]any)
	if hit["vod_id"] != "123456789012345678" || hit["title"] != "测试片" {
		t.Fatalf("search hit: %#v", hit)
	}
	added := handleManage(map[string]any{"op": "add-vod", "source_id": state.Sources[0].ID, "vod_id": hit["vod_id"], "title": hit["title"], "year": hit["year"], "type_name": hit["type_name"]})
	if !added.OK {
		t.Fatalf("add-vod: %+v", added)
	}
	state, _ = loadState()
	if len(state.Library) != 1 || state.Library[0].Folder != "测试片 (2026)" || len(state.Library[0].Episodes) != 2 {
		t.Fatalf("library: %+v", state.Library)
	}
	folder := state.Library[0].Folder
	entries, err := listLibrary("")
	if err != nil || len(entries) != 1 || entries[0].Name != folder || !entries[0].IsDir {
		t.Fatalf("list root: %+v, %v", entries, err)
	}
	entries, err = listLibrary(folder)
	if err != nil || len(entries) != 2 || entries[0].Name != "第01集.m3u8" || entries[1].Name != "第02集.m3u8" {
		t.Fatalf("list folder: %+v, %v", entries, err)
	}
	url, err := resolveLibrary(folder + "/第01集.m3u8")
	if err != nil || url != mock.playURL1 {
		t.Fatalf("resolve initial: %q %v", url, err)
	}
	setPlayURLs(mock, "https://cdn.example.com/new-1.m3u8", "https://cdn.example.com/new-2.m3u8")
	url, err = resolveLibrary(folder + "/第01集.m3u8")
	if err != nil || url != "https://cdn.example.com/new-1.m3u8" {
		t.Fatalf("resolve refreshed: %q %v", url, err)
	}

	setPlayURLs(mock, "", "https://cdn.example.com/new-2.m3u8")
	if url, err := resolveLibrary(folder + "/第01集.m3u8"); err == nil || url != "" {
		t.Fatalf("第一集失效后不应播放第二集：%q %v", url, err)
	}

	state.Library[0].Episodes[0].Label = ""
	if err := saveState(state); err != nil {
		t.Fatal(err)
	}
	setPlayURLs(mock, "https://cdn.example.com/legacy.m3u8", "")
	if url, err := resolveLibrary(folder + "/第01集.m3u8"); err != nil || url != "https://cdn.example.com/legacy.m3u8" {
		t.Fatalf("无标签的旧条目应继续按序号播放：%q %v", url, err)
	}
}

func TestManualLibraryEntry(t *testing.T) {
	setupTestState(t)
	result := handleManage(map[string]any{"op": "add-manual", "title": "手动测试", "url": "https://vod1.maowushi.com/20260831/aFaoubYm/index.m3u8"})
	if !result.OK {
		t.Fatalf("add-manual: %+v", result)
	}
	entries, err := listLibrary("手动测试")
	if err != nil || len(entries) != 1 || entries[0].Name != "播放.m3u8" {
		t.Fatalf("manual entries: %+v, %v", entries, err)
	}
	url, err := resolveLibrary("手动测试/播放.m3u8")
	if err != nil || url != "https://vod1.maowushi.com/20260831/aFaoubYm/index.m3u8" {
		t.Fatalf("manual resolve: %q %v", url, err)
	}
}

func TestImportSubscriptionAndDuplicates(t *testing.T) {
	setupTestState(t)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"sources": []any{
			map[string]any{"name": "甲源", "url": "https://a.example.com/api.php/provide/vod"},
			map[string]any{"name": "乙源", "url": "https://b.example.com/api.php/provide/vod"},
		}})
	}))
	defer server.Close()
	result := handleManage(map[string]any{"op": "import-subscription", "url": server.URL + "/sources.json"})
	if !result.OK {
		t.Fatalf("import: %+v", result)
	}
	state, _ := loadState()
	if len(state.Sources) != 2 {
		t.Fatalf("sources: %+v", state.Sources)
	}
	again := handleManage(map[string]any{"op": "import-subscription", "url": server.URL + "/sources.json"})
	if !again.OK || !strings.Contains(again.Summary, "跳过 2") {
		t.Fatalf("duplicate import: %+v", again)
	}
	state, _ = loadState()
	if len(state.Sources) != 2 {
		t.Fatalf("duplicate sources were added: %+v", state.Sources)
	}
}

func TestParsePlayURLPrefersHLSGroup(t *testing.T) {
	raw := "线路A$https://cdn.example.com/a.mp4#第2集$https://cdn.example.com/b.mp4$$$线路B$https://cdn.example.com/c.m3u8#第2集$https://cdn.example.com/d.m3u8"
	eps := parsePlayURL(raw)
	if len(eps) != 2 || eps[0].URL != "https://cdn.example.com/c.m3u8" || eps[1].Label != "第2集" {
		t.Fatalf("parsePlayURL: %+v", eps)
	}
}

func TestCheckVodAndSource(t *testing.T) {
	setupTestState(t)
	mock := newMockCMS(t)
	probe := probeTestServer(t, "")
	setPlayURLs(mock, probe.URL+"/master.m3u8", probe.URL+"/master.m3u8")
	boot := handleManage(map[string]any{"op": "add-source", "name": "测试源", "url": mock.server.URL + "/api.php/provide/vod"})
	if !boot.OK {
		t.Fatalf("add-source: %+v", boot)
	}
	state, _ := loadState()
	sourceID := state.Sources[0].ID
	ok := handleManage(map[string]any{"op": "check-vod", "source_id": sourceID, "vod_id": "123456789012345678", "origin": "http://127.0.0.1:5211"})
	if !ok.OK || !strings.Contains(ok.Summary, "可播放") {
		t.Fatalf("check-vod ok: %+v", ok)
	}
	if !strings.Contains(ok.Summary, "2 集") {
		t.Fatalf("check-vod summary should include episode count: %+v", ok)
	}
	for input, want := range map[string]string{
		"可播放（HLS，HTTP 200，10 ms）": "可播放（HLS，54 集，HTTP 200，10 ms）",
		"直链可访问（HTTP 200）":         "直链可访问（HTTP 200，54 集）",
	} {
		if got := withEpisodeCount(input, 54); got != want {
			t.Errorf("withEpisodeCount(%q) = %q, want %q", input, got, want)
		}
	}
	failure := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { http.Error(w, "no", http.StatusForbidden) }))
	defer failure.Close()
	setPlayURLs(mock, failure.URL+"/master.m3u8", failure.URL+"/master.m3u8")
	bad := handleManage(map[string]any{"op": "check-vod", "source_id": sourceID, "vod_id": "123456789012345678", "origin": "http://127.0.0.1:5211"})
	if bad.OK || !strings.Contains(bad.Summary, "403") {
		t.Fatalf("check-vod 403: %+v", bad)
	}
	srcCheck := handleManage(map[string]any{"op": "check-source", "id": sourceID})
	if !srcCheck.OK || !strings.Contains(srcCheck.Summary, "可访问") {
		t.Fatalf("check-source: %+v", srcCheck)
	}
}

func TestLibraryCustomDirectoryPaths(t *testing.T) {
	setupTestState(t)
	mock := newMockCMS(t)
	if got := handleManage(map[string]any{"op": "add-source", "name": "测试源", "url": mock.server.URL + "/api.php/provide/vod"}); !got.OK {
		t.Fatalf("add-source: %+v", got)
	}
	state, _ := loadState()
	sourceID := state.Sources[0].ID
	added := handleManage(map[string]any{
		"op": "add-vod", "source_id": sourceID, "vod_id": "123456789012345678",
		"title": "测试片", "year": "2026", "type_name": "电影", "dir": "/根目录/电影",
	})
	if !added.OK {
		t.Fatalf("add-vod with dir: %+v", added)
	}
	if !strings.Contains(added.Summary, "电影/测试片 (2026)") {
		t.Fatalf("summary should show full library path: %q", added.Summary)
	}
	manual := handleManage(map[string]any{"op": "add-manual", "title": "手动手剧", "url": "https://example.com/manual-a.m3u8", "dir": "电视剧/国产"})
	if !manual.OK {
		t.Fatalf("add-manual with dir: %+v", manual)
	}
	state, _ = loadState()
	if len(state.Library) != 2 || state.Library[0].Dir != "电影" || state.Library[1].Dir != "电视剧/国产" {
		t.Fatalf("library dirs: %+v", state.Library)
	}

	rootEntries, err := listLibrary("")
	if err != nil || len(rootEntries) != 2 || rootEntries[0].Name != "电影" || rootEntries[1].Name != "电视剧" || !rootEntries[0].IsDir {
		t.Fatalf("root tree: %+v %v", rootEntries, err)
	}
	movieEntries, err := listLibrary("电影")
	if err != nil || len(movieEntries) != 1 || movieEntries[0].Name != "测试片 (2026)" {
		t.Fatalf("movie folder: %+v %v", movieEntries, err)
	}
	episodes, err := listLibrary("电影/测试片 (2026)")
	if err != nil || len(episodes) != 2 || episodes[0].Name != "第01集.m3u8" {
		t.Fatalf("movie episodes: %+v %v", episodes, err)
	}
	if url, err := resolveLibrary("电影/测试片 (2026)/第01集.m3u8"); err != nil || url != mock.playURL1 {
		t.Fatalf("nested resolve: %q %v", url, err)
	}
	if entries, err := listLibrary("电视剧"); err != nil || len(entries) != 1 || entries[0].Name != "国产" {
		t.Fatalf("tv category: %+v %v", entries, err)
	}
	if url, err := resolveLibrary("电视剧/国产/手动手剧/播放.m3u8"); err != nil || url != "https://example.com/manual-a.m3u8" {
		t.Fatalf("nested manual resolve: %q %v", url, err)
	}
	if _, err := listLibrary("电影/不存在"); err == nil {
		t.Fatal("missing subdirectory should fail")
	}
	if got := handleManage(map[string]any{"op": "add-manual", "title": "冲突", "url": "https://example.com/manual-b.m3u8", "dir": "电影/测试片 (2026)"}); got.OK {
		t.Fatal("directory colliding with an item folder must be rejected")
	}
	state, _ = loadState()
	if got := handleManage(map[string]any{"op": "add-vod", "source_id": sourceID, "vod_id": "123456789012345678", "dir": "电视剧"}); got.OK {
		t.Fatal("same source/vod must still be rejected")
	}
	_ = state

	for input, want := range map[string]string{
		"/根目录/电影":        "电影",
		" /在线片库/电视剧/国产 ": "电视剧/国产",
		"":               "",
		"根目录":            "",
		"电影//科幻/":        "电影/科幻",
	} {
		got, err := normalizeLibraryDir(input)
		if err != nil || got != want {
			t.Fatalf("normalizeLibraryDir(%q) = %q, %v; want %q", input, got, err, want)
		}
	}
	if _, err := normalizeLibraryDir("电影/../x"); err == nil {
		t.Fatal("dot-dot path must be rejected")
	}
	if _, err := normalizeLibraryDir("一/二/三/四/五/六/七"); err == nil {
		t.Fatal("too deep directory must be rejected")
	}
}

func TestLibraryDirectoryNameCollisions(t *testing.T) {
	setupTestState(t)
	a, err := addManualToLibrary("同名", "https://example.com/a.m3u8", "电影")
	if err != nil || a.Folder != "同名" {
		t.Fatalf("first: %+v %v", a, err)
	}
	b, err := addManualToLibrary("同名", "https://example.com/b.m3u8", "电影")
	if err != nil || b.Folder != "同名 (2)" {
		t.Fatalf("second in same dir: %+v %v", b, err)
	}
	c, err := addManualToLibrary("同名", "https://example.com/c.m3u8", "电视剧")
	if err != nil || c.Folder != "同名" {
		t.Fatalf("same title in another dir: %+v %v", c, err)
	}
	// A root-level title must not collide with an existing top-level directory name.
	rootTitle, err := addManualToLibrary("电影", "https://example.com/d.m3u8", "")
	if err != nil || rootTitle.Folder != "电影 (2)" {
		t.Fatalf("root title should avoid directory name: %+v %v", rootTitle, err)
	}
	if entries, err := listLibrary("电影"); err != nil || len(entries) != 2 {
		t.Fatalf("movie dir should remain listable after root title: %+v %v", entries, err)
	}
	if _, err := addManualToLibrary("再一层", "https://example.com/e.m3u8", "电影/同名/子目录"); err == nil {
		t.Fatal("descending through an item folder must be rejected")
	}
}

func TestMoveLibraryDirectory(t *testing.T) {
	setupTestState(t)
	first, err := addManualToLibrary("同名", "https://example.com/a.m3u8", "电影")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := addManualToLibrary("同名", "https://example.com/b.m3u8", "电视剧"); err != nil {
		t.Fatal(err)
	}
	root, err := addManualToLibrary("未分类片", "https://example.com/c.m3u8", "")
	if err != nil {
		t.Fatal(err)
	}

	moved := handleManage(map[string]any{"op": "move-library", "id": first.ID, "dir": " /根目录/电视剧 "})
	if !moved.OK {
		t.Fatalf("move-library: %+v", moved)
	}
	state, _ := loadState()
	var got *LibraryItem
	for i := range state.Library {
		if state.Library[i].ID == first.ID {
			got = &state.Library[i]
		}
	}
	if got == nil || got.Dir != "电视剧" || got.Folder != "同名 (2)" {
		t.Fatalf("moved item should avoid the destination name collision: %+v", got)
	}
	if entries, err := listLibrary("电视剧"); err != nil || len(entries) != 2 {
		t.Fatalf("destination tree: %+v %v", entries, err)
	}

	same := handleManage(map[string]any{"op": "move-library", "id": first.ID, "dir": "电视剧"})
	if !same.OK {
		t.Fatalf("same-dir move should succeed: %+v", same)
	}
	state, _ = loadState()
	for i := range state.Library {
		if state.Library[i].ID == first.ID && state.Library[i].Folder != "同名 (2)" {
			t.Fatalf("same-dir move should not rename again: %+v", state.Library[i])
		}
	}

	rootMoved := handleManage(map[string]any{"op": "move-library", "id": root.ID, "dir": "电影/科幻"})
	if !rootMoved.OK {
		t.Fatalf("move to new nested dir: %+v", rootMoved)
	}
	if _, err := listLibrary("电影/科幻/未分类片"); err != nil {
		t.Fatalf("new nested dir not listed: %v", err)
	}

	if blocked := handleManage(map[string]any{"op": "move-library", "id": first.ID, "dir": "电视剧/同名"}); blocked.OK {
		t.Fatal("moving under an existing item folder should be rejected")
	}
	if missing := handleManage(map[string]any{"op": "move-library", "id": "not-a-real-id", "dir": "电影"}); missing.OK {
		t.Fatal("unknown library item should be rejected")
	}
}

func TestAddVodUsesCheckedDetail(t *testing.T) {
	setupTestState(t)
	mock := newMockCMS(t)
	probe := probeTestServer(t, "")
	setPlayURLs(mock, probe.URL+"/master.m3u8", probe.URL+"/master.m3u8")
	if got := handleManage(map[string]any{"op": "add-source", "name": "测试源", "url": mock.server.URL + "/api.php/provide/vod"}); !got.OK {
		t.Fatalf("add-source: %+v", got)
	}
	state, _ := loadState()
	sourceID := state.Sources[0].ID
	check := handleManage(map[string]any{"op": "check-vod", "source_id": sourceID, "vod_id": "123456789012345678", "origin": "http://127.0.0.1:5211"})
	if !check.OK {
		t.Fatalf("check-vod: %+v", check)
	}
	detail, ok := resultData(t, check)["detail"].(map[string]any)
	if !ok || detail["title"] != "测试片" {
		t.Fatalf("check-vod must include detail for reuse: %#v", resultData(t, check)["detail"])
	}
	episodes, _ := detail["episodes"].([]any)
	if len(episodes) != 2 {
		t.Fatalf("detail episodes: %#v", detail["episodes"])
	}
	before := mock.detailRequests
	added := handleManage(map[string]any{"op": "add-vod", "source_id": sourceID, "vod_id": "123456789012345678", "title": "测试片", "year": "2026", "type_name": "电影", "detail": detail})
	if !added.OK {
		t.Fatalf("add-vod with detail: %+v", added)
	}
	if mock.detailRequests != before {
		t.Fatalf("add-vod re-fetched detail: before=%d after=%d", before, mock.detailRequests)
	}
	state, _ = loadState()
	if len(state.Library) != 1 || len(state.Library[0].Episodes) != 2 {
		t.Fatalf("library entry: %+v", state.Library)
	}
}

func TestIPv4First(t *testing.T) {
	v4a := net.IPAddr{IP: net.ParseIP("192.0.2.1")}
	v4b := net.IPAddr{IP: net.ParseIP("198.51.100.1")}
	v6 := net.IPAddr{IP: net.ParseIP("2001:db8::1")}
	got := ipv4First([]net.IPAddr{v6, v4a, v4b})
	if len(got) != 3 || !got[0].IP.Equal(v4a.IP) || !got[1].IP.Equal(v4b.IP) || !got[2].IP.Equal(v6.IP) {
		t.Fatalf("ipv4First = %v", got)
	}
}

func TestCleanVirtualNameTruncation(t *testing.T) {
	prefix := strings.Repeat("影", 79)
	for _, sep := range []string{" ", "/", "."} {
		if got := cleanVirtualName(prefix + sep + "作品"); got != prefix {
			t.Fatalf("截断后保留了无效结尾 %q", got)
		}
	}
	if got := cleanVirtualName("... / "); got != "未命名" {
		t.Fatalf("空标题应保留占位名，得到 %q", got)
	}
}
