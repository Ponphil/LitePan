package api

import (
	"net/http"
	"strings"

	"litepan/internal/cache"
	"litepan/internal/domain"
	"litepan/internal/outboundproxy"
	"litepan/internal/settings"
)

func (h *Handler) getSettings(w http.ResponseWriter, r *http.Request) {
	if h.settings == nil {
		writeOK(w, map[string]any{"categories": nil, "items": nil})
		return
	}
	// include_hidden=1：连带返回 Hidden 键（界面偏好等），敏感值仍打码。
	if r.URL.Query().Get("include_hidden") == "1" {
		writeOK(w, h.settings.SnapshotAll())
		return
	}
	writeOK(w, h.settings.Snapshot())
}

func (h *Handler) updateSettings(w http.ResponseWriter, r *http.Request) {
	var in map[string]string
	if err := decodeJSON(r, &in); err != nil {
		writeErr(w, err)
		return
	}
	var previousActiveRefresh bool
	if _, ok := in[settings.KeyAuthActiveRefresh]; ok && h.settings != nil {
		previousActiveRefresh = h.settings.Bool(settings.KeyAuthActiveRefresh)
	}
	if err := h.settings.Update(r.Context(), in); err != nil {
		writeErr(w, err)
		return
	}
	if h.adminAuth != nil {
		h.adminAuth.InvalidateConfigCache()
	}
	if h.logs != nil {
		if lv, ok := in[settings.KeyLogLevel]; ok {
			h.logs.SetLevel(lv)
		}
		if _, ok := in[settings.KeyLogRetentionDays]; ok && h.settings != nil {
			days := h.settings.Int(settings.KeyLogRetentionDays)
			h.logs.SetRetentionDays(days)
			if _, err := h.logs.CleanupOldLogs(days); err != nil {
				writeErr(w, err)
				return
			}
		}
	}
	if _, ok := in[settings.KeyAuthActiveRefresh]; ok && h.authSched != nil && h.settings != nil {
		h.authSched.SetActiveRefreshEnabled(
			h.settings.Bool(settings.KeyAuthActiveRefresh),
			previousActiveRefresh,
		)
	}
	if _, ok := in[settings.KeyWebDAVCacheEnabled]; ok && h.cache != nil {
		cache.InvalidateAllWebDAVCaches(h.cache)
	}
	if h.onSettingsUpdated != nil {
		h.onSettingsUpdated(in)
	}
	if fnosSettingsTouched(in) && h.fnosProxy != nil {
		if err := h.fnosProxy.Sync(r.Context()); err != nil {
			writeErr(w, err)
			return
		}
	}
	h.applyTaskRuntimeFromSettings(r.Context(), in)
	writeOK(w, h.settings.Snapshot())
}

type testGlobalProxyRequest struct {
	URL      string `json:"url"`
	Username string `json:"username"`
	Password string `json:"password"`
}

func (h *Handler) testGlobalProxy(w http.ResponseWriter, r *http.Request) {
	if h.settings == nil {
		writeErr(w, domain.Errorf(domain.CodeNotImplement, "设置服务不可用"))
		return
	}
	var req testGlobalProxyRequest
	if err := decodeJSON(r, &req); err != nil {
		writeErr(w, err)
		return
	}
	proxyURL := strings.TrimSpace(req.URL)
	if proxyURL == "" {
		writeErr(w, domain.Errorf(domain.CodeValidation, "请先填写代理地址"))
		return
	}
	if err := outboundproxy.ValidateURL(proxyURL); err != nil {
		writeErr(w, domain.Errorf(domain.CodeValidation, "%v", err))
		return
	}
	password := strings.TrimSpace(req.Password)
	if password == "******" {
		var err error
		password, err = h.settings.SavedProxyPassword(proxyURL)
		if err != nil {
			writeErr(w, err)
			return
		}
	}
	result := outboundproxy.Probe(r.Context(), outboundproxy.Config{
		Enabled:  true,
		URL:      proxyURL,
		Username: strings.TrimSpace(req.Username),
		Password: password,
	}, outboundproxy.DefaultProbeTarget)
	writeOK(w, result)
}
