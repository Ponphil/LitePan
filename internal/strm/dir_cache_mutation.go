package strm

import (
	"context"
	"strings"

	"litepan/internal/eventbus"
)

// invalidateMutatedDirCache 在目录改名、移动或删除后，使该目录及子孙路径映射失效。
// FileMutated 只提供项目 ID：文件 ID 不会命中目录映射，因而无需公共文件层识别驱动或目录类型。
func (s *Service) invalidateMutatedDirCache(ctx context.Context, event eventbus.FileMutated) {
	if s == nil || s.dirCache == nil || event.AccountID <= 0 || !invalidatesDirPath(event.Op) {
		return
	}
	if err := s.dirCache.DeleteSubtrees(context.WithoutCancel(ctx), event.AccountID, mutationIDs(event)); err != nil && s.log != nil {
		s.log.Warn("strm 目录路径映射失效失败", "account_id", event.AccountID, "op", event.Op, "err", err)
	}
}

func invalidatesDirPath(op string) bool {
	switch strings.ToLower(strings.TrimSpace(op)) {
	case "rename", "move", "delete":
		return true
	default:
		return false
	}
}

func mutationIDs(event eventbus.FileMutated) []string {
	seen := make(map[string]struct{}, len(event.FileIDs)+1)
	out := make([]string, 0, len(event.FileIDs)+1)
	add := func(id string) {
		id = strings.TrimSpace(id)
		if id == "" {
			return
		}
		if _, exists := seen[id]; exists {
			return
		}
		seen[id] = struct{}{}
		out = append(out, id)
	}
	add(event.FileID)
	for _, id := range event.FileIDs {
		add(id)
	}
	return out
}
