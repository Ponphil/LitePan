package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	_ "litepan/drivers/LocalFs"
	"litepan/internal/account"
	"litepan/internal/apikey"
	"litepan/internal/automation"
	"litepan/internal/cache"
	"litepan/internal/core/driverexec"
	"litepan/internal/domain"
	"litepan/internal/driver"
	"litepan/internal/file"
	"litepan/internal/store"
	"litepan/internal/upload"
)

func TestOpenDriveReadAPI(t *testing.T) {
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
	folderID := filepath.Join(root, "测试 + 目录")
	fileID := filepath.Join(folderID, "电影.mkv")
	if err := os.Mkdir(folderID, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(fileID, []byte("video"), 0o600); err != nil {
		t.Fatal(err)
	}
	a := &domain.Account{
		Name: "测试存储", DriverType: "localfs", IsActive: true,
		Config: fmt.Sprintf(`{"root_path":%q,"cache_ttl":"30"}`, root),
	}
	a.ID, err = repos.Accounts.Create(ctx, a)
	if err != nil {
		t.Fatal(err)
	}
	keys := apikey.New(apikey.Options{Repo: repos.ApiKeys})
	createKey := func(name, typ, status string) apikey.KeyView {
		t.Helper()
		k, err := keys.Create(ctx, apikey.CreateInput{Name: name, KeyType: typ, Status: status})
		if err != nil {
			t.Fatal(err)
		}
		return k
	}
	readonly := createKey("查询", domain.ApiKeyTypeReadonly, domain.ApiKeyStatusActive)
	task := createKey("任务", domain.ApiKeyTypeTask, domain.ApiKeyStatusActive)
	disabled := createKey("停用", domain.ApiKeyTypeReadonly, domain.ApiKeyStatusDisabled)
	expired := createKey("过期", domain.ApiKeyTypeReadonly, domain.ApiKeyStatusActive)
	old, err := repos.ApiKeys.Get(ctx, expired.ID)
	if err != nil {
		t.Fatal(err)
	}
	old.ExpiresAt = time.Now().Add(-time.Hour)
	if err := repos.ApiKeys.Update(ctx, old); err != nil {
		t.Fatal(err)
	}
	drivers := driver.NewManager(repos.Accounts, repos.AuthStates, repos.Configs, nil)
	t.Cleanup(func() { drivers.Close(ctx) })
	dirCache := cache.NewService(cache.Options{MaxItems: 32})
	t.Cleanup(dirCache.Close)
	router := NewRouter(Deps{
		AccountSvc: account.NewService(account.Options{Accounts: repos.Accounts, AuthStates: repos.AuthStates}),
		Files:      file.NewService(driverexec.New(drivers, nil), dirCache, repos.Accounts, nil, nil, nil),
		ApiKeys:    keys,
		Automation: automation.New(automation.Options{Rules: repos.AutomationRules, ApiKeys: keys}),
		Uploads:    new(upload.Manager),
	})
	call := func(method, endpoint, header, value, body string) *httptest.ResponseRecorder {
		request := httptest.NewRequest(method, endpoint, strings.NewReader(body))
		if header != "" {
			request.Header.Set(header, value)
		}
		response := httptest.NewRecorder()
		router.ServeHTTP(response, request)
		return response
	}
	get := func(endpoint, key string) *httptest.ResponseRecorder {
		return call(http.MethodGet, endpoint, "X-API-Key", key, "")
	}
	const accounts = "/api/open/accounts"
	list := fmt.Sprintf("/api/open/files/list?account_id=%d", a.ID)
	info := fmt.Sprintf("/api/open/files/info?account_id=%d", a.ID)

	t.Run("密钥权限与有效期", func(t *testing.T) {
		for _, tt := range []struct {
			name, endpoint, key string
			status              int
		}{
			{"缺少密钥", accounts, "", 401},
			{"未知密钥", list, apikey.PrefixAPI + "unknown", 401},
			{"只从请求头读取密钥", accounts + "?key=" + readonly.Key, "", 401},
			{"STRM Key", info, apikey.PrefixStrm + "test", 401},
			{"任务密钥", list, task.Key, 403},
			{"禁用密钥", info, disabled.Key, 403},
			{"过期密钥", accounts, expired.Key, 403},
		} {
			t.Run(tt.name, func(t *testing.T) {
				response := get(tt.endpoint, tt.key)
				if response.Code != tt.status || response.Header().Get("Cache-Control") != "no-store" {
					t.Fatalf("响应异常：%d %s", response.Code, response.Body.String())
				}
			})
		}
		const webhook = "/api/open/automation/events"
		for _, tt := range []struct {
			key    string
			status int
		}{{readonly.Key, 403}, {task.Key, 200}} {
			res := call(http.MethodPost, webhook, "Authorization", "Bearer "+tt.key, `{"event":"testing"}`)
			if res.Code != tt.status {
				t.Fatalf("Webhook 响应异常：%d %s", res.Code, res.Body.String())
			}
		}
		if res := call(http.MethodPost, accounts, "X-API-Key", readonly.Key, ""); res.Code != 405 {
			t.Fatalf("只读路由返回 %d，期望 405", res.Code)
		}
	})

	t.Run("从账号列表到目录及文件详情", func(t *testing.T) {
		res := call(http.MethodGet, accounts, "Authorization", "bEaReR "+readonly.Key, "")
		var accountResult []map[string]any
		decodeOpenData(t, res, &accountResult)
		if len(accountResult) != 1 || len(accountResult[0]) != 3 || accountResult[0]["id"] != float64(a.ID) ||
			accountResult[0]["name"] != a.Name || accountResult[0]["driver_type"] != a.DriverType {
			t.Fatalf("账号响应异常：%#v", accountResult)
		}
		var dirs, children struct {
			ParentID string    `json:"parent_id"`
			Items    []fileDTO `json:"items"`
		}
		decodeOpenData(t, get(list, readonly.Key), &dirs)
		if dirs.ParentID != "" || len(dirs.Items) != 1 || !dirs.Items[0].IsDir || dirs.Items[0].ID != folderID {
			t.Fatalf("根目录响应异常：%+v", dirs)
		}
		decodeOpenData(t, get(list+"&parent_id="+url.QueryEscape(dirs.Items[0].ID), readonly.Key), &children)
		if children.ParentID != folderID || len(children.Items) != 1 || children.Items[0].ID != fileID {
			t.Fatalf("子目录响应异常：%+v", children)
		}
		var detail fileDTO
		decodeOpenData(t, get(info+"&file_id="+url.QueryEscape(children.Items[0].ID), readonly.Key), &detail)
		if detail.ID != fileID || detail.Name != "电影.mkv" || detail.IsDir || detail.Size != 5 || detail.ModTime == "" {
			t.Fatalf("文件详情异常：%+v", detail)
		}
		decodeOpenData(t, get(info+"&file_id="+url.QueryEscape(folderID), readonly.Key), &detail)
		if detail.ID != folderID || !detail.IsDir {
			t.Fatalf("目录详情异常：%+v", detail)
		}
	})

	t.Run("参数校验与上游错误", func(t *testing.T) {
		for _, tt := range []struct {
			endpoint string
			status   int
		}{
			{"/api/open/files/list", 400},
			{"/api/open/files/list?account_id=-1", 400},
			{"/api/open/files/list?account_id=999999", 404},
			{info, 400},
			{info + "&file_id=" + url.QueryEscape(filepath.Join(root, "不存在.mkv")), 404},
		} {
			res := get(tt.endpoint, readonly.Key)
			if res.Code != tt.status || strings.Contains(res.Body.String(), root) {
				t.Fatalf("响应异常：%d %s", res.Code, res.Body.String())
			}
		}
	})

	t.Run("停用账号及撤销密钥即时生效", func(t *testing.T) {
		if _, ok := dirCache.Get(cache.DirKey(a.ID, "")); !ok {
			t.Fatal("缺少停用前的目录缓存")
		}
		a.IsActive = false
		if err := repos.Accounts.Update(ctx, a); err != nil {
			t.Fatal(err)
		}
		for _, endpoint := range []string{list, info + "&file_id=" + url.QueryEscape(fileID)} {
			if res := get(endpoint, readonly.Key); res.Code != 403 {
				t.Fatalf("停用账号仍可读取：%d %s", res.Code, res.Body.String())
			}
		}
		var active []openAccountDTO
		decodeOpenData(t, get(accounts, readonly.Key), &active)
		if active == nil || len(active) != 0 {
			t.Fatalf("停用账号仍在列表中：%+v", active)
		}
		if err := keys.Delete(ctx, readonly.ID); err != nil {
			t.Fatal(err)
		}
		if res := get(accounts, readonly.Key); res.Code != 401 {
			t.Fatalf("删除密钥后仍可读取：%d %s", res.Code, res.Body.String())
		}
	})
}

func decodeOpenData(t *testing.T, res *httptest.ResponseRecorder, dst any) {
	t.Helper()
	result := struct {
		Success bool `json:"success"`
		Data    any  `json:"data"`
	}{Data: dst}
	if res.Code != http.StatusOK || json.Unmarshal(res.Body.Bytes(), &result) != nil || !result.Success {
		t.Fatalf("响应异常：%d %s", res.Code, res.Body.String())
	}
}
