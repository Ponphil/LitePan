package planner

import (
	"fmt"
	"sort"
	"strings"

	"litepan/internal/domain"
	"litepan/internal/mediaorganize/moplan"
	"litepan/internal/mediaorganize/rules"
)

func (p *Planner) detectSameWorkDirConflicts() {
	dirRenames := make([]*moplan.PlanAction, 0)
	for i := range p.actions {
		a := &p.actions[i]
		if a.Kind != moplan.ActionKindRelocate {
			continue
		}
		if label, _ := a.Metadata["kind_label"].(string); label != "dir_rename" {
			continue
		}
		dirRenames = append(dirRenames, a)
	}

	merged := map[string]*moplan.PlanAction{}
	byTarget := map[string][]*moplan.PlanAction{}
	for _, a := range dirRenames {
		key := a.TargetParentID + "\x00" + a.TargetName
		byTarget[key] = append(byTarget[key], a)
	}
	for _, conflicts := range byTarget {
		if len(conflicts) < 2 {
			continue
		}
		p.sortMergeCandidates(conflicts, func(a *moplan.PlanAction) string { return a.SourceID })
		winning := conflicts[0]
		winningDirID := winning.SourceID
		for _, losing := range conflicts[1:] {
			losingDirID := losing.SourceID
			merged[losingDirID] = winning
			losing.MarkSkipped(moplan.SkipNormal, fmt.Sprintf("作品已在「%s」整理，文件已自动并入", winning.SourceName))
			for i := range p.actions {
				fa := &p.actions[i]
				if fa == losing || fa == winning {
					continue
				}
				if fa.Kind != moplan.ActionKindRelocate {
					continue
				}
				if fa.SourceParentID != losingDirID {
					continue
				}
				// 合并作品时保留原目标中的季目录层级。
				if !p.reparentMergedTargetRef(fa.TargetParentID, losingDirID, winningDirID, winning.ID) {
					fa.TargetParentID = winningDirID
					if !contains(fa.DependsOn, winning.ID) {
						fa.DependsOn = append(fa.DependsOn, winning.ID)
					}
				}
				fa.Reason += fmt.Sprintf("（从「%s」合并到「%s」）", losing.SourceName, winning.TargetName)
			}
			p.skip(domain.FileItem{ID: losingDirID, Name: losing.SourceName}, losing.SkipKind,
				fmt.Sprintf("已合并到「%s」（同一部作品，文件已自动并入，空目录将清理）", winning.TargetName))
			p.log(fmt.Sprintf("[计划] 同作品合并：「%s」内文件自动并入「%s」（目标「%s」）",
				losing.SourceName, winning.SourceName, winning.TargetName))
		}
	}

	if p.actionType != "move" {
		p.planCrossDirFiles(merged)
		return
	}

	workDirActions := make([]*moplan.PlanAction, 0)
	for i := range p.actions {
		a := &p.actions[i]
		if a.Kind != moplan.ActionKindEnsureDir && a.Kind != moplan.ActionKindMoveAndRenameDir {
			continue
		}
		if isWork, _ := a.Metadata["is_work_dir"].(bool); !isWork {
			continue
		}
		workDirActions = append(workDirActions, a)
	}
	byWorkTarget := map[string][]*moplan.PlanAction{}
	for _, a := range workDirActions {
		key := a.TargetParentID + "\x00" + a.TargetName
		byWorkTarget[key] = append(byWorkTarget[key], a)
	}
	for _, conflicts := range byWorkTarget {
		if len(conflicts) < 2 {
			continue
		}
		p.sortMergeCandidates(conflicts, func(a *moplan.PlanAction) string {
			return strMeta(aMetadata(a, "source_dir_id"), a.SourceID)
		})
		winning := conflicts[0]
		winningRef := "ref:" + winning.ID
		winningSourceID := strMeta(aMetadata(winning, "source_dir_id"), winning.SourceID)
		for _, losing := range conflicts[1:] {
			losingSourceID := strMeta(aMetadata(losing, "source_dir_id"), losing.SourceID)
			losing.MarkSkipped(moplan.SkipNormal, fmt.Sprintf("已并入「%s」", winning.TargetName))
			if losingSourceID == "" || losingSourceID == winningSourceID {
				continue
			}
			for i := range p.actions {
				fa := &p.actions[i]
				if fa.Kind != moplan.ActionKindRelocate {
					continue
				}
				if fa.SourceParentID != losingSourceID {
					continue
				}
				fa.TargetParentID = winningRef
				if !contains(fa.DependsOn, winning.ID) {
					fa.DependsOn = append(fa.DependsOn, winning.ID)
				}
				fa.Reason += fmt.Sprintf("（合并到「%s」）", winning.TargetName)
			}
			p.skip(domain.FileItem{ID: losingSourceID, Name: p.scannedDirNames[losingSourceID]}, losing.SkipKind,
				fmt.Sprintf("已合并到「%s」；源目录内文件将自动搬入该目录", winning.TargetName))
		}
	}
}

// reparentMergedTargetRef 保留子目录层级，将引用链改挂到胜出作品目录。
func (p *Planner) reparentMergedTargetRef(targetRef, losingDirID, winningDirID, winningActionID string) bool {
	if !strings.HasPrefix(targetRef, "ref:") {
		return false
	}
	actionID := strings.TrimPrefix(targetRef, "ref:")
	for depth := 0; actionID != "" && depth <= 50; depth++ {
		var target *moplan.PlanAction
		for i := range p.actions {
			if p.actions[i].ID == actionID {
				target = &p.actions[i]
				break
			}
		}
		if target == nil || (target.Kind != moplan.ActionKindEnsureDir && target.Kind != moplan.ActionKindMoveAndRenameDir) {
			return false
		}
		switch target.TargetParentID {
		case losingDirID:
			target.TargetParentID = winningDirID
			if !contains(target.DependsOn, winningActionID) {
				target.DependsOn = append(target.DependsOn, winningActionID)
			}
			return true
		case winningDirID:
			return true
		}
		if !strings.HasPrefix(target.TargetParentID, "ref:") {
			return false
		}
		actionID = strings.TrimPrefix(target.TargetParentID, "ref:")
	}
	return false
}

// sortMergeCandidates 依次按目标名、文件数、名称和 ID 选出稳定的合并胜出者。
func (p *Planner) sortMergeCandidates(conflicts []*moplan.PlanAction, sourceDirID func(*moplan.PlanAction) string) {
	fileCount := func(dirID string) int {
		if dirID == "" {
			return 0
		}
		n := 0
		for i := range p.actions {
			a := &p.actions[i]
			if a.Kind == moplan.ActionKindRelocate && a.SourceParentID == dirID {
				n++
			}
		}
		return n
	}
	sort.SliceStable(conflicts, func(i, j int) bool {
		ai, aj := conflicts[i], conflicts[j]
		aiExact := ai.SourceName == ai.TargetName
		ajExact := aj.SourceName == aj.TargetName
		if aiExact != ajExact {
			return aiExact
		}
		ci, cj := fileCount(sourceDirID(ai)), fileCount(sourceDirID(aj))
		if ci != cj {
			return ci > cj
		}
		if ai.SourceName != aj.SourceName {
			return ai.SourceName < aj.SourceName
		}
		return sourceDirID(ai) < sourceDirID(aj)
	})
}

func (p *Planner) detectTargetNameConflicts() {
	targetsByDir := map[string][]*moplan.PlanAction{}
	for i := range p.actions {
		action := &p.actions[i]
		if action.Kind != moplan.ActionKindRelocate {
			continue
		}
		if action.Status == "done" || action.Status == "skipped" || action.Status == "failed" {
			continue
		}
		targetParentID := p.resolveExistingTargetParent(action.TargetParentID)
		if targetParentID == "" {
			continue
		}
		action.Metadata = ensurePlanMeta(action.Metadata)
		action.Metadata["_resolved_target_parent_id"] = targetParentID
		targetsByDir[targetParentID] = append(targetsByDir[targetParentID], action)
	}
	for parentID, actions := range targetsByDir {
		items, err := p.listDir(parentID)
		if err != nil {
			p.log(fmt.Sprintf("[计划] 目标目录同名预检失败: %s - %v（执行时将再次检查）", parentID, err))
			continue
		}
		for _, conflict := range moplan.TargetNameConflicts(items, actions, p.overwriteExisting) {
			action := conflict.Action
			if conflict.SkipKind == "" {
				continue
			}
			action.MarkSkipped(conflict.SkipKind, conflict.SkipReason)
			p.skip(domain.FileItem{ID: action.SourceID, Name: action.SourceName}, action.SkipKind, action.Error)
			p.log(fmt.Sprintf("[计划] 跳过 %s: %s", action.SourceName, action.Error))
		}
	}
}

func (p *Planner) resolveExistingTargetParent(parentRef string) string {
	if strings.TrimSpace(parentRef) == "" {
		return ""
	}
	actionID, ref := strings.CutPrefix(parentRef, "ref:")
	if !ref {
		return parentRef
	}
	for i := range p.actions {
		action := &p.actions[i]
		if action.ID != actionID {
			continue
		}
		if action.Kind != moplan.ActionKindEnsureDir && action.Kind != moplan.ActionKindMoveAndRenameDir {
			return ""
		}
		parentID := p.resolveExistingTargetParent(action.TargetParentID)
		if parentID == "" {
			return ""
		}
		items, err := p.listDir(parentID)
		if err != nil {
			return ""
		}
		for _, item := range items {
			if item.IsDir && item.Name == action.TargetName {
				return item.ID
			}
		}
		break
	}
	return ""
}

func ensurePlanMeta(meta map[string]any) map[string]any {
	if meta == nil {
		return map[string]any{}
	}
	return meta
}

func aMetadata(a *moplan.PlanAction, key string) any {
	if a.Metadata == nil {
		return nil
	}
	return a.Metadata[key]
}

func strMeta(v any, fallback string) string {
	if s, _ := v.(string); strings.TrimSpace(s) != "" {
		return s
	}
	return fallback
}

func (p *Planner) tryWholeDirMoveOptimization() {
	if p.actionType != "move" {
		return
	}
	// 同一源目录中有多个目标或跳过项时，只允许逐文件搬运。
	workSources := map[string]string{}
	seasonParents := map[string]string{}
	for _, a := range p.actions {
		if a.Kind != moplan.ActionKindEnsureDir {
			continue
		}
		if work, _ := a.Metadata["is_work_dir"].(bool); work {
			workSources["ref:"+a.ID] = strMeta(a.Metadata["source_dir_id"], "")
		}
		if season, _ := a.Metadata["is_season_dir"].(bool); season {
			seasonParents["ref:"+a.ID] = a.TargetParentID
		}
	}
	targets := map[string]string{}
	sources := map[string]string{}
	for _, a := range p.actions {
		if a.Kind != moplan.ActionKindRelocate {
			continue
		}
		src, dst := a.SourceParentID, a.TargetParentID
		// 剧集散放在作品根目录时，季目录属于同一作品，不能把作品根搬成季目录。
		if work := seasonParents[dst]; work != "" && workSources[work] == src {
			dst = work
		}
		if prev, ok := targets[src]; a.Status == "skipped" || (ok && prev != dst) {
			targets[src] = ""
		} else {
			targets[src] = dst
		}
		if prev, ok := sources[dst]; ok && prev != src {
			sources[dst] = ""
		} else {
			sources[dst] = src
		}
	}
	for i := range p.actions {
		a := &p.actions[i]
		if a.Kind != moplan.ActionKindEnsureDir || a.Status == "skipped" {
			continue
		}
		ref := "ref:" + a.ID
		var src string
		if work, _ := a.Metadata["is_work_dir"].(bool); work {
			src = workSources[ref]
		} else if season, _ := a.Metadata["is_season_dir"].(bool); season {
			src = sources[ref]
		}
		if src != "" && src != p.parentID && targets[src] == ref {
			p.upgradeToWholeMove(a, src)
		}
	}
}

func (p *Planner) upgradeToWholeMove(a *moplan.PlanAction, sourceDirID string) {
	a.Kind = moplan.ActionKindMoveAndRenameDir
	a.SourceID = sourceDirID
	a.SourceName = p.scannedDirNames[sourceDirID]
	a.SourceParentID = p.scannedDirParents[sourceDirID]
	if a.Metadata == nil {
		a.Metadata = map[string]any{}
	}
	a.Metadata["whole_dir_optimization"] = true
	a.Reason = fmt.Sprintf("整体移动源目录 → %s", a.TargetName)
}

func (p *Planner) planEmptyDirCleanup() {
	if p.actionType != "move" && p.actionType != "rename" {
		return
	}
	dirRelocateSources := map[string]struct{}{}
	for _, action := range p.actions {
		if action.Kind != moplan.ActionKindRelocate {
			continue
		}
		label, _ := action.Metadata["kind_label"].(string)
		if label != "dir_rename" && label != "season_dir_rename" {
			continue
		}
		if action.SourceID == "" || action.Status == "skipped" {
			continue
		}
		dirRelocateSources[action.SourceID] = struct{}{}
	}

	starts := map[string]struct{}{}
	stopAt := map[string]string{}
	// 本轮新建的作品文件夹：relocate 的目标父目录是这些新文件夹时，
	// 源目录只是多了一层子文件夹，并没有被搬空，不能排进待清理链。
	newDirParent := map[string]string{}
	for _, action := range p.actions {
		if action.Kind != moplan.ActionKindEnsureDir && action.Kind != moplan.ActionKindMoveAndRenameDir {
			continue
		}
		if action.Status == "skipped" {
			continue
		}
		newDirParent[action.ID] = action.TargetParentID
	}
	for _, action := range p.actions {
		switch action.Kind {
		case moplan.ActionKindRelocate:
			sp := action.SourceParentID
			if sp == "" || sp == p.parentID {
				continue
			}
			if action.TargetParentID == sp {
				continue
			}
			if strings.HasPrefix(action.TargetParentID, "ref:") {
				if newDirParent[action.TargetParentID[4:]] == sp {
					continue
				}
			}
			if _, ok := dirRelocateSources[sp]; ok {
				continue
			}
			starts[sp] = struct{}{}
			targetParent := action.TargetParentID
			if targetParent != "" && p.isScannedAncestor(targetParent, sp) {
				stopAt[sp] = targetParent
			}
			if pp := p.scannedDirParents[sp]; pp != "" && pp != p.parentID && action.TargetParentID != pp {
				starts[pp] = struct{}{}
			}
		case moplan.ActionKindMoveAndRenameDir:
			sid := action.SourceID
			if sid == "" {
				continue
			}
			if pp := p.scannedDirParents[sid]; pp != "" && pp != p.parentID {
				starts[pp] = struct{}{}
			}
		}
	}

	chain := map[string]struct{}{}
	for start := range starts {
		cur := start
		stopDir := stopAt[start]
		for depth := 0; cur != "" && cur != p.parentID && depth <= 50; depth++ {
			if stopDir != "" && cur == stopDir {
				break
			}
			chain[cur] = struct{}{}
			cur = p.scannedDirParents[cur]
		}
	}
	if len(chain) == 0 {
		return
	}

	depthOf := func(d string) int {
		depth := 0
		cur := d
		for cur != "" && cur != p.parentID && depth <= 50 {
			cur = p.scannedDirParents[cur]
			depth++
		}
		return depth
	}
	sortedDirs := make([]string, 0, len(chain))
	for d := range chain {
		sortedDirs = append(sortedDirs, d)
	}
	sort.Slice(sortedDirs, func(i, j int) bool { return depthOf(sortedDirs[i]) > depthOf(sortedDirs[j]) })

	wholeMoved := p.wholeMovedSourceDirs()

	dirToDeleteID := map[string]string{}
	for _, d := range sortedDirs {
		if _, skip := wholeMoved[d]; skip {
			continue
		}
		depends := make([]string, 0)
		for _, a := range p.actions {
			if a.Kind == moplan.ActionKindRelocate && a.SourceParentID == d {
				depends = append(depends, a.ID)
			} else if a.Kind == moplan.ActionKindMoveAndRenameDir && p.scannedDirParents[a.SourceID] == d {
				depends = append(depends, a.ID)
			}
		}
		for childDir, childActionID := range dirToDeleteID {
			if p.scannedDirParents[childDir] == d {
				depends = append(depends, childActionID)
			}
		}
		del := p.add(moplan.PlanAction{
			ID:             p.nextID(),
			Kind:           moplan.ActionKindDeleteEmptyDir,
			SourceID:       d,
			SourceName:     p.scannedDirNames[d],
			SourceParentID: p.scannedDirParents[d],
			Reason:         "清理空的源目录",
			DependsOn:      depends,
			Metadata:       map[string]any{"kind_label": "delete_empty_dir"},
		})
		dirToDeleteID[d] = del.ID
	}
}

func (p *Planner) wholeMovedSourceDirs() map[string]struct{} {
	out := map[string]struct{}{}
	for i := range p.actions {
		a := &p.actions[i]
		if a.Kind != moplan.ActionKindMoveAndRenameDir {
			continue
		}
		if whole, _ := a.Metadata["whole_dir_optimization"].(bool); !whole {
			continue
		}
		if a.SourceID != "" {
			out[a.SourceID] = struct{}{}
		}
	}
	return out
}

func (p *Planner) isScannedAncestor(ancestorID, childID string) bool {
	cur := childID
	for depth := 0; cur != "" && depth <= 50; depth++ {
		if cur == ancestorID {
			return true
		}
		cur = p.scannedDirParents[cur]
	}
	return false
}

func contains(list []string, v string) bool {
	for _, item := range list {
		if item == v {
			return true
		}
	}
	return false
}

// 跨父目录不能按原地目录改名执行，沿用建目录和逐文件搬运，保留未纳入计划的内容。
func (p *Planner) planCrossDirFiles(merged map[string]*moplan.PlanAction) {
	targets := map[string]string{}
	for i := range p.actions {
		a := &p.actions[i]
		if a.Kind != moplan.ActionKindRelocate || a.SourceParentID == a.TargetParentID || a.Status == "skipped" {
			continue
		}
		label := a.Metadata["kind_label"]
		if label != "dir_rename" && label != "season_dir_rename" {
			continue
		}
		targets[a.SourceID] = a.ID
		a.Kind = moplan.ActionKindEnsureDir
		a.DependsOn = nil
		a.Reason = "确保目录存在: " + a.TargetName
	}
	targetDir := func(dir string) string {
		if id := targets[dir]; id != "" {
			return id
		}
		// 季目录已是标准名时没有改名动作，合并作品仍要保留这一层。
		winner := merged[p.scannedDirParents[dir]]
		name := p.scannedDirNames[dir]
		if winner == nil || !rules.IsSeasonDirName(name) {
			return ""
		}
		id := strings.TrimPrefix(p.ensureDirAction(winner.SourceID, name), "ref:")
		targets[dir] = id
		return id
	}
	for i, a := range p.actions {
		if a.Kind != moplan.ActionKindRelocate || a.Status == "skipped" || a.TargetParentID != a.SourceParentID {
			continue
		}
		if id := targetDir(a.SourceParentID); id != "" {
			p.actions[i].TargetParentID = "ref:" + id
			p.actions[i].DependsOn = append(p.actions[i].DependsOn, id)
		}
	}
	for _, f := range p.namedFiles {
		a := f.action
		if id := targetDir(a.SourceParentID); id != "" {
			a.TargetParentID = "ref:" + id
			a.DependsOn = []string{id}
		} else if winner := merged[a.SourceParentID]; winner != nil {
			a.TargetParentID = winner.SourceID
			a.DependsOn = []string{winner.ID}
		} else {
			p.skip(f.entry.item, moplan.SkipNormal, f.reason)
			continue
		}
		a.ID, a.TargetName = p.nextID(), a.SourceName
		p.add(a)
		p.planMetaFollowers(f.entry, a.ID)
	}
}
