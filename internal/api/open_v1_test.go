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
	"litepan/internal/upload"
)

func TestOpenV1PluginTokenMetaAndScopes(t *testing.T) {
	root := t.TempDir()
	const token = "lpp_test_token"
	manifest := map[string]any{
		"id": "scope-test", "name": "Scope Test", "version": "1.0.0",
		"api_version": 1, "permissions": []string{"playback.read"},
		"executables": map[string]string{plugin.CurrentPlatformKey(): "bin/test"},
		"tools":       []map[string]any{{"id": "diagnose", "name": "Diagnose"}},
	}
	state := map[string]any{
		"version": 1,
		"installs": []map[string]any{{
			"manifest": manifest, "enabled": true, "token": token,
			"installed_at": time.Now().UTC().Format(time.RFC3339),
		}},
	}
	raw, err := json.Marshal(state)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "state.json"), raw, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(root, "scope-test", "1.0.0"), 0o700); err != nil {
		t.Fatal(err)
	}
	plugins, err := plugin.New(plugin.Options{RootDir: root, APIBaseURL: "http://127.0.0.1:1"})
	if err != nil {
		t.Fatal(err)
	}
	router := NewRouter(Deps{Plugins: plugins, Uploads: new(upload.Manager)})
	request := httptest.NewRequest(http.MethodGet, "/api/open/v1/meta", nil)
	request.Header.Set("Authorization", "Bearer "+token)
	response := httptest.NewRecorder()
	router.ServeHTTP(response, request)
	if response.Code != http.StatusOK {
		t.Fatalf("meta = %d %s", response.Code, response.Body.String())
	}
	var meta struct {
		APIVersion    int      `json:"api_version"`
		GrantedScopes []string `json:"granted_scopes"`
		Client        struct {
			Kind string `json:"kind"`
			ID   string `json:"id"`
		} `json:"client"`
	}
	decodeOpenData(t, response, &meta)
	if meta.APIVersion != 1 || meta.Client.Kind != "plugin" || meta.Client.ID != "scope-test" ||
		strings.Join(meta.GrantedScopes, ",") != "playback.read" {
		t.Fatalf("meta = %+v", meta)
	}
	if got := response.Header().Get("Cache-Control"); got != "no-store" {
		t.Fatalf("meta cache-control = %q", got)
	}

	// 这个插件只申请了 playback.read，任何没有声明 scope 的 v1 路由都必须拒绝。
	linkRequest := httptest.NewRequest(http.MethodPost, "/api/open/v1/files/download-links", nil)
	linkRequest.Header.Set("Authorization", "Bearer "+token)
	linkResponse := httptest.NewRecorder()
	router.ServeHTTP(linkResponse, linkRequest)
	if linkResponse.Code != http.StatusForbidden {
		t.Fatalf("download-links scope = %d", linkResponse.Code)
	}

	accountsRequest := httptest.NewRequest(http.MethodGet, "/api/open/v1/accounts", nil)
	accountsRequest.Header.Set("Authorization", "Bearer "+token)
	accountsResponse := httptest.NewRecorder()
	router.ServeHTTP(accountsResponse, accountsRequest)
	if accountsResponse.Code != http.StatusForbidden {
		t.Fatalf("accounts scope = %d %s", accountsResponse.Code, accountsResponse.Body.String())
	}

	localResourcesRequest := httptest.NewRequest(http.MethodGet, "/api/open/v1/local-resources", nil)
	localResourcesRequest.Header.Set("Authorization", "Bearer "+token)
	localResourcesResponse := httptest.NewRecorder()
	router.ServeHTTP(localResourcesResponse, localResourcesRequest)
	if localResourcesResponse.Code != http.StatusForbidden {
		t.Fatalf("local-resources scope = %d %s", localResourcesResponse.Code, localResourcesResponse.Body.String())
	}
}
