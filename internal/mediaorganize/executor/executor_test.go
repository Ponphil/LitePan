package executor_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"litepan/internal/domain"
	"litepan/internal/mediaorganize/executor"
	"litepan/internal/mediaorganize/moplan"
	"litepan/internal/mediaorganize/planner"
)

type mockExecFS struct {
	dirs map[string][]domain.FileItem
}

func (m *mockExecFS) List(_ context.Context, _ int64, parentID string, _ bool) ([]domain.FileItem, error) {
	return append([]domain.FileItem(nil), m.dirs[parentID]...), nil
}

func (m *mockExecFS) MoveFiles(_ context.Context, _ int64, fileIDs []string, targetParentID, sourceParentID string) error {
	items := m.dirs[sourceParentID]
	moved := make([]domain.FileItem, 0, len(fileIDs))
	keep := make([]domain.FileItem, 0, len(items))
	idSet := map[string]struct{}{}
	for _, id := range fileIDs {
		idSet[id] = struct{}{}
	}
	for _, item := range items {
		if _, ok := idSet[item.ID]; ok {
			moved = append(moved, item)
			continue
		}
		keep = append(keep, item)
	}
	m.dirs[sourceParentID] = keep
	m.dirs[targetParentID] = append(m.dirs[targetParentID], moved...)
	return nil
}

func (m *mockExecFS) RenameFile(_ context.Context, _ int64, fileID, newName, parentID string) error {
	for i, item := range m.dirs[parentID] {
		if item.ID == fileID {
			item.Name = newName
			m.dirs[parentID][i] = item
			return nil
		}
	}
	return nil
}

func (m *mockExecFS) CreateFolder(_ context.Context, _ int64, parentID, name string) (*domain.FileItem, error) {
	item := domain.FileItem{ID: parentID + "/" + name, Name: name, IsDir: true}
	m.dirs[item.ID] = []domain.FileItem{}
	m.dirs[parentID] = append(m.dirs[parentID], item)
	return &item, nil
}

func (m *mockExecFS) DeleteFiles(_ context.Context, _ int64, fileIDs []string, parentID string) error {
	return nil
}

func (m *mockExecFS) Info(_ context.Context, _ int64, fileID string) (*domain.FileItem, error) {
	return nil, nil
}

type overwriteRecheckFS struct {
	simulatedFS
	forcedLists int
	onRecheck   func() error
}

type deleteEmptyFS struct {
	mockExecFS
	deleteErr error
	calls     []string
}

func (m *deleteEmptyFS) List(_ context.Context, _ int64, dir string, force bool) ([]domain.FileItem, error) {
	m.calls = append(m.calls, fmt.Sprintf("list %s %t", dir, force))
	return nil, nil
}

func (m *deleteEmptyFS) DeleteFiles(_ context.Context, _ int64, ids []string, parent string) error {
	m.calls = append(m.calls, fmt.Sprintf("delete %s %v", parent, ids))
	return m.deleteErr
}

func TestDeleteEmptyDirErrorClassification(t *testing.T) {
	for _, tc := range []struct {
		name   string
		err    error
		status string
	}{
		{"明确目标不存在", domain.Errorf(domain.CodeNotFound, "目标已移除"), "done"},
		{"驱动错误文案含不存在", domain.Errorf(domain.CodeDriverError, "上游配置不存在"), "failed"},
		{"只有普通文字", errors.New("not found"), "failed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			fs := &deleteEmptyFS{deleteErr: tc.err}
			plan := &moplan.Plan{Actions: []moplan.PlanAction{{
				ID: "clean", Kind: moplan.ActionKindDeleteEmptyDir, SourceID: "dir", SourceParentID: "root",
			}}}
			if _, err := executor.New(t.Context(), fs, plan, 1, false, nil, nil).Apply(); err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(fs.calls, []string{"list dir true", "list dir true", "delete root [dir]"}) {
				t.Fatalf("应两次强制确认目录为空后才删除，实际调用：%v", fs.calls)
			}
			action := plan.Actions[0]
			wantError := ""
			if tc.status == "failed" {
				wantError = tc.err.Error()
			}
			if action.Status != tc.status || action.Error != wantError {
				t.Fatalf("动作结果=(%s, %q)，期望=(%s, %q)", action.Status, action.Error, tc.status, wantError)
			}
		})
	}
}

func (m *overwriteRecheckFS) List(ctx context.Context, accountID int64, parentID string, force bool) ([]domain.FileItem, error) {
	if parentID == "root" && force {
		m.forcedLists++
		if m.forcedLists == 2 && m.onRecheck != nil {
			if err := m.onRecheck(); err != nil {
				return nil, err
			}
		}
	}
	return m.simulatedFS.List(ctx, accountID, parentID, force)
}

func TestApplyRechecksOverwriteTargetsAgainstLatestDirectory(t *testing.T) {
	oldTarget := domain.FileItem{ID: "preview", Name: "new.mkv"}
	renamedTarget := domain.FileItem{ID: "preview", Name: "keep.mkv"}
	newTarget := domain.FileItem{ID: "new-target", Name: "new.mkv"}
	targetDirectory := domain.FileItem{ID: "preview", Name: "new.mkv", IsDir: true}
	for _, tc := range []struct {
		name        string
		overwrite   bool
		initial     []domain.FileItem
		recheck     []domain.FileItem
		recheckErr  error
		wantStatus  string
		wantSkip    string
		wantDeleted []string
		wantKept    []domain.FileItem
	}{
		{name: "预览中的目标已改名", overwrite: true, initial: []domain.FileItem{renamedTarget}, wantStatus: "done", wantKept: []domain.FileItem{renamedTarget}},
		{name: "预览后新同名且未开启覆盖", initial: []domain.FileItem{renamedTarget, newTarget}, wantStatus: "skipped", wantSkip: moplan.SkipNormal, wantKept: []domain.FileItem{renamedTarget, newTarget}},
		{name: "预览后新同名且开启覆盖", overwrite: true, initial: []domain.FileItem{renamedTarget, newTarget}, wantStatus: "done", wantDeleted: []string{newTarget.ID}, wantKept: []domain.FileItem{renamedTarget}},
		{name: "开启覆盖仍保留同名目录", overwrite: true, initial: []domain.FileItem{targetDirectory}, wantStatus: "skipped", wantSkip: moplan.SkipAbnormal, wantKept: []domain.FileItem{targetDirectory}},
		{name: "同名目录和文件并存时跳过", overwrite: true, initial: []domain.FileItem{targetDirectory, newTarget}, wantStatus: "skipped", wantSkip: moplan.SkipAbnormal, wantKept: []domain.FileItem{targetDirectory, newTarget}},
		{name: "复核时旧目标已改名", overwrite: true, initial: []domain.FileItem{oldTarget}, recheck: []domain.FileItem{renamedTarget}, wantStatus: "done", wantKept: []domain.FileItem{renamedTarget}},
		{name: "复核时旧目标已删除", overwrite: true, initial: []domain.FileItem{oldTarget}, recheck: []domain.FileItem{}, wantStatus: "done"},
		{name: "复核时同名对象已更换", overwrite: true, initial: []domain.FileItem{oldTarget}, recheck: []domain.FileItem{renamedTarget, newTarget}, wantStatus: "skipped", wantSkip: moplan.SkipAbnormal, wantKept: []domain.FileItem{renamedTarget, newTarget}},
		{name: "复核时路径 ID 不变但视频已变为目录", overwrite: true, initial: []domain.FileItem{oldTarget}, recheck: []domain.FileItem{targetDirectory}, wantStatus: "skipped", wantSkip: moplan.SkipAbnormal, wantKept: []domain.FileItem{targetDirectory}},
		{name: "复核失败", overwrite: true, initial: []domain.FileItem{oldTarget}, recheckErr: fmt.Errorf("模拟目录读取失败"), wantStatus: "failed", wantKept: []domain.FileItem{oldTarget}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			source := domain.FileItem{ID: "source", Name: "old.mkv"}
			fs := &overwriteRecheckFS{simulatedFS: simulatedFS{dirs: map[string][]domain.FileItem{
				"root": append([]domain.FileItem{source}, tc.initial...),
			}}}
			fs.onRecheck = func() error {
				if tc.recheck != nil {
					fs.dirs["root"] = append([]domain.FileItem{source}, tc.recheck...)
				}
				return tc.recheckErr
			}
			plan := &moplan.Plan{Actions: []moplan.PlanAction{{
				ID: "a1", Kind: moplan.ActionKindRelocate, SourceID: source.ID, SourceName: source.Name,
				SourceParentID: "root", TargetParentID: "root", TargetName: "new.mkv",
				Metadata: map[string]any{"_overwrite_target_id": oldTarget.ID},
			}}}
			if _, err := executor.New(t.Context(), fs, plan, 1, tc.overwrite, nil, nil).Apply(); err != nil {
				t.Fatal(err)
			}
			if got := plan.Actions[0]; got.Status != tc.wantStatus || got.SkipKind != tc.wantSkip || got.ExecutedAt == "" {
				t.Fatalf("执行结果=%+v，期望状态=%s，跳过类别=%s", got, tc.wantStatus, tc.wantSkip)
			}
			if !slices.Equal(fs.deleted, tc.wantDeleted) {
				t.Fatalf("删除=%v，期望=%v", fs.deleted, tc.wantDeleted)
			}
			if tc.wantStatus == "done" {
				source.Name = "new.mkv"
			}
			want := append([]domain.FileItem{source}, tc.wantKept...)
			if !slices.EqualFunc(fs.dirs["root"], want, func(a, b domain.FileItem) bool { return a.ID == b.ID && a.Name == b.Name && a.IsDir == b.IsDir }) {
				t.Fatalf("目录内容=%+v，期望=%+v", fs.dirs["root"], want)
			}
		})
	}
}

func TestApplyKeepsFirstClaimOnSameTargetName(t *testing.T) {
	fs := &simulatedFS{dirs: map[string][]domain.FileItem{
		"root": {{ID: "first", Name: "new.mkv"}, {ID: "second", Name: "old.mkv"}},
	}}
	plan := &moplan.Plan{Actions: []moplan.PlanAction{
		{ID: "a1", Kind: moplan.ActionKindRelocate, SourceID: "first", SourceName: "new.mkv", SourceParentID: "root", TargetParentID: "root", TargetName: "new.mkv"},
		{ID: "a2", Kind: moplan.ActionKindRelocate, SourceID: "second", SourceName: "old.mkv", SourceParentID: "root", TargetParentID: "root", TargetName: "new.mkv"},
	}}
	if _, err := executor.New(t.Context(), fs, plan, 1, true, nil, nil).Apply(); err != nil {
		t.Fatal(err)
	}
	if first, second := plan.Actions[0], plan.Actions[1]; first.Status != "skipped" || first.Error != "已是目标名" || second.Status != "skipped" || !strings.Contains(second.Error, "另一项也将生成同名") {
		t.Fatalf("源文件应保留并占用目标名：%+v", plan.Actions)
	}
	if plan.Actions[0].SkipKind != moplan.SkipNormal || plan.Actions[1].SkipKind != moplan.SkipAbnormal {
		t.Fatalf("已就位与争用目标名需分开统计：%+v", plan.Actions)
	}
	if len(fs.deleted) != 0 || len(fs.dirs["root"]) != 2 || fs.dirs["root"][1].Name != "old.mkv" {
		t.Fatalf("同名冲突时不应删除或重命名：删除=%v，文件=%+v", fs.deleted, fs.dirs["root"])
	}
}

func TestApplyPreservesOverwriteTargetWhenSourceCannotBeIdentified(t *testing.T) {
	for _, tc := range []struct {
		name        string
		sourceDir   string
		replacement []domain.FileItem
		readErr     error
	}{
		{name: "移动整理时源文件已删除", sourceDir: "source"},
		{name: "移动整理时源文件被同名文件替换", sourceDir: "source", replacement: []domain.FileItem{{ID: "different", Name: "old.mp4"}}},
		{name: "移动整理时源路径已变为目录", sourceDir: "source", replacement: []domain.FileItem{{ID: "original", Name: "old.mp4", IsDir: true}}},
		{name: "原地重命名时源文件被同名文件替换", sourceDir: "target", replacement: []domain.FileItem{{ID: "different", Name: "old.mp4"}}},
		{name: "原地重命名时源路径已变为目录", sourceDir: "target", replacement: []domain.FileItem{{ID: "original", Name: "old.mp4", IsDir: true}}},
		{name: "源目录读取失败", sourceDir: "source", readErr: fmt.Errorf("模拟源目录不可用")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			existing := domain.FileItem{ID: "existing-target", Name: "movie.mp4"}
			fs := &staleSourceFS{
				simulatedFS: simulatedFS{dirs: map[string][]domain.FileItem{"target": {existing}}},
				sourceErr:   tc.readErr,
			}
			fs.dirs[tc.sourceDir] = append(fs.dirs[tc.sourceDir], tc.replacement...)
			plan := &moplan.Plan{Actions: []moplan.PlanAction{{
				ID: "a1", Kind: moplan.ActionKindRelocate, SourceID: "original", SourceName: "old.mp4",
				SourceParentID: tc.sourceDir, TargetParentID: "target", TargetName: existing.Name,
			}}}
			if _, err := executor.New(t.Context(), fs, plan, 1, true, nil, nil).Apply(); err != nil {
				t.Fatal(err)
			}
			wantError := "源文件不存在"
			if tc.readErr != nil {
				wantError = "无法复核覆盖源文件"
			}
			if got := plan.Actions[0]; got.Status != "failed" || !strings.Contains(got.Error, wantError) || got.ExecutedAt == "" {
				t.Fatalf("无法确认源文件时应停止当前动作：%+v", got)
			}
			hasItem := func(dir string, want domain.FileItem) bool {
				return slices.ContainsFunc(fs.dirs[dir], func(got domain.FileItem) bool { return got.ID == want.ID && got.Name == want.Name })
			}
			if len(fs.deleted) != 0 || fs.moveCalls != 0 || !hasItem("target", existing) {
				t.Fatalf("目标文件应保留：删除=%v，目录=%+v", fs.deleted, fs.dirs["target"])
			}
			for _, item := range tc.replacement {
				if !hasItem(tc.sourceDir, item) {
					t.Fatalf("同名的新源文件应原样保留：目录=%+v", fs.dirs[tc.sourceDir])
				}
			}
		})
	}
}

func TestApplyCanOverwriteAfterConfirmedSourceAlreadyMoved(t *testing.T) {
	for _, tc := range []struct{ sourceDir, targetDir, sourceID, movedID, overwriteID string }{
		{sourceDir: "source", targetDir: "target", sourceID: "original", movedID: "original", overwriteID: "existing-target"},
		{sourceDir: "/source", targetDir: "/target", sourceID: "/source/old.mp4", movedID: "/target/old.mp4", overwriteID: "/target/movie.mp4"},
	} {
		t.Run(tc.sourceID, func(t *testing.T) {
			fs := &simulatedFS{dirs: map[string][]domain.FileItem{
				tc.targetDir: {{ID: tc.movedID, Name: "old.mp4"}, {ID: tc.overwriteID, Name: "movie.mp4"}},
			}}
			plan := &moplan.Plan{Actions: []moplan.PlanAction{{
				ID: "a1", Kind: moplan.ActionKindRelocate, SourceID: tc.sourceID, SourceName: "old.mp4",
				SourceParentID: tc.sourceDir, TargetParentID: tc.targetDir, TargetName: "movie.mp4",
			}}}
			if _, err := executor.New(t.Context(), fs, plan, 1, true, nil, nil).Apply(); err != nil {
				t.Fatal(err)
			}
			if plan.Actions[0].Status != "done" || !slices.Equal(fs.deleted, []string{tc.overwriteID}) {
				t.Fatalf("确认已移动的原文件后应继续整理：动作=%+v，删除=%v", plan.Actions[0], fs.deleted)
			}
			if got := fs.dirs[tc.targetDir]; len(got) != 1 || got[0].Name != "movie.mp4" {
				t.Fatalf("目标目录应只有整理完成的文件：%+v", got)
			}
		})
	}
}

type staleSourceFS struct {
	simulatedFS
	cachedSource []domain.FileItem
	sourceErr    error
	moveCalls    int
}

func (m *staleSourceFS) List(ctx context.Context, accountID int64, parentID string, force bool) ([]domain.FileItem, error) {
	if parentID == "source" {
		if m.sourceErr != nil {
			return nil, m.sourceErr
		}
		if !force {
			return m.cachedSource, nil
		}
	}
	return m.simulatedFS.List(ctx, accountID, parentID, force)
}

func (m *staleSourceFS) MoveFiles(ctx context.Context, accountID int64, ids []string, targetParentID, sourceParentID string) error {
	m.moveCalls++
	return m.simulatedFS.MoveFiles(ctx, accountID, ids, targetParentID, sourceParentID)
}

func TestApplyRefreshesSourceBeforeMoving(t *testing.T) {
	fs := &staleSourceFS{
		simulatedFS:  simulatedFS{dirs: map[string][]domain.FileItem{}},
		cachedSource: []domain.FileItem{{ID: "ghost", Name: "old.mp4"}},
	}
	plan := &moplan.Plan{Actions: []moplan.PlanAction{{
		ID: "a1", Kind: moplan.ActionKindRelocate, SourceID: "ghost", SourceName: "old.mp4",
		SourceParentID: "source", TargetParentID: "target", TargetName: "new.mp4",
	}}}
	if _, err := executor.New(t.Context(), fs, plan, 1, false, nil, nil).Apply(); err != nil {
		t.Fatal(err)
	}
	if action := plan.Actions[0]; action.Status != "failed" || !strings.Contains(action.Error, "源文件不存在") || fs.moveCalls != 0 {
		t.Fatalf("真实目录缺少源文件时不应尝试移动，动作=%+v，移动请求=%d", action, fs.moveCalls)
	}
}

func TestApplyMovesMetadataFollowers(t *testing.T) {
	base := "白日梦想家.The Secret Life of Walter Mitty.2013.1080p.BluRay.REMUX.DTS-HD.MA.7.1.AVC"
	fs := &mockExecFS{dirs: map[string][]domain.FileItem{
		"root": {
			{ID: "trg", Name: "整理目标", IsDir: true},
			{ID: "src", Name: "白日梦想家 蓝光原盘REMUX 内封简英字幕", IsDir: true},
		},
		"src": {
			{ID: "mkv1", Name: base + ".mkv"},
			{ID: "poster", Name: base + "-poster.jpg"},
			{ID: "nfo", Name: base + ".nfo"},
		},
		"trg": {},
	}}
	tmdb := &plannerMockTMDB{
		searchFn: func(query string, _ *int) []map[string]any {
			if strings.Contains(query, "白日梦想家") {
				return []map[string]any{
					{"id": 116745, "title": "白日梦想家", "original_title": "The Secret Life of Walter Mitty", "release_date": "2013-12-25"},
				}
			}
			return nil
		},
	}
	p := planner.New(
		context.Background(),
		fs,
		1,
		planner.TaskConfig{
			TargetDirectoryID:  "root",
			TargetRootID:       "trg",
			ActionType:         "move",
			MediaType:          "auto",
			UseTMDB:            true,
			Recursive:          true,
			MetadataExtensions: "nfo;jpg;png",
		},
		planner.Settings{"mo_tmdb_api_key": "test-key"},
		"task-test",
		tmdb,
		func(string) {},
		nil,
		func() error { return nil },
	)
	plan, err := p.Build()
	if err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(plan)
	if err != nil {
		t.Fatal(err)
	}
	plan, err = moplan.Parse(data)
	if err != nil {
		t.Fatal(err)
	}
	ex := executor.New(context.Background(), fs, plan, 1, false, func(msg string) { t.Log(msg) }, nil)
	if _, err := ex.Apply(); err != nil {
		t.Fatal(err)
	}
	metaDir := "src"
	for _, name := range []string{"-poster.jpg", ".nfo"} {
		found := false
		for _, item := range fs.dirs[metaDir] {
			if strings.Contains(item.Name, "白日梦想家") && strings.Contains(item.Name, name) {
				found = true
				break
			}
		}
		if !found {
			t.Fatalf("metadata %q not found under %s, items=%v", name, metaDir, fs.dirs[metaDir])
		}
	}
	underTarget := false
	for _, item := range fs.dirs["trg"] {
		if item.ID == "src" {
			underTarget = true
			if !strings.Contains(item.Name, "白日梦想家") {
				t.Fatalf("work dir name = %q", item.Name)
			}
		}
	}
	if !underTarget {
		t.Fatalf("work dir should be moved under trg, trg=%v root=%v", fs.dirs["trg"], fs.dirs["root"])
	}
}

func TestApplyMovesTVRootMetadataOnly(t *testing.T) {
	fs := &simulatedFS{dirs: map[string][]domain.FileItem{
		"root": {},
		"show": {{ID: "wrong", Name: "poster.jpg"}},
		"show ": {
			{ID: "ep", Name: "S01E01.mkv"},
			{ID: "tvshow", Name: "tvshow.nfo"},
			{ID: "poster", Name: "poster.jpg"},
			{ID: "fanart", Name: "fanart.jpg"},
			{ID: "season-poster", Name: "season01-poster.jpg"},
			{ID: "special-poster", Name: "season-specials-poster.png"},
			{ID: "screenshot", Name: "screenshot.jpg"},
			{ID: "notes", Name: "notes.nfo"},
			{ID: "movie-nfo", Name: "movie.nfo"},
		},
	}}
	plan := &moplan.Plan{
		Actions: []moplan.PlanAction{{
			ID:             "a1",
			Kind:           moplan.ActionKindEnsureDir,
			TargetParentID: "root",
			TargetName:     "测试剧 (2025)",
			Metadata:       map[string]any{"is_work_dir": true},
		}, {
			ID: "a2", Kind: moplan.ActionKindRelocate, SourceID: "ep", SourceName: "S01E01.mkv", SourceParentID: "show ", TargetParentID: "ref:a1", TargetName: "S01E01.mkv", Metadata: map[string]any{"group_uid": "group"},
		}},
		Diagnostics: map[string]any{
			"meta_followers": []map[string]any{{
				"scope":         "tv_root",
				"source_dir_id": "show ",
				"group_uid":     "group",
				"depend_on":     "a1",
				"meta_exts":     []string{"nfo", "jpg", "png"},
			}},
		},
	}
	if _, err := executor.New(t.Context(), fs, plan, 1, false, nil, nil).Apply(); err != nil {
		t.Fatal(err)
	}
	targetID := plan.Actions[0].ResolvedID
	if targetID == "" {
		t.Fatal("作品目录未创建")
	}
	if len(fs.dirs["show"]) != 1 || fs.dirs["show"][0].ID != "wrong" {
		t.Fatal("不应读取去掉尾空格后的同名目录")
	}
	got := map[string]bool{}
	for _, item := range fs.dirs[targetID] {
		got[item.Name] = true
	}
	for _, name := range []string{"tvshow.nfo", "poster.jpg", "fanart.jpg", "season01-poster.jpg", "season-specials-poster.png"} {
		if !got[name] {
			t.Fatalf("作品根元数据 %q 未跟随到目标目录：%+v", name, got)
		}
	}
	for _, name := range []string{"screenshot.jpg", "notes.nfo", "movie.nfo"} {
		if got[name] {
			t.Fatalf("普通文件 %q 不应因扩展名被搬走", name)
		}
	}
}

func TestTVRootMetadataFollowsPlannedTVMove(t *testing.T) {
	fs := &simulatedFS{dirs: map[string][]domain.FileItem{
		"root": {
			{ID: "target", Name: "整理目标", IsDir: true},
			{ID: "show", Name: "测试剧", IsDir: true},
		},
		"show": {
			{ID: "tvshow", Name: "tvshow.nfo"},
			{ID: "poster", Name: "poster.jpg"},
			{ID: "season1", Name: "Season 1", IsDir: true},
			{ID: "ep-root", Name: "测试剧.S02E01.mkv"},
		},
		"season1": {{ID: "ep1", Name: "测试剧.S01E01.mkv"}},
		"target":  {},
	}}
	p := planner.New(t.Context(), fs, 1, planner.TaskConfig{
		TargetDirectoryID: "root", TargetRootID: "target", ActionType: "move", MediaType: "tv",
		Recursive: true, FileExtensions: "mkv", MetadataExtensions: "nfo;jpg",
	}, planner.Settings{}, "tv-root-follow", nil, nil, nil, nil)
	plan, err := p.Build()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := executor.New(t.Context(), fs, plan, 1, false, nil, nil).Apply(); err != nil {
		t.Fatal(err)
	}
	targetID := ""
	wholeAttempt := false
	for _, action := range plan.Actions {
		if action.Metadata["is_work_dir"] == true {
			targetID = action.ResolvedID
			wholeAttempt = action.Kind == moplan.ActionKindMoveAndRenameDir
			break
		}
	}
	if targetID == "" {
		t.Fatalf("未找到作品目录动作：%+v", plan.Actions)
	}
	if !wholeAttempt {
		t.Fatalf("该场景应让作品目录动作走整目录优化再回退：%+v", plan.Actions)
	}
	got := map[string]bool{}
	for _, item := range fs.dirs[targetID] {
		got[item.Name] = true
	}
	for _, name := range []string{"tvshow.nfo", "poster.jpg"} {
		if !got[name] {
			t.Fatalf("整理后作品根元数据 %q 未跟随：%+v", name, got)
		}
	}
	seasonID := ""
	for _, action := range plan.Actions {
		if action.Metadata["is_season_dir"] == true && action.TargetName == "Season 01" {
			seasonID = action.ResolvedID
			break
		}
	}
	if seasonID == "" {
		t.Fatalf("未找到季目录动作：%+v", plan.Actions)
	}
	if len(fs.dirs[seasonID]) != 1 || !strings.HasSuffix(fs.dirs[seasonID][0].Name, "S01E01.mkv") {
		t.Fatalf("剧集未进入目标季目录：%+v", fs.dirs[seasonID])
	}
}

func TestWholeTVMoveLeavesUnrelatedFilesAtExactSource(t *testing.T) {
	fs := &simulatedFS{dirs: map[string][]domain.FileItem{
		"root":    {{ID: "show ", Name: "测试剧 ", IsDir: true}},
		"show":    {{ID: "other", Name: "poster.jpg"}},
		"show ":   {{ID: "ep", Name: "测试剧.S01E01.mkv"}, {ID: "poster", Name: "poster.jpg"}, {ID: "personal", Name: "日记.jpg"}},
		"target ": {},
	}}
	cfg := planner.TaskConfigFromMap(map[string]any{
		"target_directory_id": "root", "target_root_id": "target ", "action_type": "move",
		"media_type": "tv", "recursive": true, "file_extensions": "mkv", "metadata_extensions": "jpg",
	})
	plan, err := planner.New(t.Context(), fs, 1, cfg, planner.Settings{}, "tv-root", nil, nil, nil, nil).Build()
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(plan)
	if err != nil {
		t.Fatal(err)
	}
	var saved moplan.Plan
	if err := json.Unmarshal(raw, &saved); err != nil {
		t.Fatal(err)
	}
	if _, err := executor.New(t.Context(), fs, &saved, 1, false, nil, nil).Apply(); err != nil {
		t.Fatal(err)
	}
	if len(fs.dirs["target "]) != 1 || len(fs.dirs["show"]) != 1 || len(fs.dirs["show "]) != 1 || fs.dirs["show "][0].ID != "personal" {
		t.Fatalf("只应移动带空格目录的剧集和海报：%v", fs.dirs)
	}
	target := fs.dirs["target "][0].ID
	if !slices.ContainsFunc(fs.dirs[target], func(item domain.FileItem) bool { return item.ID == "poster" }) {
		t.Fatalf("目标作品未收到正确海报：%v", fs.dirs)
	}
}

type tvMoveFS struct {
	*simulatedFS
	mode string
}

func (f *tvMoveFS) MoveFiles(ctx context.Context, accountID int64, ids []string, target, source string) error {
	if len(ids) > 0 && strings.HasPrefix(ids[0], "meta") {
		switch f.mode {
		case "全部失败":
			return fmt.Errorf("模拟失败")
		case "部分成功":
			if len(ids) > 1 {
				if err := f.simulatedFS.MoveFiles(ctx, accountID, ids[:1], target, source); err != nil {
					return err
				}
				return fmt.Errorf("模拟部分成功")
			}
			return fmt.Errorf("模拟单项失败")
		}
	}
	return f.simulatedFS.MoveFiles(ctx, accountID, ids, target, source)
}

func TestTVRootMetadataRequiresEpisodeAndCountsResults(t *testing.T) {
	for _, tc := range []struct {
		mode, want string
		left       int
	}{
		{"剧集缺失", "无剧集移入", 2},
		{"同名不同文件", "无剧集移入", 3},
		{"目标只有同名旧文件", "无剧集移入", 2},
		{"同一集已就位", "成功 2，跳过 0，失败 0", 0},
		{"原地已是目标名", "成功 2，跳过 0，失败 0", 0},
		{"已有海报", "成功 1，跳过 1，失败 0", 1},
		{"全部失败", "成功 0，跳过 0，失败 2", 2},
		{"部分成功", "成功 1，跳过 0，失败 1", 1},
	} {
		t.Run(tc.mode, func(t *testing.T) {
			fs := &tvMoveFS{&simulatedFS{dirs: map[string][]domain.FileItem{
				"root": {{ID: "dst", Name: "测试剧", IsDir: true}},
				"show": {{ID: "meta1", Name: "poster.jpg"}, {ID: "meta2", Name: "tvshow.nfo"}},
			}}, tc.mode}
			episode := domain.FileItem{ID: "ep", Name: "S01E01.mkv"}
			source, targetName := "show", episode.Name
			location := source
			switch tc.mode {
			case "剧集缺失":
				location = ""
			case "同一集已就位", "原地已是目标名":
				location = "dst"
				if tc.mode == "原地已是目标名" {
					source = location
				}
			case "同名不同文件", "目标只有同名旧文件":
				fs.dirs["dst"] = []domain.FileItem{{ID: "other", Name: episode.Name}}
				if tc.mode == "目标只有同名旧文件" {
					location = ""
					targetName = "测试剧.S01E01.mkv"
				}
			case "已有海报":
				fs.dirs["dst"] = []domain.FileItem{{ID: "original", Name: "poster.jpg"}}
			}
			if location != "" {
				fs.dirs[location] = append(fs.dirs[location], episode)
			}
			plan := &moplan.Plan{Actions: []moplan.PlanAction{
				{ID: "a1", Kind: moplan.ActionKindEnsureDir, TargetParentID: "root", TargetName: "测试剧"},
				{ID: "a2", Kind: moplan.ActionKindRelocate, SourceID: episode.ID, SourceName: episode.Name, SourceParentID: source, TargetParentID: "ref:a1", TargetName: targetName, Metadata: map[string]any{"group_uid": "group"}},
			}, Diagnostics: map[string]any{"meta_followers": []map[string]any{{"scope": "tv_root", "source_dir_id": "show", "group_uid": "group", "depend_on": "a1", "meta_exts": []string{"JPG", "nfo"}}}}}
			var logs []string
			if _, err := executor.New(t.Context(), fs, plan, 1, false, func(msg string) { logs = append(logs, msg) }, nil).Apply(); err != nil {
				t.Fatal(err)
			}
			if tc.mode == "目标只有同名旧文件" && (len(fs.dirs["dst"]) != 1 || fs.dirs["dst"][0].Name != episode.Name) {
				t.Fatalf("不应改动同名旧文件：%v", fs.dirs["dst"])
			}
			if len(fs.dirs["show"]) != tc.left || !strings.Contains(strings.Join(logs, "\n"), tc.want) {
				t.Fatalf("源目录 %v，日志 %v", fs.dirs["show"], logs)
			}
		})
	}
}

func TestApplyMetadataFollowersOnRenameMerge(t *testing.T) {
	base := "千与千寻.Spirited Away.2001.1080p.BluRay.REMUX.PCM.2.0.AVC"
	fs := &simulatedFS{dirs: map[string][]domain.FileItem{
		"root": {
			{ID: "d1", Name: "千与千寻 (2001) {tmdb-129}", IsDir: true},
			{ID: "d2", Name: "千与千寻 蓝光原盘REMUX 内封简日字幕", IsDir: true},
		},
		"d1": {{ID: "mkv1", Name: "千与千寻 (2001) [2160p FLAC].mkv"}},
		"d2": {
			{ID: "mkv2", Name: base + ".mkv"},
			{ID: "nfo", Name: base + ".nfo"},
			{ID: "subtitle", Name: base + ".zh.srt"},
			{ID: "poster", Name: base + "-poster.jpg"},
		},
	}}
	plan := &moplan.Plan{
		TaskID: "t1",
		Actions: []moplan.PlanAction{{
			ID:             "a1",
			Kind:           moplan.ActionKindRelocate,
			SourceID:       "mkv2",
			SourceName:     base + ".mkv",
			SourceParentID: "d2",
			TargetParentID: "d1",
			TargetName:     "千与千寻 (2001) [1080p H.264 PCM 2.0].mkv",
			Metadata: map[string]any{
				"_resolved_target_parent_id": "d1",
				"mode":                       "rename",
			},
		}},
		Diagnostics: map[string]any{
			"meta_followers": []map[string]any{{
				"source_dir_id": "d2",
				"old_base":      base,
				"match_bases":   []string{base},
				"new_base":      "千与千寻 (2001) [1080p H.264 PCM 2.0]",
				"depend_on":     "a1",
				"meta_exts":     []string{"nfo", "jpg", "png", "srt"},
				"action_type":   "rename",
			}},
		},
	}
	// 手动编辑预览后，旧计划中的 new_base 已过期。
	const edited = "千与千寻 (2001) [H.264 修订版]"
	plan.Actions[0].TargetName = edited + ".mkv"
	ex := executor.New(context.Background(), fs, plan, 1, false, func(msg string) { t.Log(msg) }, nil)
	if _, err := ex.Apply(); err != nil {
		t.Fatal(err)
	}
	if len(fs.dirs["d2"]) != 0 {
		t.Fatalf("losing dir should be empty after meta move, got %v", fs.dirs["d2"])
	}
	for _, suffix := range []string{".mkv", ".nfo", ".zh.srt", "-poster.jpg"} {
		found := false
		for _, item := range fs.dirs["d1"] {
			if item.Name == edited+suffix {
				found = true
				break
			}
		}
		if !found {
			t.Fatalf("metadata %q not found under d1, items=%v", suffix, fs.dirs["d1"])
		}
	}
}

type plannerMockTMDB struct {
	searchFn func(query string, year *int) []map[string]any
}

func (m *plannerMockTMDB) ValidateConnection(context.Context) bool { return true }

func (m *plannerMockTMDB) Search(_ context.Context, query string, year *int, _ string) ([]json.RawMessage, error) {
	var results []map[string]any
	if m.searchFn != nil {
		results = m.searchFn(query, year)
	}
	out := make([]json.RawMessage, 0, len(results))
	for _, item := range results {
		b, _ := json.Marshal(item)
		out = append(out, b)
	}
	return out, nil
}

func (m *plannerMockTMDB) Lookup(context.Context, string, string) (json.RawMessage, error) {
	return nil, nil
}

func (m *plannerMockTMDB) FetchTVSeasons(context.Context, string) ([]json.RawMessage, error) {
	return nil, nil
}

type simulatedFS struct {
	dirs    map[string][]domain.FileItem
	deleted []string
}

func (m *simulatedFS) List(_ context.Context, _ int64, parentID string, _ bool) ([]domain.FileItem, error) {
	return append([]domain.FileItem(nil), m.dirs[parentID]...), nil
}

func (m *simulatedFS) MoveFiles(_ context.Context, _ int64, fileIDs []string, targetParentID, sourceParentID string) error {
	idSet := map[string]struct{}{}
	for _, id := range fileIDs {
		idSet[id] = struct{}{}
	}
	keep := make([]domain.FileItem, 0)
	for _, item := range m.dirs[sourceParentID] {
		if _, ok := idSet[item.ID]; ok {
			m.dirs[targetParentID] = append(m.dirs[targetParentID], item)
			continue
		}
		keep = append(keep, item)
	}
	m.dirs[sourceParentID] = keep
	return nil
}

func (m *simulatedFS) RenameFile(_ context.Context, _ int64, fileID, newName, parentID string) error {
	for i, item := range m.dirs[parentID] {
		if item.ID == fileID {
			item.Name = newName
			m.dirs[parentID][i] = item
			return nil
		}
	}
	return fmt.Errorf("rename miss %s", fileID)
}

func (m *simulatedFS) CreateFolder(_ context.Context, _ int64, parentID, name string) (*domain.FileItem, error) {
	item := domain.FileItem{ID: parentID + "/" + name, Name: name, IsDir: true}
	if m.dirs[item.ID] == nil {
		m.dirs[item.ID] = []domain.FileItem{}
	}
	m.dirs[parentID] = append(m.dirs[parentID], item)
	return &item, nil
}

func (m *simulatedFS) DeleteFiles(_ context.Context, _ int64, fileIDs []string, parentID string) error {
	idSet := map[string]struct{}{}
	for _, id := range fileIDs {
		idSet[id] = struct{}{}
		m.deleted = append(m.deleted, id)
		delete(m.dirs, id)
	}
	if parentID == "" {
		return nil
	}
	keep := make([]domain.FileItem, 0, len(m.dirs[parentID]))
	for _, item := range m.dirs[parentID] {
		if _, ok := idSet[item.ID]; !ok {
			keep = append(keep, item)
		}
	}
	m.dirs[parentID] = keep
	return nil
}

func (m *simulatedFS) Info(_ context.Context, _ int64, fileID string) (*domain.FileItem, error) {
	return nil, nil
}

func TestManualTMDBMatchReplansAndAppliesUnmatchedWork(t *testing.T) {
	fs := &simulatedFS{dirs: map[string][]domain.FileItem{
		"root": {
			{ID: "target", Name: "整理目标", IsDir: true},
			{ID: "work", Name: "未识别作品 (2026)", IsDir: true},
		},
		"target": {},
		"work": {
			{ID: "video1", Name: "未识别作品.2026.1080p.mkv"},
		},
	}}
	cfg := planner.TaskConfig{
		TargetDirectoryID: "root",
		TargetRootID:      "target",
		ActionType:        "move",
		MediaType:         "auto",
		RenameMarker:      "tmdb",
		UseTMDB:           true,
		Recursive:         true,
	}
	settings := planner.Settings{"mo_tmdb_api_key": "test-key"}
	missingTMDB := &plannerMockTMDB{searchFn: func(string, *int) []map[string]any {
		return nil
	}}
	initialPlanner := planner.New(
		context.Background(), fs, 1, cfg, settings, "task-manual-match",
		missingTMDB, func(string) {}, nil, func() error { return nil },
	)
	initialPlan, err := initialPlanner.Build()
	if err != nil {
		t.Fatal(err)
	}
	needsMatch, _ := initialPlan.Diagnostics["needs_match"].([]map[string]any)
	if len(needsMatch) != 1 {
		t.Fatalf("初始计划应有 1 个待手动匹配作品: %+v", initialPlan.Diagnostics["needs_match"])
	}
	for _, action := range initialPlan.Actions {
		if tmdbID, ok := action.Metadata["tmdb_id"]; ok && strings.TrimSpace(fmt.Sprint(tmdbID)) != "" {
			t.Fatalf("模拟未匹配计划不应包含 TMDB ID: %+v", action)
		}
	}

	entry := needsMatch[0]
	matchedPlanner := planner.New(
		context.Background(), fs, 1, cfg, settings, "task-manual-match",
		nil, func(string) {}, nil, func() error { return nil },
	)
	matchedPlan, err := matchedPlanner.ReplanMatchedGroup(planner.ManualMatchGroup{
		GroupUID:  fmt.Sprint(entry["group_uid"]),
		MediaKind: "movie",
		DirID:     fmt.Sprint(entry["dir_id"]),
		DirName:   fmt.Sprint(entry["dir_name"]),
		Title:     fmt.Sprint(entry["title"]),
	}, map[string]any{
		"id":             999001,
		"title":          "模拟电影",
		"original_title": "Mock Movie",
		"release_date":   "2026-01-02",
		"media_type":     "movie",
	})
	if err != nil {
		t.Fatal(err)
	}

	var fileAction *moplan.PlanAction
	for i := range matchedPlan.Actions {
		action := &matchedPlan.Actions[i]
		if action.SourceID == "video1" {
			fileAction = action
			break
		}
	}
	if fileAction == nil || fmt.Sprint(fileAction.Metadata["tmdb_id"]) != "999001" {
		t.Fatalf("手动匹配后未生成带 TMDB ID 的文件动作: %+v", matchedPlan.Actions)
	}
	if !strings.Contains(fileAction.TargetName, "模拟电影 - Mock Movie (2026)") {
		t.Fatalf("手动匹配后文件名不正确: %q", fileAction.TargetName)
	}

	ex := executor.New(context.Background(), fs, matchedPlan, 1, false, func(msg string) { t.Log(msg) }, nil)
	if _, err := ex.Apply(); err != nil {
		t.Fatal(err)
	}
	// 以动作状态判断失败。
	for _, action := range matchedPlan.Actions {
		if action.Status == "failed" {
			t.Fatalf("执行手动匹配计划失败: %s (%s)", action.ID, action.Error)
		}
	}
	newWorkDirID := "target/模拟电影 (2026) {tmdb-999001}"
	if len(fs.dirs[newWorkDirID]) != 1 || !strings.Contains(fs.dirs[newWorkDirID][0].Name, "模拟电影 - Mock Movie (2026)") {
		t.Fatalf("执行后媒体文件未正确移动和改名: %+v", fs.dirs[newWorkDirID])
	}
	foundWorkDir := false
	for _, item := range fs.dirs["target"] {
		if item.ID == newWorkDirID && item.Name == "模拟电影 (2026) {tmdb-999001}" {
			foundWorkDir = true
			break
		}
	}
	if !foundWorkDir {
		t.Fatalf("执行后作品目录未正确移动和改名: target=%+v root=%+v", fs.dirs["target"], fs.dirs["root"])
	}
}

func TestApplyDeletesEmptyCategoryDirsAfterMove(t *testing.T) {
	fs := &simulatedFS{dirs: map[string][]domain.FileItem{
		"root": {
			{ID: "movie_cat", Name: "电影", IsDir: true},
			{ID: "tv_cat", Name: "电视剧", IsDir: true},
		},
		"movie_cat":  {{ID: "movie_work", Name: "天堂的张望 (2020)", IsDir: true}},
		"movie_work": {{ID: "m1", Name: "天堂的张望.mp4"}},
		"tv_cat":     {{ID: "tv_show", Name: "钢铁森林 (2026)", IsDir: true}},
		"tv_show":    {{ID: "season1", Name: "Season 01", IsDir: true}},
		"season1": {
			{ID: "e1", Name: "钢铁森林 (2026) S01E01.mkv"},
			{ID: "e2", Name: "钢铁森林 (2026) S01E02.mkv"},
		},
		"target": {},
	}}
	p := planner.New(
		context.Background(),
		fs,
		1,
		planner.TaskConfig{
			TargetDirectoryID: "root",
			TargetRootID:      "target",
			ActionType:        "move",
			MediaType:         "auto",
			UseTMDB:           false,
			Recursive:         true,
		},
		planner.Settings{},
		"task-test",
		nil,
		func(string) {},
		nil,
		func() error { return nil },
	)
	plan, err := p.Build()
	if err != nil {
		t.Fatal(err)
	}
	ex := executor.New(context.Background(), fs, plan, 1, false, func(msg string) { t.Log(msg) }, nil)
	if _, err := ex.Apply(); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"movie_cat", "tv_cat"} {
		if !containsStr(fs.deleted, id) {
			t.Fatalf("expected delete of %s, deleted=%v root=%v", id, fs.deleted, fs.dirs["root"])
		}
	}
	for _, item := range fs.dirs["root"] {
		if item.ID == "movie_cat" || item.ID == "tv_cat" {
			t.Fatalf("category dir still listed under root: %+v", fs.dirs["root"])
		}
	}
}

func containsStr(list []string, v string) bool {
	for _, s := range list {
		if s == v {
			return true
		}
	}
	return false
}

func TestExecMoveAndRenameDirWholeMove(t *testing.T) {
	fs := &mockExecFS{dirs: map[string][]domain.FileItem{
		"root": {
			{ID: "trg", Name: "整理目标", IsDir: true},
			{ID: "src", Name: "旧文件夹", IsDir: true},
		},
		"src": {
			{ID: "f1", Name: "movie.mkv"},
		},
		"trg": {},
	}}
	plan := &moplan.Plan{
		TaskID: "t1",
		Actions: []moplan.PlanAction{
			{
				ID:             "a1",
				Kind:           moplan.ActionKindMoveAndRenameDir,
				SourceID:       "src",
				SourceName:     "旧文件夹",
				SourceParentID: "root",
				TargetParentID: "trg",
				TargetName:     "新文件夹",
				Metadata:       map[string]any{"is_work_dir": true, "whole_dir_optimization": true},
			},
			{
				ID:             "a2",
				Kind:           moplan.ActionKindRelocate,
				SourceID:       "f1",
				SourceName:     "movie.mkv",
				SourceParentID: "src",
				TargetParentID: "ref:a1",
				TargetName:     "movie.mkv",
			},
		},
	}
	ex := executor.New(context.Background(), fs, plan, 1, false, func(string) {}, nil)
	if _, err := ex.Apply(); err != nil {
		t.Fatal(err)
	}
	found := false
	for _, item := range fs.dirs["trg"] {
		if item.ID == "src" && item.Name == "新文件夹" {
			found = true
		}
	}
	if !found {
		t.Fatalf("expected renamed work dir under trg, trg=%v src=%v", fs.dirs["trg"], fs.dirs["root"])
	}
	if len(fs.dirs["src"]) != 1 {
		t.Fatalf("files should remain inside moved dir, got %v", fs.dirs["src"])
	}
}

type flakyMoveFS struct {
	mockExecFS
	failMove bool
}

func (m *flakyMoveFS) MoveFiles(ctx context.Context, accountID int64, fileIDs []string, targetParentID, sourceParentID string) error {
	err := m.mockExecFS.MoveFiles(ctx, accountID, fileIDs, targetParentID, sourceParentID)
	if m.failMove {
		return fmt.Errorf("simulated move error")
	}
	return err
}

func TestSafeMoveVerifyAfterFalseError(t *testing.T) {
	fs := &flakyMoveFS{
		mockExecFS: mockExecFS{dirs: map[string][]domain.FileItem{
			"root": {{ID: "trg", Name: "target", IsDir: true}, {ID: "f1", Name: "a.mkv"}},
			"trg":  {},
		}},
		failMove: true,
	}
	plan := &moplan.Plan{
		TaskID: "t1",
		Actions: []moplan.PlanAction{{
			ID:             "a1",
			Kind:           moplan.ActionKindRelocate,
			SourceID:       "f1",
			SourceName:     "a.mkv",
			SourceParentID: "root",
			TargetParentID: "trg",
			TargetName:     "a.mkv",
			Metadata:       map[string]any{"_resolved_target_parent_id": "trg"},
		}},
	}
	ex := executor.New(context.Background(), fs, plan, 1, false, func(string) {}, nil)
	if _, err := ex.Apply(); err != nil {
		t.Fatal(err)
	}
	if plan.Actions[0].Status != "done" {
		t.Fatalf("status = %q err=%q", plan.Actions[0].Status, plan.Actions[0].Error)
	}
	if len(fs.dirs["trg"]) != 1 {
		t.Fatalf("file should be in trg after verify, trg=%v root=%v", fs.dirs["trg"], fs.dirs["root"])
	}
}

type postMoveMutationFS struct {
	simulatedFS
	afterMove func()
}

func (m *postMoveMutationFS) MoveFiles(ctx context.Context, accountID int64, fileIDs []string, targetParentID, sourceParentID string) error {
	if err := m.simulatedFS.MoveFiles(ctx, accountID, fileIDs, targetParentID, sourceParentID); err != nil {
		return err
	}
	for i, item := range m.dirs[targetParentID] {
		if strings.HasPrefix(item.ID, sourceParentID+"/") {
			m.dirs[targetParentID][i].ID = targetParentID + "/" + item.Name
		}
	}
	if m.afterMove != nil {
		m.afterMove()
	}
	return nil
}

func TestApplyRechecksSourceAndConflictAfterMove(t *testing.T) {
	const sourceDir, targetDir = "/src", "/dst"
	const movedSource, targetID = "/dst/b.mkv", "/dst/new-b.mkv"
	for _, tc := range []struct {
		name, status, keepDir                     string
		targetIsDir, replaceTarget, replaceSource bool
		noOverwrite                               bool
	}{
		{name: "移动后新同名且未开启覆盖", status: "skipped", noOverwrite: true},
		{name: "移动后出现同名目录", status: "skipped", keepDir: targetID, targetIsDir: true},
		{name: "清单缓存后目标变为目录", status: "skipped", keepDir: targetID, replaceTarget: true},
		{name: "移动后源文件变为目录", status: "failed", keepDir: movedSource, replaceSource: true},
		{name: "移动后出现同名文件仍可覆盖", status: "done"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fs := &postMoveMutationFS{simulatedFS: simulatedFS{dirs: map[string][]domain.FileItem{
				sourceDir: {{ID: "/src/a.mkv", Name: "a.mkv"}, {ID: "/src/b.mkv", Name: "b.mkv"}},
			}}}
			markDirectory := func(id string) {
				for i, item := range fs.dirs[targetDir] {
					if item.ID == id {
						fs.dirs[targetDir][i].IsDir = true
						fs.dirs[id] = []domain.FileItem{{ID: id + "/keep.txt", Name: "keep.txt"}}
						return
					}
				}
				t.Fatalf("找不到测试目录位置 %s", id)
			}
			fs.afterMove = func() {
				fs.dirs[targetDir] = append(fs.dirs[targetDir], domain.FileItem{ID: targetID, Name: "new-b.mkv"})
				if tc.targetIsDir {
					markDirectory(targetID)
				}
				if tc.replaceSource {
					markDirectory(movedSource)
				}
			}
			log := func(message string) {
				if tc.replaceTarget && strings.Contains(message, "a.mkv（同名免改）") {
					markDirectory(targetID)
				}
			}
			plan := &moplan.Plan{Actions: []moplan.PlanAction{
				{ID: "a", Kind: moplan.ActionKindRelocate, SourceID: "/src/a.mkv", SourceName: "a.mkv", SourceParentID: sourceDir, TargetParentID: targetDir, TargetName: "a.mkv"},
				{ID: "b", Kind: moplan.ActionKindRelocate, SourceID: "/src/b.mkv", SourceName: "b.mkv", SourceParentID: sourceDir, TargetParentID: targetDir, TargetName: "new-b.mkv"},
			}}
			if _, err := executor.New(t.Context(), fs, plan, 1, !tc.noOverwrite, log, nil).Apply(); err != nil {
				t.Fatal(err)
			}
			if first, action := plan.Actions[0], plan.Actions[1]; first.Status != "done" || action.Status != tc.status {
				t.Fatalf("移动后整理状态异常：%+v", plan.Actions)
			}
			if tc.noOverwrite {
				if plan.Actions[1].SkipKind != moplan.SkipNormal || len(fs.deleted) != 0 || len(fs.dirs[targetDir]) != 3 {
					t.Fatalf("未开启覆盖应正常跳过并保留文件：%+v，目标=%+v", plan.Actions[1], fs.dirs[targetDir])
				}
				return
			}
			if tc.status == "skipped" && plan.Actions[1].SkipKind != moplan.SkipAbnormal {
				t.Fatalf("同名目录冲突应列为需关注：%+v", plan.Actions[1])
			}
			if tc.keepDir == "" {
				if !slices.Equal(fs.deleted, []string{targetID}) || len(fs.dirs[targetDir]) != 2 || fs.dirs[targetDir][1].Name != "new-b.mkv" {
					t.Fatalf("普通文件应正常覆盖：删除=%v，目标=%+v", fs.deleted, fs.dirs[targetDir])
				}
				return
			}
			if len(fs.deleted) != 0 || len(fs.dirs[targetDir]) != 3 || len(fs.dirs[tc.keepDir]) != 1 {
				t.Fatalf("源文件和同名项应保持移动后的状态：删除=%v，目标=%+v", fs.deleted, fs.dirs)
			}
		})
	}
}

func TestApplyDoesNotOverwriteAnotherPlannedSource(t *testing.T) {
	for _, tc := range []struct{ name, targetDir, firstID, secondID string }{
		{name: "原地改名", targetDir: "/src", firstID: "file-a", secondID: "file-b"},
		{name: "移动后稳定 ID", targetDir: "/dst", firstID: "file-a", secondID: "file-b"},
		{name: "移动后路径 ID", targetDir: "/dst", firstID: "/src/a.mkv", secondID: "/src/b.mkv"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fs := &postMoveMutationFS{simulatedFS: simulatedFS{dirs: map[string][]domain.FileItem{
				"/src": {{ID: tc.firstID, Name: "a.mkv"}, {ID: tc.secondID, Name: "b.mkv"}},
			}}}
			plan := &moplan.Plan{Actions: []moplan.PlanAction{
				{ID: "a", Kind: moplan.ActionKindRelocate, SourceID: tc.firstID, SourceName: "a.mkv", SourceParentID: "/src", TargetParentID: tc.targetDir, TargetName: "b.mkv"},
				{ID: "b", Kind: moplan.ActionKindRelocate, SourceID: tc.secondID, SourceName: "b.mkv", SourceParentID: "/src", TargetParentID: tc.targetDir, TargetName: "c.mkv"},
			}}
			if _, err := executor.New(t.Context(), fs, plan, 1, true, nil, nil).Apply(); err != nil {
				t.Fatal(err)
			}
			if a, b := plan.Actions[0], plan.Actions[1]; a.Status != "skipped" || a.SkipKind != moplan.SkipAbnormal || !strings.Contains(a.Error, "源文件") || b.Status != "done" {
				t.Fatalf("应跳过冲突项并继续整理另一源文件：%+v", plan.Actions)
			}
			items := fs.dirs[tc.targetDir]
			if len(fs.deleted) != 0 || len(items) != 2 || items[0].Name != "a.mkv" || items[1].Name != "c.mkv" {
				t.Fatalf("两份源文件均应保留：删除=%v，目标=%+v", fs.deleted, items)
			}
		})
	}
}

type rejectedMoveFS struct{ *simulatedFS }

func (*rejectedMoveFS) MoveFiles(context.Context, int64, []string, string, string) error {
	return errors.New("移动被拒绝")
}

func TestFailedMoveDoesNotClaimExistingFile(t *testing.T) {
	for _, ids := range [][2]string{{"source", "old"}, {"/src/a.mkv", "/dst/a.mkv"}} {
		t.Run(ids[0], func(t *testing.T) {
			t.Parallel()
			fs := &rejectedMoveFS{&simulatedFS{dirs: map[string][]domain.FileItem{
				"/src": {{ID: ids[0], Name: "a.mkv"}}, "/dst": {{ID: ids[1], Name: "a.mkv"}},
			}}}
			plan := &moplan.Plan{Actions: []moplan.PlanAction{{
				ID: "a", Kind: moplan.ActionKindRelocate, SourceParentID: "/src", SourceID: ids[0], SourceName: "a.mkv",
				TargetParentID: "/dst", TargetName: "b.mkv",
			}}}
			if _, err := executor.New(t.Context(), fs, plan, 1, false, nil, nil).Apply(); err != nil {
				t.Fatal(err)
			}
			if plan.Actions[0].Status != "failed" || fs.dirs["/dst"][0].Name != "a.mkv" || fs.dirs["/src"][0].Name != "a.mkv" {
				t.Fatalf("移动失败应保留两份原件：%+v，%v", plan.Actions, fs.dirs)
			}
		})
	}
}

func TestPartialMetadataMoveOnlyRenamesConfirmedFiles(t *testing.T) {
	fs := &tvMoveFS{simulatedFS: &simulatedFS{dirs: map[string][]domain.FileItem{
		"src": {{ID: "media", Name: "a.mkv"}, {ID: "meta1", Name: "a.nfo"}, {ID: "meta2", Name: "a.srt"}},
		"dst": {{ID: "other", Name: "a.srt"}},
	}}, mode: "部分成功"}
	plan := &moplan.Plan{Actions: []moplan.PlanAction{{
		ID: "a", Kind: moplan.ActionKindRelocate, SourceParentID: "src", SourceID: "media", SourceName: "a.mkv",
		TargetParentID: "dst", TargetName: "b.mkv",
	}}, Diagnostics: map[string]any{"meta_followers": []map[string]any{{
		"depend_on": "a", "old_base": "a", "source_dir_id": "src", "meta_exts": []string{"nfo", "srt"},
	}}}}
	if _, err := executor.New(t.Context(), fs, plan, 1, false, nil, nil).Apply(); err != nil {
		t.Fatal(err)
	}
	if len(fs.dirs["src"]) != 1 || fs.dirs["src"][0].Name != "a.srt" || fs.dirs["dst"][0].Name != "a.srt" ||
		!slices.ContainsFunc(fs.dirs["dst"], func(i domain.FileItem) bool { return i.ID == "meta1" && i.Name == "b.nfo" }) {
		t.Fatalf("只应改名已移入的 NFO：%v", fs.dirs)
	}
}

func TestUnresolvedParentIgnoresPreviewID(t *testing.T) {
	fs := &simulatedFS{dirs: map[string][]domain.FileItem{"src": {{ID: "a", Name: "a.mkv"}}}}
	plan := &moplan.Plan{Actions: []moplan.PlanAction{
		{ID: "dir", Kind: moplan.ActionKindEnsureDir, TargetParentID: "ref:missing", TargetName: "电影"},
		{ID: "move", Kind: moplan.ActionKindRelocate, SourceID: "a", SourceParentID: "src", SourceName: "a.mkv",
			TargetParentID: "ref:dir", TargetName: "b.mkv", Metadata: map[string]any{"_resolved_target_parent_id": "old"}},
	}}
	if _, err := executor.New(t.Context(), fs, plan, 1, false, nil, nil).Apply(); err != nil {
		t.Fatal(err)
	}
	if plan.Actions[1].Status != "failed" || len(fs.dirs["old"]) != 0 || len(fs.dirs["src"]) != 1 {
		t.Fatalf("不能沿用预览目录：%+v，%v", plan.Actions, fs.dirs)
	}
}

func TestOverwriteDoesNotInferMoveWhenSourceUnreadable(t *testing.T) {
	fs := &staleSourceFS{sourceErr: errors.New("源目录不可用"), simulatedFS: simulatedFS{dirs: map[string][]domain.FileItem{
		"target": {{ID: "target/old.mp4", Name: "old.mp4"}, {ID: "target/movie.mp4", Name: "movie.mp4"}},
	}}}
	plan := &moplan.Plan{Actions: []moplan.PlanAction{{
		ID: "a", Kind: moplan.ActionKindRelocate, SourceID: "source/old.mp4", SourceName: "old.mp4",
		SourceParentID: "source", TargetParentID: "target", TargetName: "movie.mp4",
	}}}
	if _, err := executor.New(t.Context(), fs, plan, 1, true, nil, nil).Apply(); err != nil {
		t.Fatal(err)
	}
	if plan.Actions[0].Status != "failed" || len(fs.deleted) != 0 || fs.moveCalls != 0 || len(fs.dirs["target"]) != 2 {
		t.Fatalf("源目录不可读时应保留目标两份文件：%+v，%v", plan.Actions, fs.dirs)
	}
}

type failWholeMoveSourceReadFS struct {
	*simulatedFS
	failParentID string
}

func (m *failWholeMoveSourceReadFS) MoveFiles(context.Context, int64, []string, string, string) error {
	return errors.New("移动被拒绝")
}

func (m *failWholeMoveSourceReadFS) List(ctx context.Context, accountID int64, parentID string, force bool) ([]domain.FileItem, error) {
	if parentID == m.failParentID {
		return nil, errors.New("源父目录不可读")
	}
	return m.simulatedFS.List(ctx, accountID, parentID, force)
}

func TestWholeDirMoveFailureDoesNotClaimExistingTargetDir(t *testing.T) {
	t.Run("path_id_conflict", func(t *testing.T) {
		fs := &rejectedMoveFS{&simulatedFS{dirs: map[string][]domain.FileItem{
			"/src":     {{ID: "/src/下载包", Name: "下载包", IsDir: true}},
			"/src/下载包": {{ID: "/src/下载包/movie.mkv", Name: "movie.mkv"}},
			"/dst":     {{ID: "/dst/下载包", Name: "下载包", IsDir: true}},
			"/dst/下载包": {{ID: "/dst/下载包/keep.txt", Name: "keep.txt"}},
		}}}
		plan := &moplan.Plan{Actions: []moplan.PlanAction{
			{
				ID: "a1", Kind: moplan.ActionKindMoveAndRenameDir,
				SourceID: "/src/下载包", SourceName: "下载包", SourceParentID: "/src",
				TargetParentID: "/dst", TargetName: "下载包 (2019)",
				Metadata: map[string]any{"is_work_dir": true, "whole_dir_optimization": true},
			},
			{
				ID: "a2", Kind: moplan.ActionKindRelocate,
				SourceID: "/src/下载包/movie.mkv", SourceName: "movie.mkv", SourceParentID: "/src/下载包",
				TargetParentID: "ref:a1", TargetName: "movie.mkv",
			},
		}}
		if _, err := executor.New(t.Context(), fs, plan, 1, false, nil, nil).Apply(); err != nil {
			t.Fatal(err)
		}
		if plan.Actions[0].Status != "failed" {
			t.Fatalf("路径型移动失败不应判成功：%+v", plan.Actions[0])
		}
		if len(fs.dirs["/dst"]) != 1 || fs.dirs["/dst"][0].Name != "下载包" || fs.dirs["/dst"][0].ID != "/dst/下载包" {
			t.Fatalf("目标原有目录不应被改名：%v", fs.dirs["/dst"])
		}
		if len(fs.dirs["/src"]) != 1 || fs.dirs["/src"][0].Name != "下载包" {
			t.Fatalf("源目录应保持不动：%v", fs.dirs["/src"])
		}
	})

	t.Run("stable_id_same_name_conflict", func(t *testing.T) {
		fs := &rejectedMoveFS{&simulatedFS{dirs: map[string][]domain.FileItem{
			"src_parent": {{ID: "src_dir", Name: "下载包", IsDir: true}},
			"src_dir":    {{ID: "f1", Name: "movie.mkv"}},
			"dst_parent": {{ID: "existing_dir", Name: "下载包", IsDir: true}},
		}}}
		plan := &moplan.Plan{Actions: []moplan.PlanAction{
			{
				ID: "a1", Kind: moplan.ActionKindMoveAndRenameDir,
				SourceID: "src_dir", SourceName: "下载包", SourceParentID: "src_parent",
				TargetParentID: "dst_parent", TargetName: "下载包 (2019)",
				Metadata: map[string]any{"is_work_dir": true, "whole_dir_optimization": true},
			},
			{
				ID: "a2", Kind: moplan.ActionKindRelocate,
				SourceID: "f1", SourceName: "movie.mkv", SourceParentID: "src_dir",
				TargetParentID: "ref:a1", TargetName: "movie.mkv",
			},
		}}
		if _, err := executor.New(t.Context(), fs, plan, 1, false, nil, nil).Apply(); err != nil {
			t.Fatal(err)
		}
		if plan.Actions[0].Status != "failed" {
			t.Fatalf("稳定 ID 移动失败不应凭同名认领目标目录：%+v", plan.Actions[0])
		}
		if len(fs.dirs["dst_parent"]) != 1 || fs.dirs["dst_parent"][0].ID != "existing_dir" || fs.dirs["dst_parent"][0].Name != "下载包" {
			t.Fatalf("目标原有同名目录不应被改名：%v", fs.dirs["dst_parent"])
		}
	})

	t.Run("stable_id_source_unreadable", func(t *testing.T) {
		fs := &failWholeMoveSourceReadFS{
			simulatedFS: &simulatedFS{dirs: map[string][]domain.FileItem{
				"src_parent": {{ID: "src_dir", Name: "下载包", IsDir: true}},
				"src_dir":    {{ID: "f1", Name: "movie.mkv"}},
				"dst_parent": {},
			}},
			failParentID: "src_parent",
		}
		plan := &moplan.Plan{Actions: []moplan.PlanAction{
			{
				ID: "a1", Kind: moplan.ActionKindMoveAndRenameDir,
				SourceID: "src_dir", SourceName: "下载包", SourceParentID: "src_parent",
				TargetParentID: "dst_parent", TargetName: "下载包 (2019)",
				Metadata: map[string]any{"is_work_dir": true, "whole_dir_optimization": true},
			},
			{
				ID: "a2", Kind: moplan.ActionKindRelocate,
				SourceID: "f1", SourceName: "movie.mkv", SourceParentID: "src_dir",
				TargetParentID: "ref:a1", TargetName: "movie.mkv",
			},
		}}
		if _, err := executor.New(t.Context(), fs, plan, 1, false, nil, nil).Apply(); err != nil {
			t.Fatal(err)
		}
		if plan.Actions[0].Status != "failed" {
			t.Fatalf("源父目录查询失败不应误判为已移走：%+v", plan.Actions[0])
		}
	})

	t.Run("stable_id_false_error_recovers", func(t *testing.T) {
		fs := &flakyMoveFS{
			mockExecFS: mockExecFS{dirs: map[string][]domain.FileItem{
				"root": {{ID: "trg", Name: "整理目标", IsDir: true}, {ID: "src", Name: "旧文件夹", IsDir: true}},
				"src":  {{ID: "f1", Name: "movie.mkv"}},
				"trg":  {{ID: "other", Name: "无关目录", IsDir: true}},
			}},
			failMove: true,
		}
		plan := &moplan.Plan{Actions: []moplan.PlanAction{
			{
				ID: "a1", Kind: moplan.ActionKindMoveAndRenameDir,
				SourceID: "src", SourceName: "旧文件夹", SourceParentID: "root",
				TargetParentID: "trg", TargetName: "新文件夹",
				Metadata: map[string]any{"is_work_dir": true, "whole_dir_optimization": true},
			},
			{
				ID: "a2", Kind: moplan.ActionKindRelocate,
				SourceID: "f1", SourceName: "movie.mkv", SourceParentID: "src",
				TargetParentID: "ref:a1", TargetName: "movie.mkv",
			},
		}}
		if _, err := executor.New(t.Context(), fs, plan, 1, false, nil, nil).Apply(); err != nil {
			t.Fatal(err)
		}
		if plan.Actions[0].Status != "done" {
			t.Fatalf("稳定 ID 假失败应能按同 ID 恢复：%+v", plan.Actions[0])
		}
		if !slices.ContainsFunc(fs.dirs["trg"], func(i domain.FileItem) bool { return i.ID == "src" && i.Name == "新文件夹" }) ||
			!slices.ContainsFunc(fs.dirs["trg"], func(i domain.FileItem) bool { return i.ID == "other" && i.Name == "无关目录" }) {
			t.Fatalf("应只改名源目录且保留无关目录：%v", fs.dirs["trg"])
		}
	})
}

type rejectOverwriteFS struct{ *simulatedFS }

func (fs *rejectOverwriteFS) DeleteFiles(context.Context, int64, []string, string) error {
	return errors.New("拒绝覆盖")
}
func TestRejectedOverwriteStopsRelocateAndSkipsDirectories(t *testing.T) {
	fs := &rejectOverwriteFS{&simulatedFS{dirs: map[string][]domain.FileItem{
		"src": {{ID: "a", Name: "a.mkv"}}, "dst": {{ID: "b", Name: "b.mkv"}},
	}}}
	plan := &moplan.Plan{Actions: []moplan.PlanAction{
		{ID: "skip", Kind: moplan.ActionKindEnsureDir, Status: "skipped", TargetParentID: "dst", TargetName: "skip"},
		{ID: "move", Kind: moplan.ActionKindRelocate, SourceID: "a", SourceName: "a.mkv", SourceParentID: "src", TargetParentID: "dst", TargetName: "b.mkv"},
		{ID: "cleanup", Kind: moplan.ActionKindDeleteEmptyDir, Status: "skipped", SourceID: "src"},
	}}
	if _, err := executor.New(t.Context(), fs, plan, 1, true, nil, nil).Apply(); err != nil {
		t.Fatal(err)
	}
	if len(fs.dirs["src"]) != 1 || len(fs.dirs["dst"]) != 1 || plan.Actions[1].Status != "failed" || plan.Actions[0].Status != "skipped" || plan.Actions[2].Status != "skipped" {
		t.Fatalf("错误执行了跳过或覆盖动作 %+v", plan.Actions)
	}
}

type rejectedRenameFS struct{ mockExecFS }

func (m *rejectedRenameFS) RenameFile(_ context.Context, _ int64, _, _, parent string) error {
	m.dirs[parent] = append(m.dirs[parent], domain.FileItem{ID: "/new.mkv", Name: "new.mkv"})
	return errors.New("目标已存在")
}
func TestFailedRenameKeepsExistingSource(t *testing.T) {
	fs := &rejectedRenameFS{mockExecFS{dirs: map[string][]domain.FileItem{"/": {{ID: "/old.mkv", Name: "old.mkv"}}}}}
	plan := &moplan.Plan{Actions: []moplan.PlanAction{{ID: "1", Kind: moplan.ActionKindRelocate, SourceID: "/old.mkv", SourceName: "old.mkv", SourceParentID: "/", TargetParentID: "/", TargetName: "new.mkv"}}}
	_, err := executor.New(t.Context(), fs, plan, 1, false, nil, nil).Apply()
	if err != nil || plan.Actions[0].Status != "failed" {
		t.Fatalf("误认改名成功 %+v %v", plan.Actions, err)
	}
}
