package strm

import (
	"context"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"litepan/internal/domain"
)

const strmAuditBatchSize = 128

var auditURLPattern = regexp.MustCompile(`(?i)(https?://|/api/strm/(?:play|path)/)[^\s"'<>]+`)

type scanChangeRecorder func(domain.StrmRunEntry)

func (record scanChangeRecorder) add(action domain.StrmRunAction, kind, path, reason string) {
	if record != nil {
		record(domain.StrmRunEntry{Action: action, Kind: kind, Path: filepath.ToSlash(path), Reason: reason})
	}
}

type scanAudit struct {
	service *Service
	taskID  int64
	run     domain.StrmRun

	mu      sync.Mutex
	pending []domain.StrmRunEntry
	lost    bool
}

func (s *Service) beginScanAudit(task *domain.StrmTask, request pendingScan) *scanAudit {
	if s.runs == nil || !task.InitialScanDone {
		return nil
	}
	mode := domain.StrmRunModeFull
	switch {
	case request.mode == domain.StrmRunModeCurrentDirectory:
		mode = domain.StrmRunModeCurrentDirectory
	case useBranchScan(request.mode, task):
		mode = domain.StrmRunModeBranch
	}
	run := domain.StrmRun{
		Source: request.source, Mode: mode, ScanMode: task.ScanMode,
		StartedAt: time.Now().UTC().Format(time.RFC3339),
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	id, err := s.runs.Begin(ctx, task.ID, run)
	if err != nil {
		s.log.Warn("创建 STRM 同步账单失败", "task_id", task.ID, "err", err)
		return nil
	}
	run.ID = id
	return &scanAudit{service: s, taskID: task.ID, run: run}
}

func strmAuditReason(value string) string {
	value = auditURLPattern.ReplaceAllString(value, "[链接已隐藏]")
	runes := []rune(strings.TrimSpace(value))
	if len(runes) > 500 {
		return string(runes[:500]) + "…"
	}
	return string(runes)
}

func (a *scanAudit) record(entry domain.StrmRunEntry) {
	entry.Reason = strmAuditReason(entry.Reason)
	a.mu.Lock()
	defer a.mu.Unlock()
	a.pending = append(a.pending, entry)
	if len(a.pending) >= strmAuditBatchSize {
		a.flush()
	}
}

func (a *scanAudit) flush() {
	if len(a.pending) == 0 {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := a.service.runs.Append(ctx, a.run.ID, a.pending); err != nil {
		a.lost = true
		a.service.log.Warn("写入 STRM 同步账单明细失败", "task_id", a.taskID, "run_id", a.run.ID, "err", err)
	}
	a.pending = a.pending[:0]
}

func (a *scanAudit) finish(patch domain.StrmScanPatch, failures []ScanFailure) {
	if a == nil {
		return
	}
	for _, failure := range failures {
		scanChangeRecorder(a.record).add(domain.StrmRunFailed, string(failure.Kind), failure.Path, failure.Reason)
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	a.flush()
	a.run.Status = patch.LastScanStatus
	a.run.Reason = strmAuditReason(patch.ErrorMessage)
	if a.lost {
		a.run.Reason = strings.TrimPrefix(a.run.Reason+" · 账单部分明细未能保存", " · ")
	}
	a.run.FinishedAt = time.Now().UTC().Format(time.RFC3339)
	a.run.Scanned = patch.ScannedCount
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := a.service.runs.Finish(ctx, a.taskID, a.run); err != nil {
		a.service.log.Warn("结束 STRM 同步账单失败", "task_id", a.taskID, "run_id", a.run.ID, "err", err)
	}
}

func (s *Service) ListRunHistory(ctx context.Context, taskID int64) ([]domain.StrmRun, error) {
	if s.runs == nil {
		return nil, domain.Errorf(domain.CodeInternal, "STRM 同步账单不可用")
	}
	if _, err := s.repo.Get(ctx, taskID); err != nil {
		return nil, err
	}
	return s.runs.List(ctx, taskID)
}

func (s *Service) ListRunEntries(ctx context.Context, taskID, runID int64, action domain.StrmRunAction, after int64) (domain.StrmRunPage, error) {
	if s.runs == nil {
		return domain.StrmRunPage{}, domain.Errorf(domain.CodeInternal, "STRM 同步账单不可用")
	}
	return s.runs.Entries(ctx, taskID, runID, action, after)
}
