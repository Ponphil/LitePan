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

func TestDownloadFileHLSRedirectsToSignedGateway(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/vnd.apple.mpegurl")
		_, _ = w.Write([]byte("#EXTM3U\n#EXTINF:4,\nseg.ts\n"))
	}))
	defer upstream.Close()
	drv := &hlsPreviewDriver{url: upstream.URL + "/index.m3u8"}
	playbackSvc := playback.NewService(driverexec.New(hlsPreviewProvider{drv}, nil), nil)
	h := &Handler{playback: playbackSvc, hlsProxy: hlsproxy.New([]byte("test-secret"), upstream.Listener.Addr().String())}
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
