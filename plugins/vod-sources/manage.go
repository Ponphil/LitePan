package main

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"
)

const maxSearchResults = 200

func textInput(input map[string]any, key string) string {
	v, _ := input[key].(string)
	return strings.TrimSpace(v)
}

func boolInput(input map[string]any, key string) (bool, bool) {
	v, ok := input[key].(bool)
	return v, ok
}

func okState(state *State, summary string) toolResult {
	return toolResult{OK: true, Summary: summary, Data: stateData(state)}
}

func stateData(state *State) map[string]any {
	return map[string]any{"sources": state.Sources, "library": state.Library}
}

func failed(format string, args ...any) toolResult {
	return toolResult{OK: false, Summary: fmt.Sprintf(format, args...)}
}

func handleManage(input map[string]any) toolResult {
	op := textInput(input, "op")
	switch op {
	case "state", "search", "check-vod", "check-source":
	default:
		lock, err := lockState()
		if err != nil {
			return failed("锁定片库失败：%v", err)
		}
		defer lock.Close()
	}
	switch op {
	case "state":
		state, err := loadState()
		if err != nil {
			return failed("%v", err)
		}
		return okState(state, "")
	case "add-source":
		return manageAddSource(input)
	case "import-subscription":
		return manageImportSubscription(input)
	case "delete-source":
		return manageDeleteSource(input)
	case "set-source-enabled":
		return manageSetSourceEnabled(input)
	case "search":
		return manageSearch(input)
	case "check-vod":
		return manageCheckVod(input)
	case "check-source":
		return manageCheckSource(input)
	case "add-vod":
		return manageAddVod(input)
	case "remove-library":
		return manageRemoveLibrary(input)
	case "move-library":
		return manageMoveLibrary(input)
	case "add-manual":
		return manageAddManual(input)
	default:
		return failed("未知操作")
	}
}

func manageAddSource(input map[string]any) toolResult {
	name := textInput(input, "name")
	rawURL := textInput(input, "url")
	if name == "" {
		return failed("请填写源名称")
	}
	url, err := normalizeSourceURL(rawURL)
	if err != nil {
		return failed("%v", err)
	}
	state, err := loadState()
	if err != nil {
		return failed("%v", err)
	}
	for _, source := range state.Sources {
		if source.URL == url {
			return failed("这个源已存在")
		}
	}
	state.Sources = append(state.Sources, Source{ID: newID("s_"), Name: name, URL: url, Enabled: true, AddedAt: nowText()})
	if err := saveState(state); err != nil {
		return failed("%v", err)
	}
	return okState(state, "已添加源")
}

func manageImportSubscription(input map[string]any) toolResult {
	subURL := textInput(input, "url")
	if _, err := normalizeSourceURL(subURL); err != nil {
		return failed("订阅地址无效")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()
	payload, err := getCMS(ctx, subURL)
	if err != nil {
		return failed("读取订阅失败：%v", err)
	}
	rawSources, ok := payload["sources"].([]any)
	if !ok {
		return failed("订阅里没有 sources 数组")
	}
	state, err := loadState()
	if err != nil {
		return failed("%v", err)
	}
	known := make(map[string]bool, len(state.Sources))
	for _, source := range state.Sources {
		known[source.URL] = true
	}
	added, skipped := 0, 0
	for _, raw := range rawSources {
		item, _ := raw.(map[string]any)
		if item == nil {
			skipped++
			continue
		}
		name := textField(item, "name")
		api := textField(item, "url")
		if api == "" {
			api = textField(item, "api")
		}
		normalized, err := normalizeSourceURL(api)
		if err != nil || name == "" {
			skipped++
			continue
		}
		if known[normalized] {
			skipped++
			continue
		}
		known[normalized] = true
		state.Sources = append(state.Sources, Source{ID: newID("s_"), Name: name, URL: normalized, Enabled: true, AddedAt: nowText()})
		added++
	}
	if added == 0 {
		return okState(state, fmt.Sprintf("没有新增源，跳过 %d 个", skipped))
	}
	if err := saveState(state); err != nil {
		return failed("%v", err)
	}
	return okState(state, fmt.Sprintf("已导入 %d 个源，跳过 %d 个", added, skipped))
}

func manageDeleteSource(input map[string]any) toolResult {
	id := textInput(input, "id")
	state, err := loadState()
	if err != nil {
		return failed("%v", err)
	}
	found := false
	sources := make([]Source, 0, len(state.Sources))
	for _, source := range state.Sources {
		if source.ID == id {
			found = true
			continue
		}
		sources = append(sources, source)
	}
	if !found {
		return failed("源不存在")
	}
	library := make([]LibraryItem, 0, len(state.Library))
	for _, item := range state.Library {
		if item.Kind == "vod" && item.SourceID == id {
			continue
		}
		library = append(library, item)
	}
	removed := len(state.Library) - len(library)
	state.Sources, state.Library = sources, library
	if err := saveState(state); err != nil {
		return failed("%v", err)
	}
	return okState(state, fmt.Sprintf("已删除源及 %d 个片库作品", removed))
}

func manageSetSourceEnabled(input map[string]any) toolResult {
	id := textInput(input, "id")
	enabled, ok := boolInput(input, "enabled")
	if !ok {
		return failed("缺少启用状态")
	}
	state, err := loadState()
	if err != nil {
		return failed("%v", err)
	}
	source := findSource(state, id)
	if source == nil {
		return failed("源不存在")
	}
	source.Enabled = enabled
	if err := saveState(state); err != nil {
		return failed("%v", err)
	}
	return okState(state, "已更新")
}

func manageSearch(input map[string]any) toolResult {
	keyword := textInput(input, "keyword")
	if keyword == "" {
		return failed("请输入片名")
	}
	if len([]rune(keyword)) > 100 {
		return failed("片名过长")
	}
	state, err := loadState()
	if err != nil {
		return failed("%v", err)
	}
	enabled := make([]Source, 0, len(state.Sources))
	for _, source := range state.Sources {
		if source.Enabled {
			enabled = append(enabled, source)
		}
	}
	if len(enabled) == 0 {
		return toolResult{OK: true, Summary: "没有启用中的源", Data: map[string]any{
			"results": []cmsSearchHit{}, "failures": []cmsSearchFailure{}, "searched_sources": 0, "truncated": false,
		}}
	}
	type outcome struct {
		hits []cmsSearchHit
		err  error
	}
	outcomes := make([]outcome, len(enabled))
	sem := make(chan struct{}, 8)
	var wg sync.WaitGroup
	for i := range enabled {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			hits, err := searchSource(context.Background(), enabled[i], keyword)
			outcomes[i] = outcome{hits: hits, err: err}
		}(i)
	}
	wg.Wait()
	results := make([]cmsSearchHit, 0)
	failures := make([]cmsSearchFailure, 0)
	for i, result := range outcomes {
		if result.err != nil {
			failures = append(failures, cmsSearchFailure{SourceID: enabled[i].ID, SourceName: enabled[i].Name, Error: result.err.Error()})
			continue
		}
		results = append(results, result.hits...)
	}
	results = dedupeSearchHits(results)
	results = filterRelevantHits(results, keyword)
	sortSearchHits(results, keyword)
	truncated := len(results) > maxSearchResults
	if truncated {
		results = results[:maxSearchResults]
	}
	summary := fmt.Sprintf("搜索到 %d 条结果", len(results))
	if len(failures) > 0 {
		summary += fmt.Sprintf("，%d 个源失败", len(failures))
	}
	return toolResult{OK: true, Summary: summary, Data: map[string]any{
		"results": results, "failures": failures, "searched_sources": len(enabled), "truncated": truncated,
	}}
}

func manageAddVod(input map[string]any) toolResult {
	item, err := addVodToLibrary(
		textInput(input, "source_id"), textInput(input, "vod_id"),
		textInput(input, "title"), textInput(input, "year"), textInput(input, "type_name"),
		textInput(input, "dir"), detailFromInput(input),
	)
	if err != nil {
		return failed("%v", err)
	}
	state, err := loadState()
	if err != nil {
		return failed("%v", err)
	}
	return okState(state, fmt.Sprintf("已加入片库：%s（%d 集）", libraryItemPath(*item), len(item.Episodes)))
}

func manageRemoveLibrary(input map[string]any) toolResult {
	id := textInput(input, "id")
	state, err := loadState()
	if err != nil {
		return failed("%v", err)
	}
	library := make([]LibraryItem, 0, len(state.Library))
	found := false
	for _, item := range state.Library {
		if item.ID == id {
			found = true
			continue
		}
		library = append(library, item)
	}
	if !found {
		return failed("片库条目不存在")
	}
	state.Library = library
	if err := saveState(state); err != nil {
		return failed("%v", err)
	}
	return okState(state, "已从片库移除")
}

// manageMoveLibrary 把片库条目移到另一个目录，保留原条目；同名目录自动避让。
func manageMoveLibrary(input map[string]any) toolResult {
	id := textInput(input, "id")
	state, err := loadState()
	if err != nil {
		return failed("%v", err)
	}
	index := -1
	for i := range state.Library {
		if state.Library[i].ID == id {
			index = i
			break
		}
	}
	if index < 0 {
		return failed("片库条目不存在")
	}
	dir, err := normalizeLibraryDir(textInput(input, "dir"))
	if err != nil {
		return failed("%v", err)
	}
	if dir == state.Library[index].Dir {
		return okState(state, "位置未变")
	}
	if err := validateLibraryDir(state, dir); err != nil {
		return failed("%v", err)
	}
	folder := uniqueFolder(state, dir, state.Library[index].Folder)
	state.Library[index].Dir = dir
	state.Library[index].Folder = folder
	if err := saveState(state); err != nil {
		return failed("%v", err)
	}
	return okState(state, fmt.Sprintf("已移动到 %s", libraryItemPath(state.Library[index])))
}

func manageAddManual(input map[string]any) toolResult {
	item, err := addManualToLibrary(textInput(input, "title"), textInput(input, "url"), textInput(input, "dir"))
	if err != nil {
		return failed("%v", err)
	}
	state, err := loadState()
	if err != nil {
		return failed("%v", err)
	}
	return okState(state, fmt.Sprintf("已加入片库：%s", libraryItemPath(*item)))
}
