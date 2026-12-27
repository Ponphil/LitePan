package strm

import (
	"context"
	"litepan/internal/core/driverexec"
	"litepan/internal/driver"
	"litepan/internal/file"
	"litepan/internal/playback"
	"litepan/internal/settings"
	"os"
	"path/filepath"
	"testing"
	"time"

	"litepan/internal/domain"
	"litepan/internal/eventbus"
)

// 当前目录命中哪个任务、以及它相对任务根的目录段，必须按「目录段数组」算。
// 显示路径是用 "/" 拼起来的字符串，目录名自带斜杠时和三层目录长得一样，
// 按字符串相减会把一个目录名拆成多层，本地就会建出多层目录。
func TestMatchTaskForCurrentDirectoryUsesDirSegments(t *testing.T) {
	tasks := []*domain.StrmTask{
		{ID: 1, Path: "/库", OutputFolder: "任务"},
		{ID: 2, Path: "/库/电影", OutputFolder: "任务"},
	}

	cases := []struct {
		name    string
		dirs    []string
		wantID  int64
		wantRel []string
	}{
		{"普通目录", []string{"库", "剧集"}, 1, []string{"剧集"}},
		{"名字带斜杠的目录只算一段", []string{"库", "abc/def/ghi"}, 1, []string{"abc/def/ghi"}},
		{"名字带斜杠的目录再进一层", []string{"库", "abc/def/ghi", "Season 1"}, 1, []string{"abc/def/ghi", "Season 1"}},
		{"命中更深的任务", []string{"库", "电影", "2024"}, 2, []string{"2024"}},
		{"不在任何任务下", []string{"别的", "目录"}, 0, nil},
	}
	for _, c := range cases {
		task, rel := matchTaskForCurrentDirectory(tasks, "/"+joinForTest(c.dirs), c.dirs)
		if c.wantID == 0 {
			if task != nil {
				t.Fatalf("%s：不应命中任务，实际命中 %d（rel=%v）", c.name, task.ID, rel)
			}
			continue
		}
		if task == nil || task.ID != c.wantID {
			t.Fatalf("%s：命中任务=%v，期望 %d", c.name, task, c.wantID)
		}
		if len(rel) != len(c.wantRel) {
			t.Fatalf("%s：相对目录=%v，期望 %v", c.name, rel, c.wantRel)
		}
		for i := range rel {
			if rel[i] != c.wantRel[i] {
				t.Fatalf("%s：相对目录=%v，期望 %v", c.name, rel, c.wantRel)
			}
		}
	}
}

// 任务根自己就是「名字带斜杠的目录」时，相对目录必须为空（不能把任务根再算一遍）。
func TestMatchTaskForCurrentDirectoryTaskRootWithSlashName(t *testing.T) {
	tasks := []*domain.StrmTask{{ID: 9, Path: "/库/abc/def/ghi", OutputFolder: "任务"}}
	task, rel := matchTaskForCurrentDirectory(tasks, "/库/abc/def/ghi", []string{"库", "abc/def/ghi"})
	if task == nil || task.ID != 9 {
		t.Fatalf("应命中任务 9，实际 %v", task)
	}
	if len(rel) != 0 {
		t.Fatalf("任务根自身的相对目录应为空，实际 %v", rel)
	}
}

// 旧前端不带目录段数组时，必须退回原来的按显示路径相减，行为不变。
func TestMatchTaskForCurrentDirectoryFallsBackToDisplayPath(t *testing.T) {
	tasks := []*domain.StrmTask{{ID: 1, Path: "/库", OutputFolder: "任务"}}
	task, rel := matchTaskForCurrentDirectory(tasks, "/库/电影", nil)
	if task == nil || task.ID != 1 {
		t.Fatalf("应命中任务 1，实际 %v", task)
	}
	if len(rel) != 1 || rel[0] != "电影" {
		t.Fatalf("相对目录=%v，期望 [电影]", rel)
	}
}

// 端到端：目录名带斜杠时，按需生成的本地目录只能有一层。
func TestPrepareCurrentDirectoryWorkKeepsSingleLocalFolder(t *testing.T) {
	svc, st := testService(t)
	svc.strmDir = t.TempDir()
	ctx := context.Background()
	accountID, err := st.Accounts.Create(ctx, &domain.Account{
		Name: "测试账号", DriverType: "localfs", IsActive: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.StrmTasks.Create(ctx, &domain.StrmTask{
		Name: "云影音", AccountID: accountID, ParentID: "library",
		Path: "/库", OutputFolder: "任务", Status: domain.StrmStatusActive,
	}); err != nil {
		t.Fatal(err)
	}

	work, err := svc.prepareCurrentDirectoryWork(ctx, accountID,
		"/库/abc/def/ghi", []string{"库", "abc/def/ghi"}, nil)
	if err != nil {
		t.Fatalf("准备工作失败: %v", err)
	}
	if work == nil {
		t.Fatal("应命中任务")
	}
	if len(work.relDirs) != 1 || work.relDirs[0] != "abc/def/ghi" {
		t.Fatalf("相对目录=%v，期望 [abc/def/ghi]", work.relDirs)
	}
	got := filepath.ToSlash(localTaskDir(work.root, work.rules.outputRelDir, work.relDirs))
	if filepath.Base(got) != "abc_def_ghi" {
		t.Fatalf("本地目录=%q，期望最后一层是 abc_def_ghi", got)
	}
}

func joinForTest(parts []string) string {
	out := ""
	for i, p := range parts {
		if i > 0 {
			out += "/"
		}
		out += p
	}
	return out
}

func TestCurrentDirectoryAndScanAgreeOnSTRMWrites(t *testing.T) {
	for _, tc := range []struct {
		mode             string
		pending, updated int64
		conflicts        int64
	}{
		{domain.StrmScanModeIncrementalMissing, 3, 2, 0},
		{domain.StrmScanModeIncrementalUpdate, 4, 3, 2},
		{domain.StrmScanModeFullSync, 4, 4, 2},
	} {
		t.Run(tc.mode, func(t *testing.T) {
			svc, st := testService(t)
			ctx := t.Context()
			svc.strmDir = t.TempDir()
			bus := eventbus.New(nil)
			t.Cleanup(func() { _ = bus.Close(context.Background()) })
			svc.bus = bus
			events := make(chan eventbus.StrmUpdated, 1)
			lockFree := make(chan bool, 1)
			svc.secret = []byte("test-strm-signing-key")
			if err := svc.settings.Update(ctx, map[string]string{
				settings.KeyStrmISOFilenameEnabled: "true", settings.KeyStrmSignatureEnabled: "true",
			}); err != nil {
				t.Fatal(err)
			}
			accountID, err := st.Accounts.Create(ctx, &domain.Account{Name: "测试账号", DriverType: "mock", IsActive: true})
			if err != nil {
				t.Fatal(err)
			}
			task := &domain.StrmTask{Name: "任务", AccountID: accountID, ParentID: "library", Path: "/库", OutputFolder: "任务",
				Extensions: "mkv;iso", ScanMode: tc.mode, Status: domain.StrmStatusActive}
			taskID, err := st.StrmTasks.Create(ctx, task)
			if err != nil {
				t.Fatal(err)
			}
			eventbus.Subscribe(bus, func(_ context.Context, event eventbus.StrmUpdated) {
				lockFree <- !svc.IsTaskFileOperationBusy(taskID)
				events <- event
			})
			token, err := svc.ensureToken(ctx)
			if err != nil {
				t.Fatal(err)
			}
			url := func(id, name string) string {
				return BuildPlayURL(svc.scanBaseURL(), accountID, id, name, token, true, svc.secret)
			}
			entries := []CurrentDirectoryEntry{
				{ID: "keep", Name: "正常.mkv"}, {ID: "replace", Name: "换源.mkv"}, {ID: "new", Name: "新片.mkv"},
				{ID: "legacy", Name: "旧命名.ISO"}, {ID: "duplicate", Name: "双命名.ISO"},
				{ID: "foreign", Name: "手动.mkv"}, {ID: "link", Name: "软链接.mkv"},
			}
			oldURL := url("old", "换源.mkv")
			initial := map[string]string{
				"正常.strm": url("keep", "正常.mkv"), "换源.strm": oldURL,
				"旧命名.strm": url("legacy", "旧命名.ISO"),
				"双命名.strm": url("duplicate", "双命名.ISO"), "双命名.ISO.strm": url("duplicate", "双命名.ISO"),
				"手动.strm": "https://example.com/manual.mkv",
			}
			externalFile := filepath.Join(t.TempDir(), "outside.strm")
			externalContent := url("other", "软链接.mkv") + "\n"
			if err := os.WriteFile(externalFile, []byte(externalContent), 0o600); err != nil {
				t.Fatal(err)
			}
			prepare := func(root string) {
				for name, value := range initial {
					if err := WriteStrmFile(root, filepath.Join("任务", name), value); err != nil {
						t.Fatal(err)
					}
				}
				if err := os.Symlink(externalFile, filepath.Join(root, "任务", "软链接.strm")); err != nil {
					t.Fatal(err)
				}
			}
			verify := func(root string) {
				if tc.mode != domain.StrmScanModeIncrementalMissing {
					oldURL = url("replace", "换源.mkv")
				}
				for name, want := range map[string]string{
					"换源.strm": oldURL, "旧命名.ISO.strm": initial["旧命名.strm"], "双命名.ISO.strm": initial["双命名.strm"],
					"手动.strm": initial["手动.strm"], "新片.strm": url("new", "新片.mkv"),
				} {
					if data, err := os.ReadFile(filepath.Join(root, "任务", name)); err != nil || string(data) != want+"\n" {
						t.Fatalf("%s 内容异常：%q，错误=%v", name, data, err)
					}
				}
				for _, name := range []string{"旧命名.strm", "双命名.strm"} {
					if _, err := os.Lstat(filepath.Join(root, "任务", name)); !os.IsNotExist(err) {
						t.Fatalf("旧命名 %s 未迁移：%v", name, err)
					}
				}
				if dest, err := os.Readlink(filepath.Join(root, "任务", "软链接.strm")); err != nil || dest != externalFile {
					t.Fatalf("用户软链接应保留：%q，错误=%v", dest, err)
				}
				if data, err := os.ReadFile(externalFile); err != nil || string(data) != externalContent {
					t.Fatalf("软链接指向的外部文件应保持原样：%q，错误=%v", data, err)
				}
			}
			prepare(svc.strmDir)
			status := func(want int64) {
				got, err := svc.CheckCurrentDirectoryStatus(ctx, accountID, "library", "/库", []string{"库"}, entries)
				if err != nil || got.PendingStrm != want {
					t.Fatalf("待生成状态=%+v，期望数量=%d，错误=%v", got, want, err)
				}
			}
			status(tc.pending)
			if data, err := os.ReadFile(filepath.Join(svc.strmDir, "任务", "旧命名.strm")); err != nil || string(data) != initial["旧命名.strm"]+"\n" {
				t.Fatalf("查询状态不能执行迁移：%q，错误=%v", data, err)
			}
			got, err := svc.GenerateCurrentDirectory(ctx, accountID, "library", "/库", []string{"库"}, entries)
			if err != nil || got.Created != 1 || got.Updated != tc.updated || got.SkippedConflict != tc.conflicts || got.Deleted != 0 {
				t.Fatalf("当前目录结果=%+v，错误=%v", got, err)
			}
			select {
			case event := <-events:
				if free := <-lockFree; !free {
					t.Fatal("收到当前目录生成事件时任务文件锁仍被占用")
				}
				if event.TaskID != taskID || event.GeneratedCount != got.StrmGeneratedCount || event.UpdatedCount != got.StrmUpdatedCount {
					t.Fatalf("当前目录生成事件=%+v，任务 ID=%d，结果=%+v", event, taskID, got)
				}
			case <-time.After(time.Second):
				t.Fatal("等待当前目录生成 STRM 事件超时")
			}
			verify(svc.strmDir)
			status(0)

			scanRoot := t.TempDir()
			prepare(scanRoot)
			items := make([]domain.FileItem, 0, len(entries))
			for _, entry := range entries {
				items = append(items, domain.FileItem{ID: entry.ID, Name: entry.Name})
			}
			drv := &metadataTestDriver{items: map[string][]domain.FileItem{"library": items}}
			deps := ScanDeps{
				Files:   file.NewService(driverexec.New(metadataTestProvider{drv: drv}, nil), nil, nil, nil, nil, nil),
				StrmDir: scanRoot, BaseURL: svc.scanBaseURL(), Token: token, Secret: svc.secret, SignEnabled: true, Settings: svc.scanSettings(),
			}
			scan, err := ScanTask(ctx, task, deps, domain.StrmRunModeFull)
			if err != nil || scan.GeneratedCount != 1 || scan.UpdatedCount != tc.updated || int64(len(scan.Failures)) != tc.conflicts || scan.RemovedCount != 0 {
				t.Fatalf("任务扫描结果=%+v，错误=%v", scan, err)
			}
			wantUpdates := int64(2)
			if tc.mode == domain.StrmScanModeIncrementalMissing {
				wantUpdates = 1
			}
			if scan.StrmGeneratedCount != 1 || got.StrmGeneratedCount != 1 || scan.StrmUpdatedCount != wantUpdates || got.StrmUpdatedCount != wantUpdates {
				t.Fatalf("仅迁移、内容变化计入更新，扫描 %v，当前目录 %v", scan, got)
			}
			verify(scanRoot)
		})
	}
}

func TestCurrentDirectorySyncsMetadataSubdirectories(t *testing.T) {
	for _, excludedDir := range []string{"", "Subtitles"} {
		t.Run(excludedDir, func(t *testing.T) {
			svc, st := testService(t)
			svc.strmDir = t.TempDir()
			ctx := context.Background()
			drv := newMetadataSubdirectoryDriver(t)
			exec := driverexec.New(metadataTestProvider{drv: drv}, nil)
			svc.files = file.NewService(exec, nil, nil, nil, nil, nil)
			svc.playback = playback.NewService(exec, nil)
			runtimeSettings, err := svc.GetRuntimeSettings(ctx, "http://localhost:5211")
			if err != nil || runtimeSettings["metadata_subdirectories"] != "Subs;Subtitles" {
				t.Fatal("已有用户未设置时应默认 Subs;Subtitles")
			}
			if err := svc.settings.Update(ctx, map[string]string{settings.KeyStrmISOFilenameEnabled: "true", settings.KeyStrmMetadataExtensions: "ass", settings.KeyStrmMetadataMaxSizeMB: "1"}); err != nil {
				t.Fatal(err)
			}
			aid, err := st.Accounts.Create(ctx, &domain.Account{Name: "测试账号", DriverType: "mock", IsActive: true})
			if err != nil {
				t.Fatal(err)
			}
			_, err = st.StrmTasks.Create(ctx, &domain.StrmTask{Name: "任务", AccountID: aid, ParentID: "library", Path: "/库", OutputFolder: "任务", Extensions: "iso;mkv", SyncMetadata: true, ExcludeDirKeywords: excludedDir, ExcludeFileKeywords: "exclude", ScanMode: domain.StrmScanModeIncrementalMissing, Status: domain.StrmStatusActive})
			if err != nil {
				t.Fatal(err)
			}
			var items []CurrentDirectoryEntry
			for _, item := range drv.items["library"] {
				items = append(items, CurrentDirectoryEntry{ID: item.ID, Name: item.Name, Size: item.Size, IsDir: item.IsDir})
			}
			want := int64(3)
			if excludedDir != "" {
				want = 2
			}
			status, err := svc.CheckCurrentDirectoryStatus(ctx, aid, "library", "/库", []string{"库"}, items)
			if err != nil || status.PendingStrm != 2 || status.PendingMetadata != want {
				t.Fatalf("待同步=%+v，err=%v", status, err)
			}
			got, err := svc.GenerateCurrentDirectory(ctx, aid, "library", "/库", []string{"库"}, items)
			if err != nil || got.Created != 2 || got.MetadataCreated != want {
				t.Fatalf("生成=%+v，err=%v", got, err)
			}
			data, err := os.ReadFile(filepath.Join(svc.strmDir, "任务/sUbS/剧集.S01E01.ISO.zh-CN.ass"))
			if err != nil || string(data) != "subtitle" {
				t.Fatalf("ISO 字幕=%q，err=%v", data, err)
			}
			if drv.listCalls["nested"] != 0 || drv.listCalls["other"] != 0 {
				t.Fatal("按需生成不应扫描深层及未配置目录")
			}
			if excludedDir != "" && drv.listCalls["subtitles"] != 0 {
				t.Fatal("不应扫描排除目录")
			}
			status, err = svc.CheckCurrentDirectoryStatus(ctx, aid, "library", "/库", []string{"库"}, items)
			if err != nil || status.PendingStrm != 0 || status.PendingMetadata != 0 {
				t.Fatalf("完成后状态=%+v，err=%v", status, err)
			}
			if err := svc.settings.Update(ctx, map[string]string{settings.KeyStrmMetadataSubdirectories: ""}); err != nil {
				t.Fatal(err)
			}
			runtimeSettings, err = svc.GetRuntimeSettings(ctx, "http://localhost:5211")
			if err != nil || runtimeSettings["metadata_subdirectories"] != "" || svc.scanSettings().MetadataSubdirectories != "" {
				t.Fatal("显式留空不能恢复为默认值")
			}
			reloaded, err := settings.New(ctx, st.Configs)
			if err != nil || reloaded.StringAllowEmpty(settings.KeyStrmMetadataSubdirectories) != "" {
				t.Fatal("重启后应保留关闭状态")
			}
			calls := drv.listCalls["subs"]
			work, err := svc.prepareCurrentDirectoryWork(ctx, aid, "/库", []string{"库"}, items)
			if err != nil || len(work.metadataItems) != 0 || drv.listCalls["subs"] != calls {
				t.Fatalf("关闭后仍扫描子目录：%+v，err=%v", work, err)
			}
			if err := svc.settings.Update(ctx, map[string]string{settings.KeyStrmMetadataExtensions: ""}); err != nil {
				t.Fatal(err)
			}
			if svc.scanSettings().MetadataExtensions != "" {
				t.Fatal("元数据扩展名也应保留显式空值")
			}
		})
	}
}

type currentDirectoryUploadTestDriver struct {
	metadataTestDriver
	uploaded []driver.LocalUploadRequest
}

func (d *currentDirectoryUploadTestDriver) UploadLocalFile(_ context.Context, req driver.LocalUploadRequest) (*driver.LocalUploadResult, error) {
	d.uploaded = append(d.uploaded, req)
	return &driver.LocalUploadResult{ParentID: req.ParentID, FileID: "uploaded", FileName: req.FileName}, nil
}

func TestCurrentDirectoryKeepsStaleSubtitleOffCloud(t *testing.T) {
	svc, st := testService(t)
	ctx := t.Context()
	svc.strmDir = t.TempDir()
	drv := &currentDirectoryUploadTestDriver{metadataTestDriver: metadataTestDriver{items: map[string][]domain.FileItem{
		"library": {{ID: "2", Name: "S01E02.mkv"}, {ID: "subs", Name: "Subs", IsDir: true}}, "subs": {},
	}}}
	svc.files = file.NewService(driverexec.New(metadataTestProvider{drv: drv}, nil), nil, nil, nil, nil, nil)
	aid, err := st.Accounts.Create(ctx, &domain.Account{Name: "测试账号", DriverType: "mock", IsActive: true})
	if err != nil {
		t.Fatal(err)
	}
	task := &domain.StrmTask{Name: "测试任务", AccountID: aid, ParentID: "library", Path: "/库", OutputFolder: "任务", Extensions: "mkv", SyncMetadata: true, Recursive: true, ScanMode: domain.StrmScanModeFullSync, Status: domain.StrmStatusActive}
	_, err = st.StrmTasks.Create(ctx, task)
	if err != nil {
		t.Fatal(err)
	}
	token, err := svc.ensureToken(ctx)
	if err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(svc.strmDir, "任务")
	if err = os.MkdirAll(filepath.Join(root, "Subs"), 0755); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(root, "S01E01.strm"), []byte(BuildPlayURL("", aid, "removed", "S01E01.mkv", token, false, nil)), 0644); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"S01E01.nfo", "S01E01-poster.jpg", "Subs/S01E01.ass"} {
		if err = os.WriteFile(filepath.Join(root, name), []byte("用户元数据"), 0644); err != nil {
			t.Fatal(err)
		}
	}
	var items []CurrentDirectoryEntry
	for _, item := range drv.items["library"] {
		items = append(items, CurrentDirectoryEntry{ID: item.ID, Name: item.Name, IsDir: item.IsDir})
	}
	for _, mode := range []string{MetadataSyncCloudPrimary, MetadataSyncBidirectional} {
		if err := svc.settings.Update(ctx, map[string]string{
			settings.KeyStrmMetadataSyncMode: mode, settings.KeyStrmMetadataExtensions: "ass;nfo;jpg",
		}); err != nil {
			t.Fatal(err)
		}
		status, err := svc.CheckCurrentDirectoryStatus(ctx, aid, "library", "/库", []string{"库"}, items)
		if err != nil || status.PendingMetadata != 0 {
			t.Fatalf("快捷生成预览不应计入清理或回传：%+v %v", status, err)
		}
		out, err := svc.GenerateCurrentDirectory(ctx, aid, "library", "/库", []string{"库"}, items)
		if err != nil || out.Deleted != 0 || out.MetadataDeleted != 0 || out.MetadataUploaded != 0 || len(drv.uploaded) != 0 {
			t.Fatalf("快捷生成不应按页面清单清理或回传：%+v %v", out, err)
		}
		for _, name := range []string{"S01E01.strm", "S01E01.nfo", "S01E01-poster.jpg", "Subs/S01E01.ass", "S01E02.strm"} {
			if _, err := os.Stat(filepath.Join(root, name)); err != nil {
				t.Fatalf("快捷生成后缺少 %s：%v", name, err)
			}
		}
	}
	_, err = ScanTask(ctx, task, ScanDeps{Files: svc.files, StrmDir: svc.strmDir, Token: token, Settings: svc.scanSettings()}, domain.StrmRunModeFull)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, "S01E01.strm")); !os.IsNotExist(err) {
		t.Fatalf("正式扫描应清理过期 STRM：%v", err)
	}
	if len(drv.uploaded) > 0 {
		t.Fatalf("向网盘传回了已删除剧集的字幕 %q", drv.uploaded[0].FileName)
	}
	if _, err := os.Stat(filepath.Join(root, "Subs", "S01E01.ass")); !os.IsNotExist(err) {
		t.Fatalf("旧字幕应和对应 STRM 一起清理：%v", err)
	}
}

func TestCurrentDirectoryReturnsWriteFailure(t *testing.T) {
	svc, st := testService(t)
	svc.strmDir = t.TempDir()
	ctx := t.Context()
	aid, err := st.Accounts.Create(ctx, &domain.Account{Name: "测试账号", DriverType: "mock", IsActive: true})
	if err != nil {
		t.Fatal(err)
	}
	id, err := st.StrmTasks.Create(ctx, &domain.StrmTask{Name: "任务", AccountID: aid, ParentID: "library", Path: "/库", OutputFolder: "任务", Extensions: "mkv", ScanMode: domain.StrmScanModeIncrementalUpdate, Status: domain.StrmStatusActive})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(svc.strmDir, "任务"), []byte("阻止创建目录"), 0600); err != nil {
		t.Fatal(err)
	}
	_, err = svc.GenerateCurrentDirectory(ctx, aid, "library", "/库", []string{"库"}, []CurrentDirectoryEntry{{ID: "a", Name: "a.mkv"}})
	if ae, ok := domain.AsAppError(err); !ok || ae.Code != domain.CodeInternal || svc.IsTaskFileOperationBusy(id) {
		t.Fatalf("写入失败应返回错误并释放任务锁：%v", err)
	}
}
