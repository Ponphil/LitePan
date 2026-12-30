package mediaorganize

import (
	"net/http"
	"net/url"
	"strconv"
	"strings"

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

// TMDBProxyFunc 供目录整理和 STRM 刮削共用。关闭时沿用宿主的网络环境。
func TMDBProxyFunc(svc *settings.Service) func(*http.Request) (*url.URL, error) {
	if svc == nil || !svc.Bool(settings.KeyMOUseGlobalProxy) {
		return nil
	}
	return svc.OutboundProxy().ProxyFunc()
}
