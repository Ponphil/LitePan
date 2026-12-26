package dav

import (
	"mime"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"litepan/internal/domain"
)

func TestHeadDirectoryAndFileHeaders(t *testing.T) {
	mod := time.Date(2026, 12, 21, 10, 0, 0, 0, time.UTC)
	s := newMoveTestServer(t, &moveTestDriver{children: map[string][]domain.FileItem{"": {
		{ID: "dir", Name: "目录", IsDir: true}, {ID: "file", Name: "movie.mp4", Size: 8, ModTime: mod}, {ID: "unknown", Name: "unknown-extension", Size: 8, ModTime: mod},
	}}})
	for path, typ := range map[string]string{"/dav/": "httpd/unix-directory", "/dav/盘": "httpd/unix-directory", "/dav/盘/目录": "httpd/unix-directory", "/dav/盘/movie.mp4": mime.TypeByExtension(".mp4"), "/dav/盘/unknown-extension": "application/octet-stream"} {
		w := httptest.NewRecorder()
		if !s.serveRead(w, httptest.NewRequest(http.MethodHead, path, nil)) || w.Code != http.StatusOK || w.Body.Len() != 0 || w.Header().Get("Content-Type") != typ {
			t.Errorf("HEAD %s：%d %v，正文 %q", path, w.Code, w.Header(), w.Body.String())
		}
		if typ != "httpd/unix-directory" && (w.Header().Get("ETag") == "" || w.Header().Get("Content-Length") != "8" || w.Header().Get("Accept-Ranges") != "bytes" || w.Header().Get("Last-Modified") != mod.Format(http.TimeFormat)) {
			t.Errorf("文件 HEAD 缺少响应元数据：%v", w.Header())
		}
	}
}

func TestFileInfoFromNode(t *testing.T) {
	mod := time.Date(2026, 12, 21, 10, 0, 0, 0, time.UTC)

	tests := []struct {
		name     string
		node     Node
		wantName string
		wantDir  bool
	}{
		{
			name: "普通文件",
			node: Node{Item: domain.FileItem{
				ID: "file-1", Name: "电影.mkv", Size: 100, ModTime: mod,
			}},
			wantName: "电影.mkv",
			wantDir:  false,
		},
		{
			name: "普通目录",
			node: Node{Item: domain.FileItem{
				ID: "dir-1", Name: "电影", IsDir: true, ModTime: mod,
			}},
			wantName: "电影",
			wantDir:  true,
		},
		{
			name: "根目录",
			node: Node{
				IsRoot: true,
				Item:   domain.FileItem{Name: "ignored", ModTime: mod},
			},
			wantName: "/",
			wantDir:  true,
		},
		{
			name: "账号目录",
			node: Node{
				IsAccount: true,
				Item:      domain.FileItem{Name: "115 网盘", ModTime: mod},
			},
			wantName: "115 网盘",
			wantDir:  true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := fileInfoFromNode(&tt.node)
			if got.Name() != tt.wantName {
				t.Fatalf("名称 = %q，期望 %q", got.Name(), tt.wantName)
			}
			if got.IsDir() != tt.wantDir {
				t.Fatalf("IsDir = %v，期望 %v", got.IsDir(), tt.wantDir)
			}
			wantMode := os.FileMode(0o644)
			if tt.wantDir {
				wantMode = os.ModeDir | 0o755
			}
			if got.Mode() != wantMode {
				t.Fatalf("Mode = %v，期望 %v", got.Mode(), wantMode)
			}
			if got.ModTime() != mod {
				t.Fatalf("ModTime = %v，期望 %v", got.ModTime(), mod)
			}
		})
	}
}
