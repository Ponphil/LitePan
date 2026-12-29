package store_test

import (
	"database/sql"
	"path/filepath"
	"testing"

	"litepan/internal/store"
)

func migration28Path(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "proxy-upgrade.db")
	db, err := store.Open(t.Context(), store.Options{Path: path})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Migrate(t.Context()); err != nil {
		_ = db.Close()
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	return path
}

// rewindTo27 removes 0028 so tests can reproduce an old install's config rows.
func rewindTo27(t *testing.T, path string) *sql.DB {
	t.Helper()
	raw, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := raw.ExecContext(t.Context(),
		`DELETE FROM schema_migrations WHERE version=28`); err != nil {
		_ = raw.Close()
		t.Fatal(err)
	}
	if _, err := raw.ExecContext(t.Context(),
		`DELETE FROM configs WHERE key LIKE 'global_proxy_%' OR key='mo_use_global_proxy'`); err != nil {
		_ = raw.Close()
		t.Fatal(err)
	}
	return raw
}

func proxyConfigs(t *testing.T, path string) map[string]string {
	t.Helper()
	raw, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Close()
	rows, err := raw.QueryContext(t.Context(),
		`SELECT key,value FROM configs WHERE key LIKE 'global_proxy_%' OR key='mo_use_global_proxy'`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	out := map[string]string{}
	for rows.Next() {
		var key, value string
		if err := rows.Scan(&key, &value); err != nil {
			t.Fatal(err)
		}
		out[key] = value
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestMigration0028MigratesLegacyProxy(t *testing.T) {
	t.Run("启用状态同时迁给全局总开关和 TMDB", func(t *testing.T) {
		path := migration28Path(t)
		raw := rewindTo27(t, path)
		setConfig(t, raw, "mo_proxy_enabled", "1")
		setConfig(t, raw, "mo_proxy_url", "http://127.0.0.1:7890")
		setConfig(t, raw, "mo_proxy_username", "user")
		setConfig(t, raw, "mo_proxy_password", "secret")
		_ = raw.Close()

		migrateAgain(t, path)
		got := proxyConfigs(t, path)
		want := map[string]string{
			"global_proxy_enabled":  "true",
			"global_proxy_url":      "http://127.0.0.1:7890",
			"global_proxy_username": "user",
			"global_proxy_password": "secret",
			"mo_use_global_proxy":   "true",
		}
		for key, value := range want {
			if got[key] != value {
				t.Errorf("%s = %q, want %q", key, got[key], value)
			}
		}
	})

	t.Run("关闭状态也保留地址和认证且不自动打开插件", func(t *testing.T) {
		path := migration28Path(t)
		raw := rewindTo27(t, path)
		setConfig(t, raw, "mo_proxy_enabled", "false")
		setConfig(t, raw, "mo_proxy_url", "socks5://127.0.0.1:1080")
		setConfig(t, raw, "mo_proxy_username", "user")
		setConfig(t, raw, "mo_proxy_password", "secret")
		_ = raw.Close()

		migrateAgain(t, path)
		got := proxyConfigs(t, path)
		if got["global_proxy_enabled"] != "false" || got["mo_use_global_proxy"] != "false" {
			t.Fatalf("关闭状态迁移结果不正确：%v", got)
		}
		if got["global_proxy_url"] != "socks5://127.0.0.1:1080" ||
			got["global_proxy_username"] != "user" ||
			got["global_proxy_password"] != "secret" {
			t.Fatalf("已填写但关闭的旧配置丢失：%v", got)
		}
	})

	t.Run("只填写地址时保留地址但不启用", func(t *testing.T) {
		path := migration28Path(t)
		raw := rewindTo27(t, path)
		setConfig(t, raw, "mo_proxy_url", "http://127.0.0.1:7890")
		_ = raw.Close()

		migrateAgain(t, path)
		got := proxyConfigs(t, path)
		if got["global_proxy_url"] != "http://127.0.0.1:7890" {
			t.Fatalf("旧地址未迁移：%v", got)
		}
		if _, ok := got["global_proxy_enabled"]; ok {
			t.Fatalf("旧启用键不存在时不应写入开关：%v", got)
		}
	})

	t.Run("已有新配置时不被旧值覆盖", func(t *testing.T) {
		path := migration28Path(t)
		raw := rewindTo27(t, path)
		setConfig(t, raw, "mo_proxy_enabled", "true")
		setConfig(t, raw, "mo_proxy_url", "http://old.example:7890")
		setConfig(t, raw, "global_proxy_enabled", "false")
		setConfig(t, raw, "global_proxy_url", "http://new.example:7890")
		setConfig(t, raw, "mo_use_global_proxy", "false")
		_ = raw.Close()

		migrateAgain(t, path)
		got := proxyConfigs(t, path)
		if got["global_proxy_enabled"] != "false" || got["global_proxy_url"] != "http://new.example:7890" ||
			got["mo_use_global_proxy"] != "false" {
			t.Fatalf("新配置被旧值覆盖：%v", got)
		}
	})
}
