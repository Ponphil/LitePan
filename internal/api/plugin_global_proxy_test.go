package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"

	"litepan/internal/plugin"
	"litepan/internal/settings"
)

func TestGlobalProxyProbeRejectsCredentialReuse(t *testing.T) {
	var calls atomic.Int32
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		w.WriteHeader(http.StatusBadGateway)
	}))
	defer other.Close()
	svc, err := settings.New(t.Context(), &announcementConfigRepo{values: map[string]string{
		settings.KeyGlobalProxyURL:      "http://old.example:7890",
		settings.KeyGlobalProxyPassword: "saved",
	}})
	if err != nil {
		t.Fatal(err)
	}
	h := &Handler{settings: svc}
	for _, address := range []string{other.URL, strings.Replace(other.URL, "://", "://demo:private@", 1)} {
		body := `{"url":"` + address + `","username":"demo","password":"******"}`
		req := httptest.NewRequest(http.MethodPost, "/api/admin/settings/proxy/test", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		h.testGlobalProxy(w, req)
		if w.Code != http.StatusBadRequest || calls.Load() != 0 || strings.Contains(w.Body.String(), "private") {
			t.Fatalf("不应请求新代理或回显密码，状态=%d 请求数=%d", w.Code, calls.Load())
		}
	}
}

func TestPluginGlobalProxyRoutes(t *testing.T) {
	root := t.TempDir()
	manifest := map[string]any{
		"id": "proxy-test", "name": "代理测试", "version": "1.0.0",
		"api_version": 1, "supports_global_proxy": true,
		"executables": map[string]string{plugin.CurrentPlatformKey(): "bin/test"},
		"tools":       []map[string]any{{"id": "open", "name": "打开"}},
	}
	raw, err := json.Marshal(map[string]any{
		"version": 1,
		"installs": []map[string]any{{
			"manifest": manifest, "enabled": true, "token": "lpp_proxy_test",
			"installed_at": time.Now().UTC().Format(time.RFC3339),
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "state.json"), raw, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(root, "proxy-test", "1.0.0", "bin"), 0o700); err != nil {
		t.Fatal(err)
	}
	plugins, err := plugin.New(plugin.Options{RootDir: root, APIBaseURL: "http://127.0.0.1:1"})
	if err != nil {
		t.Fatal(err)
	}
	svc, err := settings.New(context.Background(), &announcementConfigRepo{values: map[string]string{
		settings.KeyGlobalProxyEnabled: "true",
		settings.KeyGlobalProxyURL:     "http://127.0.0.1:7890",
	}})
	if err != nil {
		t.Fatal(err)
	}
	h := &Handler{plugins: plugins, settings: svc}
	router := chi.NewRouter()
	router.Get("/api/admin/plugins/{id}/global-proxy", h.getPluginGlobalProxy)
	router.Put("/api/admin/plugins/{id}/global-proxy", h.setPluginGlobalProxy)

	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/admin/plugins/proxy-test/global-proxy", nil))
	var state struct {
		Supported        bool `json:"supported"`
		UseGlobalProxy   bool `json:"use_global_proxy"`
		GlobalProxyReady bool `json:"global_proxy_ready"`
	}
	decodeOpenData(t, rec, &state)
	if !state.Supported || state.UseGlobalProxy || !state.GlobalProxyReady {
		t.Fatalf("初始代理状态 = %+v", state)
	}

	rec = httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodPut, "/api/admin/plugins/proxy-test/global-proxy", strings.NewReader(`{"enabled":true}`))
	request.Header.Set("Content-Type", "application/json")
	router.ServeHTTP(rec, request)
	decodeOpenData(t, rec, &state)
	if !state.Supported || !state.UseGlobalProxy || !state.GlobalProxyReady {
		t.Fatalf("启用后的代理状态 = %+v", state)
	}
	supported, enabled, err := plugins.GlobalProxyState("proxy-test")
	if err != nil || !supported || !enabled {
		t.Fatalf("插件服务未保存选择：supported=%v enabled=%v err=%v", supported, enabled, err)
	}
}
