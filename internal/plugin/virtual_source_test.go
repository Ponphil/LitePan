package plugin

import (
	"bytes"
	"context"
	"runtime"
	"testing"

	"litepan/internal/domain"
)

func virtualSourceTestManifest() Manifest {
	return Manifest{
		ID: "virtual-source-test", Name: "虚拟源测试", Author: "Test", Version: "1.0.0", APIVersion: 1,
		Executables: map[string]string{CurrentPlatformKey(): "bin/virtual-test"},
		Tools: []Tool{
			{ID: "vlist", Name: "列条目", Hidden: true},
			{ID: "vresolve", Name: "解析地址", Hidden: true},
		},
		VirtualSource: &VirtualSourceSpec{Name: "测试媒体", ListTool: "vlist", ResolveTool: "vresolve"},
	}
}

func virtualSourceTestScript() string {
	return `#!/bin/sh
input=$(cat)
case "$input" in
  *'"tool":"vlist"'*)
    printf '%s\n' '{"type":"result","result":{"ok":true,"data":{"entries":[{"name":"剧集","is_dir":true},{"name":"S01E01.m3u8","is_dir":false,"size":123}]}}}' ;;
  *'"tool":"vresolve"'*)
    printf '%s\n' '{"type":"result","result":{"ok":true,"data":{"url":"https://cdn.example.com/a.m3u8","mode":"proxy","headers":{"Referer":"https://example.com/watch","X-Test":"1"}}}}' ;;
  *)
    printf '%s\n' '{"type":"result","result":{"ok":false,"summary":"unexpected tool"}}' ;;
esac
`
}

func TestVirtualSourceToolsAndView(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("测试脚本依赖 /bin/sh")
	}
	root := t.TempDir()
	svc, err := New(Options{RootDir: root, APIBaseURL: "http://127.0.0.1:1"})
	if err != nil {
		t.Fatal(err)
	}
	staged, err := svc.Stage(bytes.NewReader(testPluginZip(t, virtualSourceTestManifest(), virtualSourceTestScript(), nil)))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.InstallStaged(staged.UploadID); err != nil {
		t.Fatal(err)
	}

	sources, err := svc.VirtualSources(context.Background())
	if err != nil || len(sources) != 1 || sources[0].PluginID != "virtual-source-test" || sources[0].Name != "测试媒体" {
		t.Fatalf("VirtualSources() = %+v, %v", sources, err)
	}
	entries, err := svc.ListVirtual(context.Background(), "virtual-source-test", "")
	if err != nil || len(entries) != 2 || entries[0].Name != "剧集" || !entries[0].IsDir || entries[1].Size != 123 {
		t.Fatalf("ListVirtual() = %+v, %v", entries, err)
	}
	stream, err := svc.ResolveVirtual(context.Background(), "virtual-source-test", "剧集/S01E01.m3u8")
	if err != nil || stream.URL != "https://cdn.example.com/a.m3u8" || stream.Mode != domain.DownloadProxy ||
		stream.Headers.Get("Referer") != "https://example.com/watch" {
		t.Fatalf("ResolveVirtual() = %+v, %v", stream, err)
	}
	if _, err := svc.ListVirtual(context.Background(), "virtual-source-test", "../escape"); err == nil {
		t.Fatal("不合法父路径应被拒绝")
	}
	views := svc.List()
	if len(views) != 1 || len(views[0].Tools) != 0 {
		t.Fatalf("隐藏的虚拟源工具不应出现在插件卡片：%+v", views)
	}
}

func TestValidateManifestVirtualSourceReferences(t *testing.T) {
	m := virtualSourceTestManifest()
	if err := ValidateManifest(m); err != nil {
		t.Fatalf("合法虚拟源清单被拒绝：%v", err)
	}
	for _, mutate := range []func(*Manifest){
		func(m *Manifest) { m.VirtualSource.Name = "../x" },
		func(m *Manifest) { m.VirtualSource.ListTool = "missing" },
		func(m *Manifest) { m.VirtualSource.ResolveTool = m.VirtualSource.ListTool },
	} {
		bad := virtualSourceTestManifest()
		mutate(&bad)
		if err := ValidateManifest(bad); err == nil {
			t.Fatalf("非法虚拟源清单应被拒绝：%+v", bad.VirtualSource)
		}
	}
}

func TestVirtualToolErrorUsesSourceError(t *testing.T) {
	err := virtualToolError(ToolResult{Summary: "context deadline exceeded"}, "虚拟源解析播放地址失败")
	appErr, ok := domain.AsAppError(err)
	if !ok {
		t.Fatalf("virtualToolError should return an app error: %v", err)
	}
	if appErr.Code != domain.CodeSourceError || appErr.HTTPStatus() != 502 {
		t.Fatalf("virtualToolError code=%s status=%d", appErr.Code, appErr.HTTPStatus())
	}
}
