package api

import (
	"net/http"

	"litepan/internal/domain"
)

func (h *Handler) listStrmRuns(w http.ResponseWriter, r *http.Request) {
	if !ensureServiceReady(w, h.strm != nil) {
		return
	}
	taskID, err := pathID(r)
	if err != nil {
		writeErr(w, err)
		return
	}
	runs, err := h.strm.ListRunHistory(r.Context(), taskID)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeOK(w, runs)
}

func (h *Handler) listStrmRunEntries(w http.ResponseWriter, r *http.Request) {
	if !ensureServiceReady(w, h.strm != nil) {
		return
	}
	taskID, err := pathID(r)
	if err != nil {
		writeErr(w, err)
		return
	}
	runID, err := parsePathInt64(r, "run_id")
	if err != nil {
		writeErr(w, err)
		return
	}
	action := domain.StrmRunAction(r.URL.Query().Get("action"))
	switch action {
	case "", domain.StrmRunCreated, domain.StrmRunUpdated, domain.StrmRunRemoved,
		domain.StrmRunUploaded, domain.StrmRunFailed, domain.StrmRunProtected:
	default:
		writeErr(w, domain.Errorf(domain.CodeValidation, "无效的 STRM 账单分类"))
		return
	}
	var after int64
	if r.URL.Query().Get("after") != "" {
		after, err = parseQueryInt64(r, "after")
		if err != nil || after < 0 {
			writeErr(w, domain.Errorf(domain.CodeValidation, "无效的 STRM 账单分页参数"))
			return
		}
	}
	page, err := h.strm.ListRunEntries(r.Context(), taskID, runID, action, after)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeOK(w, page)
}
