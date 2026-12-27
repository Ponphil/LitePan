package executor

import (
	"fmt"
	"path/filepath"
	"strings"

	"litepan/internal/domain"
	"litepan/internal/mediaorganize/moplan"
	"litepan/internal/mediaorganize/rules"
)

type metadataFollower struct {
	targetParentID string
	newBase        string
	matchBases     []string
	extensions     map[string]struct{}
	episodeToken   string
}

type metadataRelocation struct {
	id, oldName, newName string
}

func (e *Executor) applyMetadataFollowers() error {
	bySourceDir := e.collectMetadataFollowers()
	for sourceDirID, entries := range bySourceDir {
		if err := e.checkStop(); err != nil {
			return err
		}
		items, err := e.listDir(sourceDirID, true)
		if err != nil {
			e.log(fmt.Sprintf("[执行] 元数据列源目录失败 %s: %v", sourceDirID, err))
			continue
		}
		renameOnly, moveGroups := matchMetadataFollowers(sourceDirID, items, entries)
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
			e.moveMetadataFollowers(sourceDirID, targetParentID, triples)
		}
	}
	return nil
}

func (e *Executor) collectMetadataFollowers() map[string][]metadataFollower {
	moplan.NormalizeDiagnostics(e.plan.Diagnostics)
	followers, _ := e.plan.Diagnostics["meta_followers"].([]map[string]any)
	if len(followers) == 0 {
		return nil
	}
	actionIndex := map[string]*moplan.PlanAction{}
	for i := range e.plan.Actions {
		actionIndex[e.plan.Actions[i].ID] = &e.plan.Actions[i]
	}
	bySourceDir := map[string][]metadataFollower{}
	for _, entry := range followers {
		if strings.TrimSpace(fmt.Sprint(entry["scope"])) == "tv_root" {
			continue
		}
		depend := actionIndex[fmt.Sprint(entry["depend_on"])]
		if depend == nil || depend.Status != "done" {
			continue
		}
		oldBase := strings.TrimSpace(fmt.Sprint(entry["old_base"]))
		newBase, _ := rules.SplitBasename(depend.TargetName)
		sourceDirID := metaStr(entry, "source_dir_id")
		metaExts := metaExtSet(entry["meta_exts"])
		if strings.TrimSpace(sourceDirID) == "" || oldBase == "" || strings.TrimSpace(newBase) == "" || len(metaExts) == 0 {
			continue
		}
		targetID := e.resolveRef(depend.TargetParentID)
		if targetID == "" {
			continue
		}
		matchBases := moplan.CoerceStringSlice(entry["match_bases"])
		if len(matchBases) == 0 {
			matchBases = []string{oldBase}
		}
		episodeToken, _ := entry["episode_token"].(string)
		bySourceDir[sourceDirID] = append(bySourceDir[sourceDirID], metadataFollower{
			targetParentID: targetID,
			newBase:        newBase,
			matchBases:     matchBases,
			extensions:     metaExts,
			episodeToken:   episodeToken,
		})
	}
	return bySourceDir
}

func isTVRootMetadata(name string, exts map[string]struct{}) bool {
	_, enabled := exts[strings.ToLower(strings.TrimPrefix(filepath.Ext(name), "."))]
	return enabled && rules.IsTVShowRootMetadataName(name)
}

func (e *Executor) applyTVRootMetaFollowers() error {
	followers, _ := e.plan.Diagnostics["meta_followers"].([]map[string]any)
	if len(followers) == 0 {
		return nil
	}
	// 同一作品可合并多个来源。只有本组确有剧集到达，才从该组源目录取海报。
	arrived := make(map[string]bool)
	for i := range e.plan.Actions {
		a := &e.plan.Actions[i]
		if a.Kind != moplan.ActionKindRelocate || moplan.IsSameDirRename(a) {
			continue
		}
		// 同目录同 ID 的剧集已就位，单纯因重名跳过不算。
		inPlace := a.Status == "skipped" && a.ResolvedID != "" && a.ResolvedID == a.SourceID &&
			a.SourceParentID == metaStr(a.Metadata, "_resolved_target_parent_id")
		if a.Status == "done" || inPlace {
			arrived[metaStr(a.Metadata, "group_uid")] = true
		}
	}
	for _, entry := range followers {
		if entry["scope"] != "tv_root" {
			continue
		}
		if err := e.checkStop(); err != nil {
			return err
		}
		source := metaStr(entry, "source_dir_id")
		target := e.resolved[metaStr(entry, "depend_on")]
		if strings.TrimSpace(source) == "" || target == "" || target == source {
			continue
		}
		group := metaStr(entry, "group_uid")
		if group == "" || !arrived[group] {
			e.log(fmt.Sprintf("[执行] 该组无剧集移入，跳过作品级元数据: %s", source))
			continue
		}
		if err := e.moveTVRootMetadata(source, target, metaExtSet(entry["meta_exts"])); err != nil {
			return err
		}
	}
	return nil
}

func (e *Executor) moveTVRootMetadata(source, target string, exts map[string]struct{}) error {
	items, err := e.listDir(source, true)
	if err != nil {
		e.log(fmt.Sprintf("[执行] 作品级元数据列源目录失败 %s: %v", source, err))
		return nil
	}
	var candidates []domain.FileItem
	for _, item := range items {
		if !item.IsDir && isTVRootMetadata(item.Name, exts) {
			candidates = append(candidates, item)
		}
	}
	if len(candidates) == 0 {
		return nil
	}
	existing, err := e.listDir(target, true)
	if err != nil {
		e.log(fmt.Sprintf("[执行] 作品级元数据列目标目录失败 %s: %v", target, err))
		return nil
	}
	names := moplan.IndexTargetNames(existing)
	var ids []string
	pending := make(map[string]string, len(candidates))
	for i := range candidates {
		item := &candidates[i]
		if names[item.Name] != nil {
			e.log(fmt.Sprintf("[执行] 跳过同名作品级元数据: %s", item.Name))
			continue
		}
		names[item.Name] = item
		pending[item.ID] = item.Name
		ids = append(ids, item.ID)
	}
	moved := len(ids)
	if len(ids) > 0 {
		defer e.invalidateDirCache(source)
		defer e.invalidateDirCache(target)
		if err := e.files.MoveFiles(e.ctx, e.accountID, ids, target, source); err != nil {
			e.log(fmt.Sprintf("[执行] 作品级元数据搬运异常: %v", err))
			moved, err = e.retryTVRootMetadata(source, target, pending)
			if err != nil {
				return err
			}
		}
	}
	e.log(fmt.Sprintf("[执行] 作品级元数据跟随: %s → %s（成功 %d，跳过 %d，失败 %d）", source, target, moved, len(candidates)-len(ids), len(ids)-moved))
	return nil
}

// 批量操作可能只完成一部分。只重试仍在源目录、且目标未被占用的文件。
func (e *Executor) retryTVRootMetadata(source, target string, pending map[string]string) (int, error) {
	left, srcErr := e.listDir(source, true)
	current, dstErr := e.listDir(target, true)
	if srcErr != nil || dstErr != nil {
		e.log(fmt.Sprintf("[执行] 作品级元数据无法复核，源目录 %v，目标目录 %v", srcErr, dstErr))
		return 0, nil
	}
	moved := 0
	for id, name := range pending {
		if err := e.checkStop(); err != nil {
			return moved, err
		}
		src := findItem(left, id, "", "")
		if dst := findItemByName(current, name); dst != nil {
			if src == nil && !dst.IsDir && (dst.ID == id || dst.ID == movedPathID(id, target)) {
				moved++
			}
			continue
		}
		if src == nil || src.Name != name || src.IsDir {
			continue
		}
		if err := e.files.MoveFiles(e.ctx, e.accountID, []string{id}, target, source); err != nil {
			e.log(fmt.Sprintf("[执行] 作品级元数据移动失败 %s: %v", name, err))
			continue
		}
		moved++
	}
	return moved, nil
}

func matchMetadataFollowers(
	sourceDirID string,
	items []domain.FileItem,
	followers []metadataFollower,
) ([]metadataRelocation, map[string][]metadataRelocation) {
	claimed := map[string]struct{}{}
	var renameOnly []metadataRelocation
	moveGroups := map[string][]metadataRelocation{}
	for _, follower := range followers {
		for _, item := range items {
			if _, taken := claimed[item.ID]; item.IsDir || taken {
				continue
			}
			prefix := rules.MatchMetaFilePrefix(item.Name, follower.matchBases, follower.extensions, follower.episodeToken)
			if prefix == "" {
				continue
			}
			claimed[item.ID] = struct{}{}
			relocation := metadataRelocation{id: item.ID, oldName: item.Name, newName: follower.newBase + item.Name[len(prefix):]}
			target := follower.targetParentID
			if target != sourceDirID {
				moveGroups[target] = append(moveGroups[target], relocation)
			} else {
				renameOnly = append(renameOnly, relocation)
			}
		}
	}
	return renameOnly, moveGroups
}

func (e *Executor) moveMetadataFollowers(sourceDirID, targetParentID string, triples []metadataRelocation) {
	ids := make([]string, 0, len(triples))
	for _, triple := range triples {
		ids = append(ids, triple.id)
	}
	moveErr := e.files.MoveFiles(e.ctx, e.accountID, ids, targetParentID, sourceDirID)
	e.invalidateDirCache(sourceDirID)
	e.invalidateDirCache(targetParentID)
	var left []domain.FileItem
	if moveErr != nil {
		e.log(fmt.Sprintf("[执行] 元数据批量搬运异常: %v", moveErr))
		var err error
		left, err = e.listDir(sourceDirID, true)
		if err != nil {
			e.log(fmt.Sprintf("[执行] 无法复核元数据源目录: %v", err))
			return
		}
		defer e.invalidateDirCache(sourceDirID)
	}
	for _, triple := range triples {
		if findItem(left, triple.id, "", "") != nil {
			if err := e.files.MoveFiles(e.ctx, e.accountID, []string{triple.id}, targetParentID, sourceDirID); err != nil {
				e.log(fmt.Sprintf("[执行] 元数据移动失败 %s: %v", triple.oldName, err))
				continue
			}
			e.invalidateDirCache(targetParentID)
		}
		if triple.oldName == triple.newName {
			continue
		}
		renameID := triple.id
		if isPathFileID(renameID) {
			renameID = movedPathID(renameID, targetParentID)
		}
		current, err := e.findItemInDir(targetParentID, renameID, "", "")
		if err != nil || current == nil || current.IsDir || current.Name != triple.oldName {
			e.log(fmt.Sprintf("[执行] 未确认元数据已移入，跳过改名: %s", triple.oldName))
			continue
		}
		if err := e.renameMetaFile(renameID, triple.oldName, triple.newName, targetParentID); err != nil {
			e.log(fmt.Sprintf("[执行] 元数据重命名失败 %s: %v", triple.oldName, err))
		}
	}
}

func metaExtSet(raw any) map[string]struct{} {
	out := map[string]struct{}{}
	for _, ext := range moplan.CoerceStringSlice(raw) {
		if ext = strings.ToLower(strings.TrimSpace(ext)); ext != "" {
			out[ext] = struct{}{}
		}
	}
	return out
}

func (e *Executor) renameMetaFile(fileID, oldName, newName, parentID string) error {
	if err := e.files.RenameFile(e.ctx, e.accountID, fileID, newName, parentID); err != nil {
		return err
	}
	e.log(fmt.Sprintf("[执行] 元数据: %s → %s", oldName, newName))
	return nil
}
