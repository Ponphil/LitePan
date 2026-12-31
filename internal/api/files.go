package api

import (
	"compress/gzip"
	"net/http"
	"net/url"
	"strings"

	"litepan/internal/domain"
	"litepan/internal/playback"
)

type fileDTO struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Size    int64  `json:"size"`
	IsDir   bool   `json:"is_dir"`
	ModTime string `json:"mod_time,omitempty"`
	IDKind  string `json:"id_kind,omitempty"`
}

func fileToDTO(f domain.FileItem) fileDTO {
	dto := fileDTO{ID: f.ID, Name: f.Name, Size: f.Size, IsDir: f.IsDir}
	dto.ModTime = FormatAPITime(f.ModTime)
	dto.IDKind = apiFileIDKind(f.IDKind)
	return dto
}

func apiFileIDKind(kind domain.IDKind) string {
	if kind == domain.IDPath {
		return "path"
	}
	return ""
}

func (h *Handler) listFiles(w http.ResponseWriter, r *http.Request) {
	accID, err := parseQueryInt64(r, "account_id")
	if err != nil {
		writeErr(w, err)
		return
	}
	parent := r.URL.Query().Get("parent_id")
	path := r.URL.Query().Get("path")
	forceRefresh := r.URL.Query().Get("force_refresh") == "true"

	items, err := h.files.List(r.Context(), accID, parent, forceRefresh)
	if err != nil {
		writeErr(w, err)
		return
	}
	if h.strm != nil && path != "" && parent != "" {
		h.strm.ReconcileDirCache(r.Context(), accID, parent, path, items)
	}
	writeBrowserFileList(w, r, parent, items)
}

type gzipFileListWriter struct {
	http.ResponseWriter
	body *gzip.Writer
}

func (w gzipFileListWriter) Write(p []byte) (int, error) {
	return w.body.Write(p)
}

func writeBrowserFileList(w http.ResponseWriter, r *http.Request, parent string, items []domain.FileItem) {
	w.Header().Add("Vary", "Accept-Encoding")
	// 按条数估算大小，避免为了决定是否压缩而额外编码整份目录。
	if len(items) >= 64 && acceptsGzip(r.Header.Get("Accept-Encoding")) {
		w.Header().Set("Content-Encoding", "gzip")
		body, _ := gzip.NewWriterLevel(w, gzip.BestSpeed)
		defer body.Close()
		w = gzipFileListWriter{w, body}
	}
	writeFileList(w, parent, items)
}

func writeFileList(w http.ResponseWriter, parent string, items []domain.FileItem) {
	dtos := make([]fileDTO, 0, len(items))
	for _, it := range items {
		dtos = append(dtos, fileToDTO(it))
	}
	writeOK(w, map[string]any{"parent_id": parent, "items": dtos})
}

func (h *Handler) fileInfo(w http.ResponseWriter, r *http.Request) {
	accID, err := parseQueryInt64(r, "account_id")
	if err != nil {
		writeErr(w, err)
		return
	}
	fileID := r.URL.Query().Get("file_id")
	if fileID == "" {
		writeErr(w, domain.Errorf(domain.CodeValidation, "缺少 file_id"))
		return
	}
	info, err := h.files.Info(r.Context(), accID, fileID)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeOK(w, fileToDTO(*info))
}

// downloadFile 经播放网关解析直链：302 或 Range 代理。
func (h *Handler) downloadFile(w http.ResponseWriter, r *http.Request) {
	accID, err := parseQueryInt64(r, "account_id")
	if err != nil {
		writeErr(w, err)
		return
	}
	query := r.URL.Query()
	fileID := query.Get("file_id")
	if fileID == "" {
		writeErr(w, domain.Errorf(domain.CodeValidation, "缺少 file_id"))
		return
	}
	req := playback.Request{AccountID: accID, FileID: fileID}
	intent := playback.Intent{
		ForceProxy:   query.Get("force_proxy") == "1",
		FileName:     query.Get("file_name"),
		Inline:       query.Get("inline") == "1",
		OriginalFile: query.Get("original") == "1",
	}
	isHLS := query.Get("hls") == "1" && h.hlsProxy != nil
	if isHLS || query.Get("redirect") == "0" {
		res, err := h.playback.Resolve(r.Context(), accID, fileID, r.UserAgent(), false, !intent.OriginalFile)
		if err != nil {
			writeErr(w, err)
			return
		}
		if isHLS {
			if res.Link.URL == "" {
				writeErr(w, domain.Errorf(domain.CodeDriverError, "HLS 上游地址为空"))
				return
			}
			w.Header().Set("Cache-Control", "no-store")
			http.Redirect(w, r, h.hlsProxy.PlaybackURL(res.Link.URL), http.StatusFound)
			return
		}
		writeOK(w, map[string]any{"url": res.Link.URL})
		return
	}
	intent.FullDownload = isFileDownload(query, r.UserAgent())
	// 旧链接的下载器 UA 只影响代理分片。
	if intent.FullDownload && query.Get("download") == "1" {
		intent.OriginalFile = true
		intent.OmitRedirectBody = true
	}
	if err := h.playback.ServeHTTP(w, r, req, intent); err != nil {
		writeErr(w, err)
	}
}

func isFileDownload(query url.Values, ua string) bool {
	if query.Get("inline") == "1" || query.Get("hls") == "1" {
		return false
	}
	if query.Get("download") == "1" {
		return true
	}
	// 仅对意图不明的旧链接识别专用下载器。
	if query.Get("force_proxy") == "1" {
		return false
	}
	ua = strings.ToLower(ua)
	for _, marker := range []string{"aria2/", "aria2-next/", "neatdownloadmanager", "neat download manager", "internet download manager", "idm/"} {
		if strings.Contains(ua, marker) {
			return true
		}
	}
	return false
}
