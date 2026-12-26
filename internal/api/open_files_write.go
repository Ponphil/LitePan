package api

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"

	"litepan/internal/domain"
	"litepan/internal/driver"
	"litepan/internal/driver/uploadutil"
)

const (
	maxOpenFileMutationBytes = 64 << 10
	maxOpenFileMutationItems = 100
)

type openCopyFilesReq struct {
	AccountID      int64    `json:"account_id"`
	FileIDs        []string `json:"file_ids"`
	TargetParentID string   `json:"target_parent_id"`
}

func (h *Handler) openMutationAccount(w http.ResponseWriter, ctx context.Context, accountID int64) *domain.Account {
	if accountID <= 0 {
		writeErr(w, domain.Errorf(domain.CodeValidation, "account_id 必须是正整数"))
		return nil
	}
	view, err := h.accountSvc.Get(ctx, accountID)
	if err != nil {
		writeOpenReadError(w, err)
		return nil
	}
	if view.Account == nil {
		writeErr(w, domain.Errorf(domain.CodeNotFound, "账号不存在"))
		return nil
	}
	if !view.Account.IsActive {
		writeErr(w, domain.Errorf(domain.CodePermissionDenied, "账号已停用"))
		return nil
	}
	return view.Account
}

func decodeOpenFileMutation(w http.ResponseWriter, r *http.Request, dst any) bool {
	r.Body = http.MaxBytesReader(w, r.Body, maxOpenFileMutationBytes)
	if err := decodeJSON(r, dst); err != nil {
		writeErr(w, err)
		return false
	}
	return true
}

func validateOpenFileName(name string) error {
	if strings.TrimSpace(name) == "" {
		return domain.Errorf(domain.CodeValidation, "名称不能为空")
	}
	if name == "." || name == ".." || strings.ContainsRune(name, '\x00') {
		return domain.Errorf(domain.CodeValidation, "名称不合法")
	}
	return uploadutil.ValidateFileName(name)
}

func validateOpenFileIDs(ids []string) error {
	if len(ids) == 0 {
		return domain.Errorf(domain.CodeValidation, "file_ids 不能为空")
	}
	if len(ids) > maxOpenFileMutationItems {
		return domain.Errorf(domain.CodeValidation, "file_ids 一次最多 %d 个", maxOpenFileMutationItems)
	}
	seen := make(map[string]struct{}, len(ids))
	for _, id := range ids {
		if strings.TrimSpace(id) == "" {
			return domain.Errorf(domain.CodeValidation, "file_ids 不能包含空值")
		}
		if _, ok := seen[id]; ok {
			return domain.Errorf(domain.CodeValidation, "file_ids 不能重复")
		}
		seen[id] = struct{}{}
	}
	return nil
}

func rejectOpenRootFiles(account *domain.Account, ids []string) error {
	var defaultRoot, configuredRoot string
	if drv, ok := driver.New(account.DriverType); ok {
		defaultRoot = drv.Config().DefaultRoot
	}
	var cfg struct {
		RootFolderID string `json:"root_folder_id"`
	}
	if json.Unmarshal([]byte(account.Config), &cfg) == nil {
		configuredRoot = strings.TrimSpace(cfg.RootFolderID)
	}
	for _, id := range ids {
		if id == defaultRoot || id == configuredRoot {
			return domain.Errorf(domain.CodeValidation, "不能对账号根目录执行此操作")
		}
	}
	return nil
}

func (h *Handler) checkOpenFileBatch(w http.ResponseWriter, ctx context.Context, accountID int64, ids []string) bool {
	account := h.openMutationAccount(w, ctx, accountID)
	if account == nil {
		return false
	}
	if err := validateOpenFileIDs(ids); err != nil {
		writeErr(w, err)
		return false
	}
	if err := rejectOpenRootFiles(account, ids); err != nil {
		writeErr(w, err)
		return false
	}
	return true
}

func (h *Handler) openFileCreateFolder(w http.ResponseWriter, r *http.Request) {
	var req createFolderReq
	if !decodeOpenFileMutation(w, r, &req) {
		return
	}
	if h.openMutationAccount(w, r.Context(), req.AccountID) == nil {
		return
	}
	if err := validateOpenFileName(req.Name); err != nil {
		writeErr(w, err)
		return
	}
	item, err := h.files.CreateFolder(r.Context(), req.AccountID, req.ParentID, req.Name)
	if err != nil {
		writeOpenReadError(w, err)
		return
	}
	writeOK(w, map[string]any{"file": fileToDTO(*item)})
}

func (h *Handler) openFileRename(w http.ResponseWriter, r *http.Request) {
	var req renameFileReq
	if !decodeOpenFileMutation(w, r, &req) {
		return
	}
	account := h.openMutationAccount(w, r.Context(), req.AccountID)
	if account == nil {
		return
	}
	if strings.TrimSpace(req.FileID) == "" {
		writeErr(w, domain.Errorf(domain.CodeValidation, "file_id 不能为空"))
		return
	}
	if err := validateOpenFileName(req.NewName); err != nil {
		writeErr(w, err)
		return
	}
	if err := rejectOpenRootFiles(account, []string{req.FileID}); err != nil {
		writeErr(w, err)
		return
	}
	if err := h.files.RenameFile(r.Context(), req.AccountID, req.FileID, req.NewName, req.ParentID); err != nil {
		writeOpenReadError(w, err)
		return
	}
	writeOK(w, map[string]any{"file_id": req.FileID, "new_name": req.NewName, "parent_id": req.ParentID})
}

func (h *Handler) openFileMove(w http.ResponseWriter, r *http.Request) {
	var req transferFilesReq
	if !decodeOpenFileMutation(w, r, &req) || !h.checkOpenFileBatch(w, r.Context(), req.AccountID, req.FileIDs) {
		return
	}
	if err := h.files.MoveFiles(r.Context(), req.AccountID, req.FileIDs, req.TargetParentID, req.SourceParentID); err != nil {
		writeOpenReadError(w, err)
		return
	}
	writeOK(w, map[string]any{
		"file_ids": req.FileIDs, "source_parent_id": req.SourceParentID, "target_parent_id": req.TargetParentID,
	})
}

func (h *Handler) openFileCopy(w http.ResponseWriter, r *http.Request) {
	var req openCopyFilesReq
	if !decodeOpenFileMutation(w, r, &req) || !h.checkOpenFileBatch(w, r.Context(), req.AccountID, req.FileIDs) {
		return
	}
	if err := h.files.CopyFiles(r.Context(), req.AccountID, req.FileIDs, req.TargetParentID); err != nil {
		writeOpenReadError(w, err)
		return
	}
	writeOK(w, map[string]any{"file_ids": req.FileIDs, "target_parent_id": req.TargetParentID})
}

func (h *Handler) openFileDelete(w http.ResponseWriter, r *http.Request) {
	var req deleteFilesReq
	if !decodeOpenFileMutation(w, r, &req) || !h.checkOpenFileBatch(w, r.Context(), req.AccountID, req.FileIDs) {
		return
	}
	if err := h.files.DeleteFiles(r.Context(), req.AccountID, req.FileIDs, req.ParentID); err != nil {
		writeOpenReadError(w, err)
		return
	}
	writeOK(w, map[string]any{"file_ids": req.FileIDs, "parent_id": req.ParentID})
}
