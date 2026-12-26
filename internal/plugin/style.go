package plugin

import (
	"archive/zip"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

const maxPluginStyleBytes = 32 << 10

// validatePluginStyle 只允许局部徽章样式，禁止外部请求与会破坏 @scope 包裹的写法。
func validatePluginStyle(css string) error {
	if strings.TrimSpace(css) == "" {
		return fmt.Errorf("插件样式文件不能为空")
	}
	if len(css) > maxPluginStyleBytes {
		return fmt.Errorf("插件样式文件不能超过 32 KiB")
	}
	lower := strings.ToLower(css)
	if strings.Contains(lower, "@import") || strings.Contains(lower, "url(") || strings.Contains(lower, "</style") {
		return fmt.Errorf("插件样式包含不支持的写法")
	}
	if !cssBracesBalanced(css) {
		return fmt.Errorf("插件样式括号不匹配")
	}
	return nil
}

func cssBracesBalanced(css string) bool {
	depth := 0
	var quote byte
	for i := 0; i < len(css); i++ {
		c := css[i]
		if quote != 0 {
			switch c {
			case '\\':
				i++
			case quote:
				quote = 0
			}
			continue
		}
		if c == '"' || c == '\'' {
			quote = c
			continue
		}
		if c == '/' && i+1 < len(css) && css[i+1] == '*' {
			end := strings.Index(css[i+2:], "*/")
			if end < 0 {
				return false
			}
			i += end + 2
			continue
		}
		switch c {
		case '{':
			depth++
		case '}':
			depth--
			if depth < 0 {
				return false
			}
		}
	}
	return depth == 0 && quote == 0
}

func readPluginStyleFromZip(zr *zip.Reader, name string) (string, error) {
	for _, file := range zr.File {
		if strings.TrimSuffix(file.Name, "/") != name {
			continue
		}
		if file.FileInfo().IsDir() {
			break
		}
		if file.UncompressedSize64 > maxPluginStyleBytes {
			return "", fmt.Errorf("插件样式文件不能超过 32 KiB")
		}
		rc, err := file.Open()
		if err != nil {
			return "", fmt.Errorf("无法读取插件样式文件")
		}
		raw, readErr := io.ReadAll(io.LimitReader(rc, maxPluginStyleBytes+1))
		_ = rc.Close()
		if readErr != nil || len(raw) > maxPluginStyleBytes {
			return "", fmt.Errorf("插件样式文件不能超过 32 KiB")
		}
		css := string(raw)
		if err := validatePluginStyle(css); err != nil {
			return "", err
		}
		return css, nil
	}
	return "", fmt.Errorf("插件样式文件不存在：%s", name)
}

func readPluginStyleFromDir(dir, name string) (string, error) {
	raw, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(name)))
	if err != nil {
		return "", fmt.Errorf("插件样式文件不存在：%s", name)
	}
	css := string(raw)
	if err := validatePluginStyle(css); err != nil {
		return "", err
	}
	return css, nil
}
