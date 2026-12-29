package plugin

import (
	"fmt"
	"path"
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"

	"litepan/internal/buildinfo"
)

const APIVersion = 1

var (
	manifestIDPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{1,63}$`)
	versionPattern    = regexp.MustCompile(`^[0-9]+\.[0-9]+(\.[0-9]+)?$`)
)

// 权限标签是插件可申请 scope 的完整白名单。
var permissionLabels = map[string]string{
	"accounts.read":          "读取网盘账号列表",
	"files.read":             "读取网盘文件列表和文件信息",
	"files.download-links":   "签发单文件临时下载链接（24 小时内持链接可下载）",
	"files.stream":           "读取网盘文件内容（支持 Range）",
	"files.upload":           "上传文件到网盘",
	"files.write":            "创建文件夹、重命名、移动和复制网盘文件",
	"files.delete":           "删除网盘文件或文件夹",
	"caches.invalidate":      "按宿主失效联动清理元数据缓存和 FUSE 读缓存",
	"databases.maintenance":  "清理数据库残留并按不透明计划压缩 SQLite 空闲页",
	"local-resources.read":   "读取受管的本地数据目录和占用事实",
	"local-resources.delete": "通过宿主复核删除受管的本地文件",
	"local-upload.read":      "读取从服务器上传的目录映射",
	"local-upload.write":     "修改从服务器上传的目录映射",
	"notifications.sink":     "接收宿主产生的通知事件",
	"playback.read":          "读取播放解析信息并执行受限的只读 HEAD / Range 请求",
}

type InputField struct {
	Key         string `json:"key"`
	Label       string `json:"label"`
	Type        string `json:"type"`
	Required    bool   `json:"required,omitempty"`
	Placeholder string `json:"placeholder,omitempty"`
	Default     string `json:"default,omitempty"`
	AccountKey  string `json:"account_key,omitempty"`
	FileFilter  string `json:"file_filter,omitempty"`
}

type Tool struct {
	ID             string       `json:"id"`
	Name           string       `json:"name"`
	Description    string       `json:"description,omitempty"`
	TimeoutSeconds int          `json:"timeout_seconds,omitempty"`
	Inputs         []InputField `json:"inputs,omitempty"`
	Hidden         bool         `json:"hidden,omitempty"` // 供宿主内部调用，不对用户展示
}

// VirtualSourceSpec 声明插件向虚拟媒体源驱动发布资源的入口。
type VirtualSourceSpec struct {
	Name        string `json:"name"`
	ListTool    string `json:"list_tool"`
	ResolveTool string `json:"resolve_tool"`
}

// NotificationSinkSpec 声明插件接收宿主通知事件的隐藏工具入口。
type NotificationSinkSpec struct {
	DeliverTool string `json:"deliver_tool"`
}

type FileAction struct {
	Tool       string   `json:"tool"`
	Name       string   `json:"name"`
	Files      bool     `json:"files,omitempty"`
	Folders    bool     `json:"folders,omitempty"`
	Multiple   bool     `json:"multiple,omitempty"`
	Extensions []string `json:"extensions,omitempty"`
}

type Manifest struct {
	ID               string                `json:"id"`
	Name             string                `json:"name"`
	Author           string                `json:"author,omitempty"`
	Version          string                `json:"version"`
	Description      string                `json:"description,omitempty"`
	Style            string                `json:"style,omitempty"`
	UI               string                `json:"ui,omitempty"`
	UIBare           bool                  `json:"ui_bare,omitempty"`
	UISize           string                `json:"ui_size,omitempty"`
	UIHideTitle      bool                  `json:"ui_hide_title,omitempty"`
	APIVersion       int                   `json:"api_version"`
	MinHostVersion   string                `json:"min_host_version,omitempty"`
	Permissions      []string              `json:"permissions,omitempty"`
	Executables      map[string]string     `json:"executables"`
	FileActions      []FileAction          `json:"file_actions,omitempty"`
	Tools            []Tool                `json:"tools"`
	VirtualSource    *VirtualSourceSpec    `json:"virtual_source,omitempty"`
	NotificationSink *NotificationSinkSpec `json:"notification_sink,omitempty"`
	// SupportsGlobalProxy 表示插件允许管理员选择使用宿主全局代理。
	SupportsGlobalProxy bool `json:"supports_global_proxy,omitempty"`
}

func PlatformKey(goos, goarch string) string {
	return goos + "-" + goarch
}

func CurrentPlatformKey() string {
	return PlatformKey(runtime.GOOS, runtime.GOARCH)
}

func SupportedScopes() []string {
	out := make([]string, 0, len(permissionLabels))
	for scope := range permissionLabels {
		out = append(out, scope)
	}
	sort.Strings(out)
	return out
}

func PermissionLabel(scope string) string {
	return permissionLabels[scope]
}

// ValidateManifest 在安装前收敛 manifest 的可信输入边界。
func ValidateManifest(manifest Manifest) error {
	if err := validateManifestFields(manifest); err != nil {
		return err
	}
	return checkCompatibility(manifest)
}

// 安装预览仍需展示不兼容插件的基本信息，启动时复用同一套宿主检查。
func checkCompatibility(manifest Manifest) error {
	if manifest.APIVersion != APIVersion {
		return fmt.Errorf("插件 API 版本为 %d，当前 LitePan 支持版本 %d", manifest.APIVersion, APIVersion)
	}
	if err := validateMinHostVersion(manifest.MinHostVersion, buildinfo.Version); err != nil {
		return err
	}
	if _, ok := manifest.Executables[CurrentPlatformKey()]; !ok {
		return fmt.Errorf("插件不支持当前平台（%s）", CurrentPlatformKey())
	}
	for _, scope := range manifest.Permissions {
		if _, ok := permissionLabels[scope]; !ok {
			return fmt.Errorf("未支持的权限：%s", scope)
		}
	}
	return nil
}

func validateManifestFields(manifest Manifest) error {
	if !manifestIDPattern.MatchString(manifest.ID) {
		return fmt.Errorf("插件 ID 不合法")
	}
	if strings.TrimSpace(manifest.Name) == "" || len([]rune(manifest.Name)) > 80 {
		return fmt.Errorf("插件名称不能为空且不能超过 80 个字符")
	}
	if len([]rune(manifest.Author)) > 80 {
		return fmt.Errorf("作者名称不能超过 80 个字符")
	}
	if _, ok := parseSemver(manifest.Version); !ok || len(manifest.Version) > 32 || !versionPattern.MatchString(manifest.Version) {
		return fmt.Errorf("插件版本号应为两段或三段数字，例如 1.0 或 1.0.1")
	}
	if manifest.Style != "" {
		cleaned, err := cleanPackagePath(manifest.Style)
		if err != nil || cleaned != manifest.Style || !strings.HasSuffix(strings.ToLower(manifest.Style), ".css") {
			return fmt.Errorf("插件样式必须是包内的 .css 文件路径")
		}
	}
	if manifest.UI != "" {
		cleaned, err := cleanPackagePath(manifest.UI)
		if err != nil || cleaned != manifest.UI || !strings.HasPrefix(manifest.UI, "ui/") || !strings.HasSuffix(strings.ToLower(manifest.UI), ".html") {
			return fmt.Errorf("插件 UI 入口必须是 ui/ 目录内的 .html 文件")
		}
	}
	if manifest.UISize != "" {
		switch manifest.UISize {
		case "sm", "md", "lg", "xl":
		default:
			return fmt.Errorf("ui_size 只能是 sm、md、lg 或 xl")
		}
	}
	seenScopes := make(map[string]bool)
	for _, scope := range manifest.Permissions {
		if seenScopes[scope] {
			return fmt.Errorf("权限重复：%s", scope)
		}
		seenScopes[scope] = true
	}
	if len(manifest.Executables) == 0 {
		return fmt.Errorf("缺少平台可执行文件声明")
	}
	for platform, executable := range manifest.Executables {
		if !platformKeyPattern.MatchString(platform) {
			return fmt.Errorf("平台声明不合法：%s", platform)
		}
		if _, err := cleanPackagePath(executable); err != nil {
			return fmt.Errorf("平台 %s 的可执行文件路径不合法", platform)
		}
	}
	if len(manifest.Tools) == 0 {
		return fmt.Errorf("插件至少需要声明一个工具")
	}
	seenTools := make(map[string]bool)
	for i := range manifest.Tools {
		tool := &manifest.Tools[i]
		if !manifestIDPattern.MatchString(tool.ID) {
			return fmt.Errorf("工具 ID 不合法：%s", tool.ID)
		}
		if seenTools[tool.ID] {
			return fmt.Errorf("工具 ID 重复：%s", tool.ID)
		}
		seenTools[tool.ID] = true
		if strings.TrimSpace(tool.Name) == "" {
			return fmt.Errorf("工具名称不能为空")
		}
		if tool.TimeoutSeconds == 0 {
			tool.TimeoutSeconds = 30
		}
		if tool.TimeoutSeconds < 1 || tool.TimeoutSeconds > 120 {
			return fmt.Errorf("工具 %s 的超时时间必须在 1–120 秒之间", tool.ID)
		}
		seenInputs := make(map[string]bool)
		accountFields := make(map[string]bool)
		for _, field := range tool.Inputs {
			if !compactKeyPattern.MatchString(field.Key) || seenInputs[field.Key] {
				return fmt.Errorf("工具 %s 的输入字段不合法：%s", tool.ID, field.Key)
			}
			seenInputs[field.Key] = true
			if strings.TrimSpace(field.Label) == "" {
				return fmt.Errorf("工具 %s 的输入字段缺少名称：%s", tool.ID, field.Key)
			}
			if field.Type != "account" && field.Type != "file" && field.Type != "text" {
				return fmt.Errorf("工具 %s 的输入字段类型不支持：%s", tool.ID, field.Type)
			}
			if field.FileFilter != "" {
				if field.Type != "file" {
					return fmt.Errorf("工具 %s 只有文件输入可以使用 file_filter：%s", tool.ID, field.Key)
				}
				if field.FileFilter != "media" {
					return fmt.Errorf("工具 %s 的 file_filter 不支持：%s", tool.ID, field.FileFilter)
				}
			}
			if field.Type == "account" {
				accountFields[field.Key] = true
			}
		}
		for _, field := range tool.Inputs {
			if field.Type == "file" && field.AccountKey != "" && !accountFields[field.AccountKey] {
				return fmt.Errorf("工具 %s 的文件字段引用了不存在的账号字段：%s", tool.ID, field.AccountKey)
			}
		}
	}
	if seenScopes["files.download-links"] && !seenScopes["files.read"] {
		return fmt.Errorf("签发下载链接需要 files.read 权限")
	}
	for _, action := range manifest.FileActions {
		if manifest.UI == "" || !seenScopes["files.read"] {
			return fmt.Errorf("文件菜单需要插件 UI 和 files.read 权限")
		}
		if !seenTools[action.Tool] || strings.TrimSpace(action.Name) == "" || (!action.Files && !action.Folders) {
			return fmt.Errorf("文件菜单需指定已声明的工具、名称和适用对象")
		}
	}
	if vs := manifest.VirtualSource; vs != nil {
		name := strings.TrimSpace(vs.Name)
		if name == "" || name != vs.Name || len([]rune(name)) > 120 || name == "." || name == ".." ||
			strings.ContainsAny(name, "/\\\x00") {
			return fmt.Errorf("虚拟源目录名不合法：%s", vs.Name)
		}
		if vs.ListTool == "" || vs.ResolveTool == "" {
			return fmt.Errorf("虚拟源缺少 list_tool 或 resolve_tool")
		}
		if vs.ListTool == vs.ResolveTool {
			return fmt.Errorf("虚拟源 list_tool 与 resolve_tool 不能相同")
		}
		for _, toolID := range []string{vs.ListTool, vs.ResolveTool} {
			if !seenTools[toolID] {
				return fmt.Errorf("虚拟源引用了不存在的工具：%s", toolID)
			}
		}
	}
	if sink := manifest.NotificationSink; sink != nil {
		if !seenScopes["notifications.sink"] {
			return fmt.Errorf("声明 notification_sink 必须同时申请 notifications.sink 权限")
		}
		if strings.TrimSpace(sink.DeliverTool) == "" {
			return fmt.Errorf("notification_sink 缺少 deliver_tool")
		}
		if !seenTools[sink.DeliverTool] {
			return fmt.Errorf("notification_sink 引用了不存在的工具：%s", sink.DeliverTool)
		}
	}
	return nil
}

type parsedSemver struct {
	nums [3]int
	pre  string
}

func parseSemver(raw string) (parsedSemver, bool) {
	s := strings.TrimPrefix(strings.TrimSpace(raw), "v")
	if s == "" {
		return parsedSemver{}, false
	}
	if core, _, ok := strings.Cut(s, "+"); ok {
		s = core
	}
	var pre string
	if core, p, ok := strings.Cut(s, "-"); ok {
		s, pre = core, p
	}
	parts := strings.Split(s, ".")
	if len(parts) < 2 || len(parts) > 3 {
		return parsedSemver{}, false
	}
	var nums [3]int
	for i, part := range parts {
		n, err := strconv.Atoi(part)
		if err != nil || n < 0 {
			return parsedSemver{}, false
		}
		nums[i] = n
	}
	return parsedSemver{nums: nums, pre: pre}, true
}

func compareSemver(a, b parsedSemver) int {
	for i := 0; i < 3; i++ {
		if a.nums[i] != b.nums[i] {
			if a.nums[i] < b.nums[i] {
				return -1
			}
			return 1
		}
	}
	if a.pre == b.pre {
		return 0
	}
	// 无预发布标签的正式版高于同号预发布版。
	if a.pre == "" {
		return 1
	}
	if b.pre == "" {
		return -1
	}
	return strings.Compare(a.pre, b.pre)
}

func validateMinHostVersion(required, host string) error {
	required = strings.TrimSpace(required)
	if required == "" {
		return nil
	}
	reqVer, ok := parseSemver(required)
	if !ok {
		return fmt.Errorf("min_host_version 格式不合法：%s", required)
	}
	hostVer, ok := parseSemver(host)
	if !ok {
		// 本地开发构建（如 dev）不做版本拦截。
		return nil
	}
	if compareSemver(hostVer, reqVer) < 0 {
		return fmt.Errorf("该插件需要 LitePan %s 及以上版本（当前版本 %s），请先升级主程序", required, host)
	}
	return nil
}

var platformKeyPattern = regexp.MustCompile(`^[a-z0-9]+-[a-z0-9]+$`)
var compactKeyPattern = regexp.MustCompile(`^[a-z][a-z0-9_]{0,31}$`)

func cleanPackagePath(name string) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" || strings.ContainsRune(name, 0) || strings.HasPrefix(name, "/") || strings.Contains(name, "\\") {
		return "", fmt.Errorf("非法相对路径")
	}
	cleaned := path.Clean(name)
	if cleaned == "." || cleaned == ".." || strings.HasPrefix(cleaned, "../") || cleaned != name {
		return "", fmt.Errorf("非法相对路径")
	}
	return cleaned, nil
}
