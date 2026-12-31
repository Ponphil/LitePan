package dav

import (
	"context"
	"strings"
	"time"

	"litepan/internal/cache"
	"litepan/internal/file"
	"litepan/internal/settings"
)

type webdavCache struct {
	cache    *cache.Service
	settings *settings.Service
	files    *file.Service
}

func newWebDAVCache(c *cache.Service, settings *settings.Service, files *file.Service) *webdavCache {
	return &webdavCache{cache: c, settings: settings, files: files}
}

func (w *webdavCache) enabled() bool {
	if w == nil || w.cache == nil || w.settings == nil {
		return false
	}
	if !w.settings.Bool(settings.KeyCacheEnabled) {
		return false
	}
	return w.settings.Bool(settings.KeyWebDAVCacheEnabled)
}

func (w *webdavCache) ttl(ctx context.Context, accountID int64) time.Duration {
	if w.files == nil {
		return 0
	}
	return w.files.DirCacheTTL(ctx, accountID)
}

func propfindCacheKey(webPath, depth string) string {
	depth = strings.TrimSpace(depth)
	if depth == "" {
		depth = "infinity"
	}
	return "PROPFIND|" + webPath + "|depth=" + depth
}

func (w *webdavCache) getPropfind(accountID int64, webPath, depth string) ([]byte, bool) {
	key := propfindCacheKey(webPath, depth)
	return cache.GetAs[[]byte](w.cache, cache.WebDAVMetaKey(accountID, key))
}

func (w *webdavCache) setPropfind(ctx context.Context, accountID int64, webPath, depth string, body []byte) {
	ttl := w.ttl(ctx, accountID)
	if ttl <= 0 {
		return
	}
	key := propfindCacheKey(webPath, depth)
	cache.SetAs(w.cache, cache.WebDAVMetaKey(accountID, key), append([]byte(nil), body...), ttl)
}
