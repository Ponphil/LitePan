package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"litepan/internal/domain"
)

type subscription struct {
	Name     string    `json:"name"`
	URL      string    `json:"url"`
	Channels []channel `json:"channels"`
	Updated  time.Time `json:"updated"`
	Skipped  int       `json:"skipped"`
	Manual   bool      `json:"manual,omitempty"`
}

type input struct {
	Action string `json:"action"`
	Name   string `json:"name"`
	URL    string `json:"url"`
	Group  string `json:"group"`
	Parent string `json:"parent"`
	Path   string `json:"path"`
}

type entry struct {
	Name string `json:"name"`
	Dir  bool   `json:"is_dir"`
}

func summary(s subscription) map[string]any {
	groups := map[string]bool{}
	names := []string{}
	for _, c := range s.Channels {
		groups[c.Group] = true
		if len(names) < 6 {
			names = append(names, strings.TrimSuffix(c.Name, ".m3u8"))
		}
	}
	return map[string]any{"name": s.Name, "count": len(s.Channels), "groups": len(groups), "sample": names, "updated": s.Updated, "skipped": s.Skipped}
}

const manualSubscriptionName = "手动频道"

func listResponse(sources []subscription) map[string]any {
	subscriptions := make([]map[string]any, 0, len(sources))
	manualChannels := make([]map[string]any, 0)
	for _, s := range sources {
		if s.Manual {
			for _, c := range s.Channels {
				manualChannels = append(manualChannels, map[string]any{"name": strings.TrimSuffix(c.Name, ".m3u8"), "group": c.Group})
			}
			continue
		}
		subscriptions = append(subscriptions, summary(s))
	}
	return map[string]any{"subscriptions": subscriptions, "manual_channels": manualChannels}
}

func manualIndex(sources []subscription) int {
	return slices.IndexFunc(sources, func(s subscription) bool { return s.Manual })
}

func validateSubscriptionName(name string) error {
	if name == manualSubscriptionName {
		return errors.New("「手动频道」是保留名称")
	}
	if !domain.ValidVirtualEntryName(name) || entryName(name) != name {
		return errors.New("请填写有效订阅名称，不要使用路径分隔符")
	}
	return nil
}

func manualTitle(name string) string {
	const ext = ".m3u8"
	name = strings.TrimSpace(name)
	for len(name) >= len(ext) && strings.EqualFold(name[len(name)-len(ext):], ext) {
		name = strings.TrimSpace(name[:len(name)-len(ext)])
	}
	return entryName(name)
}

func addManualChannel(sources []subscription, in input) ([]subscription, error) {
	name := manualTitle(in.Name)
	group := entryName(in.Group)
	if group == "" {
		group = "未分组"
	}
	if name == "" {
		return nil, errors.New("请填写有效频道名称")
	}
	if utf8.RuneCountInString(name) > 195 || utf8.RuneCountInString(group) > 200 {
		return nil, errors.New("频道名称或分组过长")
	}
	rawURL := strings.TrimSpace(in.URL)
	u, err := url.Parse(rawURL)
	if err != nil || !httpURL(u) || strings.Contains(rawURL, "|") {
		return nil, errors.New("播放地址需为 HTTP(S) HLS 地址")
	}
	idx := manualIndex(sources)
	if idx < 0 {
		if slices.ContainsFunc(sources, func(s subscription) bool { return s.Name == manualSubscriptionName }) {
			return nil, errors.New("已有名为「手动频道」的订阅，请先移除后再添加手动频道")
		}
		sources = append(sources, subscription{Name: manualSubscriptionName, Manual: true, Updated: time.Now().UTC()})
		idx = len(sources) - 1
	}
	manual := &sources[idx]
	file := name + ".m3u8"
	groups := map[string]bool{}
	count := 0
	for _, c := range manual.Channels {
		groups[c.Group] = true
		if c.Group != group {
			continue
		}
		if c.Name == file {
			return nil, errors.New("该分组下已存在同名频道")
		}
		count++
	}
	if count >= listLimit || (len(groups) >= listLimit && !groups[group]) {
		return nil, errors.New("每级目录最多支持 2000 个条目")
	}
	manual.Channels = append(manual.Channels, channel{Group: group, Name: file, URL: u.String()})
	manual.Updated = time.Now().UTC()
	return sources, nil
}

func removeManualChannel(sources []subscription, in input) ([]subscription, error) {
	idx := manualIndex(sources)
	if idx < 0 {
		return nil, errors.New("手动频道不存在")
	}
	group := entryName(in.Group)
	if group == "" {
		group = "未分组"
	}
	// 旧版可能保存了双后缀。优先按界面显示名精确删除，避免误删同组另一条。
	channels := sources[idx].Channels
	exact := entryName(in.Name) + ".m3u8"
	file := manualTitle(in.Name) + ".m3u8"
	match := -1
	for i, c := range channels {
		if c.Group != group {
			continue
		}
		if c.Name == exact {
			match = i
			break
		}
		if c.Name == file {
			match = i
		}
	}
	if match < 0 {
		return nil, errors.New("频道不存在")
	}
	sources[idx].Channels = slices.Delete(channels, match, match+1)
	if len(sources[idx].Channels) == 0 {
		sources = slices.Delete(sources, idx, idx+1)
	} else {
		sources[idx].Updated = time.Now().UTC()
	}
	return sources, nil
}

func save(path string, src []subscription) error {
	f, err := os.CreateTemp(filepath.Dir(path), ".live-sources-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if err = json.NewEncoder(f).Encode(src); err != nil {
		f.Close()
		return err
	}
	if err = f.Close(); err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}

func handle(ctx context.Context, tool string, in input) (map[string]any, error) {
	if tool == "open" {
		return map[string]any{}, nil
	}
	if tool == "manage" && in.Action == "preview" {
		if err := validateSubscriptionName(in.Name); err != nil {
			return nil, err
		}
		rows, skip, err := download(ctx, in.URL)
		if err != nil {
			return nil, err
		}
		return summary(subscription{Channels: rows, Skipped: skip}), nil
	}
	dir := os.Getenv("LITEPAN_PLUGIN_DATA_DIR")
	if !filepath.IsAbs(dir) {
		return nil, errors.New("缺少插件安装目录")
	}
	path := filepath.Join(filepath.Dir(filepath.Dir(dir)), "live-sources.state.json")
	write := tool == "manage" && (in.Action == "add" || in.Action == "refresh" || in.Action == "remove" || in.Action == "add-channel" || in.Action == "remove-channel")
	if write {
		f, err := os.OpenFile(path+".lock", os.O_CREATE|os.O_RDWR, 0600)
		if err != nil {
			return nil, err
		}
		defer f.Close()
		if err = tryLock(f); err != nil {
			return nil, errors.New("其他订阅操作正在进行，请稍后再试")
		}
	}
	var sources []subscription
	b, err := os.ReadFile(path)
	if err == nil {
		if err = json.Unmarshal(b, &sources); err != nil {
			return nil, errors.New("电视直播订阅文件损坏，未覆盖原数据")
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	if tool != "manage" {
		return virtual(tool, in, sources)
	}
	idx := slices.IndexFunc(sources, func(s subscription) bool { return s.Name == in.Name })
	switch in.Action {
	case "list":
	case "add-channel":
		var err error
		if sources, err = addManualChannel(sources, in); err != nil {
			return nil, err
		}
	case "remove-channel":
		var err error
		if sources, err = removeManualChannel(sources, in); err != nil {
			return nil, err
		}
	case "remove":
		if idx < 0 {
			return nil, errors.New("订阅不存在")
		}
		sources = slices.Delete(sources, idx, idx+1)
	case "add", "refresh":
		if in.Action == "add" {
			if idx >= 0 {
				return nil, errors.New("订阅名称已使用")
			}
			if err := validateSubscriptionName(in.Name); err != nil {
				return nil, err
			}
			if len(sources) >= 64 {
				return nil, errors.New("最多保存 64 个订阅")
			}
		} else {
			if idx < 0 {
				return nil, errors.New("订阅不存在")
			}
			if sources[idx].Manual {
				return nil, errors.New("手动频道不支持刷新")
			}
			in.URL = sources[idx].URL
		}
		rows, skip, err := download(ctx, in.URL)
		if err != nil {
			return nil, err
		}
		s := subscription{Name: in.Name, URL: in.URL, Channels: rows, Updated: time.Now().UTC(), Skipped: skip}
		if idx < 0 {
			sources = append(sources, s)
		} else {
			sources[idx] = s
		}
	default:
		return nil, errors.New("未知订阅操作")
	}
	if write {
		if err := save(path, sources); err != nil {
			return nil, err
		}
	}
	return listResponse(sources), nil
}

func virtual(tool string, in input, sources []subscription) (map[string]any, error) {
	p := in.Parent
	if tool == "virtual-resolve" {
		p = in.Path
	} else if tool != "virtual-list" {
		return nil, errors.New("未知工具")
	}
	if !domain.ValidVirtualPath(p, tool == "virtual-list") {
		return nil, errors.New("无效的虚拟路径")
	}
	parts := strings.Split(p, "/")
	entries := []entry{}
	for _, s := range sources {
		if p == "" {
			entries = append(entries, entry{s.Name, true})
			continue
		}
		if parts[0] != s.Name {
			continue
		}
		seen := map[string]bool{}
		for _, c := range s.Channels {
			switch {
			case tool == "virtual-resolve":
				if len(parts) == 3 && parts[1] == c.Group && parts[2] == c.Name {
					return map[string]any{"url": c.URL, "mode": "redirect"}, nil
				}
			case len(parts) == 1:
				if !seen[c.Group] {
					seen[c.Group] = true
					entries = append(entries, entry{c.Group, true})
				}
			case len(parts) == 2 && parts[1] == c.Group:
				entries = append(entries, entry{c.Name, false})
			}
		}
		break
	}
	if p != "" && len(entries) == 0 {
		return nil, errors.New("订阅目录或频道已不存在，请刷新目录")
	}
	return map[string]any{"entries": entries}, nil
}

func main() {
	var req struct {
		Type  string
		ID    string `json:"request_id"`
		Tool  string
		Input input
	}
	if err := json.NewDecoder(os.Stdin).Decode(&req); err != nil {
		return
	}
	var data map[string]any
	var err error
	if req.Type == "invoke" && req.ID != "" {
		data, err = handle(context.Background(), req.Tool, req.Input)
	} else {
		err = errors.New("无效的调用")
	}
	result := map[string]any{"ok": err == nil}
	if err != nil {
		result["summary"] = fmt.Sprint(err)
	} else {
		result["data"] = data
	}
	_ = json.NewEncoder(os.Stdout).Encode(map[string]any{"type": "result", "request_id": req.ID, "result": result})
}
