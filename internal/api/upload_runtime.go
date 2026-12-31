package api

import (
	"context"
	"net/http"
	"strconv"

	"litepan/internal/domain"
	"litepan/internal/settings"
)

const uploadConcurrencyMin = 1
const uploadConcurrencyMax = 5

func (h *Handler) getUploadRuntime(w http.ResponseWriter, _ *http.Request) {
	limit := 3
	if h.settings != nil {
		limit = h.settings.Int(settings.KeyUploadTaskConcurrency)
	}
	payload := map[string]any{
		"concurrency":     limit,
		"concurrency_min": uploadConcurrencyMin,
		"concurrency_max": uploadConcurrencyMax,
	}
	if h.offlineDownloads != nil {
		payload["builtin_temp_dir"] = h.offlineDownloads.BuiltinTempDir()
	}
	writeOK(w, payload)
}

type updateUploadRuntimeReq struct {
	Concurrency int `json:"concurrency"`
}

func (h *Handler) updateUploadRuntime(w http.ResponseWriter, r *http.Request) {
	var req updateUploadRuntimeReq
	if err := decodeJSON(r, &req); err != nil {
		writeErr(w, err)
		return
	}
	if req.Concurrency < uploadConcurrencyMin || req.Concurrency > uploadConcurrencyMax {
		writeErr(w, domain.Errorf(domain.CodeValidation, "任务并发数必须是 %d-%d 之间的整数", uploadConcurrencyMin, uploadConcurrencyMax))
		return
	}
	if !ensureServiceReady(w, h.settings != nil) {
		return
	}
	changed := map[string]string{settings.KeyUploadTaskConcurrency: strconv.Itoa(req.Concurrency)}
	if err := h.settings.Update(r.Context(), changed); err != nil {
		writeErr(w, err)
		return
	}
	if h.adminAuth != nil {
		h.adminAuth.InvalidateConfigCache()
	}
	h.applyTaskRuntimeFromSettings(r.Context(), changed)
	writeOK(w, map[string]any{"concurrency": req.Concurrency})
}

func (h *Handler) applyTaskRuntimeFromSettings(ctx context.Context, in map[string]string) {
	if _, ok := in[settings.KeyUploadTaskConcurrency]; ok && h.uploads != nil {
		h.uploads.RefreshConcurrencyLimit(ctx)
	}
	if h.offlineDownloads != nil {
		h.offlineDownloads.RefreshRuntimeSettings(in)
	}
}
