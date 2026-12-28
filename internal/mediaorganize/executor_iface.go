package mediaorganize

import "context"

type ExecutorHooks struct {
	Log       func(string)
	CheckStop func() error
}

type ExecutorApplier interface {
	Apply(ctx context.Context, plan *Plan, taskID string, accountID int64, cfg map[string]any, settings map[string]any, hooks ExecutorHooks) error
}
