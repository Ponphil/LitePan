package strm

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"litepan/internal/core/driverexec"
	"litepan/internal/domain"
	"litepan/internal/driver"
	"litepan/internal/file"
	"litepan/internal/settings"
	"litepan/internal/store"
)

func TestStrmRunHistoryThroughTask(t *testing.T) {
	ctx := t.Context()
	svc, db := testService(t)
	svc.runs = db.StrmRuns
	svc.strmDir, svc.dataDir = t.TempDir(), t.TempDir()
	drive := &metadataTestDriver{items: map[string][]domain.FileItem{
		"lib": {{ID: "old", Name: "旧电影.mkv", Size: 100 << 20}, {ID: "keep", Name: "保留.mkv", Size: 100 << 20}},
	}}
	svc.files = file.NewService(driverexec.New(metadataTestProvider{drv: drive}, nil), nil, nil, nil, nil, nil)
	accountID, err := db.Accounts.Create(ctx, &domain.Account{Name: "测试账号", DriverType: "mock", Config: "{}", IsActive: true})
	if err != nil {
		t.Fatal(err)
	}
	taskID, err := db.StrmTasks.Create(ctx, &domain.StrmTask{
		Name: "任务", AccountID: accountID, ParentID: "lib", Status: domain.StrmStatusActive,
		Extensions: "mkv", ScanMode: domain.StrmScanModeIncrementalUpdate, OutputFolder: "任务",
	})
	if err != nil {
		t.Fatal(err)
	}
	run := func(source domain.StrmRunSource) []domain.StrmRun {
		t.Helper()
		_, runs := runHistoryTestScan(t, svc, taskID, domain.StrmRunModeFull, source)
		return runs
	}
	runs := run(domain.StrmRunManual)
	if len(runs) != 0 {
		t.Fatalf("首次账单 = %+v", runs)
	}
	task, err := db.StrmTasks.Get(ctx, taskID)
	if err != nil || !task.InitialScanDone || task.GeneratedCount != 2 || task.LastScanStatus != "ok" {
		t.Fatalf("首次扫描状态 = %+v，%v", task, err)
	}

	if err := os.WriteFile(filepath.Join(svc.strmDir, "任务", "旧电影-poster.jpg"), []byte("图片"), 0o644); err != nil {
		t.Fatal(err)
	}
	drive.items["lib"] = []domain.FileItem{
		{ID: "replaced", Name: "保留.mkv", Size: 100 << 20},
		{ID: "new", Name: "新增.mkv", Size: 100 << 20},
	}
	runs = run(domain.StrmRunAutomation)
	if len(runs) != 1 || runs[0].Source != domain.StrmRunAutomation || runs[0].Status != "ok" {
		t.Fatalf("自动联动账单 = %+v", runs)
	}
	deletedRun := runs[0].ID
	deleted, err := svc.ListRunEntries(ctx, taskID, deletedRun, domain.StrmRunRemoved, 0)
	if err != nil || len(deleted.Items) != 2 || deleted.Items[0].Kind != "strm" ||
		deleted.Items[0].Path != "任务/旧电影.strm" || deleted.Items[1].Path != "任务/旧电影-poster.jpg" {
		t.Fatalf("清理明细 = %+v，%v", deleted, err)
	}
	if page, err := svc.ListRunEntries(ctx, taskID, deletedRun, domain.StrmRunUpdated, 0); err != nil ||
		len(page.Items) != 1 || page.Items[0].Path != "任务/保留.strm" {
		t.Fatalf("改写明细 = %+v，%v", page, err)
	}
	if page, err := svc.ListRunEntries(ctx, taskID, deletedRun, domain.StrmRunCreated, 0); err != nil ||
		len(page.Items) != 1 || page.Items[0].Path != "任务/新增.strm" {
		t.Fatalf("新增明细 = %+v，%v", page, err)
	}
	runs = run(domain.StrmRunManual)
	if len(runs) != 1 || runs[0].ID != deletedRun {
		t.Fatalf("无变更执行覆盖清理账单：%+v", runs)
	}
	if err := os.WriteFile(filepath.Join(svc.strmDir, "任务", "同名.strm"), []byte("https://example.test/third-party"), 0o644); err != nil {
		t.Fatal(err)
	}
	drive.items["lib"] = append(drive.items["lib"], domain.FileItem{ID: "conflict", Name: "同名.mkv", Size: 100 << 20})
	runs = run(domain.StrmRunManual)
	if len(runs) != 2 || runs[0].Status != "partial" {
		t.Fatalf("同名冲突应记录为部分失败：%+v", runs)
	}
	if page, err := svc.ListRunEntries(ctx, taskID, runs[0].ID, domain.StrmRunFailed, 0); err != nil ||
		len(page.Items) != 1 || page.Items[0].Path != "任务/同名.strm" {
		t.Fatalf("部分失败明细 = %+v，%v", page, err)
	}
	if err := db.Accounts.Delete(ctx, accountID); err != nil {
		t.Fatal(err)
	}
	assertRunNotFound(t, svc, taskID, deletedRun)
}

type historyScanDriver struct {
	*metadataTestDriver
	err error
}

func (d *historyScanDriver) ListFiles(ctx context.Context, parentID string) ([]domain.FileItem, error) {
	if d.err != nil {
		return nil, d.err
	}
	return d.metadataTestDriver.ListFiles(ctx, parentID)
}

func TestStrmInitialScanWaitsForFullSuccess(t *testing.T) {
	ctx := t.Context()
	svc, db := testService(t)
	svc.runs, svc.branches, svc.strmDir = db.StrmRuns, db.StrmBranches, t.TempDir()
	drive := &historyScanDriver{metadataTestDriver: &metadataTestDriver{
		items: map[string][]domain.FileItem{
			"lib":    {{ID: "branch", Name: "监控", IsDir: true}},
			"branch": {{ID: "branch-movie", Name: "分支电影.mkv", Size: 100 << 20}},
		},
		listCalls: map[string]int{},
	}}
	svc.files = file.NewService(driverexec.New(metadataTestProvider{drv: drive}, nil), nil, nil, nil, nil, nil)
	accountID, err := db.Accounts.Create(ctx, &domain.Account{Name: "测试账号", DriverType: "mock", Config: "{}", IsActive: true})
	if err != nil {
		t.Fatal(err)
	}
	task, err := svc.CreateTask(ctx, &domain.StrmTask{
		Name: "首扫任务", AccountID: accountID, ParentID: "lib", Path: "/库",
		Recursive: true, BranchCheckEnabled: true, Extensions: "mkv",
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.StrmBranches.Create(ctx, &domain.StrmBranch{
		TaskID: task.ID, AccountID: accountID, ParentID: "branch", Path: "/库/监控",
		RelativePath: "监控", Recursive: true, BranchType: domain.StrmBranchTypeTemporary,
	}); err != nil {
		t.Fatal(err)
	}

	scan := func(mode string, runErr error, wantStatus string, wantDone bool) *domain.StrmTask {
		t.Helper()
		drive.err = runErr
		current, runs := runHistoryTestScan(t, svc, task.ID, mode, domain.StrmRunManual)
		if current.InitialScanDone != wantDone || current.LastScanStatus != wantStatus || len(runs) != 0 {
			t.Fatalf("首扫状态 = %+v，账单 = %+v", current, runs)
		}
		return current
	}
	scan(domain.StrmRunModeBranch, nil, "ok", false)
	if drive.listCalls["lib"] != 1 {
		t.Fatalf("显式分支扫描应只读一次任务根目录用于校验分支身份，实际 %d", drive.listCalls["lib"])
	}
	scan(domain.StrmRunModeAuto, context.Canceled, "stopped", false)
	scan(domain.StrmRunModeAuto, errors.New("模拟远端读取失败"), "failed", false)
	conflict := filepath.Join(svc.strmDir, task.OutputFolder, "冲突.strm")
	if err := os.WriteFile(conflict, []byte("https://example.test/foreign"), 0o644); err != nil {
		t.Fatal(err)
	}
	drive.items["lib"] = append(drive.items["lib"], domain.FileItem{ID: "conflict", Name: "冲突.mkv", Size: 100 << 20})
	scan(domain.StrmRunModeAuto, nil, "partial", false)
	if err := os.Remove(conflict); err != nil {
		t.Fatal(err)
	}
	for i := range strmAuditBatchSize + 2 {
		drive.items["lib"] = append(drive.items["lib"], domain.FileItem{
			ID: fmt.Sprintf("movie-%d", i), Name: fmt.Sprintf("电影 %d.mkv", i), Size: 100 << 20,
		})
	}
	if current := scan(domain.StrmRunModeAuto, nil, "ok", true); current.GeneratedCount != strmAuditBatchSize+3 {
		t.Fatalf("首扫没有按完整范围生成 STRM：%+v", current)
	}
	rootCalls := drive.listCalls["lib"]
	drive.items["branch"] = append(drive.items["branch"], domain.FileItem{ID: "next", Name: "后续.mkv", Size: 100 << 20})
	_, runs := runHistoryTestScan(t, svc, task.ID, domain.StrmRunModeAuto, domain.StrmRunScheduled)
	if len(runs) != 1 || runs[0].Mode != domain.StrmRunModeBranch || drive.listCalls["lib"] != rootCalls+1 {
		t.Fatalf("首扫后未正常切回分支账单：%+v，调用 %+v", runs, drive.listCalls)
	}
}

func TestEmptyBranchesNeverFallBackToFullScan(t *testing.T) {
	ctx := t.Context()
	svc, db := testService(t)
	svc.runs, svc.branches, svc.strmDir = db.StrmRuns, db.StrmBranches, t.TempDir()
	drv := &metadataTestDriver{listCalls: make(map[string]int)}
	svc.files = file.NewService(driverexec.New(metadataTestProvider{drv: drv}, nil), nil, nil, nil, nil, nil)
	taskID := mustBranchTestTask(t, db)
	task, err := svc.GetTask(ctx, taskID)
	if err != nil {
		t.Fatal(err)
	}
	task.Recursive, task.BranchCheckEnabled = true, true
	task.OutputFolder, task.Extensions = "任务", "mkv"
	task.ScanMode = domain.StrmScanModeIncrementalUpdate
	if err := db.StrmTasks.Update(ctx, task); err != nil {
		t.Fatal(err)
	}
	drv.items = map[string][]domain.FileItem{"library": {{ID: "a", Name: "影片.mkv", Size: 100 << 20}}}
	task, _ = runHistoryTestScan(t, svc, taskID, domain.StrmRunModeFull, domain.StrmRunManual)
	if !task.InitialScanDone || drv.listCalls["library"] != 1 {
		t.Fatalf("显式全量扫描失败：%+v", task)
	}
	clear(drv.listCalls)
	clear(drv.items)
	if _, err := db.StrmBranches.Create(ctx, &domain.StrmBranch{
		TaskID: taskID, AccountID: task.AccountID, ParentID: "show", Path: "/云影音/旧剧", RelativePath: "旧剧",
		BranchType: domain.StrmBranchTypeTemporary, Recursive: true, ExpiresAt: time.Now().Add(-time.Hour),
	}); err != nil {
		t.Fatal(err)
	}
	for _, request := range []pendingScan{
		{mode: domain.StrmRunModeAuto, source: domain.StrmRunScheduled},
		{mode: domain.StrmRunModeBranch, source: domain.StrmRunAutomation},
	} {
		current, runs := runHistoryTestScan(t, svc, taskID, request.mode, request.source)
		if len(drv.listCalls) != 0 || current.LastScanStatus != "failed" || len(runs) == 0 ||
			runs[0].Source != request.source || runs[0].Mode != domain.StrmRunModeBranch ||
			runs[0].Status != "failed" || !strings.Contains(runs[0].Reason, "没有可用分支") {
			t.Fatalf("空分支执行 %s，目录读取=%v，账单=%+v", request.mode, drv.listCalls, runs)
		}
	}
	if _, err := os.Stat(filepath.Join(svc.strmDir, "任务", "影片.strm")); err != nil {
		t.Fatalf("空分支不应清理本地文件：%v", err)
	}
}

func TestStrmInitialScanRejectsIncomplete115Inventory(t *testing.T) {
	ctx := t.Context()
	svc, db := testService(t)
	svc.runs, svc.dirCache, svc.strmDir = db.StrmRuns, db.StrmDirCache, t.TempDir()
	if err := svc.settings.Update(ctx, map[string]string{settings.KeyStrmTool115TreeEnabled: "true"}); err != nil {
		t.Fatal(err)
	}
	drive := &enhancedTestDriver{
		entries:  []driver.FullListEntry{{FileID: "movie", ParentID: "lib", Name: "电影.mkv", Size: 100 << 20}},
		dirPaths: map[string]string{"lib": "/库"}, incompleteReason: "模拟远端清单不完整",
	}
	svc.files = file.NewService(driverexec.New(metadataTestProvider{drv: drive}, nil), nil, nil, nil, nil, nil)
	accountID, err := db.Accounts.Create(ctx, &domain.Account{Name: "测试账号", DriverType: "115_open", Config: "{}", IsActive: true})
	if err != nil {
		t.Fatal(err)
	}
	task, err := svc.CreateTask(ctx, &domain.StrmTask{Name: "115 首扫", AccountID: accountID, ParentID: "lib", Path: "/库", Recursive: true})
	if err != nil {
		t.Fatal(err)
	}
	current, runs := runHistoryTestScan(t, svc, task.ID, domain.StrmRunModeAuto, domain.StrmRunScheduled)
	if current.InitialScanDone || current.LastScanStatus != "protected" || len(runs) != 0 {
		t.Fatalf("不完整清单错误开启了账单：%+v，账单 %+v", current, runs)
	}
	drive.incompleteReason = ""
	current, runs = runHistoryTestScan(t, svc, task.ID, domain.StrmRunModeAuto, domain.StrmRunScheduled)
	if !current.InitialScanDone || current.LastScanStatus != "ok" || len(runs) != 0 {
		t.Fatalf("完整清单未正常完成首扫：%+v，账单 %+v", current, runs)
	}
}

func runHistoryTestScan(t *testing.T, svc *Service, taskID int64, mode string, source domain.StrmRunSource) (*domain.StrmTask, []domain.StrmRun) {
	t.Helper()
	ctx := t.Context()
	_, before, err := svc.RunTaskNowWithVersion(ctx, taskID, mode, source)
	if err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for svc.IsTaskFileOperationBusy(taskID) {
		if time.Now().After(deadline) {
			t.Fatal("等待 STRM 执行结束超时")
		}
		time.Sleep(5 * time.Millisecond)
	}
	if completed, active, _, _ := svc.TaskRunOutcome(taskID); completed != before+1 || active {
		t.Fatalf("扫描结束后完成次数应从 %d 加一，实际为 %d，活动状态 %v", before, completed, active)
	}
	task, err := svc.GetTask(ctx, taskID)
	if err != nil {
		t.Fatal(err)
	}
	runs, err := svc.ListRunHistory(ctx, taskID)
	if err != nil {
		t.Fatal(err)
	}
	return task, runs
}

func TestStrmRunAuditKeepsActualChangesAfterStop(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	root := t.TempDir()
	for _, name := range []string{"a.strm", "b.strm"} {
		if err := os.WriteFile(filepath.Join(root, name), ownedTestSTRM(name), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	svc, db := testService(t)
	svc.runs = db.StrmRuns
	task := createHistoryTestTask(t, svc, db, "停止任务")
	audit := svc.beginScanAudit(task, pendingScan{mode: domain.StrmRunModeFull, source: domain.StrmRunManual})
	plan, err := scanCleanup(ctx, root, ".", []cleanupScope{{recursive: true}}, nil, nil, nil, testCleanupOwnership.owns, nil)
	if err != nil {
		t.Fatal(err)
	}
	removed, err := plan.apply(ctx, func(entry domain.StrmRunEntry) {
		audit.record(entry)
		cancel()
	})
	if removed != 1 || !errors.Is(err, context.Canceled) {
		t.Fatalf("停止后的结果 = %d，%v", removed, err)
	}
	result := ScanResult{RemovedCount: removed, Failures: []ScanFailure{{
		Kind: ScanFailureMetadata, Path: "测试.nfo", Reason: `下载 https://example.test/video?token=secret 失败`,
	}}}
	audit.finish(scanPatchAfterRun(err, result), result.Failures)
	runs, err := svc.ListRunHistory(t.Context(), task.ID)
	if err != nil || len(runs) != 1 || runs[0].Status != "stopped" {
		t.Fatalf("停止账单 = %+v，%v", runs, err)
	}
	page, err := svc.ListRunEntries(t.Context(), task.ID, runs[0].ID, "", 0)
	if err != nil || len(page.Items) != 2 || page.Counts[domain.StrmRunRemoved] != 1 ||
		!strings.Contains(page.Items[1].Reason, "[链接已隐藏]") || strings.Contains(page.Items[1].Reason, "secret") {
		t.Fatalf("停止明细 = %+v，%v", page, err)
	}
}

func TestStrmRunRetentionPaginationAndRecovery(t *testing.T) {
	ctx := t.Context()
	svc, db := testService(t)
	svc.runs = db.StrmRuns
	task := createHistoryTestTask(t, svc, db, "分页任务")
	other := createHistoryTestTask(t, svc, db, "其他任务")
	request := pendingScan{mode: domain.StrmRunModeFull, source: domain.StrmRunScheduled}
	var oldest int64
	for i := range 11 {
		audit := svc.beginScanAudit(task, request)
		if i == 0 {
			oldest = audit.run.ID
		}
		audit.finish(scanPatchAfterRun(nil, ScanResult{Protected: true, ProtectReason: "上游清单不完整"}), nil)
	}
	runs, err := svc.ListRunHistory(ctx, task.ID)
	if err != nil || len(runs) != 10 || runs[9].ID == oldest {
		t.Fatalf("留存账单 = %+v，%v", runs, err)
	}
	audit := svc.beginScanAudit(task, request)
	for i := range strmAuditBatchSize {
		scanChangeRecorder(audit.record).add(domain.StrmRunRemoved, "strm", fmt.Sprintf("第%03d集.strm", i), "测试清理")
	}
	if err := db.StrmRuns.Recover(ctx); err != nil {
		t.Fatal(err)
	}
	runs, err = svc.ListRunHistory(ctx, task.ID)
	if err != nil || len(runs) != 10 || runs[0].Status != "interrupted" {
		t.Fatalf("中断恢复账单 = %+v，%v", runs, err)
	}
	assertRunNotFound(t, svc, other.ID, audit.run.ID)
	var cursor int64
	var count int
	for {
		page, err := svc.ListRunEntries(ctx, task.ID, audit.run.ID, domain.StrmRunRemoved, cursor)
		if err != nil || page.Counts[domain.StrmRunRemoved] != strmAuditBatchSize {
			t.Fatalf("分页结果错误：%+v，%v", page, err)
		}
		for _, entry := range page.Items {
			if entry.ID <= cursor {
				t.Fatalf("翻页返回重复条目：%+v", entry)
			}
			cursor = entry.ID
			count++
		}
		if page.NextAfter == 0 {
			break
		}
		if page.NextAfter != cursor {
			t.Fatalf("分页游标 = %d，最后条目 ID = %d", page.NextAfter, cursor)
		}
	}
	if count != strmAuditBatchSize {
		t.Fatalf("分页只返回了 %d 项，需要 %d 项", count, strmAuditBatchSize)
	}
	if err := svc.DeleteTask(ctx, task.ID, false); err != nil {
		t.Fatal(err)
	}
	assertRunNotFound(t, svc, task.ID, audit.run.ID)
}

func assertRunNotFound(t *testing.T, svc *Service, taskID, runID int64) {
	t.Helper()
	_, err := svc.ListRunEntries(t.Context(), taskID, runID, "", 0)
	if appError, ok := domain.AsAppError(err); !ok || appError.Code != domain.CodeNotFound {
		t.Fatalf("账单应无法访问：%v", err)
	}
}

func createHistoryTestTask(t *testing.T, svc *Service, db *store.Store, name string) *domain.StrmTask {
	t.Helper()
	accountID, err := db.Accounts.Create(t.Context(), &domain.Account{Name: name, DriverType: "mock", Config: "{}", IsActive: true})
	if err != nil {
		t.Fatal(err)
	}
	task, err := svc.CreateTask(t.Context(), &domain.StrmTask{
		Name: name, AccountID: accountID, OutputFolder: name,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.StrmTasks.UpdateScan(t.Context(), task.ID, domain.StrmScanPatch{
		Status: task.Status, InitialScanDone: true,
	}); err != nil {
		t.Fatal(err)
	}
	task.InitialScanDone = true
	return task
}
