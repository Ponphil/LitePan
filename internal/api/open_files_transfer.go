package api

import (
	"errors"
	"io"
	"net/http"
	"os"
	"strconv"
	"strings"

	"litepan/internal/domain"
	"litepan/internal/driver"
	filesvc "litepan/internal/file"
	"litepan/internal/playback"
)

const maxOpenUploadBytes = 64 << 20

func (h *Handler) openFileContent(w http.ResponseWriter, r *http.Request) {
	if !ensureServiceReady(w, h.playback != nil && h.accountSvc != nil) {
		return
	}
	fileID := r.URL.Query().Get("file_id")
	if strings.TrimSpace(fileID) == "" {
		writeErr(w, domain.Errorf(domain.CodeValidation, "缺少 file_id"))
		return
	}
	accountID, ok := h.openReadAccount(w, r)
	if !ok {
		return
	}
	if err := h.playback.ServeHTTP(w, r, playback.Request{AccountID: accountID, FileID: fileID}, playback.Intent{
		FileName:       "source",
		OriginalFile:   true,
		ForceProxy:     true,
		SkipRangeLimit: true,
	}); err != nil {
		writeOpenReadError(w, err)
	}
}

func (h *Handler) openFileUpload(w http.ResponseWriter, r *http.Request) {
	if !ensureServiceReady(w, h.files != nil && h.accountSvc != nil) {
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxOpenUploadBytes+(1<<20))
	if err := r.ParseMultipartForm(32 << 20); err != nil {
		var pathErr *os.PathError
		if errors.As(err, &pathErr) {
			writeErr(w, domain.Errorf(domain.CodeInternal, "暂存上传表单失败"))
			return
		}
		writeErr(w, domain.Errorf(domain.CodeValidation, "上传表单不合法或文件超过 64 MiB"))
		return
	}
	if r.MultipartForm != nil {
		defer func() { _ = r.MultipartForm.RemoveAll() }()
	}
	accountID, err := strconv.ParseInt(strings.TrimSpace(r.FormValue("account_id")), 10, 64)
	if err != nil || accountID <= 0 {
		writeErr(w, domain.Errorf(domain.CodeValidation, "account_id 必须是正整数"))
		return
	}
	if err := h.accountSvc.RequireActive(r.Context(), accountID); err != nil {
		writeOpenReadError(w, err)
		return
	}
	file, header, err := r.FormFile("file")
	if err != nil {
		writeErr(w, domain.Errorf(domain.CodeValidation, "缺少上传文件"))
		return
	}
	defer file.Close()
	fileName := r.FormValue("filename")
	if !r.Form.Has("filename") {
		fileName = header.Filename
	}
	if err := validateOpenFileName(fileName); err != nil {
		writeErr(w, err)
		return
	}
	policy := strings.ToLower(strings.TrimSpace(r.FormValue("conflict_policy")))
	if policy == "" {
		policy = "fail"
	}
	if policy != "fail" && policy != "overwrite" {
		writeErr(w, domain.Errorf(domain.CodeValidation, "conflict_policy 只支持 fail 或 overwrite"))
		return
	}

	tmp, err := os.CreateTemp("", "litepan-open-upload-*")
	if err != nil {
		writeErr(w, domain.Errorf(domain.CodeInternal, "创建上传临时文件失败"))
		return
	}
	tmpPath := tmp.Name()
	defer os.Remove(tmpPath)
	written, copyErr := io.Copy(tmp, io.LimitReader(file, maxOpenUploadBytes+1))
	closeErr := tmp.Close()
	if copyErr != nil || closeErr != nil {
		writeErr(w, domain.Errorf(domain.CodeInternal, "写入上传临时文件失败"))
		return
	}
	if written > maxOpenUploadBytes {
		writeErr(w, domain.Errorf(domain.CodeValidation, "上传文件不能超过 64 MiB"))
		return
	}
	parentID := r.FormValue("parent_id")
	result, err := h.files.UploadLocal(r.Context(), accountID, driver.LocalUploadRequest{
		LocalPath: tmpPath, FileName: fileName, ParentID: parentID, ConflictPolicy: policy,
	})
	if err != nil {
		if errors.Is(err, filesvc.ErrUploadConflict) {
			writeOK(w, map[string]any{"conflict": true, "filename": fileName})
			return
		}
		writeOpenReadError(w, err)
		return
	}
	writeOK(w, map[string]any{
		"conflict": false, "file_id": result.FileID, "parent_id": result.ParentID,
		"filename": result.FileName, "size": result.Size,
	})
}
