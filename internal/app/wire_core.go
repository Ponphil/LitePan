package app

import (
	"context"
	"fmt"
	"path/filepath"

	virtualmedia "litepan/drivers/VirtualMedia"
	"litepan/internal/auth"
	"litepan/internal/cache"
	"litepan/internal/config"
	"litepan/internal/core/driverexec"
	"litepan/internal/driver"
	"litepan/internal/eventbus"
	"litepan/internal/logx"
	"litepan/internal/plugin"
	"litepan/internal/settings"
	"litepan/pkg/secretkey"
)

type coreBundle struct {
	plugins  *plugin.Service
	bus      *eventbus.Bus
	cache    *cache.Service
	drivers  *driver.Manager
	auth     *auth.Service
	sched    *auth.Scheduler
	exec     *driverexec.Executor
	listHits *cache.HitTracker
	secret   []byte
}

func wireCore(ctx context.Context, cfg config.Config, logs *logx.Manager, st *storeBundle, discardCacheSnapshot bool) (*coreBundle, error) {
	bus := eventbus.New(logs.For(logx.ModuleSystem))
	cacheSvc := cache.NewService(cache.Options{
		MaxItems: st.settings.Int(settings.KeyCacheMaxItems),
		MemLimit: int64(st.settings.Int(settings.KeyCacheMemoryLimitMB)) * 1024 * 1024,
		Log:      logs.For(logx.ModuleCache),
	})
	cache.NewCleaner(cacheSvc, logs.For(logx.ModuleCache)).Register(bus)

	mgr := driver.NewManager(st.store.Accounts, st.store.AuthStates, st.store.Configs, logs.For(logx.ModuleDriver))
	plugins, err := plugin.New(plugin.Options{
		RootDir:    filepath.Join(cfg.DataDir, "plugins"),
		APIBaseURL: pluginAPIBaseURL(cfg.ListenAddr),
		Log:        logs.For(logx.ModuleSystem),
		GlobalProxyEnv: func(apiBaseURL string) []string {
			return st.settings.OutboundProxy().Environment(apiBaseURL)
		},
	})
	if err != nil {
		return nil, err
	}
	mgr.SetFactories(driver.Factories{virtualmedia.DriverName: func() driver.Driver { return virtualmedia.New(plugins) }})
	authSvc := auth.NewService(auth.Options{
		Accounts:   st.store.Accounts,
		AuthStates: st.store.AuthStates,
		Drivers:    mgr,
		Bus:        bus,
		Log:        logs.For(logx.ModuleAuth),
		ActiveEnabled: func() bool {
			return st.settings.Bool(settings.KeyAuthActiveRefresh)
		},
	})
	if err := authSvc.LoadManagedAccounts(ctx); err != nil {
		return nil, fmt.Errorf("load auth accounts: %w", err)
	}

	if err := initCachePersistence(cacheSvc, st.settings, cfg.DataDir, discardCacheSnapshot); err != nil {
		return nil, fmt.Errorf("init cache persistence: %w", err)
	}

	secret, err := secretkey.LoadOrCreate(cfg.DataDir)
	if err != nil {
		return nil, fmt.Errorf("load secret key: %w", err)
	}

	return &coreBundle{
		plugins:  plugins,
		bus:      bus,
		cache:    cacheSvc,
		drivers:  mgr,
		auth:     authSvc,
		sched:    auth.NewScheduler(authSvc, logs.For(logx.ModuleAuth)),
		exec:     driverexec.New(mgr, authSvc.Gate()),
		listHits: cache.NewHitTracker(),
		secret:   secret,
	}, nil
}
