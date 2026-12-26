package api

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"litepan/internal/account"
	"litepan/internal/cache"
	"litepan/internal/core/driverexec"
	"litepan/internal/domain"
	"litepan/internal/driver"
	"litepan/internal/file"
	"litepan/internal/playback"
	"litepan/internal/plugin"
	"litepan/internal/store"
	"litepan/internal/upload"
)

func TestOpenV1FilesUploadAndContent(t *testing.T) {
	ctx := context.Background()
	db, err := store.Open(ctx, store.Options{Memory: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if err := db.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	repos := store.New(db)
	root := t.TempDir()
	folderID := filepath.Join(root, "海报目录")
	if err := os.Mkdir(folderID, 0o700); err != nil {
		t.Fatal(err)
	}
	sourceID := filepath.Join(root, "source.mkv")
	if err := os.WriteFile(sourceID, []byte("0123456789"), 0o600); err != nil {
		t.Fatal(err)
	}
	accountID, err := repos.Accounts.Create(ctx, &domain.Account{
		Name: "本地存储", DriverType: "localfs", IsActive: true,
		Config: fmt.Sprintf(`{"root_path":%q,"cache_ttl":"30"}`, root),
	})
	if err != nil {
		t.Fatal(err)
	}
	drivers := driver.NewManager(repos.Accounts, repos.AuthStates, repos.Configs, nil)
	t.Cleanup(func() { drivers.Close(ctx) })
	dirCache := cache.NewService(cache.Options{MaxItems: 32})
	t.Cleanup(dirCache.Close)
	exec := driverexec.New(drivers, nil)
	files := file.NewService(exec, dirCache, repos.Accounts, nil, nil, nil)

	pluginRoot := t.TempDir()
	const token = "lpp_files_transfer_token"
	manifest := map[string]any{
		"id": "files-transfer", "name": "Files Transfer", "version": "1.0.0", "api_version": 1,
		"permissions": []string{"files.stream", "files.upload"},
		"executables": map[string]string{plugin.CurrentPlatformKey(): "bin/test"},
		"tools":       []map[string]any{{"id": "test", "name": "Test"}},
	}
	raw, err := json.Marshal(map[string]any{
		"version": 1,
		"installs": []map[string]any{{
			"manifest": manifest, "enabled": true, "token": token,
			"installed_at": time.Now().UTC().Format(time.RFC3339),
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(pluginRoot, "state.json"), raw, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(pluginRoot, "files-transfer", "1.0.0"), 0o700); err != nil {
		t.Fatal(err)
	}
	plugins, err := plugin.New(plugin.Options{RootDir: pluginRoot, APIBaseURL: "http://127.0.0.1:1"})
	if err != nil {
		t.Fatal(err)
	}
	router := NewRouter(Deps{
		AccountSvc: account.NewService(account.Options{Accounts: repos.Accounts, AuthStates: repos.AuthStates}),
		Files:      files,
		Playback:   playback.NewService(exec, dirCache),
		Plugins:    plugins,
		Uploads:    new(upload.Manager),
	})
	do := func(method, endpoint string, body *bytes.Reader, contentType string) *httptest.ResponseRecorder {
		t.Helper()
		request := httptest.NewRequest(method, endpoint, body)
		request.Header.Set("Authorization", "Bearer "+token)
		if contentType != "" {
			request.Header.Set("Content-Type", contentType)
		}
		response := httptest.NewRecorder()
		router.ServeHTTP(response, request)
		return response
	}
	uploadForm := func(parentID, name, content, policy string) *httptest.ResponseRecorder {
		t.Helper()
		var body bytes.Buffer
		writer := multipart.NewWriter(&body)
		_ = writer.WriteField("account_id", fmt.Sprint(accountID))
		_ = writer.WriteField("parent_id", parentID)
		_ = writer.WriteField("conflict_policy", policy)
		part, err := writer.CreateFormFile("file", name)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = part.Write([]byte(content))
		_ = writer.Close()
		return do(http.MethodPost, "/api/open/v1/files/upload", bytes.NewReader(body.Bytes()), writer.FormDataContentType())
	}

	// Range 读取应返回部分内容，证明 files.stream 能供 ffmpeg 按 Range 探测/取帧。
	contentRequest := httptest.NewRequest(http.MethodGet, fmt.Sprintf(
		"/api/open/v1/files/content?account_id=%d&file_id=%s", accountID, url.QueryEscape(sourceID)), nil)
	contentRequest.Header.Set("Authorization", "Bearer "+token)
	contentRequest.Header.Set("Range", "bytes=2-5")
	contentResponse := httptest.NewRecorder()
	router.ServeHTTP(contentResponse, contentRequest)
	if contentResponse.Code != http.StatusPartialContent || contentResponse.Body.String() != "2345" {
		t.Fatalf("files content range = %d %q", contentResponse.Code, contentResponse.Body.String())
	}

	first := uploadForm(folderID, "poster.jpg", "poster-one", "fail")
	if first.Code != http.StatusOK {
		t.Fatalf("files upload = %d %s", first.Code, first.Body.String())
	}
	var uploaded struct {
		Conflict bool   `json:"conflict"`
		FileID   string `json:"file_id"`
		Filename string `json:"filename"`
	}
	decodeOpenData(t, first, &uploaded)
	if uploaded.Conflict || uploaded.FileID == "" || uploaded.Filename != "poster.jpg" {
		t.Fatalf("files upload data = %+v", uploaded)
	}
	poster := filepath.Join(folderID, "poster.jpg")
	if data, err := os.ReadFile(poster); err != nil || string(data) != "poster-one" {
		t.Fatalf("uploaded poster = %q, %v", data, err)
	}
	conflict := uploadForm(folderID, "poster.jpg", "poster-two", "")
	var conflictData struct {
		Conflict bool `json:"conflict"`
	}
	decodeOpenData(t, conflict, &conflictData)
	if !conflictData.Conflict {
		t.Fatal("same-name upload without overwrite should report conflict")
	}
	if data, _ := os.ReadFile(poster); string(data) != "poster-one" {
		t.Fatalf("conflict should not overwrite poster: %q", data)
	}
	overwritten := uploadForm(folderID, "poster.jpg", "poster-two", "overwrite")
	var overwriteData struct {
		Conflict bool `json:"conflict"`
	}
	decodeOpenData(t, overwritten, &overwriteData)
	if overwriteData.Conflict {
		t.Fatal("overwrite upload should not report conflict")
	}
	if data, _ := os.ReadFile(poster); string(data) != "poster-two" {
		t.Fatalf("overwrite did not replace poster: %q", data)
	}

	t.Run("路径型ID保留尾空格", func(t *testing.T) {
		if runtime.GOOS == "windows" {
			t.Skip("Windows 常规路径不区分名称末尾的空格")
		}
		spacedFile := sourceID + " "
		if err := os.WriteFile(spacedFile, []byte("另一个文件"), 0o600); err != nil {
			t.Fatal(err)
		}
		endpoint := fmt.Sprintf("/api/open/v1/files/content?account_id=%d&file_id=%s", accountID, url.QueryEscape(spacedFile))
		resp := do(http.MethodGet, endpoint, bytes.NewReader(nil), "")
		if resp.Code != http.StatusOK || resp.Body.String() != "另一个文件" {
			t.Errorf("读取带空格的文件：状态 %d，内容 %q", resp.Code, resp.Body.String())
		}

		spacedDir := folderID + " "
		if err := os.Mkdir(spacedDir, 0o700); err != nil {
			t.Fatal(err)
		}
		target := filepath.Join(spacedDir, "poster.jpg")
		if err := os.WriteFile(target, []byte("旧海报"), 0o600); err != nil {
			t.Fatal(err)
		}
		resp = uploadForm(spacedDir, "poster.jpg", "新海报", "overwrite")
		if resp.Code != http.StatusOK {
			t.Fatalf("覆盖上传失败：%d %s", resp.Code, resp.Body.String())
		}
		if data, err := os.ReadFile(target); err != nil || string(data) != "新海报" {
			t.Errorf("目标目录未更新：%q，%v", data, err)
		}
		if data, err := os.ReadFile(poster); err != nil || string(data) != "poster-two" {
			t.Errorf("误改无尾空格目录的文件：%q，%v", data, err)
		}
	})
}
