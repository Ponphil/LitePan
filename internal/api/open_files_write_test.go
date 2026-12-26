package api

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	_ "litepan/drivers/LocalFs"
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

func TestOpenV1FilesWrite(t *testing.T) {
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
	inbox := filepath.Join(root, "inbox")
	dest := filepath.Join(root, "dest")
	dest2 := filepath.Join(root, "dest2")
	for _, dir := range []string{inbox, dest, dest2} {
		if err := os.Mkdir(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	oldFile := filepath.Join(inbox, "旧名.mkv")
	batchA := filepath.Join(inbox, "批量一.txt")
	batchB := filepath.Join(inbox, "批量二.txt")
	for _, path := range []string{oldFile, batchA, batchB} {
		if err := os.WriteFile(path, []byte("test"), 0o600); err != nil {
			t.Fatal(err)
		}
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
	dirCache := cache.NewService(cache.Options{MaxItems: 128})
	t.Cleanup(dirCache.Close)
	files := file.NewService(driverexec.New(drivers, nil), dirCache, repos.Accounts, nil, nil, nil)

	const (
		writeToken  = "lpp_files_write_token"
		deleteToken = "lpp_files_delete_token"
		readToken   = "lpp_files_read_token"
	)
	pluginRoot := t.TempDir()
	installs := make([]map[string]any, 0, 3)
	for _, spec := range []struct {
		id, token string
		perms     []string
	}{
		{"files-write-test", writeToken, []string{"files.read", "files.write"}},
		{"files-delete-test", deleteToken, []string{"files.delete"}},
		{"files-read-test", readToken, []string{"files.read"}},
	} {
		installs = append(installs, map[string]any{
			"manifest": map[string]any{
				"id": spec.id, "name": spec.id, "version": "1.0.0", "api_version": 1,
				"permissions": spec.perms,
				"executables": map[string]string{plugin.CurrentPlatformKey(): "bin/test"},
				"tools":       []map[string]any{{"id": "test", "name": "Test"}},
			},
			"enabled": true, "token": spec.token, "installed_at": time.Now().UTC().Format(time.RFC3339),
		})
		if err := os.MkdirAll(filepath.Join(pluginRoot, spec.id, "1.0.0"), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	state, err := json.Marshal(map[string]any{"version": 1, "installs": installs})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(pluginRoot, "state.json"), state, 0o600); err != nil {
		t.Fatal(err)
	}
	plugins, err := plugin.New(plugin.Options{RootDir: pluginRoot, APIBaseURL: "http://127.0.0.1:1"})
	if err != nil {
		t.Fatal(err)
	}
	router := NewRouter(Deps{
		AccountSvc: account.NewService(account.Options{Accounts: repos.Accounts, AuthStates: repos.AuthStates}),
		Files:      files,
		Playback:   playback.NewService(driverexec.New(drivers, nil), dirCache),
		Plugins:    plugins,
		Uploads:    new(upload.Manager),
	})
	call := func(token, endpoint string, body any) *httptest.ResponseRecorder {
		t.Helper()
		payload, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		request := httptest.NewRequest(http.MethodPost, "/api/open/v1"+endpoint, bytes.NewReader(payload))
		request.Header.Set("Authorization", "Bearer "+token)
		request.Header.Set("Content-Type", "application/json")
		response := httptest.NewRecorder()
		router.ServeHTTP(response, request)
		return response
	}
	expectOK := func(t *testing.T, response *httptest.ResponseRecorder, dst any) {
		t.Helper()
		var envelope struct {
			Success bool   `json:"success"`
			Message string `json:"message"`
			Data    any    `json:"data"`
		}
		envelope.Data = dst
		if response.Code != http.StatusOK || json.Unmarshal(response.Body.Bytes(), &envelope) != nil || !envelope.Success {
			t.Fatalf("响应异常：%d %s", response.Code, response.Body.String())
		}
	}
	expectError := func(t *testing.T, response *httptest.ResponseRecorder, status int, errorType string) string {
		t.Helper()
		var envelope struct {
			Success   bool   `json:"success"`
			ErrorType string `json:"error_type"`
			Message   string `json:"message"`
		}
		if err := json.Unmarshal(response.Body.Bytes(), &envelope); err != nil {
			t.Fatalf("错误响应解析失败：%d %s", response.Code, response.Body.String())
		}
		if response.Code != status || envelope.Success || envelope.ErrorType != errorType {
			t.Fatalf("错误响应 = %d %+v，期望 %d/%s", response.Code, envelope, status, errorType)
		}
		return envelope.Message
	}
	listNames := func(t *testing.T, parent string) []string {
		t.Helper()
		items, err := files.List(ctx, accountID, parent, false)
		if err != nil {
			t.Fatal(err)
		}
		names := make([]string, 0, len(items))
		for _, item := range items {
			names = append(names, item.Name)
		}
		return names
	}
	hasName := func(names []string, name string) bool {
		for _, got := range names {
			if got == name {
				return true
			}
		}
		return false
	}

	// 先填充 inbox 的目录缓存，后面写入后必须立刻失效。
	_ = listNames(t, inbox)
	var created struct {
		File struct {
			ID    string `json:"id"`
			Name  string `json:"name"`
			IsDir bool   `json:"is_dir"`
		} `json:"file"`
	}
	response := call(writeToken, "/files/create-folder", map[string]any{
		"account_id": accountID, "parent_id": inbox, "name": "整理后",
	})
	expectOK(t, response, &created)
	if !created.File.IsDir || created.File.Name != "整理后" {
		t.Fatalf("创建文件夹返回 = %+v", created.File)
	}
	if stat, err := os.Stat(created.File.ID); err != nil || !stat.IsDir() {
		t.Fatalf("创建文件夹未落盘：%v", err)
	}
	if !hasName(listNames(t, inbox), "整理后") {
		t.Fatal("创建文件夹后目录缓存未刷新")
	}

	response = call(writeToken, "/files/rename", map[string]any{
		"account_id": accountID, "file_id": oldFile, "parent_id": inbox, "new_name": "新名.mkv",
	})
	var renamed struct {
		FileID   string `json:"file_id"`
		NewName  string `json:"new_name"`
		ParentID string `json:"parent_id"`
	}
	expectOK(t, response, &renamed)
	renamedFile := filepath.Join(inbox, "新名.mkv")
	if renamed.FileID != oldFile || renamed.NewName != "新名.mkv" || renamed.ParentID != inbox {
		t.Fatalf("重命名返回 = %+v", renamed)
	}
	if _, err := os.Stat(oldFile); !os.IsNotExist(err) {
		t.Fatalf("重命名后旧文件仍存在：%v", err)
	}
	if _, err := os.Stat(renamedFile); err != nil {
		t.Fatal(err)
	}
	if names := listNames(t, inbox); hasName(names, "旧名.mkv") || !hasName(names, "新名.mkv") {
		t.Fatalf("重命名后目录缓存未刷新：%v", names)
	}

	_ = listNames(t, dest)
	response = call(writeToken, "/files/copy", map[string]any{
		"account_id": accountID, "file_ids": []string{renamedFile}, "target_parent_id": dest,
	})
	var copied struct {
		FileIDs        []string `json:"file_ids"`
		TargetParentID string   `json:"target_parent_id"`
	}
	expectOK(t, response, &copied)
	copiedFile := filepath.Join(dest, "新名.mkv")
	if len(copied.FileIDs) != 1 || copied.FileIDs[0] != renamedFile || copied.TargetParentID != dest {
		t.Fatalf("复制返回 = %+v", copied)
	}
	for _, path := range []string{renamedFile, copiedFile} {
		if _, err := os.Stat(path); err != nil {
			t.Fatalf("复制后文件缺失 %s：%v", path, err)
		}
	}
	if !hasName(listNames(t, dest), "新名.mkv") {
		t.Fatal("复制后目标目录缓存未刷新")
	}

	_ = listNames(t, dest)
	_ = listNames(t, dest2)
	response = call(writeToken, "/files/move", map[string]any{
		"account_id": accountID, "file_ids": []string{copiedFile},
		"source_parent_id": dest, "target_parent_id": dest2,
	})
	var moved struct {
		FileIDs        []string `json:"file_ids"`
		SourceParentID string   `json:"source_parent_id"`
		TargetParentID string   `json:"target_parent_id"`
	}
	expectOK(t, response, &moved)
	movedFile := filepath.Join(dest2, "新名.mkv")
	if moved.SourceParentID != dest || moved.TargetParentID != dest2 {
		t.Fatalf("移动返回 = %+v", moved)
	}
	if _, err := os.Stat(copiedFile); !os.IsNotExist(err) {
		t.Fatalf("移动后源文件仍存在：%v", err)
	}
	if _, err := os.Stat(movedFile); err != nil {
		t.Fatal(err)
	}
	if hasName(listNames(t, dest), "新名.mkv") || !hasName(listNames(t, dest2), "新名.mkv") {
		t.Fatal("移动后目录缓存未同时刷新源和目标")
	}

	response = call(writeToken, "/files/copy", map[string]any{
		"account_id": accountID, "file_ids": []string{batchA, batchB}, "target_parent_id": dest,
	})
	var batchCopied struct {
		FileIDs []string `json:"file_ids"`
	}
	expectOK(t, response, &batchCopied)
	if len(batchCopied.FileIDs) != 2 {
		t.Fatalf("批量复制返回 = %+v", batchCopied)
	}
	for _, name := range []string{"批量一.txt", "批量二.txt"} {
		if _, err := os.Stat(filepath.Join(dest, name)); err != nil {
			t.Fatalf("批量复制后文件缺失 %s：%v", name, err)
		}
	}

	response = call(deleteToken, "/files/delete", map[string]any{
		"account_id": accountID,
		"file_ids":   []string{filepath.Join(dest, "批量一.txt"), filepath.Join(dest, "批量二.txt")},
		"parent_id":  dest,
	})
	var deleted struct {
		FileIDs  []string `json:"file_ids"`
		ParentID string   `json:"parent_id"`
	}
	expectOK(t, response, &deleted)
	if len(deleted.FileIDs) != 2 || deleted.ParentID != dest {
		t.Fatalf("批量删除返回 = %+v", deleted)
	}
	for _, name := range []string{"批量一.txt", "批量二.txt"} {
		if _, err := os.Stat(filepath.Join(dest, name)); !os.IsNotExist(err) {
			t.Fatalf("批量删除后文件仍存在 %s：%v", name, err)
		}
	}
	if names := listNames(t, dest); hasName(names, "批量一.txt") || hasName(names, "批量二.txt") {
		t.Fatalf("批量删除后目录缓存未刷新：%v", names)
	}

	response = call(deleteToken, "/files/delete", map[string]any{
		"account_id": accountID, "file_ids": []string{movedFile}, "parent_id": dest2,
	})
	expectOK(t, response, nil)
	if _, err := os.Stat(movedFile); !os.IsNotExist(err) {
		t.Fatalf("删除后文件仍存在：%v", err)
	}

	t.Run("参数校验与批量上限", func(t *testing.T) {
		response := call(writeToken, "/files/create-folder", map[string]any{
			"account_id": accountID, "parent_id": inbox, "name": "bad/name",
		})
		expectError(t, response, http.StatusBadRequest, string(domain.CodeValidation))

		response = call(writeToken, "/files/copy", map[string]any{
			"account_id": accountID, "file_ids": []string{batchA}, "source_parent_id": inbox, "target_parent_id": dest,
		})
		if msg := expectError(t, response, http.StatusBadRequest, string(domain.CodeValidation)); !strings.Contains(msg, "source_parent_id") {
			t.Fatalf("复制不应接受移动专用参数：%s", msg)
		}

		tooMany := make([]string, 101)
		for i := range tooMany {
			tooMany[i] = fmt.Sprintf("file-%d", i)
		}
		response = call(writeToken, "/files/move", map[string]any{
			"account_id": accountID, "file_ids": tooMany, "source_parent_id": inbox, "target_parent_id": dest,
		})
		expectError(t, response, http.StatusBadRequest, string(domain.CodeValidation))

		response = call(writeToken, "/files/copy", map[string]any{
			"account_id": accountID, "file_ids": []string{batchA, batchA}, "target_parent_id": dest,
		})
		expectError(t, response, http.StatusBadRequest, string(domain.CodeValidation))

		response = call(writeToken, "/files/create-folder", map[string]any{
			"account_id": 0, "parent_id": inbox, "name": "x",
		})
		expectError(t, response, http.StatusBadRequest, string(domain.CodeValidation))
	})

	t.Run("同名冲突不覆盖", func(t *testing.T) {
		source := filepath.Join(inbox, "同名.txt")
		target := filepath.Join(dest, "同名.txt")
		if err := os.WriteFile(source, []byte("源文件"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(target, []byte("已有文件"), 0o600); err != nil {
			t.Fatal(err)
		}
		response := call(writeToken, "/files/copy", map[string]any{
			"account_id": accountID, "file_ids": []string{source}, "target_parent_id": dest,
		})
		expectError(t, response, http.StatusBadRequest, string(domain.CodeValidation))
		if data, err := os.ReadFile(target); err != nil || string(data) != "已有文件" {
			t.Fatalf("同名冲突不应覆盖目标：%q，%v", data, err)
		}
		if data, err := os.ReadFile(source); err != nil || string(data) != "源文件" {
			t.Fatalf("同名冲突不应移动或删除源文件：%q，%v", data, err)
		}
	})

	t.Run("权限与根目录保护", func(t *testing.T) {
		response := call(readToken, "/files/create-folder", map[string]any{
			"account_id": accountID, "parent_id": inbox, "name": "无权限",
		})
		if msg := expectError(t, response, http.StatusForbidden, string(domain.CodePermissionDenied)); !strings.Contains(msg, "files.write") {
			t.Fatalf("缺少权限文案 = %q", msg)
		}
		response = call(writeToken, "/files/delete", map[string]any{
			"account_id": accountID, "file_ids": []string{renamedFile}, "parent_id": inbox,
		})
		if msg := expectError(t, response, http.StatusForbidden, string(domain.CodePermissionDenied)); !strings.Contains(msg, "files.delete") {
			t.Fatalf("缺少删除权限文案 = %q", msg)
		}
		response = call(deleteToken, "/files/rename", map[string]any{
			"account_id": accountID, "file_id": renamedFile, "parent_id": inbox, "new_name": "x",
		})
		expectError(t, response, http.StatusForbidden, string(domain.CodePermissionDenied))

		response = call(deleteToken, "/files/delete", map[string]any{
			"account_id": accountID, "file_ids": []string{"/"}, "parent_id": "",
		})
		if msg := expectError(t, response, http.StatusBadRequest, string(domain.CodeValidation)); !strings.Contains(msg, "根目录") {
			t.Fatalf("根目录保护文案 = %q", msg)
		}
		response = call(writeToken, "/files/copy", map[string]any{
			"account_id": accountID, "file_ids": []string{"/"}, "target_parent_id": dest,
		})
		expectError(t, response, http.StatusBadRequest, string(domain.CodeValidation))
	})
	t.Run("批量操作部分成功后重新列目录", func(t *testing.T) {
		for _, op := range []string{"move", "copy"} {
			src, target := filepath.Join(root, op+"-src"), filepath.Join(root, op+"-target")
			for _, dir := range []string{src, target} {
				if err := os.Mkdir(dir, 0700); err != nil {
					t.Fatal(err)
				}
			}
			a, b := filepath.Join(src, "a"), filepath.Join(src, "b")
			for _, name := range []string{a, b, filepath.Join(target, "b")} {
				if err := os.WriteFile(name, []byte("test"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			_ = listNames(t, src)
			_ = listNames(t, target)
			payload := map[string]any{"account_id": accountID, "file_ids": []string{a, b}, "target_parent_id": target}
			if op == "move" {
				payload["source_parent_id"] = src
			}
			expectError(t, call(writeToken, "/files/"+op, payload), 400, string(domain.CodeValidation))
			if _, err := os.Stat(filepath.Join(target, "a")); err != nil {
				t.Fatal(err)
			}
			if !hasName(listNames(t, target), "a") || hasName(listNames(t, src), "a") != (op == "copy") {
				t.Errorf("%s 部分成功后仍返回旧目录", op)
			}
		}
	})

}
