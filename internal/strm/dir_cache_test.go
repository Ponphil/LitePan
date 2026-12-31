package strm

import (
	"context"
	"fmt"
	"testing"

	"litepan/internal/core/driverexec"
	"litepan/internal/domain"
	"litepan/internal/driver"
	"litepan/internal/eventbus"
	"litepan/internal/file"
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
	svc, st := testService(t)
	cache := st.StrmDirCache
	svc.dirCache = cache
	ctx := context.Background()
	if err := svc.settings.Update(ctx, map[string]string{
		settings.KeyStrmTool115TreeEnabled: "true",
	}); err != nil {
		t.Fatal(err)
	}
	if err := cache.UpsertBatch(ctx, []domain.StrmDirCacheEntry{
		{AccountID: 1, DirID: "weird", DirPath: "库/abc_def_ghi"},
		{AccountID: 1, DirID: "renamed", DirPath: "库/旧名字", AncestorIDs: []string{"0", "lib", "renamed"}},
		{AccountID: 1, DirID: "child", DirPath: "库/旧名字/子目录", AncestorIDs: []string{"0", "lib", "renamed", "child"}},
	}); err != nil {
		t.Fatal(err)
	}

	svc.ReconcileDirCache(ctx, 1, "weird", "/库/abc/def/ghi", nil)
	svc.ReconcileDirCache(ctx, 1, "renamed", "/库/新名字", nil)
	svc.ReconcileDirCache(ctx, 1, "weird", "/库/abc/def/ghi", []domain.FileItem{
		{ID: "child-slash", Name: "abc/def/ghi", IsDir: true},
	})
	hit, err := cache.GetBatch(ctx, 1, []string{"weird", "renamed", "child", "child-slash"})
	if err != nil || len(hit) != 1 || hit["weird"].DirPath != "库/abc_def_ghi" {
		t.Fatalf("应只保留规范路径，改名子树和歧义子目录不应回写：%v，%v", hit, err)
	}

	drv := &enhancedTestDriver{dirPaths: map[string]string{"renamed": "/库/新名字"}}
	files := file.NewService(driverexec.New(enhancedTestProvider{drv: drv}, nil), nil, nil, nil, nil, nil)
	deps := ScanDeps{Files: files, DirCache: cache}
	for range 2 {
		paths, _, err := resolveDirPaths(ctx, deps, 1, "lib", map[string]unresolvedEnhancedDir{"renamed": {}}, nil)
		if err != nil || len(paths["renamed"]) != 1 || paths["renamed"][0] != "新名字" || drv.resolveCnt != 1 {
			t.Fatalf("改名后应重新解析一次并复用新路径：%v，次数 %d，%v", paths, drv.resolveCnt, err)
		}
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
