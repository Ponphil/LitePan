package automation

import (
	"context"
	"slices"
	"strings"
	"testing"

	"litepan/internal/domain"
	"litepan/internal/strmscrape"
)

type recordedNotice struct {
	level, category, title, message string
	accountID, refID                int64
}

type stubNotifier struct {
	items []recordedNotice
}

func (s *stubNotifier) Notify(_ context.Context, level, category, title, message string, accountID, refID int64) {
	s.items = append(s.items, recordedNotice{
		level: level, category: category, title: title, message: message, accountID: accountID, refID: refID,
	})
}

func TestRunNotifySummarizesPreviousSteps(t *testing.T) {
	notifier := &stubNotifier{}
	svc := New(Options{Notifier: notifier})
	rule := &domain.AutomationRule{ID: 42, Name: "夜间剧集同步"}

	// 1. 全部成功 → success
	res := svc.runNotify(context.Background(), rule, notifyActionParams{message: "日常同步"}, []runStep{
		{Name: "STRM 任务", actionResult: actionResult{Status: domain.AutomationRunSuccess, Success: true, Message: "新增 3 个"}},
		{Name: "Emby/JF 扫库", actionResult: actionResult{Status: domain.AutomationRunSuccess, Success: true, Message: "已触发"}},
	})
	if !res.Success || len(notifier.items) != 1 {
		t.Fatalf("通知执行异常: res=%+v items=%+v", res, notifier.items)
	}
	got := notifier.items[0]
	if got.level != "success" || got.category != domain.NotificationCategoryAutomation || got.refID != 42 {
		t.Fatalf("通知元数据不符: %+v", got)
	}
	if !strings.Contains(got.title, "夜间剧集同步") || !strings.Contains(got.message, "✅ STRM 任务：新增 3 个") || !strings.Contains(got.message, "日常同步") {
		t.Fatalf("通知正文不符: %+v", got)
	}

	// 2. 前置有失败 → error + 自定义标题
	res = svc.runNotify(context.Background(), rule, notifyActionParams{title: "同步异常提醒"}, []runStep{
		{Name: "目录整理", actionResult: actionResult{Status: domain.AutomationRunFailed, Success: false, Message: "高风险终止"}},
	})
	if !res.Success || len(notifier.items) != 2 {
		t.Fatalf("失败汇总通知异常: res=%+v", res)
	}
	got2 := notifier.items[1]
	if got2.level != "error" || got2.title != "同步异常提醒" || !strings.Contains(got2.message, "❌ 目录整理：高风险终止") {
		t.Fatalf("失败汇总内容不符: %+v", got2)
	}
}

func TestNotifyKeepsPreviousBusinessResult(t *testing.T) {
	for _, tc := range []struct {
		name, condition string
		failed          int
		level, status   string
		nextTask        int64
	}{
		{"失败默认通知", "", 2, "error", "failed", 3},
		{"成功默认通知", "", 0, "success", "success", 2},
		{"部分完成按原策略继续", "", 1, "warning", "partial", 2},
		{"失败时通知", "prev_failed", 2, "error", "failed", 3},
		{"仅成功时通知", "prev_success", 2, "", "failed", 3},
		{"成功时跳过失败通知", "prev_failed", 0, "", "success", 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tasks := newStrmTaskRepo(&domain.StrmTask{ID: 1}, &domain.StrmTask{ID: 2}, &domain.StrmTask{ID: 3})
			runner := &fakeStrmScrapeRunner{progresses: map[int64]strmscrape.Progress{
				1: {Total: 2, Done: 2, Failed: tc.failed}, 2: {Total: 1, Done: 1}, 3: {Total: 1, Done: 1},
			}}
			rule := &domain.AutomationRule{ID: 1}
			runs, notifier := &automationRunRepo{}, &stubNotifier{}
			svc := New(Options{Rules: newAutomationRuleRepo(rule), Runs: runs, Notifier: notifier, Strm: newTestStrmService(t, tasks)})
			svc.strmScrape = runner
			input := runtimeRule(1)
			input.Actions = []RuleAction{
				{Type: domain.AutomationActionStrmScrape, Params: map[string]any{"task_id": 1}},
				{Type: domain.AutomationActionNotify, Condition: tc.condition},
				{Type: domain.AutomationActionStrmScrape, Condition: "prev_success", Params: map[string]any{"task_id": 2}},
				{Type: domain.AutomationActionStrmScrape, Condition: "prev_failed", Params: map[string]any{"task_id": 3}},
			}
			in, err := svc.normalizeInput(t.Context(), input)
			if err != nil {
				t.Fatal(err)
			}
			rule.Actions = mustJSON(in.Actions)
			svc.runRule(queuedRun{ruleID: rule.ID, triggerSource: "manual"})
			if got := runner.requestTaskIDs(); !slices.Equal(got, []int64{1, tc.nextTask}) || runs.runs[1].Status != tc.status {
				t.Fatalf("实际执行任务 %v，联动结果 %s", got, runs.runs[1].Status)
			}
			if tc.level == "" {
				if len(notifier.items) != 0 {
					t.Fatal("不满足手动选择的条件时不应生成通知")
				}
			} else if len(notifier.items) != 1 || notifier.items[0].level != tc.level {
				t.Fatalf("期望一条 %s 通知，实际 %+v", tc.level, notifier.items)
			}
		})
	}
}

func TestValidateRuleNotifyAction(t *testing.T) {
	svc := New(Options{})
	valid := svc.validateRule(context.Background(), []RuleAction{
		{Type: domain.AutomationActionNotify, Params: map[string]any{"title": "完成", "message": "已同步"}},
	}, nil, domain.AutomationTriggerDaily)
	if !valid.OK {
		t.Fatalf("合法 notify 动作应通过校验: %+v", valid)
	}

	tooLong := svc.validateRule(context.Background(), []RuleAction{
		{Type: domain.AutomationActionNotify, Params: map[string]any{"title": strings.Repeat("a", 121)}},
	}, nil, domain.AutomationTriggerDaily)
	if tooLong.OK {
		t.Fatal("超长标题应校验失败")
	}
}
