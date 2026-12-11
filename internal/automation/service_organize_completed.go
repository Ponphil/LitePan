package automation

import (
	"context"

	"litepan/internal/domain"
	"litepan/internal/eventbus"
)

func (s *Service) onOrganizeCompleted(ctx context.Context, event eventbus.MediaOrganizeCompleted) {
	if s.rules == nil {
		return
	}
	rows, err := s.rules.List(ctx, false)
	if err != nil {
		s.log.Warn("读取整理完成触发列表失败", "err", err)
		return
	}
	for _, row := range rows {
		if matchesOrganizeCompleted(row, event) {
			s.enqueueRun(queuedRun{ruleID: row.ID, triggerSource: domain.AutomationTriggerOrganizeCompleted, organize: &event}, true)
		}
	}
}

func matchesOrganizeCompleted(rule *domain.AutomationRule, event eventbus.MediaOrganizeCompleted) bool {
	if event.TaskID == "" || rule == nil || rule.Status != domain.AutomationStatusRunning ||
		rule.TriggerType != domain.AutomationTriggerOrganizeCompleted {
		return false
	}
	params := parseOrganizeActionParams(decodeMap(rule.TriggerConfig))
	return params.taskID == event.TaskID && evaluateOrganizeAction(event.Summary, params.maxRiskPercent, true).success
}
