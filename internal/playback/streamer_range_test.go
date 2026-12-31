package playback

import (
	"bytes"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"litepan/internal/domain"
)

// 按偏移生成内容，无需创建数 GB 的测试文件。
type rangePatternReader struct{}

func (rangePatternReader) ReadAt(p []byte, off int64) (int, error) {
	for i := range p {
		p[i] = byte((off + int64(i)) % 251)
	}
	return len(p), nil
}

func TestProxyPlaybackRanges(t *testing.T) {
	const size = int64(8<<30 + 17)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.ServeContent(w, r, "movie.iso", time.Time{}, io.NewSectionReader(rangePatternReader{}, 0, size))
	}))
	t.Cleanup(upstream.Close)
	svc := &Service{clientHTTP1: upstream.Client(), clientH2: upstream.Client()}
	res := Resolved{Link: domain.DownloadInfo{URL: upstream.URL, Size: size, ChunkSize: 4096, Concurrency: 3}}
	res.File.ID, res.File.Name, res.File.Size = "iso", "movie.iso", size

	tests := []struct {
		name, method, header string
		status               int
		ranges               [][2]int64
	}{
		{"普通跳转", "GET", "bytes=1024-2047", 206, [][2]int64{{1024, 2047}}},
		{"超过4GB并跨分片", "GET", "bytes=5368709120-5368725503", 206, [][2]int64{{5368709120, 5368725503}}},
		{"末尾开放范围", "GET", fmt.Sprintf("bytes=%d-", size-64), 206, [][2]int64{{size - 64, size - 1}}},
		{"后缀范围", "GET", "bytes=-128", 206, [][2]int64{{size - 128, size - 1}}},
		{"截断末尾", "GET", fmt.Sprintf("bytes=%d-%d", size-32, size+10), 206, [][2]int64{{size - 32, size - 1}}},
		{"同时读取头尾", "GET", "bytes=0-31,-64", 206, [][2]int64{{0, 31}, {size - 64, size - 1}}},
		{"多段乱序跳转", "GET", "bytes=5368709120-5368709151,1024-1087", 206, [][2]int64{{5368709120, 5368709151}, {1024, 1087}}},
		{"忽略无交集分段", "GET", fmt.Sprintf("bytes=%d-,10-19", size), 206, [][2]int64{{10, 19}}},
		{"越界开放范围", "GET", fmt.Sprintf("bytes=%d-", size), 416, nil},
		{"越界闭合范围", "GET", fmt.Sprintf("bytes=%d-%d", size+10, size+20), 416, nil},
		{"倒置范围", "GET", "bytes=100-50", 416, nil},
		{"HEAD忽略Range", "HEAD", "bytes=0-31,-64", 200, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := httptest.NewRequest(tt.method, "/movie.iso", nil)
			r.Header.Set("Range", tt.header)
			w := httptest.NewRecorder()
			if err := svc.serveStream(w, r, Request{AccountID: 1, FileID: "iso"}, res, "movie.iso", "test", Intent{}); err != nil {
				t.Fatal(err)
			}
			if w.Code != tt.status {
				t.Fatalf("状态=%d，期望 %d；响应头=%v", w.Code, tt.status, w.Header())
			}
			if tt.status == 416 {
				if got := w.Header().Get("Content-Range"); got != fmt.Sprintf("bytes */%d", size) {
					t.Fatalf("越界响应 Content-Range=%q", got)
				}
				return
			}
			if tt.method == "HEAD" {
				if w.Body.Len() != 0 || w.Header().Get("Content-Length") != strconv.FormatInt(size, 10) {
					t.Fatal("HEAD 应返回总大小且没有正文")
				}
				return
			}
			if w.Header().Get("Content-Length") != strconv.Itoa(w.Body.Len()) {
				t.Fatalf("声明长度 %q 与正文长度 %d 不一致", w.Header().Get("Content-Length"), w.Body.Len())
			}
			check := func(header string, body []byte, span [2]int64) {
				t.Helper()
				wantHeader := fmt.Sprintf("bytes %d-%d/%d", span[0], span[1], size)
				want := make([]byte, span[1]-span[0]+1)
				_, _ = (rangePatternReader{}).ReadAt(want, span[0])
				if header != wantHeader || !bytes.Equal(body, want) {
					t.Fatalf("范围正文不匹配：Content-Range=%q，期望 %q", header, wantHeader)
				}
			}
			if len(tt.ranges) == 1 {
				check(w.Header().Get("Content-Range"), w.Body.Bytes(), tt.ranges[0])
				return
			}
			mediaType, params, err := mime.ParseMediaType(w.Header().Get("Content-Type"))
			if err != nil || mediaType != "multipart/byteranges" || w.Header().Get("Content-Range") != "" {
				t.Fatalf("多段响应头错误：%v", w.Header())
			}
			reader := multipart.NewReader(w.Body, params["boundary"])
			for _, span := range tt.ranges {
				part, err := reader.NextPart()
				if err != nil {
					t.Fatal(err)
				}
				body, err := io.ReadAll(part)
				if err != nil {
					t.Fatal(err)
				}
				check(part.Header.Get("Content-Range"), body, span)
			}
			if _, err := reader.NextPart(); err != io.EOF {
				t.Fatalf("多段结束标记错误：%v", err)
			}
		})
	}
}

func TestSTRMMultipleRangesStillRedirect(t *testing.T) {
	r := httptest.NewRequest(http.MethodGet, "/movie.iso", nil)
	r.Header.Set("Range", "bytes=0-31,-64")
	w := httptest.NewRecorder()
	res := Resolved{Mode: domain.DownloadRedirect, Link: domain.DownloadInfo{URL: "https://cdn.example/movie.iso"}}
	if PickAction(res.Mode, res.Link, Intent{}) != ActionRedirect {
		t.Fatal("STRM 重定向模式不应改为代理")
	}
	writeRedirect(w, r, res, Intent{})
	if w.Code != http.StatusFound || w.Header().Get("Location") != res.Link.URL {
		t.Fatalf("重定向行为变化：%d %v", w.Code, w.Header())
	}
}

func TestProxyPlaybackRangeFallback(t *testing.T) {
	data := []byte("0123456789")
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.ServeContent(w, r, "movie.iso", time.Time{}, bytes.NewReader(data))
	}))
	defer upstream.Close()
	svc := &Service{clientHTTP1: upstream.Client(), clientH2: upstream.Client()}
	res := Resolved{Link: domain.DownloadInfo{URL: upstream.URL, Size: int64(len(data)), ChunkSize: 4, Concurrency: 3}}
	for _, header := range []string{"", "bytes=0-9,0-9", "bytes=" + strings.Repeat("0-0,", 32) + "0-0"} {
		r := httptest.NewRequest(http.MethodGet, "/movie.iso", nil)
		r.Header.Set("Range", header)
		w := httptest.NewRecorder()
		if err := svc.serveStream(w, r, Request{AccountID: 1}, res, "movie.iso", "test", Intent{}); err != nil {
			t.Fatal(err)
		}
		if w.Code != http.StatusOK || !bytes.Equal(w.Body.Bytes(), data) || w.Header().Get("Content-Length") != "10" {
			t.Fatalf("完整读取或过量 Range 回退错误：header=%q status=%d body=%q", header, w.Code, w.Body.String())
		}
	}
}

func TestProxyPlaybackRespectsIfRange(t *testing.T) {
	data := []byte("0123456789")
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.ServeContent(w, r, "movie.bin", time.Time{}, bytes.NewReader(data))
	}))
	defer upstream.Close()
	svc := &Service{clientHTTP1: upstream.Client(), clientH2: upstream.Client()}
	modTime := time.Date(2026, 12, 22, 2, 0, 0, 0, time.UTC)
	res := Resolved{
		Link: domain.DownloadInfo{URL: upstream.URL, Size: int64(len(data)), ChunkSize: 4, Concurrency: 3},
		File: domain.FileItem{ID: "iso", Name: "movie.bin", Size: int64(len(data)), ModTime: modTime},
	}
	for _, tt := range []struct {
		name       string
		etag       string
		ifRange    string
		wantStatus int
		wantBody   string
	}{
		{"ETag 一致", `"v2"`, `"v2"`, http.StatusPartialContent, "345"},
		{"ETag 不一致", `"v2"`, `"v1"`, http.StatusOK, "0123456789"},
		{"修改时间一致", `"v2"`, modTime.Format(http.TimeFormat), http.StatusPartialContent, "345"},
		{"修改时间不一致", `"v2"`, modTime.Add(time.Second).Format(http.TimeFormat), http.StatusOK, "0123456789"},
		{"无法校验", `"v2"`, "not-a-validator", http.StatusOK, "0123456789"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			r := httptest.NewRequest(http.MethodGet, "/movie.bin", nil)
			r.Header.Set("Range", "bytes=3-5")
			r.Header.Set("If-Range", tt.ifRange)
			w := httptest.NewRecorder()
			if err := svc.serveStream(w, r, Request{AccountID: 1, FileID: "iso"}, res, "movie.bin", "test", Intent{ETag: tt.etag}); err != nil {
				t.Fatal(err)
			}
			if w.Code != tt.wantStatus || w.Body.String() != tt.wantBody {
				t.Fatalf("Range/If-Range 结果 = %d %q，期望 %d %q", w.Code, w.Body.String(), tt.wantStatus, tt.wantBody)
			}
		})
	}
}

func TestUnknownSizeStreamsWithoutForwardingCredentials(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "" || r.Header.Get("Cookie") != "" || r.Header.Get("X-Driver") != "driver" {
			t.Errorf("上游请求头不符合预期：%v", r.Header)
		}
		w.Header().Set("Set-Cookie", "upstream=1")
		w.Header().Set("Content-Disposition", "inline")
		w.Header().Set("ETag", `"origin"`)
		w.(http.Flusher).Flush() // 不声明总长度，也忽略 Range
		_, _ = io.WriteString(w, "0123456789")
	}))
	defer upstream.Close()
	svc := &Service{clientHTTP1: upstream.Client()}
	res := Resolved{Link: domain.DownloadInfo{URL: upstream.URL, Headers: http.Header{"X-Driver": {"driver"}}}}
	for _, tc := range []struct{ method, byteRange, body string }{
		{http.MethodHead, "", ""},
		{http.MethodGet, "", "0123456789"},
		{http.MethodGet, "bytes=3-5", "0123456789"},
	} {
		r := httptest.NewRequest(tc.method, "/movie.bin", nil)
		r.Header.Set("Authorization", "Bearer client")
		r.Header.Set("Cookie", "session=client")
		r.Header.Set("Range", tc.byteRange)
		w := httptest.NewRecorder()
		if err := svc.serveStream(w, r, Request{AccountID: 1}, res, "movie.bin", "test", Intent{}); err != nil {
			t.Fatal(err)
		}
		if w.Code != http.StatusOK || w.Body.String() != tc.body || w.Header().Get("Content-Length") != "" {
			t.Fatalf("%s %q 返回 %d %q，响应头 %v", tc.method, tc.byteRange, w.Code, w.Body.String(), w.Header())
		}
		if w.Header().Get("Set-Cookie") != "" || !strings.HasPrefix(w.Header().Get("Content-Disposition"), "attachment") {
			t.Fatalf("上游响应头不应覆盖下载策略：%v", w.Header())
		}
	}
}

func TestUnknownSizeUpstreamBreakAbortsClientResponse(t *testing.T) {
	payload := strings.Repeat("0123456789", 8192)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "video/mp4")
		w.(http.Flusher).Flush()
		_, _ = io.WriteString(w, payload)
		w.(http.Flusher).Flush()
		panic(http.ErrAbortHandler)
	}))
	defer upstream.Close()

	svc := &Service{clientHTTP1: upstream.Client()}
	res := Resolved{Link: domain.DownloadInfo{URL: upstream.URL}}
	downstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = svc.serveStream(w, r, Request{AccountID: 1}, res, "movie.bin", "test", Intent{})
	}))
	defer downstream.Close()

	resp, err := downstream.Client().Get(downstream.URL + "/movie.bin")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, readErr := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK || !strings.HasPrefix(payload, string(body)) {
		t.Fatalf("断流前部分响应异常：状态 %d，body=%q", resp.StatusCode, body)
	}
	if readErr == nil {
		t.Fatal("上游断流应让客户端读到截断错误，不能正常 EOF")
	}
}

func TestUnknownSizeDelegatesIfRangeToUpstream(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Range") == "bytes=0-0" {
			w.WriteHeader(http.StatusOK) // 上游未提供文件总长度
			return
		}
		w.Header().Set("ETag", "\"origin\"")
		http.ServeContent(w, r, "movie.bin", time.Time{}, strings.NewReader("0123456789"))
	}))
	defer upstream.Close()
	svc := &Service{clientHTTP1: upstream.Client(), clientH2: upstream.Client()}
	res := Resolved{Link: domain.DownloadInfo{URL: upstream.URL}}
	for _, tc := range []struct {
		tag, body string
		status    int
	}{
		{"\"origin\"", "345", http.StatusPartialContent},
		{"\"old\"", "0123456789", http.StatusOK},
	} {
		r := httptest.NewRequest(http.MethodGet, "/movie.bin", nil)
		r.Header.Set("Range", "bytes=3-5")
		r.Header.Set("If-Range", tc.tag)
		w := httptest.NewRecorder()
		if err := svc.serveStream(w, r, Request{AccountID: 1}, res, "movie.bin", "test", Intent{}); err != nil {
			t.Fatal(err)
		}
		if w.Code != tc.status || w.Body.String() != tc.body {
			t.Fatalf("上游校验 %s 得到 %d %q", tc.tag, w.Code, w.Body.String())
		}
		if w.Header().Get("ETag") != `"origin"` || (tc.status == http.StatusPartialContent && w.Header().Get("Content-Range") != "bytes 3-5/10") {
			t.Fatalf("未知大小时应沿用上游续传信息：%v", w.Header())
		}
	}
}

func TestLocalFileRespectsIfRange(t *testing.T) {
	data := []byte("0123456789")
	modTime := time.Date(2026, 12, 22, 2, 0, 0, 0, time.UTC)
	localPath := filepath.Join(t.TempDir(), "movie.bin")
	if err := os.WriteFile(localPath, data, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(localPath, modTime, modTime); err != nil {
		t.Fatal(err)
	}
	svc := &Service{}
	res := Resolved{File: domain.FileItem{ID: "local", Name: "movie.bin", Size: int64(len(data)), ModTime: modTime}}
	etag := stableETag(res.File.ID, res.File.Size, modTime)
	for _, tt := range []struct {
		name       string
		ifRange    string
		wantStatus int
		wantBody   string
	}{
		{"ETag 一致", etag, http.StatusPartialContent, "345"},
		{"ETag 不一致", `"stale"`, http.StatusOK, "0123456789"},
		{"修改时间一致", modTime.Format(http.TimeFormat), http.StatusPartialContent, "345"},
		{"修改时间不一致", modTime.Add(time.Second).Format(http.TimeFormat), http.StatusOK, "0123456789"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			r := httptest.NewRequest(http.MethodGet, "/movie.bin", nil)
			r.Header.Set("Range", "bytes=3-5")
			r.Header.Set("If-Range", tt.ifRange)
			w := httptest.NewRecorder()
			if err := svc.serveLocalFile(w, r, res, "movie.bin", localPath, Intent{}); err != nil {
				t.Fatal(err)
			}
			if w.Code != tt.wantStatus || w.Body.String() != tt.wantBody {
				t.Fatalf("本地文件 Range/If-Range 结果 = %d %q，期望 %d %q", w.Code, w.Body.String(), tt.wantStatus, tt.wantBody)
			}
		})
	}
}

func TestLocalFileUnsatisfiableRange(t *testing.T) {
	for _, header := range []string{"bytes=10-", "bytes=20-25", "bytes=5-3"} {
		r := httptest.NewRequest(http.MethodGet, "/movie.bin", nil)
		r.Header.Set("Range", header)
		w := httptest.NewRecorder()
		serveContent(w, r, strings.NewReader("0123456789"), "", "movie.bin", 10, time.Time{})
		if w.Code != http.StatusRequestedRangeNotSatisfiable || w.Header().Get("Content-Range") != "bytes */10" ||
			w.Header().Get("Content-Length") == "10" || w.Body.Len() != 0 {
			t.Fatalf("本地文件 %s 返回 %d %v，响应体长度 %d", header, w.Code, w.Header(), w.Body.Len())
		}
	}
}

func TestLocalFileUsesLiveModTimeForIfRange(t *testing.T) {
	localPath := filepath.Join(t.TempDir(), "movie.bin")
	oldMod := time.Date(2026, 12, 22, 2, 0, 0, 0, time.UTC)
	if err := os.WriteFile(localPath, []byte("abcd"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(localPath, oldMod, oldMod); err != nil {
		t.Fatal(err)
	}
	res := Resolved{File: domain.FileItem{ID: "local", Name: "movie.bin", Size: 4, ModTime: oldMod}}
	if err := os.WriteFile(localPath, []byte("WXYZ"), 0o644); err != nil {
		t.Fatal(err)
	}
	newMod := oldMod.Add(time.Minute)
	if err := os.Chtimes(localPath, newMod, newMod); err != nil {
		t.Fatal(err)
	}
	r := httptest.NewRequest(http.MethodGet, "/movie.bin", nil)
	r.Header.Set("Range", "bytes=1-2")
	r.Header.Set("If-Range", stableETag("local", 4, oldMod))
	w := httptest.NewRecorder()
	if err := (&Service{}).serveLocalFile(w, r, res, "movie.bin", localPath, Intent{}); err != nil {
		t.Fatal(err)
	}
	if w.Code != http.StatusOK || w.Body.String() != "WXYZ" {
		t.Fatalf("本地同大小换版后旧 If-Range 应回完整新内容，实际 %d %q", w.Code, w.Body.String())
	}
}

func TestStableETagUsesSubsecondModTimeAndWeakWithoutVersion(t *testing.T) {
	mod := time.Date(2026, 12, 22, 2, 0, 0, 100000000, time.UTC)
	earlier := stableETag("file", 6, mod)
	later := stableETag("file", 6, mod.Add(time.Nanosecond))
	if earlier == later {
		t.Fatalf("同秒内修改时间变化应产生不同 ETag：%q", earlier)
	}
	noVersion := stableETag("file", 6, time.Time{})
	if !strings.HasPrefix(noVersion, `W/`) {
		t.Fatalf("缺少修改时间时应使用弱 ETag：%q", noVersion)
	}
	req := httptest.NewRequest(http.MethodGet, "/movie.bin", nil)
	req.Header.Set("If-Range", noVersion)
	if ifRangeMatches(req, noVersion, time.Time{}) {
		t.Fatal("无法验证版本时不应接受 If-Range 续传")
	}
}

func TestKnownSizeBreakAbortsCommittedResponse(t *testing.T) {
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(500) }))
	defer up.Close()
	s := &Service{clientHTTP1: up.Client()}
	for _, value := range []string{"", "bytes=1-5", "bytes=0-1,4-5"} {
		t.Run(value, func(t *testing.T) {
			req := httptest.NewRequest("GET", "/", nil)
			req.Header.Set("Range", value)
			w := httptest.NewRecorder()
			defer func() {
				if got := recover(); got != http.ErrAbortHandler {
					t.Fatalf("已提交的响应未中断 %v", got)
				}
			}()
			_ = s.serveStream(w, req, Request{AccountID: 1, FileID: "f"}, Resolved{Link: domain.DownloadInfo{URL: up.URL, Size: 8}}, "f", "test", Intent{})
		})
	}
}
