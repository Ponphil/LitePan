package api

import (
	"context"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"

	"github.com/go-chi/chi/v5"

	"litepan/internal/domain"
	"litepan/internal/upload"
)

type batchDeleteUploadTasksReq struct {
	TaskIDs            []string `json:"task_ids"`
	DeleteUploadedFile bool     `json:"delete_uploaded_file"`
	DeleteBatchRoots   bool     `json:"delete_batch_roots"`
}

type batchControlUploadTasksReq struct {
	TaskIDs []string `json:"task_ids"`
}

func (h *Handler) createUploadTask(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseMultipartForm(32 << 20); err != nil {
		if r.Context().Err() == context.Canceled {
			return
		}
		writeErr(w, translateUploadFormParseError(err))
		return
	}
	defer func() { _ = r.MultipartForm.RemoveAll() }()
	accountID, err := strconv.ParseInt(r.FormValue("account_id"), 10, 64)
	if err != nil || accountID <= 0 {
		writeErr(w, domain.Errorf(domain.CodeValidation, "非法 account_id"))
		return
	}
	targetPath := r.FormValue("path")
	conflictPolicy := r.FormValue("conflict_policy")
	if conflictPolicy == "" {
		conflictPolicy = "overwrite"
	}
	file, header, err := r.FormFile("file")
	if err != nil {
		writeErr(w, domain.Errorf(domain.CodeValidation, "缺少上传文件"))
		return
	}
	defer file.Close()

	tempPath, total, err := saveUploadTemp(h.uploads.TempDir(), file, header.Filename)
	if err != nil {
		if r.Context().Err() == context.Canceled {
			return
		}
		writeErr(w, err)
		return
	}
	task, err := h.uploads.Create(r.Context(), upload.CreateParams{
		ClientTaskID:      r.FormValue("client_task_id"),
		BatchID:           r.FormValue("batch_id"),
		BatchName:         r.FormValue("batch_name"),
		BatchRootID:       r.FormValue("batch_root_id"),
		BatchRootParentID: r.FormValue("batch_root_parent_id"),
		BatchRootOwned:    strings.EqualFold(strings.TrimSpace(r.FormValue("batch_root_owned")), "true"),
		AccountID:         accountID,
		FileName:          header.Filename,
		DisplayName:       strings.TrimSpace(r.FormValue("display_name")),
		RelPath:           r.FormValue("rel_path"),
		RelDir:            r.FormValue("rel_dir"),
		TargetPath:        targetPath,
		TargetDisplayPath: r.FormValue("target_display_path"),
		LocalPath:         tempPath,
		TotalBytes:        total,
		ConflictPolicy:    conflictPolicy,
	})
	if err != nil {
		_ = os.Remove(tempPath)
		if r.Context().Err() == context.Canceled {
			return
		}
		writeErr(w, err)
		return
	}
	// 重复的 client_task_id 返回原任务，本次上传的临时文件未被接管。
	if task.CleanupLocalPath != tempPath {
		_ = os.Remove(tempPath)
	}
	writeJSON(w, http.StatusOK, Resp{Success: true, Message: "上传任务已创建", Data: task})
}

func translateUploadFormParseError(err error) error {
	if errors.Is(err, syscall.ENOSPC) {
		return domain.Errorf(domain.CodeInternal, "服务器临时目录空间不足，请清理磁盘后重试")
	}
	return domain.Errorf(domain.CodeValidation, "解析上传表单失败: %v", err)
}

func saveUploadTemp(dir string, src io.Reader, name string) (string, int64, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", 0, uploadTempError(err)
	}
	out, err := os.CreateTemp(dir, "*"+filepath.Ext(name))
	if err != nil {
		return "", 0, uploadTempError(err)
	}
	n, err := io.Copy(out, src)
	if err := errors.Join(err, out.Close()); err != nil {
		_ = os.Remove(out.Name())
		return "", 0, uploadTempError(err)
	}
	return out.Name(), n, nil
}

func uploadTempError(err error) error {
	if errors.Is(err, syscall.ENOSPC) {
		return domain.Errorf(domain.CodeInternal, "服务器上传缓存目录空间不足，请清理磁盘后重试")
	}
	return domain.Wrap(domain.CodeInternal, err)
}

func (h *Handler) listUploadTasks(w http.ResponseWriter, r *http.Request) {
	var accountID int64
	if raw := r.URL.Query().Get("account_id"); raw != "" {
		id, err := strconv.ParseInt(raw, 10, 64)
		if err != nil {
			writeErr(w, domain.Errorf(domain.CodeValidation, "非法 account_id"))
			return
		}
		accountID = id
	}
	tasks := h.uploads.List(r.Context(), accountID)
	writeJSON(w, http.StatusOK, Resp{Success: true, Message: "获取上传任务成功", Data: tasks})
}

func (h *Handler) streamUploadTasks(w http.ResponseWriter, r *http.Request) {
	s, err := newSSEWriter(w)
	if err != nil {
		writeErr(w, err)
		return
	}
	ch := h.uploads.Subscribe()
	defer h.uploads.Unsubscribe(ch)
	streamSSEByteMessages(r, s, "tasks", h.uploads.SnapshotPayload(), ch)
}

func (h *Handler) getUploadTask(w http.ResponseWriter, r *http.Request) {
	taskID := chi.URLParam(r, "taskID")
	task, ok := h.uploads.Get(r.Context(), taskID)
	if !ok {
		writeErr(w, domain.Errorf(domain.CodeNotFound, "上传任务不存在"))
		return
	}
	writeJSON(w, http.StatusOK, Resp{Success: true, Message: "获取上传任务成功", Data: task})
}

func (h *Handler) pauseUploadTask(w http.ResponseWriter, r *http.Request) {
	taskID := chi.URLParam(r, "taskID")
	task, ok := h.uploads.Pause(r.Context(), taskID)
	if !ok {
		writeErr(w, domain.Errorf(domain.CodeNotFound, "上传任务不存在"))
		return
	}
	writeJSON(w, http.StatusOK, Resp{Success: true, Message: "上传任务已暂停", Data: task})
}

func (h *Handler) resumeUploadTask(w http.ResponseWriter, r *http.Request) {
	taskID := chi.URLParam(r, "taskID")
	task, ok := h.uploads.Resume(r.Context(), taskID)
	if !ok {
		writeErr(w, domain.Errorf(domain.CodeNotFound, "上传任务不存在"))
		return
	}
	writeJSON(w, http.StatusOK, Resp{Success: true, Message: "上传任务已继续", Data: task})
}

func (h *Handler) deleteUploadTask(w http.ResponseWriter, r *http.Request) {
	taskID := chi.URLParam(r, "taskID")
	deleteFile := r.URL.Query().Get("delete_uploaded_file") == "true"
	found, err := h.uploads.Delete(r.Context(), taskID, deleteFile)
	if !found {
		writeErr(w, domain.Errorf(domain.CodeNotFound, "上传任务不存在"))
		return
	}
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, Resp{Success: true, Message: "上传任务已删除"})
}

func (h *Handler) batchDeleteUploadTasks(w http.ResponseWriter, r *http.Request) {
	var req batchDeleteUploadTasksReq
	if err := decodeJSON(r, &req); err != nil {
		writeErr(w, err)
		return
	}
	result := h.uploads.BatchDelete(r.Context(), req.TaskIDs, req.DeleteUploadedFile, req.DeleteBatchRoots)
	writeJSON(w, http.StatusOK, Resp{Success: true, Message: "批量删除上传任务成功", Data: result})
}

func (h *Handler) batchPauseUploadTasks(w http.ResponseWriter, r *http.Request) {
	var req batchControlUploadTasksReq
	if err := decodeJSON(r, &req); err != nil {
		writeErr(w, err)
		return
	}
	result := h.uploads.BatchPause(r.Context(), req.TaskIDs)
	writeJSON(w, http.StatusOK, Resp{Success: true, Message: "批量暂停上传任务成功", Data: result})
}
