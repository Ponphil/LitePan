package plugin

import (
	"context"
	"slices"
	"time"

	"litepan/internal/domain"
)

type notificationSinkTarget struct {
	pluginID    string
	deliverTool string
}

// NotificationSinks 列出当前所有已启用且具备 notifications.sink 能力的插件。
func (s *Service) notificationSinkTargets() []notificationSinkTarget {
	if s == nil {
		return nil
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	var targets []notificationSinkTarget
	for _, record := range s.installs {
		sink := record.Manifest.NotificationSink
		if sink == nil || sink.DeliverTool == "" || s.checkAccess(record) != nil {
			continue
		}
		if !slices.Contains(record.Manifest.Permissions, "notifications.sink") {
			continue
		}
		targets = append(targets, notificationSinkTarget{
			pluginID:    record.Manifest.ID,
			deliverTool: sink.DeliverTool,
		})
	}
	return targets
}

// DeliverNotification 将通知事件分发给所有已启用的通知插件；单个插件失败不影响其他插件。
func (s *Service) DeliverNotification(ctx context.Context, event domain.NotificationDelivery) {
	targets := s.notificationSinkTargets()
	if len(targets) == 0 {
		return
	}
	createdAt := event.CreatedAt
	if createdAt.IsZero() {
		createdAt = time.Now()
	}
	input := map[string]any{
		"event":        event.Event,
		"level":        event.Level,
		"category":     event.Category,
		"title":        event.Title,
		"message":      event.Message,
		"account_id":   event.AccountID,
		"account_name": event.AccountName,
		"ref_id":       event.RefID,
		"task_id":      event.TaskID,
		"created_at":   createdAt.UTC().Format(time.RFC3339),
	}
	for _, target := range targets {
		if ctx.Err() != nil {
			return
		}
		res, err := s.RunTool(ctx, target.pluginID, target.deliverTool, input)
		if err != nil {
			if s.log != nil {
				s.log.Warn("通知插件投递失败", "plugin_id", target.pluginID, "title", event.Title, "err", err)
			}
			continue
		}
		if s.log != nil && (!res.OK || len(res.Notes) > 0) {
			s.log.Warn("通知插件投递异常", "plugin_id", target.pluginID, "title", event.Title, "summary", res.Summary, "notes", res.Notes)
		}
	}
}
