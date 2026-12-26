package cache

import (
	"os"
	"testing"
	"time"

	"litepan/internal/domain"
)

func TestSnapshotSkipsUnchangedCache(t *testing.T) {
	s := NewService(Options{})
	t.Cleanup(s.Close)
	dir := t.TempDir()

	if err := s.flushSnapshotIfDirty(dir); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(snapshotPath(dir)); !os.IsNotExist(err) {
		t.Fatalf("没有变化时不应创建快照：%v", err)
	}

	s.Set("dir:1:root", []domain.FileItem{{ID: "1", Name: "电影.mkv"}}, time.Hour)
	if err := s.flushSnapshotIfDirty(dir); err != nil {
		t.Fatal(err)
	}
	if s.snapshotDirty() {
		t.Fatal("成功快照后不应仍有待持久化变化")
	}
	if _, err := os.Stat(snapshotPath(dir)); err != nil {
		t.Fatalf("有变化后应写出快照：%v", err)
	}
}

func TestSnapshotIgnoresUnsupportedCacheValues(t *testing.T) {
	s := NewService(Options{})
	t.Cleanup(s.Close)

	s.Set("url:1:file", domain.DownloadInfo{URL: "https://example.test/file"}, time.Hour)
	if s.snapshotDirty() {
		t.Fatal("不进入快照的值不应触发缓存快照")
	}
}

func TestSnapshotRoundTripAndDirtyAfterMutation(t *testing.T) {
	s := NewService(Options{})
	t.Cleanup(s.Close)
	dir := t.TempDir()

	s.Set("dir:1:root", []domain.FileItem{{ID: "1", Name: "电影.mkv"}}, time.Hour)
	if err := s.SaveSnapshot(dir); err != nil {
		t.Fatal(err)
	}
	if s.snapshotDirty() {
		t.Fatal("成功保存后不应继续标记为脏")
	}

	loaded := NewService(Options{})
	t.Cleanup(loaded.Close)
	n, err := loaded.LoadSnapshot(dir)
	if err != nil || n != 1 {
		t.Fatalf("恢复快照失败：n=%d err=%v", n, err)
	}

	s.Set("dir:1:root", []domain.FileItem{{ID: "1", Name: "改名.mkv"}}, time.Hour)
	if !s.snapshotDirty() {
		t.Fatal("覆盖已持久化的列表后应重新标记为脏")
	}
}
