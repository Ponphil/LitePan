package plugin

import (
	"bytes"
	"context"
	"runtime"
	"testing"
)

func installTestPlugin(t *testing.T, svc *Service, manifest Manifest) View {
	t.Helper()
	stage, err := svc.Stage(bytes.NewReader(testPluginZip(t, manifest, pluginTestScript(), nil)))
	if err != nil {
		t.Fatal(err)
	}
	view, err := svc.InstallStaged(stage.UploadID)
	if err != nil {
		t.Fatal(err)
	}
	return view
}

func TestPluginGlobalProxyChoicePersistsAcrossReloadAndUpgrade(t *testing.T) {
	root := t.TempDir()
	svc, err := New(Options{RootDir: root, APIBaseURL: "http://127.0.0.1:5211"})
	if err != nil {
		t.Fatal(err)
	}
	manifest := testPluginManifest()
	manifest.SupportsGlobalProxy = true
	view := installTestPlugin(t, svc, manifest)
	if !view.SupportsGlobalProxy || view.UseGlobalProxy {
		t.Fatalf("新插件支持开关且默认关闭：%+v", view)
	}
	view, err = svc.SetUseGlobalProxy(view.ID, true)
	if err != nil || !view.UseGlobalProxy {
		t.Fatalf("启用插件代理失败：%+v，%v", view, err)
	}
	reloaded, err := New(Options{RootDir: root, APIBaseURL: "http://127.0.0.1:5211"})
	if err != nil {
		t.Fatal(err)
	}
	supported, enabled, err := reloaded.GlobalProxyState(manifest.ID)
	if err != nil || !supported || !enabled {
		t.Fatalf("重启后插件代理选择丢失：supported=%v enabled=%v err=%v", supported, enabled, err)
	}

	next := manifest
	next.Version = "1.1.0"
	view = installTestPlugin(t, reloaded, next)
	if !view.UseGlobalProxy {
		t.Fatal("同 ID 升级且仍支持代理时应保留选择")
	}

	withoutSupport := next
	withoutSupport.Version = "1.2.0"
	withoutSupport.SupportsGlobalProxy = false
	view = installTestPlugin(t, reloaded, withoutSupport)
	if view.UseGlobalProxy || view.SupportsGlobalProxy {
		t.Fatalf("新版本不支持代理时应清掉选择：%+v", view)
	}
	if _, err := reloaded.SetUseGlobalProxy(view.ID, true); err == nil {
		t.Fatal("不支持全局代理的插件不应允许打开开关")
	}
}

func TestPluginProxyEnvInjectedOnlyWhenSelected(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("测试脚本依赖 /bin/sh")
	}
	t.Setenv("HTTP_PROXY", "http://host-leak.example:1")
	t.Setenv("HTTPS_PROXY", "http://host-leak.example:1")
	t.Setenv("NO_PROXY", "host-leak.example")
	const script = `#!/bin/sh
cat >/dev/null
printf '{"type":"result","result":{"ok":true,"data":{"http":"%s","https":"%s","no":"%s"}}}\n' "$HTTP_PROXY" "$HTTPS_PROXY" "$NO_PROXY"
`
	calls := 0
	var seenBaseURL string
	svc, err := New(Options{
		RootDir:    t.TempDir(),
		APIBaseURL: "http://127.0.0.1:5211",
		GlobalProxyEnv: func(apiBaseURL string) []string {
			calls++
			seenBaseURL = apiBaseURL
			return []string{
				"HTTP_PROXY=http://plugin-proxy.example:7890",
				"HTTPS_PROXY=http://plugin-proxy.example:7890",
				"NO_PROXY=localhost,litepan.internal",
			}
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	manifest := testPluginManifest()
	manifest.SupportsGlobalProxy = true
	stage, err := svc.Stage(bytes.NewReader(testPluginZip(t, manifest, script, nil)))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.InstallStaged(stage.UploadID); err != nil {
		t.Fatal(err)
	}
	run := func() map[string]any {
		t.Helper()
		result, err := svc.RunTool(context.Background(), manifest.ID, "echo", map[string]any{"value": "x"})
		if err != nil {
			t.Fatal(err)
		}
		return result.Data
	}
	assertNoProxy := func(data map[string]any) {
		t.Helper()
		for _, key := range []string{"http", "https", "no"} {
			if data[key] != "" {
				t.Fatalf("关闭插件代理时不应注入 %s，实际 %v；宿主环境也不应泄漏", key, data[key])
			}
		}
	}

	assertNoProxy(run())
	if calls != 0 {
		t.Fatalf("关闭插件代理时不应请求代理环境，实际调用 %d 次", calls)
	}
	if _, err := svc.SetUseGlobalProxy(manifest.ID, true); err != nil {
		t.Fatal(err)
	}
	data := run()
	if data["http"] != "http://plugin-proxy.example:7890" ||
		data["https"] != "http://plugin-proxy.example:7890" ||
		data["no"] != "localhost,litepan.internal" {
		t.Fatalf("插件未收到完整代理环境：%v", data)
	}
	if calls != 1 || seenBaseURL != "http://127.0.0.1:5211" {
		t.Fatalf("代理环境构造参数不正确：calls=%d apiBaseURL=%q", calls, seenBaseURL)
	}
	if _, err := svc.SetUseGlobalProxy(manifest.ID, false); err != nil {
		t.Fatal(err)
	}
	assertNoProxy(run())
	if calls != 1 {
		t.Fatalf("关闭代理后不应再构造代理环境，调用 %d 次", calls)
	}
}
