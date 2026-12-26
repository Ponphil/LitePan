package file

import (
	"context"
	"fmt"
	"time"

	"litepan/internal/cache"
	"litepan/internal/domain"
	"litepan/internal/driver"
)

// MoveAndRenameFile 在一个操作里完成跨目录移动和改名，并返回移动后的文件信息。
func (s *Service) MoveAndRenameFile(ctx context.Context, accountID int64, item domain.FileItem, sourceParentID, targetParentID, newName string, overwrite bool) (domain.FileItem, error) {
	sourceParentID = cache.NormalizeDirParentID(sourceParentID)
	targetParentID = cache.NormalizeDirParentID(targetParentID)
	if overwrite && (sourceParentID != targetParentID || item.Name != newName) {
		named, err := s.hasNamedMover(ctx, accountID)
		if err != nil {
			return item, err
		}
		if !named {
			return s.moveAndRenameWithBackup(ctx, accountID, item, sourceParentID, targetParentID, newName)
		}
	}
	return s.moveAndRenameFileWithOverwrite(ctx, accountID, item, sourceParentID, targetParentID, newName, overwrite)
}

func (s *Service) moveAndRenameFileWithOverwrite(ctx context.Context, accountID int64, item domain.FileItem, sourceParentID, targetParentID, newName string, overwrite bool) (result domain.FileItem, err error) {
	// 路径型 ID 在覆盖 MOVE 后，最终 ID 会与被覆盖目标的 ID 相同；旧目标的详情和直链
	// 缓存不能用源 ID 的事件清掉，成功确认最终 ID 后必须单独失效。
	defer func() {
		if err == nil && result.ID != "" {
			s.invalidateFileCaches(accountID, result.ID)
		}
	}()
	sourceParentID = cache.NormalizeDirParentID(sourceParentID)
	targetParentID = cache.NormalizeDirParentID(targetParentID)
	crossDir := sourceParentID != targetParentID
	moved := item
	if crossDir {
		// 部分驱动遇到重名会自动另存，移动后按原名查找会误选目标目录的已有文件。
		if item.IDKind == domain.IDPath && newName != item.Name {
			namedMover, err := s.hasNamedMover(ctx, accountID)
			if err != nil {
				return item, err
			}
			if !namedMover {
				items, err := s.List(ctx, accountID, targetParentID, true)
				if err != nil {
					return item, err
				}
				for _, existing := range items {
					if existing.Name == item.Name {
						return item, domain.Errorf(domain.CodeValidation, "目标目录已存在同名项目：%s", existing.Name)
					}
				}
			}
		}
		named, err := s.moveFiles(ctx, accountID, []string{item.ID}, targetParentID, sourceParentID, newName, overwrite)
		if err != nil {
			return item, err
		}
		if named {
			moved.Name = newName
		}
		if item.IDKind == domain.IDPath {
			moved, err = s.confirmPathItem(ctx, accountID, targetParentID, moved, "移动")
			if err != nil {
				return item, err
			}
		}
	}
	if moved.Name == newName {
		return moved, nil
	}
	if err := s.RenameFile(ctx, accountID, moved.ID, newName, targetParentID); err != nil {
		if !crossDir {
			return item, err
		}
		if rollbackErr := s.MoveFiles(ctx, accountID, []string{moved.ID}, sourceParentID, targetParentID); rollbackErr != nil {
			return moved, domain.Errorf(domain.CodeInternal, "重命名失败，且未能移回原目录；文件当前仍在目标目录 %s，名称为 %s：%v；回滚失败：%v", targetParentID, moved.Name, err, rollbackErr)
		}
		return item, err
	}
	moved.Name = newName
	if item.IDKind == domain.IDPath {
		return s.confirmPathItem(ctx, accountID, targetParentID, moved, "重命名")
	}
	return moved, nil
}

func (s *Service) moveAndRenameWithBackup(ctx context.Context, accountID int64, item domain.FileItem, sourceParentID, targetParentID, newName string) (domain.FileItem, error) {
	items, err := s.List(ctx, accountID, targetParentID, true)
	if err != nil {
		return item, err
	}
	dest, err := findPathItem(items, newName)
	if err != nil {
		return item, err
	}
	if dest == nil || dest.ID == item.ID {
		return s.moveAndRenameFileWithOverwrite(ctx, accountID, item, sourceParentID, targetParentID, newName, false)
	}
	backupName := ".litepan-overwrite-" + fmt.Sprint(time.Now().UnixNano())
	for _, entry := range items {
		if entry.Name == backupName {
			return item, domain.Errorf(domain.CodeValidation, "目标目录已存在同名备份项：%s", backupName)
		}
	}
	if err := s.RenameFile(ctx, accountID, dest.ID, backupName, targetParentID); err != nil {
		return item, err
	}
	// 路径型 ID 在改名后会变。先确认备份可定位，再动源文件。
	backup, err := s.confirmPathItem(ctx, accountID, targetParentID, domain.FileItem{Name: backupName, IsDir: dest.IsDir}, "备份")
	if err != nil || (dest.IDKind == domain.IDStable && backup.ID != dest.ID) {
		if err != nil && dest.IDKind == domain.IDStable && s.RenameFile(ctx, accountID, dest.ID, dest.Name, targetParentID) == nil {
			return item, &domain.AppError{Code: domain.CodeInternal, Message: "无法确认备份，已恢复原文件", Err: err}
		}
		reason := "无法确认备份"
		if err == nil {
			reason = "备份 ID 不一致"
		}
		return item, &domain.AppError{Code: domain.CodeInternal, Message: fmt.Sprintf("%s，覆盖已停止，请在目标目录核对备份 %s，必要时恢复为 %s", reason, backupName, dest.Name), Err: err}
	}
	result, moveErr := s.moveAndRenameFileWithOverwrite(ctx, accountID, item, sourceParentID, targetParentID, newName, false)
	if moveErr != nil {
		// 上游可能已经完成移动，仅返回响应或后续确认失败。不能把新文件覆盖回去。
		current, listErr := s.List(ctx, accountID, targetParentID, true)
		occupied, findErr := findPathItem(current, newName)
		if listErr != nil || findErr != nil || occupied != nil {
			return item, domain.Errorf(domain.CodeInternal, "移动结果未确认，请核对目标 %s 和备份 %s：%v", dest.Name, backupName, moveErr)
		}
		if rollbackErr := s.RenameFile(ctx, accountID, backup.ID, dest.Name, targetParentID); rollbackErr != nil {
			return item, domain.Errorf(domain.CodeInternal, "移动失败（%v），请将目标目录中的备份 %s 恢复为 %s：%v", moveErr, backupName, dest.Name, rollbackErr)
		}
		return item, moveErr
	}
	if err := s.DeleteFiles(ctx, accountID, []string{backup.ID}, targetParentID); err != nil {
		s.log.Warn("删除 WebDAV 覆盖备份失败", "account_id", accountID, "backup", backupName, "err", err)
	}
	return result, nil
}

func (s *Service) hasNamedMover(ctx context.Context, accountID int64) (bool, error) {
	named := false
	err := s.exec.Run(ctx, accountID, func(drv driver.Driver) error {
		_, named = drv.(driver.NamedMover)
		return nil
	})
	return named, err
}

// 路径型 ID 由驱动生成，写入后重新确认唯一条目，避免自行拼接路径。
func (s *Service) confirmPathItem(ctx context.Context, accountID int64, parentID string, item domain.FileItem, op string) (domain.FileItem, error) {
	items, err := s.List(ctx, accountID, parentID, true)
	if err != nil {
		return item, fmt.Errorf("已%s，但无法读取目标目录 %s：%w", op, parentID, err)
	}
	found, err := findPathItem(items, item.Name)
	if err != nil {
		return item, fmt.Errorf("已%s，但无法确认目标目录 %s 中的文件：%w", op, parentID, err)
	}
	if found == nil || found.IsDir != item.IsDir || found.ID == "" {
		return item, domain.Errorf(domain.CodeInternal, "已%s，但无法确认目标目录 %s 中 %s 的 ID", op, parentID, item.Name)
	}
	return *found, nil
}
