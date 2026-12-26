package app

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"litepan/internal/cache"
	"litepan/internal/domain"
	"litepan/internal/settings"
	"litepan/internal/store"
)

func TestInitCachePersistenceDiscardsSnapshotAfterFullRestore(t *testing.T) {
	ctx := t.Context()
	db, err := store.Open(ctx, store.Options{Memory: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if err := db.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	st := store.New(db)
	if err := st.Configs.Set(ctx, settings.KeyCachePersistenceEnabled, "true"); err != nil {
		t.Fatal(err)
	}
	set, err := settings.New(ctx, st.Configs)
	if err != nil {
		t.Fatal(err)
	}
	dataDir := t.TempDir()
	dir := cacheDir(dataDir)

	source := cache.NewService(cache.Options{})
	t.Cleanup(source.Close)
	source.Set("dir:1:root", []domain.FileItem{{ID: "old", Name: "旧目录", IsDir: true}}, time.Hour)
	if err := source.SaveSnapshot(dir); err != nil {
		t.Fatal(err)
	}
	restored := cache.NewService(cache.Options{})
	t.Cleanup(restored.Close)
	if err := initCachePersistence(restored, set, dataDir, true); err != nil {
		t.Fatal(err)
	}
	if got := restored.Stats().Items; got != 0 {
		t.Fatalf("完整恢复后不应加载旧缓存快照，实际加载 %d 项", got)
	}
	if _, err := os.Stat(filepath.Join(dir, "cache_data.json")); !os.IsNotExist(err) {
		t.Fatalf("完整恢复后旧快照应删除，stat err=%v", err)
	}

	normal := cache.NewService(cache.Options{})
	t.Cleanup(normal.Close)
	if err := source.SaveSnapshot(dir); err != nil {
		t.Fatal(err)
	}
	if err := initCachePersistence(normal, set, dataDir, false); err != nil {
		t.Fatal(err)
	}
	if got := normal.Stats().Items; got != 1 {
		t.Fatalf("普通启动仍应加载缓存快照，实际加载 %d 项", got)
	}
}

func TestInitCachePersistenceRetriesFailedSnapshotDiscardNextStart(t *testing.T) {
	ctx := t.Context()
	db, err := store.Open(ctx, store.Options{Memory: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if err := db.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	st := store.New(db)
	if err := st.Configs.Set(ctx, settings.KeyCachePersistenceEnabled, "true"); err != nil {
		t.Fatal(err)
	}
	set, err := settings.New(ctx, st.Configs)
	if err != nil {
		t.Fatal(err)
	}
	dataDir := t.TempDir()
	dir := cacheDir(dataDir)
	source := cache.NewService(cache.Options{})
	t.Cleanup(source.Close)
	source.Set("dir:1:root", []domain.FileItem{{ID: "old", Name: "旧目录", IsDir: true}}, time.Hour)
	if err := source.SaveSnapshot(dir); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dir, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o755) })

	first := cache.NewService(cache.Options{})
	t.Cleanup(first.Close)
	if err := initCachePersistence(first, set, dataDir, true); err == nil {
		t.Fatal("缓存目录只读时删除旧快照失败必须返回错误")
	}
	if got := first.Stats().Items; got != 0 {
		t.Fatalf("删除旧快照失败时不应加载旧缓存，实际 %d 项", got)
	}
	if err := os.Chmod(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	second := cache.NewService(cache.Options{})
	t.Cleanup(second.Close)
	if err := initCachePersistence(second, set, dataDir, false); err != nil {
		t.Fatalf("下次启动应继续执行未完成的清理：%v", err)
	}
	if got := second.Stats().Items; got != 0 {
		t.Fatalf("下一次启动不能因恢复状态已消费而加载旧快照，实际 %d 项", got)
	}
	if _, err := os.Stat(filepath.Join(dir, "cache_data.json")); !os.IsNotExist(err) {
		t.Fatalf("下一次启动应删掉旧快照：%v", err)
	}
	if _, err := os.Stat(cacheSnapshotDiscardMarker(dataDir)); !os.IsNotExist(err) {
		t.Fatalf("清理成功后应移除持久标记：%v", err)
	}
}
