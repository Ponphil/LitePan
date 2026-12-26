package strm

import (
	"strings"
	"testing"

	"litepan/internal/core/driverexec"
	"litepan/internal/domain"
	"litepan/internal/file"
	"litepan/internal/store"
)

func TestUpdateTaskResetsInitialScanWhenSourceChanges(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(t *testing.T, st *store.Store, input *domain.StrmTask)
	}{
		{"path", func(_ *testing.T, _ *store.Store, input *domain.StrmTask) {
			input.Path = "/剧集"
		}},
		{"account", func(t *testing.T, st *store.Store, input *domain.StrmTask) {
			id, err := st.Accounts.Create(t.Context(), &domain.Account{Name: "另一个账号", DriverType: "LocalFs", Config: "{}"})
			if err != nil {
				t.Fatal(err)
			}
			input.AccountID = id
		}},
		{"parent", func(_ *testing.T, _ *store.Store, input *domain.StrmTask) {
			input.ParentID = "other-parent"
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			svc, st := testService(t)
			svc.strmDir = t.TempDir()
			task := createOutputMoveTask(t, svc, st, "")
			if err := st.StrmTasks.UpdateScan(t.Context(), task.ID, domain.StrmScanPatch{InitialScanDone: true}); err != nil {
				t.Fatal(err)
			}
			input := *task
			tc.change(t, st, &input)
			updated, err := svc.UpdateTask(t.Context(), task.ID, &input)
			if err != nil {
				t.Fatal(err)
			}
			if updated.InitialScanDone {
				t.Fatalf("%s 改变后应重置首扫标记：%+v", tc.name, updated)
			}
		})
	}
}

func TestUpdateTaskRejectsSourceChangeWithMonitorBranches(t *testing.T) {
	svc, st := testService(t)
	svc.strmDir = t.TempDir()
	svc.branches = st.StrmBranches
	task := createOutputMoveTask(t, svc, st, "")
	if _, err := svc.CreateBranch(t.Context(), &domain.StrmBranch{
		TaskID:   task.ID,
		ParentID: "movie-id",
		Path:     "/电影/子目录",
	}, nil); err != nil {
		t.Fatal(err)
	}

	input := *task
	input.Path = "/剧集"
	if _, err := svc.UpdateTask(t.Context(), task.ID, &input); err == nil || !strings.Contains(err.Error(), "监控分支") {
		t.Fatalf("已有监控分支时换源应被拒绝，得到 %v", err)
	}
	stored, err := svc.GetTask(t.Context(), task.ID)
	if err != nil {
		t.Fatal(err)
	}
	if stored.Path != "/电影" {
		t.Fatalf("被拒绝后不应保存新源目录，得到 %q", stored.Path)
	}
}

func TestValidateMonitorBranchesRejectsOtherAccount(t *testing.T) {
	task := &domain.StrmTask{AccountID: 7, Path: "/云影音"}
	branch := &domain.StrmBranch{
		AccountID:    8,
		ParentID:     "movie-id",
		Path:         "/云影音/电影",
		RelativePath: "电影",
		BranchType:   domain.StrmBranchTypeTemporary,
	}
	if err := validateMonitorBranches(task, []*domain.StrmBranch{branch}); err == nil {
		t.Fatal("运行前应拒绝属于其他账号的监控分支")
	}
}

func TestValidateMonitorBranchesRejectsHistoricalBaseOutsideTask(t *testing.T) {
	task := &domain.StrmTask{AccountID: 7, Path: "/剧集"}
	branch := &domain.StrmBranch{
		AccountID:    7,
		ParentID:     "movie-id",
		Path:         "/电影",
		RelativePath: "电影",
		BranchType:   domain.StrmBranchTypeBase,
	}
	if err := validateMonitorBranches(task, []*domain.StrmBranch{branch}); err == nil {
		t.Fatal("换源后仍指向旧目录的入口分支应被拒绝")
	}
	root := &domain.StrmBranch{AccountID: 7, ParentID: "root-id", Path: "/剧集", BranchType: domain.StrmBranchTypeBase}
	if err := validateMonitorBranches(task, []*domain.StrmBranch{root}); err != nil {
		t.Fatalf("指向当前任务根的入口分支应允许：%v", err)
	}
	currentRoot := &domain.StrmTask{AccountID: 7, ParentID: "new-root-id", Path: "/剧集"}
	staleRoot := &domain.StrmBranch{AccountID: 7, ParentID: "old-root-id", Path: "/剧集", BranchType: domain.StrmBranchTypeBase}
	if err := validateMonitorBranches(currentRoot, []*domain.StrmBranch{staleRoot}); err == nil {
		t.Fatal("同路径但目录 ID 已过期的入口分支应被拒绝")
	}
	if err := validateMonitorBranches(currentRoot, []*domain.StrmBranch{
		{AccountID: 7, ParentID: "new-root-id", Path: "/剧集", BranchType: domain.StrmBranchTypeBase},
	}); err != nil {
		t.Fatalf("目录 ID 仍指向当前任务根的入口分支应允许：%v", err)
	}
	spaceChild := &domain.StrmBranch{AccountID: 7, ParentID: "old-sub-id", Path: "/电影/子 ", RelativePath: "子", BranchType: domain.StrmBranchTypeTemporary}
	if err := validateMonitorBranches(&domain.StrmTask{AccountID: 7, ParentID: "root-id", Path: "/电影"}, []*domain.StrmBranch{spaceChild}); err != nil {
		t.Fatalf("相对路径按落库的 SafeName 规范比较，尾空格不应导致误拒：%v", err)
	}
}

func TestValidateMonitorBranchIdentitiesRejectsStaleSubdirID(t *testing.T) {
	files := file.NewService(driverexec.New(metadataTestProvider{drv: &metadataTestDriver{items: map[string][]domain.FileItem{
		"new-root": {{ID: "new-sub-id", Name: "子", IsDir: true}},
	}}}, nil), nil, nil, nil, nil, nil)
	task := &domain.StrmTask{AccountID: 7, ParentID: "new-root", Path: "/电影"}
	branch := &domain.StrmBranch{AccountID: 7, ParentID: "old-sub-id", Path: "/电影/子", RelativePath: "子", BranchType: domain.StrmBranchTypeTemporary}
	if _, err := validateMonitorBranchIdentities(t.Context(), task, []*domain.StrmBranch{branch}, files, map[string][]domain.FileItem{}); err == nil {
		t.Fatal("同相对路径但旧 ParentID 的历史临时分支应被拒绝")
	}
	branch.ParentID = "new-sub-id"
	if _, err := validateMonitorBranchIdentities(t.Context(), task, []*domain.StrmBranch{branch}, files, map[string][]domain.FileItem{}); err != nil {
		t.Fatalf("从当前任务根解析到的 ParentID 应允许：%v", err)
	}
}

func TestValidateMonitorBranchIdentitiesAllowsMissingDirectoryForCleanup(t *testing.T) {
	files := file.NewService(driverexec.New(metadataTestProvider{drv: &metadataTestDriver{items: map[string][]domain.FileItem{
		"base-id": {},
	}}}, nil), nil, nil, nil, nil, nil)
	task := &domain.StrmTask{AccountID: 7, ParentID: "base-id", Path: "/电影"}
	branch := &domain.StrmBranch{AccountID: 7, ParentID: "missing-id", Path: "/电影/子", RelativePath: "子", BranchType: domain.StrmBranchTypeTemporary}
	if missing, err := validateMonitorBranchIdentities(t.Context(), task, []*domain.StrmBranch{branch}, files, map[string][]domain.FileItem{}); err != nil || !missing[branch.ParentID] {
		t.Fatalf("已不存在的监控分支应交给失效清理流程：%v", err)
	}
	if !branchPathWithinTask("/", "/") {
		t.Fatal("任务根为 / 时，根分支不应被判定为越界")
	}
}

func TestValidateMonitorBranchIdentitiesUsesSanitizedNames(t *testing.T) {
	items := map[string][]domain.FileItem{
		"base-id": {{ID: "dir-id", Name: "子 ", IsDir: true}},
	}
	files := file.NewService(driverexec.New(metadataTestProvider{drv: &metadataTestDriver{items: items}}, nil), nil, nil, nil, nil, nil)
	task := &domain.StrmTask{AccountID: 7, ParentID: "base-id", Path: "/云影音"}
	branch := &domain.StrmBranch{AccountID: 7, ParentID: "dir-id", Path: "/云影音/子 ", RelativePath: "子", BranchType: domain.StrmBranchTypeTemporary}
	if _, err := validateMonitorBranchIdentities(t.Context(), task, []*domain.StrmBranch{branch}, files, map[string][]domain.FileItem{}); err != nil {
		t.Fatalf("SafeName 净化后的尾空格目录应能解析：%v", err)
	}
	items["base-id"] = append(items["base-id"], domain.FileItem{ID: "file-no-space", Name: "子"})
	if _, err := validateMonitorBranchIdentities(t.Context(), task, []*domain.StrmBranch{branch}, files, map[string][]domain.FileItem{}); err != nil {
		t.Fatalf("同名普通文件不应参与目录身份匹配：%v", err)
	}
	items["base-id"] = append(items["base-id"], domain.FileItem{ID: "dir-no-space", Name: "子", IsDir: true})
	if _, err := validateMonitorBranchIdentities(t.Context(), task, []*domain.StrmBranch{branch}, files, map[string][]domain.FileItem{}); err == nil {
		t.Fatal("两个原始目录名净化后相同，无法确定身份时必须拒绝")
	}
}
