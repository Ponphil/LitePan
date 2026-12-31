package adminauth

import (
	"context"
	"encoding/json"
	"strings"
	"unicode/utf8"

	"litepan/internal/domain"
)

const KeyAdminMenuConfig = "admin_menu_config"

const adminMenuConfigVersion = 1

var adminMenuPageKeys = map[string]struct{}{
	"dashboard":      {},
	"accounts":       {},
	"settings":       {},
	"tasks":          {},
	"tools":          {},
	"cross-transfer": {},
	"share":          {},
}

// 这两个页面不允许隐藏：存储管理是核心入口，系统设置涉及强制改密和恢复入口。
var adminMenuLockedVisibleKeys = map[string]struct{}{
	"accounts": {},
	"settings": {},
}

type MenuPageOverride struct {
	Label  *string `json:"label,omitempty"`
	Hidden *bool   `json:"hidden,omitempty"`
	Order  *int    `json:"order,omitempty"`
}

type MenuAppearance struct {
	Selection string `json:"selection,omitempty"`
	Size      string `json:"size,omitempty"`
}

type MenuConfig struct {
	HideStrmScrape bool                        `json:"hide_strm_scrape,omitempty"`
	Appearance     *MenuAppearance             `json:"appearance,omitempty"`
	Version        int                         `json:"version"`
	Pages          map[string]MenuPageOverride `json:"pages"`
}

func emptyMenuConfig() MenuConfig {
	return MenuConfig{Version: adminMenuConfigVersion, Pages: map[string]MenuPageOverride{}}
}

// GetMenuConfig 返回已保存的全局菜单覆盖配置。空配置或旧版本损坏时回退为空配置，
// 前端会使用代码里的默认菜单，避免坏配置把后台锁死。
func (s *Service) GetMenuConfig(ctx context.Context) (MenuConfig, error) {
	value, _, err := s.configValue(ctx, KeyAdminMenuConfig)
	if err != nil {
		return MenuConfig{}, domain.Wrap(domain.CodeInternal, err)
	}
	raw := strings.TrimSpace(value)
	if raw == "" {
		return emptyMenuConfig(), nil
	}
	var cfg MenuConfig
	if err := json.Unmarshal([]byte(raw), &cfg); err != nil {
		s.log.Warn("ignore invalid admin menu config", "error", err)
		return emptyMenuConfig(), nil
	}
	normalized, err := normalizeMenuConfig(cfg)
	if err != nil {
		s.log.Warn("ignore invalid admin menu config", "error", err)
		return emptyMenuConfig(), nil
	}
	return normalized, nil
}

// UpdateMenuConfig 校验并保存菜单覆盖配置，返回清洗后的最终配置。
func (s *Service) UpdateMenuConfig(ctx context.Context, cfg MenuConfig) (MenuConfig, error) {
	normalized, err := normalizeMenuConfig(cfg)
	if err != nil {
		return MenuConfig{}, err
	}
	data, err := json.Marshal(normalized)
	if err != nil {
		return MenuConfig{}, domain.Wrap(domain.CodeInternal, err)
	}
	if err := s.setConfig(ctx, KeyAdminMenuConfig, string(data)); err != nil {
		return MenuConfig{}, domain.Wrap(domain.CodeInternal, err)
	}
	return normalized, nil
}

func normalizeMenuConfig(cfg MenuConfig) (MenuConfig, error) {
	if cfg.Version != adminMenuConfigVersion {
		return MenuConfig{}, domain.Errorf(domain.CodeValidation, "菜单配置版本不受支持")
	}
	normalized := emptyMenuConfig()
	normalized.HideStrmScrape = cfg.HideStrmScrape
	if cfg.Appearance != nil {
		appearance := *cfg.Appearance
		switch appearance.Selection {
		case "", "cut-owl":
			appearance.Selection = ""
		case "rounded":
		default:
			return MenuConfig{}, domain.Errorf(domain.CodeValidation, "侧栏选中样式无效")
		}
		switch appearance.Size {
		case "", "standard":
			appearance.Size = ""
		case "small", "large":
		default:
			return MenuConfig{}, domain.Errorf(domain.CodeValidation, "侧栏大小无效")
		}
		if appearance != (MenuAppearance{}) {
			normalized.Appearance = &appearance
		}
	}
	for key, page := range cfg.Pages {
		if _, ok := adminMenuPageKeys[key]; !ok {
			return MenuConfig{}, domain.Errorf(domain.CodeValidation, "菜单页面不存在：%s", key)
		}
		if page.Label != nil {
			label := strings.TrimSpace(*page.Label)
			if label == "" {
				return MenuConfig{}, domain.Errorf(domain.CodeValidation, "菜单名称不能为空")
			}
			if utf8.RuneCountInString(label) > 6 {
				return MenuConfig{}, domain.Errorf(domain.CodeValidation, "菜单名称不能超过6个字")
			}
			if strings.ContainsAny(label, "\r\n\t") {
				return MenuConfig{}, domain.Errorf(domain.CodeValidation, "菜单名称不能包含换行或制表符")
			}
			page.Label = &label
		}
		if page.Hidden != nil && *page.Hidden {
			if _, locked := adminMenuLockedVisibleKeys[key]; locked {
				return MenuConfig{}, domain.Errorf(domain.CodeValidation, "该菜单不允许隐藏：%s", key)
			}
		}
		if page.Order != nil && (*page.Order < 0 || *page.Order > 10000) {
			return MenuConfig{}, domain.Errorf(domain.CodeValidation, "菜单排序值超出范围")
		}
		if page.Label == nil && page.Hidden == nil && page.Order == nil {
			continue
		}
		normalized.Pages[key] = page
	}
	return normalized, nil
}
