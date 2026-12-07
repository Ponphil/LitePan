package api

import (
	"net/http"

	"litepan/internal/adminauth"
)

func (h *Handler) adminMenuConfig(w http.ResponseWriter, r *http.Request) {
	cfg, err := h.adminAuth.GetMenuConfig(r.Context())
	if err != nil {
		writeErr(w, err)
		return
	}
	writeOK(w, cfg)
}

func (h *Handler) adminUpdateMenuConfig(w http.ResponseWriter, r *http.Request) {
	var req adminauth.MenuConfig
	if err := decodeJSON(r, &req); err != nil {
		writeErr(w, err)
		return
	}
	cfg, err := h.adminAuth.UpdateMenuConfig(r.Context(), req)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeOK(w, cfg)
}
