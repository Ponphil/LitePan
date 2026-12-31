package strmscrape

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"litepan/internal/domain"
	"litepan/internal/settings"
	"litepan/internal/strm"
)

func scopedScrapeService(t *testing.T, host string) (*Service, string) {
	t.Helper()
	base := t.TempDir()
	task := &domain.StrmTask{ID: 1, OutputFolder: "媒体库"}
	svc := New(Options{
		Strm:    strm.NewService(strm.ServiceOptions{Repo: &rematchTaskRepo{task: task}, StrmDir: base}),
		StrmDir: base,
		DataDir: t.TempDir(),
		Settings: newScrapeSettings(t, map[string]string{
			settings.KeyStrmScrapeScopes:    `{"1":["系列/Season 02"]}`,
			settings.KeyStrmScrapeWriteMode: WriteModeOverwrite,
			settings.KeyMOTmdbAPIKey:        "test-key",
			settings.KeyMOTmdbAPIHost:       host,
			settings.KeyMOTmdbImageHost:     host,
		}),
	})
	show := filepath.Join(strm.TaskOutputDir(base, task.OutputFolder), "系列")
	for _, sn := range []string{"01", "02"} {
		dir := filepath.Join(show, "Season "+sn)
		mustMkdir(t, dir)
		mustWrite(t, filepath.Join(dir, "S"+sn+"E01.strm"), "/episode")
	}
	return svc, show
}

func TestArtworkPreservesLeadingSpace(t *testing.T) {
	svc, show := scopedScrapeService(t, "")
	root := filepath.Dir(show)
	const name = " poster.jpg"
	mustWrite(t, filepath.Join(root, name), "a")
	mustWrite(t, filepath.Join(root, "poster.jpg"), "other")
	u, err := url.Parse(posterURLFromRel(1, name))
	if err != nil {
		t.Fatal(err)
	}
	f, err := svc.OpenArtwork(t.Context(), 1, u.Query().Get("rel"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || info.Size() != 1 {
		t.Fatalf("海报路径首空格丢失: %v, %v", info, err)
	}
}

func TestScrapeNoWorkSetsProgressFlag(t *testing.T) {
	svc, show := scopedScrapeService(t, "http://127.0.0.1:1")
	root := filepath.Dir(show)
	if err := os.RemoveAll(show); err != nil {
		t.Fatal(err)
	}
	err := svc.run(t.Context(), RunRequest{StrmTaskID: 1})
	if err == nil || !strings.Contains(err.Error(), "没有 .strm 文件") || !svc.GetProgress().NoWork {
		t.Fatalf("空输出范围应标记 NoWork: %v, %+v", err, svc.GetProgress())
	}
	if err := os.RemoveAll(root); err != nil {
		t.Fatal(err)
	}
	err = svc.run(t.Context(), RunRequest{StrmTaskID: 1})
	progress := svc.GetProgress()
	if err == nil || !strings.Contains(err.Error(), "输出目录不存在") || !progress.NoWork ||
		!strings.Contains(progress.Message, "输出目录不存在") {
		t.Fatalf("不存在的输出目录应标记 NoWork: %v, %+v", err, progress)
	}
}

func registerTestArtifacts(t *testing.T, svc *Service, taskID int64, key, dir string, paths ...string) {
	t.Helper()
	w := scrapeWrites{}
	for _, path := range paths {
		digest, err := fileDigest(path)
		if err != nil {
			t.Fatal(err)
		}
		w[path] = digest
	}
	if err := svc.artifacts(workGroup{taskID: taskID, relKey: key, absDir: dir}).update(t.Context(), w); err != nil {
		t.Fatal(err)
	}
}

func TestClearMatchKeepsUnrelatedMetadata(t *testing.T) {
	svc, show := scopedScrapeService(t, "")
	remove := []string{"A.nfo", "tvshow.nfo", "poster.jpg", "clearlogo.png", "season01-poster.jpg",
		"Season 01/season.nfo", "Season 01/poster.jpg", "Season 01/S01E01.nfo", "Season 01/S01E01-thumb.jpg"}
	keep := []string{"A.strm", "续集/B.strm", "续集/B.nfo", "续集/poster.jpg", "续集/fanart.jpg",
		"season02-poster.jpg", "Season 02/season.nfo", "Season 02/poster.jpg", "Season 02/S02E01.nfo", "Season 02/S02E01-thumb.jpg",
		"笔记.nfo", "自定义-poster.jpg", "Season 01/其他.nfo", "Season 03/season.nfo", "Season 03/poster.jpg"}
	for _, name := range append(remove, keep...) {
		path := filepath.Join(show, name)
		mustMkdir(t, filepath.Dir(path))
		mustWrite(t, path, "原文件")
	}
	for _, name := range append(remove, "Season 02/S02E01.nfo") {
		registerTestArtifacts(t, svc, 1, "系列", show, filepath.Join(show, name))
	}
	_, err := svc.MarkNormal(t.Context(), MarkNormalRequest{StrmTaskID: 1, ItemID: pathToItemID("系列"), ClearMatch: true})
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range remove {
		if _, err := os.Stat(filepath.Join(show, name)); !os.IsNotExist(err) {
			t.Errorf("未清除本作品的元数据 %s：%v", name, err)
		}
	}
	for _, name := range keep {
		if data, err := os.ReadFile(filepath.Join(show, name)); err != nil || string(data) != "原文件" {
			t.Errorf("误改了 %s：%q，%v", name, data, err)
		}
	}
}

func TestClearMatchKeepsFlatWorksWithSamePrefix(t *testing.T) {
	svc, show := scopedScrapeService(t, "")
	root := filepath.Dir(show)
	for _, name := range []string{"A.strm", "A.jpg", "A-poster.jpg", "A-续集.strm", "A-续集-poster.jpg"} {
		mustWrite(t, filepath.Join(root, name), "x")
	}
	registerTestArtifacts(t, svc, 1, "A.strm", root, filepath.Join(root, "A-poster.jpg"))
	_, err := svc.MarkNormal(t.Context(), MarkNormalRequest{StrmTaskID: 1, ItemID: pathToItemID("A.strm"), ClearMatch: true})
	if err != nil || fileExists(filepath.Join(root, "A-poster.jpg")) || !fileExists(filepath.Join(root, "A-续集-poster.jpg")) {
		t.Fatalf("扁平作品海报清理范围不正确：%v", err)
	}
	if data, err := os.ReadFile(filepath.Join(root, "A.jpg")); err != nil || string(data) != "x" {
		t.Fatalf("用户同名海报被改动：%q，%v", data, err)
	}
}

func TestClearMatchAfterScrapeAndRestart(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = fmt.Fprint(w, "TMDB 海报")
	}))
	defer server.Close()
	for _, userNFO := range []bool{false, true} {
		t.Run(fmt.Sprintf("已有用户NFO=%t", userNFO), func(t *testing.T) {
			svc, show := scopedScrapeService(t, server.URL)
			root := filepath.Dir(show)
			mustWrite(t, filepath.Join(root, "A.strm"), "/movie")
			nfo := filepath.Join(root, "A.nfo")
			if userNFO {
				mustWrite(t, nfo, "<movie><title>用户标题</title></movie>")
			}
			_, g, err := svc.resolveWork(t.Context(), 1, pathToItemID("A.strm"))
			if err != nil {
				t.Fatal(err)
			}
			info := tmdbInfo{TMDBID: "123", Title: "A", MediaType: MediaTypeMovie, PosterPath: "/poster.jpg"}
			cfg := svc.GetSettings()
			client := svc.newTMDBClient(cfg)
			for _, rating := range []float64{0, 8, 9} {
				info.Rating = rating
				if err := svc.writeMatched(t.Context(), client, g, info, false, cfg); err != nil {
					t.Fatal(err)
				}
			}
			var written workNFO
			if !readDetailNFO(os.DirFS(root), filepath.Base(nfo), &written) || workDetailRating(written) != 8 {
				t.Fatal("未覆盖已有 NFO 补评分的路径")
			}
			poster := filepath.Join(root, "A-poster.jpg")
			if !userNFO {
				mustWrite(t, poster, "自选海报")
			}
			restarted := New(Options{Strm: svc.strm, StrmDir: svc.strmDir, DataDir: svc.dataDir})
			if _, err := restarted.ListItems(t.Context(), 1, ItemListQuery{}); err != nil {
				t.Fatal(err)
			}
			if _, err := restarted.MarkNormal(t.Context(), MarkNormalRequest{StrmTaskID: 1, ItemID: pathToItemID("A.strm"), ClearMatch: true}); err != nil {
				t.Fatal(err)
			}
			if data, err := os.ReadFile(poster); !userNFO {
				if err != nil || string(data) != "自选海报" {
					t.Fatalf("替换后的海报被改动：%q，%v", data, err)
				}
			} else if !os.IsNotExist(err) {
				t.Fatalf("未清理刮削器生成的海报：%v", err)
			}
			if data, err := os.ReadFile(nfo); userNFO {
				if err != nil || !strings.Contains(string(data), "用户标题") {
					t.Fatalf("补评分后误删了用户 NFO：%q，%v", data, err)
				}
			} else if !os.IsNotExist(err) {
				t.Fatalf("重建索引后未清理刮削器生成的 NFO：%v", err)
			}
		})
	}
}

func TestClearMatchKeepsPosterSharedWithAnotherFlatWork(t *testing.T) {
	svc, show := scopedScrapeService(t, "")
	root := filepath.Dir(show)
	for _, name := range []string{"A.strm", "A-poster.strm", "A-poster.jpg", "A-poster.nfo"} {
		mustWrite(t, filepath.Join(root, name), "x")
	}
	registerTestArtifacts(t, svc, 1, "A-poster.strm", root, filepath.Join(root, "A-poster.nfo"), filepath.Join(root, "A-poster.jpg"))
	_, err := svc.MarkNormal(t.Context(), MarkNormalRequest{StrmTaskID: 1, ItemID: pathToItemID("A-poster.strm"), ClearMatch: true})
	if err != nil {
		t.Fatal(err)
	}
	if !fileExists(filepath.Join(root, "A-poster.jpg")) {
		t.Fatal("A-poster.jpg 同时是 A.strm 的标准海报，清除 A-poster.strm 时不能删除")
	}
	if fileExists(filepath.Join(root, "A-poster.nfo")) {
		t.Fatal("只属于 A-poster.strm 的 NFO 应被清除")
	}
}

func TestClearMatchKeepsSharedPosterOnCaseInsensitiveVolume(t *testing.T) {
	svc, show := scopedScrapeService(t, "")
	root := filepath.Dir(show)
	for _, name := range []string{"A.strm", "A-POSTER.strm", "A-poster.jpg", "A-POSTER.jpg"} {
		mustWrite(t, filepath.Join(root, name), "x")
	}
	if _, err := os.Stat(filepath.Join(root, "A-POSTER.JPG")); err != nil {
		t.Skip("当前文件系统区分大小写")
	}
	registerTestArtifacts(t, svc, 1, "A-POSTER.strm", root, filepath.Join(root, "A-POSTER.jpg"))
	_, err := svc.MarkNormal(t.Context(), MarkNormalRequest{StrmTaskID: 1, ItemID: pathToItemID("A-POSTER.strm"), ClearMatch: true})
	if err != nil {
		t.Fatal(err)
	}
	if !fileExists(filepath.Join(root, "A-poster.jpg")) {
		t.Fatal("大小写不敏感卷上的共享海报不能被删除")
	}
}

func TestScrapeExcludesSeasonBeforeGrouping(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/3/tv/123":
			_, _ = fmt.Fprint(w, `{"id":123,"name":"系列","number_of_episodes":5,"seasons":[
				{"season_number":1,"episode_count":2,"poster_path":"/one.jpg"},
				{"season_number":2,"episode_count":3,"poster_path":"/two.jpg"}]}`)
		case "/3/tv/123/season/1":
			_, _ = fmt.Fprint(w, `{"name":"新季","poster_path":"/one.jpg","episodes":[{"episode_number":1,"name":"新集"}]}`)
		case "/t/p/original/one.jpg":
			_, _ = fmt.Fprint(w, "新海报")
		default:
			t.Errorf("意外请求 %s", r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()
	svc, show := scopedScrapeService(t, server.URL)
	itemID := pathToItemID("系列")
	mustWrite(t, filepath.Join(show, "tvshow.nfo"), "<tvshow><title>系列</title><tmdbid>123</tmdbid></tvshow>")
	mustWrite(t, filepath.Join(show, strm.ScrapePendingMarkerName), `{"status":"updating","ep_local":2,"ep_tmdb":5}`)
	index, err := svc.ListItems(t.Context(), 1, ItemListQuery{})
	if err != nil || len(index.Items) != 1 || index.Items[0].FileCount != 1 || index.Items[0].EpLocal != 1 {
		t.Fatalf("索引集数未遵循排除范围：%+v，%v", index, err)
	}
	detail, err := svc.GetWorkDetail(t.Context(), 1, itemID, nil)
	if err != nil || detail.Item.ID != itemID || len(detail.Seasons) != 1 || detail.Seasons[0].Number != 1 {
		t.Fatalf("详情作品或分季不符合当前范围：%+v，%v", detail, err)
	}

	files := []string{"season%s-poster.jpg", "Season %s/season.nfo", "Season %s/poster.jpg", "Season %s/S%[1]sE01.nfo"}
	for _, single := range []bool{false, true} {
		for _, name := range files {
			mustWrite(t, filepath.Join(show, fmt.Sprintf(name, "01")), "旧")
			mustWrite(t, filepath.Join(show, fmt.Sprintf(name, "02")), "旧")
		}
		if single {
			_, started, err := svc.Rescrape(t.Context(), RescrapeRequest{StrmTaskID: 1, ItemID: itemID})
			if err != nil || !started {
				t.Fatalf("重新刮削未启动：%v", err)
			}
		} else if err := svc.run(t.Context(), RunRequest{StrmTaskID: 1}); err != nil {
			t.Fatal(err)
		}
		// 单项刮削会在后台执行，等写入结束后再读取最终进度。
		svc.operationMu.Lock()
		p := svc.GetProgress()
		svc.operationMu.Unlock()
		if p.Failed != 0 || p.UpdatedItem == nil || p.UpdatedItem.EpLocal != 1 || p.UpdatedItem.EpTMDB != 2 {
			t.Fatalf("刮削失败或集数不符：%+v，%+v", p, p.UpdatedItem)
		}
		for _, name := range files {
			if data, err := os.ReadFile(filepath.Join(show, fmt.Sprintf(name, "01"))); err != nil || !strings.Contains(string(data), "新") {
				t.Errorf("第一季未更新 %s：%q，%v", name, data, err)
			}
			if data, err := os.ReadFile(filepath.Join(show, fmt.Sprintf(name, "02"))); err != nil || string(data) != "旧" {
				t.Errorf("第二季被改写 %s：%q，%v", name, data, err)
			}
		}
	}
	if _, err := svc.UpdateScope(t.Context(), Scope{StrmTaskID: 1, ExcludedDirs: []string{"系列/Season 01", "系列/Season 02"}}); err != nil {
		t.Fatal(err)
	}
	_, _, err = svc.Rescrape(t.Context(), RescrapeRequest{StrmTaskID: 1, ItemID: itemID})
	if appErr, ok := domain.AsAppError(err); !ok || appErr.Code != domain.CodeNotFound {
		t.Fatalf("所有季均被排除后仍可按旧 ID 操作：%v", err)
	}
}

func TestRemoveOnlyOwnedTVNFO(t *testing.T) {
	svc, dir := scopedScrapeService(t, "")
	g := workGroup{taskID: 1, relKey: "系列", absDir: dir}
	path := filepath.Join(dir, "tvshow.nfo")
	poster := filepath.Join(dir, "poster.jpg")
	mustWrite(t, poster, "保留")
	for _, modified := range []bool{true, false} {
		mustWrite(t, path, "原始")
		registerTestArtifacts(t, svc, 1, "系列", dir, path, poster)
		if modified {
			mustWrite(t, path, "用户编辑")
		}
		if err := svc.removeOwnedArtifacts(t.Context(), g, []string{path}); err != nil {
			t.Fatal(err)
		}
		if fileExists(path) != modified || !fileExists(poster) {
			t.Fatal("旧剧集 NFO 清理范围错误")
		}
	}
}
