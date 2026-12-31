package api

import (
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"

	"litepan/internal/plugin"
)

func TestPluginUIRoutes(t *testing.T) {
	root := t.TempDir()
	const token = "lpp_ui_test_token"
	const png = "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mNk+A8AAQUBAScY42YAAAAASUVORK5CYII="
	manifest := map[string]any{
		"id": "ui-test", "name": "UI Test", "version": "1.0.0",
		"ui": "ui/index.html", "api_version": 1,
		"executables": map[string]string{plugin.CurrentPlatformKey(): "bin/test"},
		"tools":       []map[string]any{{"id": "open", "name": "Open"}},
	}
	raw, err := json.Marshal(map[string]any{
		"version": 1,
		"installs": []map[string]any{{
			"manifest": manifest, "enabled": true, "token": token,
			"logo":         "data:image/png;base64," + png,
			"installed_at": time.Now().UTC().Format(time.RFC3339),
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "state.json"), raw, 0o600); err != nil {
		t.Fatal(err)
	}
	uiDir := filepath.Join(root, "ui-test", "1.0.0", "ui")
	if err := os.MkdirAll(filepath.Join(uiDir, "assets"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(uiDir, "index.html"), []byte("<html>ui</html>"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(uiDir, "assets", "app.js"), []byte("console.log(1)"), 0o600); err != nil {
		t.Fatal(err)
	}
	plugins, err := plugin.New(plugin.Options{RootDir: root, APIBaseURL: "http://127.0.0.1:1"})
	if err != nil {
		t.Fatal(err)
	}
	h := &Handler{plugins: plugins}
	router := chi.NewRouter()
	router.Get("/api/admin/plugins/", h.listPlugins)
	router.Get("/api/admin/plugins/{id}/logo", h.pluginLogo)
	router.Post("/api/admin/plugins/{id}/toggle", h.togglePlugin)
	router.Get("/api/admin/plugins/{id}/ui-session", h.pluginUISession)
	router.Get("/api/admin/plugins/{id}/ui-assets/*", h.pluginUIAsset)

	session := httptest.NewRecorder()
	router.ServeHTTP(session, httptest.NewRequest(http.MethodGet, "/api/admin/plugins/ui-test/ui-session", nil))
	if session.Code != http.StatusOK {
		t.Fatalf("ui-session = %d %s", session.Code, session.Body.String())
	}
	var got struct {
		Token string `json:"token"`
	}
	decodeOpenData(t, session, &got)
	if got.Token != token {
		t.Fatalf("ui-session token = %q", got.Token)
	}

	asset := httptest.NewRecorder()
	router.ServeHTTP(asset, httptest.NewRequest(http.MethodGet, "/api/admin/plugins/ui-test/ui-assets/ui/assets/app.js", nil))
	if asset.Code != http.StatusOK || asset.Body.String() != "console.log(1)" || asset.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("ui asset = %d %q %q", asset.Code, asset.Body.String(), asset.Header().Get("Cache-Control"))
	}
	escaped := httptest.NewRecorder()
	router.ServeHTTP(escaped, httptest.NewRequest(http.MethodGet, "/api/admin/plugins/ui-test/ui-assets/bin/test", nil))
	if escaped.Code != http.StatusNotFound {
		t.Fatalf("ui asset outside ui/ = %d %s", escaped.Code, escaped.Body.String())
	}

	list := httptest.NewRecorder()
	router.ServeHTTP(list, httptest.NewRequest(http.MethodGet, "/api/admin/plugins/", nil))
	var result pluginListResponse
	decodeOpenData(t, list, &result)
	if len(result.Plugins) != 1 || strings.Contains(list.Body.String(), png) {
		t.Fatal("插件列表不应内嵌图标")
	}
	logoURL := result.Plugins[0].Logo
	if !strings.HasPrefix(logoURL, "/api/admin/plugins/ui-test/logo?") {
		t.Fatalf("图标地址异常：%q", logoURL)
	}
	toggle := httptest.NewRecorder()
	router.ServeHTTP(toggle, httptest.NewRequest(http.MethodPost, "/api/admin/plugins/ui-test/toggle", nil))
	var disabled plugin.View
	decodeOpenData(t, toggle, &disabled)
	if disabled.Enabled || disabled.Logo != logoURL {
		t.Fatal("停用插件应保留相同的图标地址")
	}
	logo := httptest.NewRecorder()
	router.ServeHTTP(logo, httptest.NewRequest(http.MethodGet, logoURL, nil))
	if logo.Code != http.StatusOK || logo.Header().Get("Content-Type") != "image/png" ||
		logo.Header().Get("Cache-Control") != "private, max-age=31536000, immutable" ||
		base64.StdEncoding.EncodeToString(logo.Body.Bytes()) != png {
		t.Fatalf("图标响应异常：%d %v", logo.Code, logo.Header())
	}
	disabled.Version = "1.1"
	stale := httptest.NewRecorder()
	router.ServeHTTP(stale, httptest.NewRequest(http.MethodGet, withPluginLogoURL(disabled).Logo, nil))
	if stale.Code != http.StatusNotFound || stale.Header().Get("Cache-Control") != "" {
		t.Fatalf("版本不匹配时不能缓存其他版本的图标：%d %v", stale.Code, stale.Header())
	}
}
