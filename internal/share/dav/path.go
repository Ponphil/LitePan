package dav

import (
	"path"
	"strings"
)

type ParsedPath struct {
	AccountName string
	RelParts    []string
}

// HTTP 层已经解码了 URL.Path，再次解码会把文件名中的字面量 %20 当成空格。
func ParseWebDAVPath(raw string) ParsedPath {
	cleaned := path.Clean("/" + raw)
	if cleaned == "/" {
		return ParsedPath{}
	}
	account, rel, _ := strings.Cut(cleaned[1:], "/")
	parsed := ParsedPath{AccountName: account}
	if rel != "" {
		parsed.RelParts = strings.Split(rel, "/")
	}
	return parsed
}

func isMacOSMetadataPath(parts []string) bool {
	if len(parts) == 0 {
		return false
	}
	name := parts[len(parts)-1]
	if name == ".DS_Store" || strings.HasPrefix(name, "._") {
		return true
	}
	for _, p := range parts {
		switch p {
		case ".TemporaryItems", ".Trashes", ".Spotlight-V100", ".fseventsd":
			return true
		}
	}
	return false
}

// stripWebDAVStagingSuffix 去掉 WebDAV 原子上传临时后缀（如 file.img.~#0）。
func stripWebDAVStagingSuffix(name string) (canonical string, staging bool) {
	idx := strings.LastIndex(name, ".~#")
	if idx < 0 {
		return name, false
	}
	suffix := name[idx+3:]
	if suffix == "" {
		return name, false
	}
	for _, c := range suffix {
		if c < '0' || c > '9' {
			return name, false
		}
	}
	return name[:idx], true
}

func isStagingMoveToCanonical(src, dst []string) bool {
	if len(src) == 0 || len(dst) == 0 || len(src) != len(dst) {
		return false
	}
	for i := 0; i < len(src)-1; i++ {
		if src[i] != dst[i] {
			return false
		}
	}
	canonical, staging := stripWebDAVStagingSuffix(src[len(src)-1])
	return staging && canonical == dst[len(dst)-1]
}
