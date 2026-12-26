package domain

import (
	"net/http"
	"strings"
	"unicode/utf8"
)

// VirtualSourceInfo 是插件声明的只读媒体命名空间。
type VirtualSourceInfo struct {
	PluginID string
	Name     string
}

// VirtualEntry 是插件返回的一个虚拟目录或文件条目。
type VirtualEntry struct {
	Name  string
	IsDir bool
	Size  int64
}

// VirtualStream 是插件按需解析出的播放地址。
type VirtualStream struct {
	URL     string
	Mode    DownloadMode
	Headers http.Header
}

// ValidVirtualPath 判断虚拟源相对路径是否安全；allowEmpty 表示允许空路径（来源根目录）。
func ValidVirtualPath(p string, allowEmpty bool) bool {
	if p == "" {
		return allowEmpty
	}
	if !utf8.ValidString(p) || strings.HasPrefix(p, "/") || strings.HasSuffix(p, "/") || strings.ContainsRune(p, 0) {
		return false
	}
	for _, part := range strings.Split(p, "/") {
		if part == "" || part == "." || part == ".." || strings.Contains(part, "\\") {
			return false
		}
	}
	return true
}

// ValidVirtualEntryName 判断虚拟源返回的单个条目名是否安全。
func ValidVirtualEntryName(name string) bool {
	return name != "" && strings.TrimSpace(name) == name && name != "." && name != ".." &&
		utf8.RuneCountInString(name) <= 200 && !strings.ContainsAny(name, "/\\\x00") && utf8.ValidString(name)
}
