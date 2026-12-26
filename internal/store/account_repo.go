package store

import (
	"context"
	"database/sql"
	"strings"

	"litepan/internal/domain"
)

type accountRepo struct{ db *DB }

func (r *accountRepo) Create(ctx context.Context, a *domain.Account) (int64, error) {
	res, err := r.db.write.ExecContext(ctx,
		`INSERT INTO cloud_accounts(name, driver_type, config, is_active, is_default, sort_order)
		 VALUES (?,?,?,?,?,?)`,
		a.Name, a.DriverType, a.Config, boolToInt(a.IsActive), boolToInt(a.IsDefault), a.SortOrder)
	if err != nil {
		return 0, wrapDB(err)
	}
	id, err := res.LastInsertId()
	if err != nil {
		return 0, wrapDB(err)
	}
	return id, nil
}

func (r *accountRepo) Update(ctx context.Context, a *domain.Account) error {
	_, err := r.db.write.ExecContext(ctx,
		`UPDATE cloud_accounts
		 SET name=?, driver_type=?, config=?, is_active=?, is_default=?, sort_order=?, updated_at=CURRENT_TIMESTAMP
		 WHERE id=?`,
		a.Name, a.DriverType, a.Config, boolToInt(a.IsActive), boolToInt(a.IsDefault), a.SortOrder, a.ID)
	return wrapDB(err)
}

// CreateWithAuth 在一个事务里创建账号及认证状态；认证写入失败时账号也不落库。
func (r *accountRepo) CreateWithAuth(ctx context.Context, a *domain.Account, st *domain.AuthState, singleton bool) (int64, error) {
	tx, err := r.db.write.BeginTx(ctx, nil)
	if err != nil {
		return 0, wrapDB(err)
	}
	defer func() { _ = tx.Rollback() }()
	res, err := tx.ExecContext(ctx,
		`INSERT INTO cloud_accounts(name, driver_type, config, is_active, is_default, sort_order)
		 SELECT ?,?,?,?,?,? WHERE NOT ? OR NOT EXISTS (SELECT 1 FROM cloud_accounts WHERE driver_type=?)`,
		a.Name, a.DriverType, a.Config, boolToInt(a.IsActive), boolToInt(a.IsDefault), a.SortOrder, singleton, a.DriverType)
	if err != nil {
		return 0, wrapDB(err)
	}
	if n, err := res.RowsAffected(); err != nil {
		return 0, wrapDB(err)
	} else if n == 0 {
		return 0, domain.Errorf(domain.CodeValidation, "此类型账号只能添加一个")
	}
	id, err := res.LastInsertId()
	if err != nil {
		return 0, wrapDB(err)
	}
	if st != nil {
		st.AccountID = id
		if err := upsertAuthState(ctx, tx, st); err != nil {
			return 0, err
		}
	}
	return id, wrapDB(tx.Commit())
}

// UpdateWithAuth 在一个事务里更新账号及认证状态；任一步失败都整体回滚。
func (r *accountRepo) UpdateWithAuth(ctx context.Context, a *domain.Account, st *domain.AuthState) error {
	tx, err := r.db.write.BeginTx(ctx, nil)
	if err != nil {
		return wrapDB(err)
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(ctx,
		`UPDATE cloud_accounts
		 SET name=?, driver_type=?, config=?, is_active=?, is_default=?, sort_order=?, updated_at=CURRENT_TIMESTAMP
		 WHERE id=?`,
		a.Name, a.DriverType, a.Config, boolToInt(a.IsActive), boolToInt(a.IsDefault), a.SortOrder, a.ID); err != nil {
		return wrapDB(err)
	}
	if st != nil {
		st.AccountID = a.ID
		if err := upsertAuthState(ctx, tx, st); err != nil {
			return err
		}
	}
	return wrapDB(tx.Commit())
}

func (r *accountRepo) Delete(ctx context.Context, id int64) error {
	_, err := r.db.write.ExecContext(ctx, `DELETE FROM cloud_accounts WHERE id=?`, id)
	return wrapDB(err)
}

// DeleteWithDependents 在一个事务里删除账号和全部库内关联数据。
// 有外键的表交给 ON DELETE CASCADE；其余表必须显式删除，其中跨盘源任务的
// 上传阶段仍属于目标账号，只在下载阶段才跟随源账号删除。
func (r *accountRepo) DeleteWithDependents(ctx context.Context, id int64) error {
	tx, err := r.db.write.BeginTx(ctx, nil)
	if err != nil {
		return wrapDB(err)
	}
	defer func() { _ = tx.Rollback() }()
	queries := []struct {
		query string
		args  []any
	}{
		{`DELETE FROM upload_tasks
		  WHERE account_id=? OR (source_type='cross_transfer' AND phase='downloading' AND source_account_id=?)`, []any{id, id}},
		{`DELETE FROM offline_download_tasks WHERE account_id=?`, []any{id}},
		{`DELETE FROM quarktv_bindings WHERE account_id=?`, []any{id}},
		{`DELETE FROM strm_remote_dir_cache WHERE account_id=?`, []any{id}},
	}
	for _, item := range queries {
		if _, err := tx.ExecContext(ctx, item.query, item.args...); err != nil {
			return wrapDB(err)
		}
	}
	result, err := tx.ExecContext(ctx, `DELETE FROM cloud_accounts WHERE id=?`, id)
	if err != nil {
		return wrapDB(err)
	}
	if n, err := result.RowsAffected(); err != nil {
		return wrapDB(err)
	} else if n == 0 {
		return domain.Errf(domain.CodeNotFound)
	}
	return wrapDB(tx.Commit())
}

// SetDefault 将指定账号设为默认，并清除其它账号的默认标记。
func (r *accountRepo) SetDefault(ctx context.Context, id int64) error {
	tx, err := r.db.write.BeginTx(ctx, nil)
	if err != nil {
		return wrapDB(err)
	}
	defer func() { _ = tx.Rollback() }()

	if _, err := tx.ExecContext(ctx, `UPDATE cloud_accounts SET is_default=0`); err != nil {
		return wrapDB(err)
	}
	res, err := tx.ExecContext(ctx,
		`UPDATE cloud_accounts SET is_default=1, updated_at=CURRENT_TIMESTAMP WHERE id=?`, id)
	if err != nil {
		return wrapDB(err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return wrapDB(err)
	}
	if n == 0 {
		return domain.Errf(domain.CodeNotFound)
	}
	return wrapDB(tx.Commit())
}

func (r *accountRepo) Get(ctx context.Context, id int64) (*domain.Account, error) {
	row := r.db.read.QueryRowContext(ctx, selectAccountCols+` WHERE id=?`, id)
	return scanAccount(row)
}

func (r *accountRepo) NameTaken(ctx context.Context, name string, excludeID int64) (bool, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return false, nil
	}
	var one int
	var err error
	if excludeID > 0 {
		err = r.db.read.QueryRowContext(ctx,
			`SELECT 1 FROM cloud_accounts WHERE LOWER(name)=LOWER(?) AND id<>? LIMIT 1`,
			name, excludeID).Scan(&one)
	} else {
		err = r.db.read.QueryRowContext(ctx,
			`SELECT 1 FROM cloud_accounts WHERE LOWER(name)=LOWER(?) LIMIT 1`,
			name).Scan(&one)
	}
	if err == sql.ErrNoRows {
		return false, nil
	}
	if err != nil {
		return false, wrapDB(err)
	}
	return true, nil
}

func (r *accountRepo) List(ctx context.Context) ([]*domain.Account, error) {
	rows, err := r.db.read.QueryContext(ctx, selectAccountCols+` ORDER BY is_default DESC, sort_order, id`)
	if err != nil {
		return nil, wrapDB(err)
	}
	defer rows.Close()
	var out []*domain.Account
	for rows.Next() {
		a, err := scanAccount(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, wrapDB(rows.Err())
}

const selectAccountCols = `SELECT id,name,driver_type,config,is_active,is_default,sort_order,created_at,updated_at FROM cloud_accounts`

type rowScanner interface {
	Scan(dest ...any) error
}

func scanAccount(s rowScanner) (*domain.Account, error) {
	var (
		a              domain.Account
		active, def    int
		created, upded sql.NullString
	)
	err := s.Scan(&a.ID, &a.Name, &a.DriverType, &a.Config, &active, &def, &a.SortOrder, &created, &upded)
	if err != nil {
		return nil, wrapDB(err)
	}
	a.IsActive = active != 0
	a.IsDefault = def != 0
	a.CreatedAt = parseTS(created)
	a.UpdatedAt = parseTS(upded)
	return &a, nil
}
