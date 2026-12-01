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
	return &linkHolder{
		svc:         s,
		link:        res.Link,
		accountID:   accountID,
		fileID:      fileID,
		refreshLeft: transferRefreshes,
	}
}

// CopyOriginalFull 从头获取源文件，成功后返回实际写入的字节数。
func (s *Service) CopyOriginalFull(ctx context.Context, w io.Writer, accountID int64, fileID string, res Resolved) (int64, error) {
	if s == nil || w == nil || accountID <= 0 || fileID == "" || res.Link.URL == "" {
		return 0, domain.Errorf(domain.CodeValidation, "源文件下载参数无效")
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
	var validator string
	var lastErr error
	for try := 0; try < transferRetries; try++ {
		if try > 0 {
			if err := waitTransferRetry(ctx, (1<<min(try-1, 3))*500*time.Millisecond); err != nil {
				return 0, err
			}
		}
		resp, err := s.doFullRequest(ctx, accountID, link, dst.offset, size, validator)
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
			if got := fullCopyValidator(resp); got != validator {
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
			validator = fullCopyValidator(resp)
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
		if dst.offset > 0 && (size <= dst.offset || validator == "") {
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

func fullCopyValidator(resp *http.Response) string {
	if resp.Uncompressed || (resp.Header.Get("Content-Encoding") != "" && resp.Header.Get("Content-Encoding") != "identity") {
		return ""
	}
	if etag := resp.Header.Get("ETag"); len(etag) >= 2 && strings.HasPrefix(etag, `"`) && strings.HasSuffix(etag, `"`) {
		return etag
	}
	value := resp.Header.Get("Last-Modified")
	if _, err := http.ParseTime(value); err == nil {
		return value
	}
	return ""
}

func (s *Service) doFullRequest(ctx context.Context, accountID int64, link domain.DownloadInfo, offset, size int64, validator string) (*http.Response, error) {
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
		req.Header.Set("If-Range", validator)
	}
	resp, err := s.upstreamClient(link).Do(req)
	if err != nil {
		release()
		return nil, err
	}
	resp.Body = &rangeLimitBody{ReadCloser: resp.Body, release: release}
	return resp, nil
}
