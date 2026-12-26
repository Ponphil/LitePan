package playback

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"litepan/internal/domain"
)

func (s *Service) originalLinkHolder(accountID int64, fileID string, res Resolved) *linkHolder {
	lh := newLinkHolder(s, res.Link, accountID, fileID, "")
	lh.refreshLeft = transferRefreshes
	return lh
}

// CopyOriginalFull 下载完整源文件并返回写入的字节数。
func (s *Service) CopyOriginalFull(ctx context.Context, w io.Writer, accountID int64, fileID string, res Resolved) (int64, error) {
	localPath := res.Link.LocalPath
	if s == nil || w == nil || accountID <= 0 || fileID == "" || (res.Link.URL == "" && strings.TrimSpace(localPath) == "") {
		return 0, domain.Errorf(domain.CodeValidation, "源文件下载参数无效")
	}
	if strings.TrimSpace(localPath) != "" {
		return copyLocalOriginalFull(ctx, w, localPath)
	}
	lh := s.originalLinkHolder(accountID, fileID, res)
	link := lh.snapshot()
	size := res.File.Size
	if size <= 0 {
		size = link.Size
	}
	if size <= 0 {
		size = -1
	}
	dst := &fullCopyWriter{Writer: w}
	var etag string
	var lastErr error
	for try := 0; try < transferRetries; try++ {
		if try > 0 {
			if err := waitTransferRetry(ctx, (1<<min(try-1, 3))*500*time.Millisecond); err != nil {
				return 0, err
			}
		}
		resp, err := s.doFullRequest(ctx, accountID, link, dst.offset, size, etag)
		if err != nil {
			if ctx.Err() != nil {
				return 0, ctx.Err()
			}
			lastErr = err
			continue
		}
		if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden || resp.StatusCode == http.StatusNotFound {
			resp.Body.Close()
			fresh, refreshed, refreshErr := lh.refreshAfterFailure(ctx, link, resp.StatusCode)
			if refreshErr != nil {
				return 0, refreshErr
			}
			if refreshed {
				link = fresh
				try--
				continue
			}
			return 0, domain.Errorf(domain.CodeDriverError, "源盘下载 HTTP %d，换链次数已用尽", resp.StatusCode)
		}
		if resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode == http.StatusRequestTimeout || resp.StatusCode >= http.StatusInternalServerError {
			if resp.StatusCode == http.StatusTooManyRequests {
				s.transferLimits.coolDown(accountID, transferRetryAfter(resp.Header.Get("Retry-After")))
			}
			resp.Body.Close()
			lastErr = domain.Errorf(domain.CodeDriverError, "源盘下载 HTTP %d", resp.StatusCode)
			continue
		}
		if dst.offset > 0 {
			if err := validateTransferRange(resp, dst.offset, size-1, size); err != nil {
				resp.Body.Close()
				return 0, domain.Wrap(domain.CodeDriverError, fmt.Errorf("源盘无法安全续读：%v", err))
			}
			if got := fullCopyETag(resp); got != etag {
				resp.Body.Close()
				return 0, domain.Errorf(domain.CodeDriverError, "源文件校验标识已变化，已停止续读")
			}
		} else if resp.StatusCode != http.StatusOK {
			resp.Body.Close()
			return 0, domain.Errorf(domain.CodeDriverError, "源盘下载 HTTP %d", resp.StatusCode)
		} else {
			if resp.ContentLength >= 0 {
				size = resp.ContentLength
			}
			etag = fullCopyETag(resp)
		}
		_, err = io.Copy(dst, resp.Body)
		closeErr := resp.Body.Close()
		if dst.err != nil {
			return 0, dst.err
		}
		if ctx.Err() != nil {
			return 0, ctx.Err()
		}
		if size >= 0 && dst.offset > size {
			return 0, domain.Errorf(domain.CodeDriverError, "源文件响应超过预期大小")
		}
		if err == nil && size >= 0 && dst.offset < size {
			err = io.ErrUnexpectedEOF
		}
		if err == nil {
			return dst.offset, closeErr
		}
		lastErr = err
		if dst.offset > 0 && (size <= dst.offset || etag == "") {
			return 0, err
		}
	}
	return 0, lastErr
}

type fullCopyWriter struct {
	io.Writer
	offset int64
	err    error
}

func (w *fullCopyWriter) Write(p []byte) (int, error) {
	n, err := w.Writer.Write(p)
	w.offset += int64(n)
	if err == nil && n != len(p) {
		err = io.ErrShortWrite
	}
	w.err = err
	return n, err
}

// 续读只接受强 ETag，修改时间无法确认内容一致。
func fullCopyETag(resp *http.Response) string {
	if resp.Uncompressed || (resp.Header.Get("Content-Encoding") != "" && resp.Header.Get("Content-Encoding") != "identity") {
		return ""
	}
	values := resp.Header.Values("ETag")
	if len(values) != 1 {
		return ""
	}
	etag := values[0]
	if len(etag) < 2 || etag[0] != '"' || etag[len(etag)-1] != '"' || strings.ContainsAny(etag[1:len(etag)-1], "\" \t") {
		return ""
	}
	return etag
}

func (s *Service) doFullRequest(ctx context.Context, accountID int64, link domain.DownloadInfo, offset, size int64, etag string) (*http.Response, error) {
	_, limit := transferSettings(link)
	release, err := s.transferLimits.acquireBlocking(ctx, accountID, limit)
	if err != nil {
		return nil, err
	}
	if err := s.transferLimits.waitCoolDown(ctx, accountID); err != nil {
		release()
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, link.URL, nil)
	if err != nil {
		release()
		return nil, err
	}
	for key, values := range link.Headers {
		for _, value := range values {
			req.Header.Add(key, value)
		}
	}
	req.Header.Set("Accept-Encoding", "identity")
	req.Header.Del("Range")
	req.Header.Del("If-Range")
	if offset > 0 {
		req.Header.Set("Range", fmt.Sprintf("bytes=%d-%d", offset, size-1))
		req.Header.Set("If-Range", etag)
	}
	resp, err := s.upstreamClient(link).Do(req)
	if err != nil {
		release()
		return nil, err
	}
	resp.Body = &rangeLimitBody{ReadCloser: resp.Body, release: release}
	return resp, nil
}
