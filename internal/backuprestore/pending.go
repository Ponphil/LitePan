package backuprestore

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"litepan/internal/aiorganize"
	"litepan/internal/cache"
	"litepan/internal/settings"
	"litepan/internal/store"
)

type ApplyOptions struct {
	DataDir string
	DBPath  string
	Log     *slog.Logger
}

type rollbackManifest struct {
	Version          int    `json:"version"`
	CreatedAt        string `json:"created_at"`
	DatabaseExisted  bool   `json:"database_existed"`
	SecretExisted    bool   `json:"secret_existed"`
	FavoritesExisted bool   `json:"favorites_existed"`
}

// ApplyPending 在主 Store 打开前应用已准备的恢复，失败时自动回滚。
func ApplyPending(ctx context.Context, opts ApplyOptions) (Status, error) {
	restoreDir := filepath.Join(opts.DataDir, "restore")
	pendingPath := filepath.Join(restoreDir, "restore.pending")
	resultPath := filepath.Join(restoreDir, "restore.result.json")
	log := opts.Log
	if log == nil {
		log = slog.Default()
	}
	// 仅隔离尚未动用现有数据且已确认无效的恢复，保留暂存目录供检查。
	reject := func(reason string) (Status, error) {
		result := restoreResult{State: StateRestoreRejected, Message: reason + "，已保留当前数据，请重新准备恢复", UpdatedAt: nowText()}
		if err := writeJSONAtomic(resultPath, result); err != nil {
			return Status{}, err
		}
		if err := os.Rename(pendingPath, pendingPath+".invalid"); err != nil {
			return Status{}, err
		}
		log.Error("备份恢复预检失败", "reason", reason)
		return statusFromResult(result), nil
	}
	var plan pendingPlan
	if err := readJSONFile(pendingPath, &plan); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return Status{State: StateIdle}, nil
		}
		if _, ok := errors.AsType[*os.PathError](err); ok {
			return Status{}, fmt.Errorf("read pending restore: %w", err)
		}
		return reject("恢复清单解析失败")
	}
	if !plan.valid() || (plan.Scope != ScopeSettings && plan.Scope != ScopeFull) {
		return reject("恢复清单无效")
	}
	stageDir := filepath.Join(restoreDir, "staging", plan.StageDir)
	if plan.Scope == ScopeFull {
		stagedDB := filepath.Join(stageDir, "database", "litepan.db")
		// SQLite 打开缺失的文件时会创建空库，必须先检查原文件。
		info, err := os.Stat(stagedDB)
		if err != nil && !os.IsNotExist(err) {
			return Status{}, err
		}
		if err != nil || !info.Mode().IsRegular() || info.Size() == 0 {
			return reject("待恢复数据库缺失或为空")
		}
		if err := prepareRestoreDatabase(ctx, stagedDB, nil, nil); err != nil {
			if store.IsCorruptDatabase(err) {
				return reject("待恢复数据库已损坏")
			}
			return Status{}, fmt.Errorf("validate staged restore: %w", err)
		}
	} else if plan.ReplaceSecret || plan.ReplaceFavs {
		return reject("设置恢复不能替换密钥或收藏夹")
	}
	if plan.ReplaceSecret {
		secret, err := os.ReadFile(filepath.Join(stageDir, "data", "secret.key"))
		if err != nil && !os.IsNotExist(err) {
			return Status{}, err
		}
		if len(secret) < 16 || len(secret) > 4096 {
			return reject("待恢复密钥缺失或无效")
		}
	}
	if plan.ReplaceFavs {
		if _, err := readFavoritesOrEmpty(filepath.Join(stageDir, "data", "litepan_favorites.json")); err != nil {
			if _, ok := errors.AsType[*os.PathError](err); ok {
				return Status{}, err
			}
			return reject("待恢复收藏夹数据无效")
		}
	}

	rollbackDir := filepath.Join(opts.DataDir, "backups", ".rollback", time.Now().UTC().Format("20060102-150405")+"-"+plan.ID)
	if err := os.MkdirAll(rollbackDir, 0o700); err != nil {
		return Status{}, fmt.Errorf("create rollback directory: %w", err)
	}
	rollback, err := createRollback(ctx, opts.DataDir, opts.DBPath, rollbackDir)
	if err != nil {
		return Status{}, fmt.Errorf("create restore rollback: %w", err)
	}
	if err := writeJSONAtomic(filepath.Join(rollbackDir, "manifest.json"), rollback); err != nil {
		return Status{}, fmt.Errorf("write rollback manifest: %w", err)
	}

	applyErr := applyStagedRestore(ctx, opts.DataDir, opts.DBPath, stageDir, plan)
	if applyErr != nil {
		log.Error("备份恢复失败，开始自动回滚", "backup_id", plan.SourceID, "err", applyErr)
		if rollbackErr := restoreRollback(ctx, opts.DataDir, opts.DBPath, rollbackDir, rollback); rollbackErr != nil {
			return Status{}, fmt.Errorf("restore failed: %v; rollback failed: %w", applyErr, rollbackErr)
		}
		result := restoreResult{
			State:        StateRestoreRollback,
			Message:      "备份恢复失败，已自动回滚到恢复前的数据",
			BackupID:     plan.SourceID,
			BackupNote:   plan.BackupNote,
			Scope:        plan.Scope,
			RestoreAdmin: plan.RestoreAdmin,
			UpdatedAt:    nowText(),
		}
		if err := finishPendingRestore(pendingPath, resultPath, stageDir, result); err != nil {
			return Status{}, err
		}
		log.Warn("备份恢复失败，已自动回滚", "backup_id", plan.SourceID)
		return statusFromResult(result), nil
	}

	result := restoreResult{
		State:        StateRestoreSuccess,
		Message:      "备份恢复成功",
		BackupID:     plan.SourceID,
		BackupNote:   plan.BackupNote,
		Scope:        plan.Scope,
		RestoreAdmin: plan.RestoreAdmin,
		UpdatedAt:    nowText(),
	}
	if plan.Scope == ScopeFull {
		if err := cache.MarkSnapshotDiscard(opts.DataDir); err != nil {
			return Status{}, fmt.Errorf("mark cache snapshot discard: %w", err)
		}
	}
	if err := finishPendingRestore(pendingPath, resultPath, stageDir, result); err != nil {
		return Status{}, err
	}
	pruneRollbackDirs(filepath.Dir(rollbackDir), 3, log)
	log.Info("备份恢复成功", "backup_id", plan.SourceID, "scope", plan.Scope)
	return statusFromResult(result), nil
}

func createRollback(ctx context.Context, dataDir, dbPath, rollbackDir string) (rollbackManifest, error) {
	manifest := rollbackManifest{Version: 1, CreatedAt: nowText()}
	if _, err := os.Stat(dbPath); err == nil {
		manifest.DatabaseExisted = true
		db, err := store.Open(ctx, store.Options{Path: dbPath})
		if err != nil {
			return rollbackManifest{}, err
		}
		snapshotErr := db.SnapshotTo(ctx, filepath.Join(rollbackDir, "litepan.db"))
		closeErr := db.Close()
		if snapshotErr != nil {
			return rollbackManifest{}, snapshotErr
		}
		if closeErr != nil {
			return rollbackManifest{}, closeErr
		}
	} else if !os.IsNotExist(err) {
		return rollbackManifest{}, err
	}
	secretPath := filepath.Join(dataDir, "secret.key")
	secretExisted, err := copyOptionalFile(secretPath, filepath.Join(rollbackDir, "secret.key"), 0o600)
	if err != nil {
		return rollbackManifest{}, err
	}
	manifest.SecretExisted = secretExisted
	favoritesPath := filepath.Join(filepath.Dir(dbPath), "litepan_favorites.json")
	favoritesExisted, err := copyOptionalFile(favoritesPath, filepath.Join(rollbackDir, "litepan_favorites.json"), 0o600)
	if err != nil {
		return rollbackManifest{}, err
	}
	manifest.FavoritesExisted = favoritesExisted
	return manifest, nil
}

func copyOptionalFile(source, destination string, mode os.FileMode) (bool, error) {
	if _, err := os.Stat(source); err != nil {
		if os.IsNotExist(err) {
			return false, nil
		}
		return false, err
	}
	if err := atomicReplaceFile(source, destination, mode); err != nil {
		return false, err
	}
	return true, nil
}

// 仅设置恢复晚于数据库迁移，旧包里的 AI 散键不会经过 0027。
func migrateLegacyAI(values map[string]string) error {
	key := strings.TrimSpace(values["ai_organize_api_key"])
	baseURL := strings.TrimSpace(values["ai_organize_base_url"])
	model := strings.TrimSpace(values["ai_organize_model"])
	delete(values, "ai_organize_api_key")
	delete(values, "ai_organize_base_url")
	delete(values, "ai_organize_model")

	var existing []json.RawMessage
	if key == "" || (json.Unmarshal([]byte(values[settings.KeyAIOrganizeInstances]), &existing) == nil && len(existing) > 0) {
		return nil
	}
	raw, err := json.Marshal([]aiorganize.Instance{{
		ID: randomHex(16), Name: "默认", Default: true, APIKey: key,
		BaseURL: cmp.Or(baseURL, "https://api.deepseek.com"),
		Model:   cmp.Or(model, "deepseek-chat"),
	}})
	if err != nil {
		return err
	}
	values[settings.KeyAIOrganizeInstances] = string(raw)
	return nil
}

// 仅设置恢复晚于数据库迁移，旧包里的代理散键不会经过 0028，这里补做同样迁移。
func migrateLegacyProxy(values map[string]string) {
	// 新备份可能同时含有为回滚保留的旧键，不能从中补回旧密码。
	if _, ok := values[settings.KeyGlobalProxyURL]; ok {
		return
	}
	for oldKey, newKey := range map[string]string{
		"mo_proxy_url":      settings.KeyGlobalProxyURL,
		"mo_proxy_username": settings.KeyGlobalProxyUsername,
		"mo_proxy_password": settings.KeyGlobalProxyPassword,
	} {
		if value, ok := values[oldKey]; ok {
			if _, exists := values[newKey]; !exists {
				values[newKey] = value
			}
		}
	}
	oldEnabled, ok := values["mo_proxy_enabled"]
	if !ok {
		return
	}
	normalized := "false"
	switch strings.ToLower(strings.TrimSpace(oldEnabled)) {
	case "true", "1", "yes", "on":
		normalized = "true"
	}
	if _, exists := values[settings.KeyGlobalProxyEnabled]; !exists {
		values[settings.KeyGlobalProxyEnabled] = normalized
	}
	if _, exists := values[settings.KeyMOUseGlobalProxy]; !exists {
		values[settings.KeyMOUseGlobalProxy] = normalized
	}
}

func applyStagedRestore(ctx context.Context, dataDir, dbPath, stageDir string, plan pendingPlan) error {
	if plan.Scope == ScopeSettings {
		// 旧计划也保留了 configs.json。始终忽略准备时的整库快照，保留等待重启期间的写入。
		payload, err := readSettingsPayload(filepath.Join(stageDir, "settings", "configs.json"))
		if err != nil {
			return err
		}
		values := filterSettingsConfigs(payload.Configs)
		if err := migrateLegacyAI(values); err != nil {
			return err
		}
		migrateLegacyProxy(values)
		if plan.RestoreAdmin {
			values["admin_session_generation"] = randomHex(16)
		} else {
			for _, key := range adminCredentialKeys {
				delete(values, key)
			}
		}
		// 仅设置备份不保存未修改的默认值，代理地址与凭据必须整组替换。
		remove := adminTwoFactorKeys
		proxyKeys := []string{
			settings.KeyGlobalProxyEnabled, settings.KeyGlobalProxyURL,
			settings.KeyGlobalProxyUsername, settings.KeyGlobalProxyPassword,
			settings.KeyGlobalProxyBypass, settings.KeyMOUseGlobalProxy,
		}
		for _, key := range proxyKeys {
			if _, ok := values[key]; ok {
				remove = append(proxyKeys, adminTwoFactorKeys...)
				break
			}
		}
		return prepareRestoreDatabase(ctx, dbPath, values, remove)
	}
	if err := atomicReplaceFile(filepath.Join(stageDir, "database", "litepan.db"), dbPath, 0o600); err != nil {
		return fmt.Errorf("replace database: %w", err)
	}
	removeSQLiteSidecars(dbPath)
	if plan.ReplaceSecret {
		if err := atomicReplaceFile(filepath.Join(stageDir, "data", "secret.key"), filepath.Join(dataDir, "secret.key"), 0o600); err != nil {
			return fmt.Errorf("replace secret key: %w", err)
		}
	}
	if plan.ReplaceFavs {
		if err := atomicReplaceFile(filepath.Join(stageDir, "data", "litepan_favorites.json"), filepath.Join(filepath.Dir(dbPath), "litepan_favorites.json"), 0o644); err != nil {
			return fmt.Errorf("replace favorites: %w", err)
		}
	}
	return prepareRestoreDatabase(ctx, dbPath, nil, adminTwoFactorKeys)
}

func restoreRollback(ctx context.Context, dataDir, dbPath, rollbackDir string, manifest rollbackManifest) error {
	if manifest.DatabaseExisted {
		if err := atomicReplaceFile(filepath.Join(rollbackDir, "litepan.db"), dbPath, 0o600); err != nil {
			return err
		}
	} else if err := os.Remove(dbPath); err != nil && !os.IsNotExist(err) {
		return err
	}
	removeSQLiteSidecars(dbPath)
	if err := restoreOptionalFile(filepath.Join(rollbackDir, "secret.key"), filepath.Join(dataDir, "secret.key"), manifest.SecretExisted, 0o600); err != nil {
		return err
	}
	if err := restoreOptionalFile(filepath.Join(rollbackDir, "litepan_favorites.json"), filepath.Join(filepath.Dir(dbPath), "litepan_favorites.json"), manifest.FavoritesExisted, 0o644); err != nil {
		return err
	}
	if manifest.DatabaseExisted {
		return prepareRestoreDatabase(ctx, dbPath, nil, nil)
	}
	return nil
}

func restoreOptionalFile(source, destination string, existed bool, mode os.FileMode) error {
	if existed {
		return atomicReplaceFile(source, destination, mode)
	}
	if err := os.Remove(destination); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}

func prepareRestoreDatabase(ctx context.Context, path string, settings map[string]string, remove []string) error {
	db, err := store.Open(ctx, store.Options{Path: path})
	if err != nil {
		return err
	}
	if err := db.Migrate(ctx); err != nil {
		_ = db.Close()
		return err
	}
	if len(settings) > 0 || len(remove) > 0 {
		if err := db.ReplaceConfigs(ctx, remove, settings); err != nil {
			_ = db.Close()
			return err
		}
	}
	if err := db.IntegrityCheck(ctx); err != nil {
		_ = db.Close()
		return err
	}
	return db.Close()
}

func atomicReplaceFile(source, destination string, mode os.FileMode) error {
	in, err := os.Open(source)
	if err != nil {
		return err
	}
	defer in.Close()
	if err := os.MkdirAll(filepath.Dir(destination), 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(destination), ".restore-*")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	ok := false
	defer func() {
		_ = tmp.Close()
		if !ok {
			_ = os.Remove(tmpPath)
		}
	}()
	if err := tmp.Chmod(mode); err != nil {
		return err
	}
	if _, err := io.Copy(tmp, in); err != nil {
		return err
	}
	if err := tmp.Sync(); err != nil {
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpPath, destination); err != nil {
		return err
	}
	ok = true
	return nil
}

func removeSQLiteSidecars(dbPath string) {
	_ = os.Remove(dbPath + "-wal")
	_ = os.Remove(dbPath + "-shm")
}

func finishPendingRestore(pendingPath, resultPath, stageDir string, result restoreResult) error {
	if err := writeJSONAtomic(resultPath, result); err != nil {
		return fmt.Errorf("write restore result: %w", err)
	}
	if err := os.Remove(pendingPath); err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("remove pending restore: %w", err)
	}
	if err := os.RemoveAll(stageDir); err != nil {
		return fmt.Errorf("remove restore staging: %w", err)
	}
	return nil
}

func statusFromResult(result restoreResult) Status {
	return Status(result)
}

func pruneRollbackDirs(root string, keep int, log *slog.Logger) {
	entries, err := os.ReadDir(root)
	if err != nil {
		return
	}
	names := make([]string, 0, len(entries))
	for _, entry := range entries {
		if entry.IsDir() && !strings.HasPrefix(entry.Name(), ".") {
			names = append(names, entry.Name())
		}
	}
	sort.Strings(names)
	for len(names) > keep {
		oldest := names[0]
		names = names[1:]
		if err := os.RemoveAll(filepath.Join(root, oldest)); err != nil && log != nil {
			log.Warn("清理旧恢复回滚副本失败", "dir", oldest, "err", err)
		}
	}
}

// valid 校验恢复清单的基础字段；Scope 的合法性由调用方按场景另行判断。
func (p pendingPlan) valid() bool {
	return p.Version == 1 && validRecordID(p.ID) && p.StageDir == p.ID && validRecordID(p.SourceID)
}
