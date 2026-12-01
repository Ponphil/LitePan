package strm

import (
	"context"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"litepan/internal/domain"
	"litepan/internal/file"
	"litepan/internal/playback"
)

var episodeNamePattern = regexp.MustCompile(`(?i)(` +
	`s\d{1,2}[\s._-]*e\d{1,3}|` +
	`s\d{1,2}[\s._-]*ep\d{1,3}|` +
	`(?:^|[^a-z0-9])ep?[\s._-]*\d{1,3}(?:[^a-z0-9]|$)|` +
	`第\s*\d{1,4}\s*[集话話]` +
	`)`)

const defaultExtensions = "mp4;mkv;avi;mov;wmv;flv;ts;m2ts;mpg;mpeg;webm;mp3;flac;aac;wav;m4a;iso"

type ScanSettings struct {
	DefaultExtensions      string
	MinFileSizeMB          int
	ConflictPolicy         string
	MetadataExtensions     string
	MetadataSubdirectories string
	MetadataMaxSizeMB      int
	MetadataParentEnabled  bool
	MetadataSyncMode       string
	ISOFilenameEnabled     bool
	Tool115TreeEnabled     bool
}

type ScanDeps struct {
	Files          *file.Service
	Branches       domain.StrmBranchRepository
	DirCache       domain.StrmDirCacheRepository
	Playback       *playback.Service
	StrmDir        string
	BaseURL        string
	Token          string
	isRetiredToken func(string) bool
	SignEnabled    bool
	Secret         []byte
	Settings       ScanSettings
	Log            *slog.Logger
	OnProgress     ScanProgressReporter
	Failures       *FailureCollector
	// ManualCleanupConfirm 允许手动执行超过数量阈值的清理。
	ManualCleanupConfirm bool
}

type ScanResult struct {
	ScannedCount   int64
	GeneratedCount int64
	UpdatedCount   int64
	RemovedCount   int64
	Protected      bool   // 安全保护阻止了本次本地清理
	ProtectReason  string // 保护原因（写入任务状态与通知）
	Failures       []ScanFailure
}

type scanScope struct {
	parentID   string
	relDirs    []string
	recursive  bool
	baseEntry  bool
	remotePath string
}

type cleanupScope struct {
	relDirs   []string
	recursive bool
}

type scanRules struct {
	mediaExts        map[string]struct{}
	metadataExts     map[string]struct{}
	metadataSubdirs  map[string]struct{}
	excludeDirs      []string
	excludeFiles     []string
	minMediaBytes    int64
	maxMetadataBytes int64
	syncMetadata     bool
	outputRelDir     string
}

type branchScanState struct {
	skippedDirs          map[string]struct{}
	cleanupScopes        []cleanupScope
	remoteChildren       map[string]map[string]struct{}
	metadataDirs         map[string]metadataDirectory
	pendingBranchDeletes []*domain.StrmBranch
	cleanupBlockedReason string
}

func ScanTask(ctx context.Context, task *domain.StrmTask, deps ScanDeps, runMode string) (ScanResult, error) {
	// 手动执行（全部/分支）视为用户已确认网盘状态，放行"远端识别 0"范围的清理
	deps.ManualCleanupConfirm = runMode == domain.StrmRunModeFull || runMode == domain.StrmRunModeBranch
	var result ScanResult
	failures := deps.Failures
	if failures == nil {
		failures = NewFailureCollector()
	}
	log := deps.Log
	if log == nil {
		log = slog.Default()
	}
	rules := newScanRules(task, deps.Settings)

	root := strings.TrimSpace(deps.StrmDir)
	if root == "" {
		root = "strm"
	}
	enhanced, err := useEnhancedScan(ctx, task, deps, runMode)
	if err != nil {
		return result, err
	}
	if enhanced {
		return scanEnhancedTask(ctx, task, deps, root, rules, failures)
	}
	useBranch := useBranchScan(runMode, task)
	var allBranches []*domain.StrmBranch
	if useBranch && deps.Branches != nil {
		_, _ = deps.Branches.DeleteExpired(ctx, task.ID)
		var err error
		allBranches, err = deps.Branches.ListByTask(ctx, task.ID)
		if err != nil {
			return result, err
		}
		if err := validateMonitorBranches(task, allBranches); err != nil {
			return result, err
		}
	}
	scopes, branchParentIDs := buildScanScopes(task, allBranches, useBranch)
	if len(scopes) == 0 {
		return result, nil
	}
	if branchParentIDs == nil {
		branchParentIDs = make(map[string]struct{})
	}

	harvest := newScanHarvest()
	state := harvest.state

	var monitorScopes, childScopes []scanScope
	for _, scope := range scopes {
		if scope.baseEntry {
			children, remoteNames, err := walkBaseBranchEntry(ctx, task, deps, scope, rules,
				branchParentIDs, root, &harvest, log)
			if err != nil {
				return result, err
			}
			if remoteNames != nil {
				recordRemoteChildren(state.remoteChildren, scope.relDirs, remoteNames)
			}
			state.cleanupScopes = append(state.cleanupScopes, cleanupScope{relDirs: scope.relDirs, recursive: false})
			childScopes = append(childScopes, children...)
			continue
		}
		monitorScopes = append(monitorScopes, scope)
	}

	skippedParents, pendingBranchDeletes := findMonitorBranchesMissingRemote(allBranches, state.remoteChildren)
	state.pendingBranchDeletes = pendingBranchDeletes
	for _, branch := range pendingBranchDeletes {
		state.cleanupScopes = append(state.cleanupScopes, cleanupScope{
			relDirs:   splitRelativePath(branch.RelativePath),
			recursive: true,
		})
	}
	for _, scope := range monitorScopes {
		if _, skip := skippedParents[scope.parentID]; skip {
			continue
		}
		state.cleanupScopes = append(state.cleanupScopes, cleanupScope{relDirs: scope.relDirs, recursive: scope.recursive})
		if err := walkScope(ctx, task, deps, scope, rules, &harvest); err != nil {
			return result, err
		}
	}
	for _, scope := range childScopes {
		state.cleanupScopes = append(state.cleanupScopes, cleanupScope{relDirs: scope.relDirs, recursive: true})
		if err := walkScope(ctx, task, deps, scope, rules, &harvest); err != nil {
			return result, err
		}
	}

	return finalizeScan(ctx, task, deps, harvest, rules, root, failures)
}

func newScanRules(task *domain.StrmTask, settings ScanSettings) scanRules {
	mediaExts := parseExtensions(task.Extensions)
	if len(mediaExts) == 0 {
		mediaExts = parseExtensions(settings.DefaultExtensions)
	}
	if len(mediaExts) == 0 {
		mediaExts = parseExtensions(defaultExtensions)
	}
	maxMetadataBytes := int64(settings.MetadataMaxSizeMB) * 1024 * 1024
	if settings.MetadataMaxSizeMB <= 0 {
		maxMetadataBytes = 0
	}
	return scanRules{
		mediaExts:        mediaExts,
		metadataExts:     parseExtensions(settings.MetadataExtensions),
		metadataSubdirs:  parseMetadataSubdirectories(settings.MetadataSubdirectories),
		excludeDirs:      parseKeywordRules(task.ExcludeDirKeywords),
		excludeFiles:     parseKeywordRules(task.ExcludeFileKeywords),
		minMediaBytes:    int64(settings.MinFileSizeMB) * 1024 * 1024,
		maxMetadataBytes: maxMetadataBytes,
		syncMetadata:     task.SyncMetadata,
		outputRelDir:     TaskRelDir(task.GroupDir, task.OutputFolder),
	}
}

func (r scanRules) classify(fileID, name string, size int64, relDirs []string) classifiedScanFile {
	return classifyScanFile(fileID, name, r.outputRelDir, size, relDirs,
		r.mediaExts, r.metadataExts, r.minMediaBytes, r.maxMetadataBytes, r.syncMetadata)
}

type scanHarvest struct {
	candidates      []mediaCandidate
	metadataItems   []metadataItem
	state           *branchScanState
	dirHasMedia     map[string]bool
	subtreeHasMedia map[string]bool
}

func newScanHarvest() scanHarvest {
	return scanHarvest{
		state: &branchScanState{
			skippedDirs:    make(map[string]struct{}),
			remoteChildren: make(map[string]map[string]struct{}),
			metadataDirs:   make(map[string]metadataDirectory),
		},
		dirHasMedia:     make(map[string]bool),
		subtreeHasMedia: make(map[string]bool),
	}
}

type scanFinalizer struct {
	ctx      context.Context
	task     *domain.StrmTask
	deps     ScanDeps
	rules    scanRules
	root     string
	failures *FailureCollector
	log      *slog.Logger
}

func (f scanFinalizer) writeStrm(selected []mediaCandidate, owners scanOwnership, onlyMissing bool) (ScanResult, map[string]struct{}) {
	var result ScanResult
	mode := f.task.ScanMode
	if onlyMissing {
		mode = domain.StrmScanModeIncrementalMissing
	}
	seen := make(map[string]struct{}, len(selected))
	for _, item := range selected {
		result.ScannedCount++
		relPath := LocalRelPath(f.rules.outputRelDir, item.relDirs, item.fileName, f.deps.Settings.ISOFilenameEnabled)
		if addOversizedPathFailure(f.failures, ScanFailureStrm, relPath, false) {
			continue
		}
		seen[filepath.ToSlash(relPath)] = struct{}{}
		canReplace := func(path string) bool { return owners.canReplace(path, item) }
		if mode != domain.StrmScanModeIncrementalMissing {
			path := filepath.Join(f.root, relPath)
			if _, err := os.Lstat(path); err == nil && !canReplace(path) {
				f.failures.Add(ScanFailureStrm, filepath.ToSlash(relPath), "已存在无法确认归属的 STRM，已保留")
				continue
			}
		}
		if !onlyMissing {
			if _, err := MigrateLegacyISOStrmFile(f.root, f.rules.outputRelDir, item.relDirs, item.fileName, item.fileID, f.deps.Settings.ISOFilenameEnabled, canReplace); err != nil {
				f.failures.Add(ScanFailureStrm, filepath.ToSlash(relPath), err.Error())
				continue
			}
		}
		url := BuildPlayURL(f.deps.BaseURL, f.task.AccountID, item.fileID, item.fileName, f.deps.Token, f.deps.SignEnabled, f.deps.Secret)
		created, updated, err := writeStrmFile(f.root, relPath, url, mode)
		if err != nil {
			f.failures.Add(ScanFailureStrm, filepath.ToSlash(relPath), err.Error())
			continue
		}
		if created {
			result.GeneratedCount++
		} else if updated {
			result.UpdatedCount++
		}
	}
	return result, seen
}

func (f scanFinalizer) syncAndCleanup(result *ScanResult, harvest scanHarvest, cleanupEnabled bool, plan scanCleanupPlan) error {
	state := harvest.state
	if f.task.SyncMetadata && len(state.metadataDirs) > 0 {
		syncResult, err := syncMetadata(f.ctx, metadataSyncRequest{
			AccountID:    f.task.AccountID,
			Root:         f.root,
			OutputFolder: f.rules.outputRelDir,
			Mode:         f.deps.Settings.MetadataSyncMode,
			Extensions:   f.rules.metadataExts,
			MaxSizeBytes: f.rules.maxMetadataBytes,
			RemoteItems:  filterMetadataItems(harvest.metadataItems, harvest.dirHasMedia, harvest.subtreeHasMedia, f.deps.Settings.MetadataParentEnabled, f.rules.metadataSubdirs),
			Directories:  filterMetadataDirectories(state.metadataDirs, harvest.dirHasMedia, harvest.subtreeHasMedia, f.deps.Settings.MetadataParentEnabled, f.rules.metadataSubdirs),
			Subdirs:      f.rules.metadataSubdirs,
			StaleSTRM:    plan.staleSTRM(),
			Files:        f.deps.Files,
			Playback:     f.deps.Playback,
			Failures:     f.failures,
			OnProgress:   f.deps.OnProgress,
		})
		if err != nil {
			return err
		}
		result.GeneratedCount += syncResult.Downloaded
		result.RemovedCount += syncResult.Deleted
	}
	if !cleanupEnabled {
		return nil
	}
	removed, err := plan.apply(f.ctx)
	result.RemovedCount += removed
	if err != nil {
		return err
	}
	deleteMissingMonitorBranches(f.ctx, f.deps, state.pendingBranchDeletes, f.log)
	return nil
}

// finalizeScan 处理候选：冲突选择 → 生成 STRM → 元数据同步 → 清理，普通扫描与增强清单模式共用。
func finalizeScan(
	ctx context.Context,
	task *domain.StrmTask,
	deps ScanDeps,
	harvest scanHarvest,
	rules scanRules,
	root string,
	failures *FailureCollector,
) (ScanResult, error) {
	log := deps.Log
	if log == nil {
		log = slog.Default()
	}
	state := harvest.state
	finalizer := scanFinalizer{ctx: ctx, task: task, deps: deps, rules: rules, root: root, failures: failures, log: log}
	selected, _ := selectConflictWinners(harvest.candidates, deps.Settings.ConflictPolicy)
	harvest.metadataItems = alignMetadataItems(rules.outputRelDir, selected, harvest.metadataItems, deps.Settings.ISOFilenameEnabled, rules.metadataSubdirs)
	owners := scanOwnership{accountID: task.AccountID, parentID: task.ParentID, token: deps.Token, secret: deps.Secret, isRetiredToken: deps.isRetiredToken}
	protectReason := state.cleanupBlockedReason
	result, seen := finalizer.writeStrm(selected, owners, protectReason != "")
	cleanupEnabled := task.ScanMode == domain.StrmScanModeIncrementalUpdate || task.ScanMode == domain.StrmScanModeFullSync
	var plan scanCleanupPlan
	if cleanupEnabled && protectReason == "" {
		folder := localTaskDir("", rules.outputRelDir, nil)
		var err error
		plan, err = scanCleanup(ctx, root, folder, state.cleanupScopes, seen, state.skippedDirs, state.remoteChildren, owners.owns, failures)
		if err != nil {
			return result, err
		}
		if !deps.ManualCleanupConfirm {
			protectReason = plan.protectReason()
		}
	}

	if protectReason != "" {
		result.Protected = true
		result.ProtectReason = protectReason
		log.Warn("strm 扫描安全保护阻止清理", "task_id", task.ID, "task_name", task.Name, "reason", protectReason)
	} else if err := finalizer.syncAndCleanup(&result, harvest, cleanupEnabled, plan); err != nil {
		return result, err
	}

	log.Debug("STRM 扫描完成",
		"task_id", task.ID,
		"scanned", result.ScannedCount,
		"generated", result.GeneratedCount,
		"updated", result.UpdatedCount,
		"removed", result.RemovedCount,
		"failures", failures.Len(),
	)
	result.Failures = failures.Items()
	return result, nil
}

func useBranchScan(runMode string, task *domain.StrmTask) bool {
	return runMode == domain.StrmRunModeBranch ||
		(runMode != domain.StrmRunModeFull && task.BranchCheckEnabled)
}

func validateMonitorBranches(task *domain.StrmTask, branches []*domain.StrmBranch) error {
	for _, branch := range branches {
		if branch == nil || branch.BranchType == domain.StrmBranchTypeBase {
			continue
		}
		parentID := strings.TrimSpace(branch.ParentID)
		path := strings.TrimSpace(branch.Path)
		relativePath := strings.Trim(strings.TrimSpace(branch.RelativePath), "/")
		expectedRelative := branchRelativePath(task.Path, path)
		if parentID != "" && parentID != "0" && path != "" && relativePath != "" &&
			pathMatchesIgnoringSeparators(expectedRelative, relativePath) {
			continue
		}
		if path == "" {
			path = "/"
		}
		return domain.Errorf(
			domain.CodeValidation,
			"监控分支目录异常（%s），为防止误删已停止扫描；请删除后重新添加该监控分支",
			path,
		)
	}
	return nil
}

// pathMatchesIgnoringSeparators 比较两条路径字符串是否指向同一条路径。
//
// 同样的路径有两种等价写法：
//  1. 按目录段拼（例：电影/2024 表示两层目录）；
//  2. 目录名自带斜杠时按净化后的名字存（例：剧集/abc/def/ghi 里的第二段其实就是
//     一个名为 abc/def/ghi 的目录，存成 剧集/abc_def_ghi）。
//
// 字符串本身分不清这两种情况（分隔符和名字里的斜杠是同一种字符），
// 所以两边都先把分隔符折叠掉再比，只要“段内容一致”就算同一条。
// 监控分支校验拿它比对，否则新存的分支会被误判成“监控分支目录异常”而停止扫描。
func pathMatchesIgnoringSeparators(a, b string) bool {
	return SafeName(strings.Trim(a, "/")) == SafeName(strings.Trim(b, "/"))
}

// segmentsBelowRoot 返回 segs 中位于 rootSegs 之下的部分。
//
// 目录名自带斜杠时，一个名字可能在 segs 里被拆成多段（例：一个名为 abc/def/ghi
// 的目录在路径里就是三段），所以不能按段数硬比前缀。这里按「净化后相等」找出
// rootSegs 实际占用的段数 k，返回 segs[k:]；对不上返回 false。
func segmentsBelowRoot(segs, rootSegs []string) ([]string, bool) {
	if len(rootSegs) == 0 {
		return segs, true
	}
	want := strings.ToLower(SafeName(strings.Join(rootSegs, "/")))
	for k := 1; k <= len(segs); k++ {
		if strings.ToLower(SafeName(strings.Join(segs[:k], "/"))) == want {
			return segs[k:], true
		}
	}
	return nil, false
}

func buildScanScopes(task *domain.StrmTask, branches []*domain.StrmBranch, useBranch bool) ([]scanScope, map[string]struct{}) {
	if useBranch && len(branches) > 0 {
		parentIDs := make(map[string]struct{}, len(branches))
		scopes := make([]scanScope, 0, len(branches))
		for _, b := range branches {
			if b == nil {
				continue
			}
			parentIDs[b.ParentID] = struct{}{}
			rel := splitRelativePath(b.RelativePath)
			isBase := b.BranchType == domain.StrmBranchTypeBase
			recursive := b.Recursive
			if isBase {
				recursive = false
			}
			scopes = append(scopes, scanScope{
				parentID:   b.ParentID,
				relDirs:    rel,
				recursive:  recursive,
				baseEntry:  isBase,
				remotePath: strings.TrimRight(strings.TrimSpace(b.Path), "/"),
			})
		}
		return scopes, parentIDs
	}
	parentID := strings.TrimSpace(task.ParentID)
	if parentID == "" {
		parentID = "0"
	}
	return []scanScope{{parentID: parentID, recursive: task.Recursive}}, nil
}

func splitRelativePath(rel string) []string {
	rel = strings.Trim(strings.TrimSpace(rel), "/")
	if rel == "" {
		return nil
	}
	return strings.Split(rel, "/")
}

func localChildDirsWithStrm(root, outputFolder string, relDirs []string) map[string]struct{} {
	localRoot := localTaskDir(root, outputFolder, relDirs)
	info, err := os.Stat(localRoot)
	if err != nil || !info.IsDir() {
		return nil
	}
	found := make(map[string]struct{})
	_ = filepath.WalkDir(localRoot, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if path == localRoot {
			return nil
		}
		rel, relErr := filepath.Rel(localRoot, path)
		if relErr != nil {
			return relErr
		}
		rel = filepath.ToSlash(rel)
		first, _, _ := strings.Cut(rel, "/")
		first = SafeName(first)
		if first == "" {
			return nil
		}
		if d.IsDir() {
			if _, ok := found[first]; ok {
				return fs.SkipDir
			}
			return nil
		}
		if strings.Contains(rel, "/") && strings.EqualFold(filepath.Ext(d.Name()), ".strm") {
			found[first] = struct{}{}
		}
		return nil
	})
	if len(found) == 0 {
		return nil
	}
	return found
}

func looksLikeEpisodeFile(name string, exts map[string]struct{}) bool {
	ext := strings.TrimPrefix(strings.ToLower(filepath.Ext(name)), ".")
	if _, ok := exts[ext]; !ok {
		return false
	}
	return episodeNamePattern.MatchString(name)
}

func shouldAutoAddTemporaryBranch(ctx context.Context, deps ScanDeps, task *domain.StrmTask, folderID string, exts map[string]struct{}) bool {
	if deps.Files == nil {
		return false
	}
	items, err := deps.Files.List(ctx, task.AccountID, folderID, false)
	if err != nil {
		return false
	}
	for i := range items {
		item := items[i]
		if item.IsDir {
			return true
		}
		if looksLikeEpisodeFile(item.Name, exts) {
			return true
		}
	}
	return false
}

// looksLikeNotFound 判断错误是否可视为“目录/对象不存在”。
func looksLikeNotFound(err error) bool {
	if err == nil {
		return false
	}
	if ae, ok := domain.AsAppError(err); ok && ae.Code == domain.CodeNotFound {
		return true
	}
	// 兼容未返回结构化错误码的对象不存在响应。
	return strings.Contains(strings.ToLower(err.Error()), "object not found")
}

// dirRelPath 把相对目录段拼成可读的斜杠路径，用于失败记录。
func dirRelPath(relDirs []string) string {
	if len(relDirs) == 0 {
		return "/"
	}
	return strings.Join(relDirs, "/")
}

// listDirWithNotFoundRetry 三段式列目录：正常列 → not found 强刷一次 → 仍失败则记录并跳过，致命错误返回 err。
func listDirWithNotFoundRetry(ctx context.Context, task *domain.StrmTask, deps ScanDeps, parentID string, relDirs []string) (items []domain.FileItem, skip bool, err error) {
	items, err = deps.Files.List(ctx, task.AccountID, parentID, false)
	if err != nil && looksLikeNotFound(err) {
		items, err = deps.Files.List(ctx, task.AccountID, parentID, true)
	}
	if err != nil {
		if looksLikeNotFound(err) {
			if deps.Failures != nil {
				deps.Failures.Add(ScanFailureStrm, dirRelPath(relDirs), err.Error())
			}
			return nil, true, nil
		}
		return nil, false, err
	}
	return items, false, nil
}

func walkBaseBranchEntry(
	ctx context.Context,
	task *domain.StrmTask,
	deps ScanDeps,
	scope scanScope,
	rules scanRules,
	branchParentIDs map[string]struct{},
	strmRoot string,
	harvest *scanHarvest,
	log *slog.Logger,
) ([]scanScope, map[string]struct{}, error) {
	state := harvest.state
	relDirs := append([]string{}, scope.relDirs...)
	reportScanProgress(deps.OnProgress, ScanPhaseScan, 0, 0, dirProgressLabel(relDirs))
	items, skip, err := listDirWithNotFoundRetry(ctx, task, deps, scope.parentID, relDirs)
	if err != nil {
		return nil, nil, err
	}
	if skip {
		state.skippedDirs[dirKey(relDirs)] = struct{}{}
		return nil, nil, nil
	}
	recordMetadataDirectory(state.metadataDirs, scope.parentID, relDirs)

	currentKey := dirKey(relDirs)
	outputFolder := rules.outputRelDir
	localStrmChildren := localChildDirsWithStrm(strmRoot, outputFolder, relDirs)
	localHasMedia := false
	var dirMeta []metadataItem
	var childScopes []scanScope
	remoteChildNames := make(map[string]struct{})

	for i := range items {
		item := items[i]
		name := item.Name
		if item.IsDir {
			remoteChildNames[SafeName(name)] = struct{}{}
			if matchesKeywordRules(name, rules.excludeDirs) {
				continue
			}
			childID := item.ID
			if _, known := branchParentIDs[childID]; known {
				continue
			}
			childRel := append(append([]string{}, relDirs...), name)
			if _, ok := localStrmChildren[SafeName(name)]; ok {
				state.skippedDirs[dirKey(childRel)] = struct{}{}
				markSubtreeMedia(harvest.subtreeHasMedia, childRel)
				continue
			}
			childRemote := joinRemotePath(scope.remotePath, name)
			childScope := scanScope{
				parentID:   childID,
				relDirs:    childRel,
				recursive:  true,
				remotePath: childRemote,
			}
			if deps.Branches != nil && shouldAutoAddTemporaryBranch(ctx, deps, task, childID, rules.mediaExts) {
				// 必须按「净化后的目录段」拼：目录名自带斜杠时（如 abc/def/ghi），
				// 用原始名字拼会把斜杠当层级，读回来时被拆成多层本地目录。
				relativePath := dirKey(childRel)
				expiresAt := time.Now().Add(30 * 24 * time.Hour)
				branch := &domain.StrmBranch{
					TaskID:        task.ID,
					AccountID:     task.AccountID,
					ParentID:      childID,
					Path:          childRemote,
					RelativePath:  relativePath,
					Recursive:     true,
					RetentionDays: 30,
					ExpiresAt:     expiresAt,
					BranchType:    domain.StrmBranchTypeTemporary,
					Source:        "auto",
					Status:        "running",
				}
				if _, createErr := deps.Branches.Create(ctx, branch); createErr == nil {
					branchParentIDs[childID] = struct{}{}
					if log != nil {
						log.Debug("自动创建临时监控分支", "path", childRemote)
					}
				}
			}
			childScopes = append(childScopes, childScope)
			continue
		}
		if matchesKeywordRules(name, rules.excludeFiles) {
			continue
		}
		classified := rules.classify(item.ID, name, item.Size, relDirs)
		if classified.hasMedia {
			harvest.candidates = append(harvest.candidates, classified.media)
			if deps.OnProgress != nil {
				reportScanProgress(deps.OnProgress, ScanPhaseScan, 0, 1, dirProgressLabel(relDirs))
			}
			localHasMedia = true
			continue
		}
		if classified.hasMetadata {
			dirMeta = append(dirMeta, classified.metadata)
		}
	}
	if localHasMedia {
		harvest.dirHasMedia[currentKey] = true
		markSubtreeMedia(harvest.subtreeHasMedia, relDirs)
	}
	if len(dirMeta) > 0 {
		harvest.metadataItems = append(harvest.metadataItems, dirMeta...)
	}
	if deps.OnProgress != nil {
		reportScanProgress(deps.OnProgress, ScanPhaseScan, 1, 0, dirProgressLabel(relDirs))
	}
	return childScopes, remoteChildNames, nil
}

func joinRemotePath(base, name string) string {
	seg := SafeName(name)
	if base == "" {
		return "/" + seg
	}
	return base + "/" + seg
}

func walkScope(
	ctx context.Context,
	task *domain.StrmTask,
	deps ScanDeps,
	scope scanScope,
	rules scanRules,
	harvest *scanHarvest,
) error {
	state := harvest.state
	type node struct {
		parentID     string
		relDirs      []string
		metadataOnly bool
	}
	stack := []node{{parentID: scope.parentID, relDirs: append([]string{}, scope.relDirs...)}}
	for len(stack) > 0 {
		if err := ctx.Err(); err != nil {
			return err
		}
		n := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		reportScanProgress(deps.OnProgress, ScanPhaseScan, 0, 0, dirProgressLabel(n.relDirs))
		items, skip, err := listDirWithNotFoundRetry(ctx, task, deps, n.parentID, n.relDirs)
		if err != nil {
			return err
		}
		if skip {
			state.skippedDirs[dirKey(n.relDirs)] = struct{}{}
			continue
		}
		recordMetadataDirectory(state.metadataDirs, n.parentID, n.relDirs)
		childNames := make(map[string]struct{})
		dirKey := dirKey(n.relDirs)
		localHasMedia := false
		var dirMeta []metadataItem
		var metadataChildren []node
		for i := range items {
			item := items[i]
			name := item.Name
			if item.IsDir {
				childNames[SafeName(name)] = struct{}{}
				if matchesKeywordRules(name, rules.excludeDirs) {
					continue
				}
				if scope.recursive && !n.metadataOnly {
					childDirs := append(append([]string{}, n.relDirs...), name)
					stack = append(stack, node{parentID: item.ID, relDirs: childDirs})
				} else if !n.metadataOnly && rules.syncMetadata && len(rules.metadataExts) > 0 {
					childDirs := append(append([]string{}, n.relDirs...), name)
					if isMetadataSubdirectory(childDirs, rules.metadataSubdirs) {
						metadataChildren = append(metadataChildren, node{parentID: item.ID, relDirs: childDirs, metadataOnly: true})
					}
				}
				continue
			}
			if matchesKeywordRules(name, rules.excludeFiles) {
				continue
			}
			classified := rules.classify(item.ID, name, item.Size, n.relDirs)
			if classified.hasMedia && !n.metadataOnly {
				harvest.candidates = append(harvest.candidates, classified.media)
				if deps.OnProgress != nil {
					reportScanProgress(deps.OnProgress, ScanPhaseScan, 0, 1, dirProgressLabel(n.relDirs))
				}
				localHasMedia = true
				continue
			}
			if classified.hasMetadata {
				dirMeta = append(dirMeta, classified.metadata)
			}
		}
		if scope.recursive && !n.metadataOnly {
			recordRemoteChildren(state.remoteChildren, n.relDirs, childNames)
		}
		if localHasMedia {
			stack = append(stack, metadataChildren...)
			harvest.dirHasMedia[dirKey] = true
			markSubtreeMedia(harvest.subtreeHasMedia, n.relDirs)
		}
		if len(dirMeta) > 0 {
			harvest.metadataItems = append(harvest.metadataItems, dirMeta...)
		}
		if deps.OnProgress != nil {
			reportScanProgress(deps.OnProgress, ScanPhaseScan, 1, 0, dirProgressLabel(n.relDirs))
		}
	}
	return nil
}

func markSubtreeMedia(m map[string]bool, relDirs []string) {
	for i := 0; i <= len(relDirs); i++ {
		m[dirKey(relDirs[:i])] = true
	}
}

func filterMetadataItems(items []metadataItem, dirHasMedia, subtreeHasMedia map[string]bool, parentEnabled bool, subdirs map[string]struct{}) []metadataItem {
	if len(items) == 0 {
		return nil
	}
	out := make([]metadataItem, 0, len(items))
	seen := make(map[string]int)
	for _, item := range items {
		if dirHasMedia != nil && !includeMetadataDirectory(item.relDirs, dirHasMedia, subtreeHasMedia, parentEnabled, subdirs) {
			continue
		}
		if index, ok := seen[item.relPath]; ok {
			if item.direct && !out[index].direct {
				out[index] = item
			}
			continue
		}
		seen[item.relPath] = len(out)
		out = append(out, item)
	}
	return out
}

func writeStrmFile(root, relPath, url, scanMode string) (created, updated bool, err error) {
	fullPath := filepath.Join(root, relPath)
	_, statErr := os.Lstat(fullPath)
	if statErr != nil && !os.IsNotExist(statErr) {
		return false, false, statErr
	}
	exists := statErr == nil

	switch scanMode {
	case domain.StrmScanModeIncrementalMissing:
		if exists {
			return false, false, nil
		}
		if err := WriteStrmFile(root, relPath, url); err != nil {
			return false, false, err
		}
		return true, false, nil

	case domain.StrmScanModeFullSync:
		if err := WriteStrmFile(root, relPath, url); err != nil {
			return false, false, err
		}
		if exists {
			return false, true, nil
		}
		return true, false, nil

	default:
		if exists {
			old, readErr := os.ReadFile(fullPath)
			if readErr == nil && strings.TrimSpace(string(old)) == strings.TrimSpace(url) {
				return false, false, nil
			}
			if err := WriteStrmFile(root, relPath, url); err != nil {
				return false, false, err
			}
			return false, true, nil
		}
		if err := WriteStrmFile(root, relPath, url); err != nil {
			return false, false, err
		}
		return true, false, nil
	}
}

func parseExtensions(raw string) map[string]struct{} {
	raw = strings.ReplaceAll(raw, ",", ";")
	parts := strings.Split(raw, ";")
	out := make(map[string]struct{}, len(parts))
	for _, p := range parts {
		p = strings.TrimSpace(strings.ToLower(strings.TrimPrefix(p, ".")))
		if p == "" {
			continue
		}
		out[p] = struct{}{}
	}
	return out
}

func recordRemoteChildren(remoteChildren map[string]map[string]struct{}, relDirs []string, names map[string]struct{}) {
	if remoteChildren == nil {
		return
	}
	key := dirKey(relDirs)
	if remoteChildren[key] == nil {
		remoteChildren[key] = make(map[string]struct{}, len(names))
	}
	for name := range names {
		remoteChildren[key][name] = struct{}{}
	}
}

func relDirsFromDirKey(key string) []string {
	key = strings.Trim(key, "/")
	if key == "" {
		return nil
	}
	return strings.Split(key, "/")
}

func localTaskDir(root, outputFolder string, relDirs []string) string {
	parts := make([]string, 0, 1+len(SafeDirSegments(outputFolder))+len(relDirs))
	if strings.TrimSpace(root) != "" {
		parts = append(parts, root)
	}
	parts = append(parts, SafeDirSegments(outputFolder)...)
	local := filepath.Join(parts...)
	for _, dir := range relDirs {
		local = filepath.Join(local, SafeName(dir))
	}
	return local
}

func isMetadataExtension(name string, metaExts map[string]struct{}) bool {
	if len(metaExts) == 0 {
		return false
	}
	ext := strings.TrimPrefix(strings.ToLower(filepath.Ext(name)), ".")
	_, ok := metaExts[ext]
	return ok
}

var strmImageSidecarSuffixes = []string{"", "-poster", "-thumb", "-fanart", "-backdrop", "-banner", "-landscape", "-clearlogo", "-clearart", "-logo", "-discart", "-keyart"}

// removeStaleStrmAndSameStemSidecars 删除过期 STRM 及其专属附件。
func removeStaleStrmAndSameStemSidecars(root *os.Root, strmPath string) error {
	if err := root.Remove(strmPath); err != nil {
		return err
	}
	base := filepath.Base(strmPath)
	ext := filepath.Ext(base)
	if ext == "" {
		return nil
	}
	stem := base[:len(base)-len(ext)]
	if stem == "" {
		return nil
	}
	dir := filepath.Dir(strmPath)
	names := []string{stem + ".nfo", stem + ScrapePendingMarkerName, stem + ScrapeCompleteMarkerName}
	for _, img := range []string{".jpg", ".jpeg", ".png", ".webp", ".bmp", ".gif"} {
		for _, suffix := range strmImageSidecarSuffixes {
			names = append(names, stem+suffix+img)
		}
	}
	entries, err := fs.ReadDir(root.FS(), filepath.ToSlash(dir))
	if err != nil {
		return err
	}
	wanted := make(map[string]bool, len(names))
	for _, name := range names {
		wanted[strings.ToLower(name)] = true
	}
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		name := entry.Name()
		match := wanted[strings.ToLower(name)]
		switch strings.ToLower(filepath.Ext(name)) {
		case ".ass", ".ssa", ".srt", ".vtt", ".sub", ".idx", ".sup", ".smi":
			base := strings.TrimSuffix(name, filepath.Ext(name))
			match = strings.EqualFold(base, stem) || strings.HasPrefix(strings.ToLower(base), strings.ToLower(stem)+".")
			// 带语言标记的字幕优先归属于更长的现存媒体名，避免误删另一版本的字幕。
			for _, other := range entries {
				if !strings.EqualFold(filepath.Ext(other.Name()), ".strm") || other.Name() == filepath.Base(strmPath) {
					continue
				}
				otherStem := strings.TrimSuffix(other.Name(), filepath.Ext(other.Name()))
				if len(otherStem) > len(stem) && (strings.EqualFold(base, otherStem) || strings.HasPrefix(strings.ToLower(base), strings.ToLower(otherStem)+".")) {
					match = false
				}
			}
		}
		if !match {
			continue
		}
		p := filepath.Join(dir, name)
		if err := root.Remove(p); err != nil && !os.IsNotExist(err) {
			return err
		}
	}

	return nil
}

var seasonPosterName = regexp.MustCompile(`^season(?:[0-9]+|-specials)-poster$`)

func isSharedMediaSidecar(name string) bool {
	name = strings.ToLower(name)
	if name == "movie.nfo" || name == "tvshow.nfo" || name == "season.nfo" {
		return true
	}
	ext := filepath.Ext(name)
	switch ext {
	case ".jpg", ".jpeg", ".png", ".webp", ".bmp", ".gif":
		stem := strings.TrimSuffix(name, ext)
		switch stem {
		case "poster", "fanart", "folder", "thumb", "backdrop", "banner", "landscape", "clearlogo", "clearart", "logo", "discart", "keyart":
			return true
		}
		return seasonPosterName.MatchString(stem)
	}
	return false
}

func forEachMissingRemoteChildDir(root, taskFolder string, remoteChildren map[string]map[string]struct{}, visit func(string) error) error {
	for parentKey, remoteNames := range remoteChildren {
		relDirs := relDirsFromDirKey(parentKey)
		if pathHasOversizedComponent(localTaskDir("", taskFolder, relDirs)) {
			continue
		}
		localBase := localTaskDir(root, taskFolder, relDirs)
		entries, err := os.ReadDir(localBase)
		if err != nil {
			if os.IsNotExist(err) {
				continue
			}
			return err
		}
		for _, entry := range entries {
			if !entry.IsDir() {
				continue
			}
			if _, ok := remoteNames[SafeName(entry.Name())]; ok {
				continue
			}
			if err := visit(filepath.Join(localBase, entry.Name())); err != nil {
				return err
			}
		}
	}
	return nil
}

// findMonitorBranchesMissingRemote 只生成“待删除分支”计划，不在安全保护判定前修改数据库。
func findMonitorBranchesMissingRemote(branches []*domain.StrmBranch, baseRemote map[string]map[string]struct{}) (map[string]struct{}, []*domain.StrmBranch) {
	skipped := make(map[string]struct{})
	if len(baseRemote) == 0 {
		return skipped, nil
	}
	var baseBranches []*domain.StrmBranch
	var pending []*domain.StrmBranch
	for _, b := range branches {
		if b == nil {
			continue
		}
		if b.BranchType == domain.StrmBranchTypeBase {
			baseBranches = append(baseBranches, b)
		}
	}
	for _, b := range branches {
		if b == nil {
			continue
		}
		if b.BranchType == domain.StrmBranchTypeBase {
			continue
		}
		if !monitorBranchMissingOnRemote(b, baseBranches, baseRemote) {
			continue
		}
		skipped[b.ParentID] = struct{}{}
		pending = append(pending, b)
	}
	return skipped, pending
}

func deleteMissingMonitorBranches(ctx context.Context, deps ScanDeps, branches []*domain.StrmBranch, log *slog.Logger) {
	if deps.Branches == nil {
		return
	}
	for _, branch := range branches {
		if branch == nil {
			continue
		}
		if err := deps.Branches.Delete(ctx, branch.ID); err != nil {
			if log != nil {
				log.Warn("移除失效监控分支失败", "path", branch.Path, "err", err)
			}
			continue
		}
		if log != nil {
			log.Info("移除失效监控分支", "path", branch.Path)
		}
	}
}

func monitorBranchMissingOnRemote(branch *domain.StrmBranch, bases []*domain.StrmBranch, baseRemote map[string]map[string]struct{}) bool {
	branchRel := splitRelativePath(branch.RelativePath)
	for _, base := range bases {
		baseRel := splitRelativePath(base.RelativePath)
		child, ok := firstChildUnderBase(branchRel, baseRel)
		if !ok {
			continue
		}
		remoteNames, listed := baseRemote[dirKey(baseRel)]
		if !listed {
			continue
		}
		if _, exists := remoteNames[child]; !exists {
			return true
		}
		return false
	}
	return false
}

func firstChildUnderBase(branchRel, baseRel []string) (string, bool) {
	if len(branchRel) == 0 {
		return "", false
	}
	if len(baseRel) == 0 {
		return SafeName(branchRel[0]), true
	}
	if len(branchRel) <= len(baseRel) {
		return "", false
	}
	for i := range baseRel {
		if SafeName(branchRel[i]) != SafeName(baseRel[i]) {
			return "", false
		}
	}
	return SafeName(branchRel[len(baseRel)]), true
}

func isStrmUnderSkipped(strmRel, taskFolder string, skipped map[string]struct{}) bool {
	if len(skipped) == 0 {
		return false
	}
	rel := filepath.ToSlash(strmRel)
	prefix := filepath.ToSlash(filepath.Clean(strings.TrimSpace(taskFolder)))
	if prefix == "." || prefix == "" {
		return false
	}
	if !strings.HasPrefix(rel, prefix+"/") && rel != prefix {
		return false
	}
	suffix := strings.TrimPrefix(rel, prefix+"/")
	for key := range skipped {
		if key == "" {
			// 空 key 表示任务根目录被跳过：保护整个任务目录子树，避免误删任意层级 STRM。
			return true
		}
		if suffix == key || strings.HasPrefix(suffix, key+"/") {
			return true
		}
	}
	return false
}
