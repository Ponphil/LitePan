package automation

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"litepan/internal/domain"
	"litepan/internal/eventbus"
)

func TestStrmUpdatedTriggerQueuesEachCompletion(t *testing.T) {
	t.Parallel()

	rule := &domain.AutomationRule{
		ID:            22,
		Name:          "STRM 更新后补媒体信息",
		TriggerType:   domain.AutomationTriggerStrmUpdated,
		TriggerConfig: []byte("{}"),
		Actions:       []byte("[]"),
		Status:        domain.AutomationStatusRunning,
	}
	for _, tt := range []struct {
		name      string
		runningID int64
	}{
		{"其他规则执行中", 99},
		{"当前规则执行中", rule.ID},
	} {
		t.Run(tt.name, func(t *testing.T) {
			service := New(Options{Rules: newAutomationRuleRepo(rule), Runs: &automationRunRepo{}})
			service.runningRuleID = tt.runningID
			first := eventbus.StrmUpdated{TaskID: 7, TaskName: "电影", GeneratedCount: 1}
			second := eventbus.StrmUpdated{TaskID: 8, TaskName: "剧集", UpdatedCount: 2}

			service.onStrmUpdated(context.Background(), first)
			service.onStrmUpdated(context.Background(), second)

			if got := len(service.pendingRuns); got != 2 {
				t.Fatalf("每次 STRM 更新都应分别排队，实际 %d 个", got)
			}
			if queued := service.pendingRuns[0]; queued.ruleID != rule.ID ||
				queued.triggerSource != domain.AutomationTriggerStrmUpdated || queued.strmUpdated == nil {
				t.Fatalf("排队内容不正确: %#v", queued)
			}
			if service.pendingRuns[0].strmUpdated.TaskID != 7 || service.pendingRuns[1].strmUpdated.TaskID != 8 {
				t.Fatalf("排队顺序不正确: %#v %#v", service.pendingRuns[0].strmUpdated, service.pendingRuns[1].strmUpdated)
			}
		})
	}
}

func TestMatchStrmUpdated(t *testing.T) {
	t.Parallel()

	rule := &domain.AutomationRule{
		TriggerType: domain.AutomationTriggerStrmUpdated,
		Status:      domain.AutomationStatusRunning,
	}
	tests := []struct {
		name  string
		event eventbus.StrmUpdated
		want  bool
	}{
		{"generated", eventbus.StrmUpdated{TaskID: 7, GeneratedCount: 1}, true},
		{"updated", eventbus.StrmUpdated{TaskID: 7, UpdatedCount: 2}, true},
		{"removed only", eventbus.StrmUpdated{TaskID: 7, RemovedCount: 3}, false},
		{"no change", eventbus.StrmUpdated{TaskID: 7}, false},
		{"automation source", eventbus.StrmUpdated{TaskID: 7, GeneratedCount: 1, Source: string(domain.StrmRunAutomation)}, true},
		{"missing task", eventbus.StrmUpdated{GeneratedCount: 1}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := matchesStrmUpdated(rule, tt.event); got != tt.want {
				t.Fatalf("matchesStrmUpdated() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestNormalizeStrmUpdatedTrigger(t *testing.T) {
	t.Parallel()

	service := New(Options{Rules: newAutomationRuleRepo(), Runs: &automationRunRepo{}})
	got, err := service.normalizeInput(context.Background(), RuleInput{
		Name:          "STRM 更新后补媒体信息",
		TriggerType:   domain.AutomationTriggerStrmUpdated,
		TriggerConfig: map[string]any{"time": "03:00"},
		Actions: []RuleAction{{
			Type: domain.AutomationActionDelay, Params: map[string]any{"seconds": 1},
		}},
	})
	if err != nil {
		t.Fatalf("新触发类型应通过校验：%v", err)
	}
	if got.TriggerType != domain.AutomationTriggerStrmUpdated || len(got.TriggerConfig) != 0 {
		t.Fatalf("新触发类型配置应清空，得到 %#v", got)
	}
	_, err = service.normalizeInput(context.Background(), RuleInput{
		Name:        "STRM 更新后重新扫描",
		TriggerType: domain.AutomationTriggerStrmUpdated,
		Actions: []RuleAction{{
			Type: domain.AutomationActionStrm, Params: map[string]any{"task_id": 7},
		}},
	})
	if err == nil || !strings.Contains(err.Error(), "不能再执行 STRM 任务") {
		t.Fatalf("应拒绝 STRM 更新触发后再执行 STRM 任务，得到 %v", err)
	}
}

func TestValidateRuleForTriggerShowsStrmUpdatedLoop(t *testing.T) {
	t.Parallel()

	service := New(Options{Rules: newAutomationRuleRepo(), Runs: &automationRunRepo{}})
	result, err := service.ValidateRuleForTrigger(t.Context(), domain.AutomationTriggerStrmUpdated, nil, []RuleAction{{
		Type: domain.AutomationActionStrm, Params: map[string]any{"task_id": 7},
	}})
	if err != nil {
		t.Fatalf("预览校验返回错误: %v", err)
	}
	if result.OK || len(result.Issues) != 1 {
		t.Fatalf("应返回预览问题: %+v", result)
	}
	issue := result.Issues[0]
	if issue.ActionIndex != 0 || issue.ActionType != domain.AutomationActionStrm ||
		!strings.Contains(issue.Message, "不能再执行 STRM 任务") {
		t.Fatalf("预览问题不正确: %+v", issue)
	}
	raw, err := json.Marshal(result)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), `"action_index":0`) {
		t.Fatalf("第 0 个动作的校验问题不能省略 action_index: %s", raw)
	}
}

func TestValidateRuleForTriggerAllowsStrmScrapeAllTasks(t *testing.T) {
	t.Parallel()

	service := New(Options{Rules: newAutomationRuleRepo(), Runs: &automationRunRepo{}})
	result, err := service.ValidateRuleForTrigger(t.Context(), domain.AutomationTriggerStrmUpdated, nil, []RuleAction{{
		Type: domain.AutomationActionStrmScrape, Params: map[string]any{},
	}})
	if err != nil {
		t.Fatalf("预览校验返回错误: %v", err)
	}
	if !result.OK {
		t.Fatalf("STRM 更新触发应允许默认全部STRM任务刮削: %+v", result.Issues)
	}
}
