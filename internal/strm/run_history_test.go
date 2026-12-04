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
	"litepan/internal/file"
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
		if _, err := svc.RunTaskNow(ctx, taskID, domain.StrmRunModeFull, source); err != nil {
			t.Fatal(err)
		}
		deadline := time.Now().Add(5 * time.Second)
		for svc.IsTaskFileOperationBusy(taskID) {
			if time.Now().After(deadline) {
				t.Fatal("等待 STRM 执行结束超时")
			}
			time.Sleep(5 * time.Millisecond)
		}
		runs, err := svc.ListRunHistory(ctx, taskID)
		if err != nil {
			t.Fatal(err)
		}
		return runs
	}
	runs := run(domain.StrmRunManual)
	if len(runs) != 1 || runs[0].Source != domain.StrmRunManual || runs[0].Status != "ok" {
		t.Fatalf("首次账单 = %+v", runs)
	}
	first, err := svc.ListRunEntries(ctx, taskID, runs[0].ID, domain.StrmRunCreated, 0)
	if err != nil || len(first.Items) != 2 {
		t.Fatalf("首次生成明细 = %+v，%v", first, err)
	}

	if err := os.WriteFile(filepath.Join(svc.strmDir, "任务", "旧电影-poster.jpg"), []byte("图片"), 0o644); err != nil {
		t.Fatal(err)
	}
	drive.items["lib"] = []domain.FileItem{{ID: "replaced", Name: "保留.mkv", Size: 100 << 20}}
	runs = run(domain.StrmRunAutomation)
	if len(runs) != 2 || runs[0].Source != domain.StrmRunAutomation || runs[0].Status != "ok" {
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
	runs = run(domain.StrmRunManual)
	if len(runs) != 2 || runs[0].ID != deletedRun {
		t.Fatalf("无变更执行覆盖清理账单：%+v", runs)
	}
	if err := os.WriteFile(filepath.Join(svc.strmDir, "任务", "同名.strm"), []byte("https://example.test/third-party"), 0o644); err != nil {
		t.Fatal(err)
	}
	drive.items["lib"] = append(drive.items["lib"], domain.FileItem{ID: "conflict", Name: "同名.mkv", Size: 100 << 20})
	runs = run(domain.StrmRunManual)
	if len(runs) != 3 || runs[0].Status != "partial" {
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
	audit.finish(ScanResult{RemovedCount: removed, Failures: []ScanFailure{{
		Kind: ScanFailureMetadata, Path: "测试.nfo", Reason: `下载 https://example.test/video?token=secret 失败`,
	}}}, err)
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
		audit.finish(ScanResult{Protected: true, ProtectReason: "上游清单不完整"}, nil)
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
	return task
}
