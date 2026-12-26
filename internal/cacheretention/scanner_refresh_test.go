package cacheretention

import (
	"context"
	"testing"
	"time"

	"litepan/internal/cache"
	"litepan/internal/core/driverexec"
	"litepan/internal/domain"
	"litepan/internal/driver"
	"litepan/internal/file"
)

type refreshTestDriver struct {
	driver.Driver
	calls int
	items []domain.FileItem
}

func (*refreshTestDriver) Config() driver.Config      { return driver.Config{Name: "refresh-test"} }
func (*refreshTestDriver) GetAddition() any           { return &struct{}{} }
func (*refreshTestDriver) Init(context.Context) error { return nil }
func (*refreshTestDriver) Drop(context.Context) error { return nil }
func (*refreshTestDriver) Ping(context.Context) error { return nil }
func (d *refreshTestDriver) ListFiles(context.Context, string) ([]domain.FileItem, error) {
	d.calls++
	return d.items, nil
}

type refreshTestProvider struct{ drv driver.Driver }

func (p refreshTestProvider) Get(context.Context, int64) (driver.Driver, error) { return p.drv, nil }

func TestCacheRetentionNearExpiryForcesDirectoryRefresh(t *testing.T) {
	c := cache.NewService(cache.Options{MaxItems: 16})
	t.Cleanup(c.Close)
	drv := &refreshTestDriver{items: []domain.FileItem{{ID: "fresh", Name: "fresh"}}}
	files := file.NewService(driverexec.New(refreshTestProvider{drv: drv}, nil), c, nil, nil, nil, nil)
	key := cache.DirKey(1, "root")
	c.Set(key, cache.DirList{{ID: "old", Name: "old"}}, time.Minute)
	sc := &scanner{files: files, cache: c}
	items, refreshed, err := sc.listDir(context.Background(), 1, "root")
	if err != nil {
		t.Fatal(err)
	}
	if !refreshed || len(items) != 1 || items[0].ID != "fresh" || drv.calls != 1 {
		t.Fatalf("接近过期应强制刷新：refreshed=%v items=%+v calls=%d", refreshed, items, drv.calls)
	}
	if raw, ok := c.Get(key); !ok || len(raw.(cache.DirList)) != 1 || raw.(cache.DirList)[0].ID != "fresh" {
		t.Fatalf("刷新后的目录未写入缓存：%+v, %v", raw, ok)
	}

	c.Set(key, cache.DirList{{ID: "cached", Name: "cached"}}, time.Hour)
	items, refreshed, err = sc.listDir(context.Background(), 1, "root")
	if err != nil {
		t.Fatal(err)
	}
	if refreshed || drv.calls != 1 || len(items) != 1 || items[0].ID != "cached" {
		t.Fatalf("有效期充足的目录不应强制刷新：refreshed=%v items=%+v calls=%d", refreshed, items, drv.calls)
	}
}

func TestRefreshWindowIsLimitedForShortTTL(t *testing.T) {
	if got := refreshWindow(time.Minute); got != 12*time.Second {
		t.Fatalf("1 分钟缓存的提前刷新窗口 = %v，期望 12 秒", got)
	}
	if got := refreshWindow(30 * time.Minute); got != 2*time.Minute {
		t.Fatalf("30 分钟缓存的提前刷新窗口 = %v，期望 2 分钟", got)
	}
}
