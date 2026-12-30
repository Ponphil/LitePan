package plugin

import (
	"archive/zip"
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"litepan/internal/domain"
)

const (
	MaxPackageBytes  = 64 << 20
	maxArchiveBytes  = 160 << 20
	maxArchiveFiles  = 512
	maxManifestBytes = 256 << 10
)

type Options struct {
	RootDir        string
	APIBaseURL     string
	Log            *slog.Logger
	GlobalProxyEnv func(apiBaseURL string) []string
}

type installRecord struct {
	incompatible   string
	Manifest       Manifest  `json:"manifest"`
	Enabled        bool      `json:"enabled"`
	Token          string    `json:"token"`
	InstalledAt    time.Time `json:"installed_at"`
	Style          string    `json:"style,omitempty"`
	Logo           string    `json:"logo,omitempty"`
	UseGlobalProxy bool      `json:"use_global_proxy,omitempty"`
}

type stateFile struct {
	Version  int              `json:"version"`
	Installs []*installRecord `json:"installs"`
}

type View struct {
	Incompatible        string       `json:"incompatible,omitempty"`
	ID                  string       `json:"id"`
	Name                string       `json:"name"`
	Author              string       `json:"author,omitempty"`
	Version             string       `json:"version"`
	Description         string       `json:"description,omitempty"`
	APIVersion          int          `json:"api_version"`
	Permissions         []string     `json:"permissions,omitempty"`
	FileActions         []FileAction `json:"file_actions,omitempty"`
	Tools               []Tool       `json:"tools"`
	Enabled             bool         `json:"enabled"`
	InstalledAt         time.Time    `json:"installed_at"`
	Style               string       `json:"style,omitempty"`
	Logo                string       `json:"logo,omitempty"`
	UI                  string       `json:"ui,omitempty"`
	UIBare              bool         `json:"ui_bare,omitempty"`
	UISize              string       `json:"ui_size,omitempty"`
	UIHideTitle         bool         `json:"ui_hide_title,omitempty"`
	SupportsGlobalProxy bool         `json:"supports_global_proxy,omitempty"`
	UseGlobalProxy      bool         `json:"use_global_proxy"`
}

type Staged struct {
	CurrentVersion   string   `json:"current_version,omitempty"`
	AddedPermissions []string `json:"added_permissions,omitempty"`
	BlockedReason    string   `json:"blocked_reason,omitempty"`
	UploadID         string   `json:"upload_id"`
	Manifest         Manifest `json:"manifest"`
	Logo             string   `json:"logo,omitempty"`
}

type Principal struct {
	PluginID string
	Name     string
	Version  string
	Scopes   []string
}

type ResultItem struct {
	Label string `json:"label"`
	Value string `json:"value"`
	Tone  string `json:"tone,omitempty"`
}

type ToolResult struct {
	OK      bool           `json:"ok"`
	Title   string         `json:"title,omitempty"`
	Summary string         `json:"summary,omitempty"`
	Items   []ResultItem   `json:"items,omitempty"`
	Notes   []string       `json:"notes,omitempty"`
	Data    map[string]any `json:"data,omitempty"`
}

type Service struct {
	root           string
	apiBaseURL     string
	log            *slog.Logger
	mu             sync.RWMutex
	installs       map[string]*installRecord
	active         map[string]map[*context.CancelFunc]struct{}
	globalProxyEnv func(apiBaseURL string) []string
}

func New(opts Options) (*Service, error) {
	if strings.TrimSpace(opts.RootDir) == "" {
		return nil, errors.New("插件目录不能为空")
	}
	root, err := filepath.Abs(opts.RootDir)
	if err != nil {
		return nil, fmt.Errorf("解析插件目录：%w", err)
	}
	opts.RootDir = root
	if err := os.MkdirAll(opts.RootDir, 0o700); err != nil {
		return nil, fmt.Errorf("创建插件目录：%w", err)
	}
	stageDir := filepath.Join(opts.RootDir, ".staging")
	if err := os.MkdirAll(stageDir, 0o700); err != nil {
		return nil, fmt.Errorf("创建插件暂存目录：%w", err)
	}
	s := &Service{
		root:           opts.RootDir,
		apiBaseURL:     strings.TrimRight(strings.TrimSpace(opts.APIBaseURL), "/"),
		log:            opts.Log,
		installs:       make(map[string]*installRecord),
		active:         make(map[string]map[*context.CancelFunc]struct{}),
		globalProxyEnv: opts.GlobalProxyEnv,
	}
	if err := s.loadState(); err != nil {
		return nil, err
	}
	s.cleanStaleStaging(stageDir)
	return s, nil
}

func (s *Service) loadState() error {
	raw, err := os.ReadFile(filepath.Join(s.root, "state.json"))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("读取插件状态：%w", err)
	}
	var state stateFile
	if err := json.Unmarshal(raw, &state); err != nil {
		return fmt.Errorf("解析插件状态：%w", err)
	}
	for _, record := range state.Installs {
		if record == nil || record.Manifest.ID == "" {
			continue
		}
		if err := checkCompatibility(record.Manifest); err != nil {
			record.incompatible = err.Error()
		}
		s.installs[record.Manifest.ID] = record
	}
	return nil
}

func (s *Service) saveStateLocked() error {
	state := stateFile{Version: 1}
	for _, record := range s.installs {
		state.Installs = append(state.Installs, record)
	}
	sort.Slice(state.Installs, func(i, j int) bool {
		return state.Installs[i].Manifest.ID < state.Installs[j].Manifest.ID
	})
	raw, err := json.MarshalIndent(state, "", "  ")
	if err != nil {
		return fmt.Errorf("编码插件状态：%w", err)
	}
	tmp, err := os.CreateTemp(s.root, ".state-*.json")
	if err != nil {
		return fmt.Errorf("创建插件状态文件：%w", err)
	}
	name := tmp.Name()
	defer os.Remove(name)
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("设置插件状态权限：%w", err)
	}
	if _, err := tmp.Write(raw); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("写入插件状态：%w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("关闭插件状态文件：%w", err)
	}
	if err := os.Rename(name, filepath.Join(s.root, "state.json")); err != nil {
		return fmt.Errorf("保存插件状态：%w", err)
	}
	return nil
}

func (s *Service) cleanStaleStaging(stageDir string) {
	entries, err := os.ReadDir(stageDir)
	if err != nil {
		return
	}
	cutoff := time.Now().Add(-time.Hour)
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".lpp") {
			continue
		}
		info, err := entry.Info()
		if err != nil || info.ModTime().After(cutoff) {
			continue
		}
		_ = os.Remove(filepath.Join(stageDir, entry.Name()))
	}
}

func viewOf(record *installRecord) View {
	tools := make([]Tool, 0, len(record.Manifest.Tools))
	for _, tool := range record.Manifest.Tools {
		if !tool.Hidden {
			tools = append(tools, tool)
		}
	}
	return View{
		Incompatible:        record.incompatible,
		ID:                  record.Manifest.ID,
		Name:                record.Manifest.Name,
		Author:              record.Manifest.Author,
		Version:             record.Manifest.Version,
		Description:         record.Manifest.Description,
		APIVersion:          record.Manifest.APIVersion,
		Permissions:         append([]string(nil), record.Manifest.Permissions...),
		Tools:               tools,
		FileActions:         record.Manifest.FileActions,
		Enabled:             record.Enabled,
		InstalledAt:         record.InstalledAt,
		Style:               record.Style,
		Logo:                record.Logo,
		UI:                  record.Manifest.UI,
		UIBare:              record.Manifest.UIBare,
		UISize:              record.Manifest.UISize,
		UIHideTitle:         record.Manifest.UIHideTitle,
		SupportsGlobalProxy: record.Manifest.SupportsGlobalProxy,
		UseGlobalProxy:      record.UseGlobalProxy,
	}
}

func (s *Service) checkInstallDir(record *installRecord) error {
	if record.Manifest.Version == "" {
		return errors.New("缺少插件版本")
	}
	info, err := os.Stat(filepath.Join(s.root, record.Manifest.ID, record.Manifest.Version))
	if err == nil && !info.IsDir() {
		return errors.New("插件安装路径不是目录")
	}
	return err
}

func (s *Service) checkAccess(record *installRecord) error {
	if record.incompatible != "" {
		return domain.Errorf(domain.CodePermissionDenied, "%s", record.incompatible)
	}
	if !record.Enabled {
		return domain.Errorf(domain.CodePermissionDenied, "插件已停用")
	}
	if s.checkInstallDir(record) != nil {
		return domain.Errorf(domain.CodePermissionDenied, "插件安装目录不可用")
	}
	return nil
}

func (s *Service) List() []View {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]View, 0, len(s.installs))
	changed := false
	for id, record := range s.installs {
		// 只有确认目录已删除才清理记录，临时不可读时保留安装状态。
		if errors.Is(s.checkInstallDir(record), os.ErrNotExist) {
			delete(s.installs, id)
			s.cancelActiveLocked(id)
			changed = true
			continue
		}
		out = append(out, viewOf(record))
	}
	if changed {
		if err := s.saveStateLocked(); err != nil && s.log != nil {
			s.log.Warn("清理已不存在的插件安装失败", "err", err)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Name == out[j].Name {
			return out[i].ID < out[j].ID
		}
		return out[i].Name < out[j].Name
	})
	return out
}

func (s *Service) IsEnabled(pluginID string) bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	record, ok := s.installs[strings.TrimSpace(pluginID)]
	return ok && s.checkAccess(record) == nil
}

func (s *Service) Stage(file io.Reader) (Staged, error) {
	id, err := randomHex(16)
	if err != nil {
		return Staged{}, domain.Wrap(domain.CodeInternal, err)
	}
	stageDir := filepath.Join(s.root, ".staging")
	s.cleanStaleStaging(stageDir)
	filename := filepath.Join(stageDir, id+".lpp")
	out, err := os.OpenFile(filename, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return Staged{}, domain.Errorf(domain.CodeInternal, "创建插件上传文件失败")
	}
	_, copyErr := io.Copy(out, io.LimitReader(file, MaxPackageBytes+1))
	closeErr := out.Close()
	if copyErr != nil || closeErr != nil {
		_ = os.Remove(filename)
		return Staged{}, domain.Errorf(domain.CodeValidation, "保存插件包失败")
	}
	info, err := os.Stat(filename)
	if err != nil || info.Size() > MaxPackageBytes {
		_ = os.Remove(filename)
		return Staged{}, domain.Errorf(domain.CodeValidation, "插件包不能超过 %d MB", MaxPackageBytes>>20)
	}
	manifest, err := inspectPackage(filename)
	if err != nil {
		_ = os.Remove(filename)
		return Staged{}, domain.Errorf(domain.CodeValidation, "%s", err.Error())
	}
	logo, err := readPluginLogoFromZipFile(filename)
	if err != nil {
		_ = os.Remove(filename)
		return Staged{}, domain.Errorf(domain.CodeValidation, "%s", err.Error())
	}
	preview := Staged{UploadID: id, Manifest: manifest, Logo: logo}
	s.mu.RLock()
	old := s.installs[manifest.ID]
	preview.BlockedReason = s.installProblemLocked(manifest, old)
	s.mu.RUnlock()
	if old != nil {
		preview.CurrentVersion = old.Manifest.Version
		for _, scope := range manifest.Permissions {
			if !slices.Contains(old.Manifest.Permissions, scope) {
				preview.AddedPermissions = append(preview.AddedPermissions, scope)
			}
		}
	}
	if preview.BlockedReason != "" {
		_ = os.Remove(filename)
		preview.UploadID = ""
	}
	return preview, nil
}

func (s *Service) installProblemLocked(manifest Manifest, old *installRecord) string {
	if err := checkCompatibility(manifest); err != nil {
		return err.Error()
	}
	if old == nil {
		return ""
	}
	current, ok := parseSemver(old.Manifest.Version)
	if !ok {
		return "无法比较已安装的插件版本，请先卸载旧版"
	}
	next, _ := parseSemver(manifest.Version)
	switch compareSemver(next, current) {
	case 0:
		return "已安装相同版本的插件"
	case -1:
		return "已安装更高版本，无法降级"
	}
	if len(s.active[manifest.ID]) != 0 {
		return "插件正在执行任务，请在任务结束后再升级"
	}
	return ""
}

func validUploadID(id string) bool {
	if len(id) != 32 {
		return false
	}
	for _, r := range id {
		if (r < '0' || r > '9') && (r < 'a' || r > 'f') {
			return false
		}
	}
	return true
}

func (s *Service) InstallStaged(uploadID string) (View, error) {
	if !validUploadID(uploadID) {
		return View{}, domain.Errorf(domain.CodeValidation, "上传编号不合法")
	}
	stagePath := filepath.Join(s.root, ".staging", uploadID+".lpp")
	manifest, err := inspectPackage(stagePath)
	if err != nil {
		return View{}, domain.Errorf(domain.CodeValidation, "%s", err.Error())
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	old := s.installs[manifest.ID]
	if problem := s.installProblemLocked(manifest, old); problem != "" {
		return View{}, domain.Errorf(domain.CodeValidation, "%s", problem)
	}
	finalDir := filepath.Join(s.root, manifest.ID, manifest.Version)
	if _, err := os.Stat(finalDir); err == nil {
		return View{}, domain.Errorf(domain.CodeValidation, "插件目录已存在，请先处理旧版本")
	}
	tmpDir, err := os.MkdirTemp(s.root, ".install-*")
	if err != nil {
		return View{}, domain.Errorf(domain.CodeInternal, "创建插件安装目录失败")
	}
	defer os.RemoveAll(tmpDir)
	if err := extractPackage(stagePath, tmpDir, manifest); err != nil {
		return View{}, domain.Errorf(domain.CodeValidation, "%s", err.Error())
	}
	styleCSS := ""
	if manifest.Style != "" {
		styleCSS, err = readPluginStyleFromDir(tmpDir, manifest.Style)
		if err != nil {
			return View{}, domain.Errorf(domain.CodeValidation, "%s", err.Error())
		}
	}
	logo, err := readPluginLogoFromDir(tmpDir)
	if err != nil {
		return View{}, domain.Errorf(domain.CodeValidation, "%s", err.Error())
	}
	token, err := newPluginToken()
	if err != nil {
		return View{}, domain.Wrap(domain.CodeInternal, err)
	}
	if err := os.MkdirAll(filepath.Join(s.root, manifest.ID, "data"), 0o700); err != nil {
		return View{}, domain.Errorf(domain.CodeInternal, "创建插件数据目录失败")
	}
	if err := os.Rename(tmpDir, finalDir); err != nil {
		return View{}, domain.Errorf(domain.CodeInternal, "安装插件失败")
	}
	_ = os.Remove(stagePath)
	record := &installRecord{
		Manifest:    manifest,
		Enabled:     true,
		Token:       token,
		InstalledAt: time.Now().UTC(),
		Style:       styleCSS,
		Logo:        logo,
	}
	if old != nil {
		record.Enabled = old.Enabled
		record.InstalledAt = old.InstalledAt
		if manifest.SupportsGlobalProxy && old.Manifest.SupportsGlobalProxy {
			record.UseGlobalProxy = old.UseGlobalProxy
		}
	}
	s.installs[manifest.ID] = record
	if err := s.saveStateLocked(); err != nil {
		if old != nil {
			s.installs[manifest.ID] = old
		} else {
			delete(s.installs, manifest.ID)
		}
		_ = os.RemoveAll(finalDir)
		return View{}, domain.Wrap(domain.CodeInternal, err)
	}
	if old != nil {
		if err := os.RemoveAll(filepath.Join(s.root, manifest.ID, old.Manifest.Version)); err != nil && s.log != nil {
			s.log.Warn("升级后清理旧版插件失败", "plugin_id", manifest.ID, "version", old.Manifest.Version, "err", err)
		}
	}
	return viewOf(record), nil
}

func (s *Service) Toggle(id string) (View, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	record, ok := s.installs[id]
	if !ok {
		return View{}, domain.Errorf(domain.CodeNotFound, "插件不存在")
	}
	if record.incompatible != "" {
		return View{}, domain.Errorf(domain.CodeValidation, "%s", record.incompatible)
	}
	record.Enabled = !record.Enabled
	if err := s.saveStateLocked(); err != nil {
		record.Enabled = !record.Enabled
		return View{}, domain.Wrap(domain.CodeInternal, err)
	}
	if !record.Enabled {
		s.cancelActiveLocked(id)
	}
	return viewOf(record), nil
}

// GlobalProxyState 返回插件是否支持以及当前是否选择使用全局代理。
func (s *Service) GlobalProxyState(id string) (supported, enabled bool, err error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	record, ok := s.installs[id]
	if !ok {
		return false, false, domain.Errorf(domain.CodeNotFound, "插件不存在")
	}
	return record.Manifest.SupportsGlobalProxy, record.UseGlobalProxy, nil
}

// SetUseGlobalProxy 修改插件级选择；关闭时下一次调用就不再注入代理环境变量。
func (s *Service) SetUseGlobalProxy(id string, enabled bool) (View, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	record, ok := s.installs[id]
	if !ok {
		return View{}, domain.Errorf(domain.CodeNotFound, "插件不存在")
	}
	if !record.Manifest.SupportsGlobalProxy {
		return View{}, domain.Errorf(domain.CodeValidation, "该插件不支持使用全局代理")
	}
	if record.UseGlobalProxy == enabled {
		return viewOf(record), nil
	}
	record.UseGlobalProxy = enabled
	if err := s.saveStateLocked(); err != nil {
		record.UseGlobalProxy = !enabled
		return View{}, domain.Wrap(domain.CodeInternal, err)
	}
	return viewOf(record), nil
}

func (s *Service) Uninstall(id string, deleteData bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	record, ok := s.installs[id]
	if !ok {
		return domain.Errorf(domain.CodeNotFound, "插件不存在")
	}
	if len(s.active[id]) != 0 {
		return domain.Errorf(domain.CodeValidation, "插件正在执行任务，请在任务结束后再卸载")
	}
	delete(s.installs, id)
	if err := s.saveStateLocked(); err != nil {
		s.installs[id] = record
		return domain.Wrap(domain.CodeInternal, err)
	}
	root := filepath.Join(s.root, record.Manifest.ID)
	target := filepath.Join(root, record.Manifest.Version)
	if deleteData {
		target = root
	}
	if err := os.RemoveAll(target); err != nil {
		return domain.Errorf(domain.CodeInternal, "插件已卸载，但本地文件未完全删除")
	}
	if !deleteData {
		// 仅移除空目录，保留已有配置。
		_ = os.Remove(filepath.Join(root, "data"))
		_ = os.Remove(root)
	}
	return nil
}

func (s *Service) Authenticate(token string) (Principal, error) {
	token = strings.TrimSpace(token)
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, record := range s.installs {
		if record.Token == "" || subtle.ConstantTimeCompare([]byte(record.Token), []byte(token)) != 1 {
			continue
		}
		if err := s.checkAccess(record); err != nil {
			return Principal{}, err
		}
		return Principal{
			PluginID: record.Manifest.ID,
			Name:     record.Manifest.Name,
			Version:  record.Manifest.Version,
			Scopes:   append([]string(nil), record.Manifest.Permissions...),
		}, nil
	}
	return Principal{}, domain.Errorf(domain.CodeAdminAuthRequired, "缺少或无效的插件凭据")
}

func validateToolInput(tool Tool, input map[string]any) error {
	for _, field := range tool.Inputs {
		value, ok := input[field.Key]
		if !ok || value == nil || (isString(value) && strings.TrimSpace(value.(string)) == "") {
			if field.Required {
				return domain.Errorf(domain.CodeValidation, "缺少 %s", field.Label)
			}
			continue
		}
		switch field.Type {
		case "account":
			valid := false
			switch v := value.(type) {
			case float64:
				valid = v > 0 && v == float64(int64(v))
			case int:
				valid = v > 0
			case string:
				valid = strings.TrimSpace(v) != ""
			}
			if !valid {
				return domain.Errorf(domain.CodeValidation, "%s 不合法", field.Label)
			}
		case "file":
			if _, ok := value.(string); !ok {
				return domain.Errorf(domain.CodeValidation, "%s 不合法", field.Label)
			}
		case "text":
			if !isString(value) || len([]rune(value.(string))) > 2048 {
				return domain.Errorf(domain.CodeValidation, "%s 不合法", field.Label)
			}
		}
	}
	return nil
}

func isString(v any) bool {
	_, ok := v.(string)
	return ok
}

func (s *Service) RunTool(ctx context.Context, pluginID, toolID string, input map[string]any) (ToolResult, error) {
	s.mu.Lock()
	record, ok := s.installs[pluginID]
	if !ok {
		s.mu.Unlock()
		return ToolResult{}, domain.Errorf(domain.CodeNotFound, "插件不存在")
	}
	if err := s.checkAccess(record); err != nil {
		s.mu.Unlock()
		return ToolResult{}, err
	}
	var tool *Tool
	for i := range record.Manifest.Tools {
		if record.Manifest.Tools[i].ID == toolID {
			tool = &record.Manifest.Tools[i]
			break
		}
	}
	if tool == nil {
		s.mu.Unlock()
		return ToolResult{}, domain.Errorf(domain.CodeNotFound, "插件工具不存在")
	}
	if err := validateToolInput(*tool, input); err != nil {
		s.mu.Unlock()
		return ToolResult{}, err
	}
	toolCopy := *tool
	manifest := record.Manifest
	useGlobalProxy := record.UseGlobalProxy && manifest.SupportsGlobalProxy
	timeout := time.Duration(toolCopy.TimeoutSeconds) * time.Second
	callCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	s.registerActiveLocked(pluginID, &cancel)
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		s.unregisterActiveLocked(pluginID, &cancel)
		s.mu.Unlock()
	}()

	executable := manifest.Executables[CurrentPlatformKey()]
	executablePath := filepath.Join(s.root, manifest.ID, manifest.Version, filepath.FromSlash(executable))
	if info, err := os.Stat(executablePath); err != nil || info.IsDir() {
		return ToolResult{}, domain.Errorf(domain.CodeInternal, "插件可执行文件不存在")
	}
	if s.apiBaseURL == "" {
		return ToolResult{}, domain.Errorf(domain.CodeInternal, "插件 API 地址未配置")
	}

	requestID, err := randomHex(12)
	if err != nil {
		return ToolResult{}, domain.Wrap(domain.CodeInternal, err)
	}
	request := struct {
		Type      string         `json:"type"`
		RequestID string         `json:"request_id"`
		Tool      string         `json:"tool"`
		Input     map[string]any `json:"input"`
	}{
		Type: "invoke", RequestID: requestID, Tool: toolID, Input: input,
	}
	payload, err := json.Marshal(request)
	if err != nil {
		return ToolResult{}, domain.Errorf(domain.CodeValidation, "插件输入无法编码")
	}
	cmd := exec.CommandContext(callCtx, executablePath)
	configurePluginProcess(cmd)
	cmd.Dir = filepath.Join(s.root, manifest.ID, manifest.Version)
	cmd.Env = s.pluginEnv(record, requestID, useGlobalProxy)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return ToolResult{}, domain.Errorf(domain.CodeInternal, "无法写入插件")
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return ToolResult{}, domain.Errorf(domain.CodeInternal, "无法读取插件输出")
	}
	var stderr bytes.Buffer
	cmd.Stderr = &limitedWriter{w: &stderr, remaining: 32 << 10}
	if err := cmd.Start(); err != nil {
		if s.log != nil {
			s.log.Warn("插件启动失败", "plugin_id", manifest.ID, "executable", executablePath, "err", err)
		}
		return ToolResult{}, domain.Errorf(domain.CodeInternal, "启动插件失败")
	}
	_, writeErr := stdin.Write(append(payload, '\n'))
	_ = stdin.Close()
	if writeErr != nil {
		_ = killPluginProcess(cmd)
		_ = cmd.Wait()
		return ToolResult{}, domain.Errorf(domain.CodeInternal, "向插件发送请求失败")
	}
	var result *ToolResult
	scanner := bufio.NewScanner(stdout)
	scanner.Buffer(make([]byte, 64<<10), 16<<20)
	for scanner.Scan() {
		var line struct {
			Type      string      `json:"type"`
			RequestID string      `json:"request_id"`
			Message   string      `json:"message"`
			Result    *ToolResult `json:"result"`
		}
		if err := json.Unmarshal(scanner.Bytes(), &line); err != nil {
			_ = killPluginProcess(cmd)
			_ = cmd.Wait()
			return ToolResult{}, domain.Errorf(domain.CodeDriverError, "插件输出格式不正确")
		}
		if line.RequestID != "" && line.RequestID != requestID {
			_ = killPluginProcess(cmd)
			_ = cmd.Wait()
			return ToolResult{}, domain.Errorf(domain.CodeDriverError, "插件响应编号不匹配")
		}
		switch line.Type {
		case "result":
			if line.Result == nil {
				_ = killPluginProcess(cmd)
				_ = cmd.Wait()
				return ToolResult{}, domain.Errorf(domain.CodeDriverError, "插件返回结果为空")
			}
			result = line.Result
		case "error":
			message := strings.TrimSpace(line.Message)
			if message == "" {
				message = "插件执行失败"
			}
			_ = killPluginProcess(cmd)
			_ = cmd.Wait()
			return ToolResult{}, domain.Errorf(domain.CodeDriverError, "%s", message)
		}
	}
	scanErr := scanner.Err()
	if scanErr != nil {
		_ = killPluginProcess(cmd)
	}
	waitErr := cmd.Wait()
	if callCtx.Err() == context.DeadlineExceeded {
		s.logPluginError(manifest.ID, "timeout", stderr.String())
		return ToolResult{}, domain.Errorf(domain.CodeDriverError, "插件执行超时（%d 秒）", toolCopy.TimeoutSeconds)
	}
	if ctx.Err() != nil {
		s.logPluginError(manifest.ID, "cancelled", stderr.String())
		return ToolResult{}, domain.Errorf(domain.CodeDriverError, "插件执行已取消")
	}
	if scanErr != nil {
		s.logPluginError(manifest.ID, "stdout", stderr.String())
		return ToolResult{}, domain.Errorf(domain.CodeDriverError, "读取插件输出失败")
	}
	if waitErr != nil || result == nil {
		s.logPluginError(manifest.ID, "exit", stderr.String())
		return ToolResult{}, domain.Errorf(domain.CodeDriverError, "插件执行失败")
	}
	return *result, nil
}

type limitedWriter struct {
	w         io.Writer
	remaining int
}

func (w *limitedWriter) Write(p []byte) (int, error) {
	n := len(p)
	if w.remaining > 0 {
		take := len(p)
		if take > w.remaining {
			take = w.remaining
		}
		_, _ = w.w.Write(p[:take])
		w.remaining -= take
	}
	return n, nil
}

func (s *Service) logPluginError(id, kind, stderr string) {
	if s.log == nil {
		return
	}
	stderr = strings.TrimSpace(stderr)
	if len(stderr) > 2048 {
		stderr = stderr[len(stderr)-2048:]
	}
	s.log.Warn("插件执行异常", "plugin_id", id, "kind", kind, "stderr", stderr)
}

func (s *Service) pluginEnv(record *installRecord, requestID string, useGlobalProxy bool) []string {
	const safeKeys = "PATH,HOME,TMPDIR,TEMP,TMP,SYSTEMROOT,COMSPEC,PATHEXT,WINDIR,USERPROFILE,LOCALAPPDATA,PROGRAMDATA,LANG,LC_ALL"
	allowed := make(map[string]bool)
	for _, key := range strings.Split(safeKeys, ",") {
		allowed[key] = true
	}
	env := make([]string, 0, 12)
	for _, pair := range os.Environ() {
		key, _, ok := strings.Cut(pair, "=")
		if ok && allowed[key] {
			env = append(env, pair)
		}
	}
	env = append(env,
		"LITEPAN_API_BASE_URL="+s.apiBaseURL,
		"LITEPAN_PLUGIN_TOKEN="+record.Token,
		"LITEPAN_PLUGIN_ID="+record.Manifest.ID,
		"LITEPAN_API_VERSION=1",
		"LITEPAN_REQUEST_ID="+requestID,
		"LITEPAN_PLUGIN_DATA_DIR="+filepath.Join(s.root, record.Manifest.ID, "data"),
		"LITEPAN_OS="+runtime.GOOS,
		"LITEPAN_ARCH="+runtime.GOARCH,
	)
	if useGlobalProxy && s.globalProxyEnv != nil {
		env = append(env, s.globalProxyEnv(s.apiBaseURL)...)
	}
	return env
}

func (s *Service) registerActiveLocked(pluginID string, cancel *context.CancelFunc) {
	if s.active[pluginID] == nil {
		s.active[pluginID] = make(map[*context.CancelFunc]struct{})
	}
	s.active[pluginID][cancel] = struct{}{}
}

func (s *Service) unregisterActiveLocked(pluginID string, cancel *context.CancelFunc) {
	if set := s.active[pluginID]; set != nil {
		delete(set, cancel)
		if len(set) == 0 {
			delete(s.active, pluginID)
		}
	}
}

func (s *Service) cancelActiveLocked(pluginID string) {
	for cancel := range s.active[pluginID] {
		(*cancel)()
	}
}

func newPluginToken() (string, error) {
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return "lpp_" + base64.RawURLEncoding.EncodeToString(buf), nil
}

func randomHex(n int) (string, error) {
	buf := make([]byte, n)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return hex.EncodeToString(buf), nil
}

func inspectPackage(filename string) (Manifest, error) {
	f, err := os.Open(filename)
	if err != nil {
		return Manifest{}, fmt.Errorf("读取插件包失败")
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || info.Size() <= 0 || info.Size() > MaxPackageBytes {
		return Manifest{}, fmt.Errorf("插件包大小不合法")
	}
	zr, err := zip.NewReader(f, info.Size())
	if err != nil {
		return Manifest{}, fmt.Errorf("插件包不是有效的 ZIP")
	}
	return validateArchive(zr)
}

func validateArchive(zr *zip.Reader) (Manifest, error) {
	var manifest Manifest
	foundManifest := false
	entries := make(map[string]bool)
	var total uint64
	count := 0
	for _, file := range zr.File {
		name := strings.TrimSuffix(file.Name, "/")
		if name == "" {
			continue
		}
		clean, err := cleanPackagePath(name)
		if err != nil || clean != name {
			return manifest, fmt.Errorf("插件包包含非法路径")
		}
		if entries[name] {
			return manifest, fmt.Errorf("插件包包含重复文件：%s", name)
		}
		entries[name] = true
		if file.FileInfo().Mode()&os.ModeSymlink != 0 {
			return manifest, fmt.Errorf("插件包不能包含符号链接")
		}
		if file.FileInfo().IsDir() {
			continue
		}
		count++
		if count > maxArchiveFiles {
			return manifest, fmt.Errorf("插件包文件数量过多")
		}
		total += file.UncompressedSize64
		if total > maxArchiveBytes {
			return manifest, fmt.Errorf("插件包解压后体积过大")
		}
		if name != "manifest.json" {
			continue
		}
		if file.UncompressedSize64 > maxManifestBytes {
			return manifest, fmt.Errorf("manifest.json 过大")
		}
		rc, err := file.Open()
		if err != nil {
			return manifest, fmt.Errorf("无法读取 manifest.json")
		}
		limited := io.LimitReader(rc, maxManifestBytes+1)
		raw, err := io.ReadAll(limited)
		_ = rc.Close()
		if err != nil || len(raw) > maxManifestBytes {
			return manifest, fmt.Errorf("无法读取 manifest.json")
		}
		if err := json.Unmarshal(raw, &manifest); err != nil {
			return manifest, fmt.Errorf("manifest.json 格式不合法")
		}
		foundManifest = true
	}
	if !foundManifest {
		return manifest, fmt.Errorf("插件包缺少 manifest.json")
	}
	if err := validateManifestFields(manifest); err != nil {
		return manifest, err
	}
	if manifest.Style != "" {
		if _, err := readPluginStyleFromZip(zr, manifest.Style); err != nil {
			return manifest, err
		}
	}
	if manifest.UI != "" && !entries[manifest.UI] {
		return manifest, fmt.Errorf("插件 UI 入口不存在：%s", manifest.UI)
	}
	if _, err := readPluginLogoFromZip(zr); err != nil {
		return manifest, err
	}
	for platform, executable := range manifest.Executables {
		if !entries[executable] {
			return manifest, fmt.Errorf("平台 %s 的可执行文件不存在：%s", platform, executable)
		}
	}
	return manifest, nil
}

func extractPackage(filename, target string, manifest Manifest) error {
	f, err := os.Open(filename)
	if err != nil {
		return fmt.Errorf("读取插件包失败")
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return fmt.Errorf("读取插件包失败")
	}
	zr, err := zip.NewReader(f, info.Size())
	if err != nil {
		return fmt.Errorf("插件包不是有效的 ZIP")
	}
	if _, err := validateArchive(zr); err != nil {
		return err
	}
	executables := make(map[string]bool)
	for _, executable := range manifest.Executables {
		executables[executable] = true
	}
	for _, file := range zr.File {
		name := strings.TrimSuffix(file.Name, "/")
		if name == "" {
			continue
		}
		dest := filepath.Join(target, filepath.FromSlash(name))
		if name == "manifest.json" || file.FileInfo().IsDir() {
			if file.FileInfo().IsDir() {
				if err := os.MkdirAll(dest, 0o700); err != nil {
					return fmt.Errorf("解压插件目录失败")
				}
				continue
			}
		}
		if err := os.MkdirAll(filepath.Dir(dest), 0o700); err != nil {
			return fmt.Errorf("解压插件目录失败")
		}
		rc, err := file.Open()
		if err != nil {
			return fmt.Errorf("读取插件包文件失败")
		}
		mode := os.FileMode(0o644)
		if executables[name] {
			mode = 0o755
		}
		out, err := os.OpenFile(dest, os.O_CREATE|os.O_EXCL|os.O_WRONLY, mode)
		if err != nil {
			_ = rc.Close()
			return fmt.Errorf("写入插件文件失败")
		}
		_, copyErr := io.Copy(out, io.LimitReader(rc, maxArchiveBytes+1))
		closeErr := out.Close()
		_ = rc.Close()
		if copyErr != nil || closeErr != nil {
			return fmt.Errorf("写入插件文件失败")
		}
	}
	return nil
}
