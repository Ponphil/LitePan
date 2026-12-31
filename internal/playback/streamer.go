package playback

import (
	"fmt"
	"net/http"
	"strings"
)

func (s *Service) serveStream(w http.ResponseWriter, r *http.Request, req Request, res Resolved, fileName, ua string, intent Intent) error {
	name := strings.TrimSpace(fileName)
	if name == "" {
		name = strings.TrimSpace(res.File.Name)
	}
	if name == "" {
		name = strings.TrimSpace(res.Link.FileName)
	}
	if name == "" {
		name = "download"
	}

	if localPath := res.Link.LocalPath; strings.TrimSpace(localPath) != "" {
		return s.serveLocalFile(w, r, res, name, localPath, intent)
	}

	lh := newLinkHolder(s, res.Link, req.AccountID, req.FileID, ua)
	lh.playback = intent.allowsPlaybackResolve()
	lh.skipRangeLimit = intent.SkipRangeLimit
	lh.fullDownload = intent.FullDownload
	partSize := res.Link.ChunkSize
	if partSize <= 0 {
		partSize = defaultPartSize
	}
	size := res.File.Size
	if size <= 0 && res.Link.Size > 0 {
		size = res.Link.Size
	}
	if size <= 0 {
		if probed, err := s.probeSizeViaRange0(r.Context(), lh); err == nil {
			size = probed
		} else {
			size = -1
		}
	}

	modTime := res.File.ModTime
	etag := intent.ETag
	if etag == "" {
		etag = stableETag(res.File.ID, size, modTime)
	}
	ctype := contentTypeForName(name)
	inline := intent.Inline && isInlinePreviewType(ctype)
	disp := contentDisposition(name, inline)
	headers := streamHeaders{
		contentType:        ctype,
		etag:               etag,
		contentDisposition: disp,
		acceptRanges:       true,
		modTime:            modTime,
	}

	if r.Method == http.MethodHead {
		headers.contentLength = size
		writeStreamHeaders(w, headers)
		w.WriteHeader(http.StatusOK)
		return nil
	}

	rangeHdr := strings.TrimSpace(r.Header.Get("Range"))
	if inm := r.Header.Get("If-None-Match"); inm != "" && inm == etag && rangeHdr == "" {
		w.Header().Set("ETag", etag)
		w.WriteHeader(http.StatusNotModified)
		return nil
	}

	// 无法探测大小时，续传使用的是上游 ETag，由上游校验 If-Range。
	if size < 0 {
		return s.streamUnknownSize(w, r, lh, headers, rangeHdr)
	}
	status, start, end := http.StatusOK, int64(0), size-1
	if rangeHdr != "" && ifRangeMatches(r, etag, modTime) {
		ranges, perr := parseRanges(rangeHdr, size)
		if perr != nil {
			w.Header().Set("Content-Range", fmt.Sprintf("bytes */%d", size))
			w.WriteHeader(http.StatusRequestedRangeNotSatisfiable)
			return nil
		}
		if len(ranges) > 1 {
			return s.streamMultipartRanges(w, r, lh, ranges, size, partSize, headers)
		}
		if len(ranges) == 1 {
			ra := ranges[0]
			status, start, end = http.StatusPartialContent, ra.start, ra.end
			headers.contentRange = ra.contentRange(size)
		}
	}
	headers.contentLength = end - start + 1
	writeStreamHeaders(w, headers)
	w.WriteHeader(status)
	// 已提交媒体响应，不能让上层把错误文本写入文件。
	if err := s.streamUpstreamBody(r.Context(), w, lh, start, end, partSize); err != nil {
		if r.Context().Err() != nil {
			return err
		}
		panic(http.ErrAbortHandler)
	}
	return nil
}

// SVG 可能含脚本，不 inline
func isInlinePreviewType(contentType string) bool {
	return strings.HasPrefix(contentType, "video/") ||
		strings.HasPrefix(contentType, "audio/") ||
		contentType == "application/vnd.apple.mpegurl" ||
		(strings.HasPrefix(contentType, "image/") && contentType != "image/svg+xml")
}
