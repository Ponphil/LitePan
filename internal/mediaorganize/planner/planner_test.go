package planner_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"

	"litepan/internal/domain"
	"litepan/internal/mediaorganize"
	"litepan/internal/mediaorganize/moplan"
	"litepan/internal/mediaorganize/planner"
	"litepan/internal/mediaorganize/rules"
	"litepan/internal/mediaorganize/tmdb"
)

type mockFS struct {
	dirs map[string][]domain.FileItem
}

func (m *mockFS) List(_ context.Context, _ int64, parentID string, _ bool) ([]domain.FileItem, error) {
	return append([]domain.FileItem(nil), m.dirs[parentID]...), nil
}

type stalePlanFS struct {
	mockFS
	cached    map[string][]domain.FileItem
	refreshes map[string]int
}

func (m *stalePlanFS) List(ctx context.Context, accountID int64, dirID string, force bool) ([]domain.FileItem, error) {
	if force {
		m.refreshes[dirID]++
		m.cached[dirID] = m.dirs[dirID]
	}
	return append([]domain.FileItem(nil), m.cached[dirID]...), nil
}

func TestMovePlanRefreshesSourceAndTargetDirectories(t *testing.T) {
	media := domain.FileItem{ID: "source-file", Name: "The.Matrix.1999.1080p.WEB-DL.H264.mp4"}
	child := domain.FileItem{ID: "child", Name: "子目录", IsDir: true}
	fs := &stalePlanFS{
		mockFS: mockFS{dirs: map[string][]domain.FileItem{
			"source": {media, child},
			"target": {{ID: "work", Name: "The Matrix (1999)", IsDir: true}},
			"work":   {{ID: "current", Name: "The Matrix (1999).mp4"}},
		}},
		cached: map[string][]domain.FileItem{
			"source": {media, child, {ID: "ghost-root", Name: "Interstellar.2014.mp4"}},
			"child":  {{ID: "ghost-child", Name: "Inception.2010.mp4"}},
			"work":   {{ID: "ghost-target", Name: "The Matrix (1999).mp4"}},
		},
		refreshes: map[string]int{},
	}
	p := planner.New(t.Context(), fs, 1, planner.TaskConfig{
		TargetDirectoryID: "source", TargetRootID: "target", ActionType: "move", MediaType: "movie",
		Recursive: true, FileExtensions: "mp4", OverwriteExisting: true,
	}, planner.Settings{"mo_media_tag_order": "[]"}, "fresh-plan", nil, nil, nil, nil)
	plan, err := p.Build()
	if err != nil {
		t.Fatal(err)
	}
	for _, dir := range []string{"source", "child", "target", "work"} {
		if fs.refreshes[dir] != 1 {
			t.Fatalf("目录 %s 应仅强刷一次，实际=%v", dir, fs.refreshes)
		}
	}
	var files int
	for _, action := range plan.Actions {
		if action.Kind != moplan.ActionKindRelocate {
			continue
		}
		files++
		if action.SourceID != media.ID || action.Metadata["_resolved_target_parent_id"] != "work" || action.Status == "skipped" {
			t.Fatalf("预览应使用当前源文件和当前同名目标：%+v", action)
		}
	}
	if files != 1 {
		t.Fatalf("已删除的缓存文件不应生成移动动作，移动动作=%d", files)
	}
}

type mockTMDB struct {
	searchFn     func(query string, year *int) []map[string]any
	searchErr    error
	lookupFn     func(id string) map[string]any
	lookupErr    error
	seasonsErr   error
	connectionOK *bool
	seasonCalls  int
}

func (m *mockTMDB) ValidateConnection(context.Context) bool {
	if m.connectionOK != nil {
		return *m.connectionOK
	}
	return true
}

func (m *mockTMDB) Search(_ context.Context, query string, year *int, _ string) ([]json.RawMessage, error) {
	if m.searchErr != nil {
		return nil, m.searchErr
	}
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

func (m *mockTMDB) Lookup(_ context.Context, tmdbID string, _ string) (json.RawMessage, error) {
	if m.lookupErr != nil {
		return nil, m.lookupErr
	}
	if m.lookupFn != nil {
		if item := m.lookupFn(tmdbID); item != nil {
			b, _ := json.Marshal(item)
			return b, nil
		}
	}
	return nil, nil
}

func (m *mockTMDB) FetchTVSeasons(context.Context, string) ([]json.RawMessage, error) {
	m.seasonCalls++
	if m.seasonsErr != nil {
		return nil, m.seasonsErr
	}
	return nil, nil
}

func TestPlanDoesNotFetchTVSeasonsWhenTMDBIsDisabledOrUnavailable(t *testing.T) {
	for _, tt := range []struct {
		name    string
		useTMDB bool
	}{
		{name: "任务关闭 TMDB", useTMDB: false},
		{name: "TMDB 不可达", useTMDB: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			connectionOK := false
			tmdb := &mockTMDB{connectionOK: &connectionOK}
			fs := &mockFS{dirs: map[string][]domain.FileItem{
				"root":    {{ID: "show", Name: "钢铁森林 (2026) {tmdb-281392}", IsDir: true}},
				"show":    {{ID: "season1", Name: "Season 01", IsDir: true}, {ID: "special", Name: "番外篇", IsDir: true}},
				"special": {{ID: "sp01", Name: "钢铁森林.S00E01.mkv"}},
				"season1": {{
					ID:   "ep01",
					Name: "钢铁森林.S01E01.mkv",
				}},
			}}
			p := planner.New(
				context.Background(),
				fs,
				1,
				planner.TaskConfig{
					TargetDirectoryID: "root",
					ActionType:        "rename",
					MediaType:         "auto",
					RenameMarker:      "tmdb",
					UseTMDB:           tt.useTMDB,
					Recursive:         true,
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
			if tmdb.seasonCalls != 0 {
				t.Fatalf("TMDB 关闭或不可达时不应请求季信息，实际 %d 次", tmdb.seasonCalls)
			}
			var fileAction *moplan.PlanAction
			for i := range plan.Actions {
				if plan.Actions[i].SourceID == "ep01" {
					fileAction = &plan.Actions[i]
					break
				}
			}
			if fileAction == nil {
				t.Fatalf("离线模式仍应生成文件整理动作，actions=%+v skipped=%+v", plan.Actions, plan.Skipped)
			}
			if got := fmt.Sprint(fileAction.Metadata["tmdb_id"]); got != "281392" {
				t.Fatalf("应保留原有 TMDB ID，实际=%q", got)
			}
		})
	}
}

func newTestPlanner(fs *mockFS, tmdb planner.TMDBClient, rootID string) *planner.Planner {
	return planner.New(
		context.Background(),
		fs,
		1,
		planner.TaskConfig{
			TargetDirectoryID: rootID,
			ActionType:        "rename",
			MediaType:         "auto",
			RenameMarker:      "tmdb",
			UseTMDB:           true,
			Recursive:         true,
		},
		planner.Settings{
			"mo_tmdb_api_key": "test-key",
		},
		"task-test",
		tmdb,
		func(string) {},
		nil,
		func() error { return nil },
	)
}

func TestGlobalExtensionsOverrideTaskSnapshot(t *testing.T) {
	p := planner.New(
		context.Background(),
		nil,
		1,
		planner.TaskConfig{
			FileExtensions:     rules.DefaultMediaExtensions,
			MetadataExtensions: rules.DefaultMetadataExtensions,
		},
		planner.Settings{
			"mo_file_extensions":     rules.DefaultMediaExtensions + ";vob",
			"mo_metadata_extensions": rules.DefaultMetadataExtensions + ";xml",
		},
		"task-test",
		nil,
		nil,
		nil,
		nil,
	)
	if !planner.ExtensionEnabledForTest(p, "vob", false) {
		t.Fatal("全局媒体后缀新增 vob 后应立即生效")
	}
	if !planner.ExtensionEnabledForTest(p, "xml", true) {
		t.Fatal("全局元数据后缀新增 xml 后应立即生效")
	}
}

func TestEmptyMediaTagOrderDoesNotRestoreDefaultTags(t *testing.T) {
	fs := &mockFS{dirs: map[string][]domain.FileItem{
		"root": {{
			ID:   "f1",
			Name: "千与千寻.2001.2160p.H265.AAC.mkv",
		}},
	}}
	p := planner.New(
		context.Background(),
		fs,
		1,
		planner.TaskConfig{
			TargetDirectoryID: "root",
			ActionType:        "rename",
			MediaType:         "movie",
			RenameMarker:      "off",
			UseTMDB:           false,
			Recursive:         true,
		},
		planner.Settings{"mo_media_tag_order": "[]"},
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
	for _, action := range plan.Actions {
		if action.SourceID != "f1" {
			continue
		}
		if strings.Contains(action.TargetName, "[") || strings.Contains(action.TargetName, "]") {
			t.Fatalf("媒体标签全部关闭后文件名不应包含方括号，实际 %q", action.TargetName)
		}
		return
	}
	t.Fatalf("未生成文件整理动作: actions=%+v skipped=%+v", plan.Actions, plan.Skipped)
}

func TestGroupSpiritedAwayDirs(t *testing.T) {
	dirA := "千与千寻 蓝光原盘REMUX 国日双音 内封简日字幕"
	dirB := "[4K][DBD-Raws&诸神字幕组][千与千寻][2160P][BDRip][简繁中日内封][FLAC]"
	p := newTestPlanner(nil, nil, "root")
	entries := []planner.BatchEntryForTest{
		{
			Item:      domain.FileItem{ID: "f1", Name: "movie1.mkv"},
			Ancestors: []rules.Ancestor{{ID: "d1", Name: dirA}},
		},
		{
			Item:      domain.FileItem{ID: "f2", Name: "movie2.mkv"},
			Ancestors: []rules.Ancestor{{ID: "d2", Name: dirB}},
		},
	}
	groups, skips := planner.GroupEntriesForTestExport(p, entries)
	if len(skips) > 0 {
		t.Fatalf("unexpected skips: %+v", skips)
	}
	if len(groups) != 2 {
		t.Fatalf("want 2 movie groups, got %d", len(groups))
	}
	for key := range groups {
		if key.MediaKind != "movie" {
			t.Fatalf("want movie group, got %q", key.MediaKind)
		}
		if !strings.Contains(key.Title, "千与千寻") {
			t.Fatalf("unexpected title %q", key.Title)
		}
	}
}

// 回归：自定义命名的「合集」容器目录不应被当成单部电影目录。
// 否则目录内多部不同影片会被合并成一个作品，只匹配一次 TMDB，
// 最终多条记录指向同一个目标名。
func TestGroupCollectionContainerDirKeepsFilesSeparate(t *testing.T) {
	coll := rules.Ancestor{ID: "d-coll", Name: "黑夜传说合集"}
	p := newTestPlanner(nil, nil, "root-movie")
	entries := []planner.BatchEntryForTest{
		{Item: domain.FileItem{ID: "f1", Name: "黑夜传说.iso"}, Ancestors: []rules.Ancestor{coll}},
		{Item: domain.FileItem{ID: "f2", Name: "黑夜传说2：进化.iso"}, Ancestors: []rules.Ancestor{coll}},
		{Item: domain.FileItem{ID: "f3", Name: "黑夜传说3：狼族崛起.iso"}, Ancestors: []rules.Ancestor{coll}},
	}
	groups, skips := planner.GroupEntriesForTestExport(p, entries)
	if len(skips) > 0 {
		t.Fatalf("unexpected skips: %+v", skips)
	}
	if len(groups) != len(entries) {
		t.Fatalf("合集目录内 %d 个不同影片应各自成组，实际 %d 组: %+v", len(entries), len(groups), groups)
	}
	for key, n := range groups {
		if key.DirID != "" {
			t.Fatalf("合集目录不应作为电影目录，实际 dirID=%q dirName=%q", key.DirID, key.DirName)
		}
		if n != 1 {
			t.Fatalf("每组应只有 1 个文件，实际 title=%q count=%d", key.Title, n)
		}
	}
}

// 回归：rename 模式下，合集容器目录里的散落影片也要各自建好作品文件夹
// （否则原地改名后仍不符合刮削结构）；同时合集目录只是多了子文件夹、
// 并没有被搬空，不能给它生成清理动作。
func TestRenamePlacesCollectionMoviesIntoWorkDirs(t *testing.T) {
	fs := &mockFS{dirs: map[string][]domain.FileItem{
		"root": {domain.FileItem{ID: "d-coll", Name: "黑夜传说合集", IsDir: true}},
		"d-coll": {
			domain.FileItem{ID: "c1", Name: "黑夜传说.iso"},
			domain.FileItem{ID: "c2", Name: "黑夜传说2：进化.iso"},
		},
	}}
	tmdb := &mockTMDB{searchFn: func(q string, _ *int) []map[string]any {
		return []map[string]any{{"id": 100, "title": q, "release_date": "2003-01-01"}}
	}}
	p := newTestPlanner(fs, tmdb, "root")
	plan, err := p.Build()
	if err != nil {
		t.Fatalf("build err %v", err)
	}
	workDirs := 0
	relocated := 0
	for _, a := range plan.Actions {
		switch a.Kind {
		case moplan.ActionKindEnsureDir:
			if a.TargetParentID != "d-coll" {
				t.Fatalf("作品文件夹应建在合集目录内，实际目标父目录 %q", a.TargetParentID)
			}
			workDirs++
		case moplan.ActionKindRelocate:
			relocated++
		case moplan.ActionKindDeleteEmptyDir:
			t.Fatalf("合集目录只是多了子文件夹、并未被搬空，不应生成清理动作: %+v", a)
		}
	}
	if workDirs != 2 {
		t.Fatalf("want 2 个作品文件夹，got %d", workDirs)
	}
	if relocated != 2 {
		t.Fatalf("want 2 个文件移动动作，got %d", relocated)
	}
}

func TestGroupAnZhanWithoutYear(t *testing.T) {
	p := newTestPlanner(nil, nil, "root")
	entries := []planner.BatchEntryForTest{{
		Item:      domain.FileItem{ID: "f1", Name: "暗战.mkv"},
		Ancestors: []rules.Ancestor{{ID: "d1", Name: "暗战"}},
	}}
	groups, _ := planner.GroupEntriesForTestExport(p, entries)
	if len(groups) != 1 {
		t.Fatalf("want 1 group, got %d", len(groups))
	}
	for key := range groups {
		if key.Title != "暗战" {
			t.Fatalf("title = %q", key.Title)
		}
		if key.Year != nil {
			t.Fatalf("year should be nil, got %v", *key.Year)
		}
	}
}

func TestGroupScatteredISO(t *testing.T) {
	p := newTestPlanner(nil, nil, "root")
	entries := []planner.BatchEntryForTest{{
		Item: domain.FileItem{ID: "iso1", Name: "[爱乐之城 La La Land 2016][DIY简繁双语特效字幕][bb@HDSky][46.36GB].iso"},
	}}
	groups, _ := planner.GroupEntriesForTestExport(p, entries)
	if len(groups) != 1 {
		t.Fatalf("want 1 scattered group, got %d", len(groups))
	}
	for key := range groups {
		if key.DirID != "" {
			t.Fatalf("scattered group should have empty dir id, got %q", key.DirID)
		}
		if key.Year == nil || *key.Year != 2016 {
			t.Fatalf("year = %v", key.Year)
		}
	}
}

func TestDetectSameWorkDirConflicts(t *testing.T) {
	p := newTestPlanner(nil, nil, "root")
	p.SetScannedDirNames(map[string]string{"d2": "dir2"})
	p.SetActions([]moplan.PlanAction{
		{
			ID: "a1", Kind: moplan.ActionKindRelocate,
			SourceID: "d1", SourceName: "千与千寻 蓝光原盘REMUX",
			SourceParentID: "root", TargetParentID: "root",
			TargetName: "千与千寻 (2001) {tmdb-129}",
			Metadata:   map[string]any{"kind_label": "dir_rename"},
		},
		{
			ID: "a2", Kind: moplan.ActionKindRelocate,
			SourceID: "d2", SourceName: "[4K]千与千寻",
			SourceParentID: "root", TargetParentID: "root",
			TargetName: "千与千寻 (2001) {tmdb-129}",
			Metadata:   map[string]any{"kind_label": "dir_rename"},
		},
		{
			ID: "a3", Kind: moplan.ActionKindRelocate,
			SourceID: "f1", SourceName: "a.mkv",
			SourceParentID: "d2", TargetParentID: "d2",
			TargetName: "千与千寻 (2001) {tmdb-129} [tmdb-129].mkv",
		},
	})
	planner.DetectSameWorkDirConflicts(p)
	actions := p.Actions()
	// 确定性排序：d2 计划内文件更多（a3），应稳定胜出；d1 被并入
	if actions[0].Status != "skipped" || actions[0].SkipKind != moplan.SkipNormal {
		t.Fatalf("同作品目录归并应为正常跳过：%+v", actions[0])
	}
	if actions[1].Status == "skipped" {
		t.Fatalf("winning dir rename should not be skipped")
	}
	if actions[2].TargetParentID != "d2" {
		t.Fatalf("file should stay under winning dir d2, got %q", actions[2].TargetParentID)
	}
	hasDelete := false
	for _, a := range actions {
		if a.Kind == moplan.ActionKindDeleteEmptyDir {
			hasDelete = true
		}
	}
	_ = hasDelete
}

func TestDetectSameWorkDirConflictsKeepsSeasonFolder(t *testing.T) {
	p := newTestPlanner(nil, nil, "root")
	p.SetScannedDirNames(map[string]string{"show2025": "我叫赵甲第 (2025)"})
	p.SetActions([]moplan.PlanAction{
		{
			ID: "rename2022", Kind: moplan.ActionKindRelocate,
			SourceID: "show2022", SourceName: "我叫赵甲第 (2022) {tmdb-196615}",
			SourceParentID: "root", TargetParentID: "root",
			TargetName: "我叫赵甲第 (2022) {tmdb-196615}",
			Metadata:   map[string]any{"kind_label": "dir_rename"},
		},
		{
			ID: "rename2025", Kind: moplan.ActionKindRelocate,
			SourceID: "show2025", SourceName: "我叫赵甲第 (2025)",
			SourceParentID: "root", TargetParentID: "root",
			TargetName: "我叫赵甲第 (2022) {tmdb-196615}",
			Metadata:   map[string]any{"kind_label": "dir_rename"},
		},
		{
			ID: "season2", Kind: moplan.ActionKindEnsureDir,
			TargetParentID: "show2025", TargetName: "Season 02",
			Metadata: map[string]any{"is_season_dir": true, "season_index": 2},
		},
		{
			ID: "episode2", Kind: moplan.ActionKindRelocate,
			SourceID: "s02e01", SourceName: "我叫赵甲第2.2025.S02E01.mkv",
			SourceParentID: "show2025", TargetParentID: "ref:season2",
			TargetName: "我叫赵甲第 (2022) S02E01.mkv", DependsOn: []string{"season2"},
		},
	})

	planner.DetectSameWorkDirConflicts(p)
	actions := p.Actions()
	if actions[1].Status != "skipped" {
		t.Fatalf("2025 源目录应并入已命名的 2022 作品目录: %+v", actions[1])
	}
	if actions[2].TargetParentID != "show2022" || !containsString(actions[2].DependsOn, "rename2022") {
		t.Fatalf("Season 02 应改挂到胜出作品目录并等待其重命名: %+v", actions[2])
	}
	if actions[3].TargetParentID != "ref:season2" {
		t.Fatalf("第二季文件应保留 Season 02 目标层级: %+v", actions[3])
	}
}

func containsString(values []string, target string) bool {
	for _, value := range values {
		if value == target {
			return true
		}
	}
	return false
}

func TestTMDBAmbiguitySkipsGroup(t *testing.T) {
	fs := &mockFS{dirs: map[string][]domain.FileItem{
		"root": {
			{ID: "d1", Name: "暗战", IsDir: true},
		},
		"d1": {
			{ID: "f1", Name: "暗战.mkv"},
		},
	}}
	tmdb := &mockTMDB{
		searchFn: func(query string, year *int) []map[string]any {
			if year != nil {
				return nil
			}
			if query != "暗战" {
				return nil
			}
			return []map[string]any{
				{"id": 9615, "title": "暗战", "original_title": "The Sting II", "release_date": "1983-02-18"},
				{"id": 18781, "title": "暗战", "original_title": "Running Out of Time", "release_date": "1999-11-25"},
			}
		},
	}
	p := newTestPlanner(fs, tmdb, "root")
	plan, err := p.Build()
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.Skipped) != 1 {
		t.Fatalf("want 1 skipped item, got %d: %+v", len(plan.Skipped), plan.Skipped)
	}
	reason := plan.Skipped[0]["reason"].(string)
	if !strings.Contains(reason, "TMDB 存在多个版本") {
		t.Fatalf("reason = %q", reason)
	}
	if !strings.Contains(reason, "请给源文件夹补上年份后重试") {
		t.Fatalf("reason = %q", reason)
	}
}

func TestExplicitIdentityYearSelectsExactTMDBVersion(t *testing.T) {
	fs := &mockFS{dirs: map[string][]domain.FileItem{
		"root": {{ID: "f1", Name: "2012(2019.美国.英语.灾难).mkv"}},
	}}
	tmdb := &mockTMDB{searchFn: func(query string, _ *int) []map[string]any {
		if query != "2012" {
			return nil
		}
		return []map[string]any{
			{"id": 2020, "title": "2012", "release_date": "2020-01-01"},
			{"id": 2019, "title": "2012", "release_date": "2019-01-01"},
		}
	}}

	plan, err := newTestPlanner(fs, tmdb, "root").Build()
	if err != nil {
		t.Fatal(err)
	}
	for _, action := range plan.Actions {
		if action.SourceID == "f1" {
			if got := fmt.Sprint(action.Metadata["tmdb_id"]); got != "2019" {
				t.Fatalf("应匹配完全相等年份的版本，实际 tmdb id=%q，action=%+v", got, action)
			}
			return
		}
	}
	t.Fatalf("未生成媒体文件整理动作：actions=%+v skipped=%+v", plan.Actions, plan.Skipped)
}

type taggedTMDBMock struct {
	mockTMDB
	details    map[string]string
	lookupErrs map[string]error
	lookups    map[string]int
}

func (m *taggedTMDBMock) Lookup(_ context.Context, id, mediaType string) (json.RawMessage, error) {
	m.lookups[mediaType+"/"+id]++
	return json.RawMessage(m.details[mediaType]), m.lookupErrs[mediaType]
}

func TestTaggedTMDBIDSelectsMediaType(t *testing.T) {
	const movie = `{"id":304083,"title":"Claire Makes It Big","release_date":"1999-04-27"}`
	const show = `{"id":304083,"name":"此刻的生活","original_name":"此刻的生活","first_air_date":"2026-12-03","seasons":[{"season_number":1,"air_date":"2026-12-03"}]}`
	const taggedShow = "此刻的生活 (2026) {[tmdbid=304083;type=tv;s=1]}"
	for _, tt := range []struct {
		name, dir, file, movie, tv         string
		mode, wantKind, wantName, wantSkip string
		movieErr, tvErr                    error
		quick, move, previous              bool
	}{
		{name: "整理任务单集", dir: taggedShow, file: "09.mkv", movie: movie, tv: show, wantKind: "tv", wantName: "S01E09"},
		{name: "右键原地整理", dir: taggedShow, file: "09.mkv", movie: movie, tv: show, wantKind: "tv", wantName: "S01E09", quick: true, previous: true},
		{name: "右键移动整理", dir: "此刻的生活 (2026) {tmdb-304083}", file: "08.mkv", movie: movie, tv: show, wantKind: "tv", wantName: "S01E08", quick: true, move: true},
		{name: "电影标题优先于剧集特征", dir: "Claire.Makes.It.Big (1999) {tmdb-304083}", file: "S01E09.mkv", movie: movie, tv: show, wantKind: "movie", wantName: "Claire Makes It Big"},
		{name: "原名命中优先于同年不同名", dir: "此刻的生活 (1999) {tmdb-304083}", file: "09.mkv", movie: movie, tv: `{"id":304083,"name":"Life at This Moment","original_name":"此刻的生活","first_air_date":"2026-12-03"}`, wantKind: "tv", wantName: "S01E09"},
		{name: "片名相同按年份区分", dir: "同名作品 (2026) {tmdb-304083}", file: "09.mkv", movie: `{"id":304083,"title":"同名作品","release_date":"1999-04-27"}`, tv: `{"id":304083,"name":"同名作品","first_air_date":"2026-12-03"}`, wantKind: "tv", wantName: "S01E09"},
		{name: "片名年份都不同按剧集特征区分", dir: "自定义名称 (2020) {tmdb-304083}", file: "S01E09.mkv", movie: movie, tv: show, wantKind: "tv", wantName: "S01E09"},
		{name: "片名年份都不同且只有数字请手动匹配", dir: "自定义名称 (2020) {tmdb-304083}", file: "09.mkv", movie: movie, tv: show},
		{
			name: "只在电影存在且本地空片名", file: "{tmdb-304083}.mkv",
			movie: movie, tvErr: tmdb.ErrNotFound, wantKind: "movie", wantName: "Claire Makes It Big",
		},
		{
			name: "只在剧集存在且右键整理乱片名", dir: "临时压制版 (2020) {tmdb-304083}", file: "09.mkv",
			tv: show, movieErr: tmdb.ErrNotFound, wantKind: "tv", wantName: "S01E09", quick: true,
		},
		{
			name: "剧集暂时超时且电影片名吻合", dir: "Claire Makes It Big (1999) {tmdb-304083}", file: "09.mkv",
			movie: movie, tvErr: context.DeadlineExceeded, wantSkip: "请稍后重试",
		},
		{
			name: "电影暂时限流且剧集片名和集号吻合", dir: taggedShow, file: "S01E09.mkv",
			tv: show, movieErr: errors.New("tmdb: http status 429"), wantSkip: "请稍后重试",
		},
		{
			name: "电影明确不存在且剧集超时", dir: taggedShow, file: "09.mkv",
			movieErr: tmdb.ErrNotFound, tvErr: context.DeadlineExceeded, wantSkip: "请稍后重试",
		},
		{name: "显式指定电影", dir: taggedShow, file: "09.mkv", movie: movie, tv: show, mode: "movie", wantKind: "movie", wantName: "Claire Makes It Big"},
		{name: "指定编号查不到时保留原编号", dir: taggedShow, file: "S01E09.mkv", tv: `{"id":304084,"name":"此刻的生活","first_air_date":"2026-12-03"}`, wantKind: "tv", wantName: "S01E09"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			fs := &mockFS{dirs: map[string][]domain.FileItem{
				"root": {{ID: "work", Name: tt.dir, IsDir: true}},
				"work": {{ID: "file", Name: tt.file}},
			}}
			if tt.dir == "" {
				fs.dirs["root"] = fs.dirs["work"]
			}
			if tt.previous {
				fs.dirs["work"] = append(fs.dirs["work"],
					domain.FileItem{ID: "extra", Name: "10.mkv"},
					domain.FileItem{ID: "season", Name: "Season 01", IsDir: true},
				)
				fs.dirs["season"] = []domain.FileItem{
					{ID: "old", Name: "此刻的生活 (2026) S01E08 {tmdb-304083}.mkv"},
				}
			}
			tmdb := &taggedTMDBMock{
				details:    map[string]string{"movie": tt.movie, "tv": tt.tv},
				lookupErrs: map[string]error{"movie": tt.movieErr, "tv": tt.tvErr},
				lookups:    map[string]int{},
			}
			tmdb.searchFn = func(string, *int) []map[string]any {
				t.Error("显式指定 TMDB ID 后不应搜索其他 ID")
				return nil
			}
			cfg := planner.TaskConfig{
				TargetDirectoryID: "root", ActionType: "rename", MediaType: tt.mode,
				RenameMarker: "tmdb", UseTMDB: true, Recursive: true,
			}
			if tt.quick {
				cfg.TargetDirectoryID, cfg.SourceParentID = "work", "root"
			}
			if tt.move {
				cfg.ActionType, cfg.TargetRootID = "move", "target"
			}
			settings := planner.Settings{"mo_tmdb_api_key": "test-key", "mo_tmdb_request_interval_ms": 1}
			plan, err := planner.New(t.Context(), fs, 1, cfg, settings, "test", tmdb, nil, nil, nil).Build()
			if err != nil {
				t.Fatal(err)
			}
			wantTVLookups := 1
			if tt.mode == "movie" {
				wantTVLookups = 0
			}
			if tmdb.lookups["movie/304083"] != 1 || tmdb.lookups["tv/304083"] != wantTVLookups {
				t.Fatalf("TMDB 查询次数不符：%v", tmdb.lookups)
			}
			if tt.tv == show && tmdb.seasonCalls != 0 {
				t.Fatal("已拿到季列表，不应再请求剧集详情")
			}
			if tt.wantKind == "" {
				wantSkip := tt.wantSkip
				if wantSkip == "" {
					wantSkip = "请手动匹配"
				}
				if len(plan.Actions) != 0 || len(plan.Skipped) != 1 ||
					!strings.Contains(fmt.Sprint(plan.Skipped[0]["reason"]), wantSkip) {
					t.Fatalf("类型无法确定时应提示 %q，actions=%+v skipped=%+v", wantSkip, plan.Actions, plan.Skipped)
				}
				return
			}
			for _, action := range plan.Actions {
				if action.SourceID != "file" {
					continue
				}
				if action.Status == "skipped" || action.Metadata["media_kind"] != tt.wantKind ||
					action.Metadata["tmdb_id"] != "304083" || !strings.Contains(action.TargetName, tt.wantName) ||
					(tt.wantKind == "movie" && strings.Contains(action.TargetName, "S01E09")) {
					t.Fatalf("整理动作不符：%+v", action)
				}
				return
			}
			t.Fatalf("未生成新文件的整理动作：actions=%+v skipped=%+v", plan.Actions, plan.Skipped)
		})
	}
}

func TestScatteredFileCreatesEnsureDir(t *testing.T) {
	fs := &mockFS{dirs: map[string][]domain.FileItem{
		"root": {
			{ID: "iso1", Name: "[爱乐之城 La La Land 2016][DIY简繁双语特效字幕][bb@HDSky][46.36GB].iso"},
		},
	}}
	tmdb := &mockTMDB{
		searchFn: func(query string, year *int) []map[string]any {
			if query == "" {
				return nil
			}
			if year != nil && *year == 2016 {
				return []map[string]any{
					{"id": 313369, "title": "爱乐之城", "original_title": "La La Land", "release_date": "2016-12-09"},
				}
			}
			return nil
		},
	}
	p := newTestPlanner(fs, tmdb, "root")
	plan, err := p.Build()
	if err != nil {
		t.Fatal(err)
	}
	hasEnsure := false
	hasRelocate := false
	for _, a := range plan.Actions {
		if a.Kind == moplan.ActionKindEnsureDir {
			hasEnsure = true
		}
		if a.Kind == moplan.ActionKindRelocate && a.SourceID == "iso1" {
			hasRelocate = true
			if !strings.HasPrefix(a.TargetParentID, "ref:") {
				t.Fatalf("scattered relocate should depend on ensure_dir ref, got %q", a.TargetParentID)
			}
			if got := a.Metadata["tmdb_id"]; got != "313369" {
				t.Fatalf("tmdb_id = %v, want 313369", got)
			}
		}
	}
	if !hasEnsure {
		t.Fatal("expected ensure_dir for scattered file")
	}
	if !hasRelocate {
		t.Fatal("expected relocate action for scattered iso")
	}
}

func TestSpiritedAwayMergePlan(t *testing.T) {
	fs := &mockFS{dirs: map[string][]domain.FileItem{
		"root": {
			{ID: "d1", Name: "千与千寻 蓝光原盘REMUX 国日双音 内封简日字幕", IsDir: true},
			{ID: "d2", Name: "[4K][DBD-Raws&诸神字幕组][千与千寻][2160P][BDRip][简繁中日内封][FLAC]", IsDir: true},
		},
		"d1": {{ID: "f1", Name: "千与千寻.mkv"}},
		"d2": {{ID: "f2", Name: "千与千寻.mkv"}},
	}}
	tmdb := &mockTMDB{
		searchFn: func(query string, year *int) []map[string]any {
			if strings.Contains(query, "千与千寻") {
				if year != nil && *year != 2001 {
					return nil
				}
				return []map[string]any{
					{"id": 129, "title": "千与千寻", "original_title": "Sen to Chihiro no Kamikakushi", "release_date": "2001-07-20"},
				}
			}
			return nil
		},
	}
	p := newTestPlanner(fs, tmdb, "root")
	plan, err := p.Build()
	if err != nil {
		t.Fatal(err)
	}
	dirRenames := 0
	for _, a := range plan.Actions {
		if a.Kind == moplan.ActionKindRelocate {
			if label, _ := a.Metadata["kind_label"].(string); label == "dir_rename" {
				dirRenames++
			}
		}
	}
	if dirRenames < 2 {
		t.Fatalf("want at least 2 dir_rename actions before merge, got %d", dirRenames)
	}
	losingSkipped := false
	for _, s := range plan.Skipped {
		if strings.Contains(s["reason"].(string), "已合并") || strings.Contains(s["reason"].(string), "合并") {
			losingSkipped = true
		}
	}
	for _, a := range plan.Actions {
		if a.Status == "skipped" && strings.Contains(a.Error, "整理") {
			losingSkipped = true
		}
	}
	if !losingSkipped {
		t.Fatal("expected losing duplicate work dir to be merged/skipped")
	}
}

func TestMovePlanIncludesMetaFollowers(t *testing.T) {
	base := "白日梦想家.The Secret Life of Walter Mitty.2013.1080p.BluRay.REMUX.DTS-HD.MA.7.1.AVC"
	fs := &mockFS{dirs: map[string][]domain.FileItem{
		"root": {
			{ID: "trg", Name: "整理目标", IsDir: true},
			{ID: "src", Name: "白日梦想家 蓝光原盘REMUX 内封简英字幕", IsDir: true},
		},
		"src": {
			{ID: "mkv1", Name: base + ".mkv"},
			{ID: "poster", Name: base + "-poster.jpg"},
			{ID: "nfo", Name: base + ".nfo"},
		},
	}}
	tmdb := &mockTMDB{
		searchFn: func(query string, year *int) []map[string]any {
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
	followers, ok := plan.Diagnostics["meta_followers"].([]map[string]any)
	if !ok || len(followers) == 0 {
		t.Fatalf("want meta_followers, got %T %#v", plan.Diagnostics["meta_followers"], plan.Diagnostics["meta_followers"])
	}
	if got := followers[0]["depend_on"]; got == "" || got == nil {
		t.Fatalf("depend_on missing: %#v", followers[0])
	}
	data, err := json.Marshal(plan)
	if err != nil {
		t.Fatal(err)
	}
	plan2, err := moplan.Parse(data)
	if err != nil {
		t.Fatal(err)
	}
	followers2, ok := plan2.Diagnostics["meta_followers"].([]map[string]any)
	if !ok || len(followers2) == 0 {
		t.Fatalf("meta_followers lost after json: %T %#v", plan2.Diagnostics["meta_followers"], plan2.Diagnostics["meta_followers"])
	}
}

func TestMovePlanIncludesTVRootMetaFollower(t *testing.T) {
	fs := &mockFS{dirs: map[string][]domain.FileItem{
		"root": {
			{ID: "target", Name: "整理目标", IsDir: true},
			{ID: "show", Name: "测试剧", IsDir: true},
		},
		"show": {
			{ID: "tvshow", Name: "tvshow.nfo"},
			{ID: "poster", Name: "poster.jpg"},
			{ID: "season1", Name: "Season 1", IsDir: true},
		},
		"season1": {{ID: "ep1", Name: "测试剧.S01E01.mkv"}},
		"target":  {},
	}}
	p := planner.New(
		context.Background(), fs, 1,
		planner.TaskConfig{
			TargetDirectoryID:  "root",
			TargetRootID:       "target",
			ActionType:         "move",
			MediaType:          "tv",
			Recursive:          true,
			FileExtensions:     "mkv",
			MetadataExtensions: "nfo;jpg",
		},
		planner.Settings{},
		"task-tv-root-meta", nil, nil, nil, nil,
	)
	plan, err := p.Build()
	if err != nil {
		t.Fatal(err)
	}
	followers, _ := plan.Diagnostics["meta_followers"].([]map[string]any)
	var tvRoot map[string]any
	for _, entry := range followers {
		if entry["scope"] == "tv_root" {
			tvRoot = entry
			break
		}
	}
	if tvRoot == nil {
		t.Fatalf("TV move 计划缺少作品根元数据 follower：%#v", followers)
	}
	if tvRoot["source_dir_id"] != "show" || tvRoot["group_uid"] == "" {
		t.Fatalf("作品根 follower 的源目录或组标识不正确：%#v", tvRoot)
	}
	dependOn, _ := tvRoot["depend_on"].(string)
	var workDir *moplan.PlanAction
	for i := range plan.Actions {
		if plan.Actions[i].ID == dependOn {
			workDir = &plan.Actions[i]
			break
		}
	}
	if workDir == nil || workDir.Metadata["is_work_dir"] != true {
		t.Fatalf("作品根 follower 应依赖作品目录动作：depend_on=%q action=%+v", dependOn, workDir)
	}
	data, err := json.Marshal(plan)
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := moplan.Parse(data)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, entry := range parsed.Diagnostics["meta_followers"].([]map[string]any) {
		if entry["scope"] == "tv_root" {
			found = true
		}
	}
	if !found {
		t.Fatal("作品根 follower 经计划 JSON 往返后丢失")
	}
}

func TestRenamePlanDedupesSeasonDirRename(t *testing.T) {
	files := make([]domain.FileItem, 0, 13)
	for i := 1; i <= 13; i++ {
		files = append(files, domain.FileItem{
			ID:   fmt.Sprintf("ep%02d", i),
			Name: fmt.Sprintf("S01E%02d.2026.2160p.IQ.WEB-DL.H265.DDP5.1.mkv", i),
		})
	}
	fs := &mockFS{dirs: map[string][]domain.FileItem{
		"root":    {{ID: "show", Name: "钢铁森林 (2026)", IsDir: true}},
		"show":    {{ID: "season1", Name: "Season 1", IsDir: true}},
		"season1": files,
	}}
	tmdb := &mockTMDB{
		searchFn: func(query string, year *int) []map[string]any {
			if strings.Contains(query, "钢铁森林") {
				return []map[string]any{
					{"id": 281392, "name": "钢铁森林", "original_name": "钢铁森林", "first_air_date": "2026-01-01"},
				}
			}
			return nil
		},
	}
	p := newTestPlanner(fs, tmdb, "root")
	plan, err := p.Build()
	if err != nil {
		t.Fatal(err)
	}
	seasonRenames := 0
	for _, a := range plan.Actions {
		if a.Kind != moplan.ActionKindRelocate {
			continue
		}
		if label, _ := a.Metadata["kind_label"].(string); label == "season_dir_rename" {
			seasonRenames++
			if a.SourceID != "season1" {
				t.Fatalf("season dir source_id = %q, want season1", a.SourceID)
			}
			if a.TargetName != "Season 01" {
				t.Fatalf("season dir target_name = %q, want Season 01", a.TargetName)
			}
		}
	}
	if seasonRenames != 1 {
		t.Fatalf("want 1 season_dir_rename, got %d; actions=%+v", seasonRenames, plan.Actions)
	}
}

func TestRenamePlanSkipsAlreadyOrganizedTVFiles(t *testing.T) {
	checkOrganizedTVRename(t, &mockTMDB{
		lookupFn: func(id string) map[string]any {
			if id == "281392" {
				return map[string]any{"id": 281392, "name": "钢铁森林", "original_name": "钢铁森林", "first_air_date": "2026-01-01"}
			}
			return nil
		},
	})
}

func TestRenamePlanSkipsAlreadyOrganizedTVFilesWhenTMDBFails(t *testing.T) {
	checkOrganizedTVRename(t, &mockTMDB{
		lookupErr: errors.New("tmdb lookup unavailable"),
		searchErr: errors.New("tmdb search unavailable"),
	})
}

func checkOrganizedTVRename(t *testing.T, tmdb *mockTMDB) {
	t.Helper()
	files := make([]domain.FileItem, 0, 3)
	for i := 1; i <= 3; i++ {
		files = append(files, domain.FileItem{
			ID:   fmt.Sprintf("ep%02d", i),
			Name: fmt.Sprintf("钢铁森林 (2026) S01E%02d [2160p H.265 DDP 5.1].mkv", i),
		})
	}
	fs := &mockFS{dirs: map[string][]domain.FileItem{
		"root":    {{ID: "show", Name: "钢铁森林 (2026) {tmdb-281392}", IsDir: true}},
		"show":    {{ID: "season1", Name: "Season 01", IsDir: true}},
		"season1": files,
	}}
	p := planner.New(
		context.Background(),
		fs,
		1,
		planner.TaskConfig{
			TargetDirectoryID: "root",
			ActionType:        "rename",
			MediaType:         "auto",
			RenameMarker:      "off",
			UseTMDB:           true,
			Recursive:         true,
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
	if len(plan.Actions) != 0 {
		t.Fatalf("want no actions for already organized files, got %+v", plan.Actions)
	}
	if len(plan.Skipped) != len(files) {
		t.Fatalf("want %d skipped files, got %d: %+v", len(files), len(plan.Skipped), plan.Skipped)
	}
	for _, item := range plan.Skipped {
		if item["reason"] != "已整理" || item["skip_kind"] != moplan.SkipNormal {
			t.Fatalf("已整理应为正常跳过：%+v", item)
		}
	}
}

func TestRenamePlanCreatesSeasonFolderForAlreadyNamedTVFilesUnderShowRoot(t *testing.T) {
	files := []domain.FileItem{
		{ID: "ep01", Name: "开始捉迷藏 (2025) 简体中文 S01E01.mp4"},
		{ID: "ep02", Name: "开始捉迷藏 (2025) 简体中文 S01E02.mp4"},
	}
	fs := &mockFS{dirs: map[string][]domain.FileItem{
		"root": {{ID: "show", Name: "开始捉迷藏", IsDir: true}},
		"show": files,
	}}
	p := planner.New(
		context.Background(),
		fs,
		1,
		planner.TaskConfig{
			TargetDirectoryID: "root",
			ActionType:        "rename",
			MediaType:         "auto",
			RenameMarker:      "off",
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
	seasonEnsures := 0
	fileMoves := 0
	for _, a := range plan.Actions {
		if a.Kind == moplan.ActionKindEnsureDir && a.TargetParentID == "show" && a.TargetName == "Season 01" {
			seasonEnsures++
			continue
		}
		if a.Kind == moplan.ActionKindRelocate && strings.HasPrefix(a.SourceID, "ep") {
			fileMoves++
			if a.TargetParentID == "show" {
				t.Fatalf("episode should move into season dir, got target_parent=%q action=%+v", a.TargetParentID, a)
			}
		}
	}
	if seasonEnsures != 1 {
		t.Fatalf("want 1 season ensure action, got %d; actions=%+v", seasonEnsures, plan.Actions)
	}
	if fileMoves != 2 {
		t.Fatalf("want 2 episode relocate actions, got %d; actions=%+v skipped=%+v", fileMoves, plan.Actions, plan.Skipped)
	}
}

func TestRenamePlanCreatesSeasonFolderWhenRunningInsideShowDir(t *testing.T) {
	files := []domain.FileItem{
		{ID: "ep01", Name: "开始捉迷藏 (2025) 简体中文 S01E01.mp4"},
		{ID: "ep02", Name: "开始捉迷藏 (2025) 简体中文 S01E02.mp4"},
	}
	fs := &mockFS{dirs: map[string][]domain.FileItem{
		"show": files,
	}}
	p := planner.New(
		context.Background(),
		fs,
		1,
		planner.TaskConfig{
			TargetDirectoryID: "show",
			ActionType:        "rename",
			MediaType:         "auto",
			RenameMarker:      "off",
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
	seasonEnsures := 0
	for _, a := range plan.Actions {
		if a.Kind == moplan.ActionKindEnsureDir && a.TargetParentID == "show" && a.TargetName == "Season 01" {
			seasonEnsures++
		}
	}
	if seasonEnsures != 1 {
		t.Fatalf("want 1 season ensure action under current show dir, got %d; actions=%+v skipped=%+v", seasonEnsures, plan.Actions, plan.Skipped)
	}
}

func TestRenamePlanAddsTMDBToStructuredMovieDir(t *testing.T) {
	fs := &mockFS{dirs: map[string][]domain.FileItem{
		"root": {{ID: "movie", Name: "千与千寻 (2001)", IsDir: true}},
		"movie": {{
			ID:   "f1",
			Name: "千与千寻 (2001) [2160p H.265].mkv",
		}},
	}}
	p := planner.New(
		context.Background(),
		fs,
		1,
		planner.TaskConfig{
			TargetDirectoryID: "root",
			ActionType:        "rename",
			MediaType:         "auto",
			RenameMarker:      "off",
			UseTMDB:           true,
			Recursive:         true,
		},
		planner.Settings{"mo_tmdb_api_key": "test-key"},
		"task-test",
		&mockTMDB{
			searchFn: func(query string, year *int) []map[string]any {
				if strings.Contains(query, "千与千寻") {
					return []map[string]any{{
						"id":             129,
						"title":          "千与千寻",
						"original_title": "Spirited Away",
						"release_date":   "2001-07-20",
					}}
				}
				return nil
			},
		},
		func(string) {},
		nil,
		func() error { return nil },
	)
	plan, err := p.Build()
	if err != nil {
		t.Fatal(err)
	}
	dirRenameIdx := -1
	for i := range plan.Actions {
		if plan.Actions[i].SourceID == "movie" {
			dirRenameIdx = i
			break
		}
	}
	if dirRenameIdx < 0 {
		t.Fatalf("want directory rename action to add tmdb id, actions=%+v skipped=%+v", plan.Actions, plan.Skipped)
	}
	if got := plan.Actions[dirRenameIdx].TargetName; got != "千与千寻 (2001) {tmdb-129}" {
		t.Fatalf("target dir = %q", got)
	}
}

func TestRenamePlanAddsTMDBToMultipleStructuredMovieDirs(t *testing.T) {
	fs := &mockFS{dirs: map[string][]domain.FileItem{
		"root": {
			{ID: "d1", Name: "东北警察故事2 (2023)", IsDir: true},
			{ID: "d2", Name: "东北警察故事3 (2026)", IsDir: true},
			{ID: "d3", Name: "飞驰人生2 (2024)", IsDir: true},
			{ID: "d4", Name: "飞驰人生 (2019) {tmdb-575219}", IsDir: true},
		},
		"d1": {
			{ID: "f1", Name: "东北警察故事2 (2023) [2160p H.265 DDP 5.1].mkv"},
		},
		"d2": {
			{ID: "f2", Name: "东北警察故事3 (2026) [2160p H.265 DTS 5.1].mp4"},
		},
		"d3": {
			{ID: "f3", Name: "飞驰人生2 (2024) [2160p H.265].mkv"},
		},
		"d4": {
			{ID: "f4", Name: "飞驰人生 (2019) [2160p].mp4"},
		},
	}}
	p := planner.New(
		context.Background(),
		fs,
		1,
		planner.TaskConfig{
			TargetDirectoryID: "root",
			ActionType:        "rename",
			MediaType:         "auto",
			RenameMarker:      "off",
			UseTMDB:           true,
			Recursive:         true,
		},
		planner.Settings{"mo_tmdb_api_key": "test-key"},
		"task-test",
		&mockTMDB{
			searchFn: func(query string, year *int) []map[string]any {
				switch {
				case strings.Contains(query, "东北警察故事2"):
					return []map[string]any{{"id": 2002, "title": "东北警察故事2", "release_date": "2023-07-08"}}
				case strings.Contains(query, "东北警察故事3"):
					return []map[string]any{{"id": 2003, "title": "东北警察故事3", "release_date": "2026-01-01"}}
				case strings.Contains(query, "飞驰人生2"):
					return []map[string]any{{"id": 2024, "title": "飞驰人生2", "release_date": "2024-02-10"}}
				}
				return nil
			},
		},
		func(string) {},
		nil,
		func() error { return nil },
	)
	plan, err := p.Build()
	if err != nil {
		t.Fatal(err)
	}
	dirRenames := 0
	for _, action := range plan.Actions {
		if action.Metadata["kind_label"] == "dir_rename" {
			dirRenames++
		}
	}
	if dirRenames != 3 {
		t.Fatalf("want 3 directory tmdb rename actions, got %d; actions=%+v skipped=%+v", dirRenames, plan.Actions, plan.Skipped)
	}
	groups, _ := plan.Diagnostics["groups"].([]map[string]any)
	if len(groups) != 4 {
		t.Fatalf("want 4 groups, got %+v", plan.Diagnostics["groups"])
	}
	for _, group := range groups {
		if group["media_kind"] != "movie" {
			t.Fatalf("movie sequel directory should be grouped as movie, got %+v", group)
		}
	}
}

func TestAutoRecognizesConsecutiveBareNumberedFilesAsTV(t *testing.T) {
	files := make([]domain.FileItem, 0, 16)
	for episode := 1; episode <= 16; episode++ {
		files = append(files, domain.FileItem{
			ID:   fmt.Sprintf("ep%02d", episode),
			Name: fmt.Sprintf("%02d.mp4", episode),
		})
	}
	fs := &mockFS{dirs: map[string][]domain.FileItem{
		"root": {{ID: "show", Name: "藏锋 (2026)", IsDir: true}},
		"show": files,
	}}
	p := planner.New(
		context.Background(),
		fs,
		1,
		planner.TaskConfig{
			TargetDirectoryID: "root",
			ActionType:        "rename",
			MediaType:         "auto",
			RenameMarker:      "off",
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
	groups, _ := plan.Diagnostics["groups"].([]map[string]any)
	if len(groups) != 1 || groups[0]["media_kind"] != "tv" || groups[0]["title"] != "藏锋" {
		t.Fatalf("连续纯数字集号应识别为同一部剧集: %+v", groups)
	}
	for _, action := range plan.Actions {
		if action.SourceID == "ep01" && action.Metadata["media_kind"] != "tv" {
			t.Fatalf("01.mp4 应按剧集整理: %+v", action)
		}
	}
}

func TestAutoKeepsTwoBareNumberedFilesConservative(t *testing.T) {
	fs := &mockFS{dirs: map[string][]domain.FileItem{
		"root": {{ID: "work", Name: "测试作品 (2026)", IsDir: true}},
		"work": {
			{ID: "f1", Name: "01.mp4"},
			{ID: "f2", Name: "02.mp4"},
		},
	}}
	p := planner.New(
		context.Background(), fs, 1,
		planner.TaskConfig{TargetDirectoryID: "root", ActionType: "rename", MediaType: "auto", UseTMDB: false, Recursive: true},
		planner.Settings{}, "task-test", nil, func(string) {}, nil, func() error { return nil },
	)
	plan, err := p.Build()
	if err != nil {
		t.Fatal(err)
	}
	groups, _ := plan.Diagnostics["groups"].([]map[string]any)
	for _, group := range groups {
		if group["media_kind"] == "tv" {
			t.Fatalf("仅两个纯数字文件时不应贸然判为剧集: %+v", groups)
		}
	}
}

func TestRenamePlanReportsMissingTMDBForStructuredMovieDir(t *testing.T) {
	fs := &mockFS{dirs: map[string][]domain.FileItem{
		"root": {{ID: "movie", Name: "东北警察故事2 (2023)", IsDir: true}},
		"movie": {{
			ID:   "f1",
			Name: "东北警察故事2 (2023) [2160p H.265 DDP 5.1].mkv",
		}},
	}}
	p := planner.New(
		context.Background(),
		fs,
		1,
		planner.TaskConfig{
			TargetDirectoryID: "root",
			ActionType:        "rename",
			MediaType:         "auto",
			RenameMarker:      "off",
			UseTMDB:           true,
			Recursive:         true,
		},
		planner.Settings{"mo_tmdb_api_key": "test-key"},
		"task-test",
		&mockTMDB{},
		func(string) {},
		nil,
		func() error { return nil },
	)
	plan, err := p.Build()
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.Actions) != 0 {
		t.Fatalf("want no actions without tmdb match, got %+v", plan.Actions)
	}
	if len(plan.Skipped) != 1 {
		t.Fatalf("want 1 skipped file, got %+v", plan.Skipped)
	}
	if plan.Skipped[0]["reason"] != "未匹配 TMDB" || plan.Skipped[0]["skip_kind"] != moplan.SkipAbnormal {
		t.Fatalf("未匹配 TMDB 应列为需关注：%+v", plan.Skipped[0])
	}
}

func TestRenamePlanMovesStructuredScatteredMovieIntoTMDBDir(t *testing.T) {
	fs := &mockFS{dirs: map[string][]domain.FileItem{
		"root": {{
			ID:   "f1",
			Name: "千与千寻 (2001) [2160p H.265].mkv",
		}},
	}}
	p := planner.New(
		context.Background(),
		fs,
		1,
		planner.TaskConfig{
			TargetDirectoryID: "root",
			ActionType:        "rename",
			MediaType:         "auto",
			RenameMarker:      "off",
			UseTMDB:           true,
			Recursive:         true,
		},
		planner.Settings{"mo_tmdb_api_key": "test-key"},
		"task-test",
		&mockTMDB{
			searchFn: func(query string, year *int) []map[string]any {
				if strings.Contains(query, "千与千寻") {
					return []map[string]any{{
						"id":             129,
						"title":          "千与千寻",
						"original_title": "Spirited Away",
						"release_date":   "2001-07-20",
					}}
				}
				return nil
			},
		},
		func(string) {},
		nil,
		func() error { return nil },
	)
	plan, err := p.Build()
	if err != nil {
		t.Fatal(err)
	}
	hasTMDBDir := false
	hasFileMove := false
	for _, action := range plan.Actions {
		if action.Kind == moplan.ActionKindEnsureDir && action.TargetName == "千与千寻 (2001) {tmdb-129}" {
			hasTMDBDir = true
		}
		if action.SourceID == "f1" && strings.HasPrefix(action.TargetParentID, "ref:") {
			hasFileMove = true
		}
	}
	if !hasTMDBDir || !hasFileMove {
		t.Fatalf("want scattered movie moved into tmdb directory, hasDir=%v hasMove=%v actions=%+v skipped=%+v", hasTMDBDir, hasFileMove, plan.Actions, plan.Skipped)
	}
}

func TestRenamePlanSkipsTMDBMarkedTVFiles(t *testing.T) {
	files := make([]domain.FileItem, 0, 3)
	for i := 1; i <= 3; i++ {
		files = append(files, domain.FileItem{
			ID:   fmt.Sprintf("ep%02d", i),
			Name: fmt.Sprintf("钢铁森林 (2026) {tmdb-281392} S01E%02d [2160p H.265 DDP 5.1].mkv", i),
		})
	}
	fs := &mockFS{dirs: map[string][]domain.FileItem{
		"root":    {{ID: "show", Name: "钢铁森林 (2026) {tmdb-281392}", IsDir: true}},
		"show":    {{ID: "season1", Name: "Season 01", IsDir: true}},
		"season1": files,
	}}
	p := newTestPlanner(fs, &mockTMDB{
		lookupFn: func(id string) map[string]any {
			if id == "281392" {
				return map[string]any{"id": 281392, "name": "钢铁森林", "original_name": "钢铁森林", "first_air_date": "2026-01-01"}
			}
			return nil
		},
	}, "root")
	plan, err := p.Build()
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.Actions) != 0 {
		t.Fatalf("want no actions for tmdb-marked files, got %+v", plan.Actions)
	}
	if len(plan.Skipped) != len(files) {
		t.Fatalf("want %d skipped files, got %d: %+v", len(files), len(plan.Skipped), plan.Skipped)
	}
}

func TestMovePlanMovesAlreadyOrganizedTVFilesToEmptyTarget(t *testing.T) {
	files := make([]domain.FileItem, 0, 3)
	for i := 1; i <= 3; i++ {
		files = append(files, domain.FileItem{
			ID:   fmt.Sprintf("ep%02d", i),
			Name: fmt.Sprintf("钢铁森林 (2026) S01E%02d [2160p H.265 DDP 5.1].mkv", i),
		})
	}
	fs := &mockFS{dirs: map[string][]domain.FileItem{
		"root": {
			{ID: "show", Name: "钢铁森林 (2026) {tmdb-281392}", IsDir: true},
			{ID: "target", Name: "来自：云解压", IsDir: true},
		},
		"show":    {{ID: "season1", Name: "Season 01", IsDir: true}},
		"season1": files,
		"target":  {},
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
			RenameMarker:      "off",
			UseTMDB:           true,
			Recursive:         true,
		},
		planner.Settings{"mo_tmdb_api_key": "test-key"},
		"task-test",
		&mockTMDB{
			lookupFn: func(id string) map[string]any {
				if id == "281392" {
					return map[string]any{"id": 281392, "name": "钢铁森林", "original_name": "钢铁森林", "first_air_date": "2026-01-01"}
				}
				return nil
			},
		},
		func(string) {},
		nil,
		func() error { return nil },
	)
	plan, err := p.Build()
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.Skipped) != 0 {
		t.Fatalf("move mode should not skip already organized files, got %+v", plan.Skipped)
	}
	moves := 0
	for _, action := range plan.Actions {
		if action.Kind == moplan.ActionKindRelocate && action.SourceParentID == "season1" {
			moves++
		}
	}
	if moves != len(files) {
		t.Fatalf("want %d file move actions, got %d; actions=%+v", len(files), moves, plan.Actions)
	}
}

func TestMovePlanSkipsAlreadyOrganizedTVFileWhenTargetExists(t *testing.T) {
	filename := "钢铁森林 (2026) S01E01 [2160p H.265 DDP 5.1].mkv"
	fs := &mockFS{dirs: map[string][]domain.FileItem{
		"root": {
			{ID: "show", Name: "钢铁森林 (2026) {tmdb-281392}", IsDir: true},
			{ID: "target", Name: "整理目标", IsDir: true},
		},
		"show":           {{ID: "season1", Name: "Season 01", IsDir: true}},
		"season1":        {{ID: "ep01", Name: filename}},
		"target":         {{ID: "target_show", Name: "钢铁森林 (2026) {tmdb-281392}", IsDir: true}},
		"target_show":    {{ID: "target_season1", Name: "Season 01", IsDir: true}},
		"target_season1": {{ID: "existing_ep01", Name: filename}},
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
			RenameMarker:      "off",
			UseTMDB:           true,
			Recursive:         true,
		},
		planner.Settings{"mo_tmdb_api_key": "test-key", "mo_overwrite_existing": false},
		"task-test",
		&mockTMDB{
			lookupFn: func(id string) map[string]any {
				if id == "281392" {
					return map[string]any{"id": 281392, "name": "钢铁森林", "original_name": "钢铁森林", "first_air_date": "2026-01-01"}
				}
				return nil
			},
		},
		func(string) {},
		nil,
		func() error { return nil },
	)
	plan, err := p.Build()
	if err != nil {
		t.Fatal(err)
	}
	fileIdx := -1
	for i := range plan.Actions {
		if plan.Actions[i].SourceID == "ep01" {
			fileIdx = i
			break
		}
	}
	if fileIdx < 0 {
		t.Fatalf("expected file move action, actions=%+v", plan.Actions)
	}
	fileAction := plan.Actions[fileIdx]
	if fileAction.Status != "skipped" || fileAction.SkipKind != moplan.SkipNormal {
		t.Fatalf("expected target conflict skip, status=%q action=%+v", fileAction.Status, fileAction)
	}
	if len(plan.Skipped) != 1 || plan.Skipped[0]["skip_kind"] != fileAction.SkipKind {
		t.Fatalf("同名文件的跳过记录应与动作分类一致：%+v", plan.Skipped)
	}
	if !strings.Contains(fileAction.Error, "目标已存在同名") {
		t.Fatalf("unexpected skip error: %q", fileAction.Error)
	}
}

func TestMovePlanAllowsOverwritingOnlyFiles(t *testing.T) {
	for _, tc := range []struct {
		name  string
		isDir bool
	}{
		{name: "同名文件可覆盖"},
		{name: "同名目录跳过", isDir: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			filename := "钢铁森林 (2026) S01E01 [2160p H.265 DDP 5.1].mkv"
			fs := &mockFS{dirs: map[string][]domain.FileItem{
				"root": {
					{ID: "show", Name: "钢铁森林 (2026) {tmdb-281392}", IsDir: true},
					{ID: "target", Name: "整理目标", IsDir: true},
				},
				"show":           {{ID: "season1", Name: "Season 01", IsDir: true}},
				"season1":        {{ID: "ep01", Name: filename}},
				"target":         {{ID: "target_show", Name: "钢铁森林 (2026) {tmdb-281392}", IsDir: true}},
				"target_show":    {{ID: "target_season1", Name: "Season 01", IsDir: true}},
				"target_season1": {{ID: "existing_ep01", Name: filename, IsDir: tc.isDir}},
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
					RenameMarker:      "off",
					UseTMDB:           true,
					Recursive:         true,
				},
				planner.Settings{"mo_tmdb_api_key": "test-key", "mo_overwrite_existing": true},
				"task-test",
				&mockTMDB{
					lookupFn: func(id string) map[string]any {
						if id == "281392" {
							return map[string]any{"id": 281392, "name": "钢铁森林", "original_name": "钢铁森林", "first_air_date": "2026-01-01"}
						}
						return nil
					},
				},
				func(string) {},
				nil,
				func() error { return nil },
			)
			plan, err := p.Build()
			if err != nil {
				t.Fatal(err)
			}
			fileIdx := -1
			for i := range plan.Actions {
				if plan.Actions[i].SourceID == "ep01" {
					fileIdx = i
					break
				}
			}
			if fileIdx < 0 {
				t.Fatalf("expected file move action, actions=%+v", plan.Actions)
			}
			fileAction := plan.Actions[fileIdx]
			if _, hasOverwrite := fileAction.Metadata["_overwrite_target_id"]; hasOverwrite {
				t.Fatalf("新计划不应保存预览中的覆盖目标 ID：%+v", fileAction)
			}
			if tc.isDir {
				if fileAction.Status != "skipped" || fileAction.SkipKind != moplan.SkipAbnormal || !strings.Contains(fileAction.Error, "同名目录") {
					t.Fatalf("预览应跳过同名目录：%+v", fileAction)
				}
				return
			}
			if fileAction.Status == "skipped" {
				t.Fatalf("overwrite should keep action pending: %+v", fileAction)
			}
		})
	}
}

func TestPromotedMovieMoveCreatesMoveAndRenameDir(t *testing.T) {
	fs := &mockFS{dirs: map[string][]domain.FileItem{
		"root": {
			{ID: "trg", Name: "整理目标", IsDir: true},
			{ID: "d_anime", Name: "动漫", IsDir: true},
		},
		"d_anime": {
			{ID: "d_show", Name: "某电视剧 {tmdb-304083}", IsDir: true},
		},
		"d_show": {
			{ID: "d_movie", Name: "独立电影 你的名字 (2016)", IsDir: true},
		},
		"d_movie": {
			{ID: "f1", Name: "你的名字.mkv"},
		},
	}}
	tmdb := &mockTMDB{
		lookupFn: func(id string) map[string]any {
			t.Errorf("独立电影不应继承外层电视剧 ID %s", id)
			return nil
		},
		searchFn: func(query string, year *int) []map[string]any {
			if strings.Contains(query, "你的名字") {
				return []map[string]any{
					{"id": 372058, "title": "你的名字", "original_title": "Your Name.", "release_date": "2016-08-26"},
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
			TargetDirectoryID: "root",
			TargetRootID:      "trg",
			ActionType:        "move",
			MediaType:         "auto",
			UseTMDB:           true,
			Recursive:         true,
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
	promotedIdx := -1
	for i := range plan.Actions {
		a := &plan.Actions[i]
		if a.Kind != moplan.ActionKindMoveAndRenameDir {
			continue
		}
		flag, _ := a.Metadata["promoted_from_tv_tree"].(bool)
		if flag {
			promotedIdx = i
			break
		}
	}
	if promotedIdx < 0 {
		t.Fatalf("expected promoted move_and_rename_dir, actions=%+v", plan.Actions)
	}
	promoted := plan.Actions[promotedIdx]
	if promoted.SourceID != "d_movie" {
		t.Fatalf("source_id = %q, want d_movie", promoted.SourceID)
	}
	if !strings.Contains(promoted.TargetName, "你的名字") {
		t.Fatalf("target_name = %q", promoted.TargetName)
	}
	if got, _ := promoted.Metadata["promoted_from_tv_tree"].(bool); !got {
		t.Fatalf("promoted_from_tv_tree metadata missing: %#v", promoted.Metadata)
	}
}

func TestGroupYirenRootScatterAndSeasonFolders(t *testing.T) {
	p := newTestPlanner(nil, nil, "root")
	showAnc := []rules.Ancestor{{ID: "show", Name: "一人之下"}}
	catAnc := append(append([]rules.Ancestor(nil), showAnc...), rules.Ancestor{ID: "cat", Name: "前五季+番外+剧场版"})
	s1Anc := append(append([]rules.Ancestor(nil), catAnc...), rules.Ancestor{ID: "s1", Name: "第1季（2016）4K"})
	s2Anc := append(append([]rules.Ancestor(nil), catAnc...), rules.Ancestor{ID: "s2", Name: "第2季（2017）4K"})
	movieAnc := append(append([]rules.Ancestor(nil), catAnc...), rules.Ancestor{ID: "mv", Name: "锈铁重现（2024）4K"})

	var entries []planner.BatchEntryForTest
	for i := 1; i <= 23; i++ {
		entries = append(entries, planner.BatchEntryForTest{
			Item:      domain.FileItem{ID: fmt.Sprintf("root-%02d", i), Name: fmt.Sprintf("%02d 4K.mp4", i)},
			Ancestors: showAnc,
		})
	}
	for i := 1; i <= 12; i++ {
		entries = append(entries, planner.BatchEntryForTest{
			Item:      domain.FileItem{ID: fmt.Sprintf("s1-%02d", i), Name: fmt.Sprintf("%02d.mp4", i)},
			Ancestors: s1Anc,
		})
	}
	for i := 1; i <= 3; i++ {
		entries = append(entries, planner.BatchEntryForTest{
			Item:      domain.FileItem{ID: fmt.Sprintf("s2-%02d", i), Name: fmt.Sprintf("%02d.mp4", i)},
			Ancestors: s2Anc,
		})
	}
	entries = append(entries, planner.BatchEntryForTest{
		Item:      domain.FileItem{ID: "mv-4k", Name: "4K.mp4"},
		Ancestors: movieAnc,
	})

	groups, skips := planner.GroupEntriesForTestExport(p, entries)
	if len(skips) != 23 {
		t.Fatalf("want 23 root scatter skips, got %d", len(skips))
	}
	for _, sk := range skips {
		if !strings.Contains(sk.Reason, "根目录散落文件无法确定季号") {
			t.Fatalf("unexpected skip reason: %q", sk.Reason)
		}
	}
	tvCount := 0
	movieCount := 0
	for key, n := range groups {
		switch key.MediaKind {
		case "tv":
			tvCount += n
			if key.Title != "一人之下" {
				t.Fatalf("unexpected tv title %q", key.Title)
			}
		case "movie":
			movieCount += n
		default:
			t.Fatalf("unexpected media kind %q", key.MediaKind)
		}
	}
	if tvCount != 15 {
		t.Fatalf("want 15 tv files grouped (12 s1 + 3 s2), got %d", tvCount)
	}
	if movieCount != 1 {
		t.Fatalf("want 1 movie file grouped, got %d", movieCount)
	}
}

func TestPlanEpisodeRangeDirectories(t *testing.T) {
	fs := &mockFS{dirs: map[string][]domain.FileItem{
		"root": {
			{ID: "show", Name: "完美世界 (2021)", IsDir: true},
			{ID: "years", Name: "2019-2020", IsDir: true},
		},
		"show": {
			{ID: "r1", Name: "1-100", IsDir: true},
			{ID: "r2", Name: "101-200", IsDir: true},
			{ID: "r3", Name: "201-更新中", IsDir: true},
		},
		"r1": {
			{ID: "e1", Name: "01 4K.mp4"},
			{ID: "e100", Name: "100 1080p.mp4"},
		},
		"r2": {
			{ID: "e101", Name: "01 4K.mp4"},
			{ID: "e102", Name: "02.mp4"},
			{ID: "e200", Name: "100 1080p.mp4"},
		},
		"r3": {
			{ID: "e201", Name: "201.mp4"},
			{ID: "e278", Name: "278 4K.mp4"},
		},
		"years": {
			{ID: "movie", Name: "测试电影.mkv"},
		},
	}}
	p := planner.New(
		context.Background(),
		fs,
		1,
		planner.TaskConfig{
			TargetDirectoryID: "root",
			ActionType:        "rename",
			MediaType:         "auto",
			RenameMarker:      "off",
			Recursive:         true,
		},
		nil,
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
	wantEpisodes := map[string]int{
		"e1": 1, "e100": 100,
		"e101": 101, "e102": 102, "e200": 200,
		"e201": 201, "e278": 278,
	}
	gotEpisodes := map[string]int{}
	for _, action := range plan.Actions {
		want, tracked := wantEpisodes[action.SourceID]
		if !tracked {
			continue
		}
		if action.Metadata["title"] != "完美世界" {
			t.Fatalf("%s title=%v，期望完美世界", action.SourceID, action.Metadata["title"])
		}
		episode := rules.AsFirstInt(action.Metadata["episode"])
		season := rules.AsFirstInt(action.Metadata["season"])
		if episode == nil || *episode != want || season == nil || *season != 1 {
			t.Fatalf("%s metadata=%+v，期望 S01E%03d", action.SourceID, action.Metadata, want)
		}
		gotEpisodes[action.SourceID] = *episode
	}
	if len(gotEpisodes) != len(wantEpisodes) {
		t.Fatalf("范围目录动作不完整：got=%v want=%v actions=%+v skipped=%+v", gotEpisodes, wantEpisodes, plan.Actions, plan.Skipped)
	}
}

func TestPlanFlatAbsoluteEpisodesBeyond99(t *testing.T) {
	files := make([]domain.FileItem, 0, 157)
	for i := 1; i <= 157; i++ {
		files = append(files, domain.FileItem{
			ID:   fmt.Sprintf("e%03d", i),
			Name: fmt.Sprintf("%03d.mp4", i),
		})
	}
	fs := &mockFS{dirs: map[string][]domain.FileItem{
		"root": {{ID: "show", Name: "猫和老鼠（五十周年纪念版）157集 (1965)", IsDir: true}},
		"show": files,
	}}
	p := planner.New(
		context.Background(),
		fs,
		1,
		planner.TaskConfig{
			TargetDirectoryID: "root",
			ActionType:        "rename",
			MediaType:         "tv",
			RenameMarker:      "off",
			Recursive:         true,
		},
		nil,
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
	if len(plan.Skipped) != 0 {
		t.Fatalf("扁平目录 001-157 不应再跳过，skipped=%+v", plan.Skipped)
	}
	gotEpisodes := map[string]int{}
	targetNames := map[string]string{}
	for _, action := range plan.Actions {
		if !strings.HasPrefix(action.SourceID, "e") {
			continue
		}
		episode := rules.AsFirstInt(action.Metadata["episode"])
		season := rules.AsFirstInt(action.Metadata["season"])
		if episode == nil || season == nil || *season != 1 {
			t.Fatalf("%s metadata=%+v，期望 Season 1 + 正确集号", action.SourceID, action.Metadata)
		}
		gotEpisodes[action.SourceID] = *episode
		targetNames[action.SourceID] = action.TargetName
	}
	if len(gotEpisodes) != 157 {
		t.Fatalf("应生成 157 个文件动作，实际=%d actions=%+v", len(gotEpisodes), plan.Actions)
	}
	for _, tt := range []struct {
		id         string
		episode    int
		targetPart string
	}{
		{id: "e001", episode: 1, targetPart: "S01E01"},
		{id: "e099", episode: 99, targetPart: "S01E99"},
		{id: "e100", episode: 100, targetPart: "S01E100"},
		{id: "e157", episode: 157, targetPart: "S01E157"},
	} {
		if gotEpisodes[tt.id] != tt.episode {
			t.Fatalf("%s episode=%d，期望 %d", tt.id, gotEpisodes[tt.id], tt.episode)
		}
		if !strings.Contains(targetNames[tt.id], tt.targetPart) {
			t.Fatalf("%s target=%q，期望包含 %q", tt.id, targetNames[tt.id], tt.targetPart)
		}
	}
}

func TestPlanRejectsInconsistentEpisodeRange(t *testing.T) {
	fs := &mockFS{dirs: map[string][]domain.FileItem{
		"root": {{ID: "show", Name: "完美世界 (2021)", IsDir: true}},
		"show": {{ID: "range", Name: "101-200", IsDir: true}},
		"range": {
			{ID: "relative", Name: "01.mp4"},
			{ID: "absolute", Name: "150.mp4"},
		},
	}}
	p := planner.New(
		context.Background(),
		fs,
		1,
		planner.TaskConfig{
			TargetDirectoryID: "root",
			ActionType:        "rename",
			MediaType:         "auto",
			Recursive:         true,
		},
		nil,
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
	if len(plan.Actions) != 0 || len(plan.Skipped) != 2 {
		t.Fatalf("混合编号应全部跳过，actions=%+v skipped=%+v", plan.Actions, plan.Skipped)
	}
	for _, item := range plan.Skipped {
		if !strings.Contains(fmt.Sprint(item["reason"]), "分集范围目录与文件集数不一致") {
			t.Fatalf("unexpected skip: %+v", item)
		}
	}
}

func TestRenamePlanDeletesEmptyCollectionContainerAfterFlatten(t *testing.T) {
	fs := &mockFS{dirs: map[string][]domain.FileItem{
		"root": {{ID: "show", Name: "一人之下", IsDir: true}},
		"show": {{ID: "cat", Name: "前五季+番外+剧场版", IsDir: true}},
		"cat":  {{ID: "s1", Name: "第1季（2016）4K", IsDir: true}},
		"s1": {
			{ID: "e1", Name: "01.mp4"},
			{ID: "e2", Name: "02.mp4"},
		},
	}}
	tmdb := &mockTMDB{
		searchFn: func(query string, _ *int) []map[string]any {
			if strings.Contains(query, "一人之下") {
				return []map[string]any{
					{"id": 67063, "name": "一人之下", "original_name": "Hitori no Shita", "first_air_date": "2016-07-08"},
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
			TargetDirectoryID: "root",
			ActionType:        "rename",
			MediaType:         "auto",
			RenameMarker:      "tmdb",
			UseTMDB:           true,
			Recursive:         true,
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
	hasFlatten := false
	hasCatDelete := false
	for _, a := range plan.Actions {
		if flat, _ := a.Metadata["flatten_collection_dir"].(bool); flat {
			if a.Kind != moplan.ActionKindEnsureDir || a.TargetParentID != "show" {
				t.Fatalf("跨目录季目录必须先建目标 %v", a)
			}
			hasFlatten = true
			for _, id := range []string{"e1", "e2"} {
				moved := false
				for _, file := range plan.Actions {
					if file.SourceID == id && file.TargetParentID == "ref:"+a.ID {
						moved = true
					}
				}
				if !moved {
					t.Fatalf("未规划分集搬运 %s %+v", id, plan.Actions)
				}
			}
		}
		if a.Kind == moplan.ActionKindDeleteEmptyDir && a.SourceID == "cat" {
			hasCatDelete = true
		}
	}
	if !hasFlatten {
		t.Fatalf("expected flatten collection season relocate, actions=%+v", plan.Actions)
	}
	if !hasCatDelete {
		t.Fatalf("expected delete_empty_dir for collection container cat, actions=%+v", plan.Actions)
	}
}

func TestMovePlanDeletesEmptyCategoryDirsAfterWholeAndFileMoves(t *testing.T) {
	fs := &mockFS{dirs: map[string][]domain.FileItem{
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
	deleteIDs := map[string]string{}
	for _, a := range plan.Actions {
		if a.Kind != moplan.ActionKindDeleteEmptyDir {
			continue
		}
		deleteIDs[a.SourceID] = a.SourceName
	}
	for _, id := range []string{"movie_cat", "tv_cat", "tv_show"} {
		if _, ok := deleteIDs[id]; !ok {
			t.Fatalf("expected delete_empty_dir for %s, got deletes=%v", id, deleteIDs)
		}
	}
	for _, id := range []string{"movie_work", "season1"} {
		if _, ok := deleteIDs[id]; ok {
			t.Fatalf("whole-moved dir %s should not get delete_empty_dir", id)
		}
	}
}

func TestMovePlanToleratesFetchTVSeasonsFailureForOrganizedTV(t *testing.T) {
	checkOrganizedTVMove(t, &mockTMDB{
		lookupFn: func(id string) map[string]any {
			if id == "281392" {
				return map[string]any{"id": 281392, "name": "钢铁森林", "original_name": "钢铁森林", "first_air_date": "2026-01-01"}
			}
			return nil
		},
		seasonsErr: errors.New("seasons api down"),
	})
}

func TestMovePlanToleratesTMDBSearchFailureWhenOrganizedIDPreserved(t *testing.T) {
	checkOrganizedTVMove(t, &mockTMDB{
		lookupErr: errors.New("lookup down"),
		searchErr: errors.New("search down"),
	})
}

func checkOrganizedTVMove(t *testing.T, tmdb *mockTMDB) {
	t.Helper()
	filename := "钢铁森林 (2026) S01E01 [2160p H.265 DDP 5.1].mkv"
	fs := &mockFS{dirs: map[string][]domain.FileItem{
		"root": {
			{ID: "show", Name: "钢铁森林 (2026) {tmdb-281392}", IsDir: true},
			{ID: "target", Name: "新目标", IsDir: true},
		},
		"show":    {{ID: "season1", Name: "Season 01", IsDir: true}},
		"season1": {{ID: "ep01", Name: filename}},
		"target":  {},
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
			RenameMarker:      "off",
			UseTMDB:           true,
			Recursive:         true,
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
	var fileAction *moplan.PlanAction
	for i := range plan.Actions {
		if plan.Actions[i].SourceID == "ep01" {
			fileAction = &plan.Actions[i]
			break
		}
	}
	if fileAction == nil {
		t.Fatalf("expected file move action, actions=%+v", plan.Actions)
	}
	if got := fmt.Sprint(fileAction.Metadata["tmdb_id"]); got != "281392" {
		t.Fatalf("tmdb_id = %q, want 281392", got)
	}
}

func TestDirSeasonFallbackFromDirName(t *testing.T) {
	fs := &mockFS{dirs: map[string][]domain.FileItem{
		"root": {{ID: "d1", Name: "灵笼 第2季", IsDir: true}},
		"d1": {
			{ID: "f1", Name: "[BeanSub&FZSD][灵笼][01][1080P][x264].mkv"},
			{ID: "f2", Name: "[BeanSub&FZSD][灵笼][02][1080P][x264].mkv"},
		},
	}}
	tmdb := &mockTMDB{
		searchFn: func(query string, year *int) []map[string]any {
			if strings.Contains(query, "灵笼") {
				return []map[string]any{
					{"id": 91557, "name": "灵笼", "original_name": "Ling Long", "first_air_date": "2019-07-13"},
				}
			}
			return nil
		},
	}
	p := newTestPlanner(fs, tmdb, "root")
	plan, err := p.Build()
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, a := range plan.Actions {
		if a.SourceID != "f1" {
			continue
		}
		found = true
		if !strings.Contains(a.TargetName, "S02E01") {
			t.Fatalf("目录名「第2季」应推断季号: target=%q", a.TargetName)
		}
	}
	if !found {
		t.Fatalf("expected relocate action for f1, actions=%+v", plan.Actions)
	}
}

func TestQuickRenameIncludesSelectedTVWork(t *testing.T) {
	for _, tc := range []struct {
		name, episode string
		useTMDB       bool
	}{
		{name: "自动匹配", episode: "剥茧.2025.S01E01.1080p.mkv", useTMDB: true},
		{name: "分集已整理", episode: "剥茧 (2025) S01E01 {tmdb-123456}.mkv"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fs := &stalePlanFS{
				mockFS: mockFS{dirs: map[string][]domain.FileItem{
					"library": {
						{ID: "show", Name: "剥茧 (2025)", IsDir: true},
						{ID: "other", Name: "其他作品 (2025)", IsDir: true},
					},
					"show": {{ID: "s1", Name: "Season 01", IsDir: true}},
					"s1":   {{ID: "ep1", Name: tc.episode}},
				}},
				cached:    map[string][]domain.FileItem{},
				refreshes: map[string]int{},
			}
			tmdb := &mockTMDB{
				searchFn: func(query string, _ *int) []map[string]any {
					if query != "剥茧" {
						return nil
					}
					return []map[string]any{{"id": 123456, "name": "剥茧", "original_name": "剥茧", "first_air_date": "2025-12-29"}}
				},
			}
			p := planner.New(t.Context(), fs, 1, planner.TaskConfig{
				SourceParentID: "library", TargetDirectoryID: "show", ActionType: "rename",
				MediaType: "auto", RenameMarker: "tmdb", UseTMDB: tc.useTMDB, Recursive: true,
			}, planner.Settings{"mo_tmdb_api_key": "test-key"}, "quick-tv", tmdb, nil, nil, nil)
			plan, err := p.Build()
			if err != nil {
				t.Fatal(err)
			}
			for _, a := range plan.Actions {
				if a.SourceID != "show" || a.Metadata["kind_label"] != "dir_rename" {
					continue
				}
				if a.TargetName != "剥茧 (2025) {tmdb-123456}" || a.SourceParentID != "library" || a.TargetParentID != "library" {
					t.Fatalf("作品目录改名动作不正确: %+v", a)
				}
				if fs.refreshes["other"] != 0 {
					t.Fatal("一次性整理不应扫描同级作品")
				}
				return
			}
			t.Fatalf("计划缺少所选作品目录改名: %+v", plan.Actions)
		})
	}
}

func TestOrganizeRecognizesShowWithNumberedEpisodes(t *testing.T) {
	for _, tc := range []struct {
		name, source, parent, action, target string
	}{
		{name: "上级目录任务", source: "inbox", action: "rename"},
		{name: "后台原地整理作品", source: "show", action: "rename"},
		{name: "后台移动整理作品", source: "show", action: "move", target: "library"},
		{name: "右键整理上级目录", source: "inbox", parent: "0", action: "rename"},
		{name: "右键原地整理作品", source: "show", parent: "inbox", action: "rename"},
		{name: "右键移动整理作品", source: "show", parent: "inbox", action: "move", target: "library"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fs := &stalePlanFS{
				mockFS: mockFS{dirs: map[string][]domain.FileItem{
					"0":     {{ID: "inbox", Name: "转存待整理", IsDir: true}},
					"inbox": {{ID: "show", Name: "后会友期", IsDir: true}, {ID: "sibling", Name: "其他作品", IsDir: true}},
					"show":  {{ID: "ep1", Name: "第01期.mkv"}, {ID: "ep2", Name: "第02期.mkv"}, {ID: "ep3", Name: "第03期.mkv"}},
				}},
				cached:    map[string][]domain.FileItem{},
				refreshes: map[string]int{},
			}
			tmdb := &mockTMDB{searchFn: func(query string, _ *int) []map[string]any {
				if query != "后会友期" {
					return nil
				}
				return []map[string]any{{"id": 123456, "name": "后会友期", "first_air_date": "2025-01-01"}}
			}}
			cfg := map[string]any{
				"target_directory": "/" + tc.source, "target_directory_id": tc.source,
				"target_root": "/library", "target_root_id": tc.target,
				"action_type": tc.action, "media_type": "auto", "rename_marker": "off", "use_tmdb": true, "recursive": true,
			}
			if tc.source == "show" {
				cfg["target_directory"] = "/转存待整理/后会友期"
			}
			if tc.parent != "" {
				data, err := json.Marshal(cfg)
				if err != nil {
					t.Fatal(err)
				}
				svc := mediaorganize.NewService(mediaorganize.ServiceOptions{})
				task, err := svc.CreateQuickTask(&domain.MediaOrganizeTask{TaskName: tc.name, AccountID: 1, Config: data}, &tc.parent, false)
				if err != nil {
					t.Fatal(err)
				}
				cfg = nil
				if err := json.Unmarshal(task.Config, &cfg); err != nil {
					t.Fatal(err)
				}
			}
			p := planner.New(t.Context(), fs, 1, planner.TaskConfigFromMap(cfg),
				planner.Settings{"mo_tmdb_api_key": "test-key", "mo_tmdb_request_interval_ms": 1}, "quick-tv", tmdb, nil, nil, nil)
			plan, err := p.Build()
			if err != nil {
				t.Fatal(err)
			}
			if tc.source == "show" && fs.refreshes["sibling"] != 0 {
				t.Fatalf("整理作品时不应扫描同级作品：%v", fs.refreshes)
			}
			for episode := 1; episode <= 3; episode++ {
				id := fmt.Sprintf("ep%d", episode)
				want := fmt.Sprintf("后会友期 (2025) S01E%02d.mkv", episode)
				found := false
				for _, a := range plan.Actions {
					if a.SourceID != id {
						continue
					}
					if a.TargetName != want || a.Metadata["media_kind"] != "tv" || a.Metadata["tmdb_id"] != "123456" {
						t.Fatalf("分集整理动作不正确：%+v", a)
					}
					found = true
				}
				if !found {
					t.Fatalf("计划缺少 %s：分组=%+v，跳过=%+v", id, plan.Diagnostics["groups"], plan.Skipped)
				}
			}
		})
	}
}

func TestSelectedWorkParentChanged(t *testing.T) {
	fs := &mockFS{dirs: map[string][]domain.FileItem{
		"0":       {{ID: "library", Name: "新目录", IsDir: true}},
		"library": {{ID: "show", Name: "一人之下 (2016)", IsDir: true}},
		"show":    {{ID: "ep", Name: "一人之下.S01E01.mp4"}},
	}}
	cfg := planner.TaskConfig{TargetDirectory: "/原目录/一人之下 (2016)/", TargetDirectoryID: "show",
		TargetRootID: "dst", ActionType: "move"}
	build := func() (*moplan.Plan, error) {
		return planner.New(t.Context(), fs, 1, cfg, nil, "selected", nil, nil, nil, nil).Build()
	}
	plan, err := build()
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, a := range plan.Actions {
		if a.SourceID == "show" {
			t.Fatalf("移动模式不应操作所选目录本身：%+v", a)
		}
		if a.SourceID == "ep" && a.SourceParentID == "show" && a.TargetName == "一人之下 (2016) S01E01.mp4" {
			found = true
		}
	}
	if !found {
		t.Fatalf("应按所选目录 ID 整理剧集：%+v", plan.Actions)
	}
	cfg.ActionType = "rename"
	if _, err := build(); err == nil {
		t.Fatal("改名时必须先确认所选目录的上级")
	}
	cfg.ActionType, cfg.SourceParentID = "move", "wrong"
	if _, err := build(); err == nil {
		t.Fatal("不能忽略右键选择的上级 ID 不匹配")
	}
}

func TestSelectedShowPromotesMovieToSibling(t *testing.T) {
	fs := &mockFS{dirs: map[string][]domain.FileItem{
		"0":       {{ID: "library", Name: "测试专用", IsDir: true}},
		"library": {{ID: "show", Name: "一人之下", IsDir: true}},
		"show": {
			{ID: "collection", Name: "前五季+番外+剧场版", IsDir: true},
			{ID: "a", Name: "01 4K.mp4"}, {ID: "b", Name: "02 4K.mp4"}, {ID: "c", Name: "03 4K.mp4"},
		},
		"collection": {
			{ID: "s1", Name: "第1季（2016）4K", IsDir: true},
			{ID: "s2", Name: "第2季（2017）4K", IsDir: true},
			{ID: "movie", Name: "锈铁重现（2024）4K", IsDir: true},
		},
		"s1":    {{ID: "ep1", Name: "01.mp4"}},
		"s2":    {{ID: "ep2", Name: "01.mp4"}},
		"movie": {{ID: "film", Name: "4K.mp4"}},
	}}
	for _, tc := range []struct{ parent, filename string }{
		{"", "4K.mp4"}, {"library", "4K.mp4"},
		{"", "锈铁重现 (2024).mp4"}, {"library", "锈铁重现 (2024).mp4"},
	} {
		parent := tc.parent
		fs.dirs["movie"][0].Name = tc.filename
		cfg := planner.TaskConfig{TargetDirectory: "/测试专用/一人之下/", TargetDirectoryID: "show",
			SourceParentID: parent, ActionType: "rename", RenameMarker: "off"}
		plan, err := planner.New(t.Context(), fs, 1, cfg, nil, "series", nil, nil, nil, nil).Build()
		if err != nil {
			t.Fatal(err)
		}
		var movieRef, filmTarget string
		for _, a := range plan.Actions {
			switch a.SourceID {
			case "movie":
				if a.Kind == moplan.ActionKindEnsureDir && a.TargetParentID == "library" {
					movieRef = "ref:" + a.ID
				}
			case "film":
				filmTarget = a.TargetParentID
			case "a", "b", "c", "library":
				t.Fatalf("不应处理散集或上级目录：%+v", a)
			}
		}
		if movieRef == "" || filmTarget != movieRef || len(plan.Skipped) != 3 {
			t.Fatalf("上级 ID=%q，文件=%q，电影目标=%q，文件落点=%q，跳过=%v", parent, tc.filename, movieRef, filmTarget, plan.Skipped)
		}
	}
}

func TestWholeMoveRequiresOneWorkPerSource(t *testing.T) {
	fs := &mockFS{dirs: map[string][]domain.FileItem{
		"root":  {{ID: "mixed", Name: "待看", IsDir: true}},
		"mixed": {{ID: "a", Name: "流浪地球 (2019).mkv"}, {ID: "b", Name: "无间道 (2002).mkv"}},
		"dst":   {},
	}}
	p := planner.New(t.Context(), fs, 1, planner.TaskConfig{TargetDirectoryID: "root", TargetRootID: "dst", ActionType: "move", MediaType: "movie", Recursive: true}, planner.Settings{}, "mixed", nil, func(string) {}, nil, func() error { return nil })
	plan, err := p.Build()
	if err != nil {
		t.Fatal(err)
	}
	targets := map[string]bool{}
	for _, a := range plan.Actions {
		if a.Kind == moplan.ActionKindMoveAndRenameDir && a.SourceID == "mixed" {
			t.Fatal("多个作品不能整体搬运")
		}
		if a.Kind == moplan.ActionKindRelocate {
			targets[a.TargetParentID] = true
		}
	}
	if len(targets) != 2 {
		t.Fatalf("应分别搬运两部电影 %+v", plan.Actions)
	}
}
