package app

import (
	"fmt"
	"os"
	"path/filepath"
	"time"

	"litepan/internal/cache"
	"litepan/internal/settings"
)

func cacheDir(dataDir string) string {
	return filepath.Join(dataDir, "cache")
}

func cacheSnapshotDiscardMarker(dataDir string) string {
	return cache.SnapshotDiscardMarkerPath(dataDir)
}

func initCachePersistence(cacheSvc *cache.Service, set *settings.Service, dataDir string, discardSnapshot bool) error {
	if cacheSvc == nil || set == nil {
		return nil
	}
	dir := cacheDir(dataDir)
	marker := cacheSnapshotDiscardMarker(dataDir)
	if discardSnapshot {
		if _, err := os.Stat(marker); os.IsNotExist(err) {
			if err := os.WriteFile(marker, []byte("discard after full restore\n"), 0o600); err != nil {
				return fmt.Errorf("write cache snapshot discard marker: %w", err)
			}
		} else if err != nil {
			return fmt.Errorf("stat cache snapshot discard marker: %w", err)
		}
	}
	discard := discardSnapshot
	if !discard {
		if _, err := os.Stat(marker); err == nil {
			discard = true
		} else if !os.IsNotExist(err) {
			return fmt.Errorf("stat cache snapshot discard marker: %w", err)
		}
	}
	if discard {
		if err := cacheSvc.RemoveSnapshot(dir); err != nil {
			return fmt.Errorf("remove cache snapshot after full restore: %w", err)
		}
		if err := os.Remove(marker); err != nil && !os.IsNotExist(err) {
			return fmt.Errorf("remove cache snapshot discard marker: %w", err)
		}
	} else if set.Bool(settings.KeyCachePersistenceEnabled) {
		_, _ = cacheSvc.LoadSnapshot(dir)
	}
	applyCacheRuntime(cacheSvc, set, dataDir)
	return nil
}

func applyCacheRuntime(cacheSvc *cache.Service, set *settings.Service, dataDir string) {
	if cacheSvc == nil || set == nil {
		return
	}
	cacheSvc.ApplyLimits(
		set.Int(settings.KeyCacheMaxItems),
		int64(set.Int(settings.KeyCacheMemoryLimitMB))*1024*1024,
	)
	interval := time.Duration(set.Int(settings.KeyCachePersistenceIntervalMin)) * time.Minute
	cacheSvc.ConfigurePersistence(set.Bool(settings.KeyCachePersistenceEnabled), cacheDir(dataDir), interval)
}

func snapshotCacheOnShutdown(cacheSvc *cache.Service, set *settings.Service, dataDir string) {
	if cacheSvc == nil || set == nil || !set.Bool(settings.KeyCachePersistenceEnabled) {
		return
	}
	_ = cacheSvc.SaveSnapshot(cacheDir(dataDir))
}

func settingsTouchesCache(changed map[string]string) bool {
	keys := []string{
		settings.KeyCacheEnabled,
		settings.KeyCacheTTL,
		settings.KeyCacheMaxItems,
		settings.KeyCacheMemoryLimitMB,
		settings.KeyCachePersistenceEnabled,
		settings.KeyCachePersistenceIntervalMin,
	}
	for _, k := range keys {
		if _, ok := changed[k]; ok {
			return true
		}
	}
	return false
}
