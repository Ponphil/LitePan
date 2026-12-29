package plugin

import (
	"fmt"
	"os"
	"path"
	"path/filepath"
	"strings"

	"litepan/internal/domain"
)

// UISessionToken 让管理员页面用该插件自己的权限调用 Open API，token 不下发给插件页面。
func (s *Service) UISessionToken(pluginID string) (string, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	record, ok := s.installs[pluginID]
	if !ok {
		return "", domain.Errorf(domain.CodeNotFound, "插件不存在")
	}
	if record.Manifest.UI == "" {
		return "", domain.Errorf(domain.CodeValidation, "该插件没有自定义界面")
	}
	if err := s.checkAccess(record); err != nil {
		return "", err
	}
	return record.Token, nil
}

// UIFile 只允许读取 manifest.ui 所在 ui/ 目录里的普通文件。
func (s *Service) UIFile(pluginID, relative string) ([]byte, error) {
	s.mu.RLock()
	record, ok := s.installs[pluginID]
	if !ok || record.Manifest.UI == "" {
		s.mu.RUnlock()
		return nil, domain.Errorf(domain.CodeNotFound, "插件界面不存在")
	}
	if err := s.checkAccess(record); err != nil {
		s.mu.RUnlock()
		return nil, err
	}
	manifestUI := record.Manifest.UI
	version := record.Manifest.Version
	s.mu.RUnlock()

	if relative == "" {
		relative = manifestUI
	}
	cleaned, err := cleanPackagePath(relative)
	if err != nil || cleaned != relative {
		return nil, domain.Errorf(domain.CodeValidation, "插件界面路径不合法")
	}
	uiDir := path.Dir(manifestUI)
	if cleaned != manifestUI && !strings.HasPrefix(cleaned, uiDir+"/") {
		return nil, domain.Errorf(domain.CodeNotFound, "插件界面文件不存在")
	}
	full := filepath.Join(s.root, pluginID, version, filepath.FromSlash(cleaned))
	info, err := os.Lstat(full)
	if err != nil || !info.Mode().IsRegular() || info.Mode()&os.ModeSymlink != 0 {
		return nil, domain.Errorf(domain.CodeNotFound, "插件界面文件不存在")
	}
	raw, err := os.ReadFile(full)
	if err != nil {
		return nil, fmt.Errorf("读取插件界面文件失败：%w", err)
	}
	return raw, nil
}
