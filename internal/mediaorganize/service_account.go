package mediaorganize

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
		if _, err := s.DeleteTask(ctx, task.ID); err != nil {
			return removed, err
		}
		removed++
	}
	return removed, nil
}

// CleanupDeletedAccountTasks 按删除前快照清理已随账号删除的整理任务计划文件和日志。
func (s *Service) CleanupDeletedAccountTasks(taskIDs []string) error {
	if s == nil {
		return nil
	}
	var errs []error
	for _, id := range taskIDs {
		s.RequestStop(id)
		if err := s.deletePlanFile(id); err != nil {
			errs = append(errs, err)
		}
		s.clearLogs(id)
		s.mu.Lock()
		delete(s.taskProgress, id)
		s.mu.Unlock()
	}
	return errors.Join(errs...)
}
