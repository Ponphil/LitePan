package backuprestore

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"litepan/internal/aiorganize"
	"litepan/internal/cache"
	"litepan/internal/domain"
	"litepan/internal/store"
)

const testPassword = "correct-horse-battery-staple"

type testEnv struct {
	ctx     context.Context
	root    string
	dataDir string
	dbPath  string
	db      *store.DB
	store   *store.Store
	service *Service
}

func newTestEnv(t *testing.T) *testEnv {
	t.Helper()
	ctx := context.Background()
	root := t.TempDir()
	dataDir := filepath.Join(root, "data")
	dbPath := filepath.Join(root, "database", "litepan.db")
	if err := os.MkdirAll(filepath.Dir(dbPath), 0o700); err != nil {
		t.Fatal(err)
	}
	db, err := store.Open(ctx, store.Options{Path: dbPath})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Migrate(ctx); err != nil {
		_ = db.Close()
		t.Fatal(err)
	}
	st := store.New(db)
	secret := []byte("backup-test-secret-key-32-bytes!!")
	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dataDir, "secret.key"), secret, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(filepath.Dir(dbPath), "litepan_favorites.json"), []byte("{\"version\":1,\"accounts\":{\"1\":{\"open\":true,\"items\":[]}}}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	service, err := New(Options{
		DataDir: dataDir,
		DBPath:  dbPath,
		Version: "v-test",
		DB:      db,
		Configs: st.Configs,
		Secret:  secret,
	})
	if err != nil {
		t.Fatal(err)
	}
	return &testEnv{ctx: ctx, root: root, dataDir: dataDir, dbPath: dbPath, db: db, store: st, service: service}
}

func (e *testEnv) close(t *testing.T) {
	t.Helper()
	if e.db != nil {
		if err := e.db.Close(); err != nil {
			t.Fatal(err)
		}
		e.db = nil
	}
}

func (e *testEnv) applyAndReopen(t *testing.T, wantState string) *store.Store {
	t.Helper()
	e.close(t)
	status, err := ApplyPending(e.ctx, ApplyOptions{DataDir: e.dataDir, DBPath: e.dbPath})
	if err != nil || status.State != wantState {
		t.Fatalf("restore = %+v, err = %v, want %s", status, err, wantState)
	}
	db, err := store.Open(e.ctx, store.Options{Path: e.dbPath})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return store.New(db)
}

func createAccount(t *testing.T, env *testEnv, name string) int64 {
	t.Helper()
	id, err := env.store.Accounts.Create(env.ctx, &domain.Account{Name: name, DriverType: "localfs", Config: `{}`, IsActive: true})
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func TestSettingsRestoreKeepsCurrentAccountsAndAdmin(t *testing.T) {
	env := newTestEnv(t)
	defer env.close(t)
	createAccount(t, env, "backup-account")
	if err := env.store.Configs.Set(env.ctx, "cache_ttl", "15"); err != nil {
		t.Fatal(err)
	}
	if err := env.store.Configs.Set(env.ctx, "admin_username", "backup-admin"); err != nil {
		t.Fatal(err)
	}
	if err := env.store.Configs.Set(env.ctx, "admin_password", "backup-hash"); err != nil {
		t.Fatal(err)
	}
	record, err := env.service.Create(env.ctx, CreateRequest{Note: "settings", Password: testPassword})
	if err != nil {
		t.Fatal(err)
	}
	if record.Scope != ScopeSettings {
		t.Fatalf("scope = %q", record.Scope)
	}
	if err := env.store.Configs.Set(env.ctx, "cache_ttl", "99"); err != nil {
		t.Fatal(err)
	}
	if _, err := env.service.PrepareRestore(env.ctx, record.ID, RestoreRequest{Password: testPassword}); err != nil {
		t.Fatal(err)
	}
	if status := env.service.Status(); status.State != StateWaitingRestart {
		t.Fatalf("status = %+v", status)
	}
	plan, ok := env.service.readPending()
	if !ok {
		t.Fatal("missing pending plan")
	}
	if _, err := os.Stat(filepath.Join(env.service.restoreDir, "staging", plan.StageDir, "database", "litepan.db")); !os.IsNotExist(err) {
		t.Errorf("unexpected staged database, stat error = %v", err)
	}

	// 等待重启期间，管理员和网盘账号仍可能变化。
	if err := env.store.Configs.Set(env.ctx, "admin_username", "current-admin"); err != nil {
		t.Fatal(err)
	}
	if err := env.store.Configs.Set(env.ctx, "admin_password", "current-hash"); err != nil {
		t.Fatal(err)
	}
	if err := env.store.Configs.Set(env.ctx, "admin_session_generation", "current-session"); err != nil {
		t.Fatal(err)
	}
	createAccount(t, env, "current-account")
	st := env.applyAndReopen(t, StateRestoreSuccess)
	configs, err := st.Configs.All(env.ctx)
	if err != nil {
		t.Fatal(err)
	}
	if configs["cache_ttl"] != "15" {
		t.Fatalf("cache_ttl = %q", configs["cache_ttl"])
	}
	if configs["admin_username"] != "current-admin" || configs["admin_password"] != "current-hash" || configs["admin_session_generation"] != "current-session" {
		t.Fatalf("current admin was overwritten: %+v", configs)
	}
	accounts, err := st.Accounts.List(env.ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(accounts) != 2 {
		t.Fatalf("settings restore changed accounts: %d", len(accounts))
	}
}

func TestSettingsRestoreMigratesLegacyAI(t *testing.T) {
	env := newTestEnv(t)
	env.close(t)
	payload := settingsPayload{Version: settingsPayloadVersion, Configs: map[string]string{
		"ai_organize_api_key": " old-key ", "ai_organize_model": " model ", "ai_organize_base_url": " ",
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
	for key := range payload.Configs {
		if _, ok := values[key]; ok {
			t.Errorf("旧设置 %s 不应回写", key)
		}
	}
	var items []aiorganize.Instance
	if err := json.Unmarshal([]byte(values["ai_organize_instances"]), &items); err != nil || len(items) != 1 {
		t.Fatalf("旧模型未恢复，数量 %d，错误 %v", len(items), err)
	}
	if it := items[0]; it.ID == "" || !it.Default || it.APIKey != "old-key" || it.Model != "model" || it.BaseURL != "https://api.deepseek.com" {
		t.Error("恢复的默认模型与 0027 迁移结果不符")
	}
	const current = `[{"id":"saved","api_key":"new-key"}]`
	payload.Configs["ai_organize_instances"] = current
	if err := migrateLegacyAI(payload.Configs); err != nil || payload.Configs["ai_organize_instances"] != current {
		t.Fatalf("不应覆盖包内已有实例，错误 %v", err)
	}
}

func TestSettingsRestoreIgnoresLegacyStagedDatabase(t *testing.T) {
	for _, wantState := range []string{StateRestoreSuccess, StateRestoreRollback} {
		t.Run(wantState, func(t *testing.T) {
			env := newTestEnv(t)
			defer env.close(t)
			if err := env.store.Configs.Set(env.ctx, "admin_password", "backup-hash"); err != nil {
				t.Fatal(err)
			}
			record, err := env.service.Create(env.ctx, CreateRequest{Password: testPassword})
			if err != nil {
				t.Fatal(err)
			}
			if _, err := env.service.PrepareRestore(env.ctx, record.ID, RestoreRequest{Password: testPassword, RestoreAdmin: true}); err != nil {
				t.Fatal(err)
			}
			plan, ok := env.service.readPending()
			if !ok {
				t.Fatal("missing pending plan")
			}
			// 旧版设置恢复除 configs.json 外还留下了一份准备时的整库快照。
			stageDir := filepath.Join(env.service.restoreDir, "staging", plan.StageDir)
			if err := env.db.SnapshotTo(env.ctx, filepath.Join(stageDir, "database", "litepan.db")); err != nil {
				t.Fatal(err)
			}
			if wantState == StateRestoreRollback {
				if err := os.Remove(filepath.Join(stageDir, "settings", "configs.json")); err != nil {
					t.Fatal(err)
				}
			}
			id := createAccount(t, env, "late-account")
			for key, value := range map[string]string{"admin_password": "new-hash", "admin_session_generation": "new-session", "strm_token": "new-token"} {
				if err := env.store.Configs.Set(env.ctx, key, value); err != nil {
					t.Fatal(err)
				}
			}
			st := env.applyAndReopen(t, wantState)
			if _, err := st.Accounts.Get(env.ctx, id); err != nil {
				t.Fatal(err)
			}
			configs, err := st.Configs.All(env.ctx)
			if err != nil {
				t.Fatal(err)
			}
			if configs["strm_token"] != "new-token" {
				t.Fatal("strm_token was overwritten")
			}
			if wantState == StateRestoreRollback {
				if configs["admin_password"] != "new-hash" || configs["admin_session_generation"] != "new-session" {
					t.Fatalf("rollback lost current admin: %+v", configs)
				}
				return
			}
			generation := configs["admin_session_generation"]
			if configs["admin_password"] != "backup-hash" || generation == "" || generation == "new-session" {
				t.Fatalf("failed to restore admin and rotate session: %+v", configs)
			}
		})
	}
}

func TestFullRestoreReplacesAccountsButKeepsCurrentAdminByDefault(t *testing.T) {
	env := newTestEnv(t)
	defer env.close(t)
	createAccount(t, env, "backup-account")
	_ = env.store.Configs.Set(env.ctx, "admin_username", "backup-admin")
	_ = env.store.Configs.Set(env.ctx, "admin_password", "backup-hash")
	record, err := env.service.Create(env.ctx, CreateRequest{Note: "full", Password: testPassword, IncludeAccounts: true})
	if err != nil {
		t.Fatal(err)
	}
	if record.Scope != ScopeFull {
		t.Fatalf("scope = %q", record.Scope)
	}
	createAccount(t, env, "current-account")
	_ = env.store.Configs.Set(env.ctx, "admin_username", "current-admin")
	_ = env.store.Configs.Set(env.ctx, "admin_password", "current-hash")
	if err := os.WriteFile(filepath.Join(env.dataDir, "secret.key"), []byte("current-secret-must-be-replaced"), 0o600); err != nil {
		t.Fatal(err)
	}

	summary, err := env.service.PrepareRestore(env.ctx, record.ID, RestoreRequest{Password: testPassword})
	if err != nil {
		t.Fatal(err)
	}
	if summary.AccountCount != 1 || summary.RestoreAdmin {
		t.Fatalf("summary = %+v", summary)
	}
	st := env.applyAndReopen(t, StateRestoreSuccess)
	if _, err := os.Stat(cache.SnapshotDiscardMarkerPath(env.dataDir)); err != nil {
		t.Fatalf("完整恢复成功必须先留下缓存快照清理标记：%v", err)
	}
	accounts, err := st.Accounts.List(env.ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(accounts) != 1 || accounts[0].Name != "backup-account" {
		t.Fatalf("accounts = %+v", accounts)
	}
	configs, _ := st.Configs.All(env.ctx)
	if configs["admin_username"] != "current-admin" || configs["admin_password"] != "current-hash" {
		t.Fatalf("current admin was overwritten: %+v", configs)
	}
	secret, err := os.ReadFile(filepath.Join(env.dataDir, "secret.key"))
	if err != nil {
		t.Fatal(err)
	}
	if string(secret) != "backup-test-secret-key-32-bytes!!" {
		t.Fatalf("secret = %q", secret)
	}
}

func TestRestoreRejectsWrongPasswordAndCancelPending(t *testing.T) {
	env := newTestEnv(t)
	defer env.close(t)
	record, err := env.service.Create(env.ctx, CreateRequest{Password: testPassword})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := env.service.PrepareRestore(env.ctx, record.ID, RestoreRequest{Password: "wrong-password"}); err == nil || !strings.Contains(err.Error(), "密码错误") {
		t.Fatalf("wrong password error = %v", err)
	}
	if _, err := env.service.PrepareRestore(env.ctx, record.ID, RestoreRequest{Password: testPassword}); err != nil {
		t.Fatal(err)
	}
	if err := env.service.CancelPending(); err != nil {
		t.Fatal(err)
	}
	if status := env.service.Status(); status.State != StateIdle {
		t.Fatalf("status after cancel = %+v", status)
	}
}

func TestBackupTamperIsDetected(t *testing.T) {
	env := newTestEnv(t)
	defer env.close(t)
	record, err := env.service.Create(env.ctx, CreateRequest{Password: testPassword})
	if err != nil {
		t.Fatal(err)
	}
	path := env.service.backupPath(record.ID)
	file, err := os.OpenFile(path, os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	info, _ := file.Stat()
	if _, err := file.Seek(info.Size()-1, 0); err != nil {
		t.Fatal(err)
	}
	var last [1]byte
	if _, err := file.Read(last[:]); err != nil {
		t.Fatal(err)
	}
	last[0] ^= 0xff
	if _, err := file.Seek(info.Size()-1, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := file.Write(last[:]); err != nil {
		t.Fatal(err)
	}
	_ = file.Close()
	if _, err := env.service.PrepareRestore(env.ctx, record.ID, RestoreRequest{Password: testPassword}); err == nil || !strings.Contains(err.Error(), "校验失败") {
		t.Fatalf("tamper error = %v", err)
	}
}

func seedAdminTwoFactor(t *testing.T, env *testEnv) {
	t.Helper()
	for i, value := range []string{"true", "encrypted-totp-secret", `["recovery-hash"]`} {
		if err := env.store.Configs.Set(env.ctx, adminTwoFactorKeys[i], value); err != nil {
			t.Fatal(err)
		}
	}
}

func assertNoAdminTwoFactor(t *testing.T, all map[string]string) {
	t.Helper()
	for _, key := range adminTwoFactorKeys {
		if _, ok := all[key]; ok {
			t.Fatalf("不应保留 2FA 配置 %s", key)
		}
	}
}

func TestSettingsBackupDropsTwoFactorAndRestoreClearsIt(t *testing.T) {
	env := newTestEnv(t)
	defer env.close(t)
	seedAdminTwoFactor(t, env)
	record, err := env.service.Create(env.ctx, CreateRequest{Note: "settings", Password: testPassword})
	if err != nil {
		t.Fatal(err)
	}
	extractDir := t.TempDir()
	if _, _, err := env.service.inspectBackup(env.ctx, env.service.backupPath(record.ID), testPassword, extractDir); err != nil {
		t.Fatal(err)
	}
	payload, err := readSettingsPayload(filepath.Join(extractDir, "settings", "configs.json"))
	if err != nil {
		t.Fatal(err)
	}
	assertNoAdminTwoFactor(t, payload.Configs)
	if _, err := env.service.PrepareRestore(env.ctx, record.ID, RestoreRequest{Password: testPassword}); err != nil {
		t.Fatal(err)
	}
	st := env.applyAndReopen(t, StateRestoreSuccess)
	all, err := st.Configs.All(env.ctx)
	if err != nil {
		t.Fatal(err)
	}
	assertNoAdminTwoFactor(t, all)
}

func TestFullBackupDropsTwoFactorAndRestoreClearsIt(t *testing.T) {
	env := newTestEnv(t)
	defer env.close(t)
	seedAdminTwoFactor(t, env)
	createAccount(t, env, "backup-account")
	record, err := env.service.Create(env.ctx, CreateRequest{Note: "full", Password: testPassword, IncludeAccounts: true})
	if err != nil {
		t.Fatal(err)
	}
	extractDir := t.TempDir()
	if _, _, err := env.service.inspectBackup(env.ctx, env.service.backupPath(record.ID), testPassword, extractDir); err != nil {
		t.Fatal(err)
	}
	backupDB, err := store.Open(env.ctx, store.Options{Path: filepath.Join(extractDir, "database", "litepan.db")})
	if err != nil {
		t.Fatal(err)
	}
	all, err := store.New(backupDB).Configs.All(env.ctx)
	if closeErr := backupDB.Close(); closeErr != nil {
		t.Fatal(closeErr)
	}
	if err != nil {
		t.Fatal(err)
	}
	assertNoAdminTwoFactor(t, all)
	if _, err := env.service.PrepareRestore(env.ctx, record.ID, RestoreRequest{Password: testPassword}); err != nil {
		t.Fatal(err)
	}
	st := env.applyAndReopen(t, StateRestoreSuccess)
	all, err = st.Configs.All(env.ctx)
	if err != nil {
		t.Fatal(err)
	}
	assertNoAdminTwoFactor(t, all)
}

func TestPrepareFullRestoreDropsOldTwoFactor(t *testing.T) {
	env := newTestEnv(t)
	defer env.close(t)
	stageDir := t.TempDir()
	dbPath := filepath.Join(stageDir, "database", "litepan.db")
	if err := os.MkdirAll(filepath.Dir(dbPath), 0o700); err != nil {
		t.Fatal(err)
	}
	db, err := store.Open(env.ctx, store.Options{Path: dbPath})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Migrate(env.ctx); err != nil {
		_ = db.Close()
		t.Fatal(err)
	}
	for i, value := range []string{"true", "old-encrypted-totp", `["old-recovery-hash"]`} {
		if err := store.New(db).Configs.Set(env.ctx, adminTwoFactorKeys[i], value); err != nil {
			_ = db.Close()
			t.Fatal(err)
		}
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	if err := env.service.prepareFullDatabase(env.ctx, stageDir, false); err != nil {
		t.Fatal(err)
	}
	check, err := store.Open(env.ctx, store.Options{Path: dbPath})
	if err != nil {
		t.Fatal(err)
	}
	defer check.Close()
	all, err := store.New(check).Configs.All(env.ctx)
	if err != nil {
		t.Fatal(err)
	}
	assertNoAdminTwoFactor(t, all)
}

func TestFilterSettingsConfigsDropsTwoFactorAndStrmKeys(t *testing.T) {
	got := filterSettingsConfigs(map[string]string{
		"strm_token":                "backup-token",
		"strm_retired_token_hashes": `["backup-hash"]`,
		"cache_ttl":                 "15",
		adminTwoFactorKeys[0]:       "true",
		adminTwoFactorKeys[1]:       "old-secret",
		adminTwoFactorKeys[2]:       "[]",
	})
	assertNoAdminTwoFactor(t, got)
	for _, key := range []string{"strm_token", "strm_retired_token_hashes"} {
		if _, ok := got[key]; ok {
			t.Errorf("仅设置备份和恢复不应包含 %s", key)
		}
	}
	if got["cache_ttl"] != "15" {
		t.Fatalf("普通设置不应被过滤：%#v", got)
	}
}

func TestInvalidStagingDoesNotReplaceDatabaseOrBlockStartup(t *testing.T) {
	const id = "11111111-1111-4111-8111-111111111111"
	for _, kind := range []string{"bad-json", "missing", "corrupt"} {
		t.Run(kind, func(t *testing.T) {
			dir := t.TempDir()
			opts := ApplyOptions{DataDir: dir, DBPath: filepath.Join(dir, "current.db")}
			path := filepath.Join(dir, "restore", "restore.pending")
			stage := filepath.Join(dir, "restore", "staging", id, "database")
			if err := os.MkdirAll(stage, 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(opts.DBPath, []byte("original"), 0600); err != nil {
				t.Fatal(err)
			}
			plan := pendingPlan{ID: id, SourceID: id, StageDir: id, Scope: ScopeFull, Version: 1}
			if err := writeJSONAtomic(path, plan); err != nil {
				t.Fatal(err)
			}
			if kind == "bad-json" {
				if err := os.WriteFile(path, []byte("{"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			if kind == "corrupt" {
				if err := os.WriteFile(filepath.Join(stage, "litepan.db"), []byte(strings.Repeat("bad", 1024)), 0600); err != nil {
					t.Fatal(err)
				}
			}
			for _, want := range []string{StateRestoreRejected, StateIdle} {
				if st, err := ApplyPending(t.Context(), opts); err != nil || st.State != want {
					t.Fatalf("%+v %v", st, err)
				}
			}
			if b, err := os.ReadFile(opts.DBPath); err != nil || string(b) != "original" {
				t.Fatal("原数据库发生变化")
			}
			if _, err := os.Stat(path + ".invalid"); err != nil {
				t.Fatal(err)
			}
		})
	}
}
