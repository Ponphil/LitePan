package api

import (
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"

	"litepan/internal/domain"
	"litepan/internal/plugin"
)

type pluginGlobalProxyState struct {
	Supported        bool `json:"supported"`
	UseGlobalProxy   bool `json:"use_global_proxy"`
	GlobalProxyReady bool `json:"global_proxy_ready"`
}

func (h *Handler) pluginGlobalProxyResponse(supported, enabled bool) pluginGlobalProxyState {
	ready := false
	if h.settings != nil {
		ready = h.settings.OutboundProxy().Ready()
	}
	return pluginGlobalProxyState{Supported: supported, UseGlobalProxy: enabled, GlobalProxyReady: ready}
}

func (h *Handler) getPluginGlobalProxy(w http.ResponseWriter, r *http.Request) {
	if h.plugins == nil {
		writeErr(w, domain.Errorf(domain.CodeNotImplement, "插件服务不可用"))
		return
	}
	supported, enabled, err := h.plugins.GlobalProxyState(chi.URLParam(r, "id"))
	if err != nil {
		writeErr(w, err)
		return
	}
	writeOK(w, h.pluginGlobalProxyResponse(supported, enabled))
}

type setPluginGlobalProxyRequest struct {
	Enabled *bool `json:"enabled"`
}

func (h *Handler) setPluginGlobalProxy(w http.ResponseWriter, r *http.Request) {
	if h.plugins == nil {
		writeErr(w, domain.Errorf(domain.CodeNotImplement, "插件服务不可用"))
		return
	}
	var req setPluginGlobalProxyRequest
	if err := decodeJSON(r, &req); err != nil {
		writeErr(w, err)
		return
	}
	if req.Enabled == nil {
		writeErr(w, domain.Errorf(domain.CodeValidation, "缺少 enabled"))
		return
	}
	view, err := h.plugins.SetUseGlobalProxy(chi.URLParam(r, "id"), *req.Enabled)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeOK(w, h.pluginGlobalProxyResponse(view.SupportsGlobalProxy, view.UseGlobalProxy))
}

type pluginListResponse struct {
	Plugins         []plugin.View     `json:"plugins"`
	Platform        string            `json:"platform"`
	SupportedScopes []string          `json:"supported_scopes"`
	Permissions     map[string]string `json:"permissions"`
}

func (h *Handler) listPlugins(w http.ResponseWriter, r *http.Request) {
	if h.plugins == nil {
		writeErr(w, domain.Errorf(domain.CodeNotImplement, "插件服务不可用"))
		return
	}
	plugins := h.plugins.List()
	if r.URL.Query().Get("file_actions") == "1" {
		available := plugins[:0]
		for _, p := range plugins {
			if p.Enabled && p.Incompatible == "" && len(p.FileActions) > 0 {
				p.Logo, p.Style = "", ""
				available = append(available, p)
			}
		}
		writeOK(w, available)
		return
	}
	permissions := make(map[string]string)
	for _, scope := range plugin.SupportedScopes() {
		permissions[scope] = plugin.PermissionLabel(scope)
	}
	writeOK(w, pluginListResponse{
		Plugins:         plugins,
		Platform:        plugin.CurrentPlatformKey(),
		SupportedScopes: plugin.SupportedScopes(),
		Permissions:     permissions,
	})
}

func (h *Handler) inspectPluginPackage(w http.ResponseWriter, r *http.Request) {
	if h.plugins == nil {
		writeErr(w, domain.Errorf(domain.CodeNotImplement, "插件服务不可用"))
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, plugin.MaxPackageBytes+(1<<20))
	if err := r.ParseMultipartForm(plugin.MaxPackageBytes); err != nil {
		writeErr(w, domain.Errorf(domain.CodeValidation, "读取插件包失败，请确认文件不超过 %d MB", plugin.MaxPackageBytes>>20))
		return
	}
	if r.MultipartForm != nil {
		defer func() { _ = r.MultipartForm.RemoveAll() }()
	}
	file, header, err := r.FormFile("file")
	if err != nil {
		writeErr(w, domain.Errorf(domain.CodeValidation, "缺少插件包文件"))
		return
	}
	defer file.Close()
	if header != nil && !strings.HasSuffix(strings.ToLower(header.Filename), ".lpp") {
		writeErr(w, domain.Errorf(domain.CodeValidation, "插件包必须使用 .lpp 后缀"))
		return
	}
	staged, err := h.plugins.Stage(file)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeOK(w, staged)
}

type installPluginRequest struct {
	UploadID string `json:"upload_id"`
}

func (h *Handler) installPlugin(w http.ResponseWriter, r *http.Request) {
	if h.plugins == nil {
		writeErr(w, domain.Errorf(domain.CodeNotImplement, "插件服务不可用"))
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
	var req installPluginRequest
	if err := decodeJSON(r, &req); err != nil {
		writeErr(w, err)
		return
	}
	view, err := h.plugins.InstallStaged(req.UploadID)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeOK(w, view)
}

func (h *Handler) togglePlugin(w http.ResponseWriter, r *http.Request) {
	if h.plugins == nil {
		writeErr(w, domain.Errorf(domain.CodeNotImplement, "插件服务不可用"))
		return
	}
	view, err := h.plugins.Toggle(chi.URLParam(r, "id"))
	if err != nil {
		writeErr(w, err)
		return
	}
	writeOK(w, view)
}

func (h *Handler) uninstallPlugin(w http.ResponseWriter, r *http.Request) {
	if h.plugins == nil {
		writeErr(w, domain.Errorf(domain.CodeNotImplement, "插件服务不可用"))
		return
	}
	id := chi.URLParam(r, "id")
	if err := h.plugins.Uninstall(id, r.URL.Query().Get("delete_data") == "true"); err != nil {
		writeErr(w, err)
		return
	}
	writeOK(w, map[string]any{"id": id})
}

type runPluginToolRequest struct {
	Input map[string]any `json:"input"`
}

func (h *Handler) runPluginTool(w http.ResponseWriter, r *http.Request) {
	if h.plugins == nil {
		writeErr(w, domain.Errorf(domain.CodeNotImplement, "插件服务不可用"))
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 16<<20)
	var req runPluginToolRequest
	if err := decodeJSON(r, &req); err != nil {
		writeErr(w, err)
		return
	}
	if req.Input == nil {
		req.Input = map[string]any{}
	}
	result, err := h.plugins.RunTool(r.Context(), chi.URLParam(r, "id"), chi.URLParam(r, "tool"), req.Input)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeOK(w, result)
}
