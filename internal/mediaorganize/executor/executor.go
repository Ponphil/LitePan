package executor

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"litepan/internal/domain"
	"litepan/internal/mediaorganize/moplan"
	"litepan/internal/mediaorganize/rules"
)

type FileService interface {
	List(ctx context.Context, accountID int64, parentID string, forceRefresh bool) ([]domain.FileItem, error)
	MoveFiles(ctx context.Context, accountID int64, fileIDs []string, targetParentID, sourceParentID string) error
	RenameFile(ctx context.Context, accountID int64, fileID, newName, parentID string) error
	CreateFolder(ctx context.Context, accountID int64, parentID, name string) (*domain.FileItem, error)
	DeleteFiles(ctx context.Context, accountID int64, fileIDs []string, parentID string) error
	Info(ctx context.Context, accountID int64, fileID string) (*domain.FileItem, error)
}

type LogFunc func(string)
type StopFunc func() error

var ErrStopped = stopError{}

type stopError struct{}

func (stopError) Error() string { return "executor stopped" }

type Executor struct {
	ctx       context.Context
	files     FileService
	plan      *moplan.Plan
	accountID int64
	overwrite bool
	log       LogFunc
	stopFn    StopFunc
	resolved  map[string]string
	dirCache  map[string][]domain.FileItem
}

func New(
	ctx context.Context,
	files FileService,
	plan *moplan.Plan,
	accountID int64,
	overwrite bool,
	log LogFunc,
	checkStop StopFunc,
) *Executor {
	if log == nil {
		log = func(string) {}
	}
	if checkStop == nil {
		checkStop = func() error { return nil }
	}
	return &Executor{
		ctx:       ctx,
		files:     files,
		plan:      plan,
		accountID: accountID,
		overwrite: overwrite,
		log:       log,
		stopFn:    checkStop,
		resolved:  map[string]string{},
		dirCache:  map[string][]domain.FileItem{},
	}
}

func (e *Executor) Apply() (map[string]any, error) {
	ordered := e.topoSort()
	ensureActions := make([]*moplan.PlanAction, 0)
	relocateActions := make([]*moplan.PlanAction, 0)
	deleteActions := make([]*moplan.PlanAction, 0)
	for _, a := range ordered {
		switch a.Kind {
		case moplan.ActionKindEnsureDir, moplan.ActionKindMoveAndRenameDir:
			ensureActions = append(ensureActions, a)
		case moplan.ActionKindRelocate:
			relocateActions = append(relocateActions, a)
		case moplan.ActionKindDeleteEmptyDir:
			deleteActions = append(deleteActions, a)
		}
	}

	for _, action := range ensureActions {
		if err := e.checkStop(); err != nil {
			return nil, err
		}
		var err error
		if action.Kind == moplan.ActionKindMoveAndRenameDir {
			err = e.execMoveAndRenameDir(action)
		} else {
			err = e.execEnsureDir(action)
		}
		e.finishAction(action, err, action.Kind)
	}

	overwrites, err := e.prescanConflicts(relocateActions)
	if err != nil {
		return nil, err
	}
	if err := e.executeRelocates(relocateActions, overwrites); err != nil {
		return nil, err
	}
	if err := e.applyMetadataFollowers(); err != nil {
		return nil, err
	}
	for _, action := range deleteActions {
		if err := e.checkStop(); err != nil {
			return nil, err
		}
		err := e.execDeleteEmptyDir(action)
		e.finishAction(action, err, "delete_empty_dir")
	}
	return map[string]any{
		"task_id": e.plan.TaskID,
		"actions": e.plan.Actions,
	}, nil
}

func (e *Executor) finishAction(action *moplan.PlanAction, err error, label string) {
	action.ExecutedAt = nowStr()
	if err != nil {
		if err == ErrStopped {
			panic(err)
		}
		action.Status = "failed"
		action.Error = err.Error()
		e.log(fmt.Sprintf("[执行] 动作失败 %s (%s): %v", action.ID, label, err))
	}
}

func (e *Executor) prescanConflicts(relocateActions []*moplan.PlanAction) (map[string][]moplan.TargetNameConflict, error) {
	targetsByDir := map[string][]*moplan.PlanAction{}
	for _, action := range relocateActions {
		targetParentID := e.resolveRef(action.TargetParentID)
		if targetParentID == "" {
			continue
		}
		action.Metadata = ensureMeta(action.Metadata)
		action.Metadata["_resolved_target_parent_id"] = targetParentID
		targetsByDir[targetParentID] = append(targetsByDir[targetParentID], action)
	}
	overwrites := map[string][]moplan.TargetNameConflict{}
	for parentID, actions := range targetsByDir {
		if err := e.checkStop(); err != nil {
			return nil, err
		}
		items, err := e.listDir(parentID, true)
		if err != nil {
			e.log(fmt.Sprintf("[预扫描] 列目标目录失败 %s: %v（将退化为执行时检查）", parentID, err))
			continue
		}
		for _, conflict := range moplan.TargetNameConflicts(items, actions, e.overwrite) {
			action := conflict.Action
			if conflict.SkipReason != "" {
				action.Status = "skipped"
				action.Error = conflict.SkipReason
				action.ExecutedAt = nowStr()
			} else {
				overwrites[parentID] = append(overwrites[parentID], conflict)
			}
		}
	}
	return overwrites, nil
}

func (e *Executor) executeRelocates(relocateActions []*moplan.PlanAction, overwrites map[string][]moplan.TargetNameConflict) error {
	pending := make([]*moplan.PlanAction, 0)
	plannedSources := make(map[string]struct{}, len(relocateActions))
	for _, a := range relocateActions {
		if a.SourceID != "" {
			plannedSources[a.SourceID] = struct{}{}
		}
		if a.Status != "done" && a.Status != "skipped" && a.Status != "failed" {
			pending = append(pending, a)
		}
	}
	if err := e.execOverwriteDeletions(plannedSources, overwrites); err != nil {
		return err
	}

	sameDir := make([]*moplan.PlanAction, 0)
	groups := map[string][]*moplan.PlanAction{}
	for _, action := range pending {
		if action.Status == "done" || action.Status == "skipped" || action.Status == "failed" {
			continue
		}
		targetParentID := metaStr(action.Metadata, "_resolved_target_parent_id")
		if targetParentID == "" {
			targetParentID = e.resolveRef(action.TargetParentID)
		}
		if targetParentID == "" {
			action.Status = "failed"
			action.Error = "目标父目录未解析"
			action.ExecutedAt = nowStr()
			continue
		}
		if action.SourceParentID == targetParentID {
			sameDir = append(sameDir, action)
		} else {
			key := action.SourceParentID + "\x00" + targetParentID
			groups[key] = append(groups[key], action)
		}
	}
	for _, action := range sameDir {
		if err := e.checkStop(); err != nil {
			return err
		}
		if err := e.execSameDirRename(action); err != nil {
			e.finishAction(action, err, "rename")
		}
		if action.Status == "done" {
			plannedSources[action.ResolvedID] = struct{}{}
		}
	}
	for key, actions := range groups {
		parts := strings.SplitN(key, "\x00", 2)
		if len(parts) != 2 {
			continue
		}
		if err := e.execBatchMove(actions, parts[0], parts[1]); err != nil {
			return err
		}
		// 更新批量移动后的源文件保护名单。
		for _, action := range actions {
			if action.SourceID != "" {
				plannedSources[action.SourceID] = struct{}{}
			}
		}
		for _, action := range actions {
			if err := e.checkStop(); err != nil {
				return err
			}
			if action.Status != "failed" {
				if err := e.postMoveRename(action, parts[1], plannedSources); err != nil {
					e.finishAction(action, err, "post_rename")
				}
				if action.Status == "done" {
					plannedSources[action.ResolvedID] = struct{}{}
				}
			}
		}
	}
	return nil
}

const plannedSourceConflict = "目标同名项是本次整理的源文件"

func (e *Executor) execOverwriteDeletions(plannedSources map[string]struct{}, overwrites map[string][]moplan.TargetNameConflict) error {
	for parentID, targets := range overwrites {
		if err := e.checkStop(); err != nil {
			return err
		}
		targets = slices.DeleteFunc(targets, func(target moplan.TargetNameConflict) bool {
			_, plannedSource := plannedSources[target.OverwriteID]
			if plannedSource {
				target.Action.Status = "skipped"
				target.Action.Error = plannedSourceConflict
				target.Action.ExecutedAt = nowStr()
			}
			return plannedSource
		})
		if len(targets) == 0 {
			continue
		}
		ids := e.verifyOverwriteTargets(parentID, targets)
		if len(ids) != 0 {
			if err := e.files.DeleteFiles(e.ctx, e.accountID, ids, parentID); err != nil {
				e.log(fmt.Sprintf("[覆盖] 删除失败: %v", err))
			}
		}
		e.invalidateDirCache(parentID)
	}
	return nil
}

func (e *Executor) verifyOverwriteTargets(parentID string, targets []moplan.TargetNameConflict) []string {
	type sourceCheck struct {
		found bool
		err   error
	}
	sources := make([]sourceCheck, len(targets))
	for i, target := range targets {
		action := target.Action
		if action.SourceParentID != parentID && action.SourceID != "" {
			item, err := e.findItemInDir(action.SourceParentID, action.SourceID, "", "")
			sources[i] = sourceCheck{found: item != nil && !item.IsDir, err: err}
		}
	}
	items, err := e.listDir(parentID, true)
	if err != nil {
		for _, target := range targets {
			e.finishAction(target.Action, fmt.Errorf("无法复核覆盖目标: %w", err), "overwrite")
		}
		return nil
	}
	nameIndex := moplan.IndexTargetNames(items)
	listedIDs := make(map[string]struct{}, len(items))
	for _, item := range items {
		if !item.IsDir {
			listedIDs[item.ID] = struct{}{}
		}
	}
	var ids []string
	for i, target := range targets {
		action := target.Action
		current := nameIndex[action.TargetName]
		if current == nil {
			continue
		}
		switch {
		case !current.IsDir && current.ID == target.OverwriteID:
			check := sources[i]
			if err := confirmOverwriteSource(action, parentID, current.ID, listedIDs, check.found, check.err); err != nil {
				e.finishAction(action, err, "overwrite")
				continue
			}
			ids = append(ids, current.ID)
		case current.IsDir || (current.ID != "" && current.ID != action.SourceID):
			action.Status = "skipped"
			action.Error = "执行期间覆盖目标已变化"
			action.ExecutedAt = nowStr()
		}
	}
	return ids
}

func confirmOverwriteSource(action *moplan.PlanAction, targetParentID, overwriteID string, listedIDs map[string]struct{}, found bool, err error) error {
	if action.SourceID == "" {
		return fmt.Errorf("覆盖动作缺少源文件 ID")
	}
	if found {
		return nil
	}
	targetSourceID := action.SourceID
	if action.SourceParentID != targetParentID && isPathFileID(targetSourceID) {
		targetSourceID = movedPathID(targetSourceID, targetParentID)
	}
	// 原地改名或重试时，按 ID 在目标目录确认源文件。
	if _, present := listedIDs[targetSourceID]; present && targetSourceID != overwriteID {
		return nil
	}
	if err != nil {
		return fmt.Errorf("无法复核覆盖源文件: %w", err)
	}
	return fmt.Errorf("源文件不存在: %s", action.SourceID)
}

func (e *Executor) execSameDirRename(action *moplan.PlanAction) error {
	current, err := e.findRelocateItem(action.SourceParentID, action.SourceID, action.SourceName, "")
	if err != nil || current == nil || current.IsDir {
		action.Status = "failed"
		action.Error = fmt.Sprintf("源文件不存在: %s", action.SourceID)
		action.ExecutedAt = nowStr()
		return nil
	}
	if current.Name == action.TargetName {
		action.Status = "skipped"
		action.Error = "已是目标名"
		action.ExecutedAt = nowStr()
		return nil
	}
	beforeName := current.Name
	renameID := current.ID
	if err := e.renameWithVerify(renameID, action.TargetName, action.SourceParentID, beforeName); err != nil {
		return err
	}
	e.finishRename(action, renameID)
	e.invalidateDirCache(action.SourceParentID)
	e.log(fmt.Sprintf("[执行] 改名 %s → %s", beforeName, action.TargetName))
	return nil
}

func (e *Executor) execBatchMove(actions []*moplan.PlanAction, currentParent, targetParentID string) error {
	ids := make([]string, 0, len(actions))
	valid := make([]*moplan.PlanAction, 0, len(actions))
	for _, action := range actions {
		current, err := e.findRelocateItem(action.SourceParentID, action.SourceID, action.SourceName, "")
		if err != nil || current == nil || current.IsDir {
			lookupID := action.SourceID
			if isPathFileID(lookupID) {
				lookupID = movedPathID(lookupID, targetParentID)
			}
			sourceHint, targetHint := action.SourceName, action.TargetName
			if e.overwrite {
				sourceHint, targetHint = "", ""
			}
			check, checkErr := e.findItemInDir(targetParentID, lookupID, sourceHint, targetHint)
			if checkErr == nil && check != nil && !check.IsDir {
				action.SourceID = check.ID
				action.SourceParentID = targetParentID
				valid = append(valid, action)
				continue
			}
			action.Status = "failed"
			action.Error = fmt.Sprintf("源文件不存在: %s", action.SourceID)
			action.ExecutedAt = nowStr()
			continue
		}
		ids = append(ids, current.ID)
		action.SourceID = current.ID
		valid = append(valid, action)
	}
	if len(valid) == 0 {
		return nil
	}

	batchOK := false
	if len(ids) > 0 {
		if err := e.files.MoveFiles(e.ctx, e.accountID, ids, targetParentID, currentParent); err != nil {
			e.log(fmt.Sprintf("[执行] 批量移动 %d 项失败（%v），改为逐个移动", len(ids), err))
		} else {
			batchOK = true
		}
	}
	e.invalidateDirCache(currentParent)
	e.invalidateDirCache(targetParentID)

	if batchOK {
		for _, action := range valid {
			if action.SourceParentID == targetParentID {
				continue
			}
			e.applyPathMoveResult(action, targetParentID)
		}
		return nil
	}

	for _, action := range valid {
		if action.SourceParentID == targetParentID {
			continue
		}
		if err := e.checkStop(); err != nil {
			return err
		}
		nameHint := action.SourceName
		if nameHint == "" {
			nameHint = pathBasename(action.SourceID)
		}
		if err := e.safeMoveSingle(action.SourceID, targetParentID, currentParent, nameHint); err != nil {
			action.Status = "failed"
			action.Error = fmt.Sprintf("移动失败: %v", err)
			action.ExecutedAt = nowStr()
			continue
		}
		e.applyPathMoveResult(action, targetParentID)
	}
	return nil
}

func (e *Executor) postMoveRename(action *moplan.PlanAction, targetParentID string, plannedSources map[string]struct{}) error {
	// 覆盖前用同一份最新清单核对源和目标。
	items, err := e.listDir(targetParentID, e.overwrite)
	if err != nil {
		return fmt.Errorf("无法复核移动后的目标目录: %w", err)
	}
	sourceHint, targetHint := action.SourceName, action.TargetName
	if e.overwrite {
		targetHint = ""
		if !isPathFileID(action.SourceID) {
			sourceHint = ""
		}
	}
	current := findItem(items, action.SourceID, sourceHint, targetHint)
	if current == nil || current.IsDir || current.ID == "" {
		return fmt.Errorf("移动后目标目录找不到源文件")
	}
	if current.Name == action.TargetName {
		action.Status = "done"
		action.ResolvedID = current.ID
		action.ExecutedAt = nowStr()
		e.log(fmt.Sprintf("[执行] 整理 %s（同名免改）", current.Name))
		return nil
	}
	if conflict := findItemByName(items, action.TargetName); conflict != nil && conflict.ID != current.ID {
		_, plannedSource := plannedSources[conflict.ID]
		var skipReason string
		switch {
		case conflict.IsDir:
			skipReason = "执行期间目标已存在同名目录"
		case plannedSource:
			skipReason = plannedSourceConflict
		case !e.overwrite:
			skipReason = "执行期间目标已存在同名"
		}
		if skipReason != "" {
			action.Status = "skipped"
			action.Error = skipReason
			action.ExecutedAt = nowStr()
			return nil
		}
		if current.ID != action.SourceID || conflict.ID == "" {
			return fmt.Errorf("无法确认覆盖的源文件或目标文件")
		}
		if err := e.files.DeleteFiles(e.ctx, e.accountID, []string{conflict.ID}, targetParentID); err != nil {
			return fmt.Errorf("覆盖冲突文件失败: %w", err)
		}
		e.invalidateDirCache(targetParentID)
	}
	if err := e.renameWithVerify(current.ID, action.TargetName, targetParentID, current.Name); err != nil {
		return err
	}
	e.finishRename(action, current.ID)
	e.invalidateDirCache(targetParentID)
	e.log(fmt.Sprintf("[执行] 整理 %s → %s", current.Name, action.TargetName))
	return nil
}

func (e *Executor) finishRename(action *moplan.PlanAction, renameID string) {
	action.SourceID = renameID
	if isPathFileID(renameID) {
		action.SourceID = renamedPathID(renameID, action.TargetName)
	}
	action.Status = "done"
	action.ResolvedID = action.SourceID
	action.ExecutedAt = nowStr()
}

func (e *Executor) execEnsureDir(action *moplan.PlanAction) error {
	parentID := e.resolveRef(action.TargetParentID)
	if parentID == "" {
		return fmt.Errorf("父目录未解析: %s", action.TargetParentID)
	}
	if existing, err := e.findChildDir(parentID, action.TargetName, false); err == nil && existing != "" {
		action.Status = "done"
		action.ResolvedID = existing
		e.resolved[action.ID] = existing
		return nil
	}
	item, err := e.files.CreateFolder(e.ctx, e.accountID, parentID, action.TargetName)
	if err != nil {
		if existing, findErr := e.findChildDir(parentID, action.TargetName, true); findErr == nil && existing != "" {
			action.Status = "done"
			action.ResolvedID = existing
			e.resolved[action.ID] = existing
			return nil
		}
		return err
	}
	action.Status = "done"
	action.ResolvedID = item.ID
	e.resolved[action.ID] = item.ID
	e.invalidateDirCache(parentID)
	e.log(fmt.Sprintf("[执行] 创建目录 %s → %s", action.TargetName, item.ID))
	return nil
}

func (e *Executor) execMoveAndRenameDir(action *moplan.PlanAction) error {
	targetParentID := e.resolveRef(action.TargetParentID)
	if targetParentID == "" {
		return fmt.Errorf("父目录未解析: %s", action.TargetParentID)
	}
	sourceID := action.SourceID
	targetName := action.TargetName
	sourceLabel := action.SourceName
	if sourceLabel == "" {
		sourceLabel = sourceID
	}
	promotedFromTVTree := metaBool(action.Metadata, "promoted_from_tv_tree")

	if existing, err := e.findChildDir(targetParentID, targetName, false); err == nil && existing != "" {
		action.Status = "done"
		action.ResolvedID = existing
		e.resolved[action.ID] = existing
		if promotedFromTVTree {
			e.log(fmt.Sprintf("[执行] 目标已存在「%s」，独立电影将搬入该目录（源：%s）", targetName, sourceLabel))
		} else {
			e.log(fmt.Sprintf("[执行] 目标已存在「%s」，复用现有目录", targetName))
		}
		return nil
	}

	if !e.canWholeDirMove(sourceID, sourceLabel, promotedFromTVTree) {
		folderID, err := e.ensureTargetFolder(targetParentID, targetName)
		if err != nil {
			return fmt.Errorf("创建目录失败: %w", err)
		}
		action.Status = "done"
		action.ResolvedID = folderID
		e.resolved[action.ID] = folderID
		return nil
	}

	oldSourceID := sourceID
	sourceParentID := action.SourceParentID
	moveErr := e.files.MoveFiles(e.ctx, e.accountID, []string{sourceID}, targetParentID, sourceParentID)
	e.invalidateDirCache(sourceID)
	e.invalidateDirCache(targetParentID)
	if sourceParentID != "" {
		e.invalidateDirCache(sourceParentID)
	}

	current, err := e.resolveWholeMoveCurrent(sourceID, sourceParentID, targetParentID, sourceLabel, moveErr)
	if err != nil {
		return err
	}
	renameID := current.ID
	currentName := current.Name

	finalID := renameID
	if currentName != targetName {
		if err := e.renameWithVerify(renameID, targetName, targetParentID, currentName); err != nil {
			return fmt.Errorf("改名失败: %w", err)
		}
		if renamed, findErr := e.findItemInDir(targetParentID, renameID, sourceLabel, targetName); findErr == nil && renamed != nil {
			finalID = renamed.ID
		} else if isPathFileID(renameID) {
			finalID = joinPath(targetParentID, targetName)
		} else {
			finalID = renameID
		}
	}

	if isPathFileID(oldSourceID) && oldSourceID != finalID {
		e.remapPathPrefix(oldSourceID, finalID)
	}

	action.Status = "done"
	action.ResolvedID = finalID
	e.resolved[action.ID] = finalID
	e.log(fmt.Sprintf("[执行] 整体搬运目录「%s」→「%s」", sourceLabel, targetName))
	return nil
}

func (e *Executor) execDeleteEmptyDir(action *moplan.PlanAction) error {
	dirID := action.SourceID
	if dirID == "" {
		action.Status = "skipped"
		return nil
	}
	parentID := action.SourceParentID
	e.invalidateDirCache(dirID)
	if parentID != "" {
		e.invalidateDirCache(parentID)
	}
	items, err := e.listDir(dirID, true)
	if err != nil {
		action.Status = "skipped"
		return nil
	}
	if len(items) == 0 {
		// 网盘列表有最终一致性延迟，空列表可能是假象，延迟后二次确认再删
		time.Sleep(verifyAfterMoveDelay)
		e.invalidateDirCache(dirID)
		items, err = e.listDir(dirID, true)
		if err != nil {
			action.Status = "skipped"
			return nil
		}
	}
	if len(items) > 0 {
		action.Status = "skipped"
		action.Error = fmt.Sprintf("目录非空（%d 项）", len(items))
		e.log(fmt.Sprintf("[执行] 跳过删除 %s: 目录非空（%d 项）", action.SourceName, len(items)))
		return nil
	}
	if err := e.files.DeleteFiles(e.ctx, e.accountID, []string{dirID}, parentID); err != nil {
		if isDeleteNotFoundError(err) {
			action.Status = "done"
			action.ResolvedID = dirID
			e.log(fmt.Sprintf("[执行] 空目录已不存在，视为已清理 %s", action.SourceName))
			return nil
		}
		return err
	}
	action.Status = "done"
	action.ResolvedID = dirID
	if parentID != "" {
		e.invalidateDirCache(parentID)
	}
	e.log(fmt.Sprintf("[执行] 删除空目录 %s", action.SourceName))
	return nil
}

func isDeleteNotFoundError(err error) bool {
	if err == nil {
		return false
	}
	if ae, ok := domain.AsAppError(err); ok && ae.Code == domain.CodeNotFound {
		return true
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "not found") ||
		strings.Contains(msg, "不存在") ||
		strings.Contains(msg, "not exist") ||
		strings.Contains(msg, "no such file")
}

func (e *Executor) applyMetadataFollowers() error {
	moplan.NormalizeDiagnostics(e.plan.Diagnostics)
	followers, _ := e.plan.Diagnostics["meta_followers"].([]map[string]any)
	if len(followers) == 0 {
		return nil
	}
	actionIndex := map[string]*moplan.PlanAction{}
	for i := range e.plan.Actions {
		actionIndex[e.plan.Actions[i].ID] = &e.plan.Actions[i]
	}
	bySourceDir := map[string][]map[string]any{}
	for _, entry := range followers {
		depend := actionIndex[fmt.Sprint(entry["depend_on"])]
		if depend == nil || depend.Status != "done" {
			continue
		}
		oldBase := strings.TrimSpace(fmt.Sprint(entry["old_base"]))
		newBase := strings.TrimSpace(fmt.Sprint(entry["new_base"]))
		sourceDirID := strings.TrimSpace(fmt.Sprint(entry["source_dir_id"]))
		metaExts := metaExtSet(entry["meta_exts"])
		if sourceDirID == "" || oldBase == "" || newBase == "" || len(metaExts) == 0 {
			continue
		}
		entry["_target_parent_id"] = metaStr(depend.Metadata, "_resolved_target_parent_id")
		if entry["_target_parent_id"] == "" {
			entry["_target_parent_id"] = e.resolveRef(depend.TargetParentID)
		}
		if entry["action_type"] == nil || fmt.Sprint(entry["action_type"]) == "" {
			entry["action_type"] = metaStr(depend.Metadata, "mode")
		}
		bySourceDir[sourceDirID] = append(bySourceDir[sourceDirID], entry)
	}
	type metaTriple struct {
		id, oldName, newName string
	}
	for sourceDirID, entries := range bySourceDir {
		if err := e.checkStop(); err != nil {
			return err
		}
		items, err := e.listDir(sourceDirID, true)
		if err != nil {
			e.log(fmt.Sprintf("[执行] 元数据列源目录失败 %s: %v", sourceDirID, err))
			continue
		}
		claimed := map[string]struct{}{}
		renameOnly := make([]metaTriple, 0)
		moveGroups := map[string][]metaTriple{}
		for _, entry := range entries {
			targetParentID := strings.TrimSpace(fmt.Sprint(entry["_target_parent_id"]))
			metaExts := metaExtSet(entry["meta_exts"])
			matchBases := moplan.CoerceStringSlice(entry["match_bases"])
			if len(matchBases) == 0 {
				if oldBase := strings.TrimSpace(fmt.Sprint(entry["old_base"])); oldBase != "" {
					matchBases = []string{oldBase}
				}
			}
			episodeToken, _ := entry["episode_token"].(string)
			newBase := fmt.Sprint(entry["new_base"])
			matched := e.findMetaFiles(items, matchBases, metaExts, episodeToken, claimed)
			for _, pair := range matched {
				newName := computeMetaNewName(pair.item.Name, pair.prefix, newBase)
				if targetParentID != "" && targetParentID != sourceDirID {
					moveGroups[targetParentID] = append(moveGroups[targetParentID], metaTriple{
						id:      pair.item.ID,
						oldName: pair.item.Name,
						newName: newName,
					})
					continue
				}
				renameOnly = append(renameOnly, metaTriple{
					id:      pair.item.ID,
					oldName: pair.item.Name,
					newName: newName,
				})
			}
		}
		for _, triple := range renameOnly {
			if triple.oldName == triple.newName {
				continue
			}
			if err := e.renameMetaFile(triple.id, triple.oldName, triple.newName, sourceDirID); err != nil {
				e.log(fmt.Sprintf("[执行] 元数据重命名失败 %s: %v", triple.oldName, err))
			}
		}
		for targetParentID, triples := range moveGroups {
			if err := e.checkStop(); err != nil {
				return err
			}
			ids := make([]string, 0, len(triples))
			for _, triple := range triples {
				ids = append(ids, triple.id)
			}
			if err := e.files.MoveFiles(e.ctx, e.accountID, ids, targetParentID, sourceDirID); err != nil {
				e.log(fmt.Sprintf("[执行] 元数据批量搬运异常: %v", err))
				for _, triple := range triples {
					if moveErr := e.files.MoveFiles(e.ctx, e.accountID, []string{triple.id}, targetParentID, sourceDirID); moveErr != nil {
						e.log(fmt.Sprintf("[执行] 元数据移动失败 %s: %v", triple.oldName, moveErr))
					}
				}
			}
			e.invalidateDirCache(sourceDirID)
			e.invalidateDirCache(targetParentID)
			for _, triple := range triples {
				if triple.oldName == triple.newName {
					continue
				}
				renameID := triple.id
				if current, err := e.findItemInDir(targetParentID, triple.id, triple.oldName, triple.newName); err == nil && current != nil {
					renameID = current.ID
				}
				if err := e.renameMetaFile(renameID, triple.oldName, triple.newName, targetParentID); err != nil {
					e.log(fmt.Sprintf("[执行] 元数据重命名失败 %s: %v", triple.oldName, err))
				}
			}
		}
	}
	return nil
}

func metaExtSet(raw any) map[string]struct{} {
	out := map[string]struct{}{}
	for _, ext := range moplan.CoerceStringSlice(raw) {
		out[ext] = struct{}{}
	}
	return out
}

func computeMetaNewName(oldName, matchedPrefix, newBase string) string {
	return newBase + oldName[len(matchedPrefix):]
}

func (e *Executor) renameMetaFile(fileID, oldName, newName, parentID string) error {
	if oldName == newName {
		return nil
	}
	if err := e.files.RenameFile(e.ctx, e.accountID, fileID, newName, parentID); err != nil {
		return err
	}
	e.log(fmt.Sprintf("[执行] 元数据: %s → %s", oldName, newName))
	return nil
}

type metaMatch struct {
	item   domain.FileItem
	prefix string
}

func (e *Executor) findMetaFiles(items []domain.FileItem, matchBases []string, metaExts map[string]struct{}, episodeToken string, claimed map[string]struct{}) []metaMatch {
	out := make([]metaMatch, 0)
	for _, item := range items {
		if item.IsDir {
			continue
		}
		if _, ok := claimed[item.ID]; ok {
			continue
		}
		if prefix := rules.MatchMetaFilePrefix(item.Name, matchBases, metaExts, episodeToken); prefix != "" {
			claimed[item.ID] = struct{}{}
			out = append(out, metaMatch{item: item, prefix: prefix})
		}
	}
	return out
}

func (e *Executor) topoSort() []*moplan.PlanAction {
	byID := map[string]*moplan.PlanAction{}
	for i := range e.plan.Actions {
		byID[e.plan.Actions[i].ID] = &e.plan.Actions[i]
	}
	ordered := make([]*moplan.PlanAction, 0, len(e.plan.Actions))
	visited := map[string]struct{}{}
	visiting := map[string]struct{}{}
	var visit func(string)
	visit = func(id string) {
		if _, ok := visited[id]; ok {
			return
		}
		if _, ok := visiting[id]; ok {
			e.log(fmt.Sprintf("[执行] 计划依赖存在环，跳过依赖边: %s", id))
			return
		}
		action, ok := byID[id]
		if !ok {
			return
		}
		visiting[id] = struct{}{}
		for _, dep := range action.DependsOn {
			if _, ok := byID[dep]; ok {
				visit(dep)
			}
		}
		delete(visiting, id)
		visited[id] = struct{}{}
		ordered = append(ordered, action)
	}
	for _, a := range e.plan.Actions {
		visit(a.ID)
	}
	return ordered
}

func (e *Executor) resolveRef(value string) string {
	if value == "" {
		return ""
	}
	if strings.HasPrefix(value, "ref:") {
		return e.resolved[value[4:]]
	}
	return value
}

func (e *Executor) listDir(dirID string, force bool) ([]domain.FileItem, error) {
	if items, ok := e.dirCache[dirID]; ok && !force {
		return items, nil
	}
	delete(e.dirCache, dirID)
	items, err := e.files.List(e.ctx, e.accountID, dirID, true)
	if err != nil {
		return nil, err
	}
	e.dirCache[dirID] = items
	return items, nil
}

func (e *Executor) invalidateDirCache(dirID string) {
	delete(e.dirCache, dirID)
}

func (e *Executor) findChildDir(parentID, folderName string, force bool) (string, error) {
	items, err := e.listDir(parentID, force)
	if err != nil {
		return "", err
	}
	for _, item := range items {
		if item.IsDir && item.Name == folderName {
			return item.ID, nil
		}
	}
	return "", nil
}

// findItemByName 在文件和目录同名时优先返回目录。
func findItemByName(items []domain.FileItem, name string) *domain.FileItem {
	var file *domain.FileItem
	for i := range items {
		if items[i].Name != name {
			continue
		}
		if items[i].IsDir {
			return &items[i]
		}
		if file == nil {
			file = &items[i]
		}
	}
	return file
}

func (e *Executor) findRelocateItem(parentID, fileID, sourceHint, targetHint string) (*domain.FileItem, error) {
	if e.overwrite && !isPathFileID(fileID) {
		sourceHint, targetHint = "", ""
	}
	return e.findItemInDir(parentID, fileID, sourceHint, targetHint)
}

func (e *Executor) findItemInDir(parentID, fileID, sourceHint, targetHint string) (*domain.FileItem, error) {
	items, err := e.listDir(parentID, false)
	if err != nil {
		return nil, err
	}
	return findItem(items, fileID, sourceHint, targetHint), nil
}

func findItem(items []domain.FileItem, fileID, sourceHint, targetHint string) *domain.FileItem {
	for i := range items {
		if items[i].ID == fileID {
			return &items[i]
		}
	}
	for _, hint := range []string{targetHint, sourceHint} {
		if hint == "" {
			continue
		}
		for i := range items {
			if items[i].Name == hint {
				return &items[i]
			}
		}
	}
	return nil
}

func (e *Executor) checkStop() error {
	if e.stopFn == nil {
		return nil
	}
	if err := e.stopFn(); err != nil {
		return ErrStopped
	}
	return nil
}

func ensureMeta(m map[string]any) map[string]any {
	if m == nil {
		return map[string]any{}
	}
	return m
}

func metaStr(m map[string]any, key string) string {
	if m == nil {
		return ""
	}
	return strings.TrimSpace(fmt.Sprint(m[key]))
}

func metaBool(m map[string]any, key string) bool {
	if m == nil {
		return false
	}
	switch v := m[key].(type) {
	case bool:
		return v
	case string:
		s := strings.TrimSpace(strings.ToLower(v))
		return s == "1" || s == "true" || s == "yes"
	default:
		return false
	}
}

func nowStr() string {
	return time.Now().Format("2006-01-02 15:04:05")
}
