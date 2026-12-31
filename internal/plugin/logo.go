package plugin

import (
	"archive/zip"
	"bytes"
	"encoding/base64"
	"errors"
	"fmt"
	"image/png"
	"io"
	"os"
	"path/filepath"
	"strings"

	"litepan/internal/domain"
)

const (
	pluginLogoName      = "logo.png"
	pluginLogoPrefix    = "data:image/png;base64,"
	maxPluginLogoBytes  = 256 << 10
	maxPluginLogoPixels = 2048
)

func pluginLogoDataURL(raw []byte) (string, error) {
	if len(raw) == 0 {
		return "", fmt.Errorf("logo.png 不能为空")
	}
	if len(raw) > maxPluginLogoBytes {
		return "", fmt.Errorf("logo.png 不能超过 256 KiB")
	}
	cfg, err := png.DecodeConfig(bytes.NewReader(raw))
	if err != nil || cfg.Width <= 0 || cfg.Height <= 0 {
		return "", fmt.Errorf("logo.png 不是有效的 PNG")
	}
	if cfg.Width > maxPluginLogoPixels || cfg.Height > maxPluginLogoPixels {
		return "", fmt.Errorf("logo.png 尺寸不能超过 2048 像素")
	}
	return pluginLogoPrefix + base64.StdEncoding.EncodeToString(raw), nil
}

// 管理页也要显示已停用或不兼容的插件，只读取安装时校验过的图标。
func (s *Service) Logo(id, version string) ([]byte, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	record := s.installs[id]
	if record == nil || record.Manifest.Version != version || record.Logo == "" {
		return nil, domain.Errorf(domain.CodeNotFound, "插件图标不存在")
	}
	data, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(record.Logo, pluginLogoPrefix))
	if err != nil {
		return nil, domain.Wrap(domain.CodeInternal, err)
	}
	return data, nil
}

func readPluginLogoFromZip(zr *zip.Reader) (string, error) {
	for _, file := range zr.File {
		if strings.TrimSuffix(file.Name, "/") != pluginLogoName {
			continue
		}
		if file.FileInfo().IsDir() {
			break
		}
		if file.UncompressedSize64 > maxPluginLogoBytes {
			return "", fmt.Errorf("logo.png 不能超过 256 KiB")
		}
		rc, err := file.Open()
		if err != nil {
			return "", fmt.Errorf("无法读取 logo.png")
		}
		raw, readErr := io.ReadAll(io.LimitReader(rc, maxPluginLogoBytes+1))
		_ = rc.Close()
		if readErr != nil || len(raw) > maxPluginLogoBytes {
			return "", fmt.Errorf("logo.png 不能超过 256 KiB")
		}
		return pluginLogoDataURL(raw)
	}
	return "", nil
}

func readPluginLogoFromZipFile(filename string) (string, error) {
	f, err := os.Open(filename)
	if err != nil {
		return "", fmt.Errorf("读取插件包失败")
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return "", fmt.Errorf("读取插件包失败")
	}
	zr, err := zip.NewReader(f, info.Size())
	if err != nil {
		return "", fmt.Errorf("插件包不是有效的 ZIP")
	}
	return readPluginLogoFromZip(zr)
}

func readPluginLogoFromDir(dir string) (string, error) {
	raw, err := os.ReadFile(filepath.Join(dir, pluginLogoName))
	if errors.Is(err, os.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("无法读取 logo.png")
	}
	return pluginLogoDataURL(raw)
}
