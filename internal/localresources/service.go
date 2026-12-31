package localresources

import (
	"context"
	"crypto/sha256"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"litepan/internal/domain"
)

const grantLifetime = 2 * time.Minute

type Options struct {
	DataDir           string
	StrmDir           string
	UploadActivePaths func() []string
	StrmFacts         func(context.Context) ([]StrmTaskInfo, []string, error)
	OfflineFacts      func(context.Context) ([]string, []string)
	CacheFacts        func() MetadataCacheFacts
	FuseFacts         func(context.Context) FuseCacheFacts
	Database          Database
	DatabasePath      string
	BackupTempFacts   func(context.Context) ([]BackupTempInfo, error)
	AfterDelete       func(path string)
}

// Database 是本地资源服务需要的数据库能力；具体实现由启动装配层提供。
type Database interface {
	ScanGarbage(context.Context) ([]DatabaseGarbage, error)
	CleanupGarbage(context.Context, string) (int64, error)
	ReclaimableBytes(context.Context) (int64, error)
	Vacuum(context.Context) error
}

type StrmTaskInfo struct {
	ID           int64  `json:"id"`
	Name         string `json:"name,omitempty"`
	GroupDir     string `json:"group_dir,omitempty"`
	OutputFolder string `json:"output_folder,omitempty"`
}

type Snapshot struct {
	DataDir            string             `json:"data_dir"`
	StrmDir            string             `json:"strm_dir"`
	UploadActivePaths  []string           `json:"upload_active_paths"`
	StrmTasks          []StrmTaskInfo     `json:"strm_tasks"`
	StrmActivePaths    []string           `json:"strm_active_paths"`
	OfflineTempRoots   []string           `json:"offline_temp_roots"`
	OfflineActivePaths []string           `json:"offline_active_paths"`
	MetadataCache      MetadataCacheFacts `json:"metadata_cache"`
	FuseCache          FuseCacheFacts     `json:"fuse_cache"`
	Database           DatabaseFacts      `json:"database"`
	BackupTemp         []BackupTempInfo   `json:"backup_temp"`
}

type BackupTempInfo struct {
	Path      string `json:"path"`
	SizeBytes int64  `json:"size_bytes"`
	FileCount int64  `json:"file_count"`
	DirCount  int64  `json:"dir_count"`
}

type DatabaseFacts struct {
	Path             string            `json:"path,omitempty"`
	ReclaimableBytes int64             `json:"reclaimable_bytes"`
	Garbage          []DatabaseGarbage `json:"garbage"`
}

type DatabaseGarbage struct {
	Key    string `json:"key"`
	Name   string `json:"name"`
	Detail string `json:"detail,omitempty"`
	Count  int64  `json:"count"`
	Kind   string `json:"kind,omitempty"`
}

type DatabaseMaintenanceResult struct {
	Action     string `json:"action"`
	Cleaned    bool   `json:"cleaned"`
	Affected   int64  `json:"affected,omitempty"`
	FreedBytes int64  `json:"freed_bytes,omitempty"`
	Message    string `json:"message,omitempty"`
}

type MetadataCacheFacts struct {
	Items        int   `json:"items"`
	Bytes        int64 `json:"bytes"`
	ExpiredItems int   `json:"expired_items"`
	ExpiredBytes int64 `json:"expired_bytes"`
}

type FuseCacheFacts struct {
	UsedBytes  int64  `json:"used_bytes"`
	BlockCount int64  `json:"block_count"`
	RootPath   string `json:"root_path,omitempty"`
}

type GrantRequest struct {
	Root             string `json:"root"`
	Path             string `json:"path"`
	Shape            string `json:"shape,omitempty"`
	SizeBytes        int64  `json:"size_bytes"`
	ModifiedUnixNano int64  `json:"modified_unix_nano,omitempty"`
	Fingerprint      string `json:"fingerprint,omitempty"`
	FileCount        int64  `json:"file_count,omitempty"`
	DirCount         int64  `json:"dir_count,omitempty"`
}

type Grant struct {
	GrantID   string    `json:"grant_id"`
	ExpiresAt time.Time `json:"expires_at"`
}

type DeleteResult struct {
	Deleted    bool  `json:"deleted"`
	FreedBytes int64 `json:"freed_bytes"`
}

type grantRecord struct {
	owner            string
	root             string
	path             string
	shape            string
	sizeBytes        int64
	modifiedUnixNano int64
	fingerprint      string
	fileCount        int64
	dirCount         int64
	expiresAt        time.Time
}

type Service struct {
	opts Options

	mu     sync.Mutex
	grants map[string]grantRecord
}

func New(opts Options) *Service {
	return &Service{opts: opts, grants: make(map[string]grantRecord)}
}

func absolutePath(path string) string {
	if strings.TrimSpace(path) == "" {
		return ""
	}
	if filepath.IsAbs(path) {
		return filepath.Clean(path)
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return filepath.Clean(path)
	}
	return abs
}

func absolutePaths(paths []string) []string {
	out := make([]string, 0, len(paths))
	for _, path := range paths {
		if path = absolutePath(path); path != "" {
			out = append(out, path)
		}
	}
	return out
}

func (s *Service) Snapshot(ctx context.Context) (Snapshot, error) {
	active := []string{}
	if s.opts.UploadActivePaths != nil {
		active = absolutePaths(s.opts.UploadActivePaths())
	}
	out := Snapshot{DataDir: absolutePath(s.opts.DataDir), StrmDir: absolutePath(s.opts.StrmDir), UploadActivePaths: active, StrmTasks: []StrmTaskInfo{}, StrmActivePaths: []string{}, OfflineTempRoots: []string{}, OfflineActivePaths: []string{}}
	if s.opts.StrmFacts != nil {
		tasks, paths, err := s.opts.StrmFacts(ctx)
		if err != nil {
			return Snapshot{}, err
		}
		if tasks != nil {
			out.StrmTasks = tasks
		}
		if paths != nil {
			out.StrmActivePaths = paths
		}
	}
	if s.opts.OfflineFacts != nil {
		roots, paths := s.opts.OfflineFacts(ctx)
		if roots != nil {
			out.OfflineTempRoots = roots
		}
		if paths != nil {
			out.OfflineActivePaths = paths
		}
	}
	if s.opts.CacheFacts != nil {
		out.MetadataCache = s.opts.CacheFacts()
	}
	if s.opts.FuseFacts != nil {
		out.FuseCache = s.opts.FuseFacts(ctx)
	}
	if s.opts.Database != nil {
		garbage, err := s.opts.Database.ScanGarbage(ctx)
		if err != nil {
			return Snapshot{}, err
		}
		reclaimable, err := s.opts.Database.ReclaimableBytes(ctx)
		if err != nil {
			return Snapshot{}, err
		}
		out.Database = DatabaseFacts{Path: s.opts.DatabasePath, ReclaimableBytes: reclaimable, Garbage: garbage}
	}
	if out.Database.Garbage == nil {
		out.Database.Garbage = []DatabaseGarbage{}
	}
	if s.opts.BackupTempFacts != nil {
		items, err := s.opts.BackupTempFacts(ctx)
		if err != nil {
			return Snapshot{}, err
		}
		if items != nil {
			out.BackupTemp = items
		}
	}
	if out.BackupTemp == nil {
		out.BackupTemp = []BackupTempInfo{}
	}
	out.StrmActivePaths = absolutePaths(out.StrmActivePaths)
	out.OfflineTempRoots = absolutePaths(out.OfflineTempRoots)
	out.OfflineActivePaths = absolutePaths(out.OfflineActivePaths)
	out.FuseCache.RootPath = absolutePath(out.FuseCache.RootPath)
	out.Database.Path = absolutePath(out.Database.Path)
	for i := range out.BackupTemp {
		out.BackupTemp[i].Path = absolutePath(out.BackupTemp[i].Path)
	}
	return out, nil
}

func (s *Service) MaintainDatabase(ctx context.Context, action, key string) (DatabaseMaintenanceResult, error) {
	if s.opts.Database == nil {
		return DatabaseMaintenanceResult{}, domain.Errorf(domain.CodeNotImplement, "数据库未就绪")
	}
	switch strings.ToLower(strings.TrimSpace(action)) {
	case "prune":
		key = strings.TrimSpace(key)
		if key == "" {
			return DatabaseMaintenanceResult{}, domain.Errorf(domain.CodeValidation, "缺少数据库维护 key")
		}
		count, err := s.opts.Database.CleanupGarbage(ctx, key)
		if err != nil {
			return DatabaseMaintenanceResult{}, err
		}
		result := DatabaseMaintenanceResult{Action: "prune", Cleaned: count > 0, Affected: count}
		if count == 0 {
			result.Message = "扫描后残留已不存在"
		}
		return result, nil
	case "vacuum":
		reclaimable, err := s.opts.Database.ReclaimableBytes(ctx)
		if err != nil {
			return DatabaseMaintenanceResult{}, err
		}
		if reclaimable <= 0 {
			return DatabaseMaintenanceResult{Action: "vacuum", Message: "数据库已经无需整理"}, nil
		}
		before := databaseFileSize(s.opts.DatabasePath)
		if err := s.opts.Database.Vacuum(ctx); err != nil {
			return DatabaseMaintenanceResult{}, err
		}
		after := databaseFileSize(s.opts.DatabasePath)
		freed := reclaimable
		if before > after {
			freed = before - after
		}
		return DatabaseMaintenanceResult{Action: "vacuum", Cleaned: true, FreedBytes: freed}, nil
	default:
		return DatabaseMaintenanceResult{}, domain.Errorf(domain.CodeValidation, "action 只能是 prune 或 vacuum")
	}
}

func databaseFileSize(path string) int64 {
	if path == "" {
		return 0
	}
	info, err := os.Stat(path)
	if err != nil {
		return 0
	}
	return info.Size()
}

func (s *Service) root(name string) (string, error) {
	switch strings.TrimSpace(name) {
	case "data":
		if strings.TrimSpace(s.opts.DataDir) == "" {
			return "", domain.Errorf(domain.CodeValidation, "data 根目录未配置")
		}
		return absolutePath(s.opts.DataDir), nil
	case "strm":
		if strings.TrimSpace(s.opts.StrmDir) == "" {
			return "", domain.Errorf(domain.CodeValidation, "strm 根目录未配置")
		}
		return absolutePath(s.opts.StrmDir), nil
	default:
		return "", domain.Errorf(domain.CodeValidation, "root 只能是 data 或 strm")
	}
}

var (
	scrapeIndexName = regexp.MustCompile("^[1-9][0-9]*[.]sqlite(-wal|-shm)?$")
	offlineTaskName = regexp.MustCompile("^[A-Fa-f0-9]{16}$")
)

func (s *Service) cleanupAllowed(ctx context.Context, rootName, full string, parts []string, tree bool) bool {
	if strings.TrimSpace(rootName) == "strm" {
		return parts[0] != "@聚合" && absolutePath(s.opts.StrmDir) != absolutePath(s.opts.DataDir)
	}
	if len(parts) == 2 {
		switch parts[0] {
		case "log":
			return !tree
		case "upload_tasks":
			return true
		case "strmscrape":
			return !tree && scrapeIndexName.MatchString(parts[1])
		}
	}
	if tree && offlineTaskName.MatchString(filepath.Base(full)) && s.opts.OfflineFacts != nil {
		roots, _ := s.opts.OfflineFacts(ctx)
		for _, root := range roots {
			if filepath.Dir(full) == absolutePath(root) {
				return true
			}
		}
	}
	return false
}

func (s *Service) target(ctx context.Context, rootName, relative string, tree bool) (string, string, error) {
	root, err := s.root(rootName)
	if err != nil {
		return "", "", err
	}
	if strings.TrimSpace(relative) == "" || filepath.IsAbs(relative) {
		return "", "", domain.Errorf(domain.CodeValidation, "path 必须是根目录内的相对路径")
	}
	full := filepath.Join(root, filepath.FromSlash(relative))
	rel, err := filepath.Rel(root, full)
	if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", "", domain.Errorf(domain.CodeValidation, "path 必须位于 root 内")
	}
	current := root
	parts := strings.Split(rel, string(filepath.Separator))
	if !s.cleanupAllowed(ctx, rootName, full, parts, tree) {
		return "", "", domain.Errorf(domain.CodePermissionDenied, "目标不在允许清理的范围内")
	}
	for index, part := range parts {
		current = filepath.Join(current, part)
		info, err := os.Lstat(current)
		if err != nil {
			if os.IsNotExist(err) {
				return "", "", domain.Errorf(domain.CodeValidation, "目标不存在或已变化")
			}
			return "", "", domain.Errorf(domain.CodeInternal, "无法检查目标路径")
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return "", "", domain.Errorf(domain.CodeValidation, "目标路径包含符号链接")
		}
		if index < len(parts)-1 && !info.IsDir() {
			return "", "", domain.Errorf(domain.CodeValidation, "目标路径中间存在非目录")
		}
	}
	return root, full, nil
}

func (s *Service) validateTarget(ctx context.Context, rootName, relative string, sizeBytes, modifiedUnixNano int64) (string, os.FileInfo, error) {
	_, full, err := s.target(ctx, rootName, relative, false)
	if err != nil {
		return "", nil, err
	}
	info, err := os.Lstat(full)
	if err != nil {
		return "", nil, domain.Errorf(domain.CodeValidation, "目标不存在或已变化")
	}
	if !info.Mode().IsRegular() {
		return "", nil, domain.Errorf(domain.CodeValidation, "目标不是普通文件")
	}
	if info.Size() != sizeBytes || info.ModTime().UnixNano() != modifiedUnixNano {
		return "", nil, domain.Errorf(domain.CodeValidation, "目标已变化，请重新扫描")
	}
	active, err := s.isActive(ctx, full)
	if err != nil {
		return "", nil, err
	}
	if active {
		return "", nil, domain.Errorf(domain.CodeValidation, "目标仍被占用")
	}
	return full, info, nil
}

func (s *Service) validateTreeTarget(ctx context.Context, rootName, relative, fingerprint string, sizeBytes, fileCount, dirCount int64) (string, int64, error) {
	_, full, err := s.target(ctx, rootName, relative, true)
	if err != nil {
		return "", 0, err
	}
	info, err := os.Lstat(full)
	if err != nil || !info.IsDir() {
		return "", 0, domain.Errorf(domain.CodeValidation, "目标不是目录或已变化")
	}
	active, err := s.isActive(ctx, full)
	if err != nil {
		return "", 0, err
	}
	if active {
		return "", 0, domain.Errorf(domain.CodeValidation, "目标仍被占用")
	}
	stats, err := treeStatsFor(full)
	if err != nil {
		return "", 0, domain.Errorf(domain.CodeValidation, "无法读取目录树指纹")
	}
	if stats.fingerprint != fingerprint || stats.bytes != sizeBytes || stats.files != fileCount || stats.dirs != dirCount {
		return "", 0, domain.Errorf(domain.CodeValidation, "目录树已变化，请重新扫描")
	}
	return full, stats.bytes, nil
}

type localTreeStats struct {
	fingerprint        string
	bytes, files, dirs int64
}

func treeStatsFor(root string) (localTreeStats, error) {
	var out localTreeStats
	h := sha256.New()
	err := filepath.WalkDir(root, func(current string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		fmt.Fprintf(h, "%s\x00%d:%d:%d\n", strings.TrimPrefix(current, root), info.Mode().Type(), info.Size(), info.ModTime().UnixNano())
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
		return nil
	})
	out.fingerprint = fmt.Sprintf("%x", h.Sum(nil))
	return out, err
}

func (s *Service) activePaths(ctx context.Context) ([]string, error) {
	out := make([]string, 0, 8)
	if s.opts.UploadActivePaths != nil {
		out = append(out, absolutePaths(s.opts.UploadActivePaths())...)
	}
	if s.opts.StrmFacts != nil {
		tasks, paths, err := s.opts.StrmFacts(ctx)
		if err != nil {
			return nil, err
		}
		out = append(out, absolutePaths(paths)...)
		for _, task := range tasks {
			index := filepath.Join(absolutePath(s.opts.DataDir), "strmscrape", fmt.Sprintf("%d.sqlite", task.ID))
			out = append(out, index, index+"-wal", index+"-shm")
		}
	}
	if s.opts.OfflineFacts != nil {
		_, paths := s.opts.OfflineFacts(ctx)
		out = append(out, absolutePaths(paths)...)
	}
	return out, nil
}

func (s *Service) isActive(ctx context.Context, full string) (bool, error) {
	active, err := s.activePaths(ctx)
	if err != nil {
		return false, err
	}
	for _, candidate := range active {
		if pathWithin(candidate, full) || pathWithin(full, candidate) {
			return true, nil
		}
	}
	return false, nil
}

func pathWithin(root, target string) bool {
	rel, err := filepath.Rel(filepath.Clean(root), filepath.Clean(target))
	return err == nil && (rel == "." || (rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))))
}

func (s *Service) Grant(ctx context.Context, owner string, request GrantRequest) (Grant, error) {
	if strings.TrimSpace(owner) == "" {
		return Grant{}, domain.Errorf(domain.CodeValidation, "缺少调用者")
	}
	shape := strings.ToLower(strings.TrimSpace(request.Shape))
	if shape == "" {
		shape = "file"
	}
	record := grantRecord{owner: owner, root: strings.TrimSpace(request.Root), path: request.Path, shape: shape}
	switch shape {
	case "file":
		_, info, err := s.validateTarget(ctx, request.Root, request.Path, request.SizeBytes, request.ModifiedUnixNano)
		if err != nil {
			return Grant{}, err
		}
		record.sizeBytes = info.Size()
		record.modifiedUnixNano = info.ModTime().UnixNano()
	case "tree":
		_, sizeBytes, err := s.validateTreeTarget(ctx, request.Root, request.Path, request.Fingerprint, request.SizeBytes, request.FileCount, request.DirCount)
		if err != nil {
			return Grant{}, err
		}
		record.sizeBytes, record.fingerprint, record.fileCount, record.dirCount = sizeBytes, request.Fingerprint, request.FileCount, request.DirCount
	default:
		return Grant{}, domain.Errorf(domain.CodeValidation, "shape 只能是 file 或 tree")
	}
	id := uuid.NewString()
	now := time.Now().UTC()
	expiresAt := now.Add(grantLifetime).Truncate(time.Second)
	record.expiresAt = expiresAt
	s.mu.Lock()
	for existingID, existing := range s.grants {
		if now.After(existing.expiresAt) {
			delete(s.grants, existingID)
		}
	}
	s.grants[id] = record
	s.mu.Unlock()
	return Grant{GrantID: id, ExpiresAt: expiresAt}, nil
}

func (s *Service) Commit(ctx context.Context, owner, grantID string) (DeleteResult, error) {
	s.mu.Lock()
	record, ok := s.grants[grantID]
	if !ok {
		s.mu.Unlock()
		return DeleteResult{}, domain.Errorf(domain.CodeValidation, "授权不存在或已使用")
	}
	if record.owner != owner {
		s.mu.Unlock()
		return DeleteResult{}, domain.Errorf(domain.CodeValidation, "授权不属于当前调用者")
	}
	if time.Now().UTC().After(record.expiresAt) {
		delete(s.grants, grantID)
		s.mu.Unlock()
		return DeleteResult{}, domain.Errorf(domain.CodeValidation, "授权已过期，请重新扫描")
	}
	delete(s.grants, grantID)
	s.mu.Unlock()
	var full string
	var freed int64
	var err error
	if record.shape == "tree" {
		full, freed, err = s.validateTreeTarget(ctx, record.root, record.path, record.fingerprint, record.sizeBytes, record.fileCount, record.dirCount)
	} else {
		var info os.FileInfo
		full, info, err = s.validateTarget(ctx, record.root, record.path, record.sizeBytes, record.modifiedUnixNano)
		if err == nil {
			freed = info.Size()
		}
	}
	if err != nil {
		return DeleteResult{}, err
	}
	if err := os.RemoveAll(full); err != nil {
		if os.IsNotExist(err) {
			return DeleteResult{}, domain.Errorf(domain.CodeValidation, "目标不存在或已变化")
		}
		return DeleteResult{}, domain.Errorf(domain.CodeInternal, "删除本地文件失败")
	}
	if s.opts.AfterDelete != nil {
		s.opts.AfterDelete(full)
	}
	return DeleteResult{Deleted: true, FreedBytes: freed}, nil
}
