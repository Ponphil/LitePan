package cache

import (
	"sort"
	"strings"
	"time"

	"litepan/internal/domain"
	"litepan/internal/eventbus"
)

func UpsertDirListItem(list DirList, item domain.FileItem) DirList {
	out := make(DirList, 0, len(list)+1)
	for _, cur := range list {
		if cur.ID == item.ID {
			continue
		}
		out = append(out, cur)
	}
	out = append(out, item)
	sortDirList(out)
	return out
}

func sortDirList(list DirList) {
	sort.Slice(list, func(i, j int) bool {
		if list[i].IsDir != list[j].IsDir {
			return list[i].IsDir
		}
		return strings.ToLower(list[i].Name) < strings.ToLower(list[j].Name)
	})
}

func tryUpsertDirOnCreate(c *Service, e eventbus.FileMutated) bool {
	if c == nil || e.FileID == "" || e.FileName == "" {
		return false
	}
	key := DirKey(e.AccountID, e.ParentID)
	raw, ok := c.Get(key)
	if !ok {
		return false
	}
	list, ok := raw.(DirList)
	if !ok {
		return false
	}
	if len(list) == 0 {
		return false
	}
	for _, cur := range list {
		if cur.ID != e.FileID && strings.EqualFold(cur.Name, e.FileName) {
			return false
		}
	}
	idKind := list[0].IDKind
	for _, cur := range list {
		if cur.IDKind == domain.IDPath {
			idKind = domain.IDPath
			break
		}
	}
	item := domain.FileItem{
		ID:     e.FileID,
		Name:   e.FileName,
		Size:   e.FileSize,
		IsDir:  e.IsDir,
		IDKind: idKind,
	}
	if !e.ModTime.IsZero() {
		item.ModTime = e.ModTime
	} else {
		item.ModTime = time.Now()
	}
	updated := UpsertDirListItem(list, item)
	// 排序期间若已有另一项写入或目录失效，放弃增量更新，由调用方使目录失效。
	size := entrySize(key, updated)
	c.mu.Lock()
	defer c.mu.Unlock()
	el := c.items[key]
	if el == nil {
		return false
	}
	en := el.Value.(*entry)
	current, ok := en.value.(DirList)
	if !ok || len(current) != len(list) || &current[0] != &list[0] {
		return false
	}
	c.loadEpoch.Add(1)
	c.setEntryLocked(key, updated, size, en.expiresAt)
	return true
}
