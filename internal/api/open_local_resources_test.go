package api

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"litepan/internal/localresources"
	"litepan/internal/plugin"
	"litepan/internal/upload"
)

func TestOpenLocalResourceGrantPreservesSpaces(t *testing.T) {
	root, strm := t.TempDir(), t.TempDir()
	keep := filepath.Join(strm, "电影")
	selected := keep + " "
	for _, dir := range []string{filepath.Join(root, "cleanup", "1.0.0"), keep, selected} {
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	state := fmt.Sprintf(`{"installs":[{"manifest":{"id":"cleanup","version":"1.0.0","api_version":%d,"executables":{%q:"bin/cleanup"},"permissions":["local-resources.delete"]},"enabled":true,"token":"lpp_cleanup_test"}]}`, plugin.APIVersion, plugin.CurrentPlatformKey())
	if err := os.WriteFile(filepath.Join(root, "state.json"), []byte(state), 0600); err != nil {
		t.Fatal(err)
	}
	plugins, err := plugin.New(plugin.Options{RootDir: root})
	if err != nil {
		t.Fatal(err)
	}
	service := localresources.New(localresources.Options{StrmDir: strm})
	router := NewRouter(Deps{Plugins: plugins, LocalResources: service, Uploads: new(upload.Manager)})
	post := func(path, body string, dst any) {
		t.Helper()
		req := httptest.NewRequest(http.MethodPost, "/api/open/v1/local-resources/grants"+path, strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer lpp_cleanup_test")
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		decodeOpenData(t, rec, dst)
	}

	info, err := os.Stat(selected)
	if err != nil {
		t.Fatal(err)
	}
	if other, err := os.Stat(keep); err == nil && os.SameFile(info, other) {
		t.Skip("当前文件系统无法区分尾部空格")
	}
	// 空目录的指纹只包含根节点。
	fingerprint := sha256.Sum256([]byte(fmt.Sprintf("\x00%d:%d:%d\n", info.Mode().Type(), info.Size(), info.ModTime().UnixNano())))
	var grant localresources.Grant
	post("", fmt.Sprintf(`{"root":"strm","path":"电影 ","shape":"tree","dir_count":1,"fingerprint":"%x"}`, fingerprint), &grant)
	var result localresources.DeleteResult
	post("/"+grant.GrantID+"/commit", "", &result)
	if _, err := os.Stat(selected); !result.Deleted || !os.IsNotExist(err) {
		t.Fatalf("带空格的目录未删除：%v", err)
	}
	if _, err := os.Stat(keep); err != nil {
		t.Fatalf("不带空格的目录应保留：%v", err)
	}
}

type maintenanceTestDatabase struct {
	cleanupCount int64
	cleanupKey   string
	reclaimable  int64
	vacuumCalls  int
}

func (d *maintenanceTestDatabase) ScanGarbage(context.Context) ([]localresources.DatabaseGarbage, error) {
	return nil, nil
}

func (d *maintenanceTestDatabase) CleanupGarbage(_ context.Context, key string) (int64, error) {
	d.cleanupKey = key
	return d.cleanupCount, nil
}

func (d *maintenanceTestDatabase) ReclaimableBytes(context.Context) (int64, error) {
	return d.reclaimable, nil
}

func (d *maintenanceTestDatabase) Vacuum(context.Context) error {
	d.vacuumCalls++
	return nil
}

func TestOpenDatabaseMaintenanceUsesLocalResourcesService(t *testing.T) {
	db := &maintenanceTestDatabase{cleanupCount: 3, reclaimable: 7}
	service := localresources.New(localresources.Options{Database: db})
	h := &Handler{localResources: service}

	for _, tc := range []struct {
		name, body string
		check      func(t *testing.T, result localresources.DatabaseMaintenanceResult)
	}{
		{
			name: "prune",
			body: `{"action":"prune","key":" orphan:auth_states "}`,
			check: func(t *testing.T, result localresources.DatabaseMaintenanceResult) {
				if result.Action != "prune" || !result.Cleaned || result.Affected != 3 || db.cleanupKey != "orphan:auth_states" {
					t.Fatalf("prune result=%+v key=%q", result, db.cleanupKey)
				}
			},
		},
		{
			name: "vacuum",
			body: `{"action":"vacuum"}`,
			check: func(t *testing.T, result localresources.DatabaseMaintenanceResult) {
				if result.Action != "vacuum" || !result.Cleaned || result.FreedBytes != 7 || db.vacuumCalls != 1 {
					t.Fatalf("vacuum result=%+v calls=%d", result, db.vacuumCalls)
				}
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			req := httptest.NewRequest(http.MethodPost, "/api/open/v1/databases/maintenance", strings.NewReader(tc.body))
			req.Header.Set("Content-Type", "application/json")
			h.openDatabaseMaintenance(rec, req)
			if rec.Code != http.StatusOK {
				t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
			}
			var body struct {
				Success bool                                     `json:"success"`
				Data    localresources.DatabaseMaintenanceResult `json:"data"`
			}
			if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
				t.Fatal(err)
			}
			if !body.Success {
				t.Fatalf("response=%s", rec.Body.String())
			}
			tc.check(t, body.Data)
		})
	}
}
