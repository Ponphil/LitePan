package store

import (
	"context"
	"database/sql"
	"time"

	"litepan/internal/domain"
)

const (
	strmRunRetention = 10
	strmRunPageSize  = 50
)

type strmRunRepo struct{ db *DB }

func (r *strmRunRepo) Begin(ctx context.Context, taskID int64, run domain.StrmRun) (int64, error) {
	result, err := r.db.write.ExecContext(ctx, `
		INSERT INTO strm_runs (task_id, source, mode, scan_mode, started_at) VALUES (?, ?, ?, ?, ?)`,
		taskID, run.Source, run.Mode, run.ScanMode, run.StartedAt)
	if err != nil {
		return 0, err
	}
	return result.LastInsertId()
}

func (r *strmRunRepo) Append(ctx context.Context, runID int64, entries []domain.StrmRunEntry) error {
	tx, err := r.db.write.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	stmt, err := tx.PrepareContext(ctx, `
		INSERT INTO strm_run_entries (run_id, action, kind, path, previous_path, reason)
		VALUES (?, ?, ?, ?, ?, ?)`)
	if err != nil {
		return err
	}
	defer stmt.Close()
	for _, entry := range entries {
		if _, err := stmt.ExecContext(ctx, runID, entry.Action, entry.Kind, entry.Path, entry.PreviousPath, entry.Reason); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (r *strmRunRepo) Finish(ctx context.Context, taskID int64, run domain.StrmRun) error {
	tx, err := r.db.write.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err = tx.ExecContext(ctx, `
		UPDATE strm_runs SET status=?, finished_at=?, reason=?, scanned=? WHERE id=? AND task_id=?`,
		run.Status, run.FinishedAt, run.Reason, run.Scanned, run.ID, taskID); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `
		DELETE FROM strm_runs WHERE id=? AND task_id=? AND status='ok' AND reason=''
		    AND NOT EXISTS (SELECT 1 FROM strm_run_entries WHERE run_id=?)`, run.ID, taskID, run.ID); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `
		DELETE FROM strm_runs WHERE id IN (
		    SELECT id FROM strm_runs WHERE task_id=? AND status<>'running' ORDER BY id DESC LIMIT -1 OFFSET ?
		)`, taskID, strmRunRetention); err != nil {
		return err
	}
	return tx.Commit()
}

func (r *strmRunRepo) Recover(ctx context.Context) error {
	tx, err := r.db.write.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	res, err := tx.ExecContext(ctx, `
		UPDATE strm_runs SET status='interrupted', finished_at=?, reason='服务重启，账单可能不完整'
		WHERE status='running'`, time.Now().UTC().Format(time.RFC3339))
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err != nil {
		return err
	} else if n > 0 {
		if _, err := tx.ExecContext(ctx, `
			DELETE FROM strm_runs WHERE id IN (
			    SELECT id FROM (
			        SELECT id, row_number() OVER (PARTITION BY task_id ORDER BY id DESC) AS rank FROM strm_runs
			    ) WHERE rank > ?
			)`, strmRunRetention); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (r *strmRunRepo) List(ctx context.Context, taskID int64) ([]domain.StrmRun, error) {
	rows, err := r.db.read.QueryContext(ctx, `
		SELECT id, source, mode, scan_mode, status, started_at, finished_at, reason, scanned
		FROM strm_runs WHERE task_id=? ORDER BY id DESC LIMIT ?`, taskID, strmRunRetention+1)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := make([]domain.StrmRun, 0)
	for rows.Next() {
		var run domain.StrmRun
		if err := rows.Scan(&run.ID, &run.Source, &run.Mode, &run.ScanMode, &run.Status, &run.StartedAt,
			&run.FinishedAt, &run.Reason, &run.Scanned); err != nil {
			return nil, err
		}
		result = append(result, run)
	}
	return result, rows.Err()
}

func (r *strmRunRepo) Entries(ctx context.Context, taskID, runID int64, action domain.StrmRunAction, after int64) (domain.StrmRunPage, error) {
	page := domain.StrmRunPage{Counts: make(map[domain.StrmRunAction]int64), Items: make([]domain.StrmRunEntry, 0)}
	tx, err := r.db.read.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return page, err
	}
	defer func() { _ = tx.Rollback() }()
	var exists int
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM strm_runs WHERE id=? AND task_id=?)`, runID, taskID).Scan(&exists); err != nil {
		return page, err
	}
	if exists == 0 {
		return page, domain.Errorf(domain.CodeNotFound, "STRM 同步账单不存在")
	}
	if err := readStrmRunCounts(ctx, tx, runID, page.Counts); err != nil {
		return page, err
	}
	query := `SELECT id, action, kind, path, previous_path, reason FROM strm_run_entries WHERE run_id=? AND id>?`
	args := []any{runID, after}
	if action != "" {
		query += " AND action=?"
		args = append(args, action)
	}
	rows, err := tx.QueryContext(ctx, query+" ORDER BY id LIMIT ?", append(args, strmRunPageSize+1)...)
	if err != nil {
		return page, err
	}
	defer rows.Close()
	for rows.Next() {
		var entry domain.StrmRunEntry
		if err := rows.Scan(&entry.ID, &entry.Action, &entry.Kind, &entry.Path, &entry.PreviousPath, &entry.Reason); err != nil {
			return page, err
		}
		if len(page.Items) == strmRunPageSize {
			page.NextAfter = page.Items[len(page.Items)-1].ID
			break
		}
		page.Items = append(page.Items, entry)
	}
	return page, rows.Err()
}

func readStrmRunCounts(ctx context.Context, tx *sql.Tx, runID int64, counts map[domain.StrmRunAction]int64) error {
	rows, err := tx.QueryContext(ctx, `SELECT action, COUNT(*) FROM strm_run_entries WHERE run_id=? GROUP BY action`, runID)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var action domain.StrmRunAction
		var count int64
		if err := rows.Scan(&action, &count); err != nil {
			return err
		}
		counts[action] = count
	}
	return rows.Err()
}
