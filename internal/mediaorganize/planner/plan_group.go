package planner

import (
	"fmt"
	"strings"

	"litepan/internal/mediaorganize/classification"
	"litepan/internal/mediaorganize/moplan"
	"litepan/internal/mediaorganize/rules"
)

func (p *Planner) planGroup(key groupKey, items []batchEntry, alignDefaults map[bucketKey]map[string]any) error {
	return p.planGroupWithMatch(key, items, alignDefaults, nil, true)
}

type plannedGroup struct {
	uid                                  string
	match                                tmdbMatchResult
	isTV                                 bool
	year, season, inferredSeason         *int
	folderName, shortTitle, displayTitle string
	metadata                             map[string]any
	promotedMovieParent, targetWorkRef   string
}

func (p *Planner) planGroupWithMatch(
	key groupKey,
	items []batchEntry,
	alignDefaults map[bucketKey]map[string]any,
	knownMatch *tmdbMatchResult,
	allowRecognition bool,
) error {
	tmdbInfo, ready, err := p.resolveGroupMatch(key, items, alignDefaults, knownMatch, allowRecognition)
	if err != nil || !ready {
		return err
	}

	group, err := p.prepareGroup(key, items, tmdbInfo)
	if err != nil {
		return err
	}
	seasonDirCache := map[int]string{}
	seasonDirRenameCache := map[string]*moplan.PlanAction{}
	for _, entry := range items {
		if err := p.checkStop(); err != nil {
			return err
		}
		if err := p.planGroupFile(key, entry, items, group, alignDefaults, seasonDirCache, seasonDirRenameCache); err != nil {
			return err
		}
	}
	p.planTVRootMetaFollower(key, group)
	return nil
}

func (p *Planner) resolveGroupMatch(
	key groupKey,
	items []batchEntry,
	alignDefaults map[bucketKey]map[string]any,
	knownMatch *tmdbMatchResult,
	allowRecognition bool,
) (tmdbMatchResult, bool, error) {
	existingID := p.findExistingTMDBIDInGroup(items)
	needsSelectedID := key.dirID == p.parentID && p.cfg.SourceParentID != "" &&
		rules.FindTMDBIDInName(key.dirName) == "" && (knownMatch != nil || existingID != "")
	if !needsSelectedID && p.isAlreadyOrganizedRenameGroup(key, items) {
		for _, entry := range items {
			p.skip(entry.item, "已整理")
		}
		return tmdbMatchResult{}, false, nil
	}
	if knownMatch == nil && key.tmdbTypeIssue != "" {
		p.recordNeedsMatch(key, items, key.tmdbTypeIssue, nil)
		for _, entry := range items {
			p.skip(entry.item, key.tmdbTypeIssue)
		}
		return tmdbMatchResult{}, false, nil
	}

	var tmdbInfo tmdbMatchResult
	canMatch := knownMatch == nil && p.useTMDB && p.tmdbAvailable
	if knownMatch != nil {
		tmdbInfo = *knownMatch
	} else if canMatch && existingID != "" {
		var err error
		tmdbInfo, err = p.matchTaggedTMDB(existingID, key.mediaKind)
		if err != nil {
			return tmdbMatchResult{}, false, err
		}
	}
	if strings.TrimSpace(key.title) == "" && tmdbInfo.title == "" {
		if allowRecognition && p.deferForRecognition(key, items, alignDefaults, "无法识别标题，请手动匹配", "无法识别", nil) {
			return tmdbMatchResult{}, false, nil
		}
		p.recordNeedsMatch(key, items, "无法识别标题，请手动匹配", nil)
		for _, entry := range items {
			p.skip(entry.item, "无法识别")
		}
		return tmdbMatchResult{}, false, nil
	}
	if allowRecognition && tmdbInfo.title == "" && p.isLowConfidenceGroup(key, items) {
		if p.deferForRecognition(key, items, alignDefaults, "识别置信度过低，请手动匹配", "识别置信度过低", nil) {
			return tmdbMatchResult{}, false, nil
		}
		p.recordNeedsMatch(key, items, "识别置信度过低，请手动匹配", nil)
		for _, entry := range items {
			p.skip(entry.item, "识别置信度过低")
		}
		return tmdbMatchResult{}, false, nil
	}

	if canMatch && existingID == "" {
		var err error
		tmdbInfo, err = p.matchTMDBForGroup(key, items)
		if err != nil {
			return tmdbMatchResult{}, false, err
		}
	}
	if allowRecognition && p.useTMDB && p.tmdbAvailable && tmdbInfo.tmdbID == "" && existingID == "" {
		matchReason := "TMDB 未匹配到影片，可手动选择"
		skipReason := "未匹配 TMDB"
		if tmdbInfo.ambiguous {
			matchReason = "TMDB 存在多个版本，请手动选择"
			skipReason = "TMDB 存在多个版本"
		}
		if p.deferForRecognition(key, items, alignDefaults, matchReason, skipReason, &tmdbInfo) {
			return tmdbMatchResult{}, false, nil
		}
	}
	if tmdbInfo.ambiguous {
		versions := make([]string, 0, len(tmdbInfo.candidates))
		for _, c := range tmdbInfo.candidates {
			if c.year != "" {
				versions = append(versions, fmt.Sprintf("%s (%s)", c.title, c.year))
			} else {
				versions = append(versions, c.title)
			}
		}
		reason := fmt.Sprintf("TMDB 存在多个版本（%s），请给源文件夹补上年份后重试", strings.Join(versions, " / "))
		cands := make([]map[string]any, 0, len(tmdbInfo.candidates))
		for _, c := range tmdbInfo.candidates {
			cands = append(cands, map[string]any{"title": c.title, "year": c.year})
		}
		p.recordNeedsMatch(key, items, "TMDB 存在多个版本，请手动选择", map[string]any{"candidates": cands})
		for _, entry := range items {
			p.skip(entry.item, reason)
		}
		return tmdbMatchResult{}, false, nil
	}
	if tmdbInfo.tmdbID == "" && existingID != "" {
		tmdbInfo = tmdbMatchResult{tmdbID: existingID, confidence: 0.5}
		p.log(fmt.Sprintf("[计划] 保留原有 TMDB 标识（TMDB 未匹配/不可达）: tmdb-%s", existingID))
	}
	if tmdbInfo.tmdbID == "" {
		p.recordNeedsMatch(key, items, "TMDB 未匹配到影片，可手动选择", nil)
	}

	return tmdbInfo, true, nil
}

func (p *Planner) prepareGroup(key groupKey, items []batchEntry, tmdbInfo tmdbMatchResult) (plannedGroup, error) {
	isTV := key.mediaKind == "tv"
	groupUID := groupUIDOf(key)
	title := strings.TrimSpace(key.title)
	year := key.yearPtr()
	season := key.seasonPtr()
	tmdbID := tmdbInfo.tmdbID
	tmdbTitle := tmdbInfo.tmdbTitle
	tmdbOriginal := tmdbInfo.tmdbOriginal
	inferredSeason := rules.AsFirstInt(tmdbInfo.inferredSeason)
	if isTV && tmdbID != "" && p.useTMDB && p.tmdbAvailable {
		tvSeasons, err := p.getTVSeasons(tmdbID)
		if err != nil {
			return plannedGroup{}, err
		}
		if seriesYear := rules.ResolveTMDBTVSeriesYear(tmdbInfo.raw, tvSeasons); seriesYear != nil {
			year = seriesYear
		} else if tmdbInfo.year != nil && year == nil {
			year = tmdbInfo.year
		}
	} else if tmdbInfo.year != nil && year == nil {
		year = tmdbInfo.year
	}
	if tmdbInfo.title != "" {
		title = tmdbInfo.title
	}
	if inferredSeason != nil {
		isTV = true
		if season == nil {
			season = inferredSeason
		}
	}

	shortTitle := tmdbTitle
	if shortTitle == "" {
		shortTitle = title
	}
	folderInfo := rules.ParsedMedia{Title: shortTitle, Year: year}
	newFolderName := rules.SanitizeFilename(rules.BuildFolderName(folderInfo, tmdbID))
	displayTitle := rules.BuildDisplayTitle(tmdbTitle, tmdbOriginal, title)

	groupDirMeta := map[string]any{"group_uid": groupUID}
	if key.dirName != "" && newFolderName != "" && !rules.IsSameGeneratedName(key.dirName, newFolderName) {
		groupDirMeta["group_old_dir_name"] = key.dirName
		groupDirMeta["group_new_dir_name"] = newFolderName
	}
	classificationDecision := p.classifyGroup(key.mediaKind, tmdbID, tmdbInfo.raw)
	groupDirMeta = mergeMeta(groupDirMeta, classificationMetadata(classificationDecision))

	promotedMovieParent, targetWorkRef := p.planGroupDirectory(key, items, tmdbInfo, newFolderName, classificationDecision)
	return plannedGroup{
		uid:                 groupUID,
		match:               tmdbInfo,
		isTV:                isTV,
		year:                year,
		season:              season,
		inferredSeason:      inferredSeason,
		folderName:          newFolderName,
		shortTitle:          shortTitle,
		displayTitle:        displayTitle,
		metadata:            groupDirMeta,
		promotedMovieParent: promotedMovieParent,
		targetWorkRef:       targetWorkRef,
	}, nil
}

func (p *Planner) planGroupDirectory(
	key groupKey,
	items []batchEntry,
	tmdbInfo tmdbMatchResult,
	newFolderName string,
	classificationDecision classification.Decision,
) (promotedMovieParent, targetWorkRef string) {
	tmdbID := tmdbInfo.tmdbID
	groupUID := groupUIDOf(key)
	parentOfDir := p.parentID
	if key.dirID != "" && len(items) > 0 {
		for _, entry := range items {
			for idx, anc := range entry.ancestors {
				if anc.ID == key.dirID {
					if idx > 0 {
						parentOfDir = entry.ancestors[idx-1].ID
					}
					break
				}
			}
			if parentOfDir != p.parentID {
				break
			}
		}
	}

	if key.dirID == p.parentID && p.cfg.SourceParentID != "" {
		parentOfDir = p.cfg.SourceParentID
	}

	promotedMoveTarget := ""
	if key.mediaKind == "movie" && len(items) > 0 {
		sampleAncestors := items[0].ancestors
		promotedMovieParent = rules.GetPromotedMovieParentID(sampleAncestors, key.dirID, p.parentID, p.scannedDirParents)
		if classificationDecision.Applied {
			promotedMoveTarget = p.classificationParentRef(classificationDecision)
		} else {
			promotedMoveTarget = p.resolvePromotedMovieTargetParent(sampleAncestors, key.dirID)
		}
	}

	promotedMoveRef := ""
	if p.actionType == "move" && key.mediaKind == "movie" && key.dirID != "" && promotedMoveTarget != "" {
		promotedMoveRef = p.ensurePromotedMovieMoveAction(
			key.dirID,
			key.dirName,
			promotedMoveTarget,
			newFolderName,
			tmdbID,
			tmdbInfo.confidenceOr(0.6, tmdbID),
			classificationMetadata(classificationDecision),
		)
	}

	if p.actionType == "rename" && key.dirID != "" && newFolderName != "" && key.dirName != "" {
		targetParentForDir := parentOfDir
		if promotedMovieParent != "" {
			targetParentForDir = promotedMovieParent
		}
		needsRename := !rules.IsSameGeneratedName(key.dirName, newFolderName)
		needsPromote := promotedMovieParent != "" && parentOfDir != promotedMovieParent
		if needsRename || needsPromote {
			dirReason := fmt.Sprintf("作品目录改名 | %s -> %s", key.dirName, newFolderName)
			if tmdbID != "" {
				dirReason += " | tmdb-" + tmdbID
			}
			if needsPromote {
				dirReason = fmt.Sprintf("独立电影移出剧集目录 | %s -> %s", key.dirName, newFolderName)
				if tmdbID != "" {
					dirReason += " | tmdb-" + tmdbID
				}
			}
			p.add(moplan.PlanAction{
				ID:             p.nextID(),
				Kind:           moplan.ActionKindRelocate,
				SourceID:       key.dirID,
				SourceName:     key.dirName,
				SourceParentID: parentOfDir,
				TargetParentID: targetParentForDir,
				TargetName:     chooseTargetDirName(needsRename, key.dirName, newFolderName),
				Reason:         dirReason,
				Confidence:     tmdbInfo.confidenceOr(0.6, tmdbID),
				Metadata: map[string]any{
					"tmdb_id":               tmdbID,
					"media_kind":            key.mediaKind,
					"kind_label":            "dir_rename",
					"group_uid":             groupUID,
					"promoted_from_tv_tree": needsPromote,
				},
			})
		}
	}

	if p.actionType == "move" {
		targetWorkRef = p.ensureWorkDirAction(key, newFolderName, items, promotedMoveRef, classificationDecision)
	}

	return promotedMovieParent, targetWorkRef
}

func (p *Planner) planGroupFile(
	key groupKey,
	entry batchEntry,
	items []batchEntry,
	group plannedGroup,
	alignDefaults map[bucketKey]map[string]any,
	seasonDirCache map[int]string,
	seasonDirRenameCache map[string]*moplan.PlanAction,
) error {
	ext := rules.FileExtension(entry.item.Name)
	currentSeason, currentEpisode, err := p.resolveGroupFileEpisode(entry, group)
	if err != nil {
		return err
	}
	var seasonDirRename *moplan.PlanAction
	if group.isTV && p.actionType == "rename" {
		seasonDirRename = p.ensureSeasonDirRenameAction(
			entry.sourceDirID, entry.sourceDirName, entry.ancestors, key.dirID,
			currentSeason, group.match.tmdbID, seasonDirRenameCache,
		)
		if seasonDirRename != nil {
			seasonDirRename.Metadata["group_uid"] = group.uid
		}
	}

	if group.isTV && currentEpisode == nil && entry.specialLabel == "" {
		p.skip(entry.item, "无法识别集数")
		return nil
	}
	if p.actionType == "rename" && rules.IsAlreadyOrganized(entry.item.Name, p.marker) &&
		!p.renameEntryNeedsPlacement(key, entry) &&
		!p.shouldKeepStructuredFileForTMDBDir(entry, items, group.match.tmdbID) {
		p.skip(entry.item, p.structuredSkipReason(items, group.match.tmdbID))
		return nil
	}

	parsedForTag := entry.fileParsed
	if p.alignMediaTags {
		bkSeason := 0
		if group.isTV && currentSeason != nil {
			bkSeason = *currentSeason
		}
		bk := bucketKey{season: bkSeason, ext: ext}
		if bucketDefaults, ok := alignDefaults[bk]; ok {
			parsedForTag = rules.MergeAlignedMediaTags(parsedForTag, bucketDefaults)
		}
	}
	mediaInfoTag := rules.BuildMediaInfoTags(parsedForTag, p.mediaTagOrder)

	fileInfo := rules.ParsedMedia{
		Title:   group.displayTitle,
		Year:    group.year,
		Season:  currentSeason,
		Episode: currentEpisode,
	}
	base := rules.BuildTargetFilename(fileInfo, p.marker, group.match.tmdbID)
	if base == "" {
		p.skip(entry.item, "无法生成新名")
		return nil
	}
	newBase := rules.SanitizeFilename(base)
	if entry.specialLabel != "" && !strings.Contains(group.displayTitle, entry.specialLabel) {
		newBase += " " + entry.specialLabel
	}
	if entry.partLabel != "" {
		newBase += " " + entry.partLabel
	}
	newFilename := composeFilename(newBase, mediaInfoTag, ext)
	newFilename = rules.FitFilenameBytes(newFilename, p.tmdbLang)
	newMetaBase := stripExt(newFilename, ext)

	isRename := p.actionType == "rename"
	targetParent, deps := p.resolveGroupFileTarget(key, entry, group, currentSeason, seasonDirCache)
	mode := "move"
	if isRename {
		mode = "rename"
		if rules.IsSameGeneratedName(entry.item.Name, newFilename) && targetParent == entry.sourceDirID {
			p.skip(entry.item, "已是目标名")
			return nil
		}
	}

	action := p.add(moplan.PlanAction{
		ID:             p.nextID(),
		Kind:           moplan.ActionKindRelocate,
		SourceID:       entry.item.ID,
		SourceName:     entry.item.Name,
		SourceParentID: entry.sourceDirID,
		TargetParentID: targetParent,
		TargetName:     newFilename,
		Reason:         p.buildReason(key, group.match.tmdbID, group.displayTitle, currentSeason, currentEpisode, isRename),
		Confidence:     group.match.confidenceOr(0.6, group.match.tmdbID),
		DependsOn:      deps,
		Metadata: mergeMeta(map[string]any{
			"tmdb_id":    group.match.tmdbID,
			"media_kind": key.mediaKind,
			"title":      group.shortTitle,
			"mode":       mode,
			"season":     currentSeason,
			"episode":    currentEpisode,
		}, group.metadata),
	})
	if seasonDirRename != nil {
		deps := append([]string(nil), seasonDirRename.DependsOn...)
		deps = append(deps, action.ID)
		seasonDirRename.DependsOn = deps
	}
	p.planMetaFollowers(entry, newMetaBase, action.ID)
	return nil
}

func (p *Planner) resolveGroupFileEpisode(entry batchEntry, group plannedGroup) (*int, *int, error) {
	var currentSeason *int
	var currentEpisode *int
	if group.isTV {
		currentSeason = entry.fileParsed.Season
		currentEpisode = entry.fileParsed.Episode
		// 无明确季标记时，目录季号覆盖默认第一季。
		if currentSeason != nil && *currentSeason == 1 && group.inferredSeason != nil && *group.inferredSeason > 1 &&
			!rules.HasExplicitSeasonToken(entry.item.Name) {
			currentSeason = group.inferredSeason
		}
		if group.match.tmdbID != "" {
			ctx := rules.GetNearestTVDirContext(entry.ancestors)
			if kind, _ := ctx["kind"].(string); kind == "season" {
				if sn := rules.AsFirstInt(ctx["season"]); sn != nil {
					currentSeason = sn
				}
			} else if kind == "special" {
				tvSeasons, err := p.getTVSeasons(group.match.tmdbID)
				if err != nil {
					return nil, nil, err
				}
				var dirYear *int
				if y, ok := ctx["year"].(int); ok {
					dirYear = &y
				}
				dirName, _ := ctx["dir_name"].(string)
				if inferred := rules.InferSeasonFromTMDBSeasons(dirYear, dirName, tvSeasons, true); inferred != nil {
					currentSeason = inferred
				}
			}
		}
		if currentSeason == nil {
			currentSeason = group.inferredSeason
			if currentSeason == nil {
				currentSeason = group.season
			}
		}
	} else {
		currentSeason, currentEpisode = nil, nil
	}

	return currentSeason, currentEpisode, nil
}

func (p *Planner) resolveGroupFileTarget(
	key groupKey,
	entry batchEntry,
	group plannedGroup,
	currentSeason *int,
	seasonDirCache map[int]string,
) (string, []string) {
	targetParent := entry.sourceDirID
	var deps []string
	if p.actionType == "rename" {
		needsTVSeasonPlacement := p.tvFileNeedsSeasonFolderPlacement(key, entry)
		isScattered := p.renameNeedsWorkFolder(entry)
		if needsTVSeasonPlacement {
			workDirRef := p.renameWorkDirRefForSeasonPlacement(key, entry, group.folderName)
			targetParent, deps = p.resolveTargetParentForMove(workDirRef, group.isTV, currentSeason, seasonDirCache)
		} else if isScattered {
			subWorkRef := p.ensureDirAction(entry.sourceDirID, group.folderName)
			if group.isTV {
				targetParent, deps = p.resolveTargetParentForMove(subWorkRef, group.isTV, currentSeason, seasonDirCache)
			} else {
				targetParent = subWorkRef
				if strings.HasPrefix(subWorkRef, "ref:") {
					deps = []string{subWorkRef[4:]}
				}
			}
		} else if key.mediaKind == "movie" && group.promotedMovieParent != "" {
			targetParent = chooseStr(key.dirID, entry.sourceDirID)
		}
	} else {
		targetParent, deps = p.resolveTargetParentForMove(group.targetWorkRef, group.isTV, currentSeason, seasonDirCache)
	}

	return targetParent, deps
}

// recordNeedsMatch 记录需要用户手动匹配的组（供计划预览展示）。
func (p *Planner) recordNeedsMatch(key groupKey, items []batchEntry, reason string, extra map[string]any) {
	sourceIDs := make([]string, 0, len(items))
	for _, item := range items {
		if sourceID := item.item.ID; sourceID != "" {
			sourceIDs = append(sourceIDs, sourceID)
		}
	}
	entry := map[string]any{
		"group_uid":  groupUIDOf(key),
		"media_kind": key.mediaKind,
		"dir_id":     key.dirID,
		"dir_name":   key.dirName,
		"title":      key.title,
		"reason":     reason,
		"count":      len(items),
		"source_ids": sourceIDs,
	}
	if key.hasYear {
		entry["year"] = key.year
	}
	for k, v := range extra {
		entry[k] = v
	}
	p.needsMatch = append(p.needsMatch, entry)
}

func (p *Planner) shouldKeepStructuredFileForTMDBDir(entry batchEntry, items []batchEntry, tmdbID string) bool {
	if tmdbID == "" || p.findExistingTMDBIDInGroup(items) != "" {
		return false
	}
	srcDirName := p.scannedDirNames[entry.sourceDirID]
	return entry.sourceDirID == p.parentID || rules.IsGenericMediaDir(srcDirName)
}

func (p *Planner) structuredSkipReason(items []batchEntry, tmdbID string) string {
	if p.useTMDB && p.tmdbAvailable && tmdbID == "" && p.findExistingTMDBIDInGroup(items) == "" {
		return "未匹配 TMDB"
	}
	return "已整理"
}

func (p *Planner) isAlreadyOrganizedRenameGroup(key groupKey, items []batchEntry) bool {
	if p.actionType != "rename" || len(items) == 0 {
		return false
	}
	if p.useTMDB && p.tmdbAvailable {
		if key.dirID != "" && rules.FindTMDBIDInName(key.dirName) == "" {
			return false
		}
		if p.findExistingTMDBIDInGroup(items) == "" {
			return false
		}
	}
	for _, entry := range items {
		if !rules.IsAlreadyOrganized(entry.item.Name, p.marker) {
			return false
		}
		if p.seasonDirNeedsStandardization(entry) || p.renameEntryNeedsPlacement(key, entry) {
			return false
		}
	}
	return true
}

func (p *Planner) seasonDirNeedsStandardization(entry batchEntry) bool {
	if entry.sourceDirName == "" || entry.fileParsed.Season == nil {
		return false
	}
	if !rules.IsSeasonDirName(entry.sourceDirName) && !rules.IsSpecialContentDirName(entry.sourceDirName) {
		return false
	}
	targetName := rules.BuildSeasonFolderName(entry.fileParsed.Season, p.seasonFolderTpl)
	return targetName != "" && !rules.IsSameGeneratedName(entry.sourceDirName, targetName)
}

func (p *Planner) tvFileNeedsSeasonFolderPlacement(key groupKey, entry batchEntry) bool {
	if key.mediaKind != "tv" || entry.fileParsed.Season == nil {
		return false
	}
	if entry.sourceDirName != "" &&
		(rules.IsSeasonDirName(entry.sourceDirName) || rules.IsSpecialContentDirName(entry.sourceDirName)) &&
		!rules.IsSingleSeasonShowDir(entry.sourceDirName) {
		return false
	}
	if entry.sourceDirID == p.parentID {
		return true
	}
	if rules.IsGenericMediaDir(entry.sourceDirName) {
		return true
	}
	return key.dirID != "" && entry.sourceDirID == key.dirID
}

func (p *Planner) renameEntryNeedsPlacement(key groupKey, entry batchEntry) bool {
	if p.tvFileNeedsSeasonFolderPlacement(key, entry) {
		return true
	}
	if key.mediaKind != "movie" {
		return false
	}
	return p.renameNeedsWorkFolder(entry)
}

// renameNeedsWorkFolder 为根目录、通用媒体目录和合集中的散落文件建立作品目录。
func (p *Planner) renameNeedsWorkFolder(entry batchEntry) bool {
	if entry.sourceDirID == p.parentID && (p.cfg.SourceParentID == "" || entry.sourceDirName == "") {
		return true
	}
	name := entry.sourceDirName
	if name == "" {
		name = p.scannedDirNames[entry.sourceDirID]
	}
	return rules.IsGenericMediaDir(name) || rules.IsCollectionContainerDir(name)
}

func (p *Planner) renameWorkDirRefForSeasonPlacement(key groupKey, entry batchEntry, newFolderName string) string {
	if key.dirID != "" {
		return key.dirID
	}
	if entry.sourceDirID == p.parentID {
		return p.parentID
	}
	return p.ensureDirAction(entry.sourceDirID, newFolderName)
}

func chooseTargetDirName(needsRename bool, oldName, newName string) string {
	if needsRename {
		return newName
	}
	return oldName
}

func composeFilename(base, mediaTag, ext string) string {
	if mediaTag != "" {
		if ext != "" {
			return base + " " + mediaTag + "." + ext
		}
		return base + " " + mediaTag
	}
	if ext != "" {
		return base + "." + ext
	}
	return base
}

func stripExt(filename, ext string) string {
	if ext == "" {
		return filename
	}
	suffix := "." + ext
	if strings.HasSuffix(strings.ToLower(filename), strings.ToLower(suffix)) {
		return filename[:len(filename)-len(suffix)]
	}
	return filename
}

func mergeMeta(base map[string]any, extra map[string]any) map[string]any {
	out := map[string]any{}
	for k, v := range base {
		out[k] = v
	}
	for k, v := range extra {
		out[k] = v
	}
	return out
}

func chooseStr(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

func (p *Planner) buildReason(key groupKey, tmdbID, displayTitle string, season, episode *int, renameOnly bool) string {
	kindText := "电影"
	if key.mediaKind == "tv" {
		kindText = "剧集"
	}
	bits := []string{kindText, displayTitle}
	if key.mediaKind == "tv" && season != nil && episode != nil {
		bits = append(bits, fmt.Sprintf("S%02dE%02d", *season, *episode))
	}
	if tmdbID != "" {
		bits = append(bits, "TMDB "+tmdbID)
	} else if p.applyingAI {
		bits = append(bits, "AI 识别·未经 TMDB 验证")
	} else {
		bits = append(bits, "仅文件名识别")
	}
	if renameOnly {
		bits = append(bits, "原地重命名")
	} else {
		bits = append(bits, "移动并重命名")
	}
	return strings.Join(bits, " | ")
}

func (p *Planner) planMetaFollowers(entry batchEntry, newBase, dependActionID string) {
	if len(p.metaExts) == 0 {
		return
	}
	stem, _ := rules.SplitBasename(entry.item.Name)
	followers, _ := p.diagnostics["meta_followers"].([]map[string]any)
	metaExts := make([]string, 0, len(p.metaExts))
	for e := range p.metaExts {
		metaExts = append(metaExts, e)
	}
	followers = append(followers, map[string]any{
		"file_id":       entry.item.ID,
		"source_dir_id": entry.sourceDirID,
		"old_base":      stem,
		"match_bases":   rules.BuildMetaMatchBases(stem, entry.fileParsed),
		"episode_token": rules.ExtractEpisodeToken(entry.item.Name, entry.fileParsed),
		"new_base":      newBase,
		"depend_on":     dependActionID,
		"meta_exts":     metaExts,
		"action_type":   p.actionType,
	})
	p.diagnostics["meta_followers"] = followers
}

func (p *Planner) planTVRootMetaFollower(key groupKey, group plannedGroup) {
	if p.actionType != "move" || !group.isTV || key.dirID == "" || group.targetWorkRef == "" || len(p.metaExts) == 0 {
		return
	}
	targetActionID, ok := strings.CutPrefix(group.targetWorkRef, "ref:")
	if !ok || targetActionID == "" {
		return
	}
	metaExts := make([]string, 0, len(p.metaExts))
	for ext := range p.metaExts {
		metaExts = append(metaExts, ext)
	}
	followers, _ := p.diagnostics["meta_followers"].([]map[string]any)
	followers = append(followers, map[string]any{
		"scope":         "tv_root",
		"group_uid":     group.uid,
		"source_dir_id": key.dirID,
		"depend_on":     targetActionID,
		"meta_exts":     metaExts,
		"action_type":   p.actionType,
	})
	p.diagnostics["meta_followers"] = followers
}

func (p *Planner) findExistingTMDBIDInGroup(items []batchEntry) string {
	for _, entry := range items {
		if id, _, _ := taggedTMDBName(entry); id != "" {
			return id
		}
	}
	return ""
}

func taggedTMDBName(entry batchEntry) (id, name string, fromFile bool) {
	if id := rules.FindTMDBIDInName(entry.item.Name); id != "" {
		return id, entry.item.Name, true
	}
	for i := len(entry.ancestors) - 1; i >= 0; i-- {
		dir := entry.ancestors[i]
		if id := rules.FindTMDBIDInName(dir.Name); id != "" {
			return id, dir.Name, false
		}
		if dir.ID == entry.standaloneMovieDirID {
			break
		}
	}
	return "", "", false
}
