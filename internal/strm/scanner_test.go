package strm

import (
	"context"
	"fmt"
	"litepan/internal/cache"
	"litepan/internal/core/driverexec"
	"litepan/internal/domain"
	"litepan/internal/driver"
	"litepan/internal/file"
	"litepan/internal/playback"
	"litepan/internal/settings"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type metadataTestDriver struct {
	items        map[string][]domain.FileItem
	listCalls    map[string]int
	downloadPath string
}

func (d *metadataTestDriver) ResolveDownload(_ context.Context, req driver.DownloadRequest) (*domain.DownloadInfo, error) {
	return &domain.DownloadInfo{LocalPath: d.downloadPath, FileName: req.FileID + ".ass", Size: 8}, nil
}

type metadataFullListTestDriver struct {
	*metadataTestDriver
	entries []driver.FullListEntry
	paths   map[string]string
}

func (d *metadataFullListTestDriver) ListAllFiles(context.Context, string) (driver.FullListResult, error) {
	return driver.FullListResult{Entries: d.entries}, nil
}

func (d *metadataFullListTestDriver) ResolveDirPath(_ context.Context, id string) (domain.RemoteDirPath, error) {
	chain := []string{"0", "library"}
	if id == "nested" {
		chain = append(chain, "subs")
	}
	if id != "library" {
		chain = append(chain, id)
	}
	return domain.RemoteDirPath{Path: d.paths[id], AncestorIDs: chain}, nil
}

func (d *metadataTestDriver) Config() driver.Config      { return driver.Config{Name: "metadata-test"} }
func (d *metadataTestDriver) GetAddition() any           { return &struct{}{} }
func (d *metadataTestDriver) Init(context.Context) error { return nil }
func (d *metadataTestDriver) Drop(context.Context) error { return nil }
func (d *metadataTestDriver) Ping(context.Context) error { return nil }
func (d *metadataTestDriver) ListFiles(_ context.Context, parentID string) ([]domain.FileItem, error) {
	if d.listCalls != nil {
		d.listCalls[parentID]++
	}
	return d.items[parentID], nil
}

type metadataTestProvider struct {
	drv driver.Driver
}

func (p metadataTestProvider) Get(context.Context, int64) (driver.Driver, error) {
	return p.drv, nil
}

func TestFilterMetadataItemsMatchesParentMetadataSetting(t *testing.T) {
	t.Parallel()

	items := []metadataItem{
		{relDirs: []string{"媒体库", "电视剧", "Season 1"}, relPath: "任务/媒体库/电视剧/Season 1/episode.nfo", direct: true},
		{relDirs: []string{"媒体库", "电视剧"}, relPath: "任务/媒体库/电视剧/poster.jpg", direct: true},
		{relDirs: []string{"媒体库"}, relPath: "任务/媒体库/library.nfo", direct: true},
		{relDirs: []string{"无媒体目录"}, relPath: "任务/无媒体目录/poster.jpg", direct: true},
	}
	dirHasMedia := map[string]bool{
		dirKey([]string{"媒体库", "电视剧", "Season 1"}): true,
	}
	subtreeHasMedia := make(map[string]bool)
	markSubtreeMedia(subtreeHasMedia, []string{"媒体库", "电视剧", "Season 1"})

	tests := []struct {
		name          string
		parentEnabled bool
		want          []string
	}{
		{
			name:          "开启时包含有媒体的父目录",
			parentEnabled: true,
			want: []string{
				"任务/媒体库/电视剧/Season 1/episode.nfo",
				"任务/媒体库/电视剧/poster.jpg",
				"任务/媒体库/library.nfo",
			},
		},
		{
			name:          "关闭时只包含媒体同目录",
			parentEnabled: false,
			want: []string{
				"任务/媒体库/电视剧/Season 1/episode.nfo",
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := filterMetadataItems(items, dirHasMedia, subtreeHasMedia, tt.parentEnabled, nil)
			if len(got) != len(tt.want) {
				t.Fatalf("过滤结果数量=%d，期望=%d，结果=%v", len(got), len(tt.want), metadataPaths(got))
			}
			for i := range tt.want {
				if got[i].relPath != tt.want[i] {
					t.Fatalf("第%d项路径=%q，期望=%q", i, got[i].relPath, tt.want[i])
				}
			}
		})
	}
}

func TestFilterMetadataItemsPrefersDirectItemAfterEligibilityCheck(t *testing.T) {
	t.Parallel()

	const relPath = "任务/电影/影片.iso.nfo"
	items := []metadataItem{
		{fileID: "aligned", relDirs: []string{"电影"}, relPath: relPath, legacyRelPath: "任务/电影/影片.nfo", direct: false},
		{fileID: "direct", relDirs: []string{"电影"}, relPath: relPath, direct: true},
	}
	dirHasMedia := map[string]bool{dirKey([]string{"电影"}): true}

	got := filterMetadataItems(items, dirHasMedia, nil, false, nil)
	if len(got) != 1 {
		t.Fatalf("去重后数量=%d，期望=1", len(got))
	}
	if !got[0].direct {
		t.Fatal("相同目标路径应优先保留直接匹配的元数据")
	}
	if got[0].fileID != "direct" {
		t.Fatalf("保留的文件ID=%q，期望直接匹配项 direct", got[0].fileID)
	}
}

func TestWalkBaseBranchEntryTreatsSkippedLocalSTRMAsSubtreeMedia(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	localSeason := filepath.Join(root, "任务", "电视剧", "Season 1")
	if err := os.MkdirAll(localSeason, 0o755); err != nil {
		t.Fatalf("创建模拟目录: %v", err)
	}
	if err := os.WriteFile(filepath.Join(localSeason, "E01.strm"), []byte("https://example.test/E01"), 0o644); err != nil {
		t.Fatalf("创建模拟STRM: %v", err)
	}

	drv := &metadataTestDriver{items: map[string][]domain.FileItem{
		"show": {
			{ID: "season-1", Name: "Season 1", IsDir: true},
			{ID: "poster", Name: "poster.jpg", Size: 1024},
		},
	}}
	files := file.NewService(driverexec.New(metadataTestProvider{drv: drv}, nil), nil, nil, nil, nil, nil)
	task := &domain.StrmTask{ID: 1, AccountID: 1, OutputFolder: "任务"}
	deps := ScanDeps{Files: files}
	scope := scanScope{parentID: "show", relDirs: []string{"电视剧"}, baseEntry: true}

	for _, enabled := range []bool{false, true} {
		harvest := newScanHarvest(enabled)
		children, remote, err := walkBaseBranchEntry(
			t.Context(), task, deps, scope,
			scanRules{mediaExts: map[string]struct{}{"mkv": {}}, metadataExts: map[string]struct{}{"jpg": {}}, maxMetadataBytes: 10 << 20, syncMetadata: enabled, outputRelDir: "任务"},
			make(map[string]struct{}), root, &harvest,
		)
		if err != nil {
			t.Fatalf("扫描基础分支: %v", err)
		}
		if _, ok := remote["Season 1"]; !ok || len(children) != 0 {
			t.Fatalf("已有STRM的子树应保留在远端清单但不重新扫描：%v，%v", remote, children)
		}
		if _, ok := harvest.state.skippedDirs[dirKey([]string{"电视剧", "Season 1"})]; !ok {
			t.Fatal("本地已有STRM的子树应记录为跳过目录")
		}
		if !enabled {
			if harvest.state.metadataDirs != nil || harvest.dirHasMedia != nil || harvest.subtreeHasMedia != nil || len(harvest.metadataItems) != 0 {
				t.Fatal("关闭元数据同步后不应构建元数据集合")
			}
			continue
		}
		got := filterMetadataItems(harvest.metadataItems, harvest.dirHasMedia, harvest.subtreeHasMedia, true, nil)
		if len(got) != 1 || got[0].relPath != filepath.Join("任务", "电视剧", "poster.jpg") {
			t.Fatalf("开启父目录元数据后应保留海报，结果=%v", metadataPaths(got))
		}
	}
}

func TestBranchScanListsNewFoldersOnceAndMonitorsOnlySeries(t *testing.T) {
	root := t.TempDir()
	for _, name := range []string{"流浪地球", "无间道", "旧片"} {
		if err := os.MkdirAll(filepath.Join(root, "任务", "电影", name), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for _, path := range []string{"无间道/poster.jpg", "旧片/影片.STRM"} {
		if err := os.WriteFile(filepath.Join(root, "任务", "电影", path), nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	repo := &recordingBranchRepo{branches: []*domain.StrmBranch{
		{ParentID: "movies", Path: "/电影", RelativePath: "电影", BranchType: domain.StrmBranchTypeBase},
		{ParentID: "tv", Path: "/电视剧", RelativePath: "电视剧", BranchType: domain.StrmBranchTypeBase},
	}}
	drv := &metadataTestDriver{listCalls: make(map[string]int), items: map[string][]domain.FileItem{
		"": {{ID: "movies", Name: "电影", IsDir: true}, {ID: "tv", Name: "电视剧", IsDir: true}},
		"movies": {
			{ID: "empty", Name: "流浪地球", IsDir: true},
			{ID: "art", Name: "无间道", IsDir: true},
			{ID: "old", Name: "旧片", IsDir: true},
		},
		"empty":  {{ID: "a", Name: "流浪地球.mkv"}, {ID: "subs", Name: "Subs", IsDir: true}},
		"subs":   {{ID: "sub", Name: "S01E01.srt"}},
		"art":    {{ID: "b", Name: "无间道.mkv"}, {ID: "extras", Name: "花絮", IsDir: true}},
		"tv":     {{ID: "show", Name: "狂飙", IsDir: true}, {ID: "flat", Name: "剥茧", IsDir: true}},
		"show":   {{ID: "season", Name: "Season 01", IsDir: true}},
		"season": {{ID: "c", Name: "01.mkv"}},
		"flat":   {{ID: "d", Name: "剥茧.S01E01.mkv"}},
	}}
	files := file.NewService(driverexec.New(metadataTestProvider{drv: drv}, nil), nil, nil, nil, nil, nil)
	task := &domain.StrmTask{
		ID: 1, AccountID: 1, Path: "/", ParentID: "0", Recursive: true,
		OutputFolder: "任务", Extensions: "mkv", ScanMode: domain.StrmScanModeIncrementalUpdate,
	}
	deps := ScanDeps{Files: files, Branches: repo, StrmDir: root, Token: scannerTestToken}
	result, err := ScanTask(t.Context(), task, deps, domain.StrmRunModeBranch)
	if err != nil || result.GeneratedCount != 4 || len(result.Failures) != 0 {
		t.Fatalf("分支扫描结果=%+v，错误=%v", result, err)
	}
	want := map[string]int{"": 1, "movies": 1, "tv": 1, "empty": 1, "art": 1, "subs": 1, "extras": 1, "show": 1, "season": 1, "flat": 1}
	if !maps.Equal(drv.listCalls, want) {
		t.Errorf("目录读取次数=%v，期望=%v", drv.listCalls, want)
	}
	if len(repo.created) != 2 || repo.created[0].Path != "/电视剧/狂飙" || repo.created[1].Path != "/电视剧/剥茧" {
		t.Fatalf("自动监控应只包含两部剧，实际创建 %d 条", len(repo.created))
	}

	for _, b := range repo.created {
		if !b.Recursive || b.RetentionDays != 30 || b.ExpiresAt.IsZero() {
			t.Fatalf("自动监控配置异常：%+v", b)
		}
	}
	repo.branches = append(repo.branches, repo.created...)
	clear(drv.listCalls)
	drv.items["flat"] = append(drv.items["flat"], domain.FileItem{ID: "e", Name: "剥茧.S01E02.mkv"})
	result, err = ScanTask(t.Context(), task, deps, domain.StrmRunModeBranch)
	want = map[string]int{"": 1, "movies": 1, "tv": 1, "show": 1, "season": 1, "flat": 1}
	if err != nil || result.GeneratedCount != 1 || !maps.Equal(drv.listCalls, want) || len(repo.created) != 2 {
		t.Fatalf("再次扫描结果=%+v，错误=%v，目录读取次数=%v", result, err, drv.listCalls)
	}
}

func metadataPaths(items []metadataItem) []string {
	paths := make([]string, 0, len(items))
	for _, item := range items {
		paths = append(paths, item.relPath)
	}
	return paths
}

func TestMetadataSubdirectorySelection(t *testing.T) {
	subdirs := parseMetadataSubdirectories(" Subs； SUBTITLES;subs;;../Subs;/tmp;.;..;a\\b")
	if _, subs := subdirs["subs"]; !subs || len(subdirs) != 2 {
		t.Fatalf("子目录名称解析错误：%v", subdirs)
	}
	if _, subtitles := subdirs["subtitles"]; !subtitles {
		t.Fatalf("应接受全角分号：%v", subdirs)
	}
	dirHasMedia := map[string]bool{dirKey([]string{"Season 01"}): true}
	if !includeMetadataDirectory([]string{"Season 01", "sUbS"}, dirHasMedia, nil, false, subdirs) {
		t.Fatal("应忽略配置与目录名的大小写差异")
	}
	if includeMetadataDirectory([]string{"NoMedia", "Subs"}, dirHasMedia, nil, false, subdirs) {
		t.Fatal("字幕目录的上级应有媒体文件")
	}
}

func newMetadataSubdirectoryDriver(t *testing.T) *metadataFullListTestDriver {
	t.Helper()
	source := filepath.Join(t.TempDir(), "source.ass")
	if err := os.WriteFile(source, []byte("subtitle"), 0o644); err != nil {
		t.Fatal(err)
	}
	drv := &metadataFullListTestDriver{
		metadataTestDriver: &metadataTestDriver{
			downloadPath: source,
			listCalls:    make(map[string]int),
			items: map[string][]domain.FileItem{
				"library": {
					{ID: "iso", Name: "剧集.S01E01.ISO", Size: 100},
					{ID: "mkv", Name: "剧集.S01E02.mkv", Size: 100},
					{ID: "subs", Name: "sUbS", IsDir: true},
					{ID: "subtitles", Name: "Subtitles", IsDir: true},
					{ID: "other", Name: "Other", IsDir: true},
				},
				"subs": {
					{ID: "iso-sub", Name: "剧集.S01E01.zh-CN.ass", Size: 8},
					{ID: "mkv-sub", Name: "剧集.S01E02.ass", Size: 8},
					{ID: "excluded", Name: "exclude.ass", Size: 8},
					{ID: "large", Name: "large.ass", Size: 2 << 20},
					{ID: "extension", Name: "notes.txt", Size: 8},
					{ID: "nested", Name: "extra", IsDir: true},
				},
				"subtitles": {{ID: "another", Name: "剧集.S01E01.en.ass", Size: 8}},
				"other":     {{ID: "unrelated", Name: "剧集.S01E01.ass", Size: 8}},
				"nested":    {{ID: "deep", Name: "剧集.S01E01.ass", Size: 8}},
			},
		},
		paths: map[string]string{"library": "/库", "subs": "/库/sUbS", "subtitles": "/库/Subtitles", "other": "/库/Other", "nested": "/库/sUbS/extra"},
	}
	for pid, items := range drv.items {
		for _, item := range items {
			if !item.IsDir {
				drv.entries = append(drv.entries, driver.FullListEntry{FileID: item.ID, ParentID: pid, Name: item.Name, Size: item.Size})
			}
		}
	}
	return drv
}

func TestScanMetadataSubdirectories(t *testing.T) {
	for _, scan := range []string{"普通递归", "普通非递归", "增强清单"} {
		for _, subdirs := range []string{"Subs;Subtitles", ""} {
			t.Run(scan+"/"+subdirs, func(t *testing.T) {
				drv := newMetadataSubdirectoryDriver(t)
				exec := driverexec.New(metadataTestProvider{drv: drv}, nil)
				root := t.TempDir()
				task := &domain.StrmTask{ID: 1, AccountID: 1, ParentID: "library", Path: "/库", OutputFolder: "任务", Recursive: scan != "普通非递归", Extensions: "iso;mkv", SyncMetadata: true, ExcludeFileKeywords: "exclude", ScanMode: domain.StrmScanModeIncrementalMissing}
				deps := ScanDeps{Files: file.NewService(exec, nil, nil, nil, nil, nil), Playback: playback.NewService(exec, nil), DirCache: newMemDirCache(), StrmDir: root, Settings: ScanSettings{MetadataExtensions: "ass", MetadataSubdirectories: subdirs, MetadataMaxSizeMB: 1, ISOFilenameEnabled: true, Tool115TreeEnabled: scan == "增强清单"}}
				got, err := ScanTask(context.Background(), task, deps, domain.StrmRunModeFull)
				want := int64(2)
				if subdirs != "" {
					want += 3
				}
				if err != nil || got.GeneratedCount != want || len(got.Failures) > 0 {
					t.Fatalf("扫描结果=%+v，err=%v，want生成=%d", got, err, want)
				}
				for _, rel := range []string{"任务/sUbS/剧集.S01E01.ISO.zh-CN.ass", "任务/sUbS/剧集.S01E02.ass", "任务/Subtitles/剧集.S01E01.ISO.en.ass"} {
					data, err := os.ReadFile(filepath.Join(root, rel))
					if subdirs == "" {
						if !os.IsNotExist(err) {
							t.Fatalf("关闭后不应生成 %s", rel)
						}
					} else if err != nil || string(data) != "subtitle" {
						t.Fatalf("字幕=%s，data=%q，err=%v", rel, data, err)
					}
				}
				for _, rel := range []string{"任务/sUbS/exclude.ass", "任务/sUbS/large.ass", "任务/sUbS/notes.txt", "任务/sUbS/extra/剧集.S01E01.ass", "任务/Other/剧集.S01E01.ass"} {
					if _, err := os.Stat(filepath.Join(root, rel)); !os.IsNotExist(err) {
						t.Fatalf("不应同步 %s", rel)
					}
				}
				if _, err := os.Stat(filepath.Join(root, "任务/剧集.S01E01.ISO.strm")); err != nil {
					t.Fatal(err)
				}
				got, err = ScanTask(context.Background(), task, deps, domain.StrmRunModeFull)
				if err != nil || got.GeneratedCount != 0 {
					t.Fatalf("再次同步应幂等：%+v，%v", got, err)
				}
			})
		}
	}
}

func TestScanTaskSkipsOversizedDirectoryWithoutFailingTask(t *testing.T) {
	t.Parallel()

	longDir := strings.Repeat("界", 86)
	drv := &metadataTestDriver{items: map[string][]domain.FileItem{
		"library": {
			{ID: "long-dir", Name: longDir, IsDir: true},
		},
		"long-dir": {
			{ID: "season-1", Name: "Season 1", IsDir: true},
		},
		"season-1": {
			{ID: "episode", Name: "第01集.mkv", Size: 1024},
			{ID: "iso", Name: "特别篇.iso", Size: 2048},
		},
	}}
	files := file.NewService(driverexec.New(metadataTestProvider{drv: drv}, nil), nil, nil, nil, nil, nil)
	task := &domain.StrmTask{
		ID:           1,
		AccountID:    1,
		ParentID:     "library",
		Recursive:    true,
		ScanMode:     domain.StrmScanModeFullSync,
		Extensions:   "mkv;iso",
		OutputFolder: "任务",
	}

	result, err := ScanTask(context.Background(), task, ScanDeps{
		Files:   files,
		StrmDir: t.TempDir(),
		Settings: ScanSettings{
			ISOFilenameEnabled: true,
		},
	}, domain.StrmRunModeFull)
	if err != nil {
		t.Fatalf("超长目录只应跳过，不应导致任务失败：%v", err)
	}
	if result.ScannedCount != 2 {
		t.Fatalf("扫描文件数=%d，期望=2", result.ScannedCount)
	}
	if result.GeneratedCount != 0 {
		t.Fatalf("超长目录下不应生成 STRM，实际=%d", result.GeneratedCount)
	}
	if len(result.Failures) != 1 {
		t.Fatalf("同一超长目录应汇总一个失败项，实际=%d：%v", len(result.Failures), result.Failures)
	}
	wantPath := filepath.ToSlash(filepath.Join("任务", longDir))
	if result.Failures[0].Path != wantPath || result.Failures[0].Reason != pathTooLongDirReason {
		t.Fatalf("失败项=%+v，期望路径=%q", result.Failures[0], wantPath)
	}
}

func TestScanTaskReportsOversizedFileName(t *testing.T) {
	t.Parallel()

	longFile := strings.Repeat("影", 86) + ".mkv"
	drv := &metadataTestDriver{items: map[string][]domain.FileItem{
		"library": {
			{ID: "movie", Name: longFile, Size: 1024},
		},
	}}
	files := file.NewService(driverexec.New(metadataTestProvider{drv: drv}, nil), nil, nil, nil, nil, nil)
	task := &domain.StrmTask{
		ID:           2,
		AccountID:    1,
		ParentID:     "library",
		Recursive:    true,
		ScanMode:     domain.StrmScanModeIncrementalUpdate,
		Extensions:   "mkv",
		OutputFolder: "任务",
	}

	result, err := ScanTask(context.Background(), task, ScanDeps{Files: files, StrmDir: t.TempDir()}, domain.StrmRunModeFull)
	if err != nil {
		t.Fatalf("超长文件名只应跳过，不应导致任务失败：%v", err)
	}
	if len(result.Failures) != 1 || result.Failures[0].Reason != pathTooLongFileReason {
		t.Fatalf("失败项=%+v", result.Failures)
	}
}

func TestValidateMonitorBranchesRejectsTaskRoot(t *testing.T) {
	task := &domain.StrmTask{Path: "/云影音"}
	broken := &domain.StrmBranch{
		ParentID:      "",
		Path:          "",
		RelativePath:  "",
		BranchType:    domain.StrmBranchTypeTemporary,
		RetentionDays: 90,
	}
	if err := validateMonitorBranches(task, []*domain.StrmBranch{broken}); err == nil {
		t.Fatal("指向任务根目录的临时监控分支应被拒绝")
	}

	valid := &domain.StrmBranch{
		ParentID:     "movie-id",
		Path:         "/云影音/电影",
		RelativePath: "电影",
		BranchType:   domain.StrmBranchTypeTemporary,
	}
	if err := validateMonitorBranches(task, []*domain.StrmBranch{valid}); err != nil {
		t.Fatalf("有效监控分支不应被拒绝：%v", err)
	}
}

func TestIsStrmUnderSkippedRootSkipProtectsWholeTaskTree(t *testing.T) {
	skipped := map[string]struct{}{"": {}}
	taskFolder := "任务"

	cases := []struct {
		name string
		rel  string
		want bool
	}{
		{name: "root file", rel: "任务/影片.strm", want: true},
		{name: "nested file", rel: "任务/电视剧/Season 1/第01集.strm", want: true},
		{name: "other task", rel: "别的任务/影片.strm", want: false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := isStrmUnderSkipped(tc.rel, taskFolder, skipped); got != tc.want {
				t.Fatalf("isStrmUnderSkipped(%q)=%v, want %v", tc.rel, got, tc.want)
			}
		})
	}
}

func TestCleanupMissingRemoteChildDirsPreservesUnmanagedFiles(t *testing.T) {
	root := t.TempDir()
	localDir := filepath.Join(root, "任务", "电视剧", "Season 1")
	if err := os.MkdirAll(filepath.Join(localDir, "extras"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(localDir, "E01.strm"), ownedTestSTRM("E01.mkv"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(localDir, "poster.jpg"), []byte("poster"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(localDir, "extras", "E02.strm"), ownedTestSTRM("E02.mkv"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(localDir, "extras", "note.txt"), []byte("note"), 0o644); err != nil {
		t.Fatal(err)
	}

	scopes := []cleanupScope{{relDirs: []string{"电视剧", "Season 1"}}}
	removed, err := applyTestCleanup(t, root, "任务", scopes, nil, nil, map[string]map[string]struct{}{
		dirKey([]string{"电视剧"}): {},
	}, nil)
	if err != nil {
		t.Fatalf("cleanupMissingRemoteChildDirs() error = %v", err)
	}
	if removed != 2 {
		t.Fatalf("removed = %d, want 2 strm files", removed)
	}
	if _, err := os.Stat(filepath.Join(localDir, "extras", "note.txt")); err != nil {
		t.Fatalf("无关文件应保留：%v", err)
	}
}

func TestScanTaskCleansScrapedArtworkWithRemovedShow(t *testing.T) {
	for _, tc := range []struct {
		name                        string
		enhanced, incomplete        bool
		keepSeason, keepForeignSTRM bool
	}{
		{name: "普通同步删除整部剧"},
		{name: "115 增强同步删除整部剧", enhanced: true},
		{name: "115 清单异常保留旧剧", enhanced: true, incomplete: true},
		{name: "还有另一季时保留剧集海报", keepSeason: true},
		{name: "仍有第三方 STRM 时保留剧集海报", keepForeignSTRM: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			output := filepath.Join(root, "任务")
			show := filepath.Join(output, "电视剧", "旧剧")
			episode := filepath.Join(show, "Season 01", "旧剧 S01E01.strm")
			paths := map[string][]byte{
				episode: ownedTestSTRM("旧剧 S01E01.mkv"),
			}
			for _, name := range []string{
				"tvshow.nfo", "poster.jpg", "fanart.jpg", "clearlogo.png",
				"season01-poster.jpg", "season-specials-poster.jpg", ScrapePendingMarkerName, ScrapeCompleteMarkerName,
				"Season 01/season.nfo", "Season 01/poster.jpg", "Season 01/旧剧 S01E01.nfo", "Season 01/旧剧 S01E01-thumb.jpg",
			} {
				paths[filepath.Join(show, name)] = []byte("刮削产物")
			}
			if tc.keepForeignSTRM {
				paths[filepath.Join(show, "第三方.strm")] = []byte("https://example.test/third-party")
			}
			for path, content := range paths {
				if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, content, 0o644); err != nil {
					t.Fatal(err)
				}
			}

			var drv driver.Driver
			if tc.enhanced {
				fake := &enhancedTestDriver{
					entries:  []driver.FullListEntry{{FileID: "keep", ParentID: "lib", Name: "保留影片.mkv"}},
					dirPaths: map[string]string{"lib": "/库"},
				}
				if tc.incomplete {
					fake.incompleteReason = "模拟清单不完整"
				}
				drv = fake
			} else {
				items := map[string][]domain.FileItem{"lib": {{ID: "keep", Name: "保留影片.mkv"}}}
				if tc.keepSeason {
					items["lib"] = append(items["lib"], domain.FileItem{ID: "tv", Name: "电视剧", IsDir: true})
					items["tv"] = []domain.FileItem{{ID: "show", Name: "旧剧", IsDir: true}}
					items["show"] = []domain.FileItem{{ID: "season", Name: "Season 02", IsDir: true}}
					items["season"] = []domain.FileItem{{ID: "e02", Name: "旧剧 S02E01.mkv"}}
				}
				drv = &metadataTestDriver{items: items}
			}
			task := &domain.StrmTask{
				ID: 1, AccountID: 1, ParentID: "lib", Path: "/库", Recursive: true,
				ScanMode: domain.StrmScanModeFullSync, Extensions: "mkv", OutputFolder: "任务",
			}
			recorded := make(map[string]domain.StrmRunEntry)
			res, err := ScanTask(t.Context(), task, ScanDeps{
				Files:    file.NewService(driverexec.New(metadataTestProvider{drv: drv}, nil), nil, nil, nil, nil, nil),
				DirCache: newMemDirCache(), StrmDir: root, Token: scannerTestToken,
				Settings:     ScanSettings{Tool115TreeEnabled: tc.enhanced},
				recordChange: func(entry domain.StrmRunEntry) { recorded[entry.Path] = entry },
			}, domain.StrmRunModeAuto)
			if err != nil || res.Protected != tc.incomplete {
				t.Fatalf("扫描结果=%+v，错误=%v", res, err)
			}
			if tc.incomplete {
				if len(recorded) != 1 || recorded["任务/保留影片.strm"].Action != domain.StrmRunCreated {
					t.Fatalf("清单不完整时仅应记录实际生成的文件：%+v", recorded)
				}
				for path := range paths {
					if _, err := os.Stat(path); err != nil {
						t.Fatalf("保护状态应保留 %s：%v", path, err)
					}
				}
				return
			}
			if _, err := os.Stat(filepath.Dir(episode)); !os.IsNotExist(err) || res.RemovedCount != 1 {
				t.Fatalf("旧季目录应清除，扫描结果=%+v，检查=%v", res, err)
			}
			if recorded["任务/电视剧/旧剧/Season 01/旧剧 S01E01.strm"].Kind != "strm" ||
				recorded["任务/电视剧/旧剧/Season 01/旧剧 S01E01-thumb.jpg"].Kind != "metadata" {
				t.Fatalf("应分别记录已清理的 STRM 和元数据：%+v", recorded)
			}
			if tc.keepSeason || tc.keepForeignSTRM {
				if _, err := os.Stat(filepath.Join(show, "poster.jpg")); err != nil {
					t.Fatalf("仍有 STRM 的剧集应保留共用海报：%v", err)
				}
			} else if _, err := os.Stat(show); !os.IsNotExist(err) {
				t.Fatalf("整部剧的目录和刮削产物应清除：%v", err)
			}
			if _, err := os.Stat(filepath.Join(output, "保留影片.strm")); err != nil {
				t.Fatalf("其他影片应保留：%v", err)
			}
		})
	}
}

func TestLocalChildDirsWithStrmFindsNestedChildSubtrees(t *testing.T) {
	root := t.TempDir()
	base := filepath.Join(root, "任务", "电视剧")
	if err := os.MkdirAll(filepath.Join(base, "Season 1", "extras"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(base, "Season 2"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(base, "Season 1", "extras", "E01.strm"), []byte("https://example.test/E01"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(base, "Season 2", "E01.strm"), []byte("https://example.test/S02E01"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(base, "poster.strm"), []byte("https://example.test/poster"), 0o644); err != nil {
		t.Fatal(err)
	}

	got := localChildDirsWithStrm(root, "任务", []string{"电视剧"})
	if len(got) != 2 {
		t.Fatalf("len(got)=%d, want 2", len(got))
	}
	if _, ok := got[SafeName("Season 1")]; !ok {
		t.Fatal("Season 1 应命中本地已有 STRM 的子树集合")
	}
	if _, ok := got[SafeName("Season 2")]; !ok {
		t.Fatal("Season 2 应命中本地已有 STRM 的子树集合")
	}
	if _, ok := got[SafeName("poster.strm")]; ok {
		t.Fatal("父目录直下的 STRM 文件不应被误判成子目录")
	}
}

// TestCleanupProtectReason 覆盖清理范围级空保护与明确删除放行。
func newCleanupScan(root string, remote []domain.FileItem) (*domain.StrmTask, ScanDeps) {
	drv := &metadataTestDriver{items: map[string][]domain.FileItem{"library": remote}}
	files := file.NewService(driverexec.New(metadataTestProvider{drv: drv}, nil), nil, nil, nil, nil, nil)
	task := &domain.StrmTask{
		ID:           1,
		AccountID:    1,
		ParentID:     "library",
		Recursive:    true,
		ScanMode:     domain.StrmScanModeIncrementalUpdate,
		Extensions:   "mkv",
		OutputFolder: "任务",
	}
	return task, ScanDeps{Files: files, StrmDir: root, Token: scannerTestToken}
}

func TestScanTaskAllowsExplicitDirectoryDeletionAfterNonEmptyListing(t *testing.T) {
	checkSmallCleanup(t, "已消失目录/a.strm", "已消失目录")
}

func TestScanTaskStillAllowsNormalSmallCleanup(t *testing.T) {
	checkSmallCleanup(t, "stale.strm", "stale.strm")
}

func checkSmallCleanup(t *testing.T, staleFile, removedPath string) {
	t.Helper()
	root := t.TempDir()
	for _, rel := range []string{"keep.strm", staleFile} {
		full := filepath.Join(root, "任务", rel)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, ownedTestSTRM(filepath.Base(full)), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	task, deps := newCleanupScan(root, []domain.FileItem{{ID: "keep-id", Name: "keep.mkv", Size: 1 << 20}})
	result, err := ScanTask(t.Context(), task, deps, domain.StrmRunModeAuto)
	if err != nil || result.Protected || result.RemovedCount != 1 {
		t.Fatalf("应只清理一个过期 STRM：%+v，%v", result, err)
	}
	if _, err := os.Stat(filepath.Join(root, "任务", removedPath)); !os.IsNotExist(err) {
		t.Fatalf("应删除 %s，实际错误：%v", removedPath, err)
	}
	if _, err := os.Stat(filepath.Join(root, "任务", "keep.strm")); err != nil {
		t.Fatalf("远端仍存在的 STRM 应保留：%v", err)
	}
}

func TestNonRecursiveTaskPreservesSubtreeWithEnhancedSwitch(t *testing.T) {
	for _, enhanced := range []bool{false, true} {
		t.Run(fmt.Sprint(enhanced), func(t *testing.T) {
			root := t.TempDir()
			child := filepath.Join(root, "任务", "子目录")
			if err := os.MkdirAll(child, 0o755); err != nil {
				t.Fatal(err)
			}
			staleChild := filepath.Join(child, "保留.strm")
			if err := os.WriteFile(staleChild, ownedTestSTRM("保留.mkv"), 0o644); err != nil {
				t.Fatal(err)
			}
			drv := newMetadataSubdirectoryDriver(t)
			drv.entries = []driver.FullListEntry{{FileID: "nested", ParentID: "subs", Name: "额外.mkv"}}
			drv.items["library"] = []domain.FileItem{
				{ID: "root-media", Name: "入口.mkv"},
				{ID: "subs", Name: "子目录", IsDir: true},
			}
			task := &domain.StrmTask{ID: 1, AccountID: 1, ParentID: "library", Path: "/库", ScanMode: domain.StrmScanModeIncrementalUpdate, Extensions: "mkv", OutputFolder: "任务"}
			res, err := ScanTask(t.Context(), task, ScanDeps{
				Files:    file.NewService(driverexec.New(metadataTestProvider{drv: drv}, nil), nil, nil, nil, nil, nil),
				DirCache: newMemDirCache(), StrmDir: root, Token: scannerTestToken,
				Settings: ScanSettings{Tool115TreeEnabled: enhanced},
			}, domain.StrmRunModeAuto)
			if err != nil || res.GeneratedCount != 1 || res.RemovedCount != 0 || drv.listCalls["subs"] > 0 {
				t.Fatalf("非递归应只处理直接文件：%+v，列表调用=%v，错误=%v", res, drv.listCalls, err)
			}
			if _, err := os.Stat(staleChild); err != nil {
				t.Fatalf("未扫描子目录的 STRM 应保留：%v", err)
			}
		})
	}
}

func TestScanTaskKeepsThirdPartyAndOtherAccountFiles(t *testing.T) {
	root := t.TempDir()
	output := filepath.Join(root, "任务")
	if err := os.MkdirAll(filepath.Join(output, "已消失目录"), 0o755); err != nil {
		t.Fatal(err)
	}
	foreign := "https://example.test/film"
	keep := map[string]string{
		"同名.strm":         foreign,
		"已消失目录/手工.strm":   foreign,
		"已消失目录/手工.nfo":    "本地附件",
		"已消失目录/其他账号.strm": BuildPlayURL("", 2, "f", "other.mkv", scannerTestToken, false, nil),
		"已消失目录/其他实例.strm": BuildPlayURL("", 1, "f", "other.mkv", "different-token", false, nil),
	}
	for name, content := range keep {
		if err := os.WriteFile(filepath.Join(output, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(output, "已消失目录", "本任务.strm"), ownedTestSTRM("old.mkv"), 0o644); err != nil {
		t.Fatal(err)
	}
	drv := &metadataTestDriver{items: map[string][]domain.FileItem{"library": {{ID: "f", Name: "同名.mkv"}}}}
	task := &domain.StrmTask{ID: 1, AccountID: 1, ParentID: "library", Recursive: true, ScanMode: domain.StrmScanModeFullSync, Extensions: "mkv", OutputFolder: "任务"}
	res, err := ScanTask(t.Context(), task, ScanDeps{
		Files:   file.NewService(driverexec.New(metadataTestProvider{drv: drv}, nil), nil, nil, nil, nil, nil),
		StrmDir: root, Token: scannerTestToken,
	}, domain.StrmRunModeFull)
	if err != nil || res.RemovedCount != 1 || res.UpdatedCount != 0 || res.Protected {
		t.Fatalf("仅应清理归属明确的旧 STRM：%+v, %v", res, err)
	}
	for name, content := range keep {
		got, err := os.ReadFile(filepath.Join(output, name))
		if err != nil || string(got) != content {
			t.Fatalf("第三方文件 %s 应原样保留：%q, %v", name, got, err)
		}
	}
}

type safetyBranchRepo struct {
	branches []*domain.StrmBranch
	deleted  []int64
}

func (r *safetyBranchRepo) Create(context.Context, *domain.StrmBranch) (int64, error) {
	return 0, nil
}
func (r *safetyBranchRepo) Update(context.Context, *domain.StrmBranch) error { return nil }
func (r *safetyBranchRepo) Delete(_ context.Context, id int64) error {
	r.deleted = append(r.deleted, id)
	return nil
}
func (r *safetyBranchRepo) Get(context.Context, int64) (*domain.StrmBranch, error) {
	return nil, fmt.Errorf("not implemented")
}
func (r *safetyBranchRepo) ListByTask(context.Context, int64) ([]*domain.StrmBranch, error) {
	return r.branches, nil
}
func (r *safetyBranchRepo) DeleteExpired(context.Context, int64) (int, error) { return 0, nil }

func TestManualBranchAllowsEmptyBaseCleanup(t *testing.T) {
	checkMissingBranchCleanup(t, domain.StrmRunModeBranch, []domain.FileItem{})
}

func TestMovedBranchDoesNotScanOldIDOrRemoveLocalFiles(t *testing.T) {
	for _, typ := range []string{domain.StrmBranchTypeBase, domain.StrmBranchTypeTemporary} {
		t.Run(typ, func(t *testing.T) {
			root := t.TempDir()
			local := filepath.Join(root, "任务", "新片", "原片.strm")
			if err := os.MkdirAll(filepath.Dir(local), 0755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(local, ownedTestSTRM("原片.mkv"), 0644); err != nil {
				t.Fatal(err)
			}
			repo := &safetyBranchRepo{branches: []*domain.StrmBranch{{ID: 1, AccountID: 1, ParentID: "moved", Path: "/影视/新片", RelativePath: "新片", BranchType: typ, Recursive: true}}}
			drv := &metadataTestDriver{listCalls: map[string]int{}, items: map[string][]domain.FileItem{"659": {{ID: "other", Name: "其他", IsDir: true}}, "moved": {{ID: "film", Name: "范围外.mkv"}}}}
			c := cache.NewService(cache.Options{})
			defer c.Close()
			c.Set(cache.DirKey(1, "659"), cache.DirList{{ID: "moved", Name: "新片", IsDir: true}}, time.Hour)
			files := file.NewService(driverexec.New(metadataTestProvider{drv: drv}, nil), c, nil, nil, nil, nil)
			if old, err := files.List(t.Context(), 1, "659", false); err != nil || len(old) != 1 || old[0].ID != "moved" || drv.listCalls["659"] != 0 {
				t.Fatalf("预置旧缓存未命中：%v，%v", old, err)
			}
			task := &domain.StrmTask{ID: 1, AccountID: 1, Path: "/影视", ParentID: "659", Recursive: true, OutputFolder: "任务", Extensions: "mkv", ScanMode: domain.StrmScanModeIncrementalUpdate}
			res, err := ScanTask(t.Context(), task, ScanDeps{Files: files, Branches: repo, StrmDir: root, Token: scannerTestToken}, domain.StrmRunModeBranch)
			if err != nil || len(res.Failures) != 1 || drv.listCalls["659"] != 1 || drv.listCalls["moved"] != 0 || res.GeneratedCount != 0 || len(repo.deleted) != 0 {
				t.Fatalf("失效分支应提示并跳过：请求 %v，删除 %v，结果 %+v，错误 %v", drv.listCalls, repo.deleted, res, err)
			}
			if _, err := os.Stat(local); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestAutoBranchDeletesMissingBranchAfterNonEmptyBaseListing(t *testing.T) {
	checkMissingBranchCleanup(t, domain.StrmRunModeAuto, []domain.FileItem{{ID: "readme-id", Name: "说明.txt", Size: 128}})
}

func checkMissingBranchCleanup(t *testing.T, mode string, baseItems []domain.FileItem) {
	t.Helper()
	root := t.TempDir()
	localDir := filepath.Join(root, "任务", "电影")
	if err := os.MkdirAll(localDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(localDir, "a.strm"), ownedTestSTRM("a.mkv"), 0o644); err != nil {
		t.Fatal(err)
	}

	repo := &safetyBranchRepo{branches: []*domain.StrmBranch{
		{ID: 1, TaskID: 1, ParentID: "base-id", Path: "/云影音", BranchType: domain.StrmBranchTypeBase},
		{ID: 2, TaskID: 1, ParentID: "movie-id", Path: "/云影音/电影", RelativePath: "电影", Recursive: true, BranchType: domain.StrmBranchTypeTemporary},
	}}
	drv := &metadataTestDriver{items: map[string][]domain.FileItem{"base-id": baseItems}}
	files := file.NewService(driverexec.New(metadataTestProvider{drv: drv}, nil), nil, nil, nil, nil, nil)
	task := &domain.StrmTask{
		ID:        1,
		AccountID: 1,
		Path:      "/云影音", ParentID: "base-id",
		BranchCheckEnabled: true,
		ScanMode:           domain.StrmScanModeIncrementalUpdate,
		Extensions:         "mkv",
		OutputFolder:       "任务",
	}

	result, err := ScanTask(t.Context(), task, ScanDeps{Files: files, Branches: repo, StrmDir: root, Token: scannerTestToken}, mode)
	if err != nil {
		t.Fatal(err)
	}
	if result.Protected {
		t.Fatalf("小规模且明确消失的分支不应触发保护：%+v", result)
	}
	if len(repo.deleted) != 1 || repo.deleted[0] != 2 {
		t.Fatalf("安全检查通过后应删除消失分支记录：deleted=%v", repo.deleted)
	}
	if _, err := os.Stat(localDir); !os.IsNotExist(err) {
		t.Fatalf("消失分支的本地目录应被同步删除，stat err=%v", err)
	}
}

// TestScanTaskManualAllowsEmptyCleanup 手动执行（全部/分支执行）视为用户确认：
// 即使远端识别 0 也放行清理，本地 STRM 正常删除，不触发保护。
func TestScanTaskManualAllowsEmptyCleanup(t *testing.T) {
	root := t.TempDir()
	localFile := filepath.Join(root, "任务", "影片.strm")
	if err := os.MkdirAll(filepath.Dir(localFile), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(localFile, ownedTestSTRM("影片.mkv"), 0o644); err != nil {
		t.Fatal(err)
	}

	task, deps := newCleanupScan(root, []domain.FileItem{})
	result, err := ScanTask(t.Context(), task, deps, domain.StrmRunModeFull)
	if err != nil {
		t.Fatal(err)
	}
	if result.Protected {
		t.Fatalf("手动执行应视为确认、放行清理：%+v", result)
	}
	if _, err := os.Stat(localFile); !os.IsNotExist(err) {
		t.Fatalf("手动执行应删除本地 STRM，stat err=%v", err)
	}
}

func TestCleanupProtectReasonScale(t *testing.T) {
	for _, tc := range []struct {
		name               string
		stale, total, dirs int
		block              bool
	}{
		{"小规模放行", 19, 19, 1, false},
		{"比例达到一半", 20, 40, 0, true},
		{"比例小于一半", 20, 41, 0, false},
		{"STRM 达绝对阈值", strmDeleteThreshold, strmDeleteThreshold * 10, 0, true},
		{"目录达绝对阈值", 20, 1000, dirDeleteThreshold, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			plan := scanCleanupPlan{total: tc.total, staleDirs: tc.dirs, stale: make(map[string]string)}
			for i := range tc.stale {
				plan.stale[fmt.Sprint(i)] = "任务"
			}
			if got := plan.protectReason(); (got != "") != tc.block {
				t.Fatalf("保护结果=%q，期望拦截=%v", got, tc.block)
			}
		})
	}
}

// TestCollectCleanupImpact 统计待删 STRM（跨范围去重）与待删顶层目录数。
func TestCollectCleanupImpact(t *testing.T) {
	root := t.TempDir()
	write := func(rel string) {
		full := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, ownedTestSTRM(filepath.Base(rel)), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("任务/电影/a.strm")
	write("任务/电影/b.strm")
	write("任务/电视剧/c.strm")
	scopes := []cleanupScope{
		{relDirs: []string{"电影"}, recursive: true},
		{relDirs: []string{"电视剧"}, recursive: true},
		{relDirs: []string{"电影"}, recursive: true}, // 重叠范围不应重复统计
	}
	seen := map[string]struct{}{"任务/电影/a.strm": {}}
	remoteChildren := map[string]map[string]struct{}{
		dirKey(nil): {SafeName("电视剧"): {}},
	}
	imp, err := scanCleanup(t.Context(), root, "任务", scopes, seen, nil, remoteChildren, testCleanupOwnership.owns, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(imp.stale) != 2 {
		t.Fatalf("待删 STRM 应去重为 2，实际 %d", len(imp.stale))
	}
	if imp.staleDirs != 1 {
		t.Fatalf("待删顶层目录应为 1（电影），实际 %d", imp.staleDirs)
	}
}

func prepareLargeCleanup(t *testing.T) (*domain.StrmTask, ScanDeps) {
	t.Helper()
	root := t.TempDir()
	outDir := filepath.Join(root, "任务")
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < int(strmDeleteThreshold)+1; i++ {
		if err := os.WriteFile(filepath.Join(outDir, fmt.Sprintf("f%04d.strm", i)), ownedTestSTRM(fmt.Sprintf("f%04d.mkv", i)), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return newCleanupScan(root, []domain.FileItem{})
}

func TestScanTaskProtectsLargeEmptyCleanup(t *testing.T) {
	task, deps := prepareLargeCleanup(t)
	var protected int
	deps.recordChange = func(entry domain.StrmRunEntry) {
		if entry.Action != domain.StrmRunProtected || entry.Kind != "strm" {
			t.Errorf("保护时不能记为实际操作：%+v", entry)
		}
		protected++
	}
	result, err := ScanTask(t.Context(), task, deps, domain.StrmRunModeAuto)
	if err != nil {
		t.Fatal(err)
	}
	if !result.Protected {
		t.Fatal("大批量空结果应触发规模保护")
	}
	if result.RemovedCount != 0 {
		t.Fatalf("保护时应零删除，实际 %d", result.RemovedCount)
	}
	if protected != strmDeleteThreshold+1 {
		t.Fatalf("保护清单应包含所有候选，实际 %d", protected)
	}
	if _, err := os.Stat(filepath.Join(deps.StrmDir, task.OutputFolder, "f0000.strm")); err != nil {
		t.Fatalf("保护时本地 STRM 应保留：%v", err)
	}
}

// TestScanTaskManualAllowsLargeCleanup 手动执行视为确认：大批量清理放行。
func TestScanTaskManualAllowsLargeCleanup(t *testing.T) {
	task, deps := prepareLargeCleanup(t)
	result, err := ScanTask(t.Context(), task, deps, domain.StrmRunModeFull)
	if err != nil {
		t.Fatal(err)
	}
	if result.Protected {
		t.Fatalf("手动执行应放行大批量清理：%+v", result)
	}
	if _, err := os.Stat(filepath.Join(deps.StrmDir, task.OutputFolder, "f0000.strm")); !os.IsNotExist(err) {
		t.Fatalf("手动执行应删除本地 STRM，stat err=%v", err)
	}
}

func TestOversizedPathFailureUsesUTF8BytesAndDirectoryPrefix(t *testing.T) {
	t.Parallel()

	longDir := strings.Repeat("界", 86) // 258 字节
	relPath := filepath.Join("任务", longDir, "第01集.strm")
	gotPath, gotReason, oversized := oversizedPathFailure(relPath, false)
	if !oversized {
		t.Fatal("超长中文目录应按 UTF-8 字节数识别")
	}
	wantPath := filepath.Join("任务", longDir)
	if gotPath != wantPath {
		t.Fatalf("失败路径=%q，期望=%q", gotPath, wantPath)
	}
	if gotReason != pathTooLongDirReason {
		t.Fatalf("失败原因=%q，期望=%q", gotReason, pathTooLongDirReason)
	}
}

func TestPathComponentLimitAllowsExactly255Bytes(t *testing.T) {
	t.Parallel()

	allowed := strings.Repeat("a", 250) + ".strm"
	if pathHasOversizedComponent(filepath.Join("任务", allowed)) {
		t.Fatal("恰好 255 字节的文件名应允许")
	}
	tooLong := strings.Repeat("a", 251) + ".strm"
	if !pathHasOversizedComponent(filepath.Join("任务", tooLong)) {
		t.Fatal("256 字节的文件名应识别为超限")
	}
}

func TestFailureCollectorDeduplicatesOversizedDirectory(t *testing.T) {
	t.Parallel()

	longDir := strings.Repeat("长", 86)
	failures := NewFailureCollector()
	for _, name := range []string{"第01集.strm", "第02集.strm", "海报.jpg"} {
		kind := ScanFailureStrm
		if strings.HasSuffix(name, ".jpg") {
			kind = ScanFailureMetadata
		}
		addOversizedPathFailure(failures, kind, filepath.Join("任务", longDir, name), false)
	}

	items := failures.Items()
	if len(items) != 2 {
		t.Fatalf("相同超长目录应按类型各汇总一项，实际=%d：%v", len(items), items)
	}
	if items[0].Path != filepath.ToSlash(filepath.Join("任务", longDir)) {
		t.Fatalf("STRM 汇总路径=%q", items[0].Path)
	}
	if items[1].Kind != ScanFailureMetadata {
		t.Fatalf("第二项类型=%q，期望 metadata", items[1].Kind)
	}
}

func TestCleanupFunctionsIgnoreOversizedDirectory(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	longDir := strings.Repeat("超", 86)
	failures := NewFailureCollector()

	removed, err := applyTestCleanup(t, root, "任务", []cleanupScope{{relDirs: []string{longDir}, recursive: true}}, nil, nil, nil, failures)
	if err != nil {
		t.Fatalf("全量清理不应因超长目录失败：%v", err)
	}
	if removed != 0 {
		t.Fatalf("删除数=%d，期望=0", removed)
	}
	if failures.Len() != 1 {
		t.Fatalf("超长清理目录应记录一次，实际=%d", failures.Len())
	}

}

func TestMigrateLegacyISOIgnoresOversizedPath(t *testing.T) {
	t.Parallel()

	longDir := strings.Repeat("长", 86)
	writer := strmFileWriter{root: t.TempDir(), outputDir: "任务", isoFilename: true, migrateISO: true, owners: testCleanupOwnership}
	plan, err := writer.plan(mediaCandidate{fileID: "file-id", fileName: "影片.iso", relDirs: []string{longDir}})
	if err != nil || plan.action != strmFileTooLong || plan.pending() {
		t.Fatalf("超长路径应在访问文件前跳过：%+v，错误=%v", plan, err)
	}
}

func TestPendingMetadataRecordsOversizedDirectoryOnce(t *testing.T) {
	t.Parallel()

	longDir := strings.Repeat("长", 86)
	items := []metadataItem{
		{relPath: filepath.Join("任务", longDir, "poster.jpg")},
		{relPath: filepath.Join("任务", longDir, "movie.nfo")},
	}
	failures := NewFailureCollector()
	if got := pendingMetadataItems(t.TempDir(), items, failures); len(got) != 0 {
		t.Fatalf("超长元数据不应进入下载队列：%v", got)
	}
	if failures.Len() != 1 {
		t.Fatalf("同一超长元数据目录应汇总一次，实际=%d", failures.Len())
	}
	if got := failures.Items()[0]; got.Kind != ScanFailureMetadata || got.Reason != pathTooLongDirReason {
		t.Fatalf("元数据失败项=%+v", got)
	}
}

func TestClassifyScanFileSharedRules(t *testing.T) {
	exts := map[string]struct{}{"mkv": {}}
	metaExts := map[string]struct{}{"nfo": {}}
	relDirs := []string{"电视剧", "Season 1"}

	t.Run("media file", func(t *testing.T) {
		got := classifyScanFile("video-1", "第01集.mkv", "任务", 128, relDirs, exts, metaExts, 64, 1024, true)
		if !got.hasMedia || got.hasMetadata {
			t.Fatalf("媒体文件分类错误: %+v", got)
		}
		if got.media.fileID != "video-1" || got.media.fileName != "第01集.mkv" {
			t.Fatalf("媒体文件信息错误: %+v", got.media)
		}
	})

	t.Run("metadata file", func(t *testing.T) {
		got := classifyScanFile("meta-1", "tvshow.nfo", "任务", 32, relDirs, exts, metaExts, 64, 1024, true)
		if got.hasMedia || !got.hasMetadata {
			t.Fatalf("元数据文件分类错误: %+v", got)
		}
		if got.metadata.relPath == "" || got.metadata.fileName != "tvshow.nfo" {
			t.Fatalf("元数据文件信息错误: %+v", got.metadata)
		}
	})

	t.Run("small media filtered", func(t *testing.T) {
		got := classifyScanFile("video-2", "第02集.mkv", "任务", 32, relDirs, exts, metaExts, 64, 1024, true)
		if got.hasMedia || got.hasMetadata {
			t.Fatalf("小媒体文件应被过滤: %+v", got)
		}
	})

	t.Run("large metadata filtered", func(t *testing.T) {
		got := classifyScanFile("meta-2", "movie.nfo", "任务", 2048, relDirs, exts, metaExts, 64, 1024, true)
		if got.hasMedia || got.hasMetadata {
			t.Fatalf("过大元数据文件应被过滤: %+v", got)
		}
	})

	t.Run("metadata sync disabled", func(t *testing.T) {
		got := classifyScanFile("meta-3", "movie.nfo", "任务", 32, relDirs, exts, metaExts, 64, 1024, false)
		if got.hasMedia || got.hasMetadata {
			t.Fatalf("关闭元数据同步后应忽略 nfo: %+v", got)
		}
	})
}

func TestCleanupScopedStaleFilesRemovesSameStemSidecarsOnly(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	dir := filepath.Join(root, "任务", "电影")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	keepStrm := filepath.Join(dir, "保留.strm")
	staleStrm := filepath.Join(dir, "过期.strm")
	staleNFO := filepath.Join(dir, "过期.nfo")
	stalePoster := filepath.Join(dir, "过期-poster.jpg")
	staleThumb := filepath.Join(dir, "过期-thumb.jpg")
	folderNFO := filepath.Join(dir, "tvshow.nfo")
	folderPoster := filepath.Join(dir, "poster.jpg")
	keepNFO := filepath.Join(dir, "保留.nfo")
	for _, p := range []string{keepStrm, staleStrm, staleNFO, stalePoster, staleThumb, folderNFO, folderPoster, keepNFO} {
		if err := os.WriteFile(p, ownedTestSTRM(filepath.Base(p)), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	seen := map[string]struct{}{
		"任务/电影/保留.strm": {},
	}
	removed, err := applyTestCleanup(t, root, "任务", []cleanupScope{{recursive: true}}, seen, nil, nil, NewFailureCollector())
	if err != nil {
		t.Fatal(err)
	}
	if removed != 1 {
		t.Fatalf("removed=%d want 1", removed)
	}
	for _, p := range []string{staleStrm, staleNFO, stalePoster, staleThumb} {
		if _, err := os.Stat(p); !os.IsNotExist(err) {
			t.Fatalf("%s 应被删除", filepath.Base(p))
		}
	}
	for _, p := range []string{keepStrm, keepNFO, folderNFO, folderPoster} {
		if _, err := os.Stat(p); err != nil {
			t.Fatalf("%s 应保留: %v", filepath.Base(p), err)
		}
	}
}

func TestCleanupMovedMediaSidecars(t *testing.T) {
	for _, keepVersion := range []bool{false, true} {
		t.Run(map[bool]string{false: "移走后删除空目录", true: "保留其他版本字幕"}[keepVersion], func(t *testing.T) {
			root := t.TempDir()
			dir := filepath.Join(root, "任务", "旧目录")
			if err := os.MkdirAll(dir, 0o755); err != nil {
				t.Fatal(err)
			}
			names := []string{"影片.strm", "影片-fanart.JPG", "影片.ass", "影片.zh-Hans.ass", "影片.en.forced.srt", "影片.idx", "影片.sub"}
			names = append(names, "poster.jpg", "fanart.jpg", "movie.nfo")
			seen := map[string]struct{}{}
			if keepVersion {
				names = append(names, "影片.加长版.strm", "影片.加长版.zh.ass")
				seen["任务/旧目录/影片.加长版.strm"] = struct{}{}
			}
			for _, name := range names {
				if err := os.WriteFile(filepath.Join(dir, name), ownedTestSTRM(name), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			n, err := applyTestCleanup(t, root, "任务", []cleanupScope{{recursive: true}}, seen, nil, nil, NewFailureCollector())
			if err != nil || n != 1 {
				t.Fatalf("清理结果 %d, %v", n, err)
			}
			if !keepVersion {
				if _, err := os.Stat(dir); !os.IsNotExist(err) {
					t.Fatalf("旧目录仍然存在: %v", err)
				}
			} else {
				entries, err := os.ReadDir(dir)
				if err != nil || len(entries) != 5 {
					t.Fatalf("应只保留另一版本及共用海报: %v, %v", entries, err)
				}
			}
		})
	}
}

const scannerTestToken = "scanner-test-token"

var testCleanupOwnership = scanOwnership{accountID: 1, parentID: "library", token: scannerTestToken}

func ownedTestSTRM(name string) []byte {
	return []byte(BuildPlayURL("https://litepan.test", 1, name, name, scannerTestToken, false, nil))
}

func applyTestCleanup(t *testing.T, root, folder string, scopes []cleanupScope, seen, skipped map[string]struct{}, remoteChildren map[string]map[string]struct{}, failures *FailureCollector) (int64, error) {
	t.Helper()
	plan, err := scanCleanup(t.Context(), root, folder, scopes, seen, skipped, remoteChildren, testCleanupOwnership.owns, failures)
	if err != nil {
		return 0, err
	}
	return plan.apply(t.Context(), nil)
}

func TestFullSyncRepairsOwnedSTRMAfterKeyRotation(t *testing.T) {
	svc, st := testService(t)
	ctx := t.Context()
	oldKey, err := svc.EnsureToken(ctx)
	if err != nil {
		t.Fatal(err)
	}
	middleKey := "second-test-key"
	newKey := "current-test-key"
	for _, key := range []string{middleKey, newKey} {
		if err := svc.settings.Update(ctx, map[string]string{settings.KeyStrmToken: key}); err != nil {
			t.Fatal(err)
		}
	}
	if ok, err := svc.MatchToken(ctx, oldKey); ok || err != nil {
		t.Fatalf("旧 Key 不应通过播放认证：匹配=%v，错误=%v", ok, err)
	}
	reloaded, err := settings.New(ctx, st.Configs)
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	output := filepath.Join(root, "任务")
	if err := os.MkdirAll(output, 0o755); err != nil {
		t.Fatal(err)
	}
	var items []domain.FileItem
	for _, tc := range []struct {
		name, localID, remoteID, key string
		repair                       bool
	}{
		{"早期旧的", "first", "first", oldKey, true},
		{"最近旧的", "second", "second", middleKey, true},
		{"其他实例", "foreign", "foreign", "another-instance", false},
		{"旧钥匙但文件不同", "old-other-file", "same-name-now", oldKey, false},
	} {
		source := tc.name + ".mkv"
		items = append(items, domain.FileItem{ID: tc.remoteID, Name: source})
		path := filepath.Join(output, tc.name+".strm")
		content := BuildPlayURL("", 1, tc.localID, source, tc.key, false, nil)
		if err := os.WriteFile(path, []byte(content+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			if tc.repair {
				content = BuildPlayURL("", 1, tc.remoteID, source, newKey, false, nil)
			}
			data, err := os.ReadFile(path)
			if err != nil || string(data) != content+"\n" {
				t.Errorf("%s 处理异常：%v", tc.name, err)
			}
		})
	}
	drv := &metadataTestDriver{items: map[string][]domain.FileItem{"lib": items}}
	task := &domain.StrmTask{ID: 1, AccountID: 1, ParentID: "lib", Recursive: true, ScanMode: domain.StrmScanModeFullSync, Extensions: "mkv", OutputFolder: "任务"}
	out, err := ScanTask(ctx, task, ScanDeps{
		Files:   file.NewService(driverexec.New(metadataTestProvider{drv: drv}, nil), nil, nil, nil, nil, nil),
		StrmDir: root, Token: newKey, isRetiredToken: reloaded.IsRetiredStrmToken,
	}, domain.StrmRunModeFull)
	if err != nil || out.UpdatedCount != 2 || len(out.Failures) != 2 {
		t.Fatalf("只应修复已确认的两个旧链接：%+v，%v", out, err)
	}
}
