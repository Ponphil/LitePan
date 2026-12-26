package strm

import (
	"context"
	"errors"
	"testing"
	"time"

	"litepan/internal/domain"
)

func TestTaskRunState(t *testing.T) {
	svc := &Service{
		pendingRun:   map[int64]pendingScan{1: {}},
		waitingRuns:  map[int64]queuedRun{2: {}},
		running:      map[int64]bool{3: true},
		runCompleted: map[int64]uint64{3: 4},
	}
	for _, id := range []int64{1, 2, 3} {
		if _, active, _, _ := svc.TaskRunOutcome(id); !active {
			t.Fatalf("任务 %d 应处于排队或运行中", id)
		}
	}
	svc.mu.Lock()
	svc.clearTaskRunState(3, 0)
	svc.runCompleted[3]++
	svc.mu.Unlock()
	if completed, active, _, _ := svc.TaskRunOutcome(3); completed != 5 || active {
		t.Fatalf("任务完成后的状态为 (%d, %v)", completed, active)
	}
	if completed, active, _, _ := svc.TaskRunOutcome(4); completed != 0 || active {
		t.Fatalf("未启动任务的状态为 (%d, %v)", completed, active)
	}
}

type failingScanUpdateRepo struct {
	domain.StrmTaskRepository
}

func (r failingScanUpdateRepo) UpdateScan(context.Context, int64, domain.StrmScanPatch) error {
	return errors.New("模拟扫描状态落库失败")
}

func TestTaskRunOutcomeSurvivesFailedStatusPersistence(t *testing.T) {
	ctx := t.Context()
	svc, st := testService(t)
	accountID, err := st.Accounts.Create(ctx, &domain.Account{Name: "测试账号", DriverType: "mock", Config: "{}", IsActive: true})
	if err != nil {
		t.Fatal(err)
	}
	taskID, err := st.StrmTasks.Create(ctx, &domain.StrmTask{
		Name: "无分支任务", AccountID: accountID, Status: domain.StrmStatusActive,
		ScanMode: domain.StrmScanModeIncrementalUpdate, Extensions: "mkv", OutputFolder: "任务",
		BranchCheckEnabled: true, InitialScanDone: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := st.StrmTasks.UpdateScan(ctx, taskID, domain.StrmScanPatch{
		Status: domain.StrmStatusActive, LastScanStatus: "ok", LastScan: time.Now().Add(-time.Minute),
		InitialScanDone: true,
	}); err != nil {
		t.Fatal(err)
	}
	svc.repo = failingScanUpdateRepo{StrmTaskRepository: st.StrmTasks}
	_, before, err := svc.RunTaskNowWithVersion(ctx, taskID, domain.StrmRunModeAuto, domain.StrmRunAutomation)
	if err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		completed, active, outcome, ok := svc.TaskRunOutcome(taskID)
		if completed > before {
			if !ok || active || outcome.Success || outcome.LastScanStatus == "ok" {
				t.Fatalf("本轮应返回失败结果（不能沿用上一轮 ok）：outcome=%+v ok=%v active=%v", outcome, ok, active)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("等待 STRM 执行结束超时")
		}
		time.Sleep(5 * time.Millisecond)
	}
	persisted, err := st.StrmTasks.Get(ctx, taskID)
	if err != nil {
		t.Fatal(err)
	}
	if persisted.LastScanStatus != "ok" {
		t.Fatalf("测试夹具应保留旧状态 ok，得到 %q", persisted.LastScanStatus)
	}
}
