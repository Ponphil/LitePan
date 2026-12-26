package cacheretention

import "context"

func (s *Service) RemoveTasksByAccount(ctx context.Context, accountID int64) (int, error) {
	if s == nil || s.repo == nil || accountID <= 0 {
		return 0, nil
	}
	tasks, err := s.repo.List(ctx)
	if err != nil {
		return 0, err
	}
	removed := 0
	for _, task := range tasks {
		if task == nil || task.AccountID != accountID {
			continue
		}
		if err := s.DeleteTask(ctx, task.ID); err != nil {
			return removed, err
		}
		removed++
	}
	return removed, nil
}

// CleanupDeletedAccountTasks 清理已随账号删除任务的调度和运行态快照。
func (s *Service) CleanupDeletedAccountTasks(taskIDs []int64) {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, id := range taskIDs {
		s.forceStopLocked(id)
		delete(s.nextRun, id)
		delete(s.pendingRun, id)
		delete(s.liveStats, id)
	}
}
