package main

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestChannelDirectory(t *testing.T) {
	base, _ := url.Parse("https://example.test/m/list")
	m3u := "\ufeff#EXTM3U\r\n#EXTINF:-1 group-title=\"地区,高清\",示例, HD\r\n../s/live.m3u8?token=1\r\n#EXTINF:-1,无分组\nrtsp://example.test/1\n"
	rows, skip, err := parsePlaylist([]byte(m3u), base)
	if err != nil || skip != 1 || len(rows) != 1 || rows[0] != (channel{"地区,高清", "示例, HD.m3u8", "https://example.test/s/live.m3u8?token=1"}) {
		t.Fatalf("%+v %d %v", rows, skip, err)
	}
	lines := "#EXTINF:-1,重复\n/a\n#EXTINF:-1,重复\n/b\n#EXTINF:-1,唯一\n/c\n#EXTINF:-1,唯一\n/c\n"
	rows, skip, err = parsePlaylist([]byte("#EXTM3U\n"+lines), base)
	if err != nil || skip != 3 || len(rows) != 1 || rows[0].Name != "唯一.m3u8" {
		t.Fatalf("%+v %d %v", rows, skip, err)
	}
	for _, bad := range []string{"<html>错误页", "#EXTM3U\n#EXT-X-TARGETDURATION:10\n#EXTINF:10,x\n/a.ts", "#EXTM3U\n#EXTINF:-1,X\nfile:///tmp/movie"} {
		if _, _, err := parsePlaylist([]byte(bad), base); err == nil {
			t.Fatal("不应接受：", bad)
		}
	}
}

func TestSubscriptionLifecycle(t *testing.T) {
	root := t.TempDir()
	version := filepath.Join(root, "live-sources", "1.0")
	if err := os.MkdirAll(version, 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("LITEPAN_PLUGIN_DATA_DIR", version)
	body := "#EXTM3U\n#EXTINF:-1 group-title=\"新闻\",本地台\n/one.m3u8\n"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, body) }))
	defer server.Close()
	call := func(tool string, in input) map[string]any {
		t.Helper()
		r, err := handle(t.Context(), tool, in)
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	in := input{Name: "家庭", URL: server.URL + "/sub?token=private", Action: "preview"}
	if got := call("manage", in); got["count"] != 1 || strings.Contains(fmt.Sprint(got), "private") {
		t.Fatal(got)
	}
	if got := call("virtual-list", input{})["entries"].([]entry); len(got) != 0 {
		t.Fatal("预览不应入库")
	}
	in.Action = "add"
	call("manage", in)
	for parent, want := range map[string]entry{"": {"家庭", true}, "家庭": {"新闻", true}, "家庭/新闻": {"本地台.m3u8", false}} {
		got := call("virtual-list", input{Parent: parent})["entries"].([]entry)
		if len(got) != 1 || got[0] != want {
			t.Fatal(parent, got)
		}
	}
	rel := input{Path: "家庭/新闻/本地台.m3u8"}
	if got := call("virtual-resolve", rel)["url"]; got != server.URL+"/one.m3u8" {
		t.Fatal(got)
	}
	state := filepath.Join(root, "live-sources.state.json")
	fi, err := os.Stat(state)
	if err != nil || fi.Mode().Perm()&0077 != 0 {
		t.Fatal("订阅文件应私有", err)
	}
	if err := os.RemoveAll(filepath.Dir(version)); err != nil {
		t.Fatal(err)
	}
	version = filepath.Join(root, "live-sources", "1.1")
	if err := os.MkdirAll(version, 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("LITEPAN_PLUGIN_DATA_DIR", version)
	body = strings.ReplaceAll(body, "one", "two")
	call("manage", input{Action: "refresh", Name: "家庭"})
	body = "无效订阅"
	if _, err := handle(t.Context(), "manage", input{Action: "refresh", Name: "家庭"}); err == nil {
		t.Fatal("刷新应失败")
	}
	if got := call("virtual-resolve", rel)["url"]; got != server.URL+"/two.m3u8" {
		t.Fatal("旧入口应使用最后一次成功的快照", got)
	}
	call("manage", input{Action: "remove", Name: "家庭"})
	if _, err := handle(t.Context(), "virtual-resolve", rel); err == nil {
		t.Fatal("已移除的频道仍可用")
	}
}

func liveTestDir(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	version := filepath.Join(root, "live-sources", "1.0")
	if err := os.MkdirAll(version, 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("LITEPAN_PLUGIN_DATA_DIR", version)
	return root
}

func TestManualChannels(t *testing.T) {
	liveTestDir(t)
	call := func(tool string, in input) map[string]any {
		t.Helper()
		got, err := handle(t.Context(), tool, in)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	got := call("manage", input{Action: "add-channel", Name: "CCTV-1", Group: "央视", URL: "https://example.test/cctv1.m3u8"})
	if channels := got["manual_channels"].([]map[string]any); len(channels) != 1 || channels[0]["name"] != "CCTV-1" || channels[0]["group"] != "央视" {
		t.Fatalf("手动频道列表不正确：%+v", got)
	}
	for parent, want := range map[string]entry{"": {"手动频道", true}, "手动频道": {"央视", true}, "手动频道/央视": {"CCTV-1.m3u8", false}} {
		entries := call("virtual-list", input{Parent: parent})["entries"].([]entry)
		if len(entries) != 1 || entries[0] != want {
			t.Fatalf("虚拟目录 %q = %+v，期望 %+v", parent, entries, want)
		}
	}
	if got := call("virtual-resolve", input{Path: "手动频道/央视/CCTV-1.m3u8"})["url"]; got != "https://example.test/cctv1.m3u8" {
		t.Fatal(got)
	}
	if _, err := handle(t.Context(), "manage", input{Action: "add-channel", Name: "CCTV-1", Group: "央视", URL: "https://example.test/other.m3u8"}); err == nil {
		t.Fatal("同组同名频道应被拒绝")
	}
	call("manage", input{Action: "add-channel", Name: "CCTV-2.m3u8", Group: "央视", URL: "https://example.test/cctv2.m3u8"})
	if _, err := handle(t.Context(), "manage", input{Action: "add-channel", Name: "CCTV-1.m3u8", Group: "央视", URL: "https://example.test/other.m3u8"}); err == nil {
		t.Fatal("同名频道不能用后缀重复添加")
	}
	call("manage", input{Action: "remove-channel", Name: "CCTV-1.m3u8", Group: "央视"})
	if entries := call("virtual-list", input{Parent: "手动频道/央视"})["entries"].([]entry); len(entries) != 1 || entries[0].Name != "CCTV-2.m3u8" {
		t.Fatal(entries)
	}
	call("manage", input{Action: "remove-channel", Name: "CCTV-2", Group: "央视"})
	if entries := call("virtual-list", input{Parent: ""})["entries"].([]entry); len(entries) != 0 {
		t.Fatal("最后一个手动频道移除后，不应留下空的手动频道目录", entries)
	}
	if _, err := handle(t.Context(), "manage", input{Action: "add", Name: "手动频道", URL: "https://example.test/sub"}); err == nil {
		t.Fatal("手动频道名称应保留")
	}
}

func TestRemoveLegacyManualChannel(t *testing.T) {
	sources := []subscription{{Manual: true, Channels: []channel{{Group: "央视", Name: "A.m3u8"}, {Group: "央视", Name: "A.m3u8.m3u8"}}}}
	got, err := removeManualChannel(sources, input{Group: "央视", Name: "A.m3u8"})
	if err != nil || len(got) != 1 || len(got[0].Channels) != 1 || got[0].Channels[0].Name != "A.m3u8" {
		t.Fatalf("旧版双后缀频道移除错误：%+v，%v", got, err)
	}
}

func TestJSONSubscription(t *testing.T) {
	liveTestDir(t)
	body := `{"channels":[{"name":"CCTV-1","group":"央视","url":"/c1.m3u8"},{"name":"CCTV-2","group":"央视","url":"/c2.m3u8"},{"name":"坏地址","group":"其他","url":"rtsp://example.test/x"},{"name":"空地址","url":" "},{"name":"无地址"}]}`
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, body) }))
	defer server.Close()
	in := input{Name: "JSON频道", URL: server.URL + "/list.json", Action: "preview"}
	got, err := handle(t.Context(), "manage", in)
	if err != nil {
		t.Fatal(err)
	}
	if got["count"] != 2 || got["skipped"] != 3 {
		t.Fatalf("JSON 预览=%+v", got)
	}
	in.Action = "add"
	if _, err := handle(t.Context(), "manage", in); err != nil {
		t.Fatal(err)
	}
	if entries := callLive(t, "virtual-list", input{Parent: "JSON频道"})["entries"].([]entry); len(entries) != 1 || entries[0] != (entry{"央视", true}) {
		t.Fatal(entries)
	}
	if got := callLive(t, "virtual-resolve", input{Path: "JSON频道/央视/CCTV-1.m3u8"})["url"]; got != server.URL+"/c1.m3u8" {
		t.Fatal(got)
	}
	if rows, skip, err := parseSubscription([]byte(`[{"name":"A","url":"https://example.test/a.m3u8"}]`), serverURL(t)); err != nil || skip != 0 || len(rows) != 1 || rows[0].Group != "未分组" {
		t.Fatalf("JSON 数组=%+v %d %v", rows, skip, err)
	}
	body = `{"name":"TGTO 电视直播","plugins":[{"manifest":"https://example.test/a.idjplugin"}]}`
	in.Action = "preview"
	if _, err := handle(t.Context(), "manage", in); err == nil || !strings.Contains(err.Error(), "插件索引") {
		t.Fatalf("插件索引应说明不是频道列表：%v", err)
	}
}

func TestPreviewRejectsInvalidSubscriptionName(t *testing.T) {
	liveTestDir(t)
	for _, name := range []string{"", "a/b", "手动频道"} {
		if _, err := handle(t.Context(), "manage", input{Action: "preview", Name: name, URL: "https://example.test/list.m3u"}); err == nil {
			t.Fatalf("预览应提前拒绝订阅名 %q", name)
		}
	}
}

func TestManualChannelRejectsReservedLegacySubscription(t *testing.T) {
	root := liveTestDir(t)
	state := `[{"name":"手动频道","url":"https://example.test/sub","channels":[],"updated":"2026-01-01T00:00:00Z","skipped":0}]`
	if err := os.WriteFile(filepath.Join(root, "live-sources.state.json"), []byte(state), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := handle(t.Context(), "manage", input{Action: "add-channel", Name: "CCTV-1", URL: "https://example.test/cctv1.m3u8"}); err == nil || !strings.Contains(err.Error(), "已有名为") {
		t.Fatalf("普通订阅占用保留名时，添加手动频道应明确报错：%v", err)
	}
}

func callLive(t *testing.T, tool string, in input) map[string]any {
	t.Helper()
	got, err := handle(t.Context(), tool, in)
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func serverURL(t *testing.T) *url.URL {
	t.Helper()
	u, err := url.Parse("https://example.test/list.json")
	if err != nil {
		t.Fatal(err)
	}
	return u
}
