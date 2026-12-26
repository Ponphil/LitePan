package virtualmedia

import (
	"context"
	"sort"
	"strings"

	"litepan/internal/domain"
	"litepan/internal/driver"
)

const (
	DriverName    = "virtual"
	rootID        = "0"
	sourcePrefix  = "vsrc:"
	maxPathLength = 4096
)

// Driver 是只读虚拟媒体源的入口；来源由插件声明并发布。
type Driver struct{ catalog Catalog }

var config = driver.Config{
	Name:             DriverName,
	DisplayName:      "虚拟媒体源",
	Description:      "只读虚拟目录：内容来自已启用的来源插件，不占用网盘空间",
	SetupHint:        "虚拟媒体源不存储文件，也不需要认证。启用「点播源管理」等来源插件后，它的目录会出现在这个账号的根目录下。",
	SingletonAccount: true,
	CardTags:         []string{"只读", "虚拟", "媒体源"},
	SortOrder:        101,
	AuthLabel:        "虚拟",
	CardColor:        "#0f766e",
	CardLogo:         "/logos/virtual.png",
	DefaultRoot:      rootID,
	AuthType:         driver.AuthNone,
	DirCacheDisabled: true,
}

func New(c Catalog) driver.Driver { return &Driver{catalog: c} }

func init() {
	driver.Register(func() driver.Driver { return New(nil) })
}

func (d *Driver) Available(ctx context.Context) bool {
	if d.catalog == nil {
		return false
	}
	sources, err := d.catalog.VirtualSources(ctx)
	return err == nil && len(sources) > 0
}

func (d *Driver) Config() driver.Config { return config }

func (d *Driver) GetAddition() any { return &struct{}{} }

func (d *Driver) Init(context.Context) error { return nil }

func (d *Driver) Drop(context.Context) error { return nil }

func (d *Driver) Ping(context.Context) error { return nil }

func (d *Driver) ListFiles(ctx context.Context, parentID string) ([]domain.FileItem, error) {
	if isRoot(parentID) {
		c := d.catalog
		if c == nil {
			return []domain.FileItem{}, nil
		}
		sources, err := c.VirtualSources(ctx)
		if err != nil {
			return nil, err
		}
		items := make([]domain.FileItem, 0, len(sources))
		for _, source := range sources {
			items = append(items, domain.FileItem{ID: sourceRootID(source.PluginID), Name: source.Name, IsDir: true, IDKind: domain.IDPath})
		}
		sort.Slice(items, func(i, j int) bool { return items[i].Name < items[j].Name })
		return items, nil
	}
	pluginID, rel, ok := parseVirtualID(parentID)
	if !ok {
		return nil, domain.Errorf(domain.CodeNotFound, "虚拟目录不存在")
	}
	c := d.catalog
	if c == nil {
		return nil, domain.Errorf(domain.CodeNotFound, "虚拟目录不存在")
	}
	entries, err := c.ListVirtual(ctx, pluginID, rel)
	if err != nil {
		return nil, err
	}
	items := make([]domain.FileItem, 0, len(entries))
	for _, entry := range entries {
		if !domain.ValidVirtualEntryName(entry.Name) {
			return nil, domain.Errorf(domain.CodeDriverError, "虚拟源返回了不合法的条目名")
		}
		items = append(items, virtualEntryItem(pluginID, rel, entry))
	}
	return items, nil
}

// GetFileInfo 查询根目录、来源根目录或一个子条目；子条目通过所属父目录的 list 结果定位。
func (d *Driver) GetFileInfo(ctx context.Context, fileID string) (*domain.FileItem, error) {
	if isRoot(fileID) {
		return &domain.FileItem{ID: rootID, Name: "虚拟媒体源", IsDir: true}, nil
	}
	pluginID, rel, ok := parseVirtualID(fileID)
	if !ok {
		return nil, domain.Errorf(domain.CodeNotFound, "虚拟条目不存在")
	}
	c := d.catalog
	if c == nil {
		return nil, domain.Errorf(domain.CodeNotFound, "虚拟条目不存在")
	}
	if rel == "" {
		sources, err := c.VirtualSources(ctx)
		if err != nil {
			return nil, err
		}
		for _, source := range sources {
			if source.PluginID == pluginID {
				return &domain.FileItem{ID: sourceRootID(pluginID), Name: source.Name, IsDir: true, IDKind: domain.IDPath}, nil
			}
		}
		return nil, domain.Errorf(domain.CodeNotFound, "虚拟源不存在")
	}
	parent, name := splitVirtualPath(rel)
	entries, err := c.ListVirtual(ctx, pluginID, parent)
	if err != nil {
		return nil, err
	}
	for _, entry := range entries {
		if entry.Name == name {
			item := virtualEntryItem(pluginID, parent, entry)
			return &item, nil
		}
	}
	return nil, domain.Errorf(domain.CodeNotFound, "虚拟条目不存在")
}

// ResolveDownload 只在播放/读取时向插件要当下的播放地址，不持久化过期 URL。
func (d *Driver) ResolveDownload(ctx context.Context, req driver.DownloadRequest) (*domain.DownloadInfo, error) {
	pluginID, rel, ok := parseVirtualID(req.FileID)
	if !ok || rel == "" {
		return nil, domain.Errorf(domain.CodeNotFound, "虚拟条目不存在")
	}
	c := d.catalog
	if c == nil {
		return nil, domain.Errorf(domain.CodeNotImplement, "虚拟媒体源来源未接入")
	}
	stream, err := c.ResolveVirtual(ctx, pluginID, rel)
	if err != nil {
		return nil, err
	}
	return &domain.DownloadInfo{
		NoCache:  true,
		URL:      stream.URL,
		Headers:  stream.Headers,
		Mode:     stream.Mode,
		FileName: nameFromPath(rel),
	}, nil
}

func sourceRootID(pluginID string) string { return sourcePrefix + pluginID }

func virtualEntryItem(pluginID, parent string, entry domain.VirtualEntry) domain.FileItem {
	rel := entry.Name
	if parent != "" {
		rel = parent + "/" + rel
	}
	return domain.FileItem{ID: sourceRootID(pluginID) + "/" + rel, Name: entry.Name, Size: entry.Size, IsDir: entry.IsDir, IDKind: domain.IDPath}
}

func isRoot(id string) bool {
	id = strings.TrimSpace(id)
	return id == "" || id == rootID
}

// parseVirtualID 解析 vsrc:<pluginID>[/<relative path>]；空路径代表来源根目录。
func parseVirtualID(id string) (pluginID, rel string, ok bool) {
	if !strings.HasPrefix(id, sourcePrefix) || len(id) > maxPathLength {
		return "", "", false
	}
	rest := strings.TrimPrefix(id, sourcePrefix)
	if rest == "" {
		return "", "", false
	}
	pluginID, rel, _ = strings.Cut(rest, "/")
	if pluginID == "" || strings.ContainsAny(pluginID, "/\\") {
		return "", "", false
	}
	if rel != "" && !domain.ValidVirtualPath(rel, false) {
		return "", "", false
	}
	return pluginID, rel, true
}

func splitVirtualPath(rel string) (parent, name string) {
	if i := strings.LastIndexByte(rel, '/'); i >= 0 {
		return rel[:i], rel[i+1:]
	}
	return "", rel
}

func nameFromPath(rel string) string {
	_, name := splitVirtualPath(rel)
	return name
}

var _ driver.Downloader = (*Driver)(nil)
