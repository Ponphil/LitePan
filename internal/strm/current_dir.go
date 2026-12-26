package strm

import (
	"context"
	"path/filepath"
	"strings"

	"litepan/internal/domain"
	"litepan/internal/driver"
)

type CurrentDirectoryEntry struct {
	ID    string
	Name  string
	Size  int64
	IsDir bool
}

type CurrentDirectoryResult struct {
	MatchedTaskID      int64
	Created            int64
	Updated            int64
	StrmGeneratedCount int64
	StrmUpdatedCount   int64
	SkippedExisting    int64
	SkippedConflict    int64
	SkippedPathTooLong int64
	Deleted            int64
	MediaCount         int64
	MetadataCreated    int64
	MetadataUploaded   int64
	MetadataDeleted    int64
}

type CurrentDirectoryStatus struct {
	MatchedTaskID   int64
	PendingStrm     int64
	PendingMetadata int64
}

type currentDirWork struct {
	task            *domain.StrmTask
	relDirs         []string
	root            string
	scanCfg         ScanSettings
	rules           scanRules
	selected        []mediaCandidate
	metadataItems   []metadataItem
	metadataDirs    map[string]metadataDirectory
	remoteDirNames  map[string]struct{}
	skippedConflict int64
}

func (s *Service) CheckCurrentDirectoryStatus(ctx context.Context, accountID int64, parentID, currentPath string, currentDirs []string, items []CurrentDirectoryEntry) (CurrentDirectoryStatus, error) {
	var status CurrentDirectoryStatus
	work, err := s.prepareCurrentDirectoryWork(ctx, accountID, parentID, currentPath, currentDirs, items)
	if err != nil {
		return status, err
	}
	if work == nil {
		return status, nil
	}
	status.MatchedTaskID = work.task.ID

	token, err := s.ensureToken(ctx)
	if err != nil {
		return status, err
	}
	writer := s.currentDirectoryWriter(work, token)
	for _, item := range work.selected {
		plan, err := writer.plan(item)
		if err == nil && plan.pending() {
			status.PendingStrm++
		}
	}
	if work.task.SyncMetadata {
		plan, planErr := buildMetadataSyncPlan(ctx, metadataSyncRequest{
			Root:         work.root,
			OutputFolder: work.rules.outputRelDir,
			Mode:         work.scanCfg.MetadataSyncMode,
			Extensions:   work.rules.metadataExts,
			MaxSizeBytes: work.rules.maxMetadataBytes,
			RemoteItems:  work.metadataItems,
			Directories:  work.metadataDirs,
		})
		if planErr != nil {
			return status, planErr
		}
		status.PendingMetadata = int64(len(plan.downloads) + len(plan.uploads) + len(plan.deletes))
	}
	return status, nil
}

func (s *Service) GenerateCurrentDirectory(ctx context.Context, accountID int64, parentID, currentPath string, currentDirs []string, items []CurrentDirectoryEntry) (CurrentDirectoryResult, error) {
	var out CurrentDirectoryResult
	work, err := s.prepareCurrentDirectoryWork(ctx, accountID, parentID, currentPath, currentDirs, items)
	if err != nil {
		return out, err
	}
	if work == nil {
		return out, nil
	}
	releaseFiles, ok := s.TryBeginTaskFileOperation(work.task.ID)
	if !ok {
		return out, domain.Errorf(domain.CodeValidation, "该任务正在运行或刮削元数据，请稍后再试")
	}
	var afterRelease func()
	defer func() {
		releaseFiles()
		if afterRelease != nil {
			afterRelease()
		}
	}()
	out.MatchedTaskID = work.task.ID
	out.MediaCount = int64(len(work.selected))
	out.SkippedConflict = work.skippedConflict

	token, err := s.ensureToken(ctx)
	if err != nil {
		return out, err
	}
	writer := s.currentDirectoryWriter(work, token)
	ctx = driver.WithExtraAPIDelay(ctx, work.task.ApiInterval)

	seen := make(map[string]struct{}, len(work.selected))
	for _, item := range work.selected {
		plan, writeErr := writer.plan(item)
		if plan.action == strmFileTooLong {
			out.SkippedPathTooLong++
			continue
		}
		relSlash := filepath.ToSlash(plan.relPath)
		seen[relSlash] = struct{}{}
		action := plan.action
		if writeErr == nil {
			action, writeErr = writer.apply(plan)
		}
		if writeErr != nil {
			if s.log != nil {
				s.log.Warn("STRM 当前目录写入失败", "path", relSlash, "err", writeErr)
			}
			return out, domain.Errorf(domain.CodeInternal, "STRM 写入失败：%s", relSlash)
		}
		switch action {
		case strmFileCreate:
			out.Created++
			out.StrmGeneratedCount++
		case strmFileUpdate:
			out.Updated++
			if plan.action == strmFileUpdate || plan.moveLegacy {
				out.StrmUpdatedCount++
			}
		case strmFileConflict:
			out.SkippedConflict++
		default:
			out.SkippedExisting++
		}

	}

	var plan scanCleanupPlan
	if work.task.ScanMode == domain.StrmScanModeIncrementalUpdate || work.task.ScanMode == domain.StrmScanModeFullSync {
		var remoteChildren map[string]map[string]struct{}
		if work.task.Recursive {
			remoteChildren = map[string]map[string]struct{}{dirKey(work.relDirs): work.remoteDirNames}
		}
		plan, err = scanCleanup(ctx, work.root, work.rules.outputRelDir, []cleanupScope{{relDirs: work.relDirs}}, seen, nil,
			remoteChildren, writer.owners.owns, NewFailureCollector())
		if err != nil {
			return out, err
		}
	}

	if work.task.SyncMetadata {
		syncResult, syncErr := syncMetadata(ctx, metadataSyncRequest{
			AccountID:    work.task.AccountID,
			Root:         work.root,
			OutputFolder: work.rules.outputRelDir,
			Mode:         work.scanCfg.MetadataSyncMode,
			Extensions:   work.rules.metadataExts,
			MaxSizeBytes: work.rules.maxMetadataBytes,
			RemoteItems:  work.metadataItems,
			Directories:  work.metadataDirs,
			Subdirs:      work.rules.metadataSubdirs,
			StaleSTRM:    plan.staleSTRM(),
			Files:        s.files,
			Playback:     s.playback,
		})
		if syncErr != nil {
			return out, syncErr
		}
		out.MetadataCreated = syncResult.Downloaded
		out.MetadataUploaded = syncResult.Uploaded
		out.MetadataDeleted = syncResult.Deleted
	}

	out.Deleted, err = plan.apply(ctx, nil)
	if err == nil && (out.Created > 0 || out.Updated > 0) {
		// 发布事件前先让本次任务的文件锁释放，避免关联动作立即刮削触发任务时被拒绝。
		afterRelease = func() {
			s.publishStrmUpdated(work.task, ScanResult{
				StrmGeneratedCount: out.StrmGeneratedCount,
				StrmUpdatedCount:   out.StrmUpdatedCount,
				RemovedCount:       out.Deleted,
			}, domain.StrmRunManual)
		}
	}
	return out, err
}

func (s *Service) prepareCurrentDirectoryWork(ctx context.Context, accountID int64, parentID, currentPath string, currentDirs []string, items []CurrentDirectoryEntry) (*currentDirWork, error) {
	if s == nil || s.repo == nil {
		return nil, domain.Errf(domain.CodeNotImplement)
	}
	tasks, err := s.repo.ListByAccount(ctx, accountID)
	if err != nil {
		return nil, err
	}
	task, relDirs := matchTaskForCurrentDirectory(tasks, currentPath, currentDirs)
	if task == nil {
		return nil, nil
	}
	scanCfg := s.scanSettings()
	rules := newScanRules(task, scanCfg)
	candidates, metadataItems, remoteDirNames := classifyCurrentDirectoryEntries(items, relDirs, rules)

	selected, skippedConflict := selectConflictWinners(candidates, scanCfg.ConflictPolicy)
	metadataDirs := make(map[string]metadataDirectory)
	recordMetadataDirectory(metadataDirs, parentID, relDirs)
	if task.SyncMetadata && len(selected) > 0 && len(rules.metadataExts) > 0 && len(rules.metadataSubdirs) > 0 && s.files != nil {
		ctx = driver.WithExtraAPIDelay(ctx, task.ApiInterval)
		for _, item := range items {
			childDirs := append(append([]string{}, relDirs...), item.Name)
			if !item.IsDir || strings.TrimSpace(item.ID) == "" || !isMetadataSubdirectory(childDirs, rules.metadataSubdirs) || matchesKeywordRules(item.Name, rules.excludeDirs) {
				continue
			}
			children, listErr := s.files.List(ctx, accountID, item.ID, false)
			if listErr != nil {
				return nil, listErr
			}
			recordMetadataDirectory(metadataDirs, item.ID, childDirs)
			for _, child := range children {
				if child.IsDir || strings.TrimSpace(child.ID) == "" || matchesKeywordRules(child.Name, rules.excludeFiles) {
					continue
				}
				classified := rules.classify(child.ID, child.Name, child.Size, childDirs)
				if classified.hasMetadata {
					metadataItems = append(metadataItems, classified.metadata)
				}
			}
		}
	}
	metadataItems = alignMetadataItems(rules.outputRelDir, selected, metadataItems, scanCfg.ISOFilenameEnabled, rules.metadataSubdirs)

	return &currentDirWork{
		task:            task,
		relDirs:         relDirs,
		root:            s.strmDir,
		scanCfg:         scanCfg,
		rules:           rules,
		selected:        selected,
		metadataItems:   filterMetadataItems(metadataItems, nil, nil, false, nil),
		metadataDirs:    metadataDirs,
		remoteDirNames:  remoteDirNames,
		skippedConflict: skippedConflict,
	}, nil
}

func classifyCurrentDirectoryEntries(items []CurrentDirectoryEntry, relDirs []string, rules scanRules) ([]mediaCandidate, []metadataItem, map[string]struct{}) {
	var candidates []mediaCandidate
	var metadataItems []metadataItem
	remoteDirNames := make(map[string]struct{})
	for _, item := range items {
		name := strings.TrimSpace(item.Name)
		if name == "" {
			continue
		}
		if item.IsDir {
			remoteDirNames[SafeName(name)] = struct{}{}
			continue
		}
		if strings.TrimSpace(item.ID) == "" || matchesKeywordRules(name, rules.excludeFiles) {
			continue
		}
		classified := rules.classify(item.ID, name, item.Size, relDirs)
		if classified.hasMedia {
			candidates = append(candidates, classified.media)
		} else if classified.hasMetadata {
			metadataItems = append(metadataItems, classified.metadata)
		}
	}
	return candidates, metadataItems, remoteDirNames
}

func (s *Service) currentDirectoryWriter(work *currentDirWork, token string) strmFileWriter {
	return strmFileWriter{
		root: work.root, outputDir: work.rules.outputRelDir, baseURL: s.scanBaseURL(), mode: work.task.ScanMode,
		isoFilename: work.scanCfg.ISOFilenameEnabled, sign: s.SignatureEnabled(), migrateISO: true,
		owners: scanOwnership{accountID: work.task.AccountID, parentID: work.task.ParentID, token: token, secret: s.secret, isRetiredToken: s.settings.IsRetiredStrmToken},
	}
}

func normalizeDisplayPath(path string) string {
	value := "/" + strings.Trim(strings.TrimSpace(path), "/")
	if value == "/" {
		return "/"
	}
	return strings.TrimRight(value, "/")
}

func relativeDisplayDirs(taskPath, currentPath string) ([]string, bool) {
	taskNorm := normalizeDisplayPath(taskPath)
	currentNorm := normalizeDisplayPath(currentPath)
	if currentNorm == taskNorm {
		return nil, true
	}
	prefix := strings.TrimRight(taskNorm, "/") + "/"
	if !strings.HasPrefix(currentNorm, prefix) {
		return nil, false
	}
	rel := strings.Trim(strings.TrimPrefix(currentNorm, prefix), "/")
	if rel == "" {
		return nil, true
	}
	return strings.Split(rel, "/"), true
}

// matchTaskForCurrentDirectory 优先使用目录段保留名称中的斜杠，旧客户端才按显示路径匹配。
func matchTaskForCurrentDirectory(tasks []*domain.StrmTask, currentPath string, currentDirs []string) (*domain.StrmTask, []string) {
	if len(currentDirs) > 0 {
		return matchTaskForDirSegments(tasks, currentDirs)
	}
	return matchTaskForDisplayPath(tasks, currentPath)
}

// matchTaskForDirSegments 用目录段数组匹配任务：命中任务根前缀最深的那个优先。
func matchTaskForDirSegments(tasks []*domain.StrmTask, dirs []string) (*domain.StrmTask, []string) {
	var best *domain.StrmTask
	var bestRel []string
	bestDepth := -1
	for _, task := range tasks {
		if task == nil {
			continue
		}
		rel, ok := segmentsBelowRoot(dirs, splitRemotePath(task.Path))
		if !ok {
			continue
		}
		if depth := len(dirs) - len(rel); depth > bestDepth {
			bestDepth = depth
			best = task
			bestRel = append([]string{}, rel...)
		}
	}
	return best, bestRel
}

func matchTaskForDisplayPath(tasks []*domain.StrmTask, currentPath string) (*domain.StrmTask, []string) {
	currentNorm := normalizeDisplayPath(currentPath)
	var best *domain.StrmTask
	var bestRel []string
	bestLen := -1
	for _, task := range tasks {
		if task == nil {
			continue
		}
		rel, ok := relativeDisplayDirs(task.Path, currentNorm)
		if !ok {
			continue
		}
		taskLen := len(normalizeDisplayPath(task.Path))
		if taskLen > bestLen {
			bestLen = taskLen
			best = task
			bestRel = rel
		}
	}
	return best, bestRel
}
