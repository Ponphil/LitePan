package strm

import (
	"context"
	"errors"
	"sort"
	"time"

	"litepan/internal/auth"
	"litepan/internal/domain"
	"litepan/internal/driver"
	"litepan/internal/settings"
)

func (s *Service) scheduleOnce(ctx context.Context) {
	if s.StartupRemaining() > 0 {
		return
	}
	tasks, err := s.repo.List(ctx)
	if err != nil {
		s.log.Warn("读取 STRM 调度列表失败", "err", err)
		return
	}
	for _, task := range s.queuedTasks(tasks, time.Now()) {
		s.runTaskAsync(task)
	}
}

type queuedRun struct {
	accountID int64
	order     uint64
}

type pendingScan struct {
	mode   string
	source domain.StrmRunSource
}

// StrmRunOutcome 是一次执行的内存结果，不受任务状态落库失败影响。
type StrmRunOutcome struct {
	Success        bool
	LastScanStatus string
	ErrorMessage   string
}

func strmRunOutcomeFromPatch(patch domain.StrmScanPatch) StrmRunOutcome {
	return StrmRunOutcome{
		Success:        patch.LastScanStatus == "ok" || patch.LastScanStatus == "partial" || patch.LastScanStatus == "protected",
		LastScanStatus: patch.LastScanStatus,
		ErrorMessage:   patch.ErrorMessage,
	}
}

// 已到期的任务保留排队顺序，完成后再次到期只能排到队尾。
func (s *Service) enqueueRunLocked(task *domain.StrmTask) {
	if s.running[task.ID] {
		return
	}
	if s.waitingRuns == nil {
		s.waitingRuns = make(map[int64]queuedRun)
	}
	if _, exists := s.waitingRuns[task.ID]; !exists {
		s.nextRunOrder++
		s.waitingRuns[task.ID] = queuedRun{accountID: task.AccountID, order: s.nextRunOrder}
	}
}

func (s *Service) queuedTasks(tasks []*domain.StrmTask, now time.Time) []*domain.StrmTask {
	s.mu.Lock()
	defer s.mu.Unlock()
	eligible := make(map[int64]*domain.StrmTask)
	for _, task := range tasks {
		if task.Status != domain.StrmStatusActive || s.running[task.ID] {
			continue
		}
		_, pending := s.pendingRun[task.ID]
		if !ShouldAutoSchedule(task) && !pending {
			continue
		}
		if !pending && !IsInTimeWindow(task, now) {
			continue
		}
		_, queued := s.waitingRuns[task.ID]
		if !pending && !queued && !s.dirtyAccounts[task.AccountID] && !task.LastScan.IsZero() && now.Sub(task.LastScan) < time.Duration(s.effectiveScanIntervalMinutes())*time.Minute {
			continue
		}
		s.enqueueRunLocked(task)
		eligible[task.ID] = task
	}
	clear(s.dirtyAccounts)
	result := make([]*domain.StrmTask, 0, len(eligible))
	for id := range s.waitingRuns {
		if task, ok := eligible[id]; ok {
			result = append(result, task)
		} else {
			delete(s.waitingRuns, id)
			delete(s.pendingRun, id)
		}
	}
	sort.Slice(result, func(i, j int) bool { return s.waitingRuns[result[i].ID].order < s.waitingRuns[result[j].ID].order })
	return result
}

func (s *Service) runTaskAsync(task *domain.StrmTask) {
	if s.StartupRemaining() > 0 {
		return
	}
	if s.isOrganizeBusy(task.AccountID) {
		return
	}
	if s.isRetentionBusy(task.AccountID) {
		return
	}
	releaseFiles, ok := s.TryBeginTaskFileOperation(task.ID)
	if !ok {
		return
	}
	if !task.InitialScanDone {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		current, err := s.repo.Get(ctx, task.ID)
		cancel()
		if err != nil {
			releaseFiles()
			s.log.Warn("读取 STRM 首扫状态失败", "task_id", task.ID, "err", err)
			return
		}
		task = current
	}
	taskConcurrency := s.settings.Int(settings.KeyStrmTaskConcurrency)
	s.mu.Lock()
	if !s.canStartTaskLocked(task, taskConcurrency) {
		s.mu.Unlock()
		releaseFiles()
		return
	}
	s.running[task.ID] = true
	delete(s.waitingRuns, task.ID)
	if task.AccountID > 0 {
		s.runningAccounts[task.AccountID] = struct{}{}
	}
	runCtx, cancel := taskRunContext(s.appCtx)
	s.taskCancels[task.ID] = cancel
	request, pending := s.pendingRun[task.ID]
	if !pending {
		request = pendingScan{mode: domain.StrmRunModeAuto, source: domain.StrmRunScheduled}
	}
	runMode := request.mode
	s.mu.Unlock()
	s.log.Info("strm 任务开始执行",
		"task_id", task.ID,
		"task_name", task.Name,
		"account_id", task.AccountID,
		"parent_id", task.ParentID,
		"run_mode", runMode,
	)

	go func() {
		var outcome StrmRunOutcome
		var afterRelease func()
		defer func() {
			releaseFiles()
			if afterRelease != nil {
				afterRelease()
			}
		}()
		defer func() {
			s.mu.Lock()
			s.clearTaskRunState(task.ID, task.AccountID)
			if s.runCompleted == nil {
				s.runCompleted = make(map[int64]uint64)
			}
			s.runCompleted[task.ID]++
			if s.runOutcomes == nil {
				s.runOutcomes = make(map[int64]StrmRunOutcome)
			}
			s.runOutcomes[task.ID] = outcome
			s.mu.Unlock()
		}()
		defer cancel()
		ctx := driver.WithExtraAPIDelay(runCtx, task.ApiInterval)
		reportProgress := s.beginLiveScan(task.ID)
		defer s.endLiveScan(task.ID)
		audit := s.beginScanAudit(task, request)
		var recordChange scanChangeRecorder
		if audit != nil {
			recordChange = audit.record
		}

		_ = s.updateScanPersist(task.ID, domain.StrmScanPatch{
			Status: domain.StrmStatusRunning,
		})
		token, err := s.ensureToken(ctx)
		if err != nil {
			audit.finish(scanPatchAfterRun(err, ScanResult{}), nil)
			s.log.Error("STRM 任务令牌准备失败",
				"task_id", task.ID,
				"task_name", task.Name,
				"account_id", task.AccountID,
				"error", err.Error(),
			)
			if auth.IsAuthError(err) {
				if pauseErr := s.PauseTask(ctx, task.ID, domain.PauseReasonAuthFailure, err.Error()); pauseErr != nil {
					s.log.Warn("STRM 任务暂停状态保存失败", "task_id", task.ID, "error", pauseErr)
				}
			} else {
				_, _ = s.finalizeScanPersist(task.ID, domain.StrmScanPatch{
					Status:         domain.StrmStatusActive,
					ErrorMessage:   err.Error(),
					LastScan:       time.Now(),
					LastScanStatus: "failed",
				})
			}
			outcome = StrmRunOutcome{LastScanStatus: "failed", ErrorMessage: err.Error()}
			return
		}
		result, err := ScanTask(ctx, task, ScanDeps{
			Files:          s.files,
			Branches:       s.branches,
			DirCache:       s.dirCache,
			Playback:       s.playback,
			StrmDir:        s.strmDir,
			BaseURL:        s.scanBaseURL(),
			Token:          token,
			isRetiredToken: s.settings.IsRetiredStrmToken,
			SignEnabled:    s.settings.Bool(settings.KeyStrmSignatureEnabled),
			Secret:         s.secret,
			Settings:       s.scanSettings(),
			Log:            s.log,
			OnProgress:     reportProgress,
			recordChange:   recordChange,
			forceFullScope: !task.InitialScanDone && runMode == domain.StrmRunModeAuto,
		}, runMode)
		patch := scanPatchAfterRun(err, result)
		audit.finish(patch, result.Failures)
		patch.LastScan = time.Now()
		patch.InitialScanDone = !task.InitialScanDone && result.fullScope &&
			patch.LastScanStatus == "ok" && ctx.Err() == nil
		outcome = strmRunOutcomeFromPatch(patch)
		if err != nil && !errors.Is(err, context.Canceled) {
			s.log.Error("STRM 任务执行失败",
				"task_id", task.ID,
				"task_name", task.Name,
				"account_id", task.AccountID,
				"parent_id", task.ParentID,
				"error", err.Error(),
			)
			if auth.IsAuthError(err) {
				if pauseErr := s.PauseTask(ctx, task.ID, domain.PauseReasonAuthFailure, err.Error()); pauseErr != nil {
					s.log.Warn("STRM 任务暂停状态保存失败", "task_id", task.ID, "error", pauseErr)
				}
				return
			}
		} else if errors.Is(err, context.Canceled) {
			s.log.Info("STRM 任务已停止", "task_id", task.ID)
		} else {
			s.log.Info("strm 任务执行完成",
				"task_id", task.ID,
				"task_name", task.Name,
				"scanned", result.ScannedCount,
				"generated", result.GeneratedCount,
				"updated", result.UpdatedCount,
				"removed", result.RemovedCount,
				"failures", len(result.Failures),
			)
		}
		paused, persistErr := s.finalizeScanPersist(task.ID, patch)
		if persistErr != nil {
			s.log.Warn("更新 STRM 扫描状态失败", "task_id", task.ID, "err", persistErr)
		} else if paused {
			outcome.Success = false
		}
		if err == nil || errors.Is(err, context.Canceled) {
			s.notifyScanFailures(task, result.Failures)
			if err == nil && result.Protected {
				s.notifyScanProtected(task, result.ProtectReason)
			}
		}
		if err == nil && !paused && (result.GeneratedCount > 0 || result.UpdatedCount > 0) {
			// 发布事件前先让本次任务的文件锁释放，避免关联动作立即刮削触发任务时被拒绝。
			afterRelease = func() { s.publishStrmUpdated(task, result, request.source) }
		}
	}()
}

func (s *Service) TaskRunOutcome(taskID int64) (completed uint64, active bool, outcome StrmRunOutcome, ok bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, pending := s.pendingRun[taskID]
	_, waiting := s.waitingRuns[taskID]
	outcome, ok = s.runOutcomes[taskID]
	return s.runCompleted[taskID], s.running[taskID] || pending || waiting, outcome, ok
}

func (s *Service) canStartTaskLocked(task *domain.StrmTask, taskConcurrency int) bool {
	if task == nil || s.running[task.ID] || len(s.running) >= taskConcurrency {
		return false
	}
	if current, queued := s.waitingRuns[task.ID]; queued {
		for _, waiting := range s.waitingRuns {
			if waiting.accountID == task.AccountID && waiting.order < current.order {
				return false
			}
		}
	}
	_, accountRunning := s.runningAccounts[task.AccountID]
	return task.AccountID <= 0 || !accountRunning
}

func taskRunContext(parent context.Context) (context.Context, context.CancelFunc) {
	if parent == nil {
		parent = context.Background()
	}
	return context.WithCancel(parent)
}

func (s *Service) updateScanPersist(taskID int64, patch domain.StrmScanPatch) error {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	return s.repo.UpdateScan(ctx, taskID, patch)
}

func (s *Service) finalizeScanPersist(taskID int64, patch domain.StrmScanPatch) (bool, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	task, err := s.repo.Get(ctx, taskID)
	if err != nil {
		return false, err
	}
	paused := false
	if task.Status == domain.StrmStatusPaused {
		paused = true
		patch.Status = task.Status
		patch.PausedReason = task.PausedReason
		if patch.ErrorMessage == "" {
			patch.ErrorMessage = task.ErrorMessage
		}
	}
	return paused, s.repo.UpdateScan(ctx, taskID, patch)
}
