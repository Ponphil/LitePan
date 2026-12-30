package backuprestore

import (
	"path/filepath"
	"testing"

	"litepan/internal/settings"
	"litepan/internal/store"
)

func TestMigrateLegacyProxy(t *testing.T) {
	values := map[string]string{
		"mo_proxy_enabled":  "1",
		"mo_proxy_url":      "http://127.0.0.1:7890",
		"mo_proxy_username": "user",
		"mo_proxy_password": "secret",
	}
	migrateLegacyProxy(values)
	want := map[string]string{
		settings.KeyGlobalProxyEnabled:  "true",
		settings.KeyGlobalProxyURL:      "http://127.0.0.1:7890",
		settings.KeyGlobalProxyUsername: "user",
		settings.KeyGlobalProxyPassword: "secret",
		settings.KeyMOUseGlobalProxy:    "true",
	}
	for key, expected := range want {
		if values[key] != expected {
			t.Errorf("%s = %q, want %q", key, values[key], expected)
		}
	}

	current := map[string]string{
		"mo_proxy_enabled":             "false",
		"mo_proxy_url":                 "http://old.example:7890",
		"mo_proxy_username":            "old",
		"mo_proxy_password":            "stale",
		settings.KeyGlobalProxyEnabled: "true",
		settings.KeyGlobalProxyURL:     "http://new.example:7890",
		settings.KeyMOUseGlobalProxy:   "true",
	}
	migrateLegacyProxy(current)
	if current[settings.KeyGlobalProxyEnabled] != "true" ||
		current[settings.KeyGlobalProxyURL] != "http://new.example:7890" ||
		current[settings.KeyGlobalProxyUsername] != "" || current[settings.KeyGlobalProxyPassword] != "" ||
		current[settings.KeyMOUseGlobalProxy] != "true" {
		t.Fatalf("已有新配置被旧值覆盖：%v", current)
	}
}

func TestSettingsRestoreProxyCredentials(t *testing.T) {
	for _, tc := range []struct {
		name   string
		backup map[string]string
		want   string
	}{
		{"无认证代理", map[string]string{settings.KeyGlobalProxyEnabled: "true", settings.KeyGlobalProxyURL: "http://new:7890"}, "http://new:7890"},
		{"旧包内嵌认证", map[string]string{"mo_proxy_enabled": "true", "mo_proxy_url": "http://alice:secret@new:7890"}, "http://alice:secret@new:7890"},
		{"旧包缺密码", map[string]string{"mo_proxy_enabled": "true", "mo_proxy_url": "http://new:7890", "mo_proxy_username": "alice"}, "http://new:7890"},
		{"不含代理设置", map[string]string{}, "http://bob:oldpass@old:7890"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			env := newTestEnv(t)
			if err := env.db.ReplaceConfigs(env.ctx, nil, map[string]string{
				settings.KeyGlobalProxyEnabled: "true", settings.KeyGlobalProxyURL: "http://old:7890",
				settings.KeyGlobalProxyUsername: "bob", settings.KeyGlobalProxyPassword: "oldpass",
			}); err != nil {
				t.Fatal(err)
			}
			repos := restoreProxySettings(t, env, tc.backup)
			svc, err := settings.New(t.Context(), repos.Configs)
			if err != nil {
				t.Fatal(err)
			}
			if svc.OutboundProxy().ProxyURL() != tc.want {
				t.Fatal("恢复后的代理地址与认证不匹配")
			}
		})
	}
}

func TestSettingsRestoreMigratesLegacyProxy(t *testing.T) {
	env := newTestEnv(t)
	repos := restoreProxySettings(t, env, map[string]string{
		"mo_proxy_enabled":  "true",
		"mo_proxy_url":      "http://127.0.0.1:7890",
		"mo_proxy_username": "user",
		"mo_proxy_password": "secret",
	})
	values, err := repos.Configs.All(env.ctx)
	if err != nil {
		t.Fatal(err)
	}
	if values[settings.KeyGlobalProxyEnabled] != "true" ||
		values[settings.KeyGlobalProxyURL] != "http://127.0.0.1:7890" ||
		values[settings.KeyGlobalProxyUsername] != "user" ||
		values[settings.KeyGlobalProxyPassword] != "secret" ||
		values[settings.KeyMOUseGlobalProxy] != "true" {
		t.Fatalf("旧备份代理设置未迁移：%v", values)
	}
}

func restoreProxySettings(t *testing.T, env *testEnv, configs map[string]string) *store.Store {
	t.Helper()
	env.close(t)
	payload := settingsPayload{Version: settingsPayloadVersion, Configs: configs}
	if err := writeJSONAtomic(filepath.Join(env.root, "settings", "configs.json"), payload); err != nil {
		t.Fatal(err)
	}
	if err := applyStagedRestore(env.ctx, env.dataDir, env.dbPath, env.root, pendingPlan{Scope: ScopeSettings}); err != nil {
		t.Fatal(err)
	}
	db, err := store.Open(env.ctx, store.Options{Path: env.dbPath})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return store.New(db)
}
