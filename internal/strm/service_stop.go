package strm

import (
	"context"
	"errors"
	"fmt"

	"litepan/internal/domain"
)

func (s *Service) ForceStopTask(ctx context.Context, id int64) (bool, error) {
	if s == nil {
		return false, nil
	}
	s.mu.Lock()
	running := s.running[id]
	cancel := s.taskCancels[id]
	s.mu.Unlock()
	if !running {
		s.mu.Lock()
		delete(s.waitingRuns, id)
		delete(s.pendingRun, id)
		s.mu.Unlock()
		return false, nil
	}
	if cancel != nil {
		cancel()
	}
	s.mu.Lock()
	delete(s.waitingRuns, id)
	delete(s.pendingRun, id)
	s.markInternalMutationLocked(id)
	s.mu.Unlock()
	return true, nil
}

func (s *Service) clearTaskRunState(taskID int64, accountID int64) {
	wasRunning := s.running[taskID]
	delete(s.waitingRuns, taskID)
	delete(s.running, taskID)
	delete(s.taskCancels, taskID)
	delete(s.pendingRun, taskID)
	s.markInternalMutationLocked(taskID)
	if wasRunning && accountID > 0 {
		delete(s.runningAccounts, accountID)
	}
}

func scanPatchAfterRun(err error, result ScanResult) domain.StrmScanPatch {
	patch := domain.StrmScanPatch{
		ScannedCount:   result.ScannedCount,
		GeneratedCount: result.GeneratedCount,
		UpdatedCount:   result.UpdatedCount,
		RemovedCount:   result.RemovedCount,
		LastScanStatus: "ok",
		Status:         domain.StrmStatusActive,
	}
	switch {
	case errors.Is(err, context.Canceled):
		patch.LastScanStatus = "stopped"
	case err != nil:
		patch.LastScanStatus = "failed"
		patch.ErrorMessage = err.Error()
	case result.Protected:
		patch.LastScanStatus = "protected"
		patch.ErrorMessage = result.ProtectReason
	case len(result.Failures) > 0:
		patch.LastScanStatus = "partial"
		patch.ErrorMessage = fmt.Sprintf("%d 项未成功处理", len(result.Failures))
	}
	return patch
}
