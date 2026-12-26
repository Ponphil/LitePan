package api

import (
	"mime"
	"net/http"
	"path/filepath"

	"github.com/go-chi/chi/v5"
)

func (h *Handler) pluginUISession(w http.ResponseWriter, r *http.Request) {
	if !ensureServiceReady(w, h.plugins != nil) {
		return
	}
	token, err := h.plugins.UISessionToken(chi.URLParam(r, "id"))
	if err != nil {
		writeErr(w, err)
		return
	}
	writeOK(w, map[string]string{"token": token})
}

func (h *Handler) pluginUIAsset(w http.ResponseWriter, r *http.Request) {
	if !ensureServiceReady(w, h.plugins != nil) {
		return
	}
	relative := chi.URLParam(r, "*")
	data, err := h.plugins.UIFile(chi.URLParam(r, "id"), relative)
	if err != nil {
		writeErr(w, err)
		return
	}
	if contentType := mime.TypeByExtension(filepath.Ext(relative)); contentType != "" {
		w.Header().Set("Content-Type", contentType)
	} else {
		w.Header().Set("Content-Type", http.DetectContentType(data))
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(data)
}
