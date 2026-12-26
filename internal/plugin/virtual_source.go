package plugin

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"sort"
	"strings"

	"litepan/internal/domain"
)

const maxVirtualEntries = 2000

// VirtualSources 列出已启用插件声明的虚拟媒体源；目录名只在这里暴露，路径本身由宿主分配。
func (s *Service) VirtualSources(ctx context.Context) ([]domain.VirtualSourceInfo, error) {
	_ = ctx
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]domain.VirtualSourceInfo, 0)
	for _, record := range s.installs {
		if record.Manifest.VirtualSource == nil || s.checkAccess(record) != nil {
			continue
		}
		out = append(out, domain.VirtualSourceInfo{PluginID: record.Manifest.ID, Name: record.Manifest.VirtualSource.Name})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Name != out[j].Name {
			return out[i].Name < out[j].Name
		}
		return out[i].PluginID < out[j].PluginID
	})
	return out, nil
}

// ListVirtual 向插件的 list_tool 请求 parent 相对路径下的条目。
func (s *Service) ListVirtual(ctx context.Context, pluginID, parent string) ([]domain.VirtualEntry, error) {
	spec, err := s.virtualSourceSpec(pluginID)
	if err != nil {
		return nil, err
	}
	if !domain.ValidVirtualPath(parent, true) {
		return nil, domain.Errorf(domain.CodeValidation, "虚拟源父路径不合法")
	}
	result, err := s.RunTool(ctx, pluginID, spec.ListTool, map[string]any{"parent": parent})
	if err != nil {
		return nil, err
	}
	if !result.OK {
		return nil, virtualToolError(result, "虚拟源列目录失败")
	}
	if _, ok := result.Data["entries"]; !ok {
		return nil, domain.Errorf(domain.CodeDriverError, "插件未返回 entries")
	}
	var payload struct {
		Entries []struct {
			Name  string `json:"name"`
			IsDir bool   `json:"is_dir"`
			Size  int64  `json:"size"`
		} `json:"entries"`
	}
	if err := remarshal(result.Data, &payload); err != nil {
		return nil, domain.Wrap(domain.CodeDriverError, err)
	}
	if len(payload.Entries) > maxVirtualEntries {
		return nil, domain.Errorf(domain.CodeValidation, "虚拟源单层条目过多")
	}
	out := make([]domain.VirtualEntry, 0, len(payload.Entries))
	seen := make(map[string]bool, len(payload.Entries))
	for _, entry := range payload.Entries {
		if !domain.ValidVirtualEntryName(entry.Name) {
			return nil, domain.Errorf(domain.CodeValidation, "虚拟源条目名不合法：%s", entry.Name)
		}
		if seen[entry.Name] {
			return nil, domain.Errorf(domain.CodeValidation, "虚拟源条目重复：%s", entry.Name)
		}
		if entry.Size < 0 {
			return nil, domain.Errorf(domain.CodeValidation, "虚拟源条目大小不合法：%s", entry.Name)
		}
		seen[entry.Name] = true
		out = append(out, domain.VirtualEntry{Name: entry.Name, IsDir: entry.IsDir, Size: entry.Size})
	}
	return out, nil
}

// ResolveVirtual 按虚拟条目相对路径获取当下有效的播放地址。
func (s *Service) ResolveVirtual(ctx context.Context, pluginID, path string) (*domain.VirtualStream, error) {
	spec, err := s.virtualSourceSpec(pluginID)
	if err != nil {
		return nil, err
	}
	if !domain.ValidVirtualPath(path, false) {
		return nil, domain.Errorf(domain.CodeValidation, "虚拟源条目路径不合法")
	}
	result, err := s.RunTool(ctx, pluginID, spec.ResolveTool, map[string]any{"path": path})
	if err != nil {
		return nil, err
	}
	if !result.OK {
		return nil, virtualToolError(result, "虚拟源解析播放地址失败")
	}
	var payload struct {
		URL     string            `json:"url"`
		Mode    string            `json:"mode"`
		Headers map[string]string `json:"headers"`
	}
	if err := remarshal(result.Data, &payload); err != nil {
		return nil, domain.Wrap(domain.CodeDriverError, err)
	}
	u, err := url.Parse(payload.URL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return nil, domain.Errorf(domain.CodeDriverError, "插件未返回有效的播放地址")
	}
	var mode domain.DownloadMode
	switch strings.ToLower(strings.TrimSpace(payload.Mode)) {
	case "", "redirect":
		mode = domain.DownloadRedirect
	case "proxy":
		mode = domain.DownloadProxy
	default:
		return nil, domain.Errorf(domain.CodeDriverError, "插件返回了不支持的播放模式：%s", payload.Mode)
	}
	headers := make(http.Header, len(payload.Headers))
	for key, value := range payload.Headers {
		if strings.TrimSpace(key) == "" || strings.ContainsAny(key, "\r\n:") || strings.ContainsAny(value, "\r\n") {
			return nil, domain.Errorf(domain.CodeDriverError, "插件返回了不合法的请求头")
		}
		headers.Set(key, value)
	}
	if len(headers) > 0 && mode == domain.DownloadRedirect {
		return nil, domain.Errorf(domain.CodeDriverError, "插件返回 headers 时必须使用 proxy 模式")
	}
	return &domain.VirtualStream{URL: payload.URL, Mode: mode, Headers: headers}, nil
}

func (s *Service) virtualSourceSpec(pluginID string) (VirtualSourceSpec, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	record, ok := s.installs[pluginID]
	if !ok {
		return VirtualSourceSpec{}, domain.Errorf(domain.CodeNotFound, "插件不存在")
	}
	if !record.Enabled {
		return VirtualSourceSpec{}, domain.Errorf(domain.CodeValidation, "插件已停用")
	}
	spec := record.Manifest.VirtualSource
	if spec == nil {
		return VirtualSourceSpec{}, domain.Errorf(domain.CodeNotFound, "插件没有声明虚拟媒体源")
	}
	return *spec, nil
}

func remarshal(in any, out any) error {
	raw, err := json.Marshal(in)
	if err != nil {
		return err
	}
	return json.Unmarshal(raw, out)
}

func virtualToolError(result ToolResult, prefix string) error {
	message := strings.TrimSpace(result.Summary)
	if message == "" {
		message = strings.TrimSpace(result.Title)
	}
	if message == "" {
		message = "插件返回失败"
	}
	return domain.Errorf(domain.CodeSourceError, "%s：%s", prefix, message)
}
