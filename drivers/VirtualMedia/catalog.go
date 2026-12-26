package virtualmedia

import (
	"context"

	"litepan/internal/domain"
)

// Catalog 是宿主向虚拟媒体源驱动提供的来源目录。来源插件是实现方。
type Catalog interface {
	VirtualSources(ctx context.Context) ([]domain.VirtualSourceInfo, error)
	ListVirtual(ctx context.Context, pluginID, parent string) ([]domain.VirtualEntry, error)
	ResolveVirtual(ctx context.Context, pluginID, path string) (*domain.VirtualStream, error)
}
