package account

import (
	"context"
	"database/sql"
	"path/filepath"
	"sync/atomic"
	"testing"

	"litepan/internal/domain"
	"litepan/internal/driver"
	"litepan/internal/store"
)

func openAccountTransactionTestDB(t *testing.T) (*store.DB, *store.Store, string) {
	t.Helper()
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "account.db")
	db, err := store.Open(ctx, store.Options{Path: path})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if err := db.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	return db, store.New(db), path
}

func TestCreateAccountRollsBackWhenAuthWriteFails(t *testing.T) {
	var pings atomic.Int32
	driver.Register(func() driver.Driver { return &recoveryTestDriver{pings: &pings} })
	ctx := context.Background()
	_, repos, path := openAccountTransactionTestDB(t)
	raw, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Close()
	if _, err := raw.ExecContext(ctx, `CREATE TRIGGER fail_account_auth BEFORE INSERT ON account_auth_states
		BEGIN SELECT RAISE(ABORT, '模拟认证状态写入失败'); END;`); err != nil {
		t.Fatal(err)
	}
	svc := NewService(Options{Accounts: repos.Accounts, AuthStates: repos.AuthStates})
	if _, err := svc.Create(ctx, Input{
		Name: "事务账号", DriverType: "account_recovery_test",
		Config: `{"access_token":"new-token"}`, IsActive: true,
	}); err == nil {
		t.Fatal("认证状态写入失败时创建账号必须失败")
	}
	accounts, err := repos.Accounts.List(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(accounts) != 0 {
		t.Fatalf("认证状态写入失败后账号仍落库：%#v", accounts)
	}
	var count int
	if err := raw.QueryRowContext(ctx, `SELECT COUNT(*) FROM account_auth_states`).Scan(&count); err != nil || count != 0 {
		t.Fatalf("认证状态不应残留：count=%d err=%v", count, err)
	}
}

func TestUpdateAccountRollsBackWhenAuthWriteFails(t *testing.T) {
	var pings atomic.Int32
	driver.Register(func() driver.Driver { return &recoveryTestDriver{pings: &pings} })
	ctx := context.Background()
	_, repos, path := openAccountTransactionTestDB(t)
	id, err := repos.Accounts.Create(ctx, &domain.Account{
		Name: "旧名字", DriverType: "account_recovery_test", Config: "{}", IsActive: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := repos.AuthStates.Upsert(ctx, &domain.AuthState{
		AccountID: id, Status: domain.AuthActive, AccessToken: "old-token",
	}); err != nil {
		t.Fatal(err)
	}
	raw, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Close()
	if _, err := raw.ExecContext(ctx, `CREATE TRIGGER fail_account_auth_update BEFORE UPDATE ON account_auth_states
		BEGIN SELECT RAISE(ABORT, '模拟认证状态写入失败'); END;`); err != nil {
		t.Fatal(err)
	}
	svc := NewService(Options{Accounts: repos.Accounts, AuthStates: repos.AuthStates})
	if _, err := svc.Update(ctx, id, Input{
		Name: "新名字", DriverType: "account_recovery_test",
		Config: `{"access_token":"new-token"}`, IsActive: true,
	}); err == nil {
		t.Fatal("认证状态写入失败时更新账号必须失败")
	}
	got, err := repos.Accounts.Get(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if got.Name != "旧名字" {
		t.Fatalf("账号更新没有随凭据写入一起回滚：%q", got.Name)
	}
	state, err := repos.AuthStates.Get(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if state.AccessToken != "old-token" {
		t.Fatalf("认证状态不应留下新凭据：%q", state.AccessToken)
	}
}
