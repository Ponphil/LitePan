package domain

import "context"

// 仅用于同步账单，不是可提交的任务扫描模式。
const StrmRunModeCurrentDirectory = "current_directory"

type StrmRunSource string

const (
	StrmRunScheduled  StrmRunSource = "scheduled"
	StrmRunManual     StrmRunSource = "manual"
	StrmRunAutomation StrmRunSource = "automation"
)

type StrmRunAction string

const (
	StrmRunCreated   StrmRunAction = "created"
	StrmRunUpdated   StrmRunAction = "updated"
	StrmRunRemoved   StrmRunAction = "removed"
	StrmRunUploaded  StrmRunAction = "uploaded"
	StrmRunFailed    StrmRunAction = "failed"
	StrmRunProtected StrmRunAction = "protected"
)

type StrmRun struct {
	ID         int64         `json:"id"`
	Source     StrmRunSource `json:"source"`
	Mode       string        `json:"mode"`
	ScanMode   string        `json:"scan_mode"`
	Status     string        `json:"status"`
	StartedAt  string        `json:"started_at"`
	FinishedAt string        `json:"finished_at,omitempty"`
	Reason     string        `json:"reason,omitempty"`
	Scanned    int64         `json:"scanned"`
}

type StrmRunEntry struct {
	ID           int64         `json:"id,omitempty"`
	Action       StrmRunAction `json:"action"`
	Kind         string        `json:"kind"`
	Path         string        `json:"path"`
	PreviousPath string        `json:"previous_path,omitempty"`
	Reason       string        `json:"reason,omitempty"`
}

type StrmRunPage struct {
	Counts    map[StrmRunAction]int64 `json:"counts"`
	Items     []StrmRunEntry          `json:"items"`
	NextAfter int64                   `json:"next_after,omitempty"`
}

type StrmRunRepository interface {
	Begin(ctx context.Context, taskID int64, run StrmRun) (int64, error)
	Append(ctx context.Context, runID int64, entries []StrmRunEntry) error
	Finish(ctx context.Context, taskID int64, run StrmRun) error
	Recover(ctx context.Context) error
	List(ctx context.Context, taskID int64) ([]StrmRun, error)
	Entries(ctx context.Context, taskID, runID int64, action StrmRunAction, after int64) (StrmRunPage, error)
}
