package cache

import (
	"testing"
	"time"

	"litepan/internal/domain"
	"litepan/internal/eventbus"
)

func TestUpsertDirListItemKeepsCaseDistinctFiles(t *testing.T) {
	list := DirList{{ID: "1", Name: "A.mkv", IDKind: domain.IDStable}}
	got := UpsertDirListItem(list, domain.FileItem{ID: "2", Name: "a.mkv", IDKind: domain.IDStable})
	if len(got) != 2 {
		t.Fatalf("不同 ID 的大小写文件名不应互相覆盖：%+v", got)
	}
}

func TestCreateMutationInvalidatesDirOnCaseCollision(t *testing.T) {
	c := NewService(Options{MaxItems: 16})
	t.Cleanup(c.Close)
	key := DirKey(1, "root")
	c.Set(key, DirList{{ID: "1", Name: "A.mkv", IDKind: domain.IDStable}}, time.Hour)
	ApplyMutation(c, eventbus.FileMutated{
		AccountID: 1, Op: "create", ParentID: "root", FileID: "2", FileName: "a.mkv", FileSize: 1,
	})
	if _, ok := c.Get(key); ok {
		t.Fatal("大小写冲突时应失效目录缓存，等待下次按实际列表重建")
	}
}

func TestCreateMutationInheritsPathIDKind(t *testing.T) {
	c := NewService(Options{MaxItems: 16})
	t.Cleanup(c.Close)
	key := DirKey(1, "/root")
	c.Set(key, DirList{{ID: "/root/a", Name: "a", IDKind: domain.IDPath}}, time.Hour)
	ApplyMutation(c, eventbus.FileMutated{
		AccountID: 1, Op: "create", ParentID: "/root", FileID: "/root/b", FileName: "b", FileSize: 1,
	})
	raw, ok := c.Get(key)
	if !ok {
		t.Fatal("create 事件应保留可增量更新的目录缓存")
	}
	items := raw.(DirList)
	var got domain.IDKind
	for _, item := range items {
		if item.ID == "/root/b" {
			got = item.IDKind
		}
	}
	if got != domain.IDPath {
		t.Fatalf("路径型目录新增项 IDKind = %d，期望 IDPath", got)
	}
}

func TestCreateMutationInvalidatesEmptyDirCache(t *testing.T) {
	c := NewService(Options{MaxItems: 16})
	t.Cleanup(c.Close)
	key := DirKey(1, "/empty")
	c.Set(key, DirList{}, time.Hour)
	ApplyMutation(c, eventbus.FileMutated{
		AccountID: 1, Op: "create", ParentID: "/empty", FileID: "/empty/b", FileName: "b", FileSize: 1,
	})
	if _, ok := c.Get(key); ok {
		t.Fatal("空目录无法判断 IDKind，应失效缓存让下次列表重建")
	}
}
