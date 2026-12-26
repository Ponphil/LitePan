package strm

import (
	"context"

	"litepan/internal/domain"
	"litepan/internal/eventbus"
)

// publishStrmUpdated 发布 STRM 新增/更新事件。自动联动执行 STRM 任务后同样会发布，
// 规则保存时会禁止“STRM 更新触发 + STRM 执行动作”，避免自循环。
func (s *Service) publishStrmUpdated(task *domain.StrmTask, result ScanResult, source domain.StrmRunSource) {
	if s == nil || s.bus == nil || task == nil {
		return
	}
	if result.StrmGeneratedCount <= 0 && result.StrmUpdatedCount <= 0 {
		return
	}
	s.bus.Publish(context.Background(), eventbus.StrmUpdated{
		TaskID:         task.ID,
		TaskName:       task.Name,
		AccountID:      task.AccountID,
		GeneratedCount: result.StrmGeneratedCount,
		UpdatedCount:   result.StrmUpdatedCount,
		RemovedCount:   result.RemovedCount,
		Source:         string(source),
	})
}
