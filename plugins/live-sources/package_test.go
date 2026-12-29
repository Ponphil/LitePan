//go:build pluginpackage

package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	virtualmedia "litepan/drivers/VirtualMedia"
	"litepan/internal/driver"
	"litepan/internal/hlsproxy"
	"litepan/internal/plugin"
)

// 使用真正的安装包、虚拟驱动和本地生成的 HLS 素材，不连接外部频道。
func TestPackagedLiveSource(t *testing.T) {
	ffmpeg := os.Getenv("FFMPEG")
	if ffmpeg == "" {
		ffmpeg = "ffmpeg"
	}
	dir := t.TempDir()
	gen := exec.CommandContext(t.Context(), ffmpeg, "-v", "error", "-f", "lavfi", "-i", "color=c=blue:s=160x96:r=10", "-t", "4", "-c:v", "libx264", "-g", "10", "-f", "hls", "-hls_time", "1", "live.m3u8")
	gen.Dir = dir
	if out, err := gen.CombinedOutput(); err != nil {
		t.Fatalf("生成 HLS：%v %s", err, out)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/sub", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintln(w, "#EXTM3U\n#EXTINF:-1 group-title=\"测试\",频道\n/live.m3u8")
	})
	mux.Handle("/", http.FileServer(http.Dir(dir)))
	up := httptest.NewServer(mux)
	defer up.Close()
	ctx := t.Context()
	s, err := plugin.New(plugin.Options{RootDir: t.TempDir(), APIBaseURL: up.URL})
	if err != nil {
		t.Fatal(err)
	}
	install := func(id string) {
		t.Helper()
		raw, err := os.ReadFile(filepath.Join("..", id, "manifest.json"))
		if err != nil {
			t.Fatal(err)
		}
		var manifest plugin.Manifest
		if err := json.Unmarshal(raw, &manifest); err != nil {
			t.Fatal(err)
		}
		f, err := os.Open(filepath.Join("../../dist", manifest.Version, id+"-"+manifest.Version+".lpp"))
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		stage, err := s.Stage(f)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = s.InstallStaged(stage.UploadID); err != nil {
			t.Fatal(err)
		}
	}
	install("vod-sources")
	install("live-sources")
	v := virtualmedia.New(s)
	root, err := v.ListFiles(ctx, "0")
	if err != nil || len(root) != 2 {
		t.Fatalf("根目录=%+v %v", root, err)
	}
	var tv, online string
	for _, d := range root {
		switch d.Name {
		case "电视直播":
			tv = d.ID
		case "在线片库":
			online = d.ID
		}
	}
	if tv == "" || online == "" || tv == online {
		t.Fatal(root)
	}
	r, err := s.RunTool(ctx, "live-sources", "manage", map[string]any{"action": "add", "name": "家庭", "url": up.URL + "/sub"})
	if err != nil || !r.OK {
		t.Fatalf("添加失败：%+v %v", r, err)
	}
	id := tv
	for _, name := range []string{"家庭", "测试", "频道.m3u8"} {
		items, err := v.ListFiles(ctx, id)
		if err != nil || len(items) != 1 || items[0].Name != name {
			t.Fatalf("目录=%+v %v", items, err)
		}
		id = items[0].ID
	}
	resolve := func() string {
		info, err := v.(driver.Downloader).ResolveDownload(ctx, driver.DownloadRequest{FileID: id})
		if err != nil || !info.NoCache || info.URL != up.URL+"/live.m3u8" {
			t.Fatalf("播放解析=%+v %v", info, err)
		}
		return info.URL
	}
	hls := hlsproxy.New([]byte("local-test"))
	gw := httptest.NewServer(hls)
	defer gw.Close()
	if out, err := exec.CommandContext(ctx, ffmpeg, "-v", "error", "-allowed_extensions", "ALL", "-i", gw.URL+hls.PlaybackURL(resolve()), "-frames:v", "30", "-f", "null", "-").CombinedOutput(); err != nil {
		t.Fatalf("直播分片解码：%v %s", err, out)
	}
	if _, err = s.Toggle("live-sources"); err != nil {
		t.Fatal(err)
	}
	root, err = v.ListFiles(ctx, "0")
	if err != nil || len(root) != 1 || root[0].ID != online {
		t.Fatalf("停用后根目录=%+v %v", root, err)
	}
	if _, err := v.(driver.Downloader).ResolveDownload(ctx, driver.DownloadRequest{FileID: id}); err == nil {
		t.Fatal("已停用的直播仍可解析")
	}
	if err = s.Uninstall("live-sources", false); err != nil {
		t.Fatal(err)
	}
	install("live-sources")
	resolve()
}
