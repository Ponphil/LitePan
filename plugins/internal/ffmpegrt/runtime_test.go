package ffmpegrt

import (
	"bytes"
	"compress/gzip"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestResolveReusesSharedFFmpeg(t *testing.T) {
	data := t.TempDir()
	pluginDir := filepath.Join(data, "plugins", "subtitle-search", "1.0")
	if err := os.MkdirAll(pluginDir, 0o755); err != nil {
		t.Fatal(err)
	}
	shared := filepath.Join(data, "tools", "ffmpeg")
	if runtime.GOOS == "windows" {
		shared += ".exe"
	}
	if err := os.MkdirAll(filepath.Dir(shared), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(shared, []byte("already-there"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("LITEPAN_PLUGIN_DATA_DIR", pluginDir)
	got, err := Resolve()
	if err != nil {
		t.Fatal(err)
	}
	if got != shared {
		t.Fatalf("Resolve() = %q, want shared %q", got, shared)
	}
	body, _ := os.ReadFile(got)
	if string(body) != "already-there" {
		t.Fatalf("共享文件被改写：%q", body)
	}
}

func TestResolveExtractsIntoSharedTools(t *testing.T) {
	data := t.TempDir()
	pluginDir := filepath.Join(data, "plugins", "subtitle-search", "1.0")
	archiveDir := filepath.Join(pluginDir, "ffmpeg")
	if err := os.MkdirAll(archiveDir, 0o755); err != nil {
		t.Fatal(err)
	}
	var archive bytes.Buffer
	gz := gzip.NewWriter(&archive)
	_, _ = gz.Write([]byte("ffmpeg-from-plugin"))
	_ = gz.Close()
	name := runtime.GOOS + "-" + runtime.GOARCH + ".gz"
	if err := os.WriteFile(filepath.Join(archiveDir, name), archive.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("LITEPAN_PLUGIN_DATA_DIR", pluginDir)
	t.Chdir(pluginDir)
	got, err := Resolve()
	if err != nil {
		t.Fatal(err)
	}
	want := filepath.Join(data, "tools", "ffmpeg")
	if runtime.GOOS == "windows" {
		want += ".exe"
	}
	if got != want {
		t.Fatalf("Resolve() = %q, want %q", got, want)
	}
	body, err := os.ReadFile(got)
	if err != nil || string(body) != "ffmpeg-from-plugin" {
		t.Fatalf("解压内容异常：%q, %v", body, err)
	}
}

func TestBundledArchiveIgnoresLegacyName(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "ffmpeg"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "ffmpeg", "ffmpeg.gz"), []byte("legacy"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Chdir(dir)
	if _, err := bundledArchive(); err == nil {
		t.Fatal("不应再把 ffmpeg/ffmpeg.gz 当作可用平台包")
	}
}
