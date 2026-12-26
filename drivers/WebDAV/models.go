package webdav

import (
	"strings"
	"time"

	"github.com/studio-b12/gowebdav"

	"litepan/internal/domain"
)

func fileToItem(path, name string, size int64, isDir bool, mod time.Time) domain.FileItem {
	return domain.FileItem{
		ID:      path,
		Name:    name,
		Size:    size,
		IsDir:   isDir,
		ModTime: mod,
		IDKind:  domain.IDPath,
	}
}

func mapError(err error) error {
	if err == nil {
		return nil
	}
	msg := err.Error()
	switch {
	case gowebdav.IsErrCode(err, 401):
		return domain.Errorf(domain.CodeAuthExpired, "WebDAV 认证失败：%s", msg)
	case gowebdav.IsErrCode(err, 403):
		return domain.Errorf(domain.CodePermissionDenied, "WebDAV 权限不足：%s", msg)
	case gowebdav.IsErrNotFound(err):
		return domain.Errf(domain.CodeNotFound)
	case gowebdav.IsErrCode(err, 412):
		return domain.Errorf(domain.CodeValidation, "WebDAV 目标已存在同名条目")
	case gowebdav.IsErrCode(err, 429):
		return domain.Errorf(domain.CodeRateLimited, "WebDAV 限流：%s", msg)
	default:
		return domain.Wrap(domain.CodeDriverError, err)
	}
}

// trimSlash 只规范斜杠，空格是路径名的一部分。
func trimSlash(p string) string {
	return "/" + strings.Trim(p, "/")
}
