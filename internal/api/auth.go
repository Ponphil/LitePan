package api

import (
	"net/http"
	"strconv"

	"litepan/internal/adminauth"
	"litepan/internal/settings"
)

func (h *Handler) authStatus(w http.ResponseWriter, r *http.Request) {
	writeOK(w, h.adminAuth.Status(r.Context(), r))
}

func (h *Handler) authLogin(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		writeErr(w, err)
		return
	}
	result, err := h.adminAuth.Login(
		r.Context(),
		r,
		w,
		r.FormValue("username"),
		r.FormValue("password"),
		r.FormValue("remember") == "1",
		r.FormValue("code"),
		r.FormValue("challenge"),
	)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeOK(w, result)
}

func (h *Handler) adminBeginTwoFactorSetup(w http.ResponseWriter, r *http.Request) {
	var req adminauth.TwoFactorSetupRequest
	if err := decodeJSON(r, &req); err != nil {
		writeErr(w, err)
		return
	}
	result, err := h.adminAuth.BeginTwoFactorSetup(r.Context(), req)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeOK(w, result)
}

func (h *Handler) adminConfirmTwoFactorSetup(w http.ResponseWriter, r *http.Request) {
	var req adminauth.TwoFactorConfirmRequest
	if err := decodeJSON(r, &req); err != nil {
		writeErr(w, err)
		return
	}
	result, err := h.adminAuth.ConfirmTwoFactorSetup(r.Context(), req)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeOK(w, result)
}

func (h *Handler) adminDisableTwoFactor(w http.ResponseWriter, r *http.Request) {
	var req adminauth.TwoFactorVerifyRequest
	if err := decodeJSON(r, &req); err != nil {
		writeErr(w, err)
		return
	}
	if err := h.adminAuth.DisableTwoFactor(r.Context(), req); err != nil {
		writeErr(w, err)
		return
	}
	writeOK(w, map[string]any{})
}

func (h *Handler) adminRegenerateTwoFactorRecoveryCodes(w http.ResponseWriter, r *http.Request) {
	var req adminauth.TwoFactorVerifyRequest
	if err := decodeJSON(r, &req); err != nil {
		writeErr(w, err)
		return
	}
	result, err := h.adminAuth.RegenerateRecoveryCodes(r.Context(), req)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeOK(w, result)
}

func (h *Handler) authLogout(w http.ResponseWriter, _ *http.Request) {
	h.adminAuth.ClearSession(w)
	writeOK(w, map[string]any{})
}

func (h *Handler) authResetPassword(w http.ResponseWriter, r *http.Request) {
	data, err := h.adminAuth.ResetPassword(r.Context(), r)
	if err != nil {
		writeErr(w, err)
		return
	}
	msg := "已生成临时密码，请查看容器控制台日志获取临时密码。"
	if reused, _ := data["reused"].(bool); reused {
		msg = "临时密码仍在有效期内，请查看容器日志获取临时密码。"
	}
	writeJSON(w, http.StatusOK, Resp{Success: true, Data: data, Message: msg})
}

func (h *Handler) adminSystemConfig(w http.ResponseWriter, r *http.Request) {
	cfg, err := h.adminAuth.SystemConfig(r.Context())
	if err != nil {
		writeErr(w, err)
		return
	}
	writeOK(w, cfg)
}

func (h *Handler) adminUpdateCredentials(w http.ResponseWriter, r *http.Request) {
	var req adminauth.UpdateCredentialsRequest
	if err := decodeJSON(r, &req); err != nil {
		writeErr(w, err)
		return
	}
	sess := adminSessionFromContext(r.Context())
	if err := h.adminAuth.UpdateCredentials(r.Context(), r, w, req, sess); err != nil {
		writeErr(w, err)
		return
	}
	if h.settings != nil {
		// UpdateCredentials 已把并发数和其他设置一同写入，只需刷新快照和运行中的队列。
		if err := h.settings.Reload(r.Context()); err != nil {
			if h.log != nil {
				h.log.Warn("刷新设置缓存失败", "err", err)
			}
		} else if req.UploadTaskConcurrency != nil {
			h.applyTaskRuntimeFromSettings(r.Context(), map[string]string{
				settings.KeyUploadTaskConcurrency: strconv.Itoa(*req.UploadTaskConcurrency),
			})
		}
	}
	writeOK(w, map[string]any{})
}

func (h *Handler) adminWebDAVConfig(w http.ResponseWriter, r *http.Request) {
	var req adminauth.WebDAVConfigRequest
	if err := decodeJSON(r, &req); err != nil {
		writeErr(w, err)
		return
	}
	if err := h.adminAuth.UpdateWebDAVConfig(r.Context(), req); err != nil {
		writeErr(w, err)
		return
	}
	writeOK(w, map[string]any{})
}
