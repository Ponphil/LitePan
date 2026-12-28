package moplan

import (
	"fmt"

	"litepan/internal/domain"
)

type TargetNameConflict struct {
	Action      *PlanAction
	SkipKind    string
	SkipReason  string
	OverwriteID string
}

// IndexTargetNames 收集同名项，目录优先。
func IndexTargetNames(items []domain.FileItem) map[string]*domain.FileItem {
	index := make(map[string]*domain.FileItem, len(items))
	for i := range items {
		item := &items[i]
		if current := index[item.Name]; current == nil || !current.IsDir {
			index[item.Name] = item
		}
	}
	return index
}

func IsSameDirRename(action *PlanAction) bool {
	if action.Kind != ActionKindRelocate || action.SourceParentID != action.TargetParentID {
		return false
	}
	label, _ := action.Metadata["kind_label"].(string)
	return label == "dir_rename" || label == "season_dir_rename"
}

// TargetNameConflicts 按计划顺序检查同名冲突。
func TargetNameConflicts(items []domain.FileItem, actions []*PlanAction, overwrite bool) []TargetNameConflict {
	nameIndex := IndexTargetNames(items)
	claimed := make(map[string]struct{}, len(actions))
	var conflicts []TargetNameConflict
	for _, action := range actions {
		if action.Status == "done" || action.Status == "skipped" || action.Status == "failed" {
			continue
		}
		if _, ok := claimed[action.TargetName]; ok {
			conflicts = append(conflicts, TargetNameConflict{Action: action, SkipKind: SkipAbnormal, SkipReason: fmt.Sprintf("另一项也将生成同名「%s」", action.TargetName)})
			continue
		}
		target := nameIndex[action.TargetName]
		if target != nil && target.IsDir {
			conflicts = append(conflicts, TargetNameConflict{Action: action, SkipKind: SkipAbnormal, SkipReason: "目标已存在同名目录"})
			continue
		}
		if target != nil && target.ID != "" && target.ID != action.SourceID {
			if IsSameDirRename(action) {
				conflicts = append(conflicts, TargetNameConflict{Action: action, SkipKind: SkipAbnormal, SkipReason: "目标已存在同名文件"})
				continue
			}
			if !overwrite {
				conflicts = append(conflicts, TargetNameConflict{Action: action, SkipKind: SkipNormal, SkipReason: "目标已存在同名（未开启覆盖）"})
				continue
			}
			conflicts = append(conflicts, TargetNameConflict{Action: action, OverwriteID: target.ID})
		}
		claimed[action.TargetName] = struct{}{}
	}
	return conflicts
}
