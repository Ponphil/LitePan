package strm

import (
	"context"
	"errors"
)

func (s *Service) RemoveTasksByAccount(ctx context.Context, accountID int64) (int, error) {
	if s == nil || s.repo == nil || accountID <= 0 {
		return 0, nil
	}
	tasks, err := s.repo.ListByAccount(ctx, accountID)
	if err != nil {
		return 0, err
	}
	removed := 0
	for _, task := range tasks {
		if task == nil {
			continue
		}
		if err := s.DeleteTask(ctx, task.ID, false); err != nil {
			return removed, err
		}
		removed++
	}
	s.mu.Lock()
	delete(s.dirtyAccounts, accountID)
	s.mu.Unlock()
	return removed, nil
}

// CleanupDeletedAccountTasks 清理已被批量删库的账号任务留下的索引和运行态。
// 数据库行可能已由账号删除事务级联删掉，所以按删除前快照 taskID 传入。
func (s *Service) CleanupDeletedAccountTasks(accountID int64, taskIDs []int64) error {
	if s == nil || accountID <= 0 {
		return nil
	}
	var errs []error
	for _, id := range taskIDs {
		if err := removeStrmScrapeIndex(s.dataDir, id); err != nil {
			errs = append(errs, err)
		}
		s.mu.Lock()
		if cancel := s.taskCancels[id]; cancel != nil {
			cancel()
		}
		s.clearTaskRunState(id, accountID)
		s.mu.Unlock()
		s.endLiveScan(id)
	}
	s.mu.Lock()
	delete(s.dirtyAccounts, accountID)
	s.mu.Unlock()
	return errors.Join(errs...)
}
