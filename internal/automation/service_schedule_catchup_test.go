package automation

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"litepan/internal/domain"
)

func TestAdvanceNextRunPastCatchesUpDailyOnce(t *testing.T) {
	loc := time.FixedZone("UTC+8", 8*3600)
	now := time.Date(2026, 12, 22, 12, 0, 0, 0, loc)
	current := time.Date(2026, 12, 18, 0, 0, 0, 0, loc)
	got := advanceNextRunPast(domain.AutomationTriggerDaily, map[string]any{"time": "00:00"}, current, now)
	want := time.Date(2026, 12, 23, 0, 0, 0, 0, loc)
	if !got.Equal(want) {
		t.Fatalf("每日补跑后下一时间 = %v，期望 %v", got, want)
	}
}

func TestAdvanceNextRunPastCatchesUpIntervalToFuture(t *testing.T) {
	loc := time.FixedZone("UTC+8", 8*3600)
	now := time.Date(2026, 12, 22, 14, 0, 0, 0, loc)
	current := time.Date(2026, 12, 20, 13, 0, 0, 0, loc)
	got := advanceNextRunPast(domain.AutomationTriggerInterval, map[string]any{
		"start_time": "13:00", "interval_hours": 5,
	}, current, now)
	want := time.Date(2026, 12, 22, 18, 0, 0, 0, loc)
	if !got.Equal(want) {
		t.Fatalf("间隔补跑后下一时间 = %v，期望 %v", got, want)
	}
}

func TestAdvanceNextRunPastDoesNotStallAtStepLimit(t *testing.T) {
	loc := time.FixedZone("UTC+8", 8*3600)
	now := time.Date(2026, 12, 22, 14, 0, 0, 0, loc)
	got := advanceNextRunPast(domain.AutomationTriggerInterval, map[string]any{
		"start_time": "13:00", "interval_hours": 1,
	}, now.Add(-100001*time.Hour), now)
	if !got.After(now) {
		t.Fatalf("超过补跑步数上限后仍应推进到未来：%v", got)
	}
}

func TestScheduleOnceAfterDowntimeQueuesOnlyOnce(t *testing.T) {
	now := time.Now()
	cfg, _ := json.Marshal(map[string]any{"time": "00:00"})
	actions, _ := json.Marshal([]RuleAction{{
		ID:        "delay",
		Type:      domain.AutomationActionDelay,
		Condition: domain.AutomationConditionAlways,
		Params:    map[string]any{"seconds": 1},
	}})
	rule := &domain.AutomationRule{
		ID: 11, Name: "停机补跑", TriggerType: domain.AutomationTriggerDaily,
		TriggerConfig: cfg, Actions: actions, Status: domain.AutomationStatusRunning,
		NextRunAt: now.AddDate(0, 0, -3),
	}
	rules := newAutomationRuleRepo(rule)
	service := New(Options{Rules: rules, Runs: &automationRunRepo{}})
	service.runningRuleID = 99
	if got := len(service.pendingRuns); got != 0 {
		t.Fatalf("初始队列长度 = %d", got)
	}
	service.scheduleOnce(context.Background())
	if got := len(service.pendingRuns); got != 1 {
		t.Fatalf("停机多天后应只补跑一次，实际队列长度 %d", got)
	}
	stored, err := rules.Get(context.Background(), rule.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !stored.NextRunAt.After(now) {
		t.Fatalf("下次运行时间没有推到现在之后：%v", stored.NextRunAt)
	}
	service.scheduleOnce(context.Background())
	if got := len(service.pendingRuns); got != 1 {
		t.Fatalf("补跑后不应在下一轮重复入队，实际队列长度 %d", got)
	}
}

func TestScheduleOnceSkipsEventRules(t *testing.T) {
	due := time.Now().Add(-time.Hour)
	for _, trigger := range []string{domain.AutomationTriggerWebhook, domain.AutomationTriggerOfflineDownload, domain.AutomationTriggerOrganizeCompleted, domain.AutomationTriggerStrmUpdated} {
		rules := newAutomationRuleRepo(&domain.AutomationRule{ID: 1, Status: domain.AutomationStatusRunning, TriggerType: trigger, NextRunAt: due})
		s := New(Options{Rules: rules, Runs: &automationRunRepo{}})
		s.runningRuleID = 99
		s.scheduleOnce(t.Context())
		stored, err := rules.Get(t.Context(), 1)
		if err != nil || !stored.NextRunAt.Equal(due) || len(s.pendingRuns) != 0 {
			t.Errorf("事件规则 %s 不应被定时器推进或入队：%+v，%v", trigger, stored, err)
		}
	}
}
