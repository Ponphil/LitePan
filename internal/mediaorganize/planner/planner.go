package planner

import (
	"context"
	"encoding/json"
	"fmt"
	"path"
	"regexp"
	"strconv"
	"strings"
	"time"

	"litepan/internal/domain"
	"litepan/internal/mediaorganize/classification"
	"litepan/internal/mediaorganize/moplan"
	"litepan/internal/mediaorganize/recognition"
	"litepan/internal/mediaorganize/rules"
)

type Planner struct {
	ctx       context.Context
	files     FileService
	accountID int64
	cfg       TaskConfig
	settings  Settings
	taskID    string
	tmdb      TMDBClient
	log       LogFunc
	progress  ProgressFunc
	stopFn    StopFunc

	actionSeq         int
	actions           []moplan.PlanAction
	namedFiles        []namedFile
	skippedItems      []map[string]any
	needsMatch        []map[string]any
	scanFailures      []map[string]any
	diagnostics       map[string]any
	scannedDirs       int
	refreshedDirs     map[string]struct{}
	scannedDirNames   map[string]string
	scannedDirParents map[string]string
	scannedFiles      int
	processedBatches  int
	currentDir        string
	maxWorksPerRun    int
	plannedWorkCount  int
	quotaReached      bool

	mediaExts         map[string]struct{}
	metaExts          map[string]struct{}
	mediaTagOrder     []string
	alignMediaTags    bool
	actionType        string
	marker            string
	taskMediaType     string
	recursive         bool
	parentID          string
	targetRootID      string
	useTMDB           bool
	overwriteExisting bool
	tmdbLang          string
	tmdbInterval      time.Duration
	tmdbAvailable     bool
	seasonFolderTpl   string
	tmdbLookupCache   map[tmdbLookupKey]taggedTMDBLookup
	tvSeasonsCache    map[string][]map[string]any
	recognition       recognition.Enhancer
	classification    classification.Enhancer
	deferred          []deferredGroup
	applyingAI        bool
}

func (p *Planner) SetRecognitionEnhancer(enhancer recognition.Enhancer) {
	p.recognition = enhancer
}

func (p *Planner) SetClassificationEnhancer(enhancer classification.Enhancer) {
	p.classification = enhancer
}

func New(
	ctx context.Context,
	files FileService,
	accountID int64,
	cfg TaskConfig,
	settings Settings,
	taskID string,
	tmdb TMDBClient,
	log LogFunc,
	progress ProgressFunc,
	checkStop StopFunc,
) *Planner {
	if settings == nil {
		settings = Settings{}
	}
	if log == nil {
		log = func(string) {}
	}
	if checkStop == nil {
		checkStop = func() error { return nil }
	}
	p := &Planner{
		ctx:               ctx,
		files:             files,
		accountID:         accountID,
		cfg:               cfg,
		settings:          settings,
		taskID:            taskID,
		tmdb:              tmdb,
		log:               log,
		progress:          progress,
		stopFn:            checkStop,
		actions:           make([]moplan.PlanAction, 0),
		skippedItems:      make([]map[string]any, 0),
		diagnostics:       map[string]any{"groups": []map[string]any{}},
		refreshedDirs:     map[string]struct{}{},
		scannedDirNames:   map[string]string{},
		scannedDirParents: map[string]string{},
		tvSeasonsCache:    map[string][]map[string]any{},
	}
	p.loadSettings()
	return p
}

func (p *Planner) loadSettings() {
	extText := extensionSetting(p.settings, "mo_file_extensions", p.cfg.FileExtensions, rules.DefaultMediaExtensions)
	metaText := extensionSetting(p.settings, "mo_metadata_extensions", p.cfg.MetadataExtensions, rules.DefaultMetadataExtensions)
	p.mediaExts = rules.ParseExtensionSet(extText)
	p.metaExts = rules.ParseExtensionSet(metaText)

	tagOrderRaw := strSetting(p.settings, "mo_media_tag_order", "")
	tagOrderConfigured := false
	if tagOrderRaw != "" {
		var order []string
		if err := json.Unmarshal([]byte(tagOrderRaw), &order); err == nil {
			p.mediaTagOrder = order
			tagOrderConfigured = true
		}
	}
	if !tagOrderConfigured {
		p.mediaTagOrder = rules.DefaultMediaTagOrder
	}
	p.alignMediaTags = rules.SettingBool(p.settings["mo_align_media_tags"], false)

	p.actionType = strings.ToLower(strings.TrimSpace(p.cfg.ActionType))
	if p.actionType == "" {
		p.actionType = "move"
	}
	p.marker = ""
	if p.actionType == "rename" {
		p.marker = strings.TrimSpace(p.cfg.RenameMarker)
	}
	p.taskMediaType = strings.ToLower(strings.TrimSpace(p.cfg.MediaType))
	if p.taskMediaType == "" {
		p.taskMediaType = "auto"
	}
	p.recursive = p.cfg.Recursive
	if !p.cfg.Recursive && p.cfg.TargetDirectoryID != "" {
		p.recursive = true
	}
	p.parentID = p.cfg.TargetDirectoryID
	p.targetRootID = p.cfg.TargetRootID
	if p.actionType != "move" {
		p.targetRootID = ""
	}
	p.useTMDB = p.cfg.UseTMDB
	p.overwriteExisting = p.cfg.OverwriteExisting || rules.SettingBool(p.settings["mo_overwrite_existing"], false)
	p.tmdbLang = strSetting(p.settings, "mo_tmdb_language", "zh-CN")
	if ms, ok := p.settings["mo_tmdb_request_interval_ms"]; ok {
		if n, err := strconv.Atoi(fmt.Sprint(ms)); err == nil && n > 0 {
			p.tmdbInterval = time.Duration(n) * time.Millisecond
		}
	}
	if p.tmdbInterval <= 0 {
		p.tmdbInterval = 250 * time.Millisecond
	}
	if n, err := strconv.Atoi(fmt.Sprint(p.settings["mo_max_works_per_run"])); err == nil {
		p.maxWorksPerRun = n
	}
	p.seasonFolderTpl = strings.TrimSpace(p.cfg.SeasonFolderTemplate)
	if p.seasonFolderTpl == "" {
		p.seasonFolderTpl = "Season {season:02d}"
	}
}

func extensionSetting(settings Settings, key, taskValue, fallback string) string {
	if raw, ok := settings[key]; ok {
		if value := strings.TrimSpace(fmt.Sprint(raw)); value != "" {
			return value
		}
		return fallback
	}
	if value := strings.TrimSpace(taskValue); value != "" {
		return value
	}
	return fallback
}

func strSetting(settings Settings, key, fallback string) string {
	if v, ok := settings[key]; ok {
		if s := strings.TrimSpace(fmt.Sprint(v)); s != "" {
			return s
		}
	}
	return fallback
}

func (p *Planner) Build() (*moplan.Plan, error) {
	if err := p.validateTMDB(); err != nil {
		return nil, err
	}
	if err := p.checkStop(); err != nil {
		return nil, err
	}
	if p.parentID == "" {
		return p.finalize(), nil
	}
	if err := p.scanAndPlan(p.parentID); err != nil {
		return nil, err
	}
	if err := p.runRecognitionEnhancement(); err != nil {
		return nil, err
	}
	p.tryWholeDirMoveOptimization()
	p.detectSameWorkDirConflicts()
	p.detectTargetNameConflicts()
	p.planEmptyDirCleanup()
	return p.finalize(), nil
}

func (p *Planner) validateTMDB() error {
	if !p.useTMDB {
		p.log("[计划] 任务未启用 TMDB 匹配，仅使用文件名识别")
		p.diagnostics["tmdb_status"] = "disabled_task"
		p.diagnostics["tmdb_api_key_configured"] = false
		return nil
	}
	apiKey := p.tmdbAPIKey()
	p.diagnostics["tmdb_api_key_configured"] = apiKey != ""
	if apiKey == "" {
		p.log("[计划] 未配置 TMDB API Key，仅使用文件名识别")
		p.diagnostics["tmdb_status"] = "no_api_key"
		return nil
	}
	if p.tmdb == nil {
		p.diagnostics["tmdb_status"] = "unreachable"
		return nil
	}
	p.log("[计划] 验证 TMDB 连通性...")
	ok := p.tmdb.ValidateConnection(p.ctx)
	if err := p.checkStop(); err != nil {
		return err
	}
	p.tmdbAvailable = ok
	if ok {
		p.diagnostics["tmdb_status"] = "available"
		p.log("[计划] TMDB 连通正常")
	} else {
		p.diagnostics["tmdb_status"] = "unreachable"
		p.log("[计划] TMDB 无法连通，将跳过 TMDB 匹配（请检查 API Key、网络或代理）")
	}
	return nil
}

func (p *Planner) tmdbAPIKey() string {
	return strSetting(p.settings, "mo_tmdb_api_key", "")
}

func (p *Planner) finalize() *moplan.Plan {
	if len(p.needsMatch) > 0 {
		p.diagnostics["needs_match"] = append([]map[string]any(nil), p.needsMatch...)
	} else if p.diagnostics != nil {
		p.diagnostics["needs_match"] = []map[string]any{}
	}
	// 诊断：扫描目录数与失败清单，用于区分「目录为空」和「目录没扫到」。
	if p.diagnostics != nil {
		p.diagnostics["scanned_dirs"] = p.scannedDirs
		if len(p.scanFailures) > 0 {
			p.diagnostics["scan_failed"] = append([]map[string]any(nil), p.scanFailures...)
			p.log(fmt.Sprintf("[计划] 有 %d 个目录扫描失败，本次计划可能不完整", len(p.scanFailures)))
		} else {
			p.diagnostics["scan_failed"] = []map[string]any{}
		}
	}
	if len(p.actions) == 0 && len(p.skippedItems) == 0 && len(p.scanFailures) == 0 {
		p.log(fmt.Sprintf("[计划] 已扫描 %d 个目录，未发现可整理的媒体文件（请确认目标目录选对了、且里面确实有视频文件）", p.scannedDirs))
	}
	return &moplan.Plan{
		TaskID:         p.taskID,
		CreatedAt:      time.Now().Format("2006-01-02 15:04:05"),
		TargetRootID:   p.targetRootID,
		TargetParentID: p.parentID,
		Actions:        append([]moplan.PlanAction(nil), p.actions...),
		Skipped:        append([]map[string]any(nil), p.skippedItems...),
		Diagnostics:    p.diagnostics,
	}
}

func (p *Planner) emitProgress() {
	if p.progress == nil {
		return
	}
	groups, _ := p.diagnostics["groups"].([]map[string]any)
	p.progress(Progress{
		Stage:        "planning",
		ScannedDirs:  p.scannedDirs,
		ScannedFiles: p.scannedFiles,
		Groups:       len(groups),
		Actions:      len(p.actions),
		Skipped:      len(p.skippedItems),
		CurrentDir:   p.currentDir,
		PlannedWorks: p.plannedWorkCount,
		MaxWorks:     p.maxWorksPerRun,
		QuotaReached: p.quotaReached,
	})
}

func (p *Planner) nextID() string {
	p.actionSeq++
	return fmt.Sprintf("a%d", p.actionSeq)
}

func (p *Planner) add(action moplan.PlanAction) moplan.PlanAction {
	p.actions = append(p.actions, action)
	return action
}

func (p *Planner) skip(item domain.FileItem, kind, reason string) {
	p.skippedItems = append(p.skippedItems, map[string]any{
		"file_id":   item.ID,
		"file_name": item.Name,
		"skip_kind": kind,
		"reason":    reason,
	})
}

func (p *Planner) isMedia(item domain.FileItem) bool {
	if item.IsDir || !strings.Contains(item.Name, ".") {
		return false
	}
	_, ok := p.mediaExts[rules.FileExtension(item.Name)]
	return ok
}

func (p *Planner) isCategoryDir(name string, items []domain.FileItem) bool {
	if rules.IsGenericMediaDir(name) {
		return true
	}
	directMedia := 0
	childDirs := 0
	seasonDirs := 0
	rangeDirs := 0
	workDirs := 0
	for _, item := range items {
		if p.isMedia(item) {
			directMedia++
		}
		if item.IsDir {
			childDirs++
			if rules.IsSeasonDirName(item.Name) {
				seasonDirs++
			}
			if rules.IsEpisodeRangeDirName(item.Name) {
				rangeDirs++
			}
			if rules.LooksLikeWorkDirName(item.Name) {
				workDirs++
			}
		}
	}
	if directMedia > 0 {
		return false
	}
	if childDirs < 2 {
		return false
	}
	if seasonDirs > 0 || rangeDirs > 0 {
		return false
	}
	return workDirs >= 2 && float64(workDirs)/float64(childDirs) >= 0.5
}

// listDir 每次规划首次读取目录时刷新缓存。
func (p *Planner) listDir(dirID string) ([]domain.FileItem, error) {
	_, refreshed := p.refreshedDirs[dirID]
	items, err := p.files.List(p.ctx, p.accountID, dirID, !refreshed)
	if err == nil && !refreshed {
		p.refreshedDirs[dirID] = struct{}{}
	}
	return items, err
}

func (p *Planner) scanDir(dirID, label string) ([]domain.FileItem, error) {
	if err := p.checkStop(); err != nil {
		return nil, err
	}
	items, err := p.listDir(dirID)
	if err != nil {
		if label == "" {
			label = "目录"
		}
		return nil, fmt.Errorf("%s(%s): %w", label, dirID, err)
	}
	p.scannedDirs++
	if p.scannedDirs%5 == 0 {
		p.emitProgress()
	}
	return items, nil
}

// recordScanFailure 记录扫描失败的目录；计划继续，失败清单进诊断。
func (p *Planner) recordScanFailure(dirID, label string, err error) {
	if label == "" {
		label = "目录"
	}
	p.scanFailures = append(p.scanFailures, map[string]any{
		"id":    dirID,
		"name":  label,
		"error": err.Error(),
	})
	p.log(fmt.Sprintf("[计划] 目录扫描失败，已跳过 %s：%v", label, err))
}

func (p *Planner) scanAndPlan(rootID string) error {
	items, err := p.scanDir(rootID, "根目录")
	if err != nil {
		// 根目录读不到时直接报错，不产出空计划。
		return domain.Errorf(domain.CodeDriverError, "扫描整理目录失败，请确认账号状态正常、目录仍然存在：%v", err)
	}
	source := strings.Trim(p.cfg.TargetDirectory, "/")
	if p.cfg.SourceParentID != "" || (source != "" && p.isSelectedWork(path.Base(source), items)) {
		name, err := p.resolveSelectedDirectory()
		if err != nil {
			return err
		}
		if p.isSelectedWork(name, items) {
			return p.planDirectoryBatches([]rules.Ancestor{{ID: rootID, Name: name}}, items)
		}
	}
	rootEntries := make([]batchEntry, 0)
	for _, item := range items {
		if p.isMedia(item) {
			rootEntries = append(rootEntries, batchEntry{item: item})
		}
	}
	if len(rootEntries) > 0 {
		if err := p.planBatch(rootEntries, "根目录文件"); err != nil {
			return err
		}
	}
	if p.quotaReached || !p.recursive {
		return nil
	}
	for _, item := range items {
		if err := p.checkStop(); err != nil {
			return err
		}
		if p.quotaReached {
			return nil
		}
		if item.IsDir {
			if err := p.walkForBatches(item.ID, []rules.Ancestor{{ID: item.ID, Name: item.Name}}); err != nil {
				return err
			}
		}
	}
	return nil
}

func (p *Planner) resolveSelectedDirectory() (string, error) {
	parentID := p.cfg.SourceParentID
	// 移动模式已经按 ID 读到源目录，不会改动目录本身。旧路径失效时仍可用末级名称识别作品。
	missing := func() (string, error) {
		if p.actionType == "move" && p.cfg.SourceParentID == "" {
			return path.Base(p.cfg.TargetDirectory), nil
		}
		return "", domain.Errorf(domain.CodeNotFound, "所选整理目录已移动或不存在，请重新选择")
	}
	if parentID == "" {
		// 后台任务只保存所选目录的路径和 ID。按路径找上级，最终用 ID 确认作品目录。
		parts := strings.Split(strings.Trim(p.cfg.TargetDirectory, "/"), "/")
		parentID = "0"
		for _, name := range parts[:len(parts)-1] {
			items, err := p.listDir(parentID)
			if err != nil {
				return "", err
			}
			parentID = ""
			for _, item := range items {
				if item.IsDir && item.Name == name {
					parentID = item.ID
					break
				}
			}
			if parentID == "" {
				return missing()
			}
		}
	}
	items, err := p.listDir(parentID)
	if err != nil {
		return "", fmt.Errorf("读取整理目录的上级目录失败: %w", err)
	}
	for _, item := range items {
		if item.IsDir && item.ID == p.parentID {
			p.cfg.SourceParentID = parentID
			return item.Name, nil
		}
	}
	return missing()
}

func (p *Planner) isSelectedWork(name string, items []domain.FileItem) bool {
	if (!rules.LooksLikeWorkDirName(name) && !rules.IsSingleSeasonShowDir(name)) || p.isCategoryDir(name, items) {
		return false
	}
	dir := rules.NormalizeParsedMedia(rules.ParseDirName(name))
	if dir.Year != nil || dir.Season != nil || rules.FindTMDBIDInName(name) != "" {
		return true
	}
	episodes := map[int]struct{}{}
	hasExplicitSeason, hasOtherMedia := false, false
	for _, item := range items {
		if item.IsDir && (rules.IsSeasonDirName(item.Name) || rules.IsEpisodeRangeDirName(item.Name) ||
			strings.Contains(item.Name, "季") && rules.IsCollectionContainerDir(item.Name)) {
			return true
		}
		if !p.isMedia(item) {
			continue
		}
		parsed := rules.NormalizeParsedMedia(rules.ParseFilenameStrict(item.Name))
		if parsed.Title != "" && rules.IsTMDBTitleCompatible(dir.Title, parsed.Title, "") {
			return true
		}
		if parsed.Title != "" || parsed.Episode == nil || *parsed.Episode <= 0 {
			hasOtherMedia = true
			continue
		}
		if rules.HasExplicitSeasonToken(item.Name) {
			hasExplicitSeason = true
		} else {
			episodes[*parsed.Episode] = struct{}{}
		}
	}
	return p.taskMediaType != "movie" && !hasOtherMedia && (hasExplicitSeason || hasConsecutiveEpisodes(episodes))
}

func (p *Planner) walkForBatches(dirID string, ancestors []rules.Ancestor) error {
	if p.quotaReached {
		return nil
	}
	dirName := ""
	if len(ancestors) > 0 {
		dirName = ancestors[len(ancestors)-1].Name
	}
	items, err := p.scanDir(dirID, dirName)
	if err != nil {
		p.recordScanFailure(dirID, dirName, err)
		return nil
	}
	return p.planDirectoryBatches(ancestors, items)
}

func (p *Planner) planDirectoryBatches(ancestors []rules.Ancestor, items []domain.FileItem) error {
	if err := p.checkStop(); err != nil {
		return err
	}
	dirName := ancestors[len(ancestors)-1].Name
	p.recordDirMeta(ancestors)
	batch := make([]batchEntry, 0)
	for _, item := range items {
		if p.isMedia(item) {
			batch = append(batch, batchEntry{item: item, ancestors: cloneAncestors(ancestors)})
		}
	}
	if p.isCategoryDir(dirName, items) {
		if len(batch) > 0 {
			label := dirName
			if label == "" {
				label = "分类目录"
			}
			if err := p.planBatch(batch, label+" 散落文件"); err != nil {
				return err
			}
		}
		for _, child := range items {
			if err := p.checkStop(); err != nil {
				return err
			}
			if p.quotaReached {
				return nil
			}
			if child.IsDir {
				next := append(cloneAncestors(ancestors), rules.Ancestor{ID: child.ID, Name: child.Name})
				if err := p.walkForBatches(child.ID, next); err != nil {
					return err
				}
			}
		}
		return nil
	}
	for _, child := range items {
		if !child.IsDir {
			continue
		}
		next := append(cloneAncestors(ancestors), rules.Ancestor{ID: child.ID, Name: child.Name})
		if err := p.collectDescendants(child.ID, next, &batch); err != nil {
			return err
		}
	}
	if len(batch) > 0 {
		return p.planBatch(batch, dirName)
	}
	return nil
}

func (p *Planner) collectDescendants(dirID string, ancestors []rules.Ancestor, out *[]batchEntry) error {
	dirName := ""
	if len(ancestors) > 0 {
		dirName = ancestors[len(ancestors)-1].Name
	}
	items, err := p.scanDir(dirID, dirName)
	if err != nil {
		p.recordScanFailure(dirID, dirName, err)
		return nil
	}
	p.recordDirMeta(ancestors)
	for _, item := range items {
		if err := p.checkStop(); err != nil {
			return err
		}
		if item.IsDir {
			next := append(cloneAncestors(ancestors), rules.Ancestor{ID: item.ID, Name: item.Name})
			if err := p.collectDescendants(item.ID, next, out); err != nil {
				return err
			}
		} else if p.isMedia(item) {
			*out = append(*out, batchEntry{item: item, ancestors: cloneAncestors(ancestors)})
		}
	}
	return nil
}

func (p *Planner) recordDirMeta(ancestors []rules.Ancestor) {
	if len(ancestors) == 0 {
		return
	}
	cur := ancestors[len(ancestors)-1]
	p.scannedDirNames[cur.ID] = cur.Name
	if len(ancestors) >= 2 {
		p.scannedDirParents[cur.ID] = ancestors[len(ancestors)-2].ID
	} else if cur.ID != p.parentID {
		p.scannedDirParents[cur.ID] = p.parentID
	} else if p.actionType == "rename" {
		p.scannedDirParents[cur.ID] = p.cfg.SourceParentID
	}
}

func cloneAncestors(in []rules.Ancestor) []rules.Ancestor {
	return append([]rules.Ancestor(nil), in...)
}

var shortTitleRe = regexp.MustCompile(`^[A-Za-z0-9._\-]{1,6}$`)

func (p *Planner) isLowConfidenceGroup(key groupKey, items []batchEntry) bool {
	title := strings.TrimSpace(key.title)
	if title == "" {
		return true
	}
	if key.hasYear {
		return false
	}
	if key.hasSeason || key.hasEpisode {
		return false
	}
	for _, entry := range items {
		if entry.fileParsed.Season != nil || entry.fileParsed.Episode != nil {
			return false
		}
		if entry.fileParsed.Year != nil {
			return false
		}
	}
	if p.findExistingTMDBIDInGroup(items) != "" {
		return false
	}
	if shortTitleRe.MatchString(title) {
		return true
	}
	switch strings.ToLower(title) {
	case "video", "movie", "new folder", "未命名", "未分类", "新建文件夹":
		return true
	}
	return false
}

// groupUIDOf 生成组的稳定标识，供手动匹配绑定使用。
func groupUIDOf(key groupKey) string {
	return fmt.Sprintf("%s|%s|%s|%s", key.mediaKind, key.dirID, key.dirName, key.title)
}
