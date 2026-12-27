package app

import (
	"context"
	"errors"
	"fmt"

	"litepan/internal/cacheretention"
	"litepan/internal/domain"
	"litepan/internal/driver"
	"litepan/internal/favorites"
	"litepan/internal/fusemount"
	"litepan/internal/fusereadcache"
	"litepan/internal/mediaorganize"
	"litepan/internal/offlinedownload"
	"litepan/internal/quarktv"
	"litepan/internal/strm"
	"litepan/internal/upload"
)

type accountLifecycle struct {
	fuse         *fusemount.Service
	readCache    *fusereadcache.Service
	strm         *strm.Coordinator
	strmSvc      *strm.Service
	retention    *cacheretention.Coordinator
	retentionSvc *cacheretention.Service
	media        *mediaorganize.Service
	favorites    *favorites.Service
	offline      *offlinedownload.Service
	uploads      *upload.Manager
	quarktv      *quarktv.Service
}

// CheckAccountDeletable 在单事务删库前拦住仍有活动作业的账号；先让用户停止并删除任务，
// 避免删库后协程继续写回已删除的数据。
func (a accountLifecycle) CheckAccountDeletable(ctx context.Context, accountID int64) error {
	if accountID <= 0 {
		return nil
	}
	if a.fuse != nil {
		list, err := a.fuse.List(ctx)
		if err != nil {
			return err
		}
		for _, m := range list {
			if m != nil && m.AccountID == accountID {
				return domain.Errorf(domain.CodeValidation, "请先删除该账号的 FUSE 挂载后再删除账号")
			}
		}
	}
	if a.strmSvc != nil {
		tasks, err := a.strmSvc.ListTasks(ctx)
		if err != nil {
			return err
		}
		for _, task := range tasks {
			if task == nil || task.AccountID != accountID {
				continue
			}
			meta := a.strmSvc.TaskListMeta(task.ID, task.Status)
			if task.Status == domain.StrmStatusRunning || meta.IsScanning {
				return domain.Errorf(domain.CodeValidation, "请先停止该账号的 STRM 任务后再删除账号")
			}
		}
	}
	if a.retentionSvc != nil {
		for _, id := range a.retentionSvc.GetRunningAccountIDs() {
			if id == accountID {
				return domain.Errorf(domain.CodeValidation, "请先停止该账号的缓存保持任务后再删除账号")
			}
		}
	}
	if a.media != nil {
		for _, id := range a.media.GetRunningAccountIDs() {
			if id == accountID {
				return domain.Errorf(domain.CodeValidation, "请先停止该账号的媒体整理任务后再删除账号")
			}
		}
	}
	if a.uploads != nil {
		for _, task := range a.uploads.List(ctx, 0) {
			affected := task.AccountID == accountID ||
				(task.SourceType == upload.SourceTypeCrossTransfer && task.Phase == upload.PhaseDownloading && task.SourceAccountID == accountID)
			if affected && (task.Status == upload.StatusPending || task.Status == upload.StatusRunning) {
				return domain.Errorf(domain.CodeValidation, "请先停止该账号的上传任务后再删除账号")
			}
		}
	}
	if a.offline != nil {
		tasks, err := a.offline.List(ctx, 0, false)
		if err != nil {
			return err
		}
		for _, task := range tasks {
			if task.AccountID != accountID {
				continue
			}
			switch task.Status {
			case driver.OfflineStatusPending, driver.OfflineStatusRunning, driver.OfflineStatusRetrying:
				return domain.Errorf(domain.CodeValidation, "请先停止该账号的离线下载任务后再删除账号")
			}
		}
	}
	return nil
}

// PrepareAccountDeleted 在事务删除前快照会随级联消失的任务 ID，避免事务后按库查询已找不到任务。
func (a accountLifecycle) PrepareAccountDeleted(ctx context.Context, accountID int64) (func(context.Context) error, error) {
	var strmIDs []int64
	var mediaIDs []string
	var retentionIDs []int64
	if a.strmSvc != nil {
		tasks, err := a.strmSvc.ListTasks(ctx)
		if err != nil {
			return nil, err
		}
		for _, task := range tasks {
			if task != nil && task.AccountID == accountID {
				strmIDs = append(strmIDs, task.ID)
			}
		}
	}
	if a.media != nil {
		tasks, err := a.media.ListTasks(ctx)
		if err != nil {
			return nil, err
		}
		for _, task := range tasks {
			if task != nil && task.AccountID == accountID {
				mediaIDs = append(mediaIDs, task.ID)
			}
		}
	}
	if a.retentionSvc != nil {
		tasks, err := a.retentionSvc.ListTasks(ctx)
		if err != nil {
			return nil, err
		}
		for _, task := range tasks {
			if task != nil && task.AccountID == accountID {
				retentionIDs = append(retentionIDs, task.ID)
			}
		}
	}
	return func(cleanupCtx context.Context) error {
		var errs []error
		if a.strmSvc != nil {
			if err := a.strmSvc.CleanupDeletedAccountTasks(accountID, strmIDs); err != nil {
				errs = append(errs, fmt.Errorf("清理 STRM 刮削索引失败: %w", err))
			}
		}
		if a.media != nil {
			if err := a.media.CleanupDeletedAccountTasks(mediaIDs); err != nil {
				errs = append(errs, fmt.Errorf("清理媒体整理计划失败: %w", err))
			}
		}
		if a.retentionSvc != nil {
			a.retentionSvc.CleanupDeletedAccountTasks(retentionIDs)
		}
		if err := a.cleanupAccount(cleanupCtx, accountID, true); err != nil {
			errs = append(errs, err)
		}
		return errors.Join(errs...)
	}, nil
}

func (a accountLifecycle) OnAccountDisabled(ctx context.Context, accountID int64) {
	if accountID <= 0 {
		return
	}
	if a.strm != nil {
		_, _ = a.strm.PauseByAccount(ctx, accountID, domain.PauseReasonAccountDisabled, "关联的账号已禁用")
	}
	if a.retention != nil {
		_, _ = a.retention.PauseByAccount(ctx, accountID, domain.PauseReasonAccountDisabled, "关联的账号已禁用")
	}
}

func (a accountLifecycle) OnAccountEnabled(ctx context.Context, accountID int64) {
	if accountID <= 0 {
		return
	}
	if a.strm != nil {
		_, _ = a.strm.ResumeByAccount(ctx, accountID)
	}
	if a.retention != nil {
		_, _ = a.retention.ResumeByAccount(ctx, accountID)
	}
}

// CleanupUploadsBeforeAccountDelete 在账号和驱动还在时清理上传临时状态，清理失败则中止账号删除以保留任务重试。
func (a accountLifecycle) CleanupUploadsBeforeAccountDelete(ctx context.Context, accountID int64) error {
	if accountID <= 0 || a.uploads == nil {
		return nil
	}
	return a.uploads.PrepareAccountUploadCleanup(ctx, accountID)
}

func (a accountLifecycle) OnAccountDeleted(ctx context.Context, accountID int64) error {
	return a.cleanupAccount(ctx, accountID, false)
}

func (a accountLifecycle) cleanupAccount(ctx context.Context, accountID int64, rowsDeleted bool) error {
	if accountID <= 0 {
		return nil
	}
	var errs []error
	add := func(prefix string, err error) {
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", prefix, err))
		}
	}
	// 事务路径已检查挂载、删除关联行，并按快照清理任务运行态。
	if !rowsDeleted {
		if a.fuse != nil {
			add("清理 FUSE 挂载失败", a.fuse.OnAccountDeleted(ctx, accountID))
		}
		if a.strm != nil {
			_, err := a.strm.RemoveTasksByAccount(ctx, accountID)
			add("清理 STRM 任务失败", err)
		}
		if a.strmSvc != nil {
			_, err := a.strmSvc.ClearDirCache(ctx, accountID)
			add("清理 STRM 路径映射表失败", err)
		}
		if a.retention != nil {
			_, err := a.retention.RemoveTasksByAccount(ctx, accountID)
			add("清理缓存保持任务失败", err)
		}
		if a.media != nil {
			_, err := a.media.RemoveTasksByAccount(ctx, accountID)
			add("清理媒体整理任务失败", err)
		}
		if a.quarktv != nil {
			add("清理夸克 TV 绑定失败", a.quarktv.DeleteBinding(ctx, accountID))
		}
	}
	if a.readCache != nil {
		add("清理 FUSE 读缓存失败", a.readCache.InvalidateAccount(ctx, accountID))
	}
	if a.favorites != nil {
		add("清理收藏夹失败", a.favorites.Delete(ctx, accountID))
	}
	if a.offline != nil {
		_, err := a.offline.RemoveTasksByAccount(ctx, accountID)
		add("清理离线下载任务失败", err)
	}
	if a.uploads != nil {
		_, err := a.uploads.RemoveTasksByAccount(ctx, accountID)
		add("清理上传任务失败", err)
	}
	return errors.Join(errs...)
}
