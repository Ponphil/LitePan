package playback

import (
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"
)

func ifRangeMatches(r *http.Request, etag string, modTime time.Time) bool {
	value := strings.TrimSpace(r.Header.Get("If-Range"))
	if value == "" {
		return true
	}
	if strings.HasPrefix(value, `"`) {
		return strings.HasPrefix(etag, `"`) && !strings.HasPrefix(etag, "W/") && value == etag
	}
	at, err := http.ParseTime(value)
	return err == nil && !modTime.IsZero() && at.Unix() == modTime.Truncate(time.Second).Unix()
}

func serveContent(w http.ResponseWriter, r *http.Request, content io.ReadSeeker, etag, name string, size int64, modTime time.Time) {
	if inm := r.Header.Get("If-None-Match"); inm != "" && inm == etag && r.Method != http.MethodHead {
		w.Header().Set("ETag", etag)
		w.WriteHeader(http.StatusNotModified)
		return
	}

	ctype := contentTypeForName(name)

	w.Header().Set("Accept-Ranges", "bytes")
	w.Header().Set("Content-Type", ctype)
	w.Header().Set("ETag", etag)
	if !modTime.IsZero() {
		w.Header().Set("Last-Modified", modTime.UTC().Format(http.TimeFormat))
	}
	if size >= 0 {
		w.Header().Set("Content-Length", strconv.FormatInt(size, 10))
	}

	rangeHdr := r.Header.Get("Range")
	if r.Method == http.MethodHead {
		w.WriteHeader(http.StatusOK)
		return
	}

	if rangeHdr != "" && size > 0 && ifRangeMatches(r, etag, modTime) {
		start, end, err := parseSingleRange(rangeHdr, size)
		if err == nil {
			if _, err := content.Seek(start, io.SeekStart); err != nil {
				http.Error(w, err.Error(), http.StatusInternalServerError)
				return
			}
			sendLen := end - start + 1
			w.Header().Set("Content-Range", byteRange{start: start, end: end}.contentRange(size))
			w.Header().Set("Content-Length", strconv.FormatInt(sendLen, 10))
			w.WriteHeader(http.StatusPartialContent)
			copyN(w, content, sendLen)
			return
		}
	}

	if _, err := content.Seek(0, io.SeekStart); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.WriteHeader(http.StatusOK)
	if size > 0 {
		copyN(w, content, size)
	} else {
		_, _ = io.Copy(w, content)
	}
}

func copyN(w io.Writer, r io.Reader, n int64) {
	bufp := copyBufPool.Get().(*[]byte)
	defer copyBufPool.Put(bufp)
	buf := *bufp
	remain := n
	for remain > 0 {
		toRead := int64(len(buf))
		if toRead > remain {
			toRead = remain
		}
		nr, err := r.Read(buf[:toRead])
		if nr > 0 {
			nw, werr := w.Write(buf[:nr])
			if nw > 0 {
				remain -= int64(nw)
			}
			if werr != nil {
				return
			}
		}
		if err != nil {
			return
		}
	}
}
