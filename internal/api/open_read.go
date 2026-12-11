package api

import (
	"net/http"
	"strings"

	"litepan/internal/apikey"
	"litepan/internal/domain"
)

type openAccountDTO struct {
	ID         int64  `json:"id"`
	Name       string `json:"name"`
	DriverType string `json:"driver_type"`
}

func apiKeyAuthHeader(r *http.Request) string {
	if auth := r.Header.Get("Authorization"); auth != "" {
		return auth
	}
	if key := r.Header.Get("X-API-Key"); key != "" {
		return "Bearer " + key
	}
	return ""
}

func (h *Handler) requireReadonlyKey(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		key, err := apikey.ParseBearerHeader(apiKeyAuthHeader(r))
		if err == nil {
			err = h.apiKeys.ValidateReadonly(r.Context(), key)
		} else {
			err = domain.Errorf(domain.CodeAdminAuthRequired, "缺少或无效的 API Key")
		}
		if err != nil {
			if ae, ok := domain.AsAppError(err); ok && ae.Code == domain.CodeAdminAuthRequired {
				w.Header().Set("WWW-Authenticate", "Bearer")
			}
			writeErr(w, err)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (h *Handler) openAccounts(w http.ResponseWriter, r *http.Request) {
	accounts, err := h.accountSvc.ListActive(r.Context())
	if err != nil {
		writeOpenReadError(w, err)
		return
	}
	out := make([]openAccountDTO, 0, len(accounts))
	for _, a := range accounts {
		out = append(out, openAccountDTO{ID: a.ID, Name: a.Name, DriverType: a.DriverType})
	}
	writeOK(w, out)
}

func (h *Handler) openFileList(w http.ResponseWriter, r *http.Request) {
	accountID, ok := h.openReadAccount(w, r)
	if !ok {
		return
	}
	parentID := r.URL.Query().Get("parent_id")
	items, err := h.files.List(r.Context(), accountID, parentID, false)
	if err != nil {
		writeOpenReadError(w, err)
		return
	}
	writeFileList(w, parentID, items)
}

func (h *Handler) openFileInfo(w http.ResponseWriter, r *http.Request) {
	fileID := r.URL.Query().Get("file_id")
	if strings.TrimSpace(fileID) == "" {
		writeErr(w, domain.Errorf(domain.CodeValidation, "缺少 file_id"))
		return
	}
	accountID, ok := h.openReadAccount(w, r)
	if !ok {
		return
	}
	item, err := h.files.Info(r.Context(), accountID, fileID)
	if err != nil {
		writeOpenReadError(w, err)
		return
	}
	writeOK(w, fileToDTO(*item))
}

func (h *Handler) openReadAccount(w http.ResponseWriter, r *http.Request) (int64, bool) {
	accountID, err := parseQueryInt64(r, "account_id")
	if err != nil || accountID <= 0 {
		writeErr(w, domain.Errorf(domain.CodeValidation, "account_id 必须是正整数"))
		return 0, false
	}
	if err := h.accountSvc.RequireActive(r.Context(), accountID); err != nil {
		writeOpenReadError(w, err)
		return 0, false
	}
	return accountID, true
}

// 上游错误细节留在服务端日志，第三方只收到稳定的错误码和文案。
func writeOpenReadError(w http.ResponseWriter, err error) {
	if ae, ok := domain.AsAppError(err); ok {
		writeErr(w, domain.Wrap(ae.Code, err))
		return
	}
	writeErr(w, err)
}
