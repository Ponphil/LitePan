package automation

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"litepan/internal/domain"
	"litepan/internal/store"
)

func openAutomationRuntimeStore(t *testing.T, options store.Options) *store.Store {
	t.Helper()
	ctx := t.Context()
	db, err := store.Open(ctx, options)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if err := db.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	return store.New(db)
}

func runtimeRule(seconds int) RuleInput {
	return RuleInput{
		Name: "原规则", TriggerType: domain.AutomationTriggerDaily,
		TriggerConfig: map[string]any{"time": "13:00"},
		Actions:       []RuleAction{{Type: domain.AutomationActionDelay, Params: map[string]any{"seconds": seconds}}},
	}
}

func waitForAutomationRule(t *testing.T, s *Service, id int64, ready func(RuleView) bool) RuleView {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	for {
		rule, err := s.GetRule(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		if ready(rule) {
			return rule
		}
		select {
		case <-ctx.Done():
			t.Fatalf("等待联动状态超时：%+v", rule)
		case <-ticker.C:
		}
	}
}

func stopAutomationRuntime(t *testing.T, s *Service) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
	defer cancel()
	if err := s.Stop(ctx); err != nil {
		t.Fatal(err)
	}
}

func TestFinishingAutomationKeepsConcurrentRuleEdits(t *testing.T) {
	repos := openAutomationRuntimeStore(t, store.Options{Memory: true})
	s := New(Options{Rules: repos.AutomationRules, Runs: repos.AutomationRuns})
	t.Cleanup(func() { stopAutomationRuntime(t, s) })
	ctx := t.Context()
	input := runtimeRule(1)
	rule, err := s.CreateRule(ctx, input)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.RunAsync(ctx, rule.ID, "manual"); err != nil {
		t.Fatal(err)
	}
	waitForAutomationRule(t, s, rule.ID, func(rule RuleView) bool { return rule.RunningStep != nil })
	input.Name = "新规则"
	input.TriggerConfig["time"] = "14:00"
	input.Actions[0].Params["seconds"] = 5
	if _, err := s.UpdateRule(ctx, rule.ID, input); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ToggleRule(ctx, rule.ID); err != nil {
		t.Fatal(err)
	}
	got := waitForAutomationRule(t, s, rule.ID, func(rule RuleView) bool { return !rule.IsRunning })
	if got.Name != "新规则" || got.Status != domain.AutomationStatusPaused || got.NextRunAt != "" ||
		got.TriggerConfig["time"] != "14:00" || anyInt(got.Actions[0].Params["seconds"]) != 5 || got.LastRunStatus != domain.AutomationRunSuccess {
		t.Fatalf("执行结束后规则设置或执行结果有误：%+v", got)
	}
}

func TestAutomationScheduleDoesNotUseStaleConfiguration(t *testing.T) {
	ctx := t.Context()
	repos := openAutomationRuntimeStore(t, store.Options{Memory: true})
	s := New(Options{Rules: repos.AutomationRules, Runs: repos.AutomationRuns})
	input := runtimeRule(1)
	rule, err := s.CreateRule(ctx, input)
	if err != nil {
		t.Fatal(err)
	}
	previous, err := repos.AutomationRules.Get(ctx, rule.ID)
	if err != nil {
		t.Fatal(err)
	}
	input.TriggerConfig["time"] = "14:00"
	saved, err := s.UpdateRule(ctx, rule.ID, input)
	if err != nil {
		t.Fatal(err)
	}
	updated, err := repos.AutomationRules.UpdateSchedule(ctx, previous, previous.Status, time.Now().Add(time.Hour))
	if err != nil || updated {
		t.Fatalf("旧调度不能推进已变更的规则：updated=%v，错误 %v", updated, err)
	}
	current, err := repos.AutomationRules.Get(ctx, rule.ID)
	if err != nil || formatTime(current.NextRunAt) != saved.NextRunAt {
		t.Fatalf("调度时间应保留用户的新配置：%+v，错误 %v", current, err)
	}
	current.NextRunAt = time.Time{}
	if err := repos.AutomationRules.Update(ctx, current); err != nil {
		t.Fatal(err)
	}
	s.scheduleOnce(ctx)
	got, err := s.GetRule(ctx, rule.ID)
	if err != nil || got.NextRunAt == "" {
		t.Fatalf("应为尚无调度时间的规则补写下一次时间：%+v，错误 %v", got, err)
	}
}

func TestPausedAutomationSkipsQueuedAutomaticTriggers(t *testing.T) {
	repos := openAutomationRuntimeStore(t, store.Options{Memory: true})
	s := New(Options{Rules: repos.AutomationRules, Runs: repos.AutomationRuns})
	t.Cleanup(func() { stopAutomationRuntime(t, s) })
	s.SetStartupGate(make(chan struct{}))
	ctx := t.Context()
	rule, err := s.CreateRule(ctx, runtimeRule(1))
	if err != nil {
		t.Fatal(err)
	}
	for _, source := range []string{"schedule", "webhook", domain.AutomationTriggerOfflineDownload, "manual"} {
		if !s.submitRun(rule.ID, source, false).queued {
			t.Fatalf("触发器 %s 应当进入队列", source)
		}
	}
	if _, err := s.ToggleRule(ctx, rule.ID); err != nil {
		t.Fatal(err)
	}
	s.releaseStartupQueue()
	waitForAutomationRule(t, s, rule.ID, func(rule RuleView) bool { return !rule.IsRunning })
	runs, err := s.ListRuns(ctx, rule.ID, 10)
	if err != nil || len(runs) != 1 || runs[0].TriggerSource != "manual" || runs[0].Status != domain.AutomationRunSuccess {
		t.Fatalf("停用后的规则应只执行队列中的手动任务：%+v，错误 %v", runs, err)
	}
}

func TestStoppingAutomationPersistsInterruptedRun(t *testing.T) {
	repos := openAutomationRuntimeStore(t, store.Options{Memory: true})
	s := New(Options{Rules: repos.AutomationRules, Runs: repos.AutomationRuns})
	t.Cleanup(func() { stopAutomationRuntime(t, s) })
	ctx := t.Context()
	input := runtimeRule(30)
	input.Actions = append(input.Actions, RuleAction{Type: domain.AutomationActionDelay, Condition: domain.AutomationConditionAlways})
	rule, err := s.CreateRule(ctx, input)
	if err != nil {
		t.Fatal(err)
	}
	s.Start(ctx)
	if _, err := s.RunAsync(ctx, rule.ID, "manual"); err != nil {
		t.Fatal(err)
	}
	waitForAutomationRule(t, s, rule.ID, func(rule RuleView) bool { return rule.RunningStep != nil })
	if result, err := s.RunAsync(ctx, rule.ID, "manual"); err != nil || result["queued"] != true {
		t.Fatalf("第二轮执行应当进入队列：%+v，错误 %v", result, err)
	}
	stopAutomationRuntime(t, s)
	runs, err := s.ListRuns(ctx, rule.ID, 10)
	if err != nil || len(runs) != 1 || runs[0].Status != domain.AutomationRunFailed || runs[0].FinishedAt == "" || !strings.Contains(runs[0].Message, "中断") {
		t.Fatalf("停止后应保存已中断的记录：%+v，错误 %v", runs, err)
	}
	if steps, _ := runs[0].Result["steps"].([]any); len(steps) != 1 {
		t.Fatalf("停止后应跳过尚未开始的动作：%+v", steps)
	}
	got, err := s.GetRule(ctx, rule.ID)
	if err != nil || got.IsRunning || got.LastRunStatus != domain.AutomationRunFailed {
		t.Fatalf("停止后应更新规则最近结果：%+v，错误 %v", got, err)
	}
}

func TestStartingAutomationClosesUnfinishedHistory(t *testing.T) {
	options := store.Options{Path: filepath.Join(t.TempDir(), "litepan.db")}
	repos := openAutomationRuntimeStore(t, options)
	ctx := t.Context()
	first := New(Options{Rules: repos.AutomationRules, Runs: repos.AutomationRuns})
	rule, err := first.CreateRule(ctx, runtimeRule(1))
	if err != nil {
		t.Fatal(err)
	}
	for _, status := range []string{domain.AutomationRunSuccess, domain.AutomationRunRunning} {
		run := &domain.AutomationRun{RuleID: rule.ID, Status: status, StartedAt: time.Now()}
		if status == domain.AutomationRunSuccess {
			run.FinishedAt = run.StartedAt
		}
		if _, err := repos.AutomationRuns.Create(ctx, run); err != nil {
			t.Fatal(err)
		}
	}
	if err := repos.DB.Close(); err != nil {
		t.Fatal(err)
	}
	repos = openAutomationRuntimeStore(t, options)
	restarted := New(Options{Rules: repos.AutomationRules, Runs: repos.AutomationRuns})
	t.Cleanup(func() { stopAutomationRuntime(t, restarted) })
	restarted.SetStartupGate(make(chan struct{}))
	restarted.Start(ctx)
	runs, err := restarted.ListRuns(ctx, rule.ID, 10)
	if err != nil || len(runs) != 2 || runs[0].Status != domain.AutomationRunFailed || runs[0].FinishedAt == "" ||
		!strings.Contains(runs[0].Message, "上次程序退出") || runs[1].Status != domain.AutomationRunSuccess {
		t.Fatalf("重新启动应只修复上次未结束的运行记录：%+v，错误 %v", runs, err)
	}
}
