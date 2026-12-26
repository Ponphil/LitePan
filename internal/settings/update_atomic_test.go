package settings

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"

	"litepan/internal/store"
)

func TestUpdateIsAtomicWhenBulkWriteFails(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "settings.db")
	db, err := store.Open(ctx, store.Options{Path: path})
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := db.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	repo := store.New(db).Configs
	svc, err := New(ctx, repo)
	if err != nil {
		t.Fatal(err)
	}
	if err := svc.Update(ctx, map[string]string{KeyLogLevel: "warn", KeyEmbyEnabled: "true"}); err != nil {
		t.Fatal(err)
	}
	raw, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Close()
	if _, err := raw.ExecContext(ctx, `CREATE TRIGGER fail_log_level BEFORE UPDATE ON configs
		WHEN NEW.key = 'log_level' BEGIN SELECT RAISE(ABORT, '模拟设置写入失败'); END;`); err != nil {
		t.Fatal(err)
	}
	if err := svc.Update(ctx, map[string]string{KeyLogLevel: "debug", KeyEmbyEnabled: "false"}); err == nil {
		t.Fatal("设置写入失败时必须返回错误")
	}
	all, err := repo.All(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if all[KeyLogLevel] != "warn" || all[KeyEmbyEnabled] != "true" {
		t.Fatalf("部分配置已落库：%#v", all)
	}
	if svc.String(KeyLogLevel) != "warn" || !svc.Bool(KeyEmbyEnabled) {
		t.Fatal("写入失败后内存配置不应改变")
	}
	reloaded, err := New(ctx, repo)
	if err != nil {
		t.Fatal(err)
	}
	if reloaded.String(KeyLogLevel) != "warn" || !reloaded.Bool(KeyEmbyEnabled) {
		t.Fatal("重启后不应出现部分更新")
	}
}

func TestRotateStrmTokenRollsBackAlongWithRetiredDigest(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "settings.db")
	db, err := store.Open(ctx, store.Options{Path: path})
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := db.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	repo := store.New(db).Configs
	svc, err := New(ctx, repo)
	if err != nil {
		t.Fatal(err)
	}
	if err := svc.Update(ctx, map[string]string{KeyStrmToken: "old-token"}); err != nil {
		t.Fatal(err)
	}
	raw, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Close()
	if _, err := raw.ExecContext(ctx, `CREATE TRIGGER fail_strm_token BEFORE UPDATE ON configs
		WHEN NEW.key = 'strm_token' BEGIN SELECT RAISE(ABORT, '模拟令牌写入失败'); END;`); err != nil {
		t.Fatal(err)
	}
	if err := svc.Update(ctx, map[string]string{KeyStrmToken: "new-token"}); err == nil {
		t.Fatal("令牌写入失败时必须返回错误")
	}
	all, err := repo.All(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if all[KeyStrmToken] != "old-token" {
		t.Fatalf("令牌部分更新：%q", all[KeyStrmToken])
	}
	if _, ok := all[strmRetiredTokenHashes]; ok || svc.IsRetiredStrmToken("old-token") {
		t.Fatal("令牌写入失败后旧令牌摘要也应是事务性的，不能单独落库")
	}
	if svc.String(KeyStrmToken) != "old-token" {
		t.Fatal("写入失败后内存中的令牌不应改变")
	}
}

func TestReloadPicksUpExternalWrite(t *testing.T) {
	ctx := context.Background()
	db, err := store.Open(ctx, store.Options{Memory: true})
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := db.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	repo := store.New(db).Configs
	svc, err := New(ctx, repo)
	if err != nil {
		t.Fatal(err)
	}
	if err := repo.Set(ctx, KeyLogLevel, "debug"); err != nil {
		t.Fatal(err)
	}
	if err := svc.Reload(ctx); err != nil {
		t.Fatal(err)
	}
	if got := svc.String(KeyLogLevel); got != "debug" {
		t.Fatalf("Reload 后应读到外部写入的设置，得到 %q", got)
	}
}
