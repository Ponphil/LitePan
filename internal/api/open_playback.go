package api

import (
	"net/http"
	"strings"

	"litepan/internal/domain"
)

type openPlaybackDescribeRequest struct {
	AccountID int64  `json:"account_id"`
	FileID    string `json:"file_id"`
	UserAgent string `json:"user_agent"`
}

type openPlaybackRequest struct {
	AccountID         int64  `json:"account_id"`
	FileID            string `json:"file_id"`
	UserAgent         string `json:"user_agent"`
	OverrideUserAgent bool   `json:"override_user_agent,omitempty"`
	Method            string `json:"method"`
	Range             string `json:"range,omitempty"`
}

func (h *Handler) openPlaybackTarget(w http.ResponseWriter, r *http.Request, accountID int64, fileID, userAgent string) (string, bool) {
	if h.playback == nil || h.accountSvc == nil {
		writeErr(w, domain.Errorf(domain.CodeNotImplement, "播放服务不可用"))
		return "", false
	}
	if accountID <= 0 {
		writeErr(w, domain.Errorf(domain.CodeValidation, "account_id 必须是正整数"))
		return "", false
	}
	if strings.TrimSpace(fileID) == "" {
		writeErr(w, domain.Errorf(domain.CodeValidation, "缺少 file_id"))
		return "", false
	}
	if err := h.accountSvc.RequireActive(r.Context(), accountID); err != nil {
		writeOpenReadError(w, err)
		return "", false
	}
	ua := strings.TrimSpace(userAgent)
	if ua == "" {
		ua = r.UserAgent()
	}
	if len(ua) > 512 || strings.ContainsAny(ua, "\r\n") {
		writeErr(w, domain.Errorf(domain.CodeValidation, "user_agent 不合法"))
		return "", false
	}
	return ua, true
}

func (h *Handler) openPlaybackDescribe(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
	var req openPlaybackDescribeRequest
	if err := decodeJSON(r, &req); err != nil {
		writeErr(w, err)
		return
	}
	ua, ok := h.openPlaybackTarget(w, r, req.AccountID, req.FileID, req.UserAgent)
	if !ok {
		return
	}
	out, err := h.playback.Describe(r.Context(), req.AccountID, req.FileID, ua)
	if err != nil {
		writeOpenReadError(w, err)
		return
	}
	writeOK(w, out)
}

func (h *Handler) openPlaybackRequest(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
	var req openPlaybackRequest
	if err := decodeJSON(r, &req); err != nil {
		writeErr(w, err)
		return
	}
	ua, ok := h.openPlaybackTarget(w, r, req.AccountID, req.FileID, req.UserAgent)
	if !ok {
		return
	}
	out, err := h.playback.Request(r.Context(), req.AccountID, req.FileID, ua, req.Method, req.Range, req.OverrideUserAgent)
	if err != nil {
		writeOpenReadError(w, err)
		return
	}
	writeOK(w, out)
}
