package account

import (
	"context"
	"database/sql"
	"testing"
	"time"

	"litepan/internal/domain"
)

type deleteGateLifecycle struct {
	checkErr     error
	cleanupErr   error
	cleanupCalls int
}

type deletePrecleanLifecycle struct {
	*deleteGateLifecycle
	precleanErr   error
	precleanCalls int
}

func (l *deletePrecleanLifecycle) CleanupUploadsBeforeAccountDelete(context.Context, int64) error {
	l.precleanCalls++
	return l.precleanErr
}

func (*deleteGateLifecycle) OnAccountDisabled(context.Context, int64) {}
func (*deleteGateLifecycle) OnAccountEnabled(context.Context, int64)  {}
func (l *deleteGateLifecycle) OnAccountDeleted(context.Context, int64) error {
	l.cleanupCalls++
	return l.cleanupErr
}
func (l *deleteGateLifecycle) CheckAccountDeletable(context.Context, int64) error {
	return l.checkErr
}

func TestDeleteAccountPreflightFailureKeepsData(t *testing.T) {
	ctx := context.Background()
	_, repos, _ := openAccountTransactionTestDB(t)
	id, err := repos.Accounts.Create(ctx, &domain.Account{Name: "有任务账号", DriverType: "mock", Config: "{}"})
	if err != nil {
		t.Fatal(err)
	}
	if err := repos.UploadTasks.Upsert(ctx, &domain.UploadTaskRecord{TaskID: "pending", AccountID: id}); err != nil {
		t.Fatal(err)
	}
	life := &deleteGateLifecycle{checkErr: domain.Errorf(domain.CodeValidation, "请先停止上传任务")}
	svc := NewService(Options{Accounts: repos.Accounts, AuthStates: repos.AuthStates, Lifecycle: life})
	if err := svc.Delete(ctx, id); err == nil {
		t.Fatal("预检失败时不应继续删除账号")
	}
	if _, err := repos.Accounts.Get(ctx, id); err != nil {
		t.Fatalf("预检失败后账号不应被删除：%v", err)
	}
	tasks, err := repos.UploadTasks.List(ctx)
	if err != nil || len(tasks) != 1 {
		t.Fatalf("预检失败后关联任务不应被删除：len=%d err=%v", len(tasks), err)
	}
	if life.cleanupCalls != 0 {
		t.Fatalf("预检失败后不应执行删除清理：calls=%d", life.cleanupCalls)
	}
}

func TestDeleteWithWarningsReportsPostCommitCleanupFailure(t *testing.T) {
	ctx := context.Background()
	_, repos, _ := openAccountTransactionTestDB(t)
	id, err := repos.Accounts.Create(ctx, &domain.Account{Name: "删除后有清理警告", DriverType: "mock", Config: "{}"})
	if err != nil {
		t.Fatal(err)
	}
	life := &deleteGateLifecycle{cleanupErr: domain.Errorf(domain.CodeInternal, "清理失败一\n清理失败二")}
	svc := NewService(Options{Accounts: repos.Accounts, AuthStates: repos.AuthStates, Lifecycle: life})
	warnings, err := svc.DeleteWithWarnings(ctx, id)
	if err != nil || len(warnings) != 2 {
		t.Fatalf("提交后清理失败应返回成功和警告：warnings=%v err=%v", warnings, err)
	}
	if _, err := repos.Accounts.Get(ctx, id); err == nil {
		t.Fatal("账号应在提示清理警告前已经删除")
	}
}

func TestDeleteAbortsWhenUploadPrecleanFails(t *testing.T) {
	ctx := context.Background()
	_, repos, _ := openAccountTransactionTestDB(t)
	id, err := repos.Accounts.Create(ctx, &domain.Account{Name: "上传清理失败账号", DriverType: "mock", Config: "{}"})
	if err != nil {
		t.Fatal(err)
	}
	life := &deletePrecleanLifecycle{
		deleteGateLifecycle: &deleteGateLifecycle{},
		precleanErr:         domain.Errorf(domain.CodeInternal, "上传临时状态清理失败"),
	}
	svc := NewService(Options{Accounts: repos.Accounts, AuthStates: repos.AuthStates, Lifecycle: life})
	if _, err := svc.DeleteWithWarnings(ctx, id); err == nil {
		t.Fatal("上传临时状态清理失败时应中止账号删除")
	}
	if life.precleanCalls != 1 || life.cleanupCalls != 0 {
		t.Fatalf("前置清理应执行一次且不应执行提交后清理：preclean=%d cleanup=%d", life.precleanCalls, life.cleanupCalls)
	}
	if _, err := repos.Accounts.Get(ctx, id); err != nil {
		t.Fatalf("前置清理失败后账号必须保留：%v", err)
	}
}

func TestDeleteAccountWithDependentsIsAtomic(t *testing.T) {
	ctx := context.Background()
	_, repos, path := openAccountTransactionTestDB(t)
	keepingID, err := repos.Accounts.Create(ctx, &domain.Account{Name: "保留账号", DriverType: "mock", Config: "{}"})
	if err != nil {
		t.Fatal(err)
	}
	id, err := repos.Accounts.Create(ctx, &domain.Account{Name: "删除账号", DriverType: "mock", Config: "{}"})
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	if err := repos.AuthStates.Upsert(ctx, &domain.AuthState{AccountID: id, AccessToken: "secret"}); err != nil {
		t.Fatal(err)
	}
	for _, rec := range []*domain.UploadTaskRecord{
		{TaskID: "target", AccountID: id},
		{TaskID: "source-download", AccountID: keepingID, SourceType: "cross_transfer", Phase: "downloading", SourceAccountID: id},
		{TaskID: "source-upload", AccountID: keepingID, SourceType: "cross_transfer", Phase: "uploading", SourceAccountID: id},
		{TaskID: "keep", AccountID: keepingID},
	} {
		if err := repos.UploadTasks.Upsert(ctx, rec); err != nil {
			t.Fatal(err)
		}
	}
	for _, rec := range []*domain.OfflineDownloadTaskRecord{
		{TaskID: "offline-delete", AccountID: id, Name: "删除", Status: "paused"},
		{TaskID: "offline-keep", AccountID: keepingID, Name: "保留", Status: "paused"},
	} {
		if err := repos.OfflineDownloads.Upsert(ctx, rec); err != nil {
			t.Fatal(err)
		}
	}
	if err := repos.QuarkTVBindings.Upsert(ctx, &domain.QuarkTVBinding{
		AccountID: id, DeviceID: "device", RefreshToken: "refresh", BoundAt: now,
	}); err != nil {
		t.Fatal(err)
	}
	for _, entry := range []domain.StrmDirCacheEntry{
		{AccountID: id, DirID: "d1", DirPath: "/a", LastSeenAt: now},
		{AccountID: keepingID, DirID: "d2", DirPath: "/b", LastSeenAt: now},
	} {
		if err := repos.StrmDirCache.UpsertBatch(ctx, []domain.StrmDirCacheEntry{entry}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := repos.StrmTasks.Create(ctx, &domain.StrmTask{
		Name: "级联任务", AccountID: id, ParentID: "root", Path: "/a", Status: "paused",
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := repos.CacheRetentionTasks.Create(ctx, &domain.CacheRetentionTask{
		AccountID: id, ParentID: "root", Path: "/a", Status: "paused",
	}); err != nil {
		t.Fatal(err)
	}
	raw, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Close()
	if _, err := raw.ExecContext(ctx, `CREATE TRIGGER fail_offline_delete BEFORE DELETE ON offline_download_tasks
		BEGIN SELECT RAISE(ABORT, '模拟删除失败'); END;`); err != nil {
		t.Fatal(err)
	}
	svc := NewService(Options{Accounts: repos.Accounts, AuthStates: repos.AuthStates})
	if err := svc.Delete(ctx, id); err == nil {
		t.Fatal("关联表删除失败时账号删除必须失败")
	}
	if _, err := repos.Accounts.Get(ctx, id); err != nil {
		t.Fatalf("事务回滚后账号不应被删除：%v", err)
	}
	uploads, err := repos.UploadTasks.List(ctx)
	if err != nil || len(uploads) != 4 {
		t.Fatalf("事务回滚后上传任务不应缺失：len=%d err=%v", len(uploads), err)
	}
	if count, err := repos.StrmDirCache.CountByAccount(ctx, id); err != nil || count != 1 {
		t.Fatalf("事务回滚后 STRM 路径缓存不应缺失：count=%d err=%v", count, err)
	}
	if _, err := repos.AuthStates.Get(ctx, id); err != nil {
		t.Fatalf("事务回滚后认证状态不应缺失：%v", err)
	}
	if _, err := raw.ExecContext(ctx, `DROP TRIGGER fail_offline_delete`); err != nil {
		t.Fatal(err)
	}
	if err := svc.Delete(ctx, id); err != nil {
		t.Fatal(err)
	}
	if _, err := repos.Accounts.Get(ctx, id); err == nil {
		t.Fatal("删除成功后账号仍然存在")
	}
	uploads, err = repos.UploadTasks.List(ctx)
	if err != nil {
		t.Fatal(err)
	}
	left := map[string]bool{}
	for _, rec := range uploads {
		left[rec.TaskID] = true
	}
	if len(uploads) != 2 || !left["source-upload"] || !left["keep"] {
		t.Fatalf("上传任务删除范围不正确：%#v", left)
	}
	offline, err := repos.OfflineDownloads.List(ctx)
	if err != nil || len(offline) != 1 || offline[0].AccountID != keepingID {
		t.Fatalf("离线任务删除范围不正确：%#v err=%v", offline, err)
	}
	if count, err := repos.StrmDirCache.CountByAccount(ctx, id); err != nil || count != 0 {
		t.Fatalf("STRM 路径缓存未清空：count=%d err=%v", count, err)
	}
	tasks, err := repos.StrmTasks.ListByAccount(ctx, id)
	if err != nil || len(tasks) != 0 {
		t.Fatalf("STRM 任务未随账号级联删除：len=%d err=%v", len(tasks), err)
	}
	retentions, err := repos.CacheRetentionTasks.List(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, task := range retentions {
		if task != nil && task.AccountID == id {
			t.Fatalf("缓存保持任务未随账号级联删除：%#v", task)
		}
	}
	if _, err := repos.Accounts.Get(ctx, keepingID); err != nil {
		t.Fatalf("误删其他账号：%v", err)
	}
}
