package strm

import (
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"litepan/internal/domain"
)

var strmSafeNameRepl = strings.NewReplacer(
	"/", "_",
	"\\", "_",
	":", "_",
	"*", "_",
	"?", "_",
	"\"", "_",
	"<", "_",
	">", "_",
	"|", "_",
)

func MediaStem(name string) string {
	ext := filepath.Ext(name)
	if ext == "" {
		return name
	}
	return strings.TrimSuffix(name, ext)
}

func SafeName(name string) string {
	return SafeStem(strings.TrimSpace(name))
}

// SafeStem 保留 STEM 前后空格，只替换非法字符，全空白/空串/点目录名兜底为 _。
func SafeStem(name string) string {
	if strings.TrimSpace(name) == "" {
		return "_"
	}
	name = strmSafeNameRepl.Replace(name)
	if name == "" || name == "." || name == ".." {
		return "_"
	}
	return name
}

// SafeDirSegments 把相对目录拆成安全目录段，容错前后斜杠与反斜杠并跳过 "." 和 ".."。
func SafeDirSegments(raw string) []string {
	raw = strings.ReplaceAll(strings.TrimSpace(raw), "\\", "/")
	raw = strings.Trim(raw, "/")
	if raw == "" {
		return nil
	}
	var out []string
	for _, seg := range strings.Split(raw, "/") {
		seg = strings.TrimSpace(seg)
		if seg == "" || seg == "." || seg == ".." {
			continue
		}
		out = append(out, SafeName(seg))
	}
	return out
}

// NormalizeGroupDir 归一化分组目录，返回存库用的相对路径（如 "电影/港台"，空为根目录）。
func NormalizeGroupDir(raw string) string {
	return strings.Join(SafeDirSegments(raw), "/")
}

// TaskRelDir 返回任务在 STRM 根下的相对目录（分组目录 + 输出文件夹）。
func TaskRelDir(groupDir, outputFolder string) string {
	segs := SafeDirSegments(groupDir)
	segs = append(segs, SafeName(outputFolder))
	return strings.Join(segs, "/")
}

func LocalRelPath(outputFolder string, relDirs []string, fileName string, isoFilenameEnabled bool) string {
	parts := SafeDirSegments(outputFolder)
	for _, dir := range relDirs {
		parts = append(parts, SafeName(dir))
	}
	parts = append(parts, LocalStrmFileName(fileName, isoFilenameEnabled))
	return filepath.Join(parts...)
}

func LocalStrmFileName(fileName string, isoFilenameEnabled bool) string {
	if isoFilenameEnabled && isISOFileName(fileName) {
		return SafeName(fileName) + ".strm"
	}
	return SafeStem(MediaStem(fileName)) + ".strm"
}

func isISOFileName(fileName string) bool {
	return strings.EqualFold(filepath.Ext(strings.TrimSpace(fileName)), ".iso")
}

func TaskOutputDir(strmDir, outputFolder string) string {
	segs := SafeDirSegments(outputFolder)
	if len(segs) == 0 {
		return ""
	}
	root := strings.TrimSpace(strmDir)
	if root == "" {
		root = "strm"
	}
	return filepath.Join(append([]string{root}, segs...)...)
}

func DeleteTaskOutput(strmDir, outputFolder string) error {
	dir := TaskOutputDir(strmDir, outputFolder)
	if dir == "" {
		return nil
	}
	if _, err := os.Stat(dir); os.IsNotExist(err) {
		return nil
	}
	return os.RemoveAll(dir)
}

// removeStrmScrapeIndex 删除 STRM 刮削海报墙索引，路径与 strmscrape.TaskIndexPath 一致。
func removeStrmScrapeIndex(dataDir string, taskID int64) error {
	base := filepath.Join(strings.TrimSpace(dataDir), "strmscrape", strconv.FormatInt(taskID, 10)+".sqlite")
	var errs []error
	for _, p := range []string{base, base + "-wal", base + "-shm"} {
		if err := os.Remove(p); err != nil && !os.IsNotExist(err) {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

func WriteStrmFile(rootDir, relPath, content string) error {
	full := filepath.Join(rootDir, relPath)
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		return err
	}
	return os.WriteFile(full, []byte(content+"\n"), 0o644)
}

type strmFileAction uint8

const (
	strmFileSkip strmFileAction = iota
	strmFileCreate
	strmFileUpdate
	strmFileConflict
	strmFileTooLong
)

type strmFileWriter struct {
	root, outputDir, baseURL, mode string
	isoFilename, sign, migrateISO  bool
	owners                         scanOwnership
	recordChange                   scanChangeRecorder
}

type strmFilePlan struct {
	relPath, url, legacyPath string
	action                   strmFileAction
	moveLegacy               bool
}

func (p strmFilePlan) pending() bool {
	return p.action == strmFileCreate || p.action == strmFileUpdate || p.legacyPath != ""
}

func (r *ScanResult) countStrmWrite(plan strmFilePlan, action strmFileAction) {
	switch action {
	case strmFileCreate:
		r.GeneratedCount++
		r.StrmGeneratedCount++
	case strmFileUpdate:
		r.UpdatedCount++
		// 同内容重写和仅清理旧 ISO 文件名计入操作数，不触发联动。
		if plan.action == strmFileUpdate || plan.moveLegacy {
			r.StrmUpdatedCount++
		}
	}
}

func (w strmFileWriter) plan(item mediaCandidate) (strmFilePlan, error) {
	plan := strmFilePlan{relPath: LocalRelPath(w.outputDir, item.relDirs, item.fileName, w.isoFilename)}
	path := filepath.Join(w.root, plan.relPath)
	if pathHasOversizedComponent(path) {
		plan.action = strmFileTooLong
		return plan, nil
	}
	_, err := os.Lstat(path)
	if err != nil && !os.IsNotExist(err) {
		return plan, err
	}
	exists := err == nil
	onlyMissing := w.mode == domain.StrmScanModeIncrementalMissing
	checkLegacy := w.migrateISO && w.isoFilename && isISOFileName(item.fileName)
	if exists && onlyMissing && !checkLegacy {
		return plan, nil
	}

	var current string
	if exists {
		value, ref, ok := w.owners.readReference(path)
		if !ok || !w.owners.canReplace(ref, item) {
			if !onlyMissing {
				plan.action = strmFileConflict
			}
			return plan, nil
		}
		current = value
	}
	if checkLegacy {
		legacyPath := filepath.Join(w.root, LocalRelPath(w.outputDir, item.relDirs, item.fileName, false))
		if legacyPath != path && !pathHasOversizedComponent(legacyPath) {
			value, ref, ok := w.owners.readReference(legacyPath)
			if ok && ref.FileID == item.fileID && w.owners.canReplace(ref, item) {
				plan.legacyPath = legacyPath
				plan.moveLegacy = !exists
				if plan.moveLegacy {
					current = value
				}
			}
		}
	}

	owners := w.owners
	plan.url = BuildPlayURL(w.baseURL, owners.accountID, item.fileID, item.fileName, owners.token, w.sign, owners.secret)
	switch {
	case !exists && !plan.moveLegacy:
		plan.action = strmFileCreate
	case !onlyMissing && current != plan.url:
		plan.action = strmFileUpdate
	}
	return plan, nil
}

func (w strmFileWriter) apply(plan strmFilePlan) (strmFileAction, error) {
	if plan.action == strmFileConflict || plan.action == strmFileTooLong {
		return plan.action, nil
	}
	if plan.legacyPath != "" {
		var err error
		if plan.moveLegacy {
			err = os.Rename(plan.legacyPath, filepath.Join(w.root, plan.relPath))
		} else {
			err = os.Remove(plan.legacyPath)
		}
		if err != nil {
			return strmFileSkip, err
		}
		if w.recordChange != nil {
			oldRel, _ := filepath.Rel(w.root, plan.legacyPath)
			if plan.moveLegacy {
				w.recordChange(domain.StrmRunEntry{
					Action: domain.StrmRunUpdated, Kind: "strm", Path: filepath.ToSlash(plan.relPath),
					PreviousPath: filepath.ToSlash(oldRel), Reason: "迁移 ISO STRM 文件名",
				})
			} else {
				w.recordChange.add(domain.StrmRunRemoved, "strm", oldRel, "清理旧 ISO STRM 文件名")
			}
		}
	}
	// 全量同步也重写未变化的链接。
	if plan.action != strmFileSkip || w.mode == domain.StrmScanModeFullSync {
		if err := WriteStrmFile(w.root, plan.relPath, plan.url); err != nil {
			return strmFileSkip, err
		}
		if plan.action == strmFileCreate {
			w.recordChange.add(domain.StrmRunCreated, "strm", plan.relPath, "")
			return strmFileCreate, nil
		}
		if !plan.moveLegacy {
			reason := "播放地址已更新"
			if plan.action == strmFileSkip {
				reason = "全量同步重写"
			}
			w.recordChange.add(domain.StrmRunUpdated, "strm", plan.relPath, reason)
		}
		return strmFileUpdate, nil
	}
	if plan.legacyPath != "" {
		return strmFileUpdate, nil
	}
	return strmFileSkip, nil
}
