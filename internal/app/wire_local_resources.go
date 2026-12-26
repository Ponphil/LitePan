package app

import (
	"context"
	"path/filepath"
	"strings"
	"time"

	"litepan/internal/backuprestore"
	"litepan/internal/config"
	"litepan/internal/localresources"
	"litepan/internal/logx"
	"litepan/internal/store"
	"litepan/internal/strm"
)

// localResourceDatabase 把 store 的垃圾数据结构转换为本地资源服务的公开数据。
type localResourceDatabase struct {
	db *store.DB
}

func (d localResourceDatabase) ScanGarbage(ctx context.Context) ([]localresources.DatabaseGarbage, error) {
	items, err := d.db.ScanGarbage(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]localresources.DatabaseGarbage, 0, len(items))
	for _, item := range items {
		out = append(out, localresources.DatabaseGarbage{
			Key: item.Key, Name: item.Name, Detail: item.Detail, Count: item.Count, Kind: item.Kind,
		})
	}
	return out, nil
}

func (d localResourceDatabase) CleanupGarbage(ctx context.Context, key string) (int64, error) {
	return d.db.CleanupGarbage(ctx, key)
}

func (d localResourceDatabase) ReclaimableBytes(ctx context.Context) (int64, error) {
	return d.db.ReclaimableBytes(ctx)
}

func (d localResourceDatabase) Vacuum(ctx context.Context) error {
	return d.db.Vacuum(ctx)
}

func newLocalResourcesService(cfg config.Config, logs *logx.Manager, st *storeBundle, core *coreBundle, svc *servicesBundle, backupRestore *backuprestore.Service) *localresources.Service {
	if cfg.DataDir == "" {
		return nil
	}
	absDataDir, _ := filepath.Abs(cfg.DataDir)
	absStrmDir, _ := filepath.Abs(cfg.StrmDir)
	opts := localresources.Options{DataDir: absDataDir, StrmDir: absStrmDir}
	if svc.uploads != nil {
		opts.UploadActivePaths = svc.uploads.ActiveTempPaths
	}
	if logs != nil && logs.Storage() != nil {
		opts.AfterDelete = func(string) { logs.Storage().InvalidateStatsCache() }
	}
	if svc.strm != nil {
		opts.StrmFacts = func(ctx context.Context) ([]localresources.StrmTaskInfo, []string, error) {
			tasks, err := svc.strm.ListTasks(ctx)
			if err != nil {
				return nil, nil, err
			}
			out := make([]localresources.StrmTaskInfo, 0, len(tasks))
			active := make([]string, 0, len(tasks))
			root := filepath.Clean(absStrmDir)
			for _, task := range tasks {
				if task == nil {
					continue
				}
				out = append(out, localresources.StrmTaskInfo{ID: task.ID, Name: task.Name, GroupDir: task.GroupDir, OutputFolder: task.OutputFolder})
				rel := strm.TaskRelDir(task.GroupDir, task.OutputFolder)
				if rel == "" {
					continue
				}
				dir := strm.TaskOutputDir(root, rel)
				if dir == "" || !pathWithinDir(root, dir) || filepath.Clean(dir) == root {
					continue
				}
				active = append(active, filepath.Clean(dir))
			}
			return out, active, nil
		}
	}
	if svc.offlineDownloads != nil {
		opts.OfflineFacts = func(ctx context.Context) ([]string, []string) {
			return svc.offlineDownloads.BuiltinTempRoots(), svc.offlineDownloads.ActiveBuiltinTempPaths(ctx)
		}
	}
	if core.cache != nil {
		opts.CacheFacts = func() localresources.MetadataCacheFacts {
			stats := core.cache.Stats()
			expired, expiredBytes := core.cache.ExpiredStats()
			return localresources.MetadataCacheFacts{Items: stats.Items, Bytes: stats.Bytes, ExpiredItems: expired, ExpiredBytes: expiredBytes}
		}
	}
	if svc.fuse != nil {
		if readCache := svc.fuse.ReadCache(); readCache != nil {
			opts.FuseFacts = func(ctx context.Context) localresources.FuseCacheFacts {
				stats, err := readCache.Stats(ctx)
				if err != nil {
					return localresources.FuseCacheFacts{}
				}
				return localresources.FuseCacheFacts{UsedBytes: stats.UsedBytes, BlockCount: stats.BlockCount, RootPath: stats.RootPath}
			}
		}
	}
	if st.db != nil {
		opts.Database = localResourceDatabase{db: st.db}
		opts.DatabasePath = cfg.DBPath
	}
	if backupRestore != nil {
		opts.BackupTempFacts = func(ctx context.Context) ([]localresources.BackupTempInfo, error) {
			candidates, err := backupRestore.OrphanTempCandidates(ctx, time.Hour)
			if err != nil {
				return nil, err
			}
			out := make([]localresources.BackupTempInfo, 0, len(candidates))
			for _, candidate := range candidates {
				out = append(out, localresources.BackupTempInfo{Path: candidate.Path, SizeBytes: candidate.SizeBytes, FileCount: candidate.FileCount, DirCount: candidate.DirCount})
			}
			return out, nil
		}
	}
	return localresources.New(opts)
}

func pathWithinDir(root, target string) bool {
	rel, err := filepath.Rel(filepath.Clean(root), filepath.Clean(target))
	return err == nil && rel != "." && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}
