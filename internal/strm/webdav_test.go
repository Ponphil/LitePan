package strm

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"golang.org/x/net/webdav"

	wd "litepan/drivers/WebDAV"
	"litepan/internal/cache"
	"litepan/internal/core/driverexec"
	"litepan/internal/domain"
	"litepan/internal/file"
)

func TestWebDAVScanPreservesPathIDs(t *testing.T) {
	ctx := t.Context()
	fs := webdav.NewMemFS()
	paths := map[string]string{"/C 陈": "甲.mkv", "/C 陈 ": "乙.mkv", "/ W 我｜的世界·电影 ": "丙.mkv", "/正常": "丁.mkv", "/失效 ": ""}
	for dir, name := range paths {
		if err := fs.Mkdir(ctx, dir, 0755); err != nil {
			t.Fatal(err)
		}
		if name == "" {
			continue
		}
		f, err := fs.OpenFile(ctx, dir+"/"+name, os.O_CREATE|os.O_WRONLY, 0644)
		if err != nil {
			t.Fatal(err)
		}
		if err := f.Close(); err != nil {
			t.Fatal(err)
		}
	}
	var missing atomic.Int32
	upstream := &webdav.Handler{FileSystem: fs, LockSystem: webdav.NewMemLS()}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/失效 /" {
			missing.Add(1)
			http.NotFound(w, r)
			return
		}
		upstream.ServeHTTP(w, r)
	}))
	defer srv.Close()
	drv := wd.New()
	*drv.GetAddition().(*wd.Addition) = wd.Addition{Address: srv.URL, Username: "mock", Password: "mock"}
	if err := drv.Init(ctx); err != nil {
		t.Fatal(err)
	}
	defer drv.Drop(ctx)
	c := cache.NewService(cache.Options{})
	defer c.Close()
	files := file.NewService(driverexec.New(metadataTestProvider{drv}, nil), c, nil, nil, nil, nil)
	deps := ScanDeps{Files: files, StrmDir: t.TempDir(), Token: "mock"}
	task := &domain.StrmTask{ID: 1, AccountID: 1, ParentID: "0", Path: "/", Recursive: true, ScanMode: domain.StrmScanModeIncrementalUpdate, Extensions: "mkv", OutputFolder: "任务"}
	result, err := ScanTask(ctx, task, deps, domain.StrmRunModeFull)
	if err != nil || result.GeneratedCount != 4 || missing.Load() != 2 || len(result.Failures) != 1 || result.Failures[0].Path != "失效 " {
		t.Fatalf("扫描结果 %+v，404 次数 %d，错误 %v", result, missing.Load(), err)
	}
	for dir, name := range paths {
		if name == "" {
			continue
		}
		path := filepath.Join(deps.StrmDir, "任务", strings.TrimSpace(dir[1:]), MediaStem(name)+".strm")
		data, err := os.ReadFile(path)
		if err != nil || !strings.Contains(string(data), "/"+EncodeFileKey(dir+"/"+name)+"/") {
			t.Fatalf("%q 没有指向原始文件：%s %v", path, data, err)
		}
	}
	// 仅有一个对应目录时按原路径回传，重名目录不猜测上传目标。
	for _, dir := range []string{"C 陈", "W 我｜的世界·电影"} {
		if err := os.WriteFile(filepath.Join(deps.StrmDir, "任务", dir, "poster.nfo"), []byte("mock"), 0644); err != nil {
			t.Fatal(err)
		}
	}
	task.SyncMetadata = true
	deps.Settings = ScanSettings{MetadataSyncMode: MetadataSyncBidirectional, MetadataExtensions: "nfo"}
	result, err = ScanTask(ctx, task, deps, domain.StrmRunModeFull)
	if err != nil || len(result.Failures) != 2 {
		t.Fatalf("元数据回传：%+v，错误 %v", result.Failures, err)
	}
	if _, err := fs.Stat(ctx, "/ W 我｜的世界·电影 /poster.nfo"); err != nil {
		t.Fatal(err)
	}
	for _, dir := range []string{"/C 陈", "/C 陈 "} {
		if _, err := fs.Stat(ctx, dir+"/poster.nfo"); !os.IsNotExist(err) {
			t.Fatalf("不应向 %q 回传元数据：%v", dir, err)
		}
	}

	task.ParentID, task.Path, task.OutputFolder = "/C 陈 ", "/C 陈 ", "单独扫描"
	if _, err := ScanTask(ctx, task, deps, domain.StrmRunModeFull); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(deps.StrmDir, task.OutputFolder, "乙.strm")); err != nil {
		t.Fatal(err)
	}
}
