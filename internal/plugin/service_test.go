package plugin

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"litepan/internal/domain"
)

func testPluginManifest() Manifest {
	return Manifest{
		ID: "test-plugin", Name: "测试插件", Author: "Test Author", Version: "1.0.0", Description: "test",
		APIVersion: 1, Permissions: []string{"accounts.read"},
		Executables: map[string]string{CurrentPlatformKey(): "bin/test-plugin"},
		Tools: []Tool{{
			ID: "echo", Name: "回显", TimeoutSeconds: 5,
			Inputs: []InputField{{Key: "value", Label: "内容", Type: "text", Required: true}},
		}},
	}
}

func testPluginZip(t *testing.T, manifest Manifest, script string, extraFiles map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	write := func(name string, body []byte) {
		t.Helper()
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write(body); err != nil {
			t.Fatal(err)
		}
	}
	raw, err := json.Marshal(manifest)
	if err != nil {
		t.Fatal(err)
	}
	write("manifest.json", raw)
	write(manifest.Executables[CurrentPlatformKey()], []byte(script))
	for name, body := range extraFiles {
		write(name, []byte(body))
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func pluginTestScript() string {
	return "#!/bin/sh\ncat >/dev/null\nprintf '%s\\n' '{\"type\":\"result\",\"result\":{\"ok\":true,\"title\":\"测试\",\"summary\":\"ok\",\"data\":{\"answer\":42},\"items\":[{\"label\":\"值\",\"value\":\"通过\"}]}}'\n"
}

func ValidateManifest(manifest Manifest) error {
	if err := validateManifestFields(manifest); err != nil {
		return err
	}
	return checkCompatibility(manifest)
}

func TestPluginLifecycleAndScopedToken(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("测试脚本依赖 /bin/sh")
	}
	root := t.TempDir()
	svc, err := New(Options{RootDir: root, APIBaseURL: "http://127.0.0.1:1"})
	if err != nil {
		t.Fatal(err)
	}
	pkg := testPluginZip(t, testPluginManifest(), pluginTestScript(), nil)
	staged, err := svc.Stage(bytes.NewReader(pkg))
	if err != nil {
		t.Fatal(err)
	}
	view, err := svc.InstallStaged(staged.UploadID)
	if err != nil {
		t.Fatal(err)
	}
	if view.ID != "test-plugin" || view.Author != "Test Author" || !view.Enabled || len(view.Tools) != 1 {
		t.Fatalf("installed view = %+v", view)
	}
	token := svc.installs["test-plugin"].Token
	principal, err := svc.Authenticate(token)
	if err != nil || principal.PluginID != "test-plugin" || len(principal.Scopes) != 1 {
		t.Fatalf("authenticate = %+v, %v", principal, err)
	}
	result, err := svc.RunTool(context.Background(), "test-plugin", "echo", map[string]any{"value": "hello"})
	if err != nil || !result.OK || result.Title != "测试" {
		t.Fatalf("run tool = %+v, %v", result, err)
	}
	if got, ok := result.Data["answer"].(float64); !ok || got != 42 {
		t.Fatalf("run tool data = %#v", result.Data)
	}
	if _, err := svc.RunTool(context.Background(), "test-plugin", "echo", map[string]any{}); err == nil {
		t.Fatal("缺少必填输入时不应执行")
	}

	reloaded, err := New(Options{RootDir: root})
	if err != nil {
		t.Fatal(err)
	}
	if got := reloaded.List(); len(got) != 1 {
		t.Fatalf("reloaded list = %+v", got)
	}

	if _, err := svc.Toggle("test-plugin"); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Authenticate(token); err == nil {
		t.Fatal("停用后 token 仍可使用")
	} else if appErr, ok := domain.AsAppError(err); !ok || appErr.Code != domain.CodePermissionDenied {
		t.Fatalf("停用错误 = %v", err)
	}
	if _, err := svc.RunTool(context.Background(), "test-plugin", "echo", map[string]any{"value": "x"}); err == nil {
		t.Fatal("停用插件仍可运行工具")
	}

	if err := svc.Uninstall("test-plugin", false); err != nil {
		t.Fatal(err)
	}
	if len(svc.List()) != 0 {
		t.Fatal("卸载后列表仍有插件")
	}
	if _, err := svc.Authenticate(token); err == nil {
		t.Fatal("卸载后 token 仍可使用")
	}
	if _, err := os.Stat(filepath.Join(root, "test-plugin")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("卸载后目录仍存在：%v", err)
	}
}

func stageTestPlugin(t *testing.T, svc *Service, m Manifest) Staged {
	t.Helper()
	staged, err := svc.Stage(bytes.NewReader(testPluginZip(t, m, pluginTestScript(), nil)))
	if err != nil {
		t.Fatal(err)
	}
	return staged
}

func TestPluginUpgradeAndDataLifetime(t *testing.T) {
	svc, err := New(Options{RootDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	m := testPluginManifest()
	m.Version = "1.9"
	first, err := svc.InstallStaged(stageTestPlugin(t, svc, m).UploadID)
	if err != nil {
		t.Fatal(err)
	}
	oldToken := svc.installs[m.ID].Token
	root := filepath.Join(svc.root, m.ID)
	config := filepath.Join(root, "data", "state.json")
	if err := os.WriteFile(config, []byte("保留"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, version := range []string{"1.9.0", "1.8"} {
		m.Version = version
		if got := stageTestPlugin(t, svc, m); got.BlockedReason == "" || got.UploadID != "" {
			t.Fatalf("应拦截 %s: %+v", version, got)
		}
	}
	m.Version = "1.10"
	m.Permissions = []string{"files.read"}
	upgrade := stageTestPlugin(t, svc, m)
	if upgrade.CurrentVersion != "1.9" || len(upgrade.AddedPermissions) != 1 || upgrade.AddedPermissions[0] != "files.read" {
		t.Fatalf("升级预览不正确: %+v", upgrade)
	}
	// 用户确认期间有任务启动，安装时仍需拦截。
	running, cancel := context.WithCancel(t.Context())
	defer cancel()
	svc.registerActiveLocked(m.ID, &cancel)
	if _, err := svc.InstallStaged(upgrade.UploadID); err == nil || stageTestPlugin(t, svc, m).BlockedReason == "" {
		t.Fatal("任务执行期间不应升级")
	}
	for _, deleteData := range []bool{false, true} {
		if err := svc.Uninstall(m.ID, deleteData); err == nil || running.Err() != nil {
			t.Fatal("任务执行期间应拒绝卸载并保留运行中任务")
		}
	}
	svc.unregisterActiveLocked(m.ID, &cancel)
	if _, err := svc.Toggle(m.ID); err != nil {
		t.Fatal(err)
	}
	got, err := svc.InstallStaged(upgrade.UploadID)
	if err != nil || got.Enabled || !got.InstalledAt.Equal(first.InstalledAt) || got.Version != "1.10" {
		t.Fatalf("升级未保留停用状态或安装时间: %+v, %v", got, err)
	}
	if _, err := os.Stat(filepath.Join(root, first.Version)); !os.IsNotExist(err) {
		t.Fatal("升级后旧程序目录仍在")
	}
	if _, err := svc.Toggle(m.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Authenticate(oldToken); err == nil {
		t.Fatal("旧令牌仍然有效")
	}
	principal, err := svc.Authenticate(svc.installs[m.ID].Token)
	if err != nil || len(principal.Scopes) != 1 || principal.Scopes[0] != "files.read" {
		t.Fatalf("新版权限未生效: %+v %v", principal, err)
	}
	if err := svc.Uninstall(m.ID, false); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.InstallStaged(stageTestPlugin(t, svc, m).UploadID); err != nil {
		t.Fatal(err)
	}
	if raw, err := os.ReadFile(config); err != nil || string(raw) != "保留" {
		t.Fatalf("重装后配置丢失: %q %v", raw, err)
	}
	if err := svc.Uninstall(m.ID, true); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(root); !os.IsNotExist(err) {
		t.Fatal("勾选清除数据后仍有残留")
	}
}

func TestPluginUpgradeSaveFailureKeepsOldVersion(t *testing.T) {
	svc, err := New(Options{RootDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	m := testPluginManifest()
	if _, err := svc.InstallStaged(stageTestPlugin(t, svc, m).UploadID); err != nil {
		t.Fatal(err)
	}
	old := svc.installs[m.ID]
	data := filepath.Join(svc.root, m.ID, "data", "settings")
	if err := os.WriteFile(data, []byte("ok"), 0600); err != nil {
		t.Fatal(err)
	}
	// 用同名目录阻止状态文件替换。
	state := filepath.Join(svc.root, "state.json")
	if err := os.Rename(state, state+".saved"); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(state, 0700); err != nil {
		t.Fatal(err)
	}
	m.Version = "1.1"
	if _, err := svc.InstallStaged(stageTestPlugin(t, svc, m).UploadID); err == nil {
		t.Fatal("保存状态失败时不应升级成功")
	}
	if _, err := svc.Authenticate(old.Token); err != nil {
		t.Fatalf("旧版不可用: %v", err)
	}
	if _, err := os.Stat(filepath.Join(svc.root, m.ID, m.Version)); !os.IsNotExist(err) {
		t.Fatal("新版本目录未清理")
	}
	if raw, err := os.ReadFile(data); err != nil || string(raw) != "ok" {
		t.Fatalf("升级失败损坏数据: %q %v", raw, err)
	}
}

func TestPluginCompatibilityOnStageAndReload(t *testing.T) {
	opts := Options{RootDir: t.TempDir()}
	svc, err := New(opts)
	if err != nil {
		t.Fatal(err)
	}
	for _, change := range []func(*Manifest){
		func(m *Manifest) { m.MinHostVersion = "v99.0" },
		func(m *Manifest) { m.APIVersion++ },
		func(m *Manifest) { m.Permissions = []string{"unknown"} },
	} {
		m := testPluginManifest()
		change(&m)
		if stage := stageTestPlugin(t, svc, m); stage.BlockedReason == "" || stage.UploadID != "" || stage.Manifest.Name != m.Name {
			t.Fatalf("不兼容预览: %+v", stage)
		}
	}
	m := testPluginManifest()
	if _, err := svc.InstallStaged(stageTestPlugin(t, svc, m).UploadID); err != nil {
		t.Fatal(err)
	}
	old := svc.installs[m.ID]
	old.Manifest.MinHostVersion = "v99.0"
	if err := svc.saveStateLocked(); err != nil {
		t.Fatal(err)
	}
	reloaded, err := New(opts)
	if err != nil {
		t.Fatal(err)
	}
	if list := reloaded.List(); len(list) != 1 || !list[0].Enabled || list[0].Incompatible == "" || reloaded.IsEnabled(m.ID) {
		t.Fatalf("应保留用户的启用选择但禁止执行: %+v", list)
	}
	if _, err := reloaded.Authenticate(old.Token); err == nil {
		t.Fatal("不兼容时应拒绝令牌")
	}
	if _, err := reloaded.RunTool(t.Context(), m.ID, "echo", map[string]any{"value": "x"}); err == nil || !strings.Contains(err.Error(), "v99.0") {
		t.Fatalf("不兼容时应拦截工具: %v", err)
	}
	m.Version = "1.1"
	if _, err := reloaded.InstallStaged(stageTestPlugin(t, reloaded, m).UploadID); err != nil || !reloaded.IsEnabled(m.ID) {
		t.Fatalf("应允许升级至兼容版本: %v", err)
	}
}

func TestPluginInstallDirUnavailableOrDeleted(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("测试脚本依赖 /bin/sh")
	}
	root := t.TempDir()
	svc, err := New(Options{RootDir: root, APIBaseURL: "http://127.0.0.1:1"})
	if err != nil {
		t.Fatal(err)
	}
	staged, err := svc.Stage(bytes.NewReader(testPluginZip(t, testPluginManifest(), pluginTestScript(), nil)))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.InstallStaged(staged.UploadID); err != nil {
		t.Fatal(err)
	}
	token := svc.installs["test-plugin"].Token
	// 用普通文件挡住版本目录，模拟无法访问，避免依赖测试进程的文件权限。
	parent := filepath.Join(root, "test-plugin")
	if err := os.Rename(parent, parent+".saved"); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(parent, nil, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Authenticate(token); err == nil || svc.IsEnabled("test-plugin") {
		t.Fatal("安装目录不可访问时仍可使用插件")
	}
	svc.List()
	if err := os.Remove(parent); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(parent+".saved", parent); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Authenticate(token); err != nil {
		t.Fatalf("目录恢复后插件不可用：%v", err)
	}
	if err := os.RemoveAll(parent); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Authenticate("other-key"); err == nil || svc.installs["test-plugin"] == nil {
		t.Fatal("无关密钥不应触发插件清理")
	}
	if _, err := svc.Authenticate(token); err == nil {
		t.Fatal("删除安装目录后、未调用 List 前旧 token 仍可使用")
	}
	if got := svc.List(); len(got) != 0 {
		t.Fatalf("删除安装目录后列表仍有插件：%+v", got)
	}
	if _, err := svc.Authenticate(token); err == nil {
		t.Fatal("删除安装目录后旧 token 仍可使用")
	}
	reloaded, err := New(Options{RootDir: root})
	if err != nil {
		t.Fatal(err)
	}
	if got := reloaded.List(); len(got) != 0 {
		t.Fatalf("重启后已删除的插件又出现：%+v", got)
	}
}

func TestNewResolvesRelativeRoot(t *testing.T) {
	dir := t.TempDir()
	old, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(dir); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(old) })
	svc, err := New(Options{RootDir: "plugins", APIBaseURL: "http://127.0.0.1:1"})
	if err != nil {
		t.Fatal(err)
	}
	if !filepath.IsAbs(svc.root) {
		t.Fatalf("plugin root = %q, want absolute path", svc.root)
	}
}

func TestManifestFileActions(t *testing.T) {
	m := testPluginManifest()
	m.UI = "ui/index.html"
	m.Permissions = []string{"files.read", "files.download-links"}
	m.FileActions = []FileAction{{Tool: "echo", Name: "处理文件", Files: true, Multiple: true}}
	if err := ValidateManifest(m); err != nil {
		t.Fatal(err)
	}
	if actions := viewOf(&installRecord{Manifest: m}).FileActions; len(actions) != 1 || !actions[0].Multiple {
		t.Fatal("文件菜单未传给前端")
	}
	m.FileActions[0].Tool = "missing"
	if ValidateManifest(m) == nil {
		t.Fatal("允许了未声明工具")
	}
	m.FileActions[0].Tool = "echo"
	m.UI = ""
	if ValidateManifest(m) == nil {
		t.Fatal("允许了无 UI 的文件动作")
	}
	m.UI = "ui/index.html"
	m.Permissions = nil
	if ValidateManifest(m) == nil {
		t.Fatal("允许了无文件读取权限的文件动作")
	}
	m.FileActions = nil
	m.Permissions = []string{"files.download-links"}
	if ValidateManifest(m) == nil {
		t.Fatal("允许了无文件读取权限的签发")
	}
}

func TestValidateManifestFileFilter(t *testing.T) {
	manifest := testPluginManifest()
	manifest.Tools[0].Inputs = append(manifest.Tools[0].Inputs, InputField{
		Key: "file_id", Label: "文件", Type: "file", FileFilter: "media",
	})
	if err := ValidateManifest(manifest); err != nil {
		t.Fatalf("media file filter should be valid: %v", err)
	}

	manifest.Tools[0].Inputs[len(manifest.Tools[0].Inputs)-1].FileFilter = "all"
	if err := ValidateManifest(manifest); err == nil {
		t.Fatal("unsupported file filter should be rejected")
	}

	manifest = testPluginManifest()
	manifest.Tools[0].Inputs[0].FileFilter = "media"
	if err := ValidateManifest(manifest); err == nil {
		t.Fatal("file_filter on a text field should be rejected")
	}
}

func TestStageCleansExpiredPackages(t *testing.T) {
	svc, err := New(Options{RootDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	pkg := testPluginZip(t, testPluginManifest(), pluginTestScript(), nil)
	stage := func() string {
		t.Helper()
		preview, err := svc.Stage(bytes.NewReader(pkg))
		if err != nil {
			t.Fatal(err)
		}
		return filepath.Join(svc.root, ".staging", preview.UploadID+".lpp")
	}
	expired, pending := stage(), stage()
	old := time.Now().Add(-2 * time.Hour)
	if err := os.Chtimes(expired, old, old); err != nil {
		t.Fatal(err)
	}
	stage()
	if _, err := os.Stat(expired); !os.IsNotExist(err) {
		t.Errorf("过期暂存包未删除，错误 %v", err)
	}
	if _, err := os.Stat(pending); err != nil {
		t.Errorf("应保留仍在确认期的暂存包，错误 %v", err)
	}
}

func TestPluginRejectsUnsafePackage(t *testing.T) {
	svc, err := New(Options{RootDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	pkg := testPluginZip(t, testPluginManifest(), pluginTestScript(), map[string]string{"../escape.txt": "bad"})
	if _, err := svc.Stage(bytes.NewReader(pkg)); err == nil {
		t.Fatal("路径穿越的插件包不应通过校验")
	}
	manifest := testPluginManifest()
	manifest.Permissions = append(manifest.Permissions, "files.nonexistent")
	raw, err := json.Marshal(manifest)
	if err != nil {
		t.Fatal(err)
	}
	_ = raw
	if err := ValidateManifest(manifest); err == nil || !strings.Contains(err.Error(), "未支持的权限") {
		t.Fatalf("verify permission error = %v", err)
	}
	if _, err := os.Stat(filepath.Join(svc.root, ".staging")); err != nil {
		t.Fatalf("staging dir: %v", err)
	}
}

func TestPluginStyleFileRoundTrip(t *testing.T) {
	root := t.TempDir()
	manifest := testPluginManifest()
	manifest.Style = "style.css"
	const css = `:scope { color: red; }`
	pkg := testPluginZip(t, manifest, pluginTestScript(), map[string]string{"style.css": css})
	svc, err := New(Options{RootDir: root})
	if err != nil {
		t.Fatal(err)
	}
	staged, err := svc.Stage(bytes.NewReader(pkg))
	if err != nil {
		t.Fatal(err)
	}
	view, err := svc.InstallStaged(staged.UploadID)
	if err != nil {
		t.Fatal(err)
	}
	if view.Style != css {
		t.Fatalf("installed style = %q", view.Style)
	}
	reloaded, err := New(Options{RootDir: root})
	if err != nil {
		t.Fatal(err)
	}
	if list := reloaded.List(); len(list) != 1 || list[0].Style != css {
		t.Fatalf("persisted style = %+v", list)
	}
}

func TestPluginStyleValidation(t *testing.T) {
	for name, extra := range map[string]map[string]string{
		"missing":    nil,
		"import":     {"style.css": "@import 'x.css';"},
		"url":        {"style.css": ":scope { background: url(x.png); }"},
		"unbalanced": {"style.css": ":scope { color: red; "},
	} {
		t.Run(name, func(t *testing.T) {
			manifest := testPluginManifest()
			manifest.Style = "style.css"
			pkg := testPluginZip(t, manifest, pluginTestScript(), extra)
			svc, err := New(Options{RootDir: t.TempDir()})
			if err != nil {
				t.Fatal(err)
			}
			if _, err := svc.Stage(bytes.NewReader(pkg)); err == nil {
				t.Fatal("invalid plugin style should be rejected")
			}
		})
	}
}

func TestValidateManifestAllowsResourceScopes(t *testing.T) {
	manifest := testPluginManifest()
	manifest.Permissions = []string{"local-resources.read", "local-resources.delete", "caches.invalidate", "databases.maintenance", "files.read", "files.stream", "files.upload", "files.write", "files.delete", "local-upload.read", "local-upload.write"}
	if err := ValidateManifest(manifest); err != nil {
		t.Fatalf("plugin scopes should be valid: %v", err)
	}
	for _, scope := range manifest.Permissions {
		if PermissionLabel(scope) == "" {
			t.Fatalf("%s needs a permission label", scope)
		}
	}
}

func TestPluginUIEntryValidation(t *testing.T) {
	manifest := testPluginManifest()
	manifest.UI = "ui/index.html"
	if err := ValidateManifest(manifest); err != nil {
		t.Fatalf("valid ui entry rejected: %v", err)
	}
	manifest.UI = "index.html"
	if err := ValidateManifest(manifest); err == nil {
		t.Fatal("ui entry outside ui/ should be rejected")
	}
	manifest.UI = "ui/index.txt"
	if err := ValidateManifest(manifest); err == nil {
		t.Fatal("ui entry must be .html")
	}
}

func TestValidateManifestUISize(t *testing.T) {
	for _, size := range []string{"sm", "md", "lg", "xl"} {
		manifest := testPluginManifest()
		manifest.UI = "ui/index.html"
		manifest.UISize = size
		if err := ValidateManifest(manifest); err != nil {
			t.Fatalf("ui_size %q rejected: %v", size, err)
		}
	}
	manifest := testPluginManifest()
	manifest.UI = "ui/index.html"
	manifest.UISize = "huge"
	if err := ValidateManifest(manifest); err == nil {
		t.Fatal("invalid ui_size should be rejected")
	}
}

func TestPluginUIRoundTripAndFileAccess(t *testing.T) {
	manifest := testPluginManifest()
	manifest.UI = "ui/index.html"
	manifest.UIBare = true
	manifest.UISize = "md"
	manifest.UIHideTitle = true
	ui, assets := "<html>cleanup</html>", "console.log('cleanup')"
	pkg := testPluginZip(t, manifest, pluginTestScript(), map[string]string{
		"ui/index.html":    ui,
		"ui/assets/app.js": assets,
	})
	svc, err := New(Options{RootDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	staged, err := svc.Stage(bytes.NewReader(pkg))
	if err != nil {
		t.Fatal(err)
	}
	view, err := svc.InstallStaged(staged.UploadID)
	if err != nil {
		t.Fatal(err)
	}
	if view.UI != "ui/index.html" {
		t.Fatalf("view.ui = %q", view.UI)
	}
	if !view.UIBare {
		t.Fatal("view.ui_bare should round-trip")
	}
	if view.UISize != "md" {
		t.Fatalf("view.ui_size = %q", view.UISize)
	}
	if !view.UIHideTitle {
		t.Fatal("view.ui_hide_title should round-trip")
	}
	got, err := svc.UIFile("test-plugin", "ui/assets/app.js")
	if err != nil || string(got) != assets {
		t.Fatalf("ui asset = %q, %v", got, err)
	}
	if _, err := svc.UIFile("test-plugin", "bin/test-plugin"); err == nil {
		t.Fatal("ui file access outside ui/ should be rejected")
	}
	token, err := svc.UISessionToken("test-plugin")
	if err != nil || token != svc.installs["test-plugin"].Token {
		t.Fatalf("ui session token = %q, %v", token, err)
	}
	if _, err := svc.Toggle("test-plugin"); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.UISessionToken("test-plugin"); err == nil {
		t.Fatal("disabled plugin should not issue a ui session token")
	}
}

func TestPluginUIMissingEntryIsRejected(t *testing.T) {
	manifest := testPluginManifest()
	manifest.UI = "ui/index.html"
	pkg := testPluginZip(t, manifest, pluginTestScript(), nil)
	svc, err := New(Options{RootDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Stage(bytes.NewReader(pkg)); err == nil {
		t.Fatal("missing ui entry should be rejected")
	}
}

func testPluginLogoPNG(t *testing.T) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 2, 2))
	img.Set(0, 0, color.RGBA{R: 76, G: 116, B: 223, A: 255})
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestPluginLogoRoundTrip(t *testing.T) {
	root := t.TempDir()
	manifest := testPluginManifest()
	pkg := testPluginZip(t, manifest, pluginTestScript(), map[string]string{
		"logo.png": string(testPluginLogoPNG(t)),
	})
	svc, err := New(Options{RootDir: root})
	if err != nil {
		t.Fatal(err)
	}
	staged, err := svc.Stage(bytes.NewReader(pkg))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(staged.Logo, "data:image/png;base64,") {
		t.Fatalf("staged logo = %q", staged.Logo)
	}
	view, err := svc.InstallStaged(staged.UploadID)
	if err != nil {
		t.Fatal(err)
	}
	if view.Logo != staged.Logo {
		t.Fatalf("installed logo differs from staged logo")
	}
	reloaded, err := New(Options{RootDir: root})
	if err != nil {
		t.Fatal(err)
	}
	if list := reloaded.List(); len(list) != 1 || list[0].Logo != staged.Logo {
		t.Fatalf("persisted logo = %+v", list)
	}
}

func TestPluginLogoValidation(t *testing.T) {
	manifest := testPluginManifest()
	pkg := testPluginZip(t, manifest, pluginTestScript(), map[string]string{"logo.png": "not a png"})
	svc, err := New(Options{RootDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Stage(bytes.NewReader(pkg)); err == nil {
		t.Fatal("invalid logo should be rejected")
	}
}

func TestValidateToolInputOptionalAccountCanBeOmitted(t *testing.T) {
	tool := Tool{ID: "optional-account", Inputs: []InputField{{
		Key: "account_id", Label: "账号", Type: "account", Required: false,
	}}}
	if err := validateToolInput(tool, map[string]any{}); err != nil {
		t.Fatalf("可选账号留空应允许提交：%v", err)
	}
	if err := validateToolInput(tool, map[string]any{"account_id": float64(0)}); err == nil {
		t.Fatal("显式提交非法账号 0 仍应拒绝")
	}
}
