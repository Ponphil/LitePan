package upload

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"litepan/internal/domain"
	"litepan/internal/driver"
)

func (m *Manager) Delete(ctx context.Context, taskID string, deleteUploadedFile bool) (bool, error) {
	m.mu.Lock()
	st, ok := m.tasks[taskID]
	var snapshot *Task
	if ok && deleteUploadedFile && st.Status == StatusSuccess {
		snapshot = m.snapshot(st)
	}
	m.mu.Unlock()
	if !ok {
		return false, nil
	}
	if snapshot != nil {
		if err := m.deleteUploadedFile(ctx, snapshot); err != nil {
			return true, err
		}
	}
	if err := m.removeDeletedTask(ctx, taskID); err != nil {
		return true, err
	}
	m.broadcastDeleted(taskID)
	return true, nil
}

func (m *Manager) deleteUploadedFile(ctx context.Context, st *Task) error {
	fileID, _ := st.Result["file_id"].(string)
	if strings.TrimSpace(fileID) == "" {
		return nil
	}
	parentID, _ := st.Result["parent_id"].(string)
	if parentID == "" {
		parentID = st.TargetPath
	}
	if m.files == nil {
		return domain.Errorf(domain.CodeInternal, "文件服务未就绪")
	}
	return m.files.DeleteFiles(ctx, st.AccountID, []string{fileID}, parentID)
}

type batchDeleteItem struct {
	id     string
	task   *Task
	fileID string
}

func (m *Manager) BatchDelete(ctx context.Context, taskIDs []string, deleteUploadedFile, deleteBatchRoots bool) BatchDeleteResult {
	items, missing := m.collectBatchDeleteItems(taskIDs, deleteUploadedFile)
	result := BatchDeleteResult{MissingTaskIDs: missing, FailedMessages: map[string]string{}}
	if deleteUploadedFile {
		var deletedBatches map[string]struct{}
		if deleteBatchRoots {
			deletedBatches = m.deleteSelectedBatchRoots(ctx, items, result.FailedMessages)
		}
		m.deleteSelectedUploadedFiles(ctx, items, deletedBatches, result.FailedMessages)
	}

	for _, item := range items {
		if _, failed := result.FailedMessages[item.id]; !failed {
			if err := m.removeDeletedTask(ctx, item.id); err != nil {
				result.FailedMessages[item.id] = err.Error()
			}
		}
		if _, failed := result.FailedMessages[item.id]; failed {
			result.FailedTaskIDs = append(result.FailedTaskIDs, item.id)
		} else {
			result.DeletedTaskIDs = append(result.DeletedTaskIDs, item.id)
		}
	}
	if len(result.DeletedTaskIDs) > 0 {
		m.broadcastDeleted(result.DeletedTaskIDs...)
	}
	return result
}

func (m *Manager) collectBatchDeleteItems(taskIDs []string, deleteUploadedFile bool) ([]batchDeleteItem, []string) {
	seen := make(map[string]struct{}, len(taskIDs))
	var items []batchDeleteItem
	var missing []string

	m.mu.Lock()
	defer m.mu.Unlock()
	for _, id := range taskIDs {
		id = strings.TrimSpace(id)
		if id == "" {
			continue
		}
		if _, ok := seen[id]; ok {
			continue
		}
		seen[id] = struct{}{}
		st, ok := m.tasks[id]
		if !ok {
			missing = append(missing, id)
			continue
		}
		item := batchDeleteItem{id: id}
		if deleteUploadedFile {
			item.task = m.snapshot(st)
			if item.task.Status == StatusSuccess {
				fileID, _ := item.task.Result["file_id"].(string)
				// 路径型 ID 的首尾空格属于文件名。
				if strings.TrimSpace(fileID) != "" {
					item.fileID = fileID
				}
			}
		}
		items = append(items, item)
	}
	return items, missing
}

type uploadBatchRoot struct {
	accountID int64
	id        string
	parentID  string
	name      string
}

func (m *Manager) deleteSelectedBatchRoots(ctx context.Context, items []batchDeleteItem, failed map[string]string) map[string]struct{} {
	selectedByBatch := map[string][]batchDeleteItem{}
	selectedIDs := make(map[string]struct{}, len(items))
	for _, item := range items {
		selectedIDs[item.id] = struct{}{}
		if batchID := strings.TrimSpace(item.task.BatchID); batchID != "" {
			selectedByBatch[batchID] = append(selectedByBatch[batchID], item)
		}
	}

	var incomplete map[string]struct{}
	var checkedQueueOrder, checkedTaskCount int
	batchComplete := func(batchID string) bool {
		m.mu.Lock()
		defer m.mu.Unlock()
		// 任务新增或移除后重新核对批次。网盘请求期间不占用任务锁。
		if incomplete == nil || checkedQueueOrder != m.queueOrder || checkedTaskCount != len(m.tasks) {
			incomplete = make(map[string]struct{})
			for id, task := range m.tasks {
				batch := strings.TrimSpace(task.BatchID)
				if _, candidate := selectedByBatch[batch]; !candidate {
					continue
				}
				if _, selected := selectedIDs[id]; !selected {
					incomplete[batch] = struct{}{}
				}
			}
			checkedQueueOrder, checkedTaskCount = m.queueOrder, len(m.tasks)
		}
		_, hasUnselected := incomplete[batchID]
		return !hasUnselected
	}

	deleted := map[string]struct{}{}
	for batchID, batch := range selectedByBatch {
		root, ok := ownedUploadBatchRoot(batch)
		if !ok || !batchComplete(batchID) {
			continue
		}
		if m.files == nil {
			for _, item := range batch {
				failed[item.id] = "文件服务未就绪"
			}
			continue
		}
		// 从网盘强刷确认批次根仍在指定父目录下。
		entries, err := m.files.List(ctx, root.accountID, root.parentID, true)
		if err != nil || !slices.ContainsFunc(entries, func(entry domain.FileItem) bool {
			return entry.ID == root.id && entry.IsDir && entry.Name == root.name
		}) || !batchComplete(batchID) {
			continue
		}
		if err := m.files.DeleteFiles(ctx, root.accountID, []string{root.id}, root.parentID); err != nil {
			for _, item := range batch {
				failed[item.id] = err.Error()
			}
			continue
		}
		deleted[batchID] = struct{}{}
	}
	return deleted
}

func ownedUploadBatchRoot(items []batchDeleteItem) (uploadBatchRoot, bool) {
	var root uploadBatchRoot
	for _, item := range items {
		if !isTerminalUploadStatus(item.task.Status) {
			return uploadBatchRoot{}, false
		}
		id, _ := item.task.Result["batch_root_id"].(string)
		parentID, _ := item.task.Result["batch_root_parent_id"].(string)
		owned, _ := item.task.Result["batch_root_owned"].(bool)
		current := uploadBatchRoot{
			accountID: item.task.AccountID,
			id:        id,
			parentID:  parentID,
			name:      item.task.BatchName,
		}
		if !owned || strings.TrimSpace(id) == "" || strings.TrimSpace(current.name) == "" {
			return uploadBatchRoot{}, false
		}
		if root.id != "" && root != current {
			return uploadBatchRoot{}, false
		}
		root = current
	}
	return root, root.id != ""
}

func (m *Manager) deleteSelectedUploadedFiles(ctx context.Context, items []batchDeleteItem, deletedBatches map[string]struct{}, failed map[string]string) {
	type target struct {
		accountID int64
		parentID  string
	}
	type group struct {
		target
		taskIDs []string
		fileIDs []string
	}
	groupIndex := map[target]int{}
	var groups []group
	for _, item := range items {
		if _, deleted := deletedBatches[strings.TrimSpace(item.task.BatchID)]; deleted {
			continue
		}
		if _, hasFailed := failed[item.id]; hasFailed || item.fileID == "" {
			continue
		}
		if m.files == nil {
			failed[item.id] = "文件服务未就绪"
			continue
		}
		key := target{accountID: item.task.AccountID, parentID: item.task.TargetPath}
		index, ok := groupIndex[key]
		if !ok {
			index = len(groups)
			groupIndex[key] = index
			groups = append(groups, group{target: key})
		}
		groups[index].taskIDs = append(groups[index].taskIDs, item.id)
		groups[index].fileIDs = append(groups[index].fileIDs, item.fileID)
	}
	for _, group := range groups {
		if err := m.files.DeleteFiles(ctx, group.accountID, group.fileIDs, group.parentID); err != nil {
			for _, id := range group.taskIDs {
				failed[id] = err.Error()
			}
		}
	}
}

func (m *Manager) removeDeletedTask(ctx context.Context, taskID string) error {
	if err := m.stopTaskForDelete(ctx, taskID); err != nil {
		return err
	}
	m.mu.Lock()
	live := m.tasks[taskID]
	var current *taskState
	if live != nil {
		copy := *live
		current = &copy
	}
	m.mu.Unlock()
	if current == nil {
		return domain.Errorf(domain.CodeInternal, "任务正在停止，请稍后再次删除")
	}
	if err := m.cleanupRemoteUploadState(ctx, current); err != nil {
		return fmt.Errorf("清理上传临时状态失败: %w", err)
	}
	popped := m.popTask(taskID)
	if popped == nil {
		return domain.Errorf(domain.CodeInternal, "任务正在停止，请稍后再次删除")
	}
	m.cleanupLocalSourceAfterDelete(popped)
	return nil
}

func (m *Manager) cleanupRemoteUploadState(ctx context.Context, st *taskState) error {
	if st == nil || st.remoteStateCleaned || len(st.resumeData) == 0 || m.exec == nil {
		return nil
	}
	if _, ok := st.resumeData["temp_path"]; !ok {
		return nil
	}
	err := m.exec.RunMaintenance(ctx, st.AccountID, func(drv driver.Driver) error {
		cleaner, ok := drv.(driver.UploadStateCleaner)
		if !ok {
			return nil
		}
		return cleaner.CleanupUploadState(ctx, st.resumeData)
	})
	if err != nil {
		m.log.Warn("清理上传断点临时文件失败", "task_id", st.TaskID, "err", err)
		return err
	}
	return nil
}

// PrepareAccountUploadCleanup 只清理账号关联上传任务的临时状态，不删除任务；账号删除事务成功后再移除任务。
func (m *Manager) PrepareAccountUploadCleanup(ctx context.Context, accountID int64) error {
	if accountID <= 0 {
		return nil
	}
	m.mu.Lock()
	ids := make([]string, 0)
	for id, st := range m.tasks {
		if uploadTaskUsesAccount(st, accountID) {
			ids = append(ids, id)
		}
	}
	m.mu.Unlock()
	for _, id := range ids {
		m.mu.Lock()
		live := m.tasks[id]
		var snapshot *taskState
		if live != nil && !live.remoteStateCleaned {
			copy := *live
			snapshot = &copy
		}
		m.mu.Unlock()
		if snapshot == nil {
			continue
		}
		if err := m.cleanupRemoteUploadState(ctx, snapshot); err != nil {
			return err
		}
		m.mu.Lock()
		if live := m.tasks[id]; live != nil {
			live.remoteStateCleaned = true
		}
		m.mu.Unlock()
	}
	return nil
}

func uploadTaskUsesAccount(st *taskState, accountID int64) bool {
	return st.AccountID == accountID || (isCrossTransferDownload(st) && st.SourceAccountID == accountID)
}

func isTerminalUploadStatus(status string) bool {
	switch status {
	case StatusSuccess, StatusFailed, StatusCanceled, StatusSkipped:
		return true
	default:
		return false
	}
}

// 删除任务时不碰服务器上传的用户源文件。
func (m *Manager) cleanupLocalSourceAfterDelete(st *taskState) {
	if st == nil || st.SourceType == SourceTypeServerLocal {
		return
	}
	if st.SourceType == SourceTypeCrossTransfer {
		m.removeLocalFile(st.localPath + ".download")
		m.removeLocalFile(st.localPath + ".download.tmp")
	}
	if st.CleanupLocalMode != "" {
		m.cleanupLocalSource(st.localPath, st.CleanupLocalPath, st.CleanupLocalMode)
		return
	}
	m.removeLocalFile(st.localPath)
}
