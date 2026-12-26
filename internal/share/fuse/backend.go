//go:build fuse

package fuse

import (
	"sync"

	"litepan/internal/domain"
)

type backend struct {
	deps  Deps
	mount *domain.FuseMount

	// 同一挂载共享元数据锁，目录改名时一起更新驻留子节点。持锁期间不访问网盘。
	itemMu sync.RWMutex
}

func (b *backend) accountID() int64 {
	if b == nil || b.mount == nil {
		return 0
	}
	return b.mount.AccountID
}

func (b *backend) snapshot(item *domain.FileItem) domain.FileItem {
	b.itemMu.RLock()
	defer b.itemMu.RUnlock()
	return *item
}
