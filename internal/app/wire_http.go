package app

import (
	"net"
	"net/http"
	"strings"
	"time"

	"litepan/internal/adminauth"
	"litepan/internal/announcement"
	"litepan/internal/api"
	"litepan/internal/apikey"
	"litepan/internal/backuprestore"
	"litepan/internal/buildinfo"
	"litepan/internal/cache"
	"litepan/internal/config"
	"litepan/internal/logx"
	"litepan/internal/notification"
	"litepan/internal/settings"
)

func wireHTTPServer(cfg config.Config, logs *logx.Manager, st *storeBundle, core *coreBundle, svc *servicesBundle, onRestart func()) (*http.Server, error) {
	notifySvc := notification.NewService(notification.Options{
		Repo:     st.store.Notifications,
		Accounts: st.store.Accounts,
		Log:      logs.For(logx.ModuleSystem),
	})
	notifySvc.Register(core.bus)

	apiKeySvc := apikey.New(apikey.Options{
		Repo:     st.store.ApiKeys,
		Settings: st.settings,
		Strm:     svc.strm,
		StrmDir:  cfg.StrmDir,
		Secret:   core.secret,
	})
	if svc.automation != nil {
		svc.automation.SetApiKeys(apiKeySvc)
	}
	backupRestoreSvc, err := backuprestore.New(backuprestore.Options{
		DataDir:   cfg.DataDir,
		DBPath:    cfg.DBPath,
		Version:   buildinfo.Version,
		DB:        st.db,
		Configs:   st.store.Configs,
		Secret:    core.secret,
		Log:       logs.For(logx.ModuleSystem),
		OnRestart: onRestart,
	})
	if err != nil {
		return nil, err
	}
	localResourcesSvc := newLocalResourcesService(cfg, logs, st, core, svc, backupRestoreSvc)
	router := api.NewRouter(api.Deps{
		HLSAllowedEndpoints: cfg.HLSAllowedEndpoints,
		AvailableDrivers:    core.drivers.ListAvailable,
		Logs:                logs,
		AccountSvc:          svc.account,
		AccountProfile:      svc.accountProfile,
		Accounts:            st.store.Accounts,
		Configs:             st.store.Configs,
		Settings:            st.settings,
		Secret:              core.secret,
		Cache:               core.cache,
		ListHitTracker:      core.listHits,
		Files:               svc.files,
		Favorites:           svc.favorites,
		Uploads:             svc.uploads,
		OfflineDownloads:    svc.offlineDownloads,
		CloudShares:         svc.cloudShares,
		Playback:            svc.playback,
		Strm:                svc.strm,
		StrmDelete:          svc.strmDelete,
		CacheRetention:      svc.cacheRetention,
		MediaOrganize:       svc.mediaOrganize,
		AIOrganize:          svc.aiOrganize,
		ClassifyOrganize:    svc.classifyOrganize,
		StrmScrape:          svc.strmScrape,
		Automation:          svc.automation,
		Fuse:                svc.fuse,
		CrossTransfer:       svc.crossTransfer,
		EmbyProxy:           svc.embyProxy,
		FnosProxy:           svc.fnosProxy,
		QuarkTV:             svc.quarktv,
		ApiKeys:             apiKeySvc,
		Auth:                core.auth,
		AuthSched:           core.sched,
		AdminAuth:           adminauth.New(st.store.Configs, core.secret, logs.For(logx.ModuleAPI)),
		Notifications:       notifySvc,
		Announcement:        announcement.New(announcement.DefaultURL),
		BackupRestore:       backupRestoreSvc,
		Plugins:             core.plugins,
		LocalResources:      localResourcesSvc,
		DataDir:             cfg.DataDir,
		StrmDir:             cfg.StrmDir,
		OnSettingsUpdated:   cacheSettingsHook(core.cache, st.settings, cfg.DataDir),
	})

	return &http.Server{
		Addr:              cfg.ListenAddr,
		Handler:           router,
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       120 * time.Second,
	}, nil
}

func pluginAPIBaseURL(listenAddr string) string {
	addr := strings.TrimSpace(listenAddr)
	if addr == "" {
		return "http://127.0.0.1:5211"
	}
	if _, port, err := net.SplitHostPort(addr); err == nil && port != "" {
		return "http://127.0.0.1:" + port
	}
	if strings.HasPrefix(addr, ":") {
		return "http://127.0.0.1" + addr
	}
	return "http://127.0.0.1:5211"
}

func cacheSettingsHook(cacheSvc *cache.Service, settingsSvc *settings.Service, dataDir string) func(map[string]string) {
	return func(changed map[string]string) {
		if !settingsTouchesCache(changed) {
			return
		}
		applyCacheRuntime(cacheSvc, settingsSvc, dataDir)
	}
}
