package strm

import (
	"context"
	"fmt"
	"testing"

	"litepan/internal/domain"
	"litepan/internal/driver"
	"litepan/internal/eventbus"
	"litepan/internal/settings"
)

func TestDirectoryMutationInvalidatesCachedSubtree(t *testing.T) {
	for _, op := range []string{"rename", "move", "delete"} {
		t.Run(op, func(t *testing.T) {
			cache := newMemDirCache()
			cache.m["show"] = "电视剧/藏锋 (2026)"
			cache.m["season1"] = "电视剧/藏锋 (2026)/Season 01"
			cache.m["episodeExtras"] = "电视剧/藏锋 (2026)/花絮"
			cache.ancestors["season1"] = []string{"show", "season1"}
			cache.ancestors["episodeExtras"] = []string{"show", "episodeExtras"}
			cache.m["other"] = "电视剧/藏锋2 (2026)"
			svc := NewService(ServiceOptions{DirCache: cache})

			event := eventbus.FileMutated{AccountID: 1, Op: op}
			if op == "rename" {
				event.FileID = "show"
			} else {
				event.FileIDs = []string{"show"}
			}
			svc.OnFileMutated(t.Context(), event)

			for _, id := range []string{"show", "season1", "episodeExtras"} {
				if _, ok, _ := cache.Get(t.Context(), 1, id); ok {
					t.Fatalf("%s 后目录及子孙映射应失效，仍存在 %s", op, id)
				}
			}
			if path, ok, _ := cache.Get(t.Context(), 1, "other"); !ok || path != "电视剧/藏锋2 (2026)" {
				t.Fatalf("%s 不应误删同名前缀目录，实际 path=%q ok=%v", op, path, ok)
			}
		})
	}
}

func TestFileMutationDoesNotInvalidateDirectoryCache(t *testing.T) {
	cache := newMemDirCache()
	cache.m["show"] = "电视剧/藏锋 (2026)"
	svc := NewService(ServiceOptions{DirCache: cache})

	svc.OnFileMutated(t.Context(), eventbus.FileMutated{
		AccountID: 1,
		Op:        "rename",
		FileID:    "video-file-id",
	})

	if path, ok, _ := cache.Get(t.Context(), 1, "show"); !ok || path != "电视剧/藏锋 (2026)" {
		t.Fatalf("普通文件改名不应影响目录映射，实际 path=%q ok=%v", path, ok)
	}
}

func TestPruneDirCache(t *testing.T) {
	for _, tt := range []struct {
		name                 string
		cached, listed, keep int
	}{
		{"正常清理", 3, 2, 2},
		{"清单缩水", 6, 2, 6},
		{"空清单", 1, 0, 1},
		{"恰好一半", 6, 3, 3},
		{"奇数不足一半", 5, 2, 5},
	} {
		t.Run(tt.name, func(t *testing.T) {
			ctx := t.Context()
			cache := newMemDirCache()
			var dirs []domain.StrmDirCacheEntry
			var entries []driver.FullListEntry
			for i := range tt.cached {
				id := fmt.Sprintf("d%d", i)
				dirs = append(dirs, domain.StrmDirCacheEntry{AccountID: 1, DirID: id, DirPath: "root/x/" + id})
				if i < tt.listed {
					entries = append(entries, driver.FullListEntry{FileID: "f" + id, ParentID: id, Name: id + ".mkv"})
				}
			}
			if err := cache.UpsertBatch(ctx, dirs); err != nil {
				t.Fatal(err)
			}
			task := &domain.StrmTask{AccountID: 1, Path: "/root"}
			if err := pruneDirCache(ctx, ScanDeps{DirCache: cache}, task, describeEnhancedDirs(entries)); err != nil {
				t.Fatal(err)
			}
			for i, dir := range dirs {
				if _, ok, err := cache.Get(ctx, 1, dir.DirID); err != nil || ok != (i < tt.keep) {
					t.Fatalf("目录 %s 保留=%v，期望=%v，错误=%v", dir.DirID, ok, i < tt.keep, err)
				}
			}
		})
	}
}

func TestReconcileDirCacheKeepsCanonicalPath(t *testing.T) {
	svc, _ := testService(t)
	cache := newMemDirCache()
	svc.dirCache = cache
	ctx := context.Background()
	if err := svc.settings.Update(ctx, map[string]string{
		settings.KeyStrmTool115TreeEnabled: "true",
	}); err != nil {
		t.Fatal(err)
	}
	if err := cache.UpsertBatch(ctx, []domain.StrmDirCacheEntry{
		{AccountID: 1, DirID: "weird", DirPath: "库/abc_def_ghi"},
		{AccountID: 1, DirID: "renamed", DirPath: "库/旧名字"},
	}); err != nil {
		t.Fatal(err)
	}

	// 显示路径中的斜杠不应覆盖已净化的目录名。
	svc.ReconcileDirCache(ctx, 1, "weird", "/库/abc/def/ghi", nil)
	if got, _, _ := cache.Get(ctx, 1, "weird"); got != "库/abc_def_ghi" {
		t.Fatalf("规范路径被歧义写法覆盖成了 %q", got)
	}

	// 真改名仍然要能自愈。
	svc.ReconcileDirCache(ctx, 1, "renamed", "/库/新名字", nil)
	if got, _, _ := cache.Get(ctx, 1, "renamed"); got != "库/新名字" {
		t.Fatalf("真改名没有自愈，缓存仍为 %q", got)
	}

	// 名字自带斜杠的子目录不写入缓存，避免制造歧义记录。
	svc.ReconcileDirCache(ctx, 1, "weird", "/库/abc/def/ghi", []domain.FileItem{
		{ID: "child-slash", Name: "abc/def/ghi", IsDir: true},
	})
	if _, ok, _ := cache.Get(ctx, 1, "child-slash"); ok {
		t.Fatal("名字带斜杠的子目录不应写入目录缓存")
	}
}

func TestInvalidateMissingAncestor(t *testing.T) {
	svc, st := testService(t)
	svc.dirCache = st.StrmDirCache
	ctx := t.Context()
	if err := st.StrmDirCache.UpsertBatch(ctx, []domain.StrmDirCacheEntry{
		{AccountID: 1, DirID: "s", DirPath: "剧/第一季", AncestorIDs: []string{"0", "show", "s"}},
		{AccountID: 2, DirID: "s", DirPath: "剧/第一季", AncestorIDs: []string{"0", "show", "s"}},
	}); err != nil {
		t.Fatal(err)
	}
	svc.OnFileMutated(ctx, eventbus.FileMutated{AccountID: 1, Op: "rename", FileID: "show"})
	for a := int64(1); a <= 2; a++ {
		if n, err := st.StrmDirCache.CountByAccount(ctx, a); err != nil || n != a-1 {
			t.Fatalf("账号 %d 条数 %d，%v", a, n, err)
		}
	}
}
