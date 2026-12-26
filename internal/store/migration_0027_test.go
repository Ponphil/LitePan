package store_test

import (
	"database/sql"
	"encoding/json"
	"path/filepath"
	"testing"

	"litepan/internal/aiorganize"
	"litepan/internal/store"
)

const legacyAIBaseURLKey = "ai_organize_base_url"
const legacyAIAPIKeyKey = "ai_organize_api_key"
const legacyAIModelKey = "ai_organize_model"
const aiInstancesKey = "ai_organize_instances"

func migration27Path(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "upgrade.db")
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

// rewindTo26 rolls a fully migrated test DB back to the pre-0027 schema state.
func rewindTo26(t *testing.T, path string) *sql.DB {
	t.Helper()
	raw, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := raw.ExecContext(t.Context(), `DELETE FROM schema_migrations WHERE version=27`); err != nil {
		_ = raw.Close()
		t.Fatal(err)
	}
	for _, stmt := range []string{
		`CREATE INDEX idx_strm_branches_task ON strm_branches(task_id)`,
		`CREATE INDEX idx_cache_retention_account ON cache_retention_tasks(account_id)`,
		`CREATE INDEX idx_strm_remote_dir_cache_account ON strm_remote_dir_cache(account_id)`,
	} {
		if _, err := raw.ExecContext(t.Context(), stmt); err != nil {
			_ = raw.Close()
			t.Fatal(err)
		}
	}
	if _, err := raw.ExecContext(t.Context(), `DELETE FROM configs WHERE key LIKE 'ai_organize_%'`); err != nil {
		_ = raw.Close()
		t.Fatal(err)
	}
	return raw
}

func setConfig(t *testing.T, raw *sql.DB, key, value string) {
	t.Helper()
	if _, err := raw.ExecContext(t.Context(),
		`INSERT INTO configs(key,value) VALUES (?,?)
		 ON CONFLICT(key) DO UPDATE SET value=excluded.value`,
		key, value); err != nil {
		t.Fatal(err)
	}
}

func migrateAgain(t *testing.T, path string) {
	t.Helper()
	db, err := store.Open(t.Context(), store.Options{Path: path})
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := db.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
}

func TestMigration0027MigratesLegacyAIConfigAndDropsRedundantIndexes(t *testing.T) {
	path := migration27Path(t)
	raw := rewindTo26(t, path)
	if _, err := raw.ExecContext(t.Context(), `INSERT INTO configs(key,value) VALUES ('ai_organize_enabled','1')`); err != nil {
		_ = raw.Close()
		t.Fatal(err)
	}
	setConfig(t, raw, legacyAIBaseURLKey, "  https://legacy.example/v1  ")
	setConfig(t, raw, legacyAIAPIKeyKey, `  key "with quote" \ slash  `)
	setConfig(t, raw, legacyAIModelKey, "  legacy-model  ")
	_ = raw.Close()

	migrateAgain(t, path)
	raw, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Close()

	var rawInstances string
	if err := raw.QueryRowContext(t.Context(), `SELECT value FROM configs WHERE key=?`, aiInstancesKey).Scan(&rawInstances); err != nil {
		t.Fatal(err)
	}
	var instances []aiorganize.Instance
	if err := json.Unmarshal([]byte(rawInstances), &instances); err != nil {
		t.Fatalf("0027 生成的 instances 不是合法 JSON：%v", err)
	}
	if len(instances) != 1 || instances[0].Name != "默认" || instances[0].BaseURL != "https://legacy.example/v1" ||
		instances[0].APIKey != `key "with quote" \ slash` || instances[0].Model != "legacy-model" || !instances[0].Default || instances[0].ID == "" {
		t.Fatalf("旧单配置迁移结果不正确：%+v", instances)
	}
	var oldKeys int
	if err := raw.QueryRowContext(t.Context(), `SELECT COUNT(*) FROM configs WHERE key IN (?,?,?)`,
		legacyAIBaseURLKey, legacyAIAPIKeyKey, legacyAIModelKey).Scan(&oldKeys); err != nil {
		t.Fatal(err)
	}
	if oldKeys != 0 {
		t.Fatalf("旧 AI 设置键应清掉，仍有 %d 个", oldKeys)
	}
	var enabled string
	if err := raw.QueryRowContext(t.Context(), `SELECT value FROM configs WHERE key='ai_organize_enabled'`).Scan(&enabled); err != nil || enabled != "1" {
		t.Fatalf("enabled 不应被改：%q，%v", enabled, err)
	}
	var redundant int
	if err := raw.QueryRowContext(t.Context(), `SELECT COUNT(*) FROM sqlite_master WHERE type='index' AND name IN
		('idx_strm_branches_task','idx_cache_retention_account','idx_strm_remote_dir_cache_account')`).Scan(&redundant); err != nil {
		t.Fatal(err)
	}
	if redundant != 0 {
		t.Fatalf("0027 后冗余索引仍在：%d", redundant)
	}
	var integrity string
	if err := raw.QueryRowContext(t.Context(), `PRAGMA integrity_check`).Scan(&integrity); err != nil || integrity != "ok" {
		t.Fatalf("integrity_check = %q，%v", integrity, err)
	}
}

func TestMigration0027DoesNotOverwriteInstancesAndIgnoresMissingAPIKey(t *testing.T) {
	t.Run("已有 instances 保留", func(t *testing.T) {
		path := migration27Path(t)
		raw := rewindTo26(t, path)
		const existing = `[{"id":"keep","name":"新配置","base_url":"https://new.example/v1","api_key":"new-key","model":"new-model","default":true}]`
		setConfig(t, raw, aiInstancesKey, existing)
		setConfig(t, raw, legacyAIAPIKeyKey, "old-key")
		_ = raw.Close()

		migrateAgain(t, path)
		raw, err := sql.Open("sqlite", path)
		if err != nil {
			t.Fatal(err)
		}
		defer raw.Close()
		var got string
		if err := raw.QueryRowContext(t.Context(), `SELECT value FROM configs WHERE key=?`, aiInstancesKey).Scan(&got); err != nil {
			t.Fatal(err)
		}
		if got != existing {
			t.Fatalf("已有 instances 被覆盖：%q", got)
		}
		var oldKeys int
		if err := raw.QueryRowContext(t.Context(), `SELECT COUNT(*) FROM configs WHERE key IN (?,?,?)`,
			legacyAIBaseURLKey, legacyAIAPIKeyKey, legacyAIModelKey).Scan(&oldKeys); err != nil {
			t.Fatal(err)
		}
		if oldKeys != 0 {
			t.Fatalf("已有 instances 时也应清掉旧 AI 设置键，仍有 %d 个", oldKeys)
		}
	})

	t.Run("无旧 API Key 不造实例", func(t *testing.T) {
		path := migration27Path(t)
		raw := rewindTo26(t, path)
		setConfig(t, raw, legacyAIBaseURLKey, "https://legacy.example/v1")
		setConfig(t, raw, legacyAIModelKey, "legacy-model")
		_ = raw.Close()

		migrateAgain(t, path)
		raw, err := sql.Open("sqlite", path)
		if err != nil {
			t.Fatal(err)
		}
		defer raw.Close()
		var n int
		if err := raw.QueryRowContext(t.Context(), `SELECT COUNT(*) FROM configs WHERE key=?`, aiInstancesKey).Scan(&n); err != nil {
			t.Fatal(err)
		}
		if n != 0 {
			t.Fatalf("没有旧 API Key 不应生成 instances，仍 %d 条", n)
		}
	})

	t.Run("空实例数组且缺 base_url/model 时用默认值", func(t *testing.T) {
		path := migration27Path(t)
		raw := rewindTo26(t, path)
		setConfig(t, raw, aiInstancesKey, "[]")
		setConfig(t, raw, legacyAIAPIKeyKey, "legacy-key")
		_ = raw.Close()

		migrateAgain(t, path)
		raw, err := sql.Open("sqlite", path)
		if err != nil {
			t.Fatal(err)
		}
		defer raw.Close()
		var rawInstances string
		if err := raw.QueryRowContext(t.Context(), `SELECT value FROM configs WHERE key=?`, aiInstancesKey).Scan(&rawInstances); err != nil {
			t.Fatal(err)
		}
		var instances []aiorganize.Instance
		if err := json.Unmarshal([]byte(rawInstances), &instances); err != nil {
			t.Fatal(err)
		}
		if len(instances) != 1 || instances[0].BaseURL != "https://api.deepseek.com" || instances[0].Model != "deepseek-chat" || !instances[0].Default {
			t.Fatalf("缺省 base_url/model 未使用原默认值：%+v", instances)
		}
	})
}
