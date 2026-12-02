package executor

import (
	"fmt"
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
		depend := actionIndex[fmt.Sprint(entry["depend_on"])]
		if depend == nil || depend.Status != "done" {
			continue
		}
		oldBase := strings.TrimSpace(fmt.Sprint(entry["old_base"]))
		newBase := fmt.Sprint(entry["new_base"])
		sourceDirID := strings.TrimSpace(fmt.Sprint(entry["source_dir_id"]))
		metaExts := metaExtSet(entry["meta_exts"])
		if sourceDirID == "" || oldBase == "" || strings.TrimSpace(newBase) == "" || len(metaExts) == 0 {
			continue
		}
		entry["_target_parent_id"] = metaStr(depend.Metadata, "_resolved_target_parent_id")
		if entry["_target_parent_id"] == "" {
			entry["_target_parent_id"] = e.resolveRef(depend.TargetParentID)
		}
		if entry["action_type"] == nil || fmt.Sprint(entry["action_type"]) == "" {
			entry["action_type"] = metaStr(depend.Metadata, "mode")
		}
		matchBases := moplan.CoerceStringSlice(entry["match_bases"])
		if len(matchBases) == 0 {
			matchBases = []string{oldBase}
		}
		episodeToken, _ := entry["episode_token"].(string)
		bySourceDir[sourceDirID] = append(bySourceDir[sourceDirID], metadataFollower{
			targetParentID: strings.TrimSpace(fmt.Sprint(entry["_target_parent_id"])),
			newBase:        newBase,
			matchBases:     matchBases,
			extensions:     metaExts,
			episodeToken:   episodeToken,
		})
	}
	return bySourceDir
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
		for _, match := range findMetaFiles(items, follower.matchBases, follower.extensions, follower.episodeToken, claimed) {
			relocation := metadataRelocation{
				id:      match.item.ID,
				oldName: match.item.Name,
				newName: computeMetaNewName(match.item.Name, match.prefix, follower.newBase),
			}
			target := follower.targetParentID
			if target != "" && target != sourceDirID {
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

func findMetaFiles(items []domain.FileItem, matchBases []string, metaExts map[string]struct{}, episodeToken string, claimed map[string]struct{}) []metaMatch {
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
