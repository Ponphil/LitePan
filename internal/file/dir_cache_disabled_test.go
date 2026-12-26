package file

import (
	"context"
	"testing"

	"litepan/internal/domain"
	"litepan/internal/driver"
)

type dirCacheTestAccounts struct{ domain.AccountRepository }

func (dirCacheTestAccounts) Get(context.Context, int64) (*domain.Account, error) {
	return &domain.Account{ID: 1, DriverType: "dircachetest"}, nil
}

type dirCacheTestDriver struct{ driver.Driver }

func (dirCacheTestDriver) Config() driver.Config {
	return driver.Config{Name: "dircachetest", DirCacheDisabled: true}
}
func (dirCacheTestDriver) GetAddition() any           { return &struct{}{} }
func (dirCacheTestDriver) Init(context.Context) error { return nil }
func (dirCacheTestDriver) Drop(context.Context) error { return nil }
func (dirCacheTestDriver) Ping(context.Context) error { return nil }
func (dirCacheTestDriver) ListFiles(context.Context, string) ([]domain.FileItem, error) {
	return nil, nil
}

func TestDirCacheDisabledOverridesGlobalTTL(t *testing.T) {
	driver.Register(func() driver.Driver { return &dirCacheTestDriver{} })
	if info, ok := driver.Lookup("dircachetest"); !ok || !info.DirCacheDisabled {
		t.Fatalf("未注册 DirCacheDisabled 能力：%+v", info)
	}
	svc := NewService(nil, nil, dirCacheTestAccounts{}, nil, nil, nil)
	if got := svc.DirCacheTTL(context.Background(), 1); got != 0 {
		t.Fatalf("DirCacheTTL() = %v，期望 0", got)
	}
}
