package mediaorganize

import (
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"litepan/internal/outboundproxy"
	"litepan/internal/settings"
)

func CfgAccountID(cfg map[string]any) int64 {
	raw := strings.TrimSpace(stringFromAny(cfg["account_id"]))
	if raw == "" {
		return 0
	}
	id, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || id <= 0 {
		return 0
	}
	return id
}

func PlannerSettings(svc *settings.Service) map[string]any {
	out := make(map[string]any, len(moSettingFieldToKey))
	if svc != nil {
		for _, key := range moSettingFieldToKey {
			out[key] = organizeSetting(svc, key)
		}
	}
	return out
}

func PlannerTMDBAPIKey(plannerSettings map[string]any) string {
	return strings.TrimSpace(stringFromAny(plannerSettings["mo_tmdb_api_key"]))
}

func PlannerTMDBLanguage(plannerSettings map[string]any) string {
	if lang := strings.TrimSpace(stringFromAny(plannerSettings["mo_tmdb_language"])); lang != "" {
		return lang
	}
	return "zh-CN"
}

// PlannerTMDBAPIHost 返回 TMDB API 反代主域名，未配置返回空。
func PlannerTMDBAPIHost(plannerSettings map[string]any) string {
	return strings.TrimSpace(stringFromAny(plannerSettings["mo_tmdb_api_host"]))
}

// PlannerTMDBImageHost 返回 TMDB 图片反代主域名（未配置返回空，由 tmdb.Client 回落官方默认）。
func PlannerTMDBImageHost(plannerSettings map[string]any) string {
	return strings.TrimSpace(stringFromAny(plannerSettings["mo_tmdb_image_host"]))
}

// TMDBProxyConfig 返回 TMDB 当前使用的全局代理配置；目录整理和 STRM 刮削共用
// 全局代理配置与同一个 TMDB 开关，两个功能不再各自维护代理。
func TMDBProxyConfig(svc *settings.Service) outboundproxy.Config {
	if svc == nil {
		return outboundproxy.Config{}
	}
	cfg := svc.OutboundProxy()
	cfg.Enabled = cfg.Enabled && svc.Bool(settings.KeyMOUseGlobalProxy)
	return cfg
}

// TMDBProxyFunc 为 TMDB 客户端构造代理函数；未开启或被绕过时返回 nil。
func TMDBProxyFunc(svc *settings.Service) func(*http.Request) (*url.URL, error) {
	return TMDBProxyConfig(svc).ProxyFunc()
}
