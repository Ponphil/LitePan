package localresources

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type fakeDatabase struct {
	garbage      []DatabaseGarbage
	reclaimable  int64
	cleanupCount int64
	cleanupKey   string
	vacuumCalls  int
	onVacuum     func() error
}

func (f *fakeDatabase) ScanGarbage(context.Context) ([]DatabaseGarbage, error) {
	return f.garbage, nil
}

func (f *fakeDatabase) CleanupGarbage(_ context.Context, key string) (int64, error) {
	f.cleanupKey = key
	return f.cleanupCount, nil
}

func (f *fakeDatabase) ReclaimableBytes(context.Context) (int64, error) {
	return f.reclaimable, nil
}

func (f *fakeDatabase) Vacuum(context.Context) error {
	f.vacuumCalls++
	if f.onVacuum != nil {
		return f.onVacuum()
	}
	return nil
}

func testService(t *testing.T) (*Service, string) {
	t.Helper()
	root := t.TempDir()
	dataDir := filepath.Join(root, "data")
	if err := os.MkdirAll(filepath.Join(dataDir, "log"), 0o700); err != nil {
		t.Fatal(err)
	}
	return New(Options{DataDir: dataDir, StrmDir: filepath.Join(root, "strm")}), dataDir
}

func grantFor(t *testing.T, service *Service, path string) GrantRequest {
	t.Helper()
	info, err := os.Lstat(path)
	if err != nil {
		t.Fatal(err)
	}
	return GrantRequest{Root: "data", Path: "log/old.log", SizeBytes: info.Size(), ModifiedUnixNano: info.ModTime().UnixNano()}
}

func TestGrantCommitDeletesOnlyExpectedFile(t *testing.T) {
	service, dataDir := testService(t)
	path := filepath.Join(dataDir, "log", "old.log")
	if err := os.WriteFile(path, []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}
	request := grantFor(t, service, path)
	grant, err := service.Grant(context.Background(), "plugin:cleanup", request)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service.Commit(context.Background(), "plugin:other", grant.GrantID); err == nil || !strings.Contains(err.Error(), "不属于") {
		t.Fatalf("错误调用者应被拒绝：%v", err)
	}
	result, err := service.Commit(context.Background(), "plugin:cleanup", grant.GrantID)
	if err != nil || !result.Deleted || result.FreedBytes != 3 {
		t.Fatalf("commit = %+v, %v", result, err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("目标应已删除：%v", err)
	}
	if _, err := service.Commit(context.Background(), "plugin:cleanup", grant.GrantID); err == nil {
		t.Fatal("grant 只能使用一次")
	}
}

func TestGrantRejectsChangedOrActiveOrOutsidePath(t *testing.T) {
	service, dataDir := testService(t)
	path := filepath.Join(dataDir, "log", "old.log")
	if err := os.WriteFile(path, []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}
	request := grantFor(t, service, path)
	if request.ModifiedUnixNano != 0 {
		request.ModifiedUnixNano++
	}
	if _, err := service.Grant(context.Background(), "owner", request); err == nil {
		t.Fatal("mtime 指纹不符应拒绝")
	}
	request = grantFor(t, service, path)
	request.SizeBytes++
	if _, err := service.Grant(context.Background(), "owner", request); err == nil {
		t.Fatal("大小指纹不符应拒绝")
	}
	request = grantFor(t, service, path)
	request.Path = "../outside"
	if _, err := service.Grant(context.Background(), "owner", request); err == nil {
		t.Fatal("越出 root 应拒绝")
	}
	request = grantFor(t, service, path)
	service.opts.UploadActivePaths = func() []string { return []string{path} }
	if _, err := service.Grant(context.Background(), "owner", request); err == nil || !strings.Contains(err.Error(), "占用") {
		t.Fatalf("被占用目标应拒绝：%v", err)
	}
	if active, err := service.isActive(context.Background(), path); err != nil || !active {
		t.Fatalf("active path 应能被识别：%v %v", active, err)
	}
	if _, err := service.Grant(context.Background(), "owner", GrantRequest{Root: "data", Path: "log/missing.log", SizeBytes: 1, ModifiedUnixNano: 1}); err == nil {
		t.Fatal("不存在的目标应拒绝")
	}
}

func TestGrantRejectsSymlink(t *testing.T) {
	service, dataDir := testService(t)
	target := filepath.Join(dataDir, "outside.log")
	link := filepath.Join(dataDir, "log", "link.log")
	if err := os.WriteFile(target, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, link); err != nil {
		t.Skip("symlink unavailable")
	}
	info, err := os.Stat(target)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service.Grant(context.Background(), "owner", GrantRequest{Root: "data", Path: "log/link.log", SizeBytes: info.Size(), ModifiedUnixNano: info.ModTime().UnixNano()}); err == nil || !strings.Contains(err.Error(), "符号链接") {
		t.Fatalf("符号链接应拒绝：%v", err)
	}
}

func TestGrantExpires(t *testing.T) {
	service, dataDir := testService(t)
	path := filepath.Join(dataDir, "log", "old.log")
	if err := os.WriteFile(path, []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}
	grant, err := service.Grant(context.Background(), "owner", grantFor(t, service, path))
	if err != nil {
		t.Fatal(err)
	}
	service.mu.Lock()
	record := service.grants[grant.GrantID]
	record.expiresAt = time.Now().Add(-time.Second)
	service.grants[grant.GrantID] = record
	service.mu.Unlock()
	if _, err := service.Commit(context.Background(), "owner", grant.GrantID); err == nil || !strings.Contains(err.Error(), "过期") {
		t.Fatalf("过期 grant 应拒绝：%v", err)
	}
}

func TestGrantPrunesExpiredEntriesOnIssue(t *testing.T) {
	service, dataDir := testService(t)
	path := filepath.Join(dataDir, "log", "old.log")
	if err := os.WriteFile(path, []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}
	req := grantFor(t, service, path)
	expired, err := service.Grant(context.Background(), "owner", req)
	if err != nil {
		t.Fatal(err)
	}
	active, err := service.Grant(context.Background(), "owner", req)
	if err != nil {
		t.Fatal(err)
	}
	service.mu.Lock()
	record := service.grants[expired.GrantID]
	record.expiresAt = time.Now().UTC().Add(-time.Second)
	service.grants[expired.GrantID] = record
	service.mu.Unlock()

	fresh, err := service.Grant(context.Background(), "owner", req)
	if err != nil {
		t.Fatal(err)
	}
	service.mu.Lock()
	_, expiredStillPresent := service.grants[expired.GrantID]
	_, activeStillPresent := service.grants[active.GrantID]
	_, freshStillPresent := service.grants[fresh.GrantID]
	service.mu.Unlock()
	if expiredStillPresent || !activeStillPresent || !freshStillPresent {
		t.Fatalf("签发时应只回收过期授权：expired=%v active=%v fresh=%v", expiredStillPresent, activeStillPresent, freshStillPresent)
	}
	if _, err := service.Commit(context.Background(), "owner", expired.GrantID); err == nil {
		t.Fatal("已回收的过期授权不应再提交成功")
	}
	if res, err := service.Commit(context.Background(), "owner", active.GrantID); err != nil || !res.Deleted {
		t.Fatalf("未过期的旧授权应仍可正常提交：%+v, %v", res, err)
	}
	if _, err := service.Commit(context.Background(), "owner", active.GrantID); err == nil {
		t.Fatal("已提交的授权不应重放")
	}
}

func TestGrantTreeDeletesChangedCheck(t *testing.T) {
	service, dataDir := testService(t)
	dir := filepath.Join(dataDir, "upload_tasks", "orphan-dir")
	if err := os.MkdirAll(filepath.Join(dir, "nested"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "nested", "a.tmp"), []byte("abc"), 0o600); err != nil {
		t.Fatal(err)
	}
	stats, err := treeStatsFor(dir)
	if err != nil {
		t.Fatal(err)
	}
	request := GrantRequest{Root: "data", Path: "upload_tasks/orphan-dir", Shape: "tree", SizeBytes: stats.bytes, FileCount: stats.files, DirCount: stats.dirs, Fingerprint: stats.fingerprint}
	bad := request
	bad.Fingerprint = "changed"
	if _, err := service.Grant(context.Background(), "owner", bad); err == nil {
		t.Fatal("目录树指纹不符应拒绝")
	}
	request.Path = "upload_tasks/orphan-dir"
	grant, err := service.Grant(context.Background(), "owner", request)
	if err != nil {
		t.Fatal(err)
	}
	result, err := service.Commit(context.Background(), "owner", grant.GrantID)
	if err != nil || !result.Deleted || result.FreedBytes != 3 {
		t.Fatalf("tree commit = %+v, %v", result, err)
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatalf("目录应已删除：%v", err)
	}
}

func TestGrantPreservesStrmDirectorySpaces(t *testing.T) {
	service, _ := testService(t)
	const name = "电影 "
	dir := filepath.Join(service.opts.StrmDir, name)
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	stats, err := treeStatsFor(dir)
	if err != nil {
		t.Fatal(err)
	}
	req := GrantRequest{Root: "strm", Path: name, Shape: "tree", DirCount: stats.dirs, Fingerprint: stats.fingerprint}
	service.opts.StrmFacts = func(context.Context) ([]StrmTaskInfo, []string, error) { return nil, []string{dir}, nil }
	if _, err := service.Grant(t.Context(), "owner", req); err == nil || !strings.Contains(err.Error(), "占用") {
		t.Fatalf("应保护带空格的任务目录：%v", err)
	}
	service.opts.StrmFacts = nil
	grant, err := service.Grant(t.Context(), "owner", req)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service.Commit(t.Context(), "owner", grant.GrantID); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatalf("未删除选中的目录：%v", err)
	}
}

func TestGrantRejectsStrmActiveOverlap(t *testing.T) {
	service, dataDir := testService(t)
	dir := filepath.Join(dataDir, "log")
	path := filepath.Join(dir, "old.log")
	if err := os.WriteFile(path, []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}
	service.opts.StrmFacts = func(context.Context) ([]StrmTaskInfo, []string, error) { return nil, []string{dir}, nil }
	if _, err := service.Grant(context.Background(), "owner", grantFor(t, service, path)); err == nil || !strings.Contains(err.Error(), "占用") {
		t.Fatalf("active STRM 目录下的文件应被占用拒绝：%v", err)
	}
}

func TestSnapshotMakesAllPathsAbsolute(t *testing.T) {
	service := New(Options{
		DataDir:           "data",
		StrmDir:           "strm",
		UploadActivePaths: func() []string { return []string{"data/upload_tasks/a.tmp"} },
		StrmFacts: func(context.Context) ([]StrmTaskInfo, []string, error) {
			return nil, []string{"strm/one"}, nil
		},
		OfflineFacts: func(context.Context) ([]string, []string) {
			return []string{"data/builtin_offline"}, []string{"data/builtin_offline/unused"}
		},
		FuseFacts: func(context.Context) FuseCacheFacts {
			return FuseCacheFacts{RootPath: "data/fuse_read_cache"}
		},
		Database:     &fakeDatabase{garbage: []DatabaseGarbage{}},
		DatabasePath: "data/litepan.db",
		BackupTempFacts: func(context.Context) ([]BackupTempInfo, error) {
			return []BackupTempInfo{{Path: "data/backups/.tmp/a"}}, nil
		},
	})
	got, err := service.Snapshot(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	paths := []string{got.DataDir, got.StrmDir, got.FuseCache.RootPath, got.Database.Path}
	paths = append(paths, got.UploadActivePaths...)
	paths = append(paths, got.StrmActivePaths...)
	paths = append(paths, got.OfflineTempRoots...)
	paths = append(paths, got.OfflineActivePaths...)
	for _, item := range got.BackupTemp {
		paths = append(paths, item.Path)
	}
	for _, path := range paths {
		if !filepath.IsAbs(path) {
			t.Fatalf("快照路径应为绝对路径：%q", path)
		}
	}
}

func TestMaintainDatabasePrune(t *testing.T) {
	db := &fakeDatabase{cleanupCount: 3}
	service := New(Options{Database: db})
	result, err := service.MaintainDatabase(context.Background(), "PRUNE", " orphan:auth_states ")
	if err != nil || result.Action != "prune" || !result.Cleaned || result.Affected != 3 || db.cleanupKey != "orphan:auth_states" {
		t.Fatalf("prune result = %+v, key=%q, err=%v", result, db.cleanupKey, err)
	}

	db.cleanupCount = 0
	result, err = service.MaintainDatabase(context.Background(), "prune", "orphan:missing")
	if err != nil || result.Cleaned || result.Message != "扫描后残留已不存在" {
		t.Fatalf("prune noop result = %+v, err=%v", result, err)
	}
	if _, err := service.MaintainDatabase(context.Background(), "prune", " "); err == nil {
		t.Fatal("缺少 key 应报错")
	}
	if _, err := service.MaintainDatabase(context.Background(), "drop", ""); err == nil {
		t.Fatal("未知 action 应报错")
	}
	if _, err := New(Options{}).MaintainDatabase(context.Background(), "vacuum", ""); err == nil {
		t.Fatal("数据库未接入应报错")
	}
}

func TestMaintainDatabaseVacuum(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "litepan.db")
	if err := os.WriteFile(dbPath, []byte("0123456789"), 0o600); err != nil {
		t.Fatal(err)
	}
	db := &fakeDatabase{
		reclaimable: 100,
		onVacuum: func() error {
			return os.WriteFile(dbPath, []byte("01234"), 0o600)
		},
	}
	service := New(Options{Database: db, DatabasePath: dbPath})
	result, err := service.MaintainDatabase(context.Background(), "vacuum", "")
	if err != nil || result.Action != "vacuum" || !result.Cleaned || result.FreedBytes != 5 || db.vacuumCalls != 1 {
		t.Fatalf("vacuum result = %+v, calls=%d, err=%v", result, db.vacuumCalls, err)
	}

	db.reclaimable = 0
	result, err = service.MaintainDatabase(context.Background(), "vacuum", "")
	if err != nil || result.Cleaned || result.Message != "数据库已经无需整理" || db.vacuumCalls != 1 {
		t.Fatalf("vacuum noop result = %+v, calls=%d, err=%v", result, db.vacuumCalls, err)
	}
}

func TestCleanupScope(t *testing.T) {
	s, _ := testService(t)
	for _, path := range []string{"litepan.db", "secret.key", "backups/one", "plugins/a", "log/../restore/x", "strmscrape/other"} {
		if _, _, err := s.target(t.Context(), "data", path, false); err == nil || !strings.Contains(err.Error(), "允许清理") {
			t.Errorf("未拒绝 %q: %v", path, err)
		}
	}
	if _, _, err := s.target(t.Context(), "strm", "@聚合/movie", true); err == nil || !strings.Contains(err.Error(), "允许清理") {
		t.Fatal(err)
	}
}
