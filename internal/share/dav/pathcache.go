package dav

import (
	"context"
	"os"
	"strings"

	"litepan/internal/cache"
	"litepan/internal/domain"
)

func (r *Resolver) rememberFile(ctx context.Context, accountID int64, relParts []string, parentID string, item domain.FileItem) {
	wc := r.wc
	if len(relParts) == 0 || !wc.enabled() {
		return
	}
	if ttl := wc.ttl(ctx, accountID); ttl > 0 {
		cache.SetAs(wc.cache, cache.PathMapKey(accountID, webPathFromParts(relParts)), cache.PathMapEntry{
			Item: item, ParentID: parentID,
		}, ttl)
	}
}

func webPathFromParts(parts []string) string {
	return "/" + strings.Join(parts, "/")
}

func (r *Resolver) resolveUnderAccount(ctx context.Context, accountID int64, parts []string) (*domain.FileItem, string, error) {
	wc := r.wc
	parentID := "0"
	start := 0

	if wc.enabled() {
		for end := len(parts); end > 0; end-- {
			prefix := webPathFromParts(parts[:end])
			ent, ok := cache.GetAs[cache.PathMapEntry](wc.cache, cache.PathMapKey(accountID, prefix))
			if !ok {
				continue
			}
			if end == len(parts) {
				return &ent.Item, ent.ParentID, nil
			}
			if !ent.Item.IsDir {
				break
			}
			parentID = ent.Item.ID
			start = end
			break
		}
	}

	item, parent, err := r.resolveUnderAccountFrom(ctx, accountID, parts, start, parentID)
	// 只有复用过缓存父目录，才可能因旧目录 ID 需要从根重新查找。
	if err != nil && start > 0 {
		cache.InvalidateWebDAVAccountCaches(wc.cache, accountID)
		return r.resolveUnderAccountFrom(ctx, accountID, parts, 0, "0")
	}
	return item, parent, err
}

func (r *Resolver) resolveUnderAccountFrom(ctx context.Context, accountID int64, parts []string, start int, parentID string) (*domain.FileItem, string, error) {
	for i := start; i < len(parts); i++ {
		part := parts[i]
		items, err := r.files.List(ctx, accountID, parentID, false)
		if err != nil {
			return nil, "", err
		}
		var found *domain.FileItem
		for j := range items {
			if items[j].Name == part {
				found = &items[j]
				break
			}
		}
		if found == nil {
			return nil, "", os.ErrNotExist
		}
		last := i == len(parts)-1
		if !last && !found.IsDir {
			return nil, "", os.ErrInvalid
		}
		r.rememberFile(ctx, accountID, parts[:i+1], parentID, *found)
		if last {
			return found, parentID, nil
		}
		parentID = found.ID
	}
	return nil, "", os.ErrNotExist
}
