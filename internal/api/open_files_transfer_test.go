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
	"strings"
	"sync"
	"sync/atomic"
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

	t.Run("本地上传中断只保留可续传文件", func(t *testing.T) {
		for _, resumable := range []bool{false, true} {
			dir, err := os.MkdirTemp(root, "cancel-")
			if err != nil {
				t.Fatal(err)
			}
			cancelCtx, cancel := context.WithCancel(ctx)
			req := driver.LocalUploadRequest{
				LocalPath: sourceID, FileName: "test.mkv", ParentID: dir,
				OnProgress: func(int64, int64, string) { cancel() },
			}
			if resumable {
				req.OnResumeState = func(state map[string]any) { req.ResumeState = state }
			}
			_, err = files.UploadLocal(cancelCtx, accountID, req)
			cancel()
			if err == nil {
				t.Fatal("复制中途已取消，应返回错误")
			}
			entries, err := os.ReadDir(dir)
			if err != nil {
				t.Fatal(err)
			}
			if !resumable {
				if len(entries) != 0 {
					t.Errorf("不可续传的临时文件未清理：%v", entries)
				}
				continue
			}
			if len(entries) != 1 || filepath.Join(dir, entries[0].Name()) != req.ResumeState["temp_path"] {
				t.Fatalf("断点文件未保留：%v", entries)
			}
			req.OnProgress = nil
			if _, err := files.UploadLocal(ctx, accountID, req); err != nil {
				t.Fatalf("续传失败：%v", err)
			}
		}
	})

	pluginRoot := t.TempDir()
	const token = "lpp_files_transfer_token"
	manifest := map[string]any{
		"id": "files-transfer", "name": "Files Transfer", "version": "1.0.0", "api_version": 1,
		"permissions": []string{"files.stream", "files.upload", "playback.read", "files.read", "files.download-links"},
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
	secret := []byte("temporary-link-test")
	stream := playback.NewService(exec, dirCache)
	router := NewRouter(Deps{
		Secret:     secret,
		AccountSvc: account.NewService(account.Options{Accounts: repos.Accounts, AuthStates: repos.AuthStates}),
		Files:      files,
		Playback:   stream,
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
	uploadForm := func(parentID, name, content, policy string, filename ...string) *httptest.ResponseRecorder {
		t.Helper()
		var body bytes.Buffer
		writer := multipart.NewWriter(&body)
		_ = writer.WriteField("account_id", fmt.Sprint(accountID))
		_ = writer.WriteField("parent_id", parentID)
		_ = writer.WriteField("conflict_policy", policy)
		if len(filename) > 0 {
			_ = writer.WriteField("filename", filename[0])
		}
		part, err := writer.CreateFormFile("file", name)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = part.Write([]byte(content))
		_ = writer.Close()
		return do(http.MethodPost, "/api/open/v1/files/upload", bytes.NewReader(body.Bytes()), writer.FormDataContentType())
	}

	t.Run("单文件签名链接", func(t *testing.T) {
		issue := func(id string) *httptest.ResponseRecorder {
			body, _ := json.Marshal(map[string]any{"account_id": accountID, "file_id": id})
			return do(http.MethodPost, "/api/open/v1/files/download-links", bytes.NewReader(body), "application/json")
		}
		if got := issue(folderID); got.Code != http.StatusBadRequest {
			t.Fatalf("目录签发 %d %s", got.Code, got.Body)
		}
		var link struct{ Path, Name string }
		decodeOpenData(t, issue(sourceID), &link)
		if link.Name != "source.mkv" || !strings.HasPrefix(link.Path, "/api/d/") || strings.Contains(link.Path, token) {
			t.Fatal("签发结果错误")
		}
		fetch := func(method, path, byteRange string) *httptest.ResponseRecorder {
			r := httptest.NewRequest(method, path, nil)
			r.Header.Set("User-Agent", "test-downloader")
			if byteRange != "" {
				r.Header.Set("Range", byteRange)
			}
			w := httptest.NewRecorder()
			router.ServeHTTP(w, r)
			return w
		}
		if w := fetch("HEAD", link.Path, ""); w.Code != 200 || w.Body.Len() != 0 || w.Header().Get("Content-Length") != "10" {
			t.Fatalf("HEAD %d %s", w.Code, w.Body)
		}
		var wg sync.WaitGroup
		for _, part := range []struct{ r, text string }{{"bytes=0-3", "0123"}, {"bytes=4-", "456789"}, {"bytes=0-3", "0123"}} {
			wg.Go(func() {
				w := fetch("GET", link.Path, part.r)
				if w.Code != 206 || w.Body.String() != part.text {
					t.Errorf("Range %s = %d %q", part.r, w.Code, w.Body)
				}
			})
		}
		wg.Wait()
		expired := downloadTicket{AccountID: accountID, FileID: sourceID, Expires: time.Now().Unix() - 1}
		for _, path := range []string{link.Path + "x", expired.path(signDownload(secret, "litepan/download/v1"))} {
			if w := fetch("GET", path, ""); w.Code != 403 {
				t.Fatalf("无效链接返回 %d", w.Code)
			}
		}
		var upstreamReads atomic.Int32
		upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			upstreamReads.Add(1)
			if r.Header.Get("Cookie") != "driver=secret" {
				t.Error("代理未携带驱动凭据")
			}
			http.ServeContent(w, r, "source.mkv", time.Time{}, strings.NewReader("0123456789"))
		}))
		defer upstream.Close()
		stream.InvalidateAccount(accountID) // 清除前面本地文件的解析结果。
		epoch := dirCache.Epoch()
		var calls atomic.Int32
		stream.SetDownloadResolverHook(func(_ context.Context, id int64, _, fileID, ua string, media bool) (*domain.DownloadInfo, bool, error) {
			if id != accountID || fileID != sourceID || ua != "test-downloader" || media {
				t.Error("没有按原文件和请求 UA 取链")
			}
			n := calls.Add(1)
			link := &domain.DownloadInfo{Mode: domain.DownloadRedirect, URL: fmt.Sprintf("%s/%d", upstream.URL, n), Size: 10, FileName: "source.mkv"}
			if n <= 2 {
				link.NoCache = true
			} else {
				link.Headers = http.Header{"Cookie": {"driver=secret"}}
				link.ChunkSize, link.TransferChunkSize = 1, 4
			}
			return link, true, nil
		})
		defer stream.SetDownloadResolverHook(nil)
		for i := 1; i <= 2; i++ {
			w := fetch("GET", link.Path, "bytes=0-3")
			if w.Code != 302 || w.Header().Get("Location") != fmt.Sprintf("%s/%d", upstream.URL, i) {
				t.Fatalf("重定向 %d %v", w.Code, w.Header())
			}
			if w.Body.Len() != 0 {
				t.Fatalf("重定向响应体 = %q，期望为空", w.Body.Bytes())
			}
			if got := w.Header().Get("Content-Length"); got != "" && got != "0" {
				t.Fatalf("重定向 Content-Length = %q，期望为空或 0", got)
			}
		}
		for i := range 8 {
			wg.Go(func() {
				w := fetch("GET", link.Path, fmt.Sprintf("bytes=%d-%d", i, i+1))
				if w.Code != 206 || w.Body.String() != "0123456789"[i:i+2] {
					t.Errorf("并发代理分段 %d = %d %q", i, w.Code, w.Body)
				}
			})
		}
		wg.Wait()
		w := fetch("GET", link.Path, "bytes=2-5")
		if w.Code != 206 || w.Body.String() != "2345" || w.Header().Get("Location") != "" || w.Header().Get("Cookie") != "" {
			t.Fatalf("凭据代理 %d %s", w.Code, w.Body)
		}
		if got := calls.Load() - 2; got != 1 {
			t.Errorf("并发代理分段及重试应共用一次取链，实际 %d 次", got)
		}
		if got := upstreamReads.Load(); got != 9 {
			t.Errorf("签名下载的 9 个区间应各读取一次，实际 %d 次", got)
		}
		if dirCache.Epoch() != epoch {
			t.Error("签名下载不应主动失效共享缓存")
		}
	})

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

	for _, name := range []string{"", "   "} {
		if res := uploadForm(folderID, "blob", "invalid", "overwrite", name); res.Code != http.StatusBadRequest {
			t.Errorf("显式空白文件名 %q 应拒绝，得到 %d", name, res.Code)
		}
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

		payload, _ := json.Marshal(openPlaybackDescribeRequest{AccountID: accountID, FileID: spacedFile})
		resp = do(http.MethodPost, "/api/open/v1/playback/describe", bytes.NewReader(payload), "application/json")
		var desc playback.Description
		decodeOpenData(t, resp, &desc)
		if desc.FileID != spacedFile {
			t.Errorf("诊断目标变成 %q", desc.FileID)
		}

		resp = uploadForm(folderID, "blob", "尾空格", "overwrite", "poster.jpg ")
		if data, err := os.ReadFile(poster + " "); resp.Code != http.StatusOK || err != nil || string(data) != "尾空格" {
			t.Fatalf("未保留显式文件名：%d %q %v", resp.Code, data, err)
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
