package api

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"litepan/internal/domain"
	"litepan/internal/playback"
)

type downloadTicket struct {
	ID        string `json:"id"`
	AccountID int64  `json:"a"`
	FileID    string `json:"f"`
	Expires   int64  `json:"exp"`
}

func signDownload(key []byte, value string) []byte {
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte(value))
	return mac.Sum(nil)
}

func (ticket downloadTicket) path(key []byte) string {
	payload, _ := json.Marshal(ticket)
	body := base64.RawURLEncoding.EncodeToString(payload)
	return "/api/d/" + body + "." + base64.RawURLEncoding.EncodeToString(signDownload(key, body))
}

func (h *Handler) openDownloadLink(w http.ResponseWriter, r *http.Request) {
	if !openAccessFromContext(r.Context()).hasScope("files.read") {
		writeErr(w, domain.Errorf(domain.CodePermissionDenied, "缺少权限：files.read"))
		return
	}
	if !ensureServiceReady(w, len(h.downloadKey) > 0 && h.files != nil && h.accountSvc != nil && h.playback != nil) {
		return
	}
	var input struct {
		AccountID int64  `json:"account_id"`
		FileID    string `json:"file_id"`
	}
	if !decodeOpenFileMutation(w, r, &input) {
		return
	}
	if input.AccountID <= 0 || strings.TrimSpace(input.FileID) == "" {
		writeErr(w, domain.Errorf(domain.CodeValidation, "请指定账号和文件"))
		return
	}
	if err := h.accountSvc.RequireActive(r.Context(), input.AccountID); err != nil {
		writeOpenReadError(w, err)
		return
	}
	file, err := h.files.Info(r.Context(), input.AccountID, input.FileID)
	if err != nil {
		writeOpenReadError(w, err)
		return
	}
	if file.IsDir {
		writeErr(w, domain.Errorf(domain.CodeValidation, "不能为目录签发下载链接"))
		return
	}
	expiry := time.Now().Add(24 * time.Hour)
	ticket := downloadTicket{ID: rand.Text(), AccountID: input.AccountID, FileID: input.FileID, Expires: expiry.Unix()}
	w.Header().Set("Cache-Control", "no-store")
	writeOK(w, map[string]any{"path": ticket.path(h.downloadKey), "name": file.Name, "size": file.Size, "expires_at": expiry.UTC().Format(time.RFC3339)})
}

func (h *Handler) downloadSignedFile(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	body, sig, _ := strings.Cut(chi.URLParam(r, "token"), ".")
	expected := base64.RawURLEncoding.EncodeToString(signDownload(h.downloadKey, body))
	var ticket downloadTicket
	payload, err := base64.RawURLEncoding.DecodeString(body)
	if len(h.downloadKey) == 0 || !hmac.Equal([]byte(sig), []byte(expected)) || err != nil || json.Unmarshal(payload, &ticket) != nil || ticket.Expires <= time.Now().Unix() {
		writeErr(w, domain.Errorf(domain.CodePermissionDenied, "下载链接无效或已过期"))
		return
	}
	if err := h.accountSvc.RequireActive(r.Context(), ticket.AccountID); err != nil {
		writeOpenReadError(w, err)
		return
	}
	req := playback.Request{AccountID: ticket.AccountID, FileID: ticket.FileID}
	if err := h.playback.ServeHTTP(w, r, req, playback.Intent{OriginalFile: true, OmitRedirectBody: true}); err != nil {
		writeOpenReadError(w, err)
	}
}
