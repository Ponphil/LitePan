package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"litepan/internal/core/driverexec"
	"litepan/internal/domain"
	"litepan/internal/driver"
	"litepan/internal/hlsproxy"
	"litepan/internal/playback"
)

type hlsPreviewProvider struct{ drv driver.Driver }

func (p hlsPreviewProvider) Get(context.Context, int64) (driver.Driver, error) { return p.drv, nil }

type hlsPreviewDriver struct{ url string }

func (d *hlsPreviewDriver) Config() driver.Config      { return driver.Config{Name: "hls-preview-test"} }
func (d *hlsPreviewDriver) GetAddition() any           { return nil }
func (d *hlsPreviewDriver) Init(context.Context) error { return nil }
func (d *hlsPreviewDriver) Drop(context.Context) error { return nil }
func (d *hlsPreviewDriver) Ping(context.Context) error { return nil }
func (d *hlsPreviewDriver) ListFiles(context.Context, string) ([]domain.FileItem, error) {
	return nil, nil
}
func (d *hlsPreviewDriver) ResolveDownload(context.Context, driver.DownloadRequest) (*domain.DownloadInfo, error) {
	return &domain.DownloadInfo{URL: d.url, FileName: "index.m3u8", Size: 100}, nil
}

func TestDownloadFileOriginalAndPreview(t *testing.T) {
	svc := playback.NewService(driverexec.New(hlsPreviewProvider{&hlsPreviewDriver{}}, nil), nil)
	svc.SetDownloadResolverHook(func(_ context.Context, _ int64, _, _, _ string, media bool) (*domain.DownloadInfo, bool, error) {
		name := "original.mkv"
		if media {
			name = "preview.m3u8"
		}
		return &domain.DownloadInfo{URL: "https://example.com/" + name, Mode: domain.DownloadRedirect, FileName: name, Size: 100}, true, nil
	})
	h := Handler{playback: svc}
	for _, tc := range []struct {
		query, ua, name string
		emptyBody       bool
	}{
		{"download=1", "Chrome", "original.mkv", true},
		{"download=1", "aria2-next/2.8.6", "original.mkv", true},
		{"inline=1&original=1", "Chrome", "original.mkv", false},
		{"inline=1", "Chrome", "preview.m3u8", false},
		{"download=1&inline=1", "Chrome", "preview.m3u8", false},
		{"", "aria2/1.37", "preview.m3u8", false},
	} {
		r := httptest.NewRequest("GET", "/api/files/download?account_id=1&file_id=f1&"+tc.query, nil)
		r.Header.Set("User-Agent", tc.ua)
		w := httptest.NewRecorder()
		h.downloadFile(w, r)
		if w.Code != http.StatusFound || w.Header().Get("Location") != "https://example.com/"+tc.name || (w.Body.Len() == 0) != tc.emptyBody {
			t.Errorf("%s %s 跳转异常：%d %s 正文 %d 字节", tc.query, tc.ua, w.Code, w.Header().Get("Location"), w.Body.Len())
		}
	}
}

func TestRawPreviewBypassesPlayback(t *testing.T) {
	drv := &hlsPreviewDriver{url: "https://example.com/a.srt"}
	svc := playback.NewService(driverexec.New(hlsPreviewProvider{drv}, nil), nil)
	svc.SetDownloadResolverHook(func(_ context.Context, _ int64, _, _, _ string, media bool) (*domain.DownloadInfo, bool, error) {
		if media {
			t.Error("字幕预览不应允许替换播放流")
		}
		return nil, false, nil
	})
	h := Handler{playback: svc}
	r := httptest.NewRequest(http.MethodHead, "/api/files/download?account_id=1&file_id=f1&force_proxy=1&original=1&file_name=a.srt", nil)
	w := httptest.NewRecorder()
	h.downloadFile(w, r)
	if w.Code != http.StatusOK || w.Header().Get("Content-Length") != "100" {
		t.Fatalf("原文件预览失败：%d %v", w.Code, w.Header())
	}
}

func TestDownloadFileHLSRedirectsToSignedGateway(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/vnd.apple.mpegurl")
		_, _ = w.Write([]byte("#EXTM3U\n#EXTINF:4,\nseg.ts\n"))
	}))
	defer upstream.Close()
	drv := &hlsPreviewDriver{url: upstream.URL + "/index.m3u8"}
	playbackSvc := playback.NewService(driverexec.New(hlsPreviewProvider{drv}, nil), nil)
	h := &Handler{playback: playbackSvc, hlsProxy: hlsproxy.New([]byte("test-secret"))}
	req := httptest.NewRequest(http.MethodGet, "/api/files/download?account_id=1&file_id=f1&hls=1", nil)
	rec := httptest.NewRecorder()
	h.downloadFile(rec, req)
	if rec.Code != http.StatusFound {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	loc := rec.Header().Get("Location")
	if !strings.HasPrefix(loc, "/api/hls?") {
		t.Fatalf("Location=%q", loc)
	}
	rec2 := httptest.NewRecorder()
	h.hlsProxy.ServeHTTP(rec2, httptest.NewRequest(http.MethodGet, loc, nil))
	body := rec2.Body.String()
	if rec2.Code != http.StatusOK || !strings.Contains(body, "/api/hls?") {
		t.Fatalf("gateway status=%d body=%q", rec2.Code, body)
	}
}
