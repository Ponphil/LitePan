package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"litepan/internal/plugin"
	"litepan/internal/settings"
	"litepan/internal/store"
	"litepan/internal/upload"
)

func TestOpenV1LocalUploadConfigAndPluginGate(t *testing.T) {
	ctx := t.Context()
	db, err := store.Open(ctx, store.Options{Memory: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if err := db.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	repos := store.New(db)
	settingsSvc, err := settings.New(ctx, repos.Configs)
	if err != nil {
		t.Fatal(err)
	}
	if err := settingsSvc.Update(ctx, map[string]string{
		settings.KeyLocalUploadMappings: `[{"name":"媒体库","path":"/mnt/media"}]`,
	}); err != nil {
		t.Fatal(err)
	}

	root := t.TempDir()
	const token = "lpp_local_upload_test"
	raw, err := json.Marshal(map[string]any{
		"version": 1,
		"installs": []map[string]any{{
			"manifest": map[string]any{
				"id": "local-upload", "name": "从服务器上传", "version": "1.0", "api_version": 1,
				"permissions": []string{"local-upload.read", "local-upload.write"},
				"executables": map[string]string{plugin.CurrentPlatformKey(): "bin/test"},
				"tools":       []map[string]any{{"id": "settings", "name": "目录映射"}},
			},
			"enabled": true, "token": token,
			"installed_at": time.Now().UTC().Format(time.RFC3339),
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "state.json"), raw, 0o600); err != nil {
		t.Fatal(err)
	}
	plugins, err := plugin.New(plugin.Options{RootDir: root, APIBaseURL: "http://127.0.0.1:1"})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(root, "local-upload", "1.0"), 0o700); err != nil {
		t.Fatal(err)
	}
	router := NewRouter(Deps{Plugins: plugins, Settings: settingsSvc, Uploads: new(upload.Manager)})
	do := func(method, endpoint string, payload any) *httptest.ResponseRecorder {
		t.Helper()
		var body *strings.Reader
		if payload == nil {
			body = strings.NewReader("")
		} else {
			raw, err := json.Marshal(payload)
			if err != nil {
				t.Fatal(err)
			}
			body = strings.NewReader(string(raw))
		}
		request := httptest.NewRequest(method, endpoint, body)
		request.Header.Set("Authorization", "Bearer "+token)
		response := httptest.NewRecorder()
		router.ServeHTTP(response, request)
		return response
	}
	configEndpoint := "/api/open/v1/local-upload/config"
	var got struct {
		Mappings []localUploadMapping `json:"mappings"`
	}
	response := do(http.MethodGet, configEndpoint, nil)
	if response.Code != http.StatusOK {
		t.Fatalf("open local-upload config = %d %s", response.Code, response.Body.String())
	}
	decodeOpenData(t, response, &got)
	if len(got.Mappings) != 1 || got.Mappings[0].Name != "媒体库" || got.Mappings[0].Path != "/mnt/media" {
		t.Fatalf("local-upload config = %+v", got)
	}
	response = do(http.MethodPost, configEndpoint, map[string]any{
		"mappings": []localUploadMapping{{Name: "资料", Path: "relative/path"}},
	})
	if response.Code != http.StatusBadRequest {
		t.Fatalf("invalid mapping should be rejected: %d %s", response.Code, response.Body.String())
	}
	response = do(http.MethodPost, configEndpoint, map[string]any{
		"mappings": []localUploadMapping{{Name: "资料", Path: "/mnt/new"}},
	})
	if response.Code != http.StatusOK {
		t.Fatalf("update local-upload config = %d %s", response.Code, response.Body.String())
	}
	decodeOpenData(t, response, &got)
	if len(got.Mappings) != 1 || got.Mappings[0].Path != "/mnt/new" {
		t.Fatalf("updated local-upload config = %+v", got)
	}

	if err := settingsSvc.Update(ctx, map[string]string{"local_upload_enabled": "true"}); err == nil {
		t.Fatal("旧 local_upload_enabled 设置应已移除")
	}
	handler := &Handler{settings: settingsSvc, plugins: plugins}
	readEffective := func() bool {
		t.Helper()
		rec := httptest.NewRecorder()
		handler.getLocalUploadConfig(rec, httptest.NewRequest(http.MethodGet, "/", nil))
		var out struct {
			Enabled bool `json:"enabled"`
		}
		decodeOpenData(t, rec, &out)
		return out.Enabled
	}
	if !readEffective() {
		t.Fatal("enabled local-upload plugin should expose the upload tab")
	}
	if _, err := plugins.Toggle("local-upload"); err != nil {
		t.Fatal(err)
	}
	if readEffective() {
		t.Fatal("disabled local-upload plugin should hide the upload tab")
	}
	if _, err := plugins.Toggle("local-upload"); err != nil {
		t.Fatal(err)
	}
	if !readEffective() {
		t.Fatal("re-enabled local-upload plugin should restore the upload tab")
	}
}
