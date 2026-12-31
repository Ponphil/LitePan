package strmscrape

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	"litepan/internal/mediaorganize/tmdb"
)

// 构造一个「根已齐」的电影作品目录：<strm>.nfo + poster.jpg。
func newCompleteMovieWork(t *testing.T) workGroup {
	t.Helper()
	dir := t.TempDir()
	write := func(name string) {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("x"), 0o644); err != nil {
			t.Fatalf("写文件失败: %v", err)
		}
	}
	write("阿凡达 (2009).strm")
	if err := os.WriteFile(filepath.Join(dir, "阿凡达 (2009).nfo"),
		[]byte("<movie><title>阿凡达</title></movie>\n"), 0o644); err != nil {
		t.Fatalf("写 NFO 失败: %v", err)
	}
	write("poster.jpg")
	strmPath := filepath.Join(dir, "阿凡达 (2009).strm")
	return workGroup{
		relKey:  "电影/阿凡达 (2009)",
		absDir:  dir,
		entries: []strmEntry{{absPath: strmPath}},
	}
}

func TestReadWorkNFOMetaRejectsWrongRoot(t *testing.T) {
	g := newCompleteMovieWork(t)
	path := filepath.Join(g.absDir, "阿凡达 (2009).nfo")
	if err := os.WriteFile(path, []byte("<tvshow><title>错误类型</title><tmdbid>1</tmdbid></tvshow>\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, ok := readWorkNFOMeta(g, MediaTypeMovie); ok {
		t.Fatal("电影刮削不应读取 tvshow 根节点的 NFO")
	}
}

func allOptionalEnabled() Settings {
	return Settings{Fanart: true, ClearLogo: true, Actors: true, EpisodeInfo: true}
}

// writeDoneState 模拟「已刮削完结、TMDB 确认缺少全部可选资源」的落盘状态。
func writeDoneState(t *testing.T, g workGroup) {
	t.Helper()
	err := writePendingState(g, scrapeState{
		Status:     PendingDone,
		NoBackdrop: true,
		NoLogo:     true,
		NoActors:   true,
	})
	if err != nil {
		t.Fatalf("写状态失败: %v", err)
	}
}

func TestWorkNeedsScrapeRespectsMissingOptionalAssets(t *testing.T) {
	t.Run("TMDB 已确认没有则可选资源不再重刮", func(t *testing.T) {
		g := newCompleteMovieWork(t)
		if !workNeedsScrapeFromInspection(g, allOptionalEnabled(), inspectWork(g)) {
			t.Fatalf("未记录结论时应因缺背景图/Logo/演员而需要刮削")
		}
		writeDoneState(t, g)
		if workNeedsScrapeFromInspection(g, allOptionalEnabled(), inspectWork(g)) {
			t.Fatalf("已确认 TMDB 缺失时不应再刮削")
		}
	})

	t.Run("开关关闭时不因该资源重刮", func(t *testing.T) {
		g := newCompleteMovieWork(t)
		cfg := Settings{Fanart: false, ClearLogo: false, Actors: false}
		if workNeedsScrapeFromInspection(g, cfg, inspectWork(g)) {
			t.Fatalf("三个可选开关都关闭时，根齐全即应跳过")
		}
	})

	t.Run("本地已有资源则忽略结论", func(t *testing.T) {
		g := newCompleteMovieWork(t)
		if err := os.WriteFile(filepath.Join(g.absDir, "fanart.jpg"), []byte("x"), 0o644); err != nil {
			t.Fatalf("写背景图失败: %v", err)
		}
		if err := os.WriteFile(filepath.Join(g.absDir, "clearlogo.png"), []byte("x"), 0o644); err != nil {
			t.Fatalf("写 Logo 失败: %v", err)
		}
		if err := os.WriteFile(filepath.Join(g.absDir, "阿凡达 (2009).nfo"), []byte("<movie><actor><name>A</name></actor></movie>"), 0o644); err != nil {
			t.Fatalf("写 NFO 失败: %v", err)
		}
		writeDoneState(t, g)
		if workNeedsScrapeFromInspection(g, allOptionalEnabled(), inspectWork(g)) {
			t.Fatalf("资源齐全后不应再刮削")
		}
	})

	t.Run("只记一项时其余项仍会触发", func(t *testing.T) {
		g := newCompleteMovieWork(t)
		if err := writePendingState(g, scrapeState{Status: PendingDone, NoLogo: true}); err != nil {
			t.Fatalf("写状态失败: %v", err)
		}
		if !workNeedsScrapeFromInspection(g, allOptionalEnabled(), inspectWork(g)) {
			t.Fatalf("未记录结论的背景图缺失仍应触发刮削")
		}
		if err := writePendingState(g, scrapeState{Status: PendingDone, NoLogo: true, NoBackdrop: true}); err != nil {
			t.Fatalf("写状态失败: %v", err)
		}
		if !workNeedsScrapeFromInspection(g, allOptionalEnabled(), inspectWork(g)) {
			t.Fatalf("未记录结论的演员缺失仍应触发刮削")
		}
	})

	t.Run("done 不视为待刮削", func(t *testing.T) {
		g := newCompleteMovieWork(t)
		writeDoneState(t, g)
		item := buildItem(1, g.absDir, g)
		if item.HasPending {
			t.Fatalf("done 状态不应上报 HasPending")
		}
		if item.Status != ItemStatusOK {
			t.Fatalf("根已齐且 done 时应为 OK，实际 %q", item.Status)
		}
	})

	t.Run("真实 pending 仍然要刮", func(t *testing.T) {
		g := newCompleteMovieWork(t)
		if err := writePendingState(g, scrapeState{Status: PendingDoubt}); err != nil {
			t.Fatalf("写状态失败: %v", err)
		}
		if !workNeedsScrapeFromInspection(g, Settings{}, inspectWork(g)) {
			t.Fatalf("存疑状态应继续刮削")
		}
	})

	t.Run("手动完成标记仍优先", func(t *testing.T) {
		g := newCompleteMovieWork(t)
		if err := writeManualComplete(g, MediaTypeMovie); err != nil {
			t.Fatalf("写手动完成标记失败: %v", err)
		}
		if workNeedsScrapeFromInspection(g, allOptionalEnabled(), inspectWork(g)) {
			t.Fatalf("手动标记无需匹配时不应刮削")
		}
	})
}

func TestSyncOptionalAssetState(t *testing.T) {
	t.Run("TMDB 无资源时写入 done 结论", func(t *testing.T) {
		g := newCompleteMovieWork(t)
		syncOptionalAssetState(g, allOptionalEnabled(), tmdbInfo{TMDBID: "76600"}, false)
		st, ok := readPendingState(g)
		if !ok || st.Status != PendingDone {
			t.Fatalf("应写入 done 状态，实际 %+v ok=%v", st, ok)
		}
		if !st.NoBackdrop || !st.NoLogo || !st.NoActors {
			t.Fatalf("应记录三项缺失，实际 %+v", st)
		}
	})

	t.Run("TMDB 有资源时删除文件", func(t *testing.T) {
		g := newCompleteMovieWork(t)
		writeDoneState(t, g)
		info := tmdbInfo{TMDBID: "76600", BackdropPath: "/b.jpg", LogoPath: "/l.png"}
		info.Actors = []tmdbActor{{Name: "Sam Worthington"}}
		syncOptionalAssetState(g, allOptionalEnabled(), info, false)
		if _, ok := readPendingState(g); ok {
			t.Fatalf("无缺失结论时不应保留标记文件")
		}
	})

	t.Run("开关关闭时不写入该资源结论", func(t *testing.T) {
		g := newCompleteMovieWork(t)
		syncOptionalAssetState(g, Settings{Actors: true}, tmdbInfo{TMDBID: "76600"}, false)
		st, ok := readPendingState(g)
		if !ok {
			t.Fatalf("应写入标记")
		}
		if st.NoBackdrop || st.NoLogo {
			t.Fatalf("未检查的资源不应被记录，实际 %+v", st)
		}
		if !st.NoActors {
			t.Fatalf("开启的演员项缺失应被记录，实际 %+v", st)
		}
	})

	t.Run("追更中的 pending 不被改写", func(t *testing.T) {
		g := newCompleteMovieWork(t)
		if err := writePendingState(g, scrapeState{Status: PendingUpdating, EpLocal: 3, EpTMDB: 10}); err != nil {
			t.Fatalf("写状态失败: %v", err)
		}
		syncOptionalAssetState(g, allOptionalEnabled(), tmdbInfo{TMDBID: "76600"}, false)
		st, _ := readPendingState(g)
		if st.Status != PendingUpdating || st.EpTMDB != 10 {
			t.Fatalf("追更状态不应被覆盖，实际 %+v", st)
		}
		if st.NoBackdrop {
			t.Fatalf("追更未完结时不应写入可选资源结论，实际 %+v", st)
		}
	})
}

func TestMarkNormalStopsAutoScrape(t *testing.T) {
	root := t.TempDir()
	show := filepath.Join(root, "开局女帝盯上了我的彩礼 (2024)")
	s1 := filepath.Join(show, "Season 01")
	mustMkdir(t, s1)
	mustWrite(t, filepath.Join(s1, "开局女帝.S01E01.strm"), "x")
	mustWrite(t, filepath.Join(show, "tvshow.nfo"), "<tvshow><title>开局女帝</title></tvshow>\n")
	mustWrite(t, filepath.Join(show, "poster.jpg"), "img")
	works, err := scanWorks(root)
	if err != nil {
		t.Fatal(err)
	}
	cfg := allOptionalEnabled()
	// 未设为完结：根齐但缺背景图/Logo/演员 → 仍需刮削。
	if !workNeedsScrapeFromInspection(works[0], cfg, inspectWork(works[0])) {
		t.Fatalf("根齐但可选资源缺失时应刮削")
	}
	if err := markWorkNormal(works[0], MediaTypeTV); err != nil {
		t.Fatalf("设为完结失败: %v", err)
	}
	if workNeedsScrapeFromInspection(works[0], cfg, inspectWork(works[0])) {
		t.Fatal("设为完结后不应再自动刮削（即使缺背景图/Logo/演员）")
	}
	item := buildItem(1, root, works[0])
	if item.Status != ItemStatusOK || item.TVState != TVStateEnded || item.HasPending {
		t.Fatalf("status=%s tv_state=%s has_pending=%v", item.Status, item.TVState, item.HasPending)
	}

	t.Run("手动重刮后按最新 TMDB 结果覆写终态", func(t *testing.T) {
		// TMDB 仍没有可选资源 → 记为 done 结论，之后不再重复刮削。
		syncOptionalAssetState(works[0], cfg, tmdbInfo{TMDBID: "1"}, false)
		if st, ok := readPendingState(works[0]); !ok || st.Status != PendingDone || !st.NoLogo {
			t.Fatalf("应写入 done + 缺失结论，实际 %+v ok=%v", st, ok)
		}
		if workNeedsScrapeFromInspection(works[0], cfg, inspectWork(works[0])) {
			t.Fatal("已记结论后不应再刮削")
		}
	})
}

func TestClearScrapedMetadataClearsState(t *testing.T) {
	g := newCompleteMovieWork(t)
	writeDoneState(t, g)
	if err := (&Service{}).clearScrapedMetadata(t.Context(), g); err != nil {
		t.Fatalf("清理元数据失败: %v", err)
	}
	if _, ok := readPendingState(g); ok {
		t.Fatal("清理元数据后不应保留终态或结论")
	}
}

// 压制组随片发布的 MediaInfo 文本，会被元数据同步复制成 .nfo，但不是标准 NFO。
const sceneMediaInfoNFO = `THEATRE DATE....: 2023
iMDB URL........: http://www.imdb.com/title/tt22488024/
GENRE...........: Action, Adventure
ViDEO BiTRATE...: x265 L5 Main 10 @ 27.5 Mbps
FilE SiZE.......: 34.33 G
`

func TestNFOLooksStandard(t *testing.T) {
	dir := t.TempDir()
	write := func(name, body string) string {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			t.Fatalf("写文件失败: %v", err)
		}
		return path
	}

	if readStandardNFO(filepath.Join(dir, "不存在.nfo"), false) != nil {
		t.Fatal("文件不存在不应算标准 NFO")
	}
	if readStandardNFO(write("scene.nfo", sceneMediaInfoNFO), false) != nil {
		t.Fatal("MediaInfo 文本不应算标准 NFO")
	}
	if readStandardNFO(write("movie.nfo", "<?xml version=\"1.0\"?>\n<movie><title>A</title></movie>\n"), false) == nil {
		t.Fatal("带 XML 声明的 movie 根应算标准 NFO")
	}
	if readStandardNFO(write("upper.nfo", "<MOVIE><TITLE>A</TITLE></MOVIE>"), false) == nil {
		t.Fatal("大写根节点应算标准 NFO")
	}
	if readStandardNFO(write("tv.nfo", "<tvshow><title>S</title></tvshow>"), false) == nil {
		t.Fatal("tvshow 根应算标准 NFO")
	}
	if readStandardNFO(write("ep.nfo", "<episodedetails><title>E1</title></episodedetails>"), false) != nil {
		t.Fatal("分集 NFO 不是作品级 NFO")
	}
}

func TestNFOOverwriteNonStandard(t *testing.T) {
	year := 2023
	dir := t.TempDir()
	nfo := filepath.Join(dir, "天龙八部之乔峰传 (2023).nfo")
	if err := os.WriteFile(nfo, []byte(sceneMediaInfoNFO), 0o644); err != nil {
		t.Fatalf("写文件失败: %v", err)
	}
	// 非标准 NFO 直接重写（覆盖），不保留备份。
	if readStandardNFO(nfo, false) != nil {
		t.Fatal("非标准 NFO 应重写")
	}
	info, err := decodeTMDBInfo([]byte(`{"id":22488024,"title":"天龙八部之乔峰传","overview":"剧情","vote_average":8.2,"genres":[{"name":"动作"}]}`), MediaTypeMovie)
	if err != nil {
		t.Fatal(err)
	}
	info.Year = &year
	if err := scrapeWrites(nil).writeWorkNFO(nfo, MediaTypeMovie, info, nil); err != nil {
		t.Fatalf("写 NFO 失败: %v", err)
	}
	var written workNFO
	if !readDetailNFO(os.DirFS(dir), filepath.Base(nfo), &written) || workDetailRating(written) != 8.2 || len(written.Genres) != 1 || written.Genres[0] != "动作" {
		t.Fatalf("重写后缺少评分或类型: %+v", written)
	}
	if fileExists(nfo + ".scene.bak") {
		t.Fatal("不应保留备份文件")
	}
	if readStandardNFO(nfo, false) == nil {
		t.Fatal("重写后应为标准 NFO，非覆盖模式不应再次重写")
	}
	if readStandardNFO(nfo, true) != nil {
		t.Fatal("覆盖模式应重写")
	}
}

func TestSceneNFOIsNotTreatedAsMetadata(t *testing.T) {
	g := newCompleteMovieWork(t)
	// 用压制组信息文件替换标准 NFO，模拟「元数据同步」把网盘上的 .nfo 覆盖成了非标准文件。
	nfo := filepath.Join(g.absDir, "阿凡达 (2009).nfo")
	if err := os.WriteFile(nfo, []byte(sceneMediaInfoNFO), 0o644); err != nil {
		t.Fatalf("写文件失败: %v", err)
	}
	if workHasNFO(g, MediaTypeMovie) {
		t.Fatal("非标准 .nfo 不应被当作已有元数据")
	}
	if workHasActors(g, MediaTypeMovie) {
		t.Fatal("非标准 .nfo 不应参与演员判定")
	}
	if !workNeedsScrapeFromInspection(g, Settings{}, inspectWork(g)) {
		t.Fatal("缺标准 NFO 时应重新刮削（会直接覆盖非标准文件）")
	}
	if !workHasPoster(g, MediaTypeMovie) {
		t.Fatal("海报不受影响")
	}
}

type stubImageDownloader struct {
	data  []byte
	err   error
	calls *int
}

func (d stubImageDownloader) DownloadImage(context.Context, string, string) ([]byte, error) {
	if d.calls != nil {
		(*d.calls)++
	}
	return d.data, d.err
}

func TestMissingTMDBArtworkSkipsDownloadAndWarning(t *testing.T) {
	for _, field := range []string{"", `,"still_path":null,"poster_path":null`, `,"still_path":"","poster_path":""`, `,"still_path":"  ","poster_path":"  "`} {
		t.Run(field, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				_, _ = fmt.Fprintf(w, `{"name":"Season 1"%s,"episodes":[{"episode_number":3%s}]}`, field, field)
			}))
			defer server.Close()
			client := tmdb.NewClient(tmdb.Options{APIKey: "test", APIBaseHost: server.URL})
			detail, err := fetchSeasonDetail(context.Background(), client, "335826", 1)
			if err != nil {
				t.Fatal(err)
			}
			if detail.PosterPath != "" || len(detail.Episodes) != 1 || detail.Episodes[0].StillPath != "" {
				t.Fatalf("未提供图片时应解析为空路径：%+v", detail)
			}
			var logs bytes.Buffer
			svc := scrapeOutput{Service: &Service{log: slog.New(slog.NewTextHandler(&logs, nil))}, writes: scrapeWrites{}}
			calls := 0
			out := filepath.Join(t.TempDir(), "episode-thumb.jpg")
			err = svc.writeOptionalArtwork(context.Background(), stubImageDownloader{calls: &calls, err: errors.New("不应调用下载")}, detail.Episodes[0].StillPath, "w500", out, "S01E03 缩略图")
			if err != nil || len(svc.writes) != 0 || calls != 0 || logs.Len() != 0 {
				t.Fatalf("缺图应静默跳过：writes=%v err=%v calls=%d logs=%s", svc.writes, err, calls, logs.String())
			}
			if _, err := os.Stat(out); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("缺图不应写入文件：%v", err)
			}
		})
	}
}

func TestWriteOptionalArtworkSkipsDownloadFailure(t *testing.T) {
	var logs bytes.Buffer
	svc := scrapeOutput{Service: &Service{log: slog.New(slog.NewTextHandler(&logs, nil))}, writes: scrapeWrites{}}
	out := filepath.Join(t.TempDir(), "episode-thumb.jpg")

	err := svc.writeOptionalArtwork(context.Background(), stubImageDownloader{err: fmt.Errorf("图片 404")}, "/missing.jpg", "w500", out, "S01E275 缩略图")
	if err != nil {
		t.Fatalf("可选图片下载失败不应中断刮削，err=%v", err)
	}
	if len(svc.writes) != 0 {
		t.Fatal("下载失败不应登记刮削产物")
	}
	if _, err := os.Stat(out); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("下载失败后不应生成图片，err=%v", err)
	}
	if text := logs.String(); !strings.Contains(text, "可选图片下载失败") || !strings.Contains(text, "S01E275 缩略图") || !strings.Contains(text, "图片 404") {
		t.Fatalf("未记录可选图片警告：%s", text)
	}
}

func TestWriteOptionalArtworkPreservesWriteFailure(t *testing.T) {
	root := t.TempDir()
	notDir := filepath.Join(root, "not-a-directory")
	if err := os.WriteFile(notDir, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	svc := scrapeOutput{}
	err := svc.writeOptionalArtwork(context.Background(), stubImageDownloader{data: []byte("image")}, "/ok.jpg", "w500", filepath.Join(notDir, "thumb.jpg"), "S01E275 缩略图")
	if err == nil || !strings.Contains(err.Error(), "写入S01E275 缩略图") {
		t.Fatalf("本地写入失败必须保留，err=%v", err)
	}
}

func TestWriteOptionalArtworkPreservesCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	svc := scrapeOutput{}
	err := svc.writeOptionalArtwork(ctx, stubImageDownloader{err: fmt.Errorf("请求失败")}, "/cancel.jpg", "w500", filepath.Join(t.TempDir(), "thumb.jpg"), "S01E275 缩略图")
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("任务取消不能被降级为警告，err=%v", err)
	}
}

func TestReadWorkDetailUsesLocalSeasonAndArtwork(t *testing.T) {
	dir := t.TempDir()
	work := "电视剧/示例剧集 (2025)"
	files := map[string]string{
		"tvshow.nfo": `<tvshow><plot>本地简介</plot>
<ratings><rating name="imdb" max="10"><value>8.2</value></rating><rating name="tmdb" max="100" default="true"><value>90</value></rating></ratings>
<genre> 剧情 </genre><tag>经典</tag>
<actor><name>演员甲</name><role>角色甲</role><thumb>.actors/actor.jpg</thumb></actor>
<actor><name>演员乙</name><thumb>https://image.tmdb.org/t/p/h632/actor.jpg</thumb></actor>
<actor><name>演员丙</name><thumb>https://untrusted.example/actor.jpg</thumb></actor></tvshow>`,
		"fanart.png":                      "backdrop",
		"clearlogo.png":                   "logo",
		".actors/actor.jpg":               "portrait",
		"Season 01/示例剧集.S01E01.strm":      "first",
		"Season 02/示例剧集.S02E01.strm":      "/api/strm/play/1/episode/t/token/n/示例剧集.S02E01.strm",
		"Season 02/示例剧集.S02E01.nfo":       "<episodedetails><title>第二季第一集</title></episodedetails>",
		"Season 02/示例剧集.S02E01-thumb.jpg": "thumbnail",
		"独立作品 (2024)/独立作品.S06E01.strm":    "unrelated",
	}
	for name, content := range files {
		fullPath := filepath.Join(dir, work, name)
		if err := os.MkdirAll(filepath.Dir(fullPath), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(fullPath, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	item := Item{ID: pathToItemID(work), RelDir: work, MediaType: MediaTypeTV, HasNFO: true}
	season := 2
	got, err := readWorkDetail(t.Context(), root, Scope{StrmTaskID: 1}, item, &season, "")
	if err != nil {
		t.Fatal(err)
	}
	if got.Plot != "本地简介" || got.BackdropURL == "" || got.LogoURL == "" {
		t.Fatalf("作品简介或图片缺失: %+v", got)
	}
	if got.Rating != 9 || len(got.Genres) != 1 || got.Genres[0] != "剧情" || len(got.Tags) != 1 || got.Tags[0] != "经典" {
		t.Fatalf("评分或作品标签不正确: %+v", got)
	}
	if len(got.Actors) != 3 || got.Actors[0].ThumbURL == "" || got.Actors[1].ThumbURL == "" || got.Actors[2].ThumbURL != "" {
		t.Fatalf("演员资料或图片来源不正确: %+v", got.Actors)
	}
	if len(got.Seasons) != 2 || got.Season == nil || *got.Season != 2 || len(got.Episodes) != 1 {
		t.Fatalf("季度或分集不正确: %+v", got)
	}
	episode := got.Episodes[0]
	if episode.Title != "第二季第一集" || !episode.Scraped || episode.ThumbURL == "" {
		t.Fatalf("分集元数据不正确: %+v", episode)
	}
	if episode.PlayURL != "/api/strm/play/1/episode/t/token/n/示例剧集.S02E01.strm" {
		t.Fatalf("分集播放地址不正确: %+v", episode)
	}
}

func TestPatchWorkNFOPreservesExistingMetadata(t *testing.T) {
	path := filepath.Join(t.TempDir(), "movie.nfo")
	original := "<movie><title>八仙！</title><plot>原简介</plot></movie>\n"
	if err := os.WriteFile(path, []byte(original), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := scrapeWrites(nil).patchWorkNFO(path, readStandardNFO(path, false), []nfoActor{{Name: "甲 & 乙"}}, tmdbRatings(8.2)); err != nil {
		t.Fatal(err)
	}
	var nfo workNFO
	if !readDetailNFO(os.DirFS(filepath.Dir(path)), filepath.Base(path), &nfo) {
		t.Fatal("补写后的 NFO 无法解析")
	}
	if len(nfo.Actors) != 1 || nfo.Actors[0].Name != "甲 & 乙" || workDetailRating(nfo) != 8.2 || nfo.Title != "八仙！" || nfo.Plot != "原简介" {
		t.Fatalf("补写评分破坏了原 NFO：%+v", nfo)
	}
}

func TestReadStrmPlayURL(t *testing.T) {
	fsys := fstest.MapFS{
		"relative.strm":  {Data: []byte("\n  /api/strm/play/1/abc/t/token/n/movie.mkv  \n")},
		"absolute.strm":  {Data: []byte("https://litepan.test/api/strm/play/1/abc/t/token/n/movie.mkv")},
		"bom.strm":       {Data: []byte("\ufeff/api/strm/play/1/abc/t/token/n/other.mkv")},
		" relative.strm": {Data: []byte("/spaced")},
		"plain.strm":     {Data: []byte("movies/other.mkv")},
		"unsafe.strm":    {Data: []byte("../../etc/passwd")},
		"no-host.strm":   {Data: []byte("https://")},
		"net-path.strm":  {Data: []byte("//example.test/movie.mkv")},
	}
	cases := []struct {
		name string
		want string
	}{
		{"relative.strm", "/api/strm/play/1/abc/t/token/n/movie.mkv"},
		{"absolute.strm", "https://litepan.test/api/strm/play/1/abc/t/token/n/movie.mkv"},
		{"bom.strm", "/api/strm/play/1/abc/t/token/n/other.mkv"},
		{" relative.strm", "/spaced"},
		{"plain.strm", ""},
		{"unsafe.strm", ""},
		{"no-host.strm", ""},
		{"net-path.strm", "//example.test/movie.mkv"},
	}
	for _, tc := range cases {
		if got := readStrmPlayURL(fsys, tc.name); got != tc.want {
			t.Errorf("readStrmPlayURL(%s) = %q, want %q", tc.name, got, tc.want)
		}
	}
}

func TestWorkDetailReturnsPlayableMovieVersions(t *testing.T) {
	dir := t.TempDir()
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	const title = "电影 (2025)"
	if err := root.Mkdir(title, 0o755); err != nil {
		t.Fatal(err)
	}
	item := Item{ID: pathToItemID(title), RelDir: title, MediaType: MediaTypeMovie}
	for i, file := range []struct{ name, link string }{
		{"A 无效", "https://"},
		{"B 1080p", "/api/strm/play/1/first/t/token/n/movie.mkv"},
		{"C 2160p", "https://litepan.test/api/strm/play/1/second/t/token/n/movie.mkv"},
	} {
		if err := root.WriteFile(filepath.Join(title, file.name+".strm"), []byte(file.link), 0o644); err != nil {
			t.Fatal(err)
		}
		got, err := readWorkDetail(t.Context(), root, Scope{StrmTaskID: 1}, item, nil, "")
		if err != nil {
			t.Fatal(err)
		}
		if len(got.PlayFiles) != i || i > 0 && (got.PlayURL != got.PlayFiles[0].PlayURL || got.PlayFiles[i-1] != (WorkPlayFile{Name: file.name, PlayURL: file.link})) {
			t.Fatalf("有效播放版本不符: %+v", got)
		}
	}
}
