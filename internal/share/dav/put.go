package dav

import (
	"context"
	"errors"
	"hash/maphash"
	"io"
	"net/http"
	"os"
	"strings"
	"time"

	"litepan/internal/domain"
	"litepan/internal/driver"
)

type uploadPlan struct {
	accountID int64
	parentID  string
	fileName  string
	existed   bool
	current   *domain.FileItem
	noop      bool
}

func (fs *FileSystem) planUpload(ctx context.Context, webPath string, exclusive, fresh bool) (*uploadPlan, error) {
	parsed := ParseWebDAVPath(webPath)
	if parsed.AccountName == "" || len(parsed.RelParts) == 0 {
		return nil, os.ErrPermission
	}
	if isMacOSMetadataPath(append([]string{parsed.AccountName}, parsed.RelParts...)) {
		return &uploadPlan{noop: true}, nil
	}
	acc, err := fs.resolver.accountByName(ctx, parsed.AccountName)
	if err != nil {
		return nil, err
	}
	fileName := parsed.RelParts[len(parsed.RelParts)-1]
	parentParts := parsed.RelParts[:len(parsed.RelParts)-1]
	parentID := "0"
	if len(parentParts) > 0 {
		parentItem, _, err := fs.resolver.resolveUnderAccount(ctx, acc.ID, parentParts)
		if err != nil {
			return nil, err
		}
		if !parentItem.IsDir {
			return nil, os.ErrInvalid
		}
		parentID = parentItem.ID
	}
	var cur *domain.FileItem
	if fresh {
		items, err := fs.files.List(ctx, acc.ID, parentID, true)
		if err != nil {
			return nil, err
		}
		for i := range items {
			if items[i].Name == fileName {
				cur = &items[i]
				break
			}
		}
	} else {
		cur, _, err = fs.resolver.resolveUnderAccount(ctx, acc.ID, parsed.RelParts)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return nil, err
		}
	}
	if cur != nil && cur.IsDir {
		return nil, errUploadToCollection
	}
	if cur != nil && exclusive {
		return nil, os.ErrExist
	}
	return &uploadPlan{
		accountID: acc.ID,
		parentID:  parentID,
		fileName:  fileName,
		existed:   cur != nil,
		current:   cur,
	}, nil
}

var errUploadToCollection = errors.New("cannot overwrite a collection with PUT")

var putPathSeed = maphash.MakeSeed()

func (s *Server) servePut(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	webPath := resourcePath(r)
	conditional := r.Header.Get("If-Match") != "" || r.Header.Get("If-None-Match") != "" || r.Header.Get("If-Unmodified-Since") != ""
	// 同一路径的 PUT 串行判断前置条件并写入。账号名在解析时不区分大小写。
	parts := ParseWebDAVPath(webPath)
	key := strings.ToLower(parts.AccountName) + webPathFromParts(parts.RelParts)
	lock := &s.putLocks[maphash.String(putPathSeed, key)%uint64(len(s.putLocks))]
	lock.Lock()
	defer lock.Unlock()

	plan, err := s.fs.planUpload(ctx, webPath, false, conditional)
	if err != nil {
		writeUploadErr(w, err)
		return
	}
	if plan.noop {
		w.WriteHeader(http.StatusCreated)
		return
	}
	if !putPreconditionsMet(r.Header, plan.current) {
		http.Error(w, http.StatusText(http.StatusPreconditionFailed), http.StatusPreconditionFailed)
		return
	}

	tmp, tmpPath, release, err := createWebDAVTempFile(s.fs.dataDir, plan.fileName, s.fs.tempRegistry)
	if err != nil {
		s.log.Warn("WebDAV 上传创建临时文件失败", "path", webPath, "err", err)
		http.Error(w, "Internal Server Error", http.StatusInternalServerError)
		return
	}
	defer release()

	if _, err := io.Copy(tmp, r.Body); err != nil {
		_ = tmp.Close()
		s.log.Warn("WebDAV 上传读取请求体失败", "path", webPath, "err", err)
		http.Error(w, "Bad Request", http.StatusBadRequest)
		return
	}
	if err := tmp.Close(); err != nil {
		s.log.Warn("WebDAV 上传关闭临时文件失败", "path", webPath, "err", err)
		http.Error(w, "Internal Server Error", http.StatusInternalServerError)
		return
	}
	info, err := os.Stat(tmpPath)
	if err != nil {
		s.log.Warn("WebDAV 上传读取临时文件信息失败", "path", webPath, "err", err)
		http.Error(w, "Internal Server Error", http.StatusInternalServerError)
		return
	}
	parsed := parts
	if _, staging := stripWebDAVStagingSuffix(plan.fileName); staging && info.Size() == 0 {
		s.fs.resolver.rememberFile(ctx, plan.accountID, parsed.RelParts, plan.parentID, domain.FileItem{
			Name: plan.fileName,
			Size: 0,
		})
		if plan.existed {
			w.WriteHeader(http.StatusNoContent)
		} else {
			w.WriteHeader(http.StatusCreated)
		}
		return
	}

	req := driver.LocalUploadRequest{
		LocalPath:      tmpPath,
		FileName:       plan.fileName,
		ParentID:       plan.parentID,
		ConflictPolicy: "overwrite",
	}
	if times, ok := uploadTimesFromContext(ctx); ok {
		req.ModTime = times.ModTime
		req.CreateTime = times.CreateTime
	}
	result, err := s.fs.files.UploadLocal(ctx, plan.accountID, req)
	if err != nil {
		s.log.Warn("WebDAV 上传失败", "path", webPath, "account", plan.accountID, "err", err)
		writeUploadErr(w, err)
		return
	}
	item := domain.FileItem{
		ID:     result.FileID,
		Name:   result.FileName,
		Size:   result.Size,
		IDKind: domain.IDStable,
	}
	if result.FileID != "" {
		if stored, infoErr := s.fs.files.Info(ctx, plan.accountID, result.FileID); infoErr == nil && stored != nil {
			item = *stored
			w.Header().Set("ETag", stableFileETag(item))
		}
	}
	s.fs.resolver.rememberFile(ctx, plan.accountID, parsed.RelParts, plan.parentID, item)
	if plan.existed {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	w.WriteHeader(http.StatusCreated)
}

func putPreconditionsMet(h http.Header, current *domain.FileItem) bool {
	var etag string
	if current != nil {
		etag = stableFileETag(*current)
	}
	if match := strings.Join(h.Values("If-Match"), ","); match != "" {
		if !matchesPutETag(match, etag, false) {
			return false
		}
	} else if since, err := http.ParseTime(h.Get("If-Unmodified-Since")); err == nil && current != nil && !current.ModTime.IsZero() {
		if current.ModTime.Truncate(time.Second).After(since) {
			return false
		}
	}
	return !matchesPutETag(strings.Join(h.Values("If-None-Match"), ","), etag, true)
}

func matchesPutETag(list, current string, weak bool) bool {
	if current == "" {
		return false
	}
	if strings.TrimSpace(list) == "*" {
		return true
	}
	for list = strings.TrimSpace(list); list != ""; list = strings.TrimSpace(list) {
		tag := list
		isWeak := strings.HasPrefix(tag, "W/")
		tag = strings.TrimPrefix(tag, "W/")
		if !strings.HasPrefix(tag, `"`) {
			return false
		}
		end := strings.IndexByte(tag[1:], '"')
		if end < 0 {
			return false
		}
		tag, list = tag[:end+2], strings.TrimSpace(tag[end+2:])
		if list != "" && !strings.HasPrefix(list, ",") {
			return false
		}
		if (weak || !isWeak) && tag == current {
			return true
		}
		list = strings.TrimPrefix(list, ",")
	}
	return false
}

func writeUploadErr(w http.ResponseWriter, err error) {
	if errors.Is(err, errUploadToCollection) {
		http.Error(w, err.Error(), http.StatusMethodNotAllowed)
		return
	}
	if errors.Is(err, os.ErrPermission) {
		http.Error(w, "Forbidden", http.StatusForbidden)
		return
	}
	if errors.Is(err, os.ErrExist) {
		http.Error(w, "File already exists", http.StatusPreconditionFailed)
		return
	}
	if errors.Is(err, os.ErrInvalid) {
		http.Error(w, "Parent path is not a collection", http.StatusConflict)
		return
	}
	if ae, ok := domain.AsAppError(err); ok {
		http.Error(w, ae.Message, ae.HTTPStatus())
		return
	}
	if os.IsNotExist(err) {
		http.Error(w, "Not found", http.StatusNotFound)
		return
	}
	http.Error(w, "Upload failed", http.StatusConflict)
}
