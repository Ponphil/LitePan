package strm

import (
	"context"
	"fmt"
	"log/slog"
	"slices"
	"sort"
	"strings"
	"time"

	"litepan/internal/domain"
	"litepan/internal/driver"
)

const (
	enhancedDirCacheBatchSize   = 100
	enhancedDirResolveRetryWait = 250 * time.Millisecond
)

type unresolvedEnhancedDir struct {
	fileCount int
	examples  []string
	reason    string
}

func describeEnhancedDirs(entries []driver.FullListEntry) map[string]unresolvedEnhancedDir {
	details := make(map[string]unresolvedEnhancedDir, 64)
	for _, entry := range entries {
		pid := strings.TrimSpace(entry.ParentID)
		detail := details[pid]
		detail.fileCount++
		if name := strings.TrimSpace(entry.Name); name != "" && len(detail.examples) < 3 {
			detail.examples = append(detail.examples, name)
		}
		details[pid] = detail
	}
	return details
}

func useEnhancedScan(ctx context.Context, task *domain.StrmTask, deps ScanDeps, runMode string) (bool, error) {
	if !deps.Settings.Tool115TreeEnabled || !task.Recursive {
		return false, nil
	}
	if deps.Files == nil || deps.DirCache == nil {
		return false, nil
	}
	if runMode == domain.StrmRunModeBranch {
		return false, nil
	}
	if task.BranchCheckEnabled && runMode != domain.StrmRunModeFull {
		return false, nil
	}
	return deps.Files.SupportsFullList(ctx, task.AccountID)
}

// scanEnhancedTask 以 cur=0 全量清单替代逐目录递归：
// 拉清单 → pid→路径 翻译（缓存 + get_info 补漏）→ 构建候选 → 复用 finalizeScan 生成/同步/清理。
func scanEnhancedTask(
	ctx context.Context,
	task *domain.StrmTask,
	deps ScanDeps,
	root string,
	rules scanRules,
	failures *FailureCollector,
) (ScanResult, error) {
	var result ScanResult
	log := deps.Log
	if log == nil {
		log = slog.Default()
	}

	inventory, err := deps.Files.ListAllFiles(ctx, task.AccountID, task.ParentID)
	if err != nil {
		return result, err
	}
	entries := inventory.Entries
	dirDetails := describeEnhancedDirs(entries)
	dirPaths, unresolved, err := resolveDirPaths(ctx, deps, task.AccountID, task.ParentID, dirDetails)
	if err != nil {
		return result, err
	}
	pathConflict := inventory.IncompleteReason
	if len(entries) == 0 && pathConflict == "" {
		pathConflict = "115 全量清单为空，无法确认远端目录是否真实为空，本次已停止本地清理"
		log.Warn("115 STRM 增强返回空清单，本次不清理本地文件",
			"task_id", task.ID, "task_name", task.Name, "account_id", task.AccountID, "parent_id", task.ParentID)
	}
	if len(unresolved) == 0 && pathConflict == "" {
		if derr := pruneDirCache(ctx, deps, task, entries); derr != nil {
			log.Warn("STRM 目录缓存清理失败", "account_id", task.AccountID, "err", derr.Error())
		}
	} else if len(unresolved) > 0 {
		log.Info("115 STRM 增强检测到失效目录，本次跳过映射清理", "task_id", task.ID,
			"task_name", task.Name, "account_id", task.AccountID, "directory_count", len(unresolved))
	}
	if len(unresolved) > 0 {
		ids := make([]string, 0, len(unresolved))
		for id := range unresolved {
			ids = append(ids, id)
		}
		sort.Strings(ids)
		for _, id := range ids {
			detail := unresolved[id]
			reason := fmt.Sprintf("%s，已跳过关联的 %d 个文件", detail.reason, detail.fileCount)
			if len(detail.examples) > 0 {
				reason += "；文件示例：" + strings.Join(detail.examples, "、")
			}
			log.Info("115 STRM 增强跳过失效目录", "task_id", task.ID, "task_name", task.Name,
				"account_id", task.AccountID, "directory_id", id, "file_count", detail.fileCount,
				"examples", detail.examples)
			failures.Add(ScanFailureStrm, "远端目录 ID "+id, reason)
		}
	}

	harvest := newScanHarvest()
	state := harvest.state
	state.cleanupBlockedReason = pathConflict
	state.cleanupScopes = []cleanupScope{{recursive: true}}
	state.remoteChildren = nil // 清单不含空目录，禁用目录级清理避免误删
	if len(unresolved) > 0 {
		totalFiles := 0
		for _, detail := range unresolved {
			totalFiles += detail.fileCount
		}
		if state.cleanupBlockedReason == "" {
			state.cleanupBlockedReason = fmt.Sprintf("115 全量清单中有 %d 个目录无法解析，已跳过关联的 %d 个文件，为避免误删，本次不执行本地清理", len(unresolved), totalFiles)
		}
	}

	for _, e := range entries {
		if err := ctx.Err(); err != nil {
			return result, err
		}
		pid := strings.TrimSpace(e.ParentID)
		if _, missing := unresolved[pid]; missing {
			continue
		}
		if matchesKeywordRules(e.Name, rules.excludeFiles) {
			continue
		}
		relDirs, ok := dirPaths[pid]
		if !ok || strings.TrimSpace(e.Name) == "" {
			continue // 远端路径不在任务根范围内，忽略
		}
		if matchesDirKeywordRules(relDirs, rules.excludeDirs) {
			continue
		}
		recordMetadataDirectory(state.metadataDirs, e.ParentID, relDirs)
		classified := rules.classify(e.FileID, e.Name, e.Size, relDirs)
		if classified.hasMedia {
			harvest.candidates = append(harvest.candidates, classified.media)
			harvest.dirHasMedia[dirKey(relDirs)] = true
			markSubtreeMedia(harvest.subtreeHasMedia, relDirs)
			continue
		}
		if classified.hasMetadata {
			harvest.metadataItems = append(harvest.metadataItems, classified.metadata)
		}
	}

	log.Info("STRM 增强扫描完成", "task_id", task.ID, "task_name", task.Name,
		"account_id", task.AccountID, "remote_files", len(entries),
		"candidates", len(harvest.candidates), "mode", "full-list")

	return finalizeScan(ctx, task, deps, harvest, rules, root, failures)
}

func matchesDirKeywordRules(dirs, rules []string) bool {
	for _, dir := range dirs {
		if matchesKeywordRules(dir, rules) {
			return true
		}
	}
	return false
}

// pruneDirCache 清理“任务根范围内、本次清单未出现”的 pid→路径 记录：
// 目录被删除（含其所有子路径）后，下次增强扫描即被清除，不需要定时任务。
// 清单为空、任务根为网盘根、或本次清单覆盖的目录数相对缓存明显缩水时跳过：
// 空清单与缩水清单都可能来自 115 分页异常/限流导致的拉取不完整，误清映射只会放大路径漂移。
func pruneDirCache(ctx context.Context, deps ScanDeps, task *domain.StrmTask, entries []driver.FullListEntry) error {
	if deps.DirCache == nil || len(entries) == 0 {
		return nil
	}
	prefix := strings.Trim(strings.ReplaceAll(strings.TrimSpace(task.Path), "\\", "/"), "/")
	if prefix == "" {
		return nil
	}
	existing, err := deps.DirCache.ListByPathPrefix(ctx, task.AccountID, prefix)
	if err != nil {
		return err
	}
	if len(existing) == 0 {
		return nil
	}
	seen := make(map[string]struct{}, len(entries))
	for _, e := range entries {
		if pid := strings.TrimSpace(e.ParentID); pid != "" {
			seen[pid] = struct{}{}
		}
	}
	// 规模保护：本次清单实际覆盖的目录数不足已有缓存的一半时，判定为拉取不完整，
	// 跳过清理，避免把未扫到的目录误判为“已删除”而清掉映射。
	if len(seen) > 0 && len(seen)*2 < len(existing) {
		return nil
	}
	var stale []string
	for _, rec := range existing {
		if _, ok := seen[rec.DirID]; !ok {
			stale = append(stale, rec.DirID)
		}
	}
	if len(stale) == 0 {
		return nil
	}
	if _, err := deps.DirCache.DeleteByIDs(ctx, task.AccountID, stale); err != nil {
		return err
	}
	return nil
}

// 只有包含任务根 ID 的缓存才能用于扫描，旧缓存按需反查补齐。
func resolveDirPaths(ctx context.Context, deps ScanDeps, accountID int64, rootID string, details map[string]unresolvedEnhancedDir) (map[string][]string, map[string]unresolvedEnhancedDir, error) {
	out := make(map[string][]string, len(details))
	unresolved := make(map[string]unresolvedEnhancedDir)
	ids := make([]string, 0, len(details))
	for pid := range details {
		ids = append(ids, pid)
	}
	sort.Strings(ids)

	var fresh []domain.StrmDirCacheEntry
	now := time.Now()
	flush := func() error {
		if len(fresh) == 0 {
			return nil
		}
		if err := deps.DirCache.UpsertBatch(ctx, fresh); err != nil {
			return err
		}
		fresh = fresh[:0]
		return nil
	}
	for batch := range slices.Chunk(ids, enhancedDirCacheBatchSize) {
		hit, err := deps.DirCache.GetBatch(ctx, accountID, batch)
		if err != nil {
			return nil, nil, err
		}
		for _, pid := range batch {
			entry := hit[pid]
			if rel, ok := enhancedRelativeDirs(pid, rootID, entry.DirPath, entry.AncestorIDs); ok {
				out[pid] = rel
				continue
			}
			detail := details[pid]
			detail.reason = "115 清单缺少父目录 ID"
			if pid != "" {
				path, lookupErr := resolveDirPathWithRetry(ctx, deps, accountID, pid)
				if lookupErr != nil && !isNotFoundError(lookupErr) {
					if err := flush(); err != nil {
						return nil, nil, err
					}
					return nil, nil, fmt.Errorf("核实 STRM 目录 %s 失败：%w", pid, lookupErr)
				}
				if rel, ok := enhancedRelativeDirs(pid, rootID, path.Path, path.AncestorIDs); ok {
					out[pid] = rel
					fresh = append(fresh, domain.StrmDirCacheEntry{
						AccountID: accountID, DirID: pid, DirPath: path.Path, AncestorIDs: path.AncestorIDs, LastSeenAt: now,
					})
					continue
				}
				detail.reason = "115 目录祖先链与任务根 ID 不一致"
				if isNotFoundError(lookupErr) {
					detail.reason = "115 返回目录不存在"
				}
				if _, exists := hit[pid]; exists {
					if _, err := deps.DirCache.DeleteByIDs(ctx, accountID, []string{pid}); err != nil {
						return nil, nil, err
					}
				}
			}
			unresolved[pid] = detail
		}
		if err := flush(); err != nil {
			return nil, nil, err
		}
	}
	return out, unresolved, nil
}

func enhancedRelativeDirs(dirID, taskRootID, path string, ids []string) ([]string, bool) {
	if dirID == "" || len(ids) == 0 || ids[len(ids)-1] != dirID {
		return nil, false
	}
	parts := splitRemotePath(path)
	if len(parts)+1 != len(ids) {
		return nil, false
	}
	switch taskRootID = strings.TrimSpace(taskRootID); taskRootID {
	case "", "0", "/", "root":
		return parts, true
	}
	if rootIndex := slices.Index(ids, taskRootID); rootIndex >= 0 {
		return parts[rootIndex:], true
	}
	return nil, false
}

func resolveDirPathWithRetry(ctx context.Context, deps ScanDeps, accountID int64, dirID string) (domain.RemoteDirPath, error) {
	path, err := deps.Files.ResolveDirPath(ctx, accountID, dirID)
	if err == nil || !isNotFoundError(err) {
		return path, err
	}
	timer := time.NewTimer(enhancedDirResolveRetryWait)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return domain.RemoteDirPath{}, ctx.Err()
	case <-timer.C:
	}
	return deps.Files.ResolveDirPath(ctx, accountID, dirID)
}

func isNotFoundError(err error) bool {
	appErr, ok := domain.AsAppError(err)
	return ok && appErr.Code == domain.CodeNotFound
}

func splitRemotePath(p string) []string {
	p = strings.TrimSpace(p)
	p = strings.ReplaceAll(p, "\\", "/")
	p = strings.Trim(p, "/")
	if p == "" {
		return nil
	}
	parts := strings.Split(p, "/")
	out := make([]string, 0, len(parts))
	for _, s := range parts {
		if s = strings.TrimSpace(s); s != "" {
			out = append(out, s)
		}
	}
	return out
}
