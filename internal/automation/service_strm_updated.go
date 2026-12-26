package automation

import (
	"context"

	"litepan/internal/domain"
	"litepan/internal/eventbus"
)

func (s *Service) onStrmUpdated(ctx context.Context, event eventbus.StrmUpdated) {
	if s == nil || s.rules == nil {
		return
	}
	rows, err := s.rules.List(ctx, false)
	if err != nil {
		s.log.Warn("读取 STRM 更新触发列表失败", "err", err)
		return
	}
	for _, row := range rows {
		if matchesStrmUpdated(row, event) {
			// STRM 更新每次已完成的内容生成都是独立变化，不按 pending 去重；忙碌时按顺序排队。
			s.enqueueRun(queuedRun{ruleID: row.ID, triggerSource: domain.AutomationTriggerStrmUpdated, strmUpdated: &event}, false)
		}
	}
}

func matchesStrmUpdated(rule *domain.AutomationRule, event eventbus.StrmUpdated) bool {
	if rule == nil || rule.Status != domain.AutomationStatusRunning ||
		rule.TriggerType != domain.AutomationTriggerStrmUpdated || event.TaskID <= 0 {
		return false
	}
	return event.GeneratedCount > 0 || event.UpdatedCount > 0
}
