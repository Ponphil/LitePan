package strm

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"litepan/internal/domain"
	"litepan/internal/driver"
)

const (
	MetadataSyncCloudPrimary  = "cloud_primary"
	MetadataSyncLocalPrimary  = "local_primary"
	MetadataSyncBidirectional = "bidirectional"
)

type metadataFileService interface {
	List(ctx context.Context, accountID int64, parentID string, forceRefresh bool) ([]domain.FileItem, error)
	UploadLocal(ctx context.Context, accountID int64, req driver.LocalUploadRequest) (*driver.LocalUploadResult, error)
}

type metadataDirectory struct {
	ambiguous bool
	parentID  string
	relDirs   []string
}

type localMetadataItem struct {
	parentID string
	fileName string
	relPath  string
	absPath  string
	size     int64
	modTime  time.Time
}

type metadataSyncPlan struct {
	downloads           []metadataItem
	uploads             []localMetadataItem
	deletes             []localMetadataItem
	staleSubdirSidecars []localMetadataItem
}

type metadataSyncRequest struct {
	AccountID    int64
	Root         string
	OutputFolder string
	Mode         string
	Extensions   map[string]struct{}
	MaxSizeBytes int64
	RemoteItems  []metadataItem
	Directories  map[string]metadataDirectory
	Subdirs      map[string]struct{}
	StaleSTRM    func(string) bool
	Files        metadataFileService
	Playback     metadataResolver
	Failures     *FailureCollector
	OnProgress   ScanProgressReporter
	recordChange scanChangeRecorder
}

type metadataSyncResult struct {
	Downloaded int64
	Uploaded   int64
	Deleted    int64
}

type metadataSyncMutationKey struct{}

func withMetadataSyncMutation(ctx context.Context) context.Context {
	return context.WithValue(ctx, metadataSyncMutationKey{}, true)
}

func isMetadataSyncMutation(ctx context.Context) bool {
	marked, _ := ctx.Value(metadataSyncMutationKey{}).(bool)
	return marked
}

func normalizeMetadataSyncMode(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case MetadataSyncCloudPrimary:
		return MetadataSyncCloudPrimary
	case MetadataSyncBidirectional:
		return MetadataSyncBidirectional
	default:
		return MetadataSyncLocalPrimary
	}
}

func recordMetadataDirectory(dirs map[string]metadataDirectory, parentID string, relDirs []string) {
	if dirs == nil {
		return
	}
	key := dirKey(relDirs)
	// 不同远端路径（如“电影”和“电影 ”）可能落到同一本地目录，不能猜测回传位置。
	prev, exists := dirs[key]
	dirs[key] = metadataDirectory{
		ambiguous: prev.ambiguous || (exists && prev.parentID != parentID),
		parentID:  parentID,
		relDirs:   append([]string{}, relDirs...),
	}
}

func filterMetadataDirectories(
	dirs map[string]metadataDirectory,
	dirHasMedia, subtreeHasMedia map[string]bool,
	parentEnabled bool,
	subdirs map[string]struct{},
) map[string]metadataDirectory {
	if len(dirs) == 0 {
		return nil
	}
	out := make(map[string]metadataDirectory)
	for key, dir := range dirs {
		if includeMetadataDirectory(dir.relDirs, dirHasMedia, subtreeHasMedia, parentEnabled, subdirs) {
			out[key] = dir
		}
	}
	return out
}

func parseMetadataSubdirectories(raw string) map[string]struct{} {
	out := make(map[string]struct{})
	for _, part := range strings.Split(strings.ReplaceAll(raw, "；", ";"), ";") {
		name := strings.ToLower(strings.TrimSpace(part))
		if name == "" || name == "." || name == ".." || strings.ContainsAny(name, "/\\\x00") {
			continue
		}
		out[name] = struct{}{}
	}
	return out
}

func isMetadataSubdirectory(relDirs []string, subdirs map[string]struct{}) bool {
	if len(relDirs) == 0 {
		return false
	}
	_, ok := subdirs[strings.ToLower(strings.TrimSpace(relDirs[len(relDirs)-1]))]
	return ok
}

func includeMetadataDirectory(relDirs []string, dirHasMedia, subtreeHasMedia map[string]bool, parentEnabled bool, subdirs map[string]struct{}) bool {
	key := dirKey(relDirs)
	if dirHasMedia[key] || (parentEnabled && subtreeHasMedia[key]) {
		return true
	}
	return isMetadataSubdirectory(relDirs, subdirs) && dirHasMedia[dirKey(relDirs[:len(relDirs)-1])]
}

func syncMetadata(ctx context.Context, req metadataSyncRequest) (metadataSyncResult, error) {
	var result metadataSyncResult
	if len(req.Directories) == 0 || len(req.Extensions) == 0 {
		return result, nil
	}
	reportMetadataActionProgress(req.OnProgress, ScanPhaseMetadataCompare, 0, 0, "")
	plan, err := buildMetadataSyncPlan(ctx, req)
	if err != nil {
		return result, err
	}

	if len(plan.downloads) > 0 && req.Playback != nil {
		syncer := &metadataSyncer{
			playback:     req.Playback,
			failures:     req.Failures,
			onProgress:   req.OnProgress,
			recordChange: req.recordChange,
		}
		result.Downloaded, err = syncer.syncFiles(ctx, req.AccountID, req.Root, plan.downloads)
		if err != nil {
			return result, err
		}
	}

	switch normalizeMetadataSyncMode(req.Mode) {
	case MetadataSyncCloudPrimary:
		if len(pendingMetadataItems(req.Root, plan.downloads, nil)) > 0 {
			return result, nil
		}
		result.Deleted, err = deleteLocalMetadata(ctx, req.Root, plan.deletes, req.Failures, req.OnProgress, req.recordChange, "云端优先，网盘未找到对应元数据")
	case MetadataSyncBidirectional:
		result.Uploaded, err = uploadLocalMetadata(ctx, req.AccountID, plan.uploads, req.Files, req.Failures, req.OnProgress, req.recordChange)
		if err == nil {
			result.Deleted, err = deleteLocalMetadata(ctx, req.Root, plan.staleSubdirSidecars, req.Failures, req.OnProgress, req.recordChange, "清理失去对应 STRM 的子目录附件")
			if err == nil && result.Deleted < int64(len(plan.staleSubdirSidecars)) {
				// 保留旧 STRM，重试时仍可确认附件归属。
				err = fmt.Errorf("部分过期子目录元数据未能清理，已保留关联 STRM")
			}
		}
	}
	return result, err
}

func buildMetadataSyncPlan(ctx context.Context, req metadataSyncRequest) (metadataSyncPlan, error) {
	var plan metadataSyncPlan
	remotePaths := make(map[string]struct{}, len(req.RemoteItems)*2)
	for _, item := range req.RemoteItems {
		remotePaths[metadataPathKey(item.relPath)] = struct{}{}
		if item.legacyRelPath != "" {
			remotePaths[metadataPathKey(item.legacyRelPath)] = struct{}{}
		}
	}
	plan.downloads = pendingMetadataItems(req.Root, req.RemoteItems, req.Failures)
	mode := normalizeMetadataSyncMode(req.Mode)

	keys := make([]string, 0, len(req.Directories))
	for key := range req.Directories {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		if err := ctx.Err(); err != nil {
			return plan, err
		}
		dir := req.Directories[key]
		localDir := localTaskDir(req.Root, req.OutputFolder, dir.relDirs)
		entries, err := os.ReadDir(localDir)
		if err != nil {
			if os.IsNotExist(err) {
				continue
			}
			return plan, err
		}
		var owners map[string]bool
		metadataSubdir := isMetadataSubdirectory(dir.relDirs, req.Subdirs)
		if req.StaleSTRM != nil {
			relDir := localTaskDir("", req.OutputFolder, dir.relDirs)
			owners = make(map[string]bool)
			addMetadataOwners(owners, relDir, entries, req.StaleSTRM)
			if metadataSubdir {
				parentEntries, err := os.ReadDir(filepath.Dir(localDir))
				if err != nil {
					return plan, err
				}
				addMetadataOwners(owners, filepath.Dir(relDir), parentEntries, req.StaleSTRM)
			}
		}
		for _, entry := range entries {
			if entry.IsDir() || !isMetadataExtension(entry.Name(), req.Extensions) {
				continue
			}
			info, err := entry.Info()
			if err != nil || !info.Mode().IsRegular() {
				continue
			}
			if req.MaxSizeBytes > 0 && info.Size() > req.MaxSizeBytes {
				continue
			}
			absPath := filepath.Join(localDir, entry.Name())
			relPath, err := filepath.Rel(req.Root, absPath)
			if err != nil || relPath == "." || strings.HasPrefix(relPath, ".."+string(filepath.Separator)) {
				continue
			}
			if pathHasOversizedComponent(absPath) {
				continue
			}
			if _, exists := remotePaths[metadataPathKey(relPath)]; exists {
				continue
			}
			item := localMetadataItem{
				parentID: dir.parentID,
				fileName: entry.Name(),
				relPath:  relPath,
				absPath:  absPath,
				size:     info.Size(),
				modTime:  info.ModTime(),
			}
			switch mode {
			case MetadataSyncCloudPrimary:
				plan.deletes = append(plan.deletes, item)
			case MetadataSyncBidirectional:
				if dir.ambiguous {
					recordMetadataFailure(req.Failures, relPath, "多个远端目录对应同一本地目录，已跳过元数据回传")
					continue
				}
				if !metadataBelongsToStaleSTRM(item.fileName, owners) {
					plan.uploads = append(plan.uploads, item)
				} else if metadataSubdir {
					// 此处只清理已确认归属的子目录附件。
					plan.staleSubdirSidecars = append(plan.staleSubdirSidecars, item)
				}
			}
		}
	}
	return plan, nil
}

func addMetadataOwners(owners map[string]bool, dir string, entries []os.DirEntry, staleSTRM func(string) bool) {
	for _, entry := range entries {
		name := strings.ToLower(entry.Name())
		if entry.IsDir() || filepath.Ext(name) != ".strm" {
			continue
		}
		stem := strings.TrimSuffix(name, ".strm")
		stale := staleSTRM(filepath.Join(dir, entry.Name()))
		if previous, exists := owners[stem]; exists {
			stale = stale && previous
		}
		owners[stem] = stale
	}
}

func metadataBelongsToStaleSTRM(name string, owners map[string]bool) bool {
	if len(owners) == 0 || isSharedMediaSidecar(name) {
		return false
	}
	name = strings.ToLower(name)
	ext := filepath.Ext(name)
	stem := strings.TrimSuffix(name, ext)
	switch ext {
	case ".nfo":
		return owners[stem]
	case ".ass", ".ssa", ".srt", ".vtt", ".sub", ".idx", ".sup", ".smi":
		for {
			if stale, ok := owners[stem]; ok {
				return stale
			}
			index := strings.LastIndexByte(stem, '.')
			if index < 0 {
				return false
			}
			stem = stem[:index]
		}
	case ".jpg", ".jpeg", ".png", ".webp", ".bmp", ".gif":
		if stale, ok := owners[stem]; ok {
			return stale
		}
		for _, suffix := range strmImageSidecarSuffixes[1:] {
			if owner, found := strings.CutSuffix(stem, suffix); found {
				if stale, ok := owners[owner]; ok {
					return stale
				}
			}
		}
	}
	return false
}

func metadataPathKey(path string) string {
	return strings.ToLower(filepath.ToSlash(filepath.Clean(strings.TrimSpace(path))))
}

func localMetadataUnchanged(item localMetadataItem) bool {
	info, err := os.Stat(item.absPath)
	if err != nil || !info.Mode().IsRegular() {
		return false
	}
	return info.Size() == item.size && info.ModTime().Equal(item.modTime)
}

func deleteLocalMetadata(
	ctx context.Context,
	rootPath string,
	items []localMetadataItem,
	failures *FailureCollector,
	progress ScanProgressReporter,
	record scanChangeRecorder,
	reason string,
) (int64, error) {
	if len(items) == 0 {
		return 0, nil
	}
	root, err := os.OpenRoot(rootPath)
	if err != nil {
		return 0, err
	}
	defer root.Close()
	reportMetadataActionProgress(progress, ScanPhaseMetadataCleanup, 0, len(items), "")
	var deleted int64
	for i, item := range items {
		if err := ctx.Err(); err != nil {
			return deleted, err
		}
		info, err := root.Lstat(item.relPath)
		if os.IsNotExist(err) {
			deleted++
		} else if err != nil {
			recordMetadataFailure(failures, item.relPath, "检查本地元数据："+err.Error())
		} else if !info.Mode().IsRegular() || info.Size() != item.size || !info.ModTime().Equal(item.modTime) {
			recordMetadataFailure(failures, item.relPath, "本地文件在同步期间发生变化，已跳过清理")
		} else if err := root.Remove(item.relPath); err == nil {
			record.add(domain.StrmRunRemoved, "metadata", item.relPath, reason)
			deleted++
		} else if os.IsNotExist(err) {
			deleted++
		} else {
			recordMetadataFailure(failures, item.relPath, "清理本地元数据："+err.Error())
		}
		reportMetadataActionProgress(progress, ScanPhaseMetadataCleanup, i+1, len(items), metadataProgressLabel(item.relPath))
	}
	return deleted, nil
}

func uploadLocalMetadata(
	ctx context.Context,
	accountID int64,
	items []localMetadataItem,
	files metadataFileService,
	failures *FailureCollector,
	progress ScanProgressReporter,
	record scanChangeRecorder,
) (int64, error) {
	if len(items) == 0 {
		return 0, nil
	}
	reportMetadataActionProgress(progress, ScanPhaseMetadataUpload, 0, len(items), "")
	if files == nil {
		for i, item := range items {
			recordMetadataFailure(failures, item.relPath, "当前账号不支持从本地上传元数据")
			reportMetadataActionProgress(progress, ScanPhaseMetadataUpload, i+1, len(items), metadataProgressLabel(item.relPath))
		}
		return 0, nil
	}

	grouped := make(map[string][]localMetadataItem)
	order := make([]string, 0)
	for _, item := range items {
		if _, ok := grouped[item.parentID]; !ok {
			order = append(order, item.parentID)
		}
		grouped[item.parentID] = append(grouped[item.parentID], item)
	}

	var uploaded int64
	done := 0
	for _, parentID := range order {
		if err := ctx.Err(); err != nil {
			return uploaded, err
		}
		remote, err := files.List(ctx, accountID, parentID, true)
		if err != nil {
			for _, item := range grouped[parentID] {
				recordMetadataFailure(failures, item.relPath, "上传前检查云端目录："+err.Error())
				done++
				reportMetadataActionProgress(progress, ScanPhaseMetadataUpload, done, len(items), metadataProgressLabel(item.relPath))
			}
			continue
		}
		existing := make(map[string]struct{}, len(remote))
		for _, item := range remote {
			existing[strings.ToLower(strings.TrimSpace(item.Name))] = struct{}{}
		}
		for _, item := range grouped[parentID] {
			if err := ctx.Err(); err != nil {
				return uploaded, err
			}
			label := metadataProgressLabel(item.relPath)
			if _, ok := existing[strings.ToLower(item.fileName)]; ok {
				done++
				reportMetadataActionProgress(progress, ScanPhaseMetadataUpload, done, len(items), label)
				continue
			}
			if !localMetadataUnchanged(item) {
				recordMetadataFailure(failures, item.relPath, "本地文件在同步期间发生变化，已跳过上传")
				done++
				reportMetadataActionProgress(progress, ScanPhaseMetadataUpload, done, len(items), label)
				continue
			}
			modTime := item.modTime
			got, uploadErr := files.UploadLocal(withMetadataSyncMutation(ctx), accountID, driver.LocalUploadRequest{
				LocalPath:      item.absPath,
				FileName:       item.fileName,
				ParentID:       parentID,
				ConflictPolicy: "skip",
				ModTime:        &modTime,
			})
			if uploadErr != nil {
				recordMetadataFailure(failures, item.relPath, "上传元数据："+uploadErr.Error())
			} else if got != nil && !got.Skipped {
				record.add(domain.StrmRunUploaded, "metadata", item.relPath, "从本地上传到网盘")
				uploaded++
				existing[strings.ToLower(item.fileName)] = struct{}{}
			}
			done++
			reportMetadataActionProgress(progress, ScanPhaseMetadataUpload, done, len(items), label)
		}
	}
	return uploaded, nil
}

func recordMetadataFailure(failures *FailureCollector, path, reason string) {
	if failures != nil {
		failures.Add(ScanFailureMetadata, filepath.ToSlash(path), strings.TrimSpace(reason))
	}
}
