package mediaorganize

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"litepan/internal/domain"
)

type failingOrganizePlanner struct{ err error }

func (p failingOrganizePlanner) Build(context.Context, string, *domain.MediaOrganizeTask, map[string]any, map[string]any, PlannerHooks) (*Plan, error) {
	return nil, p.err
}

type unexpectedExecutor struct{ t *testing.T }

func (e unexpectedExecutor) Apply(context.Context, *Plan, string, int64, map[string]any, map[string]any, ExecutorHooks) error {
	e.t.Error("规划失败时不应调用执行器")
	return nil
}

func waitOrganizeRun(t *testing.T, svc *Service, taskID string) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for svc.IsRunning(taskID) {
		if time.Now().After(deadline) {
			t.Fatal("整理任务未在超时内结束")
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestRunTaskRecordsPlanningFailure(t *testing.T) {
	repo := &lifecycleTaskRepo{tasks: map[string]*domain.MediaOrganizeTask{
		"planning-failure": {
			ID:            "planning-failure",
			TaskName:      "规划失败",
			AccountID:     1,
			Config:        json.RawMessage(`{"action_type":"rename","rename_marker":"off"}`),
			Status:        domain.MediaOrganizeStatusIdle,
			LastRunResult: json.RawMessage(`{"total":99,"failed":0}`),
		},
	}}
	svc := NewService(ServiceOptions{
		Repo:     repo,
		DataDir:  t.TempDir(),
		Planner:  failingOrganizePlanner{err: errors.New("planner down")},
		Executor: unexpectedExecutor{t},
	})
	if _, err := svc.RunTaskForAutomation(t.Context(), "planning-failure"); err != nil {
		t.Fatal(err)
	}
	waitOrganizeRun(t, svc, "planning-failure")

	task, err := repo.Get(t.Context(), "planning-failure")
	if err != nil {
		t.Fatal(err)
	}
	var summary map[string]any
	if err := json.Unmarshal(task.LastRunResult, &summary); err != nil {
		t.Fatal(err)
	}
	if task.Status != domain.MediaOrganizeStatusError || summary["failed"] != float64(1) {
		t.Fatalf("规划异常应写入本轮失败结果：status=%s summary=%s", task.Status, task.LastRunResult)
	}
	if _, ok := summary["error"]; !ok || task.LastRunAt.IsZero() {
		t.Fatalf("失败结果缺少错误或运行时间：summary=%s lastRunAt=%v", task.LastRunResult, task.LastRunAt)
	}
}

func TestRecordRunFailureMarksStoppedResult(t *testing.T) {
	repo := &lifecycleTaskRepo{tasks: map[string]*domain.MediaOrganizeTask{
		"stopped": {ID: "stopped", AccountID: 1, Status: domain.MediaOrganizeStatusRunning},
	}}
	svc := NewService(ServiceOptions{Repo: repo, DataDir: t.TempDir()})
	task, err := repo.Get(t.Context(), "stopped")
	if err != nil {
		t.Fatal(err)
	}
	svc.recordRunFailure(task, true, ErrTaskAborted)

	var summary map[string]any
	if err := json.Unmarshal(task.LastRunResult, &summary); err != nil {
		t.Fatal(err)
	}
	if task.Status != domain.MediaOrganizeStatusIdle || summary["stopped"] != true {
		t.Fatalf("停止应写入 stopped 并回到空闲：status=%s summary=%s", task.Status, task.LastRunResult)
	}
	if _, failed := summary["failed"]; failed {
		t.Fatalf("停止不应记作普通失败：%s", task.LastRunResult)
	}
}

func TestRunTaskForAutomationOutcomeSurvivesPersistenceFailure(t *testing.T) {
	repo := &lifecycleTaskRepo{
		tasks: map[string]*domain.MediaOrganizeTask{
			"outcome-failure": {
				ID: "outcome-failure", AccountID: 1,
				Config:        json.RawMessage(`{"action_type":"rename","rename_marker":"off"}`),
				Status:        domain.MediaOrganizeStatusIdle,
				LastRunResult: json.RawMessage(`{"total":99,"failed":0}`),
			},
		},
		updateErr: errors.New("模拟状态落库失败"),
	}
	svc := NewService(ServiceOptions{
		Repo: repo, DataDir: t.TempDir(),
		Planner:  failingOrganizePlanner{err: errors.New("planner down")},
		Executor: unexpectedExecutor{t},
	})
	started, err := svc.RunTaskForAutomation(t.Context(), "outcome-failure")
	if err != nil {
		t.Fatal(err)
	}
	waitOrganizeRun(t, svc, "outcome-failure")
	version, status, summary, ok := svc.TaskRunOutcome("outcome-failure")
	if !ok || version != started["run_version"].(uint64) || status != domain.MediaOrganizeStatusError || summary["failed"] != float64(1) {
		t.Fatalf("状态落库失败时仍应返回本轮内存结果：version=%v started=%v status=%s summary=%v ok=%v",
			version, started["run_version"], status, summary, ok)
	}
}

func TestMissingPlannerOrExecutorFails(t *testing.T) {
	const id = "missing-dependency"
	svc, _ := newPlanTestService(t, id)
	planner := svc.planner
	svc.planner = nil
	if _, err := svc.PlanTask(t.Context(), id); err == nil {
		t.Fatal("缺少规划器时不应生成空计划")
	}
	if plan, _ := svc.GetPlan(id); plan != nil {
		t.Fatal("规划失败不应写入空计划")
	}
	if err := svc.savePlan(id, &Plan{TaskID: id, Actions: []PlanAction{{ID: "keep"}}}); err != nil {
		t.Fatal(err)
	}
	svc.planner = planner
	svc.executor = nil
	for _, run := range []func(context.Context, string) (map[string]any, error){svc.ApplyTask, svc.RunTaskForAutomation} {
		_, err := run(t.Context(), id)
		if appErr, ok := domain.AsAppError(err); !ok || appErr.Code != domain.CodeInternal || svc.IsRunning(id) {
			t.Fatalf("缺少执行器仍提交任务或错误类型不符: %v", err)
		}
	}
	if plan, err := svc.GetPlan(id); err != nil || plan == nil || len(plan.Actions) != 1 || plan.Actions[0].ID != "keep" {
		t.Fatalf("原计划被修改: %v %+v", err, plan)
	}
}
