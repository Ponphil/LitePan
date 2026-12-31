package cache

import (
	"testing"
	"time"

	"litepan/internal/eventbus"
)

func TestMutationFileIDsUsesBatchAndFallsBackToSingleID(t *testing.T) {
	tests := []struct {
		name  string
		event eventbus.FileMutated
		want  []string
	}{
		{
			name:  "batch takes precedence",
			event: eventbus.FileMutated{FileID: "single", FileIDs: []string{"a", "b"}},
			want:  []string{"a", "b"},
		},
		{
			name:  "single fallback",
			event: eventbus.FileMutated{FileID: "single"},
			want:  []string{"single"},
		},
		{name: "empty event", event: eventbus.FileMutated{}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := mutationFileIDs(tt.event)
			if len(got) != len(tt.want) {
				t.Fatalf("IDs = %v, want %v", got, tt.want)
			}
			for i := range tt.want {
				if got[i] != tt.want[i] {
					t.Fatalf("IDs = %v, want %v", got, tt.want)
				}
			}
		})
	}
}

func TestApplyMutationInvalidatesMovedFilesAndBothDirectories(t *testing.T) {
	cache := NewService(Options{MaxItems: 32})
	t.Cleanup(cache.Close)
	const accountID int64 = 7
	const oldParent = "old-parent"
	const newParent = "new-parent"
	fileIDs := []string{"file-a", "file-b"}

	cache.Set(DirKey(accountID, oldParent), "old", time.Hour)
	cache.Set(DirKey(accountID, newParent), "new", time.Hour)
	for _, fileID := range fileIDs {
		cache.Set(FileInfoKey(accountID, fileID), fileID, time.Hour)
		cache.Set(DownloadURLKey(accountID, fileID, "test-agent"), fileID, time.Hour)
	}

	ApplyMutation(cache, eventbus.FileMutated{
		AccountID:   accountID,
		Op:          "move",
		ParentID:    newParent,
		OldParentID: oldParent,
		FileIDs:     fileIDs,
	})

	for _, key := range []string{DirKey(accountID, oldParent), DirKey(accountID, newParent)} {
		if _, ok := cache.Get(key); ok {
			t.Fatalf("directory cache %q was not invalidated", key)
		}
	}
	for _, fileID := range fileIDs {
		if _, ok := cache.Get(FileInfoKey(accountID, fileID)); ok {
			t.Fatalf("file info %q was not invalidated", fileID)
		}
		if _, ok := cache.Get(DownloadURLKey(accountID, fileID, "test-agent")); ok {
			t.Fatalf("download URL %q was not invalidated", fileID)
		}
	}
	if !cache.DirIsCooling(accountID, oldParent) || !cache.DirIsCooling(accountID, newParent) {
		t.Fatal("both source and target directories must enter cooling")
	}
}

func TestInvalidateAccountIncludesWebDAVCaches(t *testing.T) {
	cache := NewService(Options{MaxItems: 16})
	t.Cleanup(cache.Close)
	const accountID int64 = 7
	keys := []string{
		DirKey(accountID, "root"),
		FileInfoKey(accountID, "file"),
		DownloadURLKey(accountID, "file", "ua"),
		PathMapKey(accountID, "/movie"),
		WebDAVMetaKey(accountID, "PROPFIND|/movie|depth=1"),
	}
	for _, key := range keys {
		cache.Set(key, "cached", time.Hour)
	}
	otherAccountKey := PathMapKey(8, "/movie")
	cache.Set(otherAccountKey, "keep", time.Hour)

	cache.InvalidateAccount(accountID)

	for _, key := range keys {
		if _, ok := cache.Get(key); ok {
			t.Fatalf("account cache %q was not invalidated", key)
		}
	}
	if _, ok := cache.Get(otherAccountKey); !ok {
		t.Fatal("another account cache must be preserved")
	}
}

func TestCleanerSkipsMutationAlreadyHandledByPublisher(t *testing.T) {
	c := NewService(Options{MaxItems: 16})
	t.Cleanup(c.Close)
	key := DirKey(1, "parent")
	c.Set(key, "stale", time.Hour)
	cleaner := NewCleaner(c, nil)
	cleaner.handle(eventbus.FileMutated{
		AccountID: 1, Op: "delete", ParentID: "parent", FileID: "file", CacheHandled: true,
	})
	if _, ok := c.Get(key); !ok {
		t.Fatal("已同步处理的事件不应被订阅者重复清理")
	}
	cleaner.handle(eventbus.FileMutated{
		AccountID: 1, Op: "delete", ParentID: "parent", FileID: "file",
	})
	if _, ok := c.Get(key); ok {
		t.Fatal("上传、离线下载等直接事件仍应由订阅者处理")
	}
}

func TestCreateAndSubtreeInvalidation(t *testing.T) {
	c := NewService(Options{MaxItems: 32})
	defer c.Close()
	for _, op := range []string{"create", "rename"} {
		keys := []string{FileInfoKey(1, "/a/f"), DownloadURLKey(1, "/a/f", "ua")}
		id := "/a/f"
		if op == "rename" {
			id = "/a"
			keys = append(keys, DirKey(1, id), DirKey(1, "/a/sub"))
		}
		other := FileInfoKey(1, "/ab/f")
		for _, key := range append(keys, other) {
			c.Set(key, "cached", time.Hour)
		}
		ApplyMutation(c, eventbus.FileMutated{Op: op, AccountID: 1, FileID: id})
		for _, key := range keys {
			if _, ok := c.Get(key); ok {
				t.Errorf("%s 后仍缓存 %s", op, key)
			}
		}
		if _, ok := c.Get(other); !ok {
			t.Fatal("同名前缀被误清")
		}
	}
}
