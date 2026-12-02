package moplan

import (
	"fmt"

	"litepan/internal/domain"
)

type TargetNameConflict struct {
	Action      *PlanAction
	SkipReason  string
	OverwriteID string
}

// TargetNameConflicts 按动作顺序检查同一目标目录内的同名项，不修改计划或文件。
func TargetNameConflicts(items []domain.FileItem, actions []*PlanAction, overwrite bool) []TargetNameConflict {
	nameIndex := make(map[string]string, len(items))
	for _, item := range items {
		nameIndex[item.Name] = item.ID
	}
	claimed := make(map[string]struct{}, len(actions))
	var conflicts []TargetNameConflict
	for _, action := range actions {
		if action.Status == "done" || action.Status == "skipped" || action.Status == "failed" {
			continue
		}
		if _, ok := claimed[action.TargetName]; ok {
			conflicts = append(conflicts, TargetNameConflict{Action: action, SkipReason: fmt.Sprintf("另一项也将生成同名「%s」", action.TargetName)})
			continue
		}
		if existingID := nameIndex[action.TargetName]; existingID != "" && existingID != action.SourceID {
			if !overwrite {
				conflicts = append(conflicts, TargetNameConflict{Action: action, SkipReason: "目标已存在同名（未开启覆盖）"})
				continue
			}
			conflicts = append(conflicts, TargetNameConflict{Action: action, OverwriteID: existingID})
		}
		claimed[action.TargetName] = struct{}{}
	}
	return conflicts
}
