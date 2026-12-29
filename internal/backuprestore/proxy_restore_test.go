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
		settings.KeyGlobalProxyEnabled: "true",
		settings.KeyGlobalProxyURL:     "http://new.example:7890",
		settings.KeyMOUseGlobalProxy:   "true",
	}
	migrateLegacyProxy(current)
	if current[settings.KeyGlobalProxyEnabled] != "true" ||
		current[settings.KeyGlobalProxyURL] != "http://new.example:7890" ||
		current[settings.KeyMOUseGlobalProxy] != "true" {
		t.Fatalf("已有新配置被旧值覆盖：%v", current)
	}
}

func TestSettingsRestoreMigratesLegacyProxy(t *testing.T) {
	env := newTestEnv(t)
	env.close(t)
	payload := settingsPayload{Version: settingsPayloadVersion, Configs: map[string]string{
		"mo_proxy_enabled":  "true",
		"mo_proxy_url":      "http://127.0.0.1:7890",
		"mo_proxy_username": "user",
		"mo_proxy_password": "secret",
	}}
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
	defer db.Close()
	values, err := store.New(db).Configs.All(env.ctx)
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
