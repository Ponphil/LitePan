package main

import (
	"context"
	"fmt"
	"strings"
	"unicode"
)

type virtualEntry struct {
	Name  string `json:"name"`
	IsDir bool   `json:"is_dir"`
	Size  int64  `json:"size,omitempty"`
}

func splitLibraryPath(path string) []string {
	path = strings.Trim(strings.TrimSpace(path), "/")
	if path == "" {
		return nil
	}
	return strings.Split(path, "/")
}

func libraryItemPath(item LibraryItem) string {
	if item.Dir == "" {
		return item.Folder
	}
	return item.Dir + "/" + item.Folder
}

type libraryTreeNode struct {
	name       string
	children   []*libraryTreeNode
	childIndex map[string]*libraryTreeNode
	item       *LibraryItem
}

func (n *libraryTreeNode) child(name string) *libraryTreeNode {
	if n.childIndex == nil {
		n.childIndex = map[string]*libraryTreeNode{}
	}
	if child := n.childIndex[name]; child != nil {
		return child
	}
	child := &libraryTreeNode{name: name}
	n.childIndex[name] = child
	n.children = append(n.children, child)
	return child
}

func buildLibraryTree(state *State) *libraryTreeNode {
	root := &libraryTreeNode{}
	for i := range state.Library {
		item := &state.Library[i]
		node := root
		for _, part := range splitLibraryPath(libraryItemPath(*item)) {
			if part == "" {
				continue
			}
			node = node.child(part)
		}
		node.item = item
	}
	return root
}

func findLibraryNode(root *libraryTreeNode, path string) *libraryTreeNode {
	node := root
	for _, part := range splitLibraryPath(path) {
		if part == "" {
			continue
		}
		node = node.childIndex[part]
		if node == nil {
			return nil
		}
	}
	return node
}

func listLibrary(parent string) ([]virtualEntry, error) {
	state, err := loadState()
	if err != nil {
		return nil, err
	}
	node := findLibraryNode(buildLibraryTree(state), parent)
	if node == nil {
		return nil, fmt.Errorf("虚拟目录不存在")
	}
	if node.item != nil {
		out := make([]virtualEntry, 0, len(node.item.Episodes))
		for _, ep := range node.item.Episodes {
			out = append(out, virtualEntry{Name: ep.File})
		}
		return out, nil
	}
	out := make([]virtualEntry, 0, len(node.children))
	for _, child := range node.children {
		out = append(out, virtualEntry{Name: child.name, IsDir: true})
	}
	return out, nil
}

func resolveLibrary(filePath string) (string, error) {
	state, err := loadState()
	if err != nil {
		return "", err
	}
	parts := splitLibraryPath(filePath)
	if len(parts) < 2 {
		return "", fmt.Errorf("虚拟条目不存在")
	}
	node := findLibraryNode(buildLibraryTree(state), strings.Join(parts[:len(parts)-1], "/"))
	if node == nil || node.item == nil {
		return "", fmt.Errorf("虚拟条目不存在")
	}
	file := parts[len(parts)-1]
	var episode *LibraryEpisode
	for i := range node.item.Episodes {
		if node.item.Episodes[i].File == file {
			episode = &node.item.Episodes[i]
			break
		}
	}
	if episode == nil {
		return "", fmt.Errorf("虚拟条目不存在")
	}
	item := node.item
	if item.Kind == "manual" {
		return item.ManualURL, nil
	}
	source := findSource(state, item.SourceID)
	if source == nil {
		return "", fmt.Errorf("这个片库条目的来源已被删除")
	}
	detail, err := fetchDetail(context.Background(), source.URL, item.VodID)
	if err != nil {
		return "", err
	}
	idx := episode.Index - 1
	label := strings.TrimSpace(episode.Label)
	if idx < 0 || idx >= len(detail.Episodes) || (label != "" && label != detail.Episodes[idx].Label) {
		return "", fmt.Errorf("片源分集已变化，请重新加入片库")
	}
	return detail.Episodes[idx].URL, nil
}

// normalizeLibraryDir 把用户输入的分类目录规范为相对「在线片库」根目录的路径。
// 允许 /根目录/电影 这类写法，也允许 /在线片库/电影；空串表示根目录。
func normalizeLibraryDir(raw string) (string, error) {
	raw = strings.TrimSpace(strings.ReplaceAll(raw, "\\", "/"))
	raw = strings.Trim(raw, "/")
	if raw == "" {
		return "", nil
	}
	parts := strings.Split(raw, "/")
	out := make([]string, 0, len(parts))
	for _, part := range parts {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		if len(out) == 0 && (part == "根目录" || part == "在线片库") {
			continue
		}
		if part == "." || part == ".." {
			return "", fmt.Errorf("目录名不能为「.」或「..」")
		}
		out = append(out, cleanVirtualName(part))
	}
	if len(out) > 6 {
		return "", fmt.Errorf("目录层级最多 6 层")
	}
	return strings.Join(out, "/"), nil
}

// detailFromInput 读取 check-vod 返回给前端的同一份详情，避免加入片库时重复请求源站。
func detailFromInput(input map[string]any) *cmsDetail {
	raw, ok := input["detail"].(map[string]any)
	if !ok {
		return nil
	}
	text := func(key string) string {
		value, _ := raw[key].(string)
		return strings.TrimSpace(value)
	}
	detail := &cmsDetail{Title: text("title"), Year: text("year"), TypeName: text("type_name")}
	rows, _ := raw["episodes"].([]any)
	for _, row := range rows {
		obj, ok := row.(map[string]any)
		if !ok {
			continue
		}
		url, _ := obj["url"].(string)
		label, _ := obj["label"].(string)
		if strings.TrimSpace(url) == "" {
			continue
		}
		detail.Episodes = append(detail.Episodes, cmsEpisode{Label: label, URL: url})
	}
	if len(detail.Episodes) == 0 {
		return nil
	}
	return detail
}

// validateLibraryDir 防止目录名与已有作品目录重名，导致虚拟目录树歧义。
func validateLibraryDir(state *State, dir string) error {
	if dir == "" {
		return nil
	}
	for i := range state.Library {
		path := libraryItemPath(state.Library[i])
		if path == dir || strings.HasPrefix(dir, path+"/") {
			return fmt.Errorf("目录「%s」与片库作品「%s」冲突，请换一个目录", dir, state.Library[i].Title)
		}
	}
	return nil
}

func addVodToLibrary(sourceID, vodID, fallbackTitle, fallbackYear, fallbackType, rawDir string, prepared *cmsDetail) (*LibraryItem, error) {
	state, err := loadState()
	if err != nil {
		return nil, err
	}
	source := findSource(state, sourceID)
	if source == nil {
		return nil, fmt.Errorf("源不存在")
	}
	for i := range state.Library {
		item := &state.Library[i]
		if item.Kind == "vod" && item.SourceID == sourceID && item.VodID == vodID {
			return nil, fmt.Errorf("该作品已在片库中")
		}
	}
	dir, err := normalizeLibraryDir(rawDir)
	if err != nil {
		return nil, err
	}
	if err := validateLibraryDir(state, dir); err != nil {
		return nil, err
	}
	detail := prepared
	if detail == nil {
		detail, err = fetchDetail(context.Background(), source.URL, vodID)
		if err != nil {
			return nil, err
		}
	}
	title := detail.Title
	if title == "" {
		title = strings.TrimSpace(fallbackTitle)
	}
	if title == "" {
		title = "未命名作品"
	}
	year := detail.Year
	if year == "" {
		year = strings.TrimSpace(fallbackYear)
	}
	typeName := detail.TypeName
	if typeName == "" {
		typeName = strings.TrimSpace(fallbackType)
	}
	folder := uniqueFolder(state, dir, folderBaseName(title, year))
	episodes := make([]LibraryEpisode, 0, len(detail.Episodes))
	for i, ep := range detail.Episodes {
		episodes = append(episodes, LibraryEpisode{
			Index: i + 1,
			Label: ep.Label,
			File:  fmt.Sprintf("第%02d集%s", i+1, mediaExt(ep.URL)),
		})
	}
	if len(episodes) == 0 {
		return nil, fmt.Errorf("未解析到分集播放地址")
	}
	item := LibraryItem{
		ID: newID("l_"), Kind: "vod", SourceID: source.ID, SourceName: source.Name, VodID: vodID,
		Title: title, Year: year, TypeName: typeName, Dir: dir, Folder: folder, Episodes: episodes, AddedAt: nowText(),
	}
	state.Library = append(state.Library, item)
	if err := saveState(state); err != nil {
		return nil, err
	}
	return &item, nil
}

func addManualToLibrary(title, rawURL, rawDir string) (*LibraryItem, error) {
	title = strings.TrimSpace(title)
	rawURL = strings.TrimSpace(rawURL)
	if title == "" {
		return nil, fmt.Errorf("请填写名称")
	}
	normalized, err := normalizeSourceURL(rawURL)
	if err != nil {
		return nil, err
	}
	state, err := loadState()
	if err != nil {
		return nil, err
	}
	for i := range state.Library {
		if state.Library[i].Kind == "manual" && state.Library[i].ManualURL == normalized {
			return nil, fmt.Errorf("这个链接已在片库中")
		}
	}
	dir, err := normalizeLibraryDir(rawDir)
	if err != nil {
		return nil, err
	}
	if err := validateLibraryDir(state, dir); err != nil {
		return nil, err
	}
	folder := uniqueFolder(state, dir, folderBaseName(title, ""))
	item := LibraryItem{
		ID: newID("l_"), Kind: "manual", Title: title, Dir: dir, Folder: folder, ManualURL: normalized,
		Episodes: []LibraryEpisode{{Index: 1, Label: "播放", File: "播放" + mediaExt(normalized)}},
		AddedAt:  nowText(),
	}
	state.Library = append(state.Library, item)
	if err := saveState(state); err != nil {
		return nil, err
	}
	return &item, nil
}

func folderBaseName(title, year string) string {
	base := cleanVirtualName(title)
	year = strings.TrimSpace(year)
	if year != "" {
		base += " (" + cleanVirtualName(year) + ")"
	}
	return base
}

func cleanVirtualName(input string) string {
	var b strings.Builder
	for _, r := range input {
		if unicode.IsControl(r) || strings.ContainsRune(`/\:*?"<>|`, r) {
			b.WriteRune(' ')
		} else {
			b.WriteRune(r)
		}
	}
	out := strings.Join(strings.Fields(b.String()), " ")
	out = strings.TrimLeft(out, " .")
	if runes := []rune(out); len(runes) > 80 {
		out = string(runes[:80])
	}
	if out = strings.TrimRight(out, " ."); out == "" {
		return "未命名"
	}
	return out
}

func uniqueFolder(state *State, dir, base string) string {
	node := findLibraryNode(buildLibraryTree(state), dir)
	if node == nil || node.childIndex[base] == nil {
		return base
	}
	for i := 2; ; i++ {
		candidate := fmt.Sprintf("%s (%d)", base, i)
		if node.childIndex[candidate] == nil {
			return candidate
		}
	}
}
