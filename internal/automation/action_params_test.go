package automation

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	_ "litepan/drivers/LocalFs"
	"litepan/internal/cache"
	"litepan/internal/core/driverexec"
	"litepan/internal/domain"
	"litepan/internal/driver"
	"litepan/internal/embyproxy"
	filesvc "litepan/internal/file"
	"litepan/internal/fnosproxy"
	"litepan/internal/mediaorganize"
	"litepan/internal/mediaorganize/executor"
	"litepan/internal/mediaorganize/planner"
	"litepan/internal/settings"
	"litepan/internal/store"
	"litepan/internal/strm"
	"litepan/internal/strmscrape"
)

func TestParseLegacyActionParams(t *testing.T) {
	actions := decodeActions([]byte(`[
		{"type":"delay"},
		{"type":"delay","params":{"seconds":" 4 "}},
		{"type":"delay","params":{"seconds":100000}},
		{"type":"strm","params":{"task_id":12}},
		{"type":"strm","params":{"task_id":" 12 ","run_mode":" full "}},
		{"type":"emby_refresh","params":{}},
		{"type":"emby_complete_media_info","params":{"emby_id":" server ","mode":" library ","library_id":" movies "}}
	]`))
	for i, want := range []int{1, 4, 24 * 3600} {
		if got := parseDelaySeconds(actions[i].Params); got != want {
			t.Fatalf("延时动作 %d 得到 %d 秒，期望 %d 秒", i, got, want)
		}
	}
	for i, wantMode := range []string{domain.StrmRunModeAuto, domain.StrmRunModeFull} {
		if got := parseStrmScanParams(actions[i+3].Params); got.taskID != 12 || got.runMode != wantMode {
			t.Fatalf("STRM 参数=%+v，期望 ID=12，模式=%q", got, wantMode)
		}
	}
	if got := parseEmbyActionParams(actions[5].Params); got != (embyActionParams{mode: "global"}) {
		t.Fatalf("旧 Emby 规则应默认全库并由反代服务选择实例：%+v", got)
	}
	if got := parseEmbyActionParams(actions[6].Params); got != (embyActionParams{configID: "server", mode: "library", libraryID: "movies"}) {
		t.Fatalf("指定实例和媒体库的补全参数有误：%+v", got)
	}
}

func TestPrepareLegacyOrganizeParams(t *testing.T) {
	actions := prepareActions(decodeActions([]byte(`[
		{"type":"organize","params":{"task_id":" org-01 "}},
		{"type":"organize","params":{"task_id":12,"max_risk_percent":"0"}},
		{"type":"organize","params":{"task_id":"old","max_risk_percent":null}},
		{"type":"organize","params":{"task_id":"upper","max_risk_percent":120}},
		{"type":"organize","params":{"task_id":"lower","max_risk_percent":-2}}
	]`)))
	for i, want := range []organizeActionParams{
		{taskID: "org-01", maxRiskPercent: 30}, {taskID: "12", maxRiskPercent: 0},
		{taskID: "old", maxRiskPercent: 30}, {taskID: "upper", maxRiskPercent: 100},
		{taskID: "lower", maxRiskPercent: 0},
	} {
		if got := actions[i].organize; got != want {
			t.Fatalf("旧版目录整理参数为 %+v，期望 %+v", got, want)
		}
	}
}

func TestRunRuleWithLegacyScrapeAndFnosParams(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	db, err := store.Open(ctx, store.Options{Memory: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if err := db.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	repos := store.New(db)
	set, err := settings.New(ctx, repos.Configs)
	if err != nil {
		t.Fatal(err)
	}
	type request struct {
		path string
		body string
	}
	requests := make(chan request, 5)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.Method + " " + r.URL.Path {
		case "GET /3/movie/603":
			_, _ = fmt.Fprint(w, `{"id":603,"title":"测试电影","release_date":"1999-03-31"}`)
		case "GET /3/search/movie":
			_, _ = fmt.Fprint(w, `{"results":[]}`)
		case "POST /v/api/v2/user/loginByPassword":
			_, _ = fmt.Fprint(w, `{"code":0,"data":{"token":"test-token"}}`)
		case "POST /v/api/v1/mdb/scan/lib-1", "POST /v/api/v1/mdb/refresh":
			var body json.RawMessage
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil || r.Header.Get("Authorization") != "test-token" {
				http.Error(w, "媒体库请求无效", http.StatusBadRequest)
				return
			}
			select {
			case requests <- request{path: r.URL.Path, body: string(body)}:
			default:
				http.Error(w, "媒体库请求过多", http.StatusBadRequest)
				return
			}
			_, _ = fmt.Fprint(w, `{"code":0,"data":true}`)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(upstream.Close)
	if err := set.Update(ctx, map[string]string{
		settings.KeyMOTmdbAPIKey: "test-key", settings.KeyMOTmdbAPIHost: upstream.URL,
		settings.KeyStrmScrapeWriteMode: strmscrape.WriteModeOverwrite,
		settings.KeyStrmScrapeActors:    "false", settings.KeyStrmScrapeFanart: "false", settings.KeyStrmScrapeClearLogo: "false",
		settings.KeyFnosURL: upstream.URL, settings.KeyFnosAdminUsername: "admin", settings.KeyFnosAdminPassword: "test-password",
	}); err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	output := filepath.Join(root, "movies")
	if err := os.Mkdir(output, 0o700); err != nil {
		t.Fatal(err)
	}
	stem := filepath.Join(output, "Matrix (1999) {tmdb-603}")
	nfo := stem + ".nfo"
	for path, body := range map[string]string{
		stem + ".strm": "http://localhost/movie", filepath.Join(output, "Unmatched.strm"): "http://localhost/unmatched",
		nfo: "<movie><title>已有标题</title></movie>",
	} {
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	accountID, err := repos.Accounts.Create(ctx, &domain.Account{Name: "本地测试", DriverType: "localfs", IsActive: true, Config: "{}"})
	if err != nil {
		t.Fatal(err)
	}
	taskID, err := repos.StrmTasks.Create(ctx, &domain.StrmTask{Name: "刮削测试", AccountID: accountID, OutputFolder: "movies"})
	if err != nil {
		t.Fatal(err)
	}
	strmSvc := strm.NewService(strm.ServiceOptions{Repo: repos.StrmTasks, Settings: set, StrmDir: root})
	opts := Options{
		Rules: repos.AutomationRules, Runs: repos.AutomationRuns, Strm: strmSvc,
		StrmScrape: strmscrape.New(strmscrape.Options{Strm: strmSvc, Settings: set, DataDir: t.TempDir(), StrmDir: root}),
		Fnos:       fnosproxy.New(fnosproxy.Options{Settings: set}),
	}
	run := func(name, actions string, wantStatus string) {
		t.Helper()
		created, err := New(opts).CreateRule(ctx, RuleInput{
			Name: name, TriggerType: domain.AutomationTriggerWebhook,
			TriggerConfig: map[string]any{"event": name}, Actions: decodeActions([]byte(actions)),
		})
		if err != nil {
			t.Fatal(err)
		}
		service := New(opts)
		service.appCtx = ctx
		service.runRule(created.ID, "manual")
		runs, err := repos.AutomationRuns.List(ctx, created.ID, 1)
		if err != nil || len(runs) != 1 {
			t.Fatalf("读取运行记录失败：记录数=%d，错误=%v", len(runs), err)
		}
		if runs[0].Status != wantStatus {
			t.Fatalf("运行状态=%s，期望=%s，记录=%s", runs[0].Status, wantStatus, runs[0].Result)
		}
	}
	run("scrape-default", fmt.Sprintf(`[
		{"type":"strm_scrape","params":{"task_id":" %d "}},
		{"type":"fnos_scan","params":{"library_id":" lib-1 "}},
		{"type":"fnos_refresh_metadata","params":{"library_id":"lib-1","refresh_mode":0}},
		{"type":"fnos_refresh_metadata","params":{"library_id":"lib-1","refresh_mode":"1"}},
		{"type":"fnos_refresh_metadata","params":{"library_id":"lib-1"}}
	]`, taskID), domain.AutomationRunSuccess)
	if data, err := os.ReadFile(nfo); err != nil || !strings.Contains(string(data), "测试电影") {
		t.Fatalf("省略写入方式应按全局设置覆盖已有 NFO：%s，错误=%v", data, err)
	}
	for _, want := range []request{
		{"/v/api/v1/mdb/scan/lib-1", `{"guid":"lib-1"}`},
		{"/v/api/v1/mdb/refresh", `{"mdb_guid":"lib-1","refresh_mode":0}`},
		{"/v/api/v1/mdb/refresh", `{"mdb_guid":"lib-1","refresh_mode":1}`},
		{"/v/api/v1/mdb/refresh", `{"mdb_guid":"lib-1","refresh_mode":0}`},
	} {
		select {
		case got := <-requests:
			if got != want {
				t.Fatalf("飞牛请求=%+v，期望=%+v", got, want)
			}
		default:
			t.Fatalf("缺少飞牛请求：%+v", want)
		}
	}
	run("scrape-strict", fmt.Sprintf(`[
		{"type":"strm_scrape","params":{"task_id":%d,"failure_policy":"any_failed"}},
		{"type":"fnos_scan","params":{"library_id":"lib-1"}}
	]`, taskID), domain.AutomationRunFailed)
	if len(requests) != 0 {
		t.Fatal("刮削遇到失败时应中断后续飞牛动作")
	}
}

type localOrganizePlan struct{ files *filesvc.Service }

func (p localOrganizePlan) Build(ctx context.Context, id string, task *domain.MediaOrganizeTask, cfg, _ map[string]any, hooks mediaorganize.PlannerHooks) (*mediaorganize.Plan, error) {
	settings := planner.Settings{"mo_media_tag_order": "[]"}
	return planner.New(ctx, p.files, task.AccountID, planner.TaskConfigFromMap(cfg), settings, id, nil, hooks.Log, nil, hooks.CheckStop).Build()
}

type localOrganizeApply struct{ files *filesvc.Service }

func (e localOrganizeApply) Apply(ctx context.Context, plan *mediaorganize.Plan, _ string, accountID int64, _, _ map[string]any, hooks mediaorganize.ExecutorHooks) error {
	_, err := executor.New(ctx, e.files, plan, accountID, false, hooks.Log, hooks.CheckStop).Apply()
	return err
}

func TestRunRuleWithLegacyParamsOnLocalFilesAndEmbyHTTP(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 25*time.Second)
	defer cancel()
	db, err := store.Open(ctx, store.Options{Memory: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if err := db.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	repos := store.New(db)
	set, err := settings.New(ctx, repos.Configs)
	if err != nil {
		t.Fatal(err)
	}
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		key := r.URL.Query().Get("ApiKey")
		switch {
		case r.URL.Path == "/ScheduledTasks" && key == "first-key":
			_, _ = fmt.Fprint(w, `[]`)
		case r.URL.Path == "/Library/Refresh" && r.Method == http.MethodPost && key == "first-key":
			w.WriteHeader(http.StatusNoContent)
		case r.URL.Path == "/Library/SelectableMediaFolders" && key == "second-key":
			_, _ = fmt.Fprint(w, `[{"Id":"lib-movies","Name":"电影"}]`)
		case r.URL.Path == "/Items" && key == "second-key" && r.URL.Query().Get("ParentId") == "lib-movies":
			_, _ = fmt.Fprint(w, `{"Items":[],"TotalRecordCount":0}`)
		default:
			http.Error(w, "意外的实例或媒体库请求", http.StatusBadRequest)
		}
	}))
	t.Cleanup(upstream.Close)
	configs := []embyproxy.Config{
		{ID: "primary", Name: "默认实例", EmbyURL: upstream.URL, APIKey: "first-key"},
		{ID: "secondary", Name: "指定实例", EmbyURL: upstream.URL, APIKey: "second-key"},
	}
	if err := set.Update(ctx, map[string]string{settings.KeyEmbyProxyInstances: string(mustJSON(configs))}); err != nil {
		t.Fatal(err)
	}

	libraryRoot, outputDir := t.TempDir(), t.TempDir()
	sourceDir, destDir := filepath.Join(libraryRoot, "incoming"), filepath.Join(libraryRoot, "library")
	for _, dir := range []string{sourceDir, destDir} {
		if err := os.Mkdir(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	sourcePath := filepath.Join(sourceDir, "The.Matrix.1999.1080p.WEB-DL.H264.mp4")
	if err := os.WriteFile(sourcePath, []byte("本地扫描测试文件"), 0o600); err != nil {
		t.Fatal(err)
	}
	accountID, err := repos.Accounts.Create(ctx, &domain.Account{
		Name: "本地测试", DriverType: "localfs", IsActive: true,
		Config: string(mustJSON(map[string]string{"root_path": libraryRoot})),
	})
	if err != nil {
		t.Fatal(err)
	}
	taskID, err := repos.StrmTasks.Create(ctx, &domain.StrmTask{
		Name: "本地 STRM", AccountID: accountID, ParentID: destDir, Path: "/library", OutputFolder: "media", Recursive: true,
		Extensions: "mp4", ScanMode: domain.StrmScanModeIncrementalMissing, Status: domain.StrmStatusActive,
		ScheduleMode: domain.StrmScheduleManual,
	})
	if err != nil {
		t.Fatal(err)
	}
	organizeTask := &domain.MediaOrganizeTask{ID: "local-organize", TaskName: "本地整理", AccountID: accountID, Status: domain.MediaOrganizeStatusIdle,
		Config: mustJSON(map[string]any{
			"target_directory": "/incoming", "target_directory_id": sourceDir, "target_root": "/library", "target_root_id": destDir,
			"action_type": "move", "media_type": "movie", "recursive": true, "file_extensions": "mp4", "use_tmdb": false,
		})}
	if err := repos.MediaOrganizeTasks.Create(ctx, organizeTask); err != nil {
		t.Fatal(err)
	}
	mgr := driver.NewManager(repos.Accounts, repos.AuthStates, repos.Configs, nil)
	cacheSvc := cache.NewService(cache.Options{MaxItems: 32})
	t.Cleanup(cacheSvc.Close)
	accountMarker := cache.DirKey(accountID, "cached-folder")
	otherMarker := cache.DirKey(accountID+1, "cached-folder")
	for _, key := range []string{accountMarker, otherMarker} {
		cacheSvc.Set(key, cache.DirList{{ID: "cached"}}, time.Hour)
	}
	files := filesvc.NewService(driverexec.New(mgr, nil), cacheSvc, repos.Accounts, nil, set, nil)
	strmSvc := strm.NewService(strm.ServiceOptions{Repo: repos.StrmTasks, Settings: set, Files: files, StrmDir: outputDir})
	organizeSvc := mediaorganize.NewService(mediaorganize.ServiceOptions{
		Repo: repos.MediaOrganizeTasks, Settings: set, Files: files, DataDir: t.TempDir(),
		Planner: localOrganizePlan{files}, Executor: localOrganizeApply{files},
	})
	opts := Options{Rules: repos.AutomationRules, Runs: repos.AutomationRuns, Files: files, Organize: organizeSvc, Strm: strmSvc, Emby: embyproxy.New(embyproxy.Options{Settings: set})}
	input := RuleInput{
		Name: "旧版参数联动", TriggerType: domain.AutomationTriggerWebhook,
		TriggerConfig: map[string]any{"event": "test.local"},
		Actions: decodeActions([]byte(fmt.Sprintf(`[
			{"type":"delay"},
			{"type":"cache_clear"},
			{"type":"organize","params":{"task_id":" local-organize ","max_risk_percent":"0"}},
			{"type":"strm","params":{"task_id":" %d "}},
			{"type":"emby_refresh","params":{}},
			{"type":"emby_complete_media_info","params":{"emby_id":" secondary ","mode":" library ","library_id":" lib-movies "}}
		]`, taskID))),
	}
	created, err := New(opts).CreateRule(ctx, input)
	if err != nil {
		t.Fatal(err)
	}
	service := New(opts)
	service.appCtx = ctx
	stored, err := service.GetRule(ctx, created.ID)
	if err != nil || len(stored.Actions) != len(input.Actions) || stored.Actions[2].Params["max_risk_percent"] != "0" || stored.Actions[3].Params["task_id"] != " "+strconv.FormatInt(taskID, 10)+" " || len(stored.Actions[4].Params) != 0 {
		t.Fatalf("入库后旧参数格式被改变：%+v，错误=%v", stored.Actions, err)
	}
	service.runRule(created.ID, "manual")
	runs, err := repos.AutomationRuns.List(ctx, created.ID, 1)
	if err != nil || len(runs) != 1 || runs[0].Status != domain.AutomationRunSuccess {
		if len(runs) == 1 {
			t.Logf("运行记录=%s", runs[0].Result)
		}
		t.Fatalf("持久化的规则没有成功执行：运行数=%d，错误=%v", len(runs), err)
	}
	steps, _ := decodeMap(runs[0].Result)["steps"].([]any)
	if len(steps) != len(input.Actions) {
		t.Fatalf("所有动作均应有运行记录，实际 %v", steps)
	}
	stepData := func(index int) map[string]any {
		t.Helper()
		step, _ := steps[index].(map[string]any)
		data, _ := step["data"].(map[string]any)
		if step["status"] != "success" || data == nil {
			t.Fatalf("动作 %d 未成功：%+v", index, step)
		}
		return data
	}
	if got := stepData(0)["seconds"]; got != float64(1) {
		t.Fatalf("旧延时规则应执行 1 秒，实际 %v", got)
	}
	if ids, _ := stepData(1)["account_ids"].([]any); len(ids) != 1 || ids[0] != float64(accountID) {
		t.Fatalf("刷新目录应只处理整理与 STRM 共用的账号：%v", ids)
	}
	if _, exists := cacheSvc.Get(accountMarker); exists {
		t.Fatal("关联账号的目录缓存没有被刷新")
	}
	if _, exists := cacheSvc.Get(otherMarker); !exists {
		t.Fatal("其他账号的目录缓存被意外刷新")
	}
	if got := stepData(2); got["task_id"] != organizeTask.ID || got["max_risk_percent"] != float64(0) {
		t.Fatalf("执行的整理任务或零容忍阈值错误：%+v", got)
	}
	if got := stepData(3)["task_id"]; got != float64(taskID) {
		t.Fatalf("执行了错误的 STRM 任务：%v", got)
	}
	if got := stepData(4); got["emby_id"] != "primary" || got["mode"] != "global" {
		t.Fatalf("旧规则应刷新默认实例全库：%+v", got)
	}
	if got := stepData(5); got["config_id"] != "secondary" || got["library_id"] != "lib-movies" {
		t.Fatalf("应在指定实例、指定媒体库补全：%+v", got)
	}
	if _, err := os.Stat(sourcePath); !os.IsNotExist(err) {
		t.Fatalf("文件应已移出源目录，os.Stat 错误=%v", err)
	}
	workName := "The Matrix (1999)"
	organizedPath := filepath.Join(destDir, workName, workName+".mp4")
	contents, err := os.ReadFile(filepath.Join(outputDir, "media", workName, workName+".strm"))
	ref, ok := strm.ParsePlayReference(string(contents))
	if err != nil || !ok || ref.AccountID != accountID || ref.FileID != organizedPath {
		t.Fatalf("真实本地目录应生成正确的 STRM 引用，错误=%v", err)
	}
}
