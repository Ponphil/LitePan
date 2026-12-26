package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	virtualmedia "litepan/drivers/VirtualMedia"
	"litepan/internal/account"
	"litepan/internal/cache"
	"litepan/internal/core/driverexec"
	"litepan/internal/domain"
	"litepan/internal/driver"
	"litepan/internal/playback"
	"litepan/internal/plugin"
	"litepan/internal/store"
)

func TestListDriversHidesVirtualWithoutSourcePlugin(t *testing.T) {
	plugins, err := plugin.New(plugin.Options{RootDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	f := driver.Factories{virtualmedia.DriverName: func() driver.Driver { return virtualmedia.New(plugins) }}
	rec := httptest.NewRecorder()
	(&Handler{availableDrivers: f.ListAvailable}).listDrivers(rec, httptest.NewRequest(http.MethodGet, "/api/admin/drivers", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	var body struct {
		Data []driver.DriverInfo `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	found := false
	for _, info := range body.Data {
		if info.Name == virtualmedia.DriverName {
			found = true
			if info.Available {
				t.Fatal("virtual driver must be marked unavailable when no enabled virtual source plugin exists")
			}
		}
	}
	if !found {
		t.Fatal("virtual driver missing from /drivers response; existing account metadata must stay available")
	}
}

func TestListDriversKeepsVirtualOfferedWhenAccountExists(t *testing.T) {
	ctx := context.Background()
	db, err := store.Open(ctx, store.Options{Path: filepath.Join(t.TempDir(), "virtual-driver.db")})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if err := db.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	repos := store.New(db)
	svc := account.NewService(account.Options{Accounts: repos.Accounts, AuthStates: repos.AuthStates})
	if _, err := svc.Create(ctx, account.Input{Name: "虚拟媒体源", DriverType: virtualmedia.DriverName, IsActive: true}); err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	f := driver.Factories{virtualmedia.DriverName: func() driver.Driver { return virtualmedia.New(&mediaCatalog{name: "来源"}) }}
	(&Handler{accountSvc: svc, availableDrivers: f.ListAvailable}).listDrivers(rec, httptest.NewRequest(http.MethodGet, "/api/admin/drivers", nil))
	var body struct {
		Data []driver.DriverInfo `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	for _, info := range body.Data {
		if info.Name == virtualmedia.DriverName && !info.Available {
			t.Fatal("an existing virtual account must not hide the driver from the picker; Next should show the singleton toast")
		}
	}
}

type mediaCatalog struct{ name string }

func (m *mediaCatalog) VirtualSources(context.Context) ([]domain.VirtualSourceInfo, error) {
	return []domain.VirtualSourceInfo{{PluginID: "media", Name: m.name}}, nil
}
func (m *mediaCatalog) ListVirtual(context.Context, string, string) ([]domain.VirtualEntry, error) {
	return []domain.VirtualEntry{{Name: "movie.m3u8"}}, nil
}
func (m *mediaCatalog) ResolveVirtual(context.Context, string, string) (*domain.VirtualStream, error) {
	if m.name == "" {
		return nil, domain.Errf(domain.CodeNotFound)
	}
	return &domain.VirtualStream{URL: "https://example.com/movie.m3u8"}, nil
}

func TestVirtualCatalogIsolationAndDynamicPlayback(t *testing.T) {
	ctx := t.Context()
	makeDriver := func(c *mediaCatalog) driver.Driver {
		f := driver.Factories{virtualmedia.DriverName: func() driver.Driver { return virtualmedia.New(c) }}
		d, _ := f.New(virtualmedia.DriverName)
		return d
	}
	first := &mediaCatalog{name: "一"}
	a, b := makeDriver(first), makeDriver(&mediaCatalog{name: "二"})
	for want, d := range map[string]driver.Driver{"一": a, "二": b} {
		items, err := d.ListFiles(ctx, "0")
		if err != nil || len(items) != 1 || items[0].Name != want {
			t.Fatalf("目录串用：%v，%v", items, err)
		}
	}
	c := cache.NewService(cache.Options{MaxItems: 32})
	t.Cleanup(c.Close)
	p := playback.NewService(driverexec.New(hlsPreviewProvider{a}, nil), c)
	resolve := func() error { _, err := p.Resolve(ctx, 1, "vsrc:media/movie.m3u8", "ua", false, true); return err }
	if err := resolve(); err != nil {
		t.Fatal(err)
	}
	first.name = ""
	if err := resolve(); err == nil {
		t.Fatal("停用来源后仍返回了旧直链")
	}
}
