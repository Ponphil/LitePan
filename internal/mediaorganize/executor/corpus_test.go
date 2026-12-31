package executor_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"testing/synctest"

	"litepan/internal/classifyorganize"
	"litepan/internal/domain"
	"litepan/internal/mediaorganize"
	"litepan/internal/mediaorganize/executor"
	"litepan/internal/mediaorganize/moplan"
	"litepan/internal/mediaorganize/planner"
	"litepan/internal/settings"
)

type organizeCase struct {
	plannerMockTMDB
	Source  string
	TMDB    map[string]map[string][]json.RawMessage
	Removed []string
	Groups  []struct {
		From, Rename, Move, Skip string
		Files                    []struct{ Name, Want string }
	}
}

// 只固定搜索候选和季信息，匹配、消歧和分组仍由整理器完成。
func (c *organizeCase) Search(_ context.Context, title string, _ *int, kind string) ([]json.RawMessage, error) {
	return c.TMDB[kind][title], nil
}

func (c *organizeCase) FetchTVSeasons(_ context.Context, id string) ([]json.RawMessage, error) {
	return c.TMDB["seasons"][id], nil
}

type corpusSettings struct{ domain.ConfigRepository }

func (corpusSettings) All(context.Context) (map[string]string, error) {
	return map[string]string{settings.KeyMOClassificationEnabled: "true"}, nil
}

func TestOrganizeCorpus(t *testing.T) {
	fixtures, err := filepath.Glob("testdata/organize/*.json")
	if err != nil || len(fixtures) == 0 {
		t.Fatalf("未找到整理语料，读取错误 %v", err)
	}
	for _, file := range fixtures {
		t.Run(strings.TrimSuffix(filepath.Base(file), ".json"), func(t *testing.T) {
			data, err := os.ReadFile(file)
			if err != nil {
				t.Fatal(err)
			}
			var c organizeCase
			if err := json.Unmarshal(data, &c); err != nil {
				t.Fatal(err)
			}
			for _, entry := range []string{"后台", "右键"} {
				for _, source := range []string{path.Dir(c.Source), c.Source} {
					for _, mode := range []string{"原地", "原地带标记", "移动"} {
						t.Run(entry+"/"+path.Base(source)+"/"+mode, func(t *testing.T) {
							synctest.Test(t, func(t *testing.T) {
								c.run(t, entry, source, mode)
							})
						})
					}
				}
			}
		})
	}
}

func (fs *simulatedFS) corpusDir(t *testing.T, dir string) string {
	if !path.IsAbs(dir) {
		t.Fatalf("语料需要绝对目录，收到 %q", dir)
	}
	if dir == "/" {
		return "0"
	}
	// 含斜杠的 ID 会被执行器当作随移动变化的路径 ID。
	id := url.PathEscape(dir)
	if _, ok := fs.dirs[id]; !ok {
		parent := fs.corpusDir(t, path.Dir(dir))
		fs.dirs[parent] = append(fs.dirs[parent], domain.FileItem{ID: id, Name: path.Base(dir), IsDir: true})
		fs.dirs[id] = nil
	}
	return id
}

var corpusMarker = regexp.MustCompile(` \{tmdb-\d+\}`)

func (c *organizeCase) run(t *testing.T, entry, source, mode string) {
	fs := &simulatedFS{dirs: map[string][]domain.FileItem{}}
	want, skipped := map[string]string{}, map[string]string{}
	for i, group := range c.Groups {
		parent := fs.corpusDir(t, group.From)
		dest := group.Rename
		if mode == "移动" {
			dest = group.Move
		}
		for _, file := range group.Files {
			id := fmt.Sprintf("%d:%s", i, file.Name)
			fs.dirs[parent] = append(fs.dirs[parent], domain.FileItem{ID: id, Name: file.Name})
			name := file.Want
			if group.Skip != "" {
				name = file.Name
				skipped[id] = group.Skip
			} else if mode != "原地带标记" {
				name = corpusMarker.ReplaceAllString(name, "")
			}
			want[id] = path.Join(dest, name)
		}
	}
	if len(want) == 0 {
		t.Fatal("语料没有输入文件")
	}

	opt := fs.corpusTask(t, entry, source, mode)
	s, err := settings.New(t.Context(), corpusSettings{})
	if err != nil {
		t.Fatal(err)
	}
	p := planner.New(t.Context(), fs, 1, opt, planner.Settings{"mo_tmdb_api_key": "offline"}, "corpus", c, nil, nil, nil)
	p.SetClassificationEnhancer(classifyorganize.New(s))
	plan, err := p.Build()
	if err != nil {
		t.Fatal(err)
	}
	for _, item := range plan.Skipped {
		if item["skip_kind"] == moplan.SkipAbnormal {
			id := fmt.Sprint(item["file_id"])
			if skipped[id] == "" || !strings.Contains(fmt.Sprint(item["reason"]), skipped[id]) {
				t.Errorf("%s 意外跳过，原因 %v", id, item["reason"])
			}
			delete(skipped, id)
		}
	}
	if len(skipped) > 0 {
		t.Errorf("缺少预期跳过记录 %v", skipped)
	}
	if _, err := executor.New(t.Context(), fs, plan, 1, false, nil, nil).Apply(); err != nil {
		t.Fatal(err)
	}
	for _, a := range plan.Actions {
		if a.Status != "done" && (a.Status != "skipped" || a.SkipKind == moplan.SkipAbnormal) {
			t.Errorf("%s %s 执行状态 %s，错误 %s", a.Kind, a.SourceName, a.Status, a.Error)
		}
	}
	for _, dir := range c.Removed {
		if _, exists := fs.dirs[url.PathEscape(dir)]; exists {
			t.Errorf("未清理空目录 %s", dir)
		}
	}
	fs.checkCorpusFiles(t, want)
}

func (fs *simulatedFS) corpusTask(t *testing.T, entry, source, mode string) planner.TaskConfig {
	action, marker := "rename", "off"
	if mode == "移动" {
		action = "move"
	} else if mode == "原地带标记" {
		marker = "tmdb"
	}
	cfg := mediaorganize.NormalizeTaskConfig(map[string]any{
		"task_name": "语料", "account_id": "1", "action_type": action, "rename_marker": marker,
		"target_directory": source, "target_directory_id": fs.corpusDir(t, source),
		"target_root": "/目标库", "target_root_id": fs.corpusDir(t, "/目标库"),
	})
	if entry == "右键" {
		parent := fs.corpusDir(t, path.Dir(source))
		raw, err := json.Marshal(cfg)
		if err != nil {
			t.Fatal(err)
		}
		svc := mediaorganize.NewService(mediaorganize.ServiceOptions{})
		task, err := svc.CreateQuickTask(&domain.MediaOrganizeTask{TaskName: "语料", AccountID: 1, Config: raw}, &parent, false)
		if err != nil {
			t.Fatal(err)
		}
		cfg = nil
		if err := json.Unmarshal(task.Config, &cfg); err != nil {
			t.Fatal(err)
		}
	}
	return planner.TaskConfigFromMap(cfg)
}

func (fs *simulatedFS) checkCorpusFiles(t *testing.T, want map[string]string) {
	// 按源文件 ID 比对，避免跨季同名文件互换后目录树仍然看似正确。
	var walk func(string, string)
	walk = func(id, dir string) {
		for _, f := range fs.dirs[id] {
			got := path.Join(dir, f.Name)
			if f.IsDir {
				walk(f.ID, got)
				continue
			}
			if got != want[f.ID] {
				t.Errorf("%s\n得到 %s\n期望 %s", f.ID, got, want[f.ID])
			}
			delete(want, f.ID)
		}
	}
	walk("0", "/")
	for id := range want {
		t.Errorf("丢失文件 %s", id)
	}
}
