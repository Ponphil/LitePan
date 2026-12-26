package store_test

import (
	"context"
	"database/sql"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"litepan/internal/domain"
	"litepan/internal/store"
)

func TestStrmInitialScanMigrationPreservesExistingHistory(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "upgrade.db")
	db, err := store.Open(ctx, store.Options{Path: path})
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := db.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	raw, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Close()
	// 恢复上一版表结构，在升级前创建任务和账单。
	if _, err := raw.ExecContext(ctx, `ALTER TABLE strm_tasks DROP COLUMN initial_scan_done;
		DELETE FROM schema_migrations WHERE version=26;`); err != nil {
		t.Fatal(err)
	}
	repos := store.New(db)
	accountID, err := repos.Accounts.Create(ctx, &domain.Account{Name: "升级账号", DriverType: "mock", Config: "{}"})
	if err != nil {
		t.Fatal(err)
	}
	oldID, err := repos.StrmTasks.Create(ctx, &domain.StrmTask{Name: "旧任务", AccountID: accountID})
	if err != nil {
		t.Fatal(err)
	}
	runID, err := repos.StrmRuns.Begin(ctx, oldID, domain.StrmRun{Source: domain.StrmRunManual, Mode: domain.StrmRunModeFull})
	if err != nil {
		t.Fatal(err)
	}
	if err := repos.StrmRuns.Append(ctx, runID, []domain.StrmRunEntry{
		{Action: domain.StrmRunCreated, Kind: "strm", Path: "旧文件.strm"},
	}); err != nil {
		t.Fatal(err)
	}
	if err := repos.StrmRuns.Finish(ctx, oldID, domain.StrmRun{ID: runID, Status: "ok"}); err != nil {
		t.Fatal(err)
	}
	if err := db.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	oldTask, err := repos.StrmTasks.Get(ctx, oldID)
	if err != nil || !oldTask.InitialScanDone {
		t.Fatalf("旧任务升级后应继续记账：%+v，%v", oldTask, err)
	}
	page, err := repos.StrmRuns.Entries(ctx, oldID, runID, "", 0)
	if err != nil || len(page.Items) != 1 || page.Items[0].Path != "旧文件.strm" {
		t.Fatalf("升级丢失旧账单：%+v，%v", page, err)
	}

	newID, err := repos.StrmTasks.Create(ctx, &domain.StrmTask{Name: "新任务", AccountID: accountID})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	newTask, err := repos.StrmTasks.Get(ctx, newID)
	if err != nil || newTask.InitialScanDone {
		t.Fatalf("新任务应等待首扫，重复启动不得改标记：%+v，%v", newTask, err)
	}
	if err := repos.StrmTasks.UpdateScan(ctx, newID, domain.StrmScanPatch{InitialScanDone: true, LastScanStatus: "ok"}); err != nil {
		t.Fatal(err)
	}
	if err := repos.StrmTasks.UpdateScan(ctx, newID, domain.StrmScanPatch{LastScanStatus: "failed"}); err != nil {
		t.Fatal(err)
	}
	newTask, err = repos.StrmTasks.Get(ctx, newID)
	if err != nil || !newTask.InitialScanDone || newTask.LastScanStatus != "failed" {
		t.Fatalf("后续失败不应清除首扫标记：%+v，%v", newTask, err)
	}
}

func newTestStore(t *testing.T) *store.Store {
	t.Helper()
	ctx := context.Background()
	db, err := store.Open(ctx, store.Options{Memory: true})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if err := db.Migrate(ctx); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	return store.New(db)
}

func TestAccountCRUD(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)

	id, err := s.Accounts.Create(ctx, &domain.Account{
		Name:       "我的123",
		DriverType: "123_open",
		Config:     `{"client_id":"x"}`,
		IsActive:   true,
		SortOrder:  1,
	})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if id == 0 {
		t.Fatal("expected non-zero id")
	}

	got, err := s.Accounts.Get(ctx, id)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if got.Name != "我的123" || got.DriverType != "123_open" || !got.IsActive {
		t.Fatalf("unexpected account: %+v", got)
	}
	if got.CreatedAt.IsZero() {
		t.Fatal("created_at should be populated")
	}

	got.Name = "改名123"
	got.IsActive = false
	if err := s.Accounts.Update(ctx, got); err != nil {
		t.Fatalf("update: %v", err)
	}
	got2, _ := s.Accounts.Get(ctx, id)
	if got2.Name != "改名123" || got2.IsActive {
		t.Fatalf("update not applied: %+v", got2)
	}

	list, err := s.Accounts.List(ctx)
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(list) != 1 {
		t.Fatalf("expected 1 account, got %d", len(list))
	}

	if err := s.Accounts.Delete(ctx, id); err != nil {
		t.Fatalf("delete: %v", err)
	}
	if _, err := s.Accounts.Get(ctx, id); err == nil {
		t.Fatal("expected NotFound after delete")
	} else if ae, ok := domain.AsAppError(err); !ok || ae.Code != domain.CodeNotFound {
		t.Fatalf("expected NOT_FOUND, got %v", err)
	}
}

func TestAccountSetDefaultOrder(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)

	id1, err := s.Accounts.Create(ctx, &domain.Account{Name: "first", DriverType: "localfs", IsActive: true, SortOrder: 0})
	if err != nil {
		t.Fatalf("create 1: %v", err)
	}
	id2, err := s.Accounts.Create(ctx, &domain.Account{Name: "second", DriverType: "localfs", IsActive: true, SortOrder: 1})
	if err != nil {
		t.Fatalf("create 2: %v", err)
	}
	if err := s.Accounts.SetDefault(ctx, id2); err != nil {
		t.Fatalf("set default: %v", err)
	}

	list, err := s.Accounts.List(ctx)
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(list) != 2 {
		t.Fatalf("expected 2 accounts, got %d", len(list))
	}
	if list[0].ID != id2 || !list[0].IsDefault {
		t.Fatalf("default account should be first: %+v", list)
	}
	if list[1].ID != id1 || list[1].IsDefault {
		t.Fatalf("non-default account order wrong: %+v", list)
	}
}

func TestUploadTaskBatchFieldsPersist(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	record := &domain.UploadTaskRecord{
		TaskID:       "upload-batch-task",
		ClientTaskID: "client-1",
		BatchID:      "batch-1",
		BatchName:    "电影文件夹",
		AccountID:    1,
		FileName:     "第一季/01.mkv",
		RelPath:      "第一季/01.mkv",
		Status:       "pending",
	}
	if err := s.UploadTasks.Upsert(ctx, record); err != nil {
		t.Fatalf("upsert upload task: %v", err)
	}
	rows, err := s.UploadTasks.List(ctx)
	if err != nil {
		t.Fatalf("list upload tasks: %v", err)
	}
	if len(rows) != 1 || rows[0].BatchID != record.BatchID || rows[0].BatchName != record.BatchName {
		t.Fatalf("unexpected upload batch fields: %+v", rows)
	}
}

func TestAuthStateUpsert(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)

	accID, err := s.Accounts.Create(ctx, &domain.Account{Name: "a", DriverType: "localfs", IsActive: true})
	if err != nil {
		t.Fatalf("create account: %v", err)
	}

	exp := time.Now().Add(time.Hour).UTC().Truncate(time.Second)
	in := &domain.AuthState{
		AccountID:    accID,
		Status:       domain.AuthActive,
		AccessToken:  "tok",
		RefreshToken: "ref",
		TokenExpires: exp,
	}
	if err := s.AuthStates.Upsert(ctx, in); err != nil {
		t.Fatalf("upsert insert: %v", err)
	}

	got, err := s.AuthStates.Get(ctx, accID)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if got.AccessToken != "tok" || got.Status != domain.AuthActive {
		t.Fatalf("unexpected state: %+v", got)
	}
	if !got.TokenExpires.Equal(exp) {
		t.Fatalf("token expires mismatch: got %v want %v", got.TokenExpires, exp)
	}

	in.Status = domain.AuthCooldown
	in.ActiveAttempts = 3
	in.DeniedAttempts = 2
	in.LastError = "rate limited"
	if err := s.AuthStates.Upsert(ctx, in); err != nil {
		t.Fatalf("upsert update: %v", err)
	}
	got2, _ := s.AuthStates.Get(ctx, accID)
	if got2.Status != domain.AuthCooldown || got2.ActiveAttempts != 3 || got2.DeniedAttempts != 2 || got2.LastError != "rate limited" {
		t.Fatalf("update not applied: %+v", got2)
	}

	if got2.NextRetryAt.IsZero() != true {
		t.Fatalf("zero time should round-trip as zero, got %v", got2.NextRetryAt)
	}
}

func TestStrmDirCacheRoundTripsAncestorIDs(t *testing.T) {
	ctx := t.Context()
	s := newTestStore(t)
	accountID, err := s.Accounts.Create(ctx, &domain.Account{Name: "目录缓存", DriverType: "localfs", IsActive: true})
	if err != nil {
		t.Fatal(err)
	}
	entry := domain.StrmDirCacheEntry{AccountID: accountID, DirID: "3", DirPath: "库/剧集"}
	for _, chain := range [][]string{nil, {"0", "2", "3"}, nil} {
		entry.AncestorIDs = chain
		if err := s.StrmDirCache.UpsertBatch(ctx, []domain.StrmDirCacheEntry{entry}); err != nil {
			t.Fatal(err)
		}
		cached, err := s.StrmDirCache.GetBatch(ctx, accountID, []string{"3"})
		if err != nil {
			t.Fatal(err)
		}
		if got := cached["3"]; got.DirPath != entry.DirPath || !slices.Equal(got.AncestorIDs, chain) {
			t.Fatalf("缓存信息不符：%+v，期望祖先链=%v", got, chain)
		}
	}
}

func TestConfigKV(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)

	if _, ok, err := s.Configs.Get(ctx, "missing"); err != nil || ok {
		t.Fatalf("missing key should return ok=false, got ok=%v err=%v", ok, err)
	}

	if err := s.Configs.Set(ctx, "site.title", "LitePan"); err != nil {
		t.Fatalf("set: %v", err)
	}
	if err := s.Configs.Set(ctx, "site.title", "LitePan Go"); err != nil {
		t.Fatalf("set overwrite: %v", err)
	}
	v, ok, err := s.Configs.Get(ctx, "site.title")
	if err != nil || !ok || v != "LitePan Go" {
		t.Fatalf("get: v=%q ok=%v err=%v", v, ok, err)
	}

	all, err := s.Configs.All(ctx)
	if err != nil {
		t.Fatalf("all: %v", err)
	}
	if all["site.title"] != "LitePan Go" {
		t.Fatalf("all mismatch: %+v", all)
	}
}

func TestStrmTaskUpdateOnlyClearsInitialScanWhenSourceChanges(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	accountID, err := s.Accounts.Create(ctx, &domain.Account{Name: "源盘", DriverType: "mock", Config: "{}", IsActive: true})
	if err != nil {
		t.Fatal(err)
	}
	id, err := s.StrmTasks.Create(ctx, &domain.StrmTask{Name: "任务", AccountID: accountID, ParentID: "root", Path: "/电影"})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.StrmTasks.UpdateScan(ctx, id, domain.StrmScanPatch{Status: "active", InitialScanDone: true}); err != nil {
		t.Fatal(err)
	}
	stale, err := s.StrmTasks.Get(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	stale.InitialScanDone = false
	stale.Name = "改名任务"
	if err := s.StrmTasks.Update(ctx, stale); err != nil {
		t.Fatal(err)
	}
	got, err := s.StrmTasks.Get(ctx, id)
	if err != nil || !got.InitialScanDone {
		t.Fatalf("非换源更新不应把已完成的首扫改回 false：%+v err=%v", got, err)
	}
	stale.ParentID = "new-root"
	if err := s.StrmTasks.Update(ctx, stale); err != nil {
		t.Fatal(err)
	}
	got, err = s.StrmTasks.Get(ctx, id)
	if err != nil || got.InitialScanDone {
		t.Fatalf("换源应清零首扫标记：%+v err=%v", got, err)
	}
}
