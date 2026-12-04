package store

import (
	"context"
	"database/sql"
	"fmt"
	"strconv"
	"strings"
)

const readNotificationsKeyPrefix = "read_notifications:"
const strmRunHistoryKeyPrefix = "strm_run_history:"
const finishedStrmRun = "status <> 'running' AND finished_at <> ''"

// DatabaseGarbage 是可由垃圾清理工具安全识别的数据库残留。
type DatabaseGarbage struct {
	Key    string
	Name   string
	Detail string
	Count  int64
	Kind   string
}

type orphanRule struct {
	key, name, table, where string
}

var orphanRules = []orphanRule{
	{"auth_states", "无主认证状态", "account_auth_states", `account_id NOT IN (SELECT id FROM cloud_accounts)`},
	{"strm_tasks", "无主 STRM 任务", "strm_tasks", `account_id NOT IN (SELECT id FROM cloud_accounts)`},
	{"strm_branches", "无主 STRM 分支", "strm_branches", `task_id NOT IN (SELECT id FROM strm_tasks) OR account_id NOT IN (SELECT id FROM cloud_accounts)`},
	{"strm_dir_cache", "无主 STRM 路径映射", "strm_remote_dir_cache", `account_id NOT IN (SELECT id FROM cloud_accounts)`},
	{"upload_tasks", "无主上传任务", "upload_tasks", `account_id NOT IN (SELECT id FROM cloud_accounts)`},
	{"offline_tasks", "无主离线下载任务", "offline_download_tasks", `account_id NOT IN (SELECT id FROM cloud_accounts)`},
	{"organize_tasks", "无主目录整理任务", "media_organize_tasks", `account_id NOT IN (SELECT id FROM cloud_accounts)`},
	{"retention_tasks", "无主缓存任务", "cache_retention_tasks", `account_id NOT IN (SELECT id FROM cloud_accounts)`},
	{"fuse_mounts", "无主 FUSE 挂载", "fuse_mounts", `account_id NOT IN (SELECT id FROM cloud_accounts)`},
	{"quarktv_bindings", "无主夸克 TV 绑定", "quarktv_bindings", `account_id NOT IN (SELECT id FROM cloud_accounts)`},
	{"notifications", "无主账号通知", "notifications", `account_id > 0 AND account_id NOT IN (SELECT id FROM cloud_accounts)`},
	{"automation_runs", "无主联动运行记录", "automation_runs", `rule_id NOT IN (SELECT id FROM automation_rules)`},
}

// 只清理已经明确从 LitePan 数据模型中移除的表，绝不删除其他未知表。
var deprecatedTables = []string{
	"strm_sync_branches",
	"strm_sync_tasks",
	"strm_aggregates",
	"cache_retention_configs",
	"emby_proxy_configs",
}

func (db *DB) ScanGarbage(ctx context.Context) ([]DatabaseGarbage, error) {
	items := make([]DatabaseGarbage, 0)
	for _, rule := range orphanRules {
		exists, err := tableExists(ctx, db, rule.table)
		if err != nil {
			return nil, err
		}
		if !exists {
			continue
		}
		var count int64
		query := fmt.Sprintf("SELECT COUNT(1) FROM %s WHERE %s", rule.table, rule.where)
		if err := db.read.QueryRowContext(ctx, query).Scan(&count); err != nil {
			return nil, fmt.Errorf("scan database garbage %s: %w", rule.key, err)
		}
		if count > 0 {
			items = append(items, DatabaseGarbage{
				Key: "orphan:" + rule.key, Name: rule.name, Detail: rule.table, Count: count, Kind: "orphan",
			})
		}
	}

	var readNotificationCount, readNotificationMaxID int64
	if err := db.read.QueryRowContext(ctx,
		`SELECT COUNT(1), COALESCE(MAX(id), 0) FROM notifications WHERE is_read=1 AND ref_id=0`,
	).Scan(&readNotificationCount, &readNotificationMaxID); err != nil {
		return nil, fmt.Errorf("scan read notifications: %w", err)
	}
	if readNotificationCount > 0 {
		items = append(items, DatabaseGarbage{
			Key:    readNotificationsKeyPrefix + strconv.FormatInt(readNotificationMaxID, 10),
			Name:   "历史已读通知",
			Detail: "notifications",
			Count:  readNotificationCount,
			Kind:   "notification",
		})
	}

	var runCount int64
	var runIDs string
	if err := db.read.QueryRowContext(ctx,
		`SELECT COUNT(*), json_group_array(id ORDER BY id) FROM strm_runs WHERE `+finishedStrmRun,
	).Scan(&runCount, &runIDs); err != nil {
		return nil, fmt.Errorf("scan STRM run history: %w", err)
	}
	if runCount > 0 {
		items = append(items, DatabaseGarbage{
			Key:   strmRunHistoryKeyPrefix + runIDs,
			Name:  "STRM 同步账单",
			Count: runCount,
			Kind:  "strm_run_history",
		})
	}

	var tables []string
	var rows int64
	for _, table := range deprecatedTables {
		exists, err := tableExists(ctx, db, table)
		if err != nil {
			return nil, err
		}
		if !exists {
			continue
		}
		tables = append(tables, table)
		var count int64
		if err := db.read.QueryRowContext(ctx, "SELECT COUNT(1) FROM "+table).Scan(&count); err != nil {
			return nil, fmt.Errorf("scan deprecated table %s: %w", table, err)
		}
		rows += count
	}
	if len(tables) > 0 {
		items = append(items, DatabaseGarbage{
			Key: "deprecated_tables", Name: "历史废弃数据表", Detail: strings.Join(tables, "、"), Count: rows, Kind: "deprecated",
		})
	}
	return items, nil
}

// CleanupGarbage 会再次按固定规则复核目标；key 不能携带任意表名或 SQL。
func (db *DB) CleanupGarbage(ctx context.Context, key string) (int64, error) {
	if key == "deprecated_tables" {
		return db.dropDeprecatedTables(ctx)
	}
	if strings.HasPrefix(key, readNotificationsKeyPrefix) {
		maxID, err := strconv.ParseInt(strings.TrimPrefix(key, readNotificationsKeyPrefix), 10, 64)
		if err != nil || maxID <= 0 {
			return 0, fmt.Errorf("invalid read notifications cleanup key %q", key)
		}
		res, err := db.write.ExecContext(ctx,
			`DELETE FROM notifications WHERE is_read=1 AND ref_id=0 AND id<=?`, maxID)
		if err != nil {
			return 0, fmt.Errorf("cleanup read notifications: %w", err)
		}
		return res.RowsAffected()
	}
	if ids, ok := strings.CutPrefix(key, strmRunHistoryKeyPrefix); ok {
		// 清单使用扫描时的已结束账单 ID，扫描后才结束的旧任务也不会被纳入。
		res, err := db.write.ExecContext(ctx,
			`DELETE FROM strm_runs WHERE `+finishedStrmRun+` AND id IN (SELECT value FROM json_each(?) WHERE type = 'integer')`, ids)
		if err != nil {
			return 0, fmt.Errorf("cleanup STRM run history: %w", err)
		}
		return res.RowsAffected()
	}
	name := strings.TrimPrefix(key, "orphan:")
	for _, rule := range orphanRules {
		if rule.key != name || name == key {
			continue
		}
		exists, err := tableExists(ctx, db, rule.table)
		if err != nil || !exists {
			return 0, err
		}
		res, err := db.write.ExecContext(ctx, fmt.Sprintf("DELETE FROM %s WHERE %s", rule.table, rule.where))
		if err != nil {
			return 0, fmt.Errorf("cleanup database garbage %s: %w", rule.key, err)
		}
		return res.RowsAffected()
	}
	return 0, fmt.Errorf("unknown database garbage key %q", key)
}

func (db *DB) dropDeprecatedTables(ctx context.Context) (int64, error) {
	tx, err := db.write.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback() }()
	var removed int64
	for _, table := range deprecatedTables {
		var count int64
		err := tx.QueryRowContext(ctx, `SELECT COUNT(1) FROM sqlite_master WHERE type='table' AND name=?`, table).Scan(&count)
		if err != nil && err != sql.ErrNoRows {
			return 0, err
		}
		if count == 0 {
			continue
		}
		if _, err := tx.ExecContext(ctx, "DROP TABLE "+table); err != nil {
			return 0, fmt.Errorf("drop deprecated table %s: %w", table, err)
		}
		removed++
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	return removed, nil
}
