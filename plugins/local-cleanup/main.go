package main

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

type invokeRequest struct {
	Type      string         `json:"type"`
	RequestID string         `json:"request_id"`
	Tool      string         `json:"tool"`
	Input     map[string]any `json:"input"`
}

type wireResult struct {
	Type      string      `json:"type"`
	RequestID string      `json:"request_id,omitempty"`
	Result    *toolResult `json:"result,omitempty"`
	Message   string      `json:"message,omitempty"`
}

type toolResult struct {
	OK      bool           `json:"ok"`
	Title   string         `json:"title"`
	Summary string         `json:"summary"`
	Items   []any          `json:"items"`
	Data    map[string]any `json:"data,omitempty"`
}

type apiEnvelope struct {
	Success bool            `json:"success"`
	Message string          `json:"message"`
	Data    json.RawMessage `json:"data"`
}

type apiClient struct {
	baseURL string
	token   string
	client  *http.Client
}

type localSnapshot struct {
	DataDir            string             `json:"data_dir"`
	StrmDir            string             `json:"strm_dir"`
	UploadActivePaths  []string           `json:"upload_active_paths"`
	StrmTasks          []strmTaskInfo     `json:"strm_tasks"`
	StrmActivePaths    []string           `json:"strm_active_paths"`
	OfflineTempRoots   []string           `json:"offline_temp_roots"`
	OfflineActivePaths []string           `json:"offline_active_paths"`
	MetadataCache      metadataCacheFacts `json:"metadata_cache"`
	FuseCache          fuseCacheFacts     `json:"fuse_cache"`
	Database           databaseFacts      `json:"database"`
	BackupTemp         []backupTempFacts  `json:"backup_temp"`
}

type backupTempFacts struct {
	Path      string `json:"path"`
	SizeBytes int64  `json:"size_bytes"`
	FileCount int64  `json:"file_count"`
	DirCount  int64  `json:"dir_count"`
}

type databaseFacts struct {
	Path             string                 `json:"path,omitempty"`
	ReclaimableBytes int64                  `json:"reclaimable_bytes"`
	Garbage          []databaseGarbageFacts `json:"garbage"`
}

type databaseGarbageFacts struct {
	Key    string `json:"key"`
	Name   string `json:"name"`
	Detail string `json:"detail,omitempty"`
	Count  int64  `json:"count"`
	Kind   string `json:"kind,omitempty"`
}

type metadataCacheFacts struct {
	Items        int   `json:"items"`
	Bytes        int64 `json:"bytes"`
	ExpiredItems int   `json:"expired_items"`
	ExpiredBytes int64 `json:"expired_bytes"`
}

type fuseCacheFacts struct {
	UsedBytes  int64  `json:"used_bytes"`
	BlockCount int64  `json:"block_count"`
	RootPath   string `json:"root_path,omitempty"`
}

type strmTaskInfo struct {
	ID           int64  `json:"id"`
	Name         string `json:"name,omitempty"`
	GroupDir     string `json:"group_dir,omitempty"`
	OutputFolder string `json:"output_folder,omitempty"`
}

type cleanupItem struct {
	ID              string `json:"id"`
	Category        string `json:"category"`
	Name            string `json:"name"`
	Path            string `json:"path,omitempty"`
	Reason          string `json:"reason"`
	SizeBytes       int64  `json:"size_bytes"`
	MemoryBytes     int64  `json:"memory_bytes,omitempty"`
	FileCount       int64  `json:"file_count,omitempty"`
	DirCount        int64  `json:"dir_count,omitempty"`
	DefaultSelected bool   `json:"default_selected"`
	Risk            string `json:"risk"`
}

type cleanupGroup struct {
	Key         string        `json:"key"`
	Label       string        `json:"label"`
	Description string        `json:"description"`
	Count       int           `json:"count"`
	SizeBytes   int64         `json:"size_bytes"`
	MemoryBytes int64         `json:"memory_bytes,omitempty"`
	Items       []cleanupItem `json:"items"`
}

type cleanupScanReport struct {
	ScanID           string         `json:"scan_id"`
	ScannedAt        time.Time      `json:"scanned_at"`
	ExpiresAt        time.Time      `json:"expires_at"`
	TotalCount       int            `json:"total_count"`
	TotalSizeBytes   int64          `json:"total_size_bytes"`
	TotalMemoryBytes int64          `json:"total_memory_bytes"`
	Groups           []cleanupGroup `json:"groups"`
}

type cleanupItemResult struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Status      string `json:"status"`
	Message     string `json:"message,omitempty"`
	FreedBytes  int64  `json:"freed_bytes,omitempty"`
	MemoryBytes int64  `json:"memory_bytes,omitempty"`
	Files       int64  `json:"files,omitempty"`
	Dirs        int64  `json:"dirs,omitempty"`
}

type cleanupResult struct {
	CleanedItems     int                 `json:"cleaned_items"`
	SkippedItems     int                 `json:"skipped_items"`
	FailedItems      int                 `json:"failed_items"`
	FreedBytes       int64               `json:"freed_bytes"`
	MemoryFreedBytes int64               `json:"memory_freed_bytes"`
	RemovedFiles     int64               `json:"removed_files"`
	RemovedDirs      int64               `json:"removed_dirs"`
	Results          []cleanupItemResult `json:"results"`
}

type itemLocator struct {
	Root             string `json:"root"`
	Path             string `json:"path"`
	Shape            string `json:"shape,omitempty"`
	SizeBytes        int64  `json:"size_bytes"`
	ModifiedUnixNano int64  `json:"modified_unix_nano,omitempty"`
	Fingerprint      string `json:"fingerprint,omitempty"`
	FileCount        int64  `json:"file_count,omitempty"`
	DirCount         int64  `json:"dir_count,omitempty"`
	Action           string `json:"action,omitempty"`
	CacheTarget      string `json:"cache_target,omitempty"`
	DBKey            string `json:"db_key,omitempty"`
	DBKind           string `json:"db_kind,omitempty"`
	BackupPath       string `json:"backup_path,omitempty"`
}

func main() {
	api := &apiClient{baseURL: strings.TrimRight(os.Getenv("LITEPAN_API_BASE_URL"), "/"), token: os.Getenv("LITEPAN_PLUGIN_TOKEN"), client: &http.Client{Timeout: 120 * time.Second}}
	scanner := bufio.NewScanner(os.Stdin)
	scanner.Buffer(make([]byte, 64<<10), 1<<20)
	writer := json.NewEncoder(os.Stdout)
	for scanner.Scan() {
		var request invokeRequest
		if err := json.Unmarshal(scanner.Bytes(), &request); err != nil || request.Type != "invoke" {
			_ = writer.Encode(wireResult{Type: "error", Message: "请求格式不正确"})
			continue
		}
		result, err := runTool(api, request)
		if err != nil {
			_ = writer.Encode(wireResult{Type: "error", RequestID: request.RequestID, Message: err.Error()})
			continue
		}
		_ = writer.Encode(wireResult{Type: "result", RequestID: request.RequestID, Result: result})
	}
}

func runTool(api *apiClient, request invokeRequest) (*toolResult, error) {
	action := strings.TrimSpace(stringValue(request.Input["action"]))
	switch action {
	case "scan":
		return runScan(api)
	case "cleanup":
		return runCleanup(api, request.Input)
	case "":
		return &toolResult{OK: true, Title: "垃圾清理", Summary: "请在插件界面中扫描和清理", Items: []any{}}, nil
	default:
		return nil, errors.New("未知操作")
	}
}

func runScan(api *apiClient) (*toolResult, error) {
	var snapshot localSnapshot
	if err := api.getJSON(context.Background(), "/api/open/v1/local-resources", &snapshot); err != nil {
		return nil, err
	}
	report, err := scanLocalSnapshot(snapshot)
	if err != nil {
		return nil, err
	}
	return &toolResult{OK: true, Title: "垃圾清理", Summary: "本地扫描完成", Items: []any{}, Data: map[string]any{"report": report}}, nil
}

func scanLocalSnapshot(snapshot localSnapshot) (cleanupScanReport, error) {
	now := time.Now().UTC()
	items := append(scanLogs(snapshot.DataDir), scanUploadTemps(snapshot)...)
	items = append(items, scanStrm(snapshot)...)
	items = append(items, scanScrapeIndexes(snapshot)...)
	items = append(items, scanOfflineTemps(snapshot)...)
	items = append(items, scanCaches(snapshot)...)
	items = append(items, scanDatabase(snapshot)...)
	items = append(items, scanBackupTemps(snapshot)...)
	groups := []cleanupGroup{
		{Key: "strm", Label: "STRM 残留", Description: "未关联目录、空目录、系统杂项和失效刮削索引"},
		{Key: "temp", Label: "临时文件", Description: "上传、离线下载及备份恢复遗留的本地临时数据"},
		{Key: "logs", Label: "历史日志", Description: "保留今天，清理今天之前的按日日志"},
		{Key: "cache", Label: "缓存数据", Description: "元数据缓存、FUSE 本地读缓存和插件运行缓存，清理后会按需重建"},
		{Key: "database", Label: "数据库整理", Description: "清理无主记录、历史记录和废弃表，也可压缩 SQLite 空闲页"},
	}
	for _, item := range items {
		for index := range groups {
			if groups[index].Key == item.Category {
				groups[index].Items = append(groups[index].Items, item)
				groups[index].Count++
				groups[index].SizeBytes += item.SizeBytes
			}
		}
	}
	for index := range groups {
		if groups[index].Items == nil {
			groups[index].Items = []cleanupItem{}
		}
	}
	var total int
	var totalBytes int64
	for _, group := range groups {
		total += group.Count
		totalBytes += group.SizeBytes
	}
	return cleanupScanReport{ScanID: newScanID(), ScannedAt: now, ExpiresAt: now.Add(15 * time.Minute), TotalCount: total, TotalSizeBytes: totalBytes, Groups: groups}, nil
}

func scanLogs(dataDir string) []cleanupItem {
	root := filepath.Join(filepath.Clean(dataDir), "log")
	entries, err := os.ReadDir(root)
	if err != nil {
		return nil
	}
	today := time.Now().Format("2006-01-02")
	var out []cleanupItem
	for _, entry := range entries {
		if entry.IsDir() || entry.Type()&os.ModeSymlink != 0 {
			continue
		}
		name := entry.Name()
		if isSystemJunkName(name) {
			if info, infoErr := entry.Info(); infoErr == nil {
				path := filepath.Join(root, name)
				out = append(out, cleanupItem{ID: encodeLocator("data", "log/"+name, info), Category: "temp", Name: "系统杂项文件", Path: path, Reason: "macOS、Windows 或 Linux 桌面环境自动生成", SizeBytes: info.Size(), FileCount: 1, DefaultSelected: true, Risk: "safe"})
			}
			continue
		}
		if !strings.HasSuffix(name, ".log") {
			continue
		}
		day := strings.TrimSuffix(name, ".log")
		parsed, parseErr := time.ParseInLocation("2006-01-02", day, time.Local)
		if parseErr != nil || parsed.Format("2006-01-02") >= today {
			continue
		}
		info, infoErr := entry.Info()
		if infoErr != nil {
			continue
		}
		path := filepath.Join(root, name)
		out = append(out, cleanupItem{ID: encodeLocator("data", "log/"+name, info), Category: "logs", Name: "历史日志", Path: path, Reason: "保留今天的运行日志，清理今天之前的按日日志", SizeBytes: info.Size(), FileCount: 1, DefaultSelected: true, Risk: "safe"})
	}
	return out
}

func scanUploadTemps(snapshot localSnapshot) []cleanupItem {
	root := filepath.Join(filepath.Clean(snapshot.DataDir), "upload_tasks")
	active := make(map[string]struct{}, len(snapshot.UploadActivePaths))
	for _, path := range snapshot.UploadActivePaths {
		active[filepath.Clean(path)] = struct{}{}
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		return nil
	}
	var out []cleanupItem
	for _, entry := range entries {
		if entry.IsDir() || entry.Type()&os.ModeSymlink != 0 {
			continue
		}
		path := filepath.Join(root, entry.Name())
		if _, busy := active[filepath.Clean(path)]; busy {
			continue
		}
		info, infoErr := entry.Info()
		if infoErr != nil {
			continue
		}
		out = append(out, cleanupItem{ID: encodeLocator("data", "upload_tasks/"+entry.Name(), info), Category: "temp", Name: "上传临时文件", Path: path, Reason: "没有上传任务或 FUSE 写入引用", SizeBytes: info.Size(), FileCount: 1, DefaultSelected: true, Risk: "safe"})
	}
	return out
}

func encodeLocator(root, relative string, info os.FileInfo) string {
	raw, _ := json.Marshal(itemLocator{Root: root, Path: filepath.ToSlash(relative), Shape: "file", SizeBytes: info.Size(), ModifiedUnixNano: info.ModTime().UnixNano()})
	return base64.RawURLEncoding.EncodeToString(raw)
}

func encodeTreeLocator(root, relative string, stats localTreeStats) string {
	raw, _ := json.Marshal(itemLocator{Root: root, Path: filepath.ToSlash(relative), Shape: "tree", SizeBytes: stats.bytes, Fingerprint: stats.fingerprint, FileCount: stats.files, DirCount: stats.dirs})
	return base64.RawURLEncoding.EncodeToString(raw)
}

func decodeLocator(id string) (itemLocator, error) {
	raw, err := base64.RawURLEncoding.DecodeString(id)
	if err != nil {
		return itemLocator{}, errors.New("清理项目无效")
	}
	var locator itemLocator
	if err := json.Unmarshal(raw, &locator); err != nil {
		return itemLocator{}, errors.New("清理项目无效")
	}
	if locator.Action == "cache_invalidate" {
		if locator.CacheTarget == "" {
			return itemLocator{}, errors.New("清理项目无效")
		}
		return locator, nil
	}
	if locator.Action == "database_prune" {
		if locator.DBKey == "" {
			return itemLocator{}, errors.New("清理项目无效")
		}
		return locator, nil
	}
	if locator.Action == "database_vacuum" {
		return locator, nil
	}
	if locator.Action == "backup_temp_cleanup" {
		if locator.BackupPath == "" {
			return itemLocator{}, errors.New("清理项目无效")
		}
		return locator, nil
	}
	if locator.Root == "" || locator.Path == "" {
		return itemLocator{}, errors.New("清理项目无效")
	}
	return locator, nil
}

func runCleanup(api *apiClient, input map[string]any) (*toolResult, error) {
	ids := stringSlice(input["item_ids"])
	result := cleanupResult{Results: make([]cleanupItemResult, 0, len(ids))}
	for _, id := range ids {
		item := cleanupItemResult{ID: id, Name: "本地清理项"}
		locator, err := decodeLocator(id)
		if err == nil {
			result, err = cleanupOne(api, result, item, locator)
		}
		if err != nil {
			item.Status = "failed"
			item.Message = err.Error()
			result.Results = append(result.Results, item)
			result.FailedItems++
		}
	}
	return &toolResult{OK: result.FailedItems == 0, Title: "垃圾清理", Summary: "本地清理完成", Items: []any{}, Data: map[string]any{"result": result}}, nil
}

func cleanupOne(api *apiClient, result cleanupResult, item cleanupItemResult, locator itemLocator) (cleanupResult, error) {
	if locator.Action == "backup_temp_cleanup" {
		var res struct {
			Cleaned    bool   `json:"cleaned"`
			FreedBytes int64  `json:"freed_bytes"`
			Message    string `json:"message"`
		}
		if err := api.postJSON(context.Background(), "/api/open/v1/local-resources/backup-temps/cleanup", map[string]any{"path": locator.BackupPath}, &res); err != nil {
			return result, err
		}
		if res.Cleaned {
			item.Status = "cleaned"
			item.FreedBytes = res.FreedBytes
			result.CleanedItems++
			result.FreedBytes += res.FreedBytes
		} else {
			item.Status = "skipped"
			result.SkippedItems++
			item.Message = res.Message
			if item.Message == "" {
				item.Message = "目录已被使用、已变化或已经不存在"
			}
		}
		result.Results = append(result.Results, item)
		return result, nil
	}
	if locator.Action == "database_prune" || locator.Action == "database_vacuum" {
		payload := map[string]any{"action": "vacuum"}
		if locator.Action == "database_prune" {
			payload = map[string]any{"action": "prune", "key": locator.DBKey}
		}
		var res struct {
			Cleaned    bool   `json:"cleaned"`
			Affected   int64  `json:"affected"`
			FreedBytes int64  `json:"freed_bytes"`
			Message    string `json:"message"`
		}
		if err := api.postJSON(context.Background(), "/api/open/v1/databases/maintenance", payload, &res); err != nil {
			return result, err
		}
		if res.Cleaned {
			item.Status = "cleaned"
			result.CleanedItems++
			if locator.Action == "database_vacuum" {
				item.FreedBytes = res.FreedBytes
				result.FreedBytes += res.FreedBytes
			} else {
				item.Message = databaseGarbageMessage(locator.DBKind, res.Affected)
			}
		} else {
			item.Status = "skipped"
			result.SkippedItems++
			item.Message = res.Message
			if item.Message == "" {
				item.Message = "扫描后残留已不存在"
			}
		}
		result.Results = append(result.Results, item)
		return result, nil
	}
	if locator.Action == "cache_invalidate" {
		var res struct {
			Cleaned     bool   `json:"cleaned"`
			FreedBytes  int64  `json:"freed_bytes"`
			MemoryBytes int64  `json:"memory_bytes"`
			Files       int64  `json:"files"`
			Message     string `json:"message"`
		}
		if err := api.postJSON(context.Background(), "/api/open/v1/caches/invalidate", map[string]any{"target": locator.CacheTarget}, &res); err != nil {
			return result, err
		}
		item.Message = res.Message
		if res.Cleaned {
			item.Status = "cleaned"
			result.CleanedItems++
		} else {
			item.Status = "skipped"
			result.SkippedItems++
		}
		item.FreedBytes = res.FreedBytes
		item.MemoryBytes = res.MemoryBytes
		item.Files = res.Files
		result.FreedBytes += res.FreedBytes
		result.MemoryFreedBytes += res.MemoryBytes
		result.Results = append(result.Results, item)
		return result, nil
	}
	var grant struct {
		GrantID string `json:"grant_id"`
	}
	payload := map[string]any{"root": locator.Root, "path": locator.Path, "shape": locator.Shape, "size_bytes": locator.SizeBytes, "modified_unix_nano": locator.ModifiedUnixNano, "fingerprint": locator.Fingerprint, "file_count": locator.FileCount, "dir_count": locator.DirCount}
	if err := api.postJSON(context.Background(), "/api/open/v1/local-resources/grants", payload, &grant); err != nil {
		return result, err
	}
	var deleted struct {
		Deleted    bool  `json:"deleted"`
		FreedBytes int64 `json:"freed_bytes"`
	}
	if err := api.postJSON(context.Background(), "/api/open/v1/local-resources/grants/"+grant.GrantID+"/commit", nil, &deleted); err != nil {
		return result, err
	}
	item.Status = "cleaned"
	item.FreedBytes = deleted.FreedBytes
	result.CleanedItems++
	result.FreedBytes += deleted.FreedBytes
	result.RemovedFiles++
	result.Results = append(result.Results, item)
	return result, nil
}

func newScanID() string {
	raw := make([]byte, 12)
	if _, err := rand.Read(raw); err != nil {
		return strconv.FormatInt(time.Now().UnixNano(), 10)
	}
	return base64.RawURLEncoding.EncodeToString(raw)
}
func stringValue(value any) string { text, _ := value.(string); return text }
func stringSlice(value any) []string {
	switch typed := value.(type) {
	case []any:
		out := make([]string, 0, len(typed))
		for _, item := range typed {
			if text, ok := item.(string); ok {
				out = append(out, text)
			}
		}
		return out
	case []string:
		return typed
	}
	return nil
}

func (a *apiClient) getJSON(ctx context.Context, path string, dst any) error {
	return a.doJSON(ctx, http.MethodGet, path, nil, dst)
}
func (a *apiClient) postJSON(ctx context.Context, path string, payload, dst any) error {
	return a.doJSON(ctx, http.MethodPost, path, payload, dst)
}
func (a *apiClient) doJSON(ctx context.Context, method, path string, payload, dst any) error {
	var body io.Reader
	if payload != nil {
		raw, err := json.Marshal(payload)
		if err != nil {
			return errors.New("请求数据无法编码")
		}
		body = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, a.baseURL+path, body)
	if err != nil {
		return errors.New("请求地址不合法")
	}
	req.Header.Set("Authorization", "Bearer "+a.token)
	if payload != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := a.client.Do(req)
	if err != nil {
		return errors.New("宿主 API 请求失败")
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return errors.New("读取宿主响应失败")
	}
	var envelope apiEnvelope
	if err := json.Unmarshal(raw, &envelope); err != nil {
		return errors.New("宿主响应格式不正确")
	}
	if !envelope.Success {
		message := strings.TrimSpace(envelope.Message)
		if message == "" {
			message = "宿主拒绝请求"
		}
		return errors.New(message)
	}
	if dst != nil && len(envelope.Data) > 0 {
		if err := json.Unmarshal(envelope.Data, dst); err != nil {
			return errors.New("宿主响应数据不正确")
		}
	}
	return nil
}

type localTreeStats struct {
	fingerprint string
	bytes       int64
	files       int64
	dirs        int64
	junk        int64
}

func isSystemJunkName(name string) bool {
	switch name {
	case ".DS_Store", "Thumbs.db", "thumbs.db", "desktop.ini", ".directory", ".hidden":
		return true
	}
	return strings.HasPrefix(name, "._") && len(name) > 2
}

func inspectTree(path string) (localTreeStats, error) {
	var out localTreeStats
	h := sha256.New()
	err := filepath.WalkDir(path, func(current string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		fmt.Fprintf(h, "%s\x00%d:%d:%d\n", strings.TrimPrefix(current, path), info.Mode().Type(), info.Size(), info.ModTime().UnixNano())
		if entry.Type()&os.ModeSymlink != 0 {
			out.files++
			return nil
		}
		if entry.IsDir() {
			out.dirs++
			return nil
		}
		out.files++
		out.bytes += info.Size()
		if isSystemJunkName(entry.Name()) {
			out.junk++
		}
		return nil
	})
	out.fingerprint = fmt.Sprintf("%x", h.Sum(nil))
	return out, err
}

func pathWithin(root, target string) bool {
	rel, err := filepath.Rel(filepath.Clean(root), filepath.Clean(target))
	return err == nil && (rel == "." || (rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))))
}

func pathEqualsActive(path string, active []string) bool {
	for _, value := range active {
		if filepath.Clean(path) == filepath.Clean(value) {
			return true
		}
	}
	return false
}
func pathIsActivePrefix(path string, active []string) bool {
	for _, value := range active {
		if filepath.Clean(path) != filepath.Clean(value) && pathWithin(path, value) {
			return true
		}
	}
	return false
}
func pathCoveredByActive(path string, active []string) bool {
	for _, value := range active {
		if pathWithin(value, path) {
			return true
		}
	}
	return false
}

func scanStrm(snapshot localSnapshot) []cleanupItem {
	if strings.TrimSpace(snapshot.StrmDir) == "" {
		return nil
	}
	root := filepath.Clean(snapshot.StrmDir)
	entries, err := os.ReadDir(root)
	if err != nil {
		return nil
	}
	active := snapshot.StrmActivePaths
	var out []cleanupItem
	var visit func(string, []os.DirEntry)
	visit = func(dir string, entries []os.DirEntry) {
		for _, entry := range entries {
			path := filepath.Clean(filepath.Join(dir, entry.Name()))
			if entry.Type()&os.ModeSymlink != 0 {
				continue
			}
			if !entry.IsDir() {
				relative, relErr := filepath.Rel(root, path)
				if relErr != nil {
					continue
				}
				if isSystemJunkName(entry.Name()) {
					if info, statErr := entry.Info(); statErr == nil {
						out = append(out, cleanupItem{ID: encodeLocator("strm", relative, info), Category: "strm", Name: "系统杂项文件", Path: path, Reason: "macOS、Windows 或 Linux 桌面环境自动生成", SizeBytes: info.Size(), FileCount: 1, DefaultSelected: true, Risk: "safe"})
					}
					continue
				}
				if !pathCoveredByActive(path, active) {
					info, statErr := entry.Info()
					if statErr == nil {
						out = append(out, cleanupItem{ID: encodeLocator("strm", relative, info), Category: "strm", Name: "未关联 STRM 文件", Path: path, Reason: "文件位于 STRM 根或分组目录中，但不属于任何现有任务", SizeBytes: info.Size(), FileCount: 1, DefaultSelected: false, Risk: "review"})
					}
				}
				continue
			}
			if entry.Name() == "@聚合" && dir == root {
				continue
			}
			relative, relErr := filepath.Rel(root, path)
			if relErr != nil {
				continue
			}
			if pathEqualsActive(path, active) {
				continue
			}
			if pathIsActivePrefix(path, active) {
				children, readErr := os.ReadDir(path)
				if readErr == nil {
					visit(path, children)
				}
				continue
			}
			stats, inspectErr := inspectTree(path)
			if inspectErr != nil {
				continue
			}
			name, reason, risk, selected := "未关联 STRM 目录", "目录不属于任何现有 STRM 任务，请确认不是特意保留的内容", "review", false
			if stats.files == 0 || stats.files == stats.junk {
				name, reason, risk, selected = "STRM 空目录", "目录没有有效文件，或仅包含操作系统自动生成的杂项文件", "safe", true
			}
			out = append(out, cleanupItem{ID: encodeTreeLocator("strm", relative, stats), Category: "strm", Name: name, Path: path, Reason: reason, SizeBytes: stats.bytes, FileCount: stats.files, DirCount: stats.dirs, DefaultSelected: selected, Risk: risk})
		}
	}
	visit(root, entries)
	return out
}

func isHexTaskDir(name string) bool {
	if len(name) != 16 {
		return false
	}
	for _, char := range name {
		if (char < '0' || char > '9') && (char < 'a' || char > 'f') && (char < 'A' || char > 'F') {
			return false
		}
	}
	return true
}

func scanOfflineTemps(snapshot localSnapshot) []cleanupItem {
	active := snapshot.OfflineActivePaths
	dataRoot := filepath.Clean(snapshot.DataDir)
	var out []cleanupItem
	for _, rawRoot := range snapshot.OfflineTempRoots {
		root := filepath.Clean(rawRoot)
		if strings.TrimSpace(snapshot.DataDir) == "" || !pathWithin(dataRoot, root) || root == "." || root == dataRoot {
			continue
		}
		entries, err := os.ReadDir(root)
		if err != nil {
			continue
		}
		for _, entry := range entries {
			if !entry.IsDir() || entry.Type()&os.ModeSymlink != 0 || !isHexTaskDir(entry.Name()) {
				continue
			}
			path := filepath.Join(root, entry.Name())
			if pathEqualsActive(path, active) {
				continue
			}
			stats, statErr := inspectTree(path)
			if statErr != nil {
				continue
			}
			relative, relErr := filepath.Rel(dataRoot, path)
			if relErr != nil {
				continue
			}
			out = append(out, cleanupItem{ID: encodeTreeLocator("data", relative, stats), Category: "temp", Name: "离线下载临时目录", Path: path, Reason: "没有离线下载任务或未完成交棒上传引用", SizeBytes: stats.bytes, FileCount: stats.files, DirCount: stats.dirs, DefaultSelected: true, Risk: "safe"})
		}
	}
	return out
}

func scanScrapeIndexes(snapshot localSnapshot) []cleanupItem {
	if strings.TrimSpace(snapshot.DataDir) == "" {
		return nil
	}
	activeTasks := make(map[int64]struct{}, len(snapshot.StrmTasks))
	for _, task := range snapshot.StrmTasks {
		activeTasks[task.ID] = struct{}{}
	}
	root := filepath.Join(filepath.Clean(snapshot.DataDir), "strmscrape")
	entries, err := os.ReadDir(root)
	if err != nil {
		return nil
	}
	var out []cleanupItem
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || entry.Type()&os.ModeSymlink != 0 || !strings.HasSuffix(name, ".sqlite") {
			continue
		}
		taskID, parseErr := strconv.ParseInt(strings.TrimSuffix(name, ".sqlite"), 10, 64)
		if parseErr != nil || taskID <= 0 {
			continue
		}
		if _, ok := activeTasks[taskID]; ok {
			continue
		}
		for _, suffix := range []string{"", "-wal", "-shm"} {
			path := filepath.Join(root, name+suffix)
			info, statErr := os.Lstat(path)
			if statErr != nil || !info.Mode().IsRegular() {
				continue
			}
			relative, relErr := filepath.Rel(filepath.Clean(snapshot.DataDir), path)
			if relErr != nil {
				continue
			}
			out = append(out, cleanupItem{ID: encodeLocator("data", relative, info), Category: "strm", Name: "失效刮削索引", Path: path, Reason: fmt.Sprintf("对应的 STRM 任务 %d 已不存在", taskID), SizeBytes: info.Size(), FileCount: 1, DefaultSelected: true, Risk: "safe"})
		}
	}
	return out
}

func encodeCacheLocator(target string) string {
	raw, _ := json.Marshal(itemLocator{Action: "cache_invalidate", CacheTarget: target})
	return base64.RawURLEncoding.EncodeToString(raw)
}

func scanCaches(snapshot localSnapshot) []cleanupItem {
	var out []cleanupItem
	if snapshot.MetadataCache.ExpiredItems > 0 {
		out = append(out, cleanupItem{ID: encodeCacheLocator("metadata_expired"), Category: "cache", Name: "过期内存缓存", Reason: "缓存已超过 TTL，正常情况下会在一分钟内自动清扫", MemoryBytes: snapshot.MetadataCache.ExpiredBytes, FileCount: int64(snapshot.MetadataCache.ExpiredItems), DefaultSelected: true, Risk: "safe"})
	}
	if snapshot.MetadataCache.Items > 0 {
		path := filepath.Join(filepath.Clean(snapshot.DataDir), "cache", "cache_data.json")
		var diskSize int64
		if info, err := os.Stat(path); err == nil {
			diskSize = info.Size()
		}
		out = append(out, cleanupItem{ID: encodeCacheLocator("metadata_all"), Category: "cache", Name: "全部元数据缓存", Path: path, Reason: "清理后目录、详情和播放信息会在首次访问时重新请求网盘", SizeBytes: diskSize, MemoryBytes: snapshot.MetadataCache.Bytes, FileCount: int64(snapshot.MetadataCache.Items), DefaultSelected: false, Risk: "rebuild"})
	}
	if snapshot.FuseCache.UsedBytes > 0 {
		path := snapshot.FuseCache.RootPath
		out = append(out, cleanupItem{ID: encodeCacheLocator("fuse_read"), Category: "cache", Name: "FUSE 读缓存", Path: path, Reason: "清理后已缓存的视频分块需要从网盘重新读取", SizeBytes: snapshot.FuseCache.UsedBytes, FileCount: snapshot.FuseCache.BlockCount, DefaultSelected: false, Risk: "rebuild"})
	}
	return out
}

func encodeDBLocator(action, key, kind string) string {
	raw, _ := json.Marshal(itemLocator{Action: action, DBKey: key, DBKind: kind})
	return base64.RawURLEncoding.EncodeToString(raw)
}

func databaseGarbageMessage(kind string, count int64) string {
	switch kind {
	case "deprecated":
		return fmt.Sprintf("已移除 %d 张废弃表", count)
	case "notification":
		return fmt.Sprintf("已清理 %d 条历史已读通知", count)
	case "strm_run_history":
		return fmt.Sprintf("已清理 %d 份 STRM 同步账单及其明细", count)
	default:
		return fmt.Sprintf("已清理 %d 条无主记录", count)
	}
}

func scanDatabase(snapshot localSnapshot) []cleanupItem {
	var out []cleanupItem
	for _, entry := range snapshot.Database.Garbage {
		if entry.Key == "" {
			continue
		}
		risk, selected := "safe", true
		reason := fmt.Sprintf("对应主数据已不存在，共 %d 条记录", entry.Count)
		switch entry.Kind {
		case "deprecated":
			risk, selected = "review", false
			reason = fmt.Sprintf("当前版本已不再使用，共 %d 张表、%d 条记录", strings.Count(entry.Detail, "、")+1, entry.Count)
		case "notification":
			reason = fmt.Sprintf("已经查看过的历史通知，共 %d 条；未读及待处理关联通知不会清理", entry.Count)
		case "strm_run_history":
			risk, selected = "review", false
			reason = fmt.Sprintf("清除扫描时已结束的 %d 份账单及明细，保留执行中的账单和扫描后生成的记录", entry.Count)
		}
		out = append(out, cleanupItem{ID: encodeDBLocator("database_prune", entry.Key, entry.Kind), Category: "database", Name: entry.Name, Path: entry.Detail, Reason: reason, DefaultSelected: selected, Risk: risk})
	}
	if snapshot.Database.ReclaimableBytes > 0 {
		out = append(out, cleanupItem{ID: encodeDBLocator("database_vacuum", "", ""), Category: "database", Name: "数据库空间整理", Path: snapshot.Database.Path, Reason: "压缩 SQLite 空闲页；空闲页原本也可被后续写入重复利用", SizeBytes: snapshot.Database.ReclaimableBytes, DefaultSelected: false, Risk: "locking"})
	}
	return out
}

func encodeBackupLocator(path string, sizeBytes, fileCount, dirCount int64) string {
	raw, _ := json.Marshal(itemLocator{Action: "backup_temp_cleanup", BackupPath: path, SizeBytes: sizeBytes, FileCount: fileCount, DirCount: dirCount})
	return base64.RawURLEncoding.EncodeToString(raw)
}

func scanBackupTemps(snapshot localSnapshot) []cleanupItem {
	var out []cleanupItem
	for _, entry := range snapshot.BackupTemp {
		if entry.Path == "" {
			continue
		}
		out = append(out, cleanupItem{ID: encodeBackupLocator(entry.Path, entry.SizeBytes, entry.FileCount, entry.DirCount), Category: "temp", Name: "备份恢复临时目录", Path: entry.Path, Reason: "创建、导入或恢复准备中断后留下，且未被待恢复计划引用", SizeBytes: entry.SizeBytes, FileCount: entry.FileCount, DirCount: entry.DirCount, DefaultSelected: true, Risk: "safe"})
	}
	return out
}
