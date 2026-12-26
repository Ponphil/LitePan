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

	"litepan/internal/cache"
	"litepan/internal/domain"
	"litepan/internal/file"
	mediarules "litepan/internal/mediaorganize/rules"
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
	recordChange   scanChangeRecorder
	branchListings map[string][]domain.FileItem // 复用本轮分支校验时已读取的目录
	forceFullScope bool                         // 扫描完整任务范围，沿用原触发方式的清理保护
}

type ScanResult struct {
	ScannedCount       int64
	GeneratedCount     int64 // 界面统计，含同步下载的元数据
	UpdatedCount       int64 // 界面统计，含 full_sync 的未变化重写
	RemovedCount       int64
	StrmGeneratedCount int64  // 本次实际新增的 STRM 文件，事件判据
	StrmUpdatedCount   int64  // 本次实际更新/迁移的 STRM 文件，事件判据
	Protected          bool   // 安全保护阻止了本次本地清理
	ProtectReason      string // 保护原因（写入任务状态与通知）
	Failures           []ScanFailure
	fullScope          bool
}

type scanScope struct {
	parentID    string
	relDirs     []string
	recursive   bool
	baseEntry   bool
	autoMonitor bool
	remotePath  string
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

func ScanTask(ctx context.Context, task *domain.StrmTask, deps ScanDeps, runMode string) (result ScanResult, scanErr error) {
	failures := deps.Failures
	if failures == nil {
		failures = NewFailureCollector()
	}
	deps.Failures = failures
	useBranch := !deps.forceFullScope && useBranchScan(runMode, task)
	defer func() {
		result.Failures = failures.Items()
		result.fullScope = !useBranch
	}()
	rules := newScanRules(task, deps.Settings)

	root := strings.TrimSpace(deps.StrmDir)
	if root == "" {
		root = "strm"
	}
	enhanced, err := useEnhancedScan(ctx, task, deps, useBranch)
	if err != nil {
		return result, err
	}
	if enhanced {
		return scanEnhancedTask(ctx, task, deps, root, rules, failures, runMode)
	}
	var allBranches []*domain.StrmBranch
	var missing map[string]bool
	if useBranch && deps.Branches != nil {
		if _, err := deps.Branches.DeleteExpired(ctx, task.ID); err != nil {
			return result, err
		}
		allBranches, err = deps.Branches.ListByTask(ctx, task.ID)
		if err != nil {
			return result, err
		}
		if err := validateMonitorBranches(task, allBranches); err != nil {
			return result, err
		}
		if deps.Files != nil {
			deps.branchListings = make(map[string][]domain.FileItem)
			missing, err = validateMonitorBranchIdentities(ctx, task, allBranches, deps.Files, deps.branchListings)
			if err != nil {
				return result, err
			}
		}
	}
	scopes, branchParentIDs := buildScanScopes(task, allBranches, useBranch)
	if len(scopes) == 0 {
		return result, domain.Errorf(domain.CodeValidation, "没有可用分支，请添加入口分支或监控分支后再执行")
	}

	harvest := newScanHarvest(rules.syncMetadata)
	state := harvest.state

	var monitorScopes, childScopes []scanScope
	for _, scope := range scopes {
		if missing[scope.parentID] {
			continue
		}
		if scope.baseEntry {
			children, remoteNames, err := walkBaseBranchEntry(ctx, task, deps, scope, rules,
				branchParentIDs, root, &harvest)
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
	// 只有入口目录确认子目录消失时才清理。单独配置的分支不能凭旧 ID 继续扫。
	for _, branch := range allBranches {
		if branch == nil || !missing[branch.ParentID] {
			continue
		}
		if _, confirmed := skippedParents[branch.ParentID]; !confirmed {
			state.skippedDirs[dirKey(splitRelativePath(branch.RelativePath))] = struct{}{}
			failures.Add(ScanFailureStrm, branch.Path, "在任务源目录下找不到分支，已跳过，请检查分支路径")
		}
	}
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

	return finalizeScan(ctx, task, deps, harvest, rules, root, failures, runMode)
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

func newScanHarvest(syncMetadata bool) scanHarvest {
	h := scanHarvest{
		state: &branchScanState{
			skippedDirs:    make(map[string]struct{}),
			remoteChildren: make(map[string]map[string]struct{}),
		},
	}
	if syncMetadata {
		h.state.metadataDirs = make(map[string]metadataDirectory)
		h.dirHasMedia = make(map[string]bool)
		h.subtreeHasMedia = make(map[string]bool)
	}
	return h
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
	writer := strmFileWriter{
		root: f.root, outputDir: f.rules.outputRelDir, baseURL: f.deps.BaseURL, mode: mode,
		isoFilename: f.deps.Settings.ISOFilenameEnabled, sign: f.deps.SignEnabled, migrateISO: !onlyMissing, owners: owners,
		recordChange: f.deps.recordChange,
	}
	seen := make(map[string]struct{}, len(selected))
	for _, item := range selected {
		if f.ctx.Err() != nil {
			break
		}
		result.ScannedCount++
		plan, err := writer.plan(item)
		if plan.action == strmFileTooLong {
			addOversizedPathFailure(f.failures, ScanFailureStrm, plan.relPath, false)
			continue
		}
		relSlash := filepath.ToSlash(plan.relPath)
		seen[relSlash] = struct{}{}
		if plan.action == strmFileConflict {
			f.failures.Add(ScanFailureStrm, relSlash, "已存在无法确认归属的 STRM，已保留")
			continue
		}
		action := plan.action
		if err == nil {
			action, err = writer.apply(plan)
		}
		if err != nil {
			f.failures.Add(ScanFailureStrm, relSlash, err.Error())
			continue
		}
		switch action {
		case strmFileCreate:
			result.GeneratedCount++
			result.StrmGeneratedCount++
		case strmFileUpdate:
			result.UpdatedCount++
			if plan.action == strmFileUpdate || plan.moveLegacy {
				result.StrmUpdatedCount++
			}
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
			recordChange: f.deps.recordChange,
		})
		result.GeneratedCount += syncResult.Downloaded
		result.RemovedCount += syncResult.Deleted
		if err != nil {
			return err
		}
	}
	if !cleanupEnabled {
		return nil
	}
	removed, err := plan.apply(f.ctx, f.deps.recordChange)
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
	runMode string,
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
	if err := ctx.Err(); err != nil {
		return result, err
	}
	cleanupEnabled := task.ScanMode == domain.StrmScanModeIncrementalUpdate || task.ScanMode == domain.StrmScanModeFullSync
	var plan scanCleanupPlan
	if cleanupEnabled && protectReason == "" {
		folder := localTaskDir("", rules.outputRelDir, nil)
		var err error
		plan, err = scanCleanup(ctx, root, folder, state.cleanupScopes, seen, state.skippedDirs, state.remoteChildren, owners.owns, failures)
		if err != nil {
			return result, err
		}
		// 只有自动任务受清理数量阈值限制。
		if runMode != domain.StrmRunModeFull && runMode != domain.StrmRunModeBranch {
			protectReason = plan.protectReason()
		}
	}

	if protectReason != "" {
		result.Protected = true
		result.ProtectReason = protectReason
		if deps.recordChange != nil {
			for path := range plan.stale {
				deps.recordChange.add(domain.StrmRunProtected, "strm", path, "")
			}
		}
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
	return result, nil
}

func useBranchScan(runMode string, task *domain.StrmTask) bool {
	return runMode == domain.StrmRunModeBranch ||
		(runMode != domain.StrmRunModeFull && task.BranchCheckEnabled)
}

func validateMonitorBranches(task *domain.StrmTask, branches []*domain.StrmBranch) error {
	for _, branch := range branches {
		if branch == nil {
			continue
		}
		if branch.AccountID > 0 && branch.AccountID != task.AccountID {
			return domain.Errorf(domain.CodeValidation, "监控分支所属账号与任务不一致，请删除后重新添加该监控分支")
		}
		parentID := strings.Trim(branch.ParentID, "/")
		path := branch.Path
		relativePath := strings.Trim(branch.RelativePath, "/")
		if !branchPathWithinTask(task.Path, path) {
			return domain.Errorf(domain.CodeValidation, "监控分支目录超出任务源目录（%s），请删除后重新添加该监控分支", path)
		}
		if branch.BranchType == domain.StrmBranchTypeBase &&
			pathMatchesIgnoringSeparators(strings.Trim(task.Path, "/"), strings.Trim(path, "/")) {
			if taskParent := strings.Trim(task.ParentID, "/"); taskParent != "" && parentID != taskParent {
				return domain.Errorf(domain.CodeValidation, "监控分支目录与当前任务根不一致（%s），请删除后重新添加该监控分支", path)
			}
			continue
		}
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

func validateMonitorBranchIdentities(ctx context.Context, task *domain.StrmTask, branches []*domain.StrmBranch, files *file.Service, lists map[string][]domain.FileItem) (map[string]bool, error) {
	missing := make(map[string]bool)
	list := func(parentID string) ([]domain.FileItem, error) {
		key := cache.NormalizeDirParentID(parentID)
		if items, ok := lists[key]; ok {
			return items, nil
		}
		items, err := files.List(ctx, task.AccountID, parentID, true)
		if err == nil {
			lists[key] = items
		}
		return items, err
	}
	for _, branch := range branches {
		if branch == nil {
			continue
		}
		parentID, err := resolveMonitorBranchDirectoryID(task, branch.RelativePath, list)
		if err != nil {
			if appErr, ok := domain.AsAppError(err); ok && appErr.Code == domain.CodeNotFound {
				missing[branch.ParentID] = true
				continue
			}
			return nil, domain.Errorf(domain.CodeValidation, "监控分支目录校验失败（%s）：%v", branch.Path, err)
		}
		if parentID != cache.NormalizeDirParentID(branch.ParentID) {
			return nil, domain.Errorf(
				domain.CodeValidation,
				"监控分支目录 ID 不属于当前任务源目录（%s），请删除后重新添加该监控分支",
				branch.Path,
			)
		}
	}
	return missing, nil
}

func resolveMonitorBranchDirectoryID(task *domain.StrmTask, relativePath string, list func(string) ([]domain.FileItem, error)) (string, error) {
	parentID := cache.NormalizeDirParentID(task.ParentID)
	relativePath = strings.Trim(relativePath, "/")
	if relativePath == "" {
		return parentID, nil
	}
	for _, part := range strings.Split(relativePath, "/") {
		if part == "" {
			return "", domain.Errorf(domain.CodeValidation, "监控分支相对路径不合法")
		}
		items, err := list(parentID)
		if err != nil {
			return "", err
		}
		var found *domain.FileItem
		segment := SafeName(part)
		for i := range items {
			if !items[i].IsDir || SafeName(items[i].Name) != segment {
				continue
			}
			if found != nil {
				return "", domain.Errorf(domain.CodeValidation, "监控分支路径存在多个同名目录")
			}
			found = &items[i]
		}
		if found == nil {
			return "", domain.Errorf(domain.CodeNotFound, "监控分支目录不存在")
		}
		parentID = found.ID
	}
	return cache.NormalizeDirParentID(parentID), nil
}

func branchPathWithinTask(taskPath, branchPath string) bool {
	taskPath = strings.Trim(taskPath, "/")
	branchPath = strings.Trim(branchPath, "/")
	if taskPath == "" {
		return true
	}
	return branchPath == taskPath || strings.HasPrefix(branchPath, taskPath+"/")
}

// pathMatchesIgnoringSeparators 比较显示路径和净化路径，兼容目录名中的斜杠。
func pathMatchesIgnoringSeparators(a, b string) bool {
	return SafeName(strings.Trim(a, "/")) == SafeName(strings.Trim(b, "/"))
}

// segmentsBelowRoot 按净化后的前缀匹配根目录，避免把目录名中的斜杠当作层级。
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
	if useBranch {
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
	parentID := task.ParentID
	if strings.TrimSpace(parentID) == "" {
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
	info, err := os.Lstat(localRoot)
	if err != nil || !info.IsDir() {
		return nil
	}
	entries, _ := os.ReadDir(localRoot)
	found := make(map[string]struct{})
	for _, entry := range entries {
		if entry.IsDir() && containsLocalStrm(filepath.Join(localRoot, entry.Name())) {
			found[SafeName(entry.Name())] = struct{}{}
		}
	}
	return found
}

// 分批读取，遇到第一份 STRM 就结束这部影片的查找。
func containsLocalStrm(path string) bool {
	dir, err := os.Open(path)
	if err != nil {
		return false
	}
	defer dir.Close()
	for {
		entries, err := dir.ReadDir(64)
		for _, entry := range entries {
			if entry.IsDir() {
				if containsLocalStrm(filepath.Join(path, entry.Name())) {
					return true
				}
			} else if strings.EqualFold(filepath.Ext(entry.Name()), ".strm") {
				return true
			}
		}
		if err != nil {
			return false
		}
	}
}

func addTemporaryBranch(ctx context.Context, task *domain.StrmTask, deps ScanDeps, scope scanScope) {
	branch := &domain.StrmBranch{
		TaskID: task.ID, AccountID: task.AccountID, ParentID: scope.parentID,
		Path: scope.remotePath, RelativePath: dirKey(scope.relDirs),
		Recursive: true, RetentionDays: 30, ExpiresAt: time.Now().Add(30 * 24 * time.Hour),
		BranchType: domain.StrmBranchTypeTemporary, Source: "auto", Status: "running",
	}
	_, err := deps.Branches.Create(ctx, branch)
	if deps.Log == nil {
		return
	}
	if err != nil {
		deps.Log.Warn("自动创建临时监控分支失败", "path", branch.Path, "err", err)
		return
	}
	deps.Log.Debug("自动创建临时监控分支", "path", branch.Path)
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
	if items, ok := deps.branchListings[cache.NormalizeDirParentID(parentID)]; ok {
		return items, false, nil
	}
	items, err = deps.Files.List(ctx, task.AccountID, parentID, false)
	if err != nil && looksLikeNotFound(err) {
		items, err = deps.Files.List(ctx, task.AccountID, parentID, true)
	}
	if err != nil {
		if looksLikeNotFound(err) {
			path := dirRelPath(relDirs)
			if path == "" {
				path = "."
			}
			deps.Failures.Add(ScanFailureStrm, path, "远端目录不可访问，已跳过："+err.Error())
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
				if rules.syncMetadata {
					markSubtreeMedia(harvest.subtreeHasMedia, childRel)
				}
				continue
			}
			branchParentIDs[childID] = struct{}{}
			childScopes = append(childScopes, scanScope{
				parentID:    childID,
				relDirs:     childRel,
				recursive:   true,
				autoMonitor: deps.Branches != nil,
				remotePath:  joinRemotePath(scope.remotePath, name),
			})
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
	if localHasMedia && rules.syncMetadata {
		harvest.dirHasMedia[dirKey(relDirs)] = true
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
		localHasMedia := false
		var dirMeta []metadataItem
		var metadataChildren []node
		// 只用入口新发现目录的第一层判断是否追更，复用本次列目录结果。
		detectSeries := scope.autoMonitor && n.parentID == scope.parentID
		series := false
		for i := range items {
			item := items[i]
			name := item.Name
			if item.IsDir {
				childNames[SafeName(name)] = struct{}{}
				if matchesKeywordRules(name, rules.excludeDirs) {
					continue
				}
				if detectSeries && !series {
					series = mediarules.IsSeasonDirName(name) || mediarules.IsEpisodeRangeDirName(name)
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
				if detectSeries && !series {
					series = episodeNamePattern.MatchString(name)
				}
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
		if series {
			addTemporaryBranch(ctx, task, deps, scope)
		}
		if scope.recursive && !n.metadataOnly {
			recordRemoteChildren(state.remoteChildren, n.relDirs, childNames)
		}
		if localHasMedia && rules.syncMetadata {
			stack = append(stack, metadataChildren...)
			harvest.dirHasMedia[dirKey(n.relDirs)] = true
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

func removeStaleStrmAndSameStemSidecars(root *os.Root, strmPath string, record scanChangeRecorder) (bool, error) {
	if err := root.Remove(strmPath); err != nil {
		return false, err
	}
	record.add(domain.StrmRunRemoved, "strm", strmPath, "本次扫描范围内没有对应源文件")
	base := filepath.Base(strmPath)
	ext := filepath.Ext(base)
	if ext == "" {
		return true, nil
	}
	stem := base[:len(base)-len(ext)]
	if stem == "" {
		return true, nil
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
		return true, err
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
		if err := root.Remove(p); err == nil {
			record.add(domain.StrmRunRemoved, "metadata", p, "随同名 STRM 清理")
		} else if !os.IsNotExist(err) {
			return true, err
		}
	}

	return true, nil
}

func isSharedMediaSidecar(name string) bool {
	return mediarules.IsSharedMediaSidecarName(name)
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
