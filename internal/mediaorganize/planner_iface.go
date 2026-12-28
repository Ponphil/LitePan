package mediaorganize

import (
	"context"

	"litepan/internal/domain"
)

type PlannerHooks struct {
	Log       func(string)
	CheckStop func() error
	Progress  func(map[string]any)
}

type PlannerBuilder interface {
	Build(ctx context.Context, taskID string, task *domain.MediaOrganizeTask, cfg map[string]any, settings map[string]any, hooks PlannerHooks) (*Plan, error)
}
