package playback

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"litepan/internal/core/driverexec"
	"litepan/internal/domain"
)

func TestPipeUpstreamRangeDoesNotRefreshAfterFinalStatusFailure(t *testing.T) {
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		requests.Add(1)
		w.WriteHeader(http.StatusForbidden)
	}))
	defer server.Close()

	drv := &transferRefreshDriver{url: server.URL}
	svc := NewService(driverexec.New(transferProvider{drv}, nil), nil)
	lh := &linkHolder{
		svc:         svc,
		link:        domain.DownloadInfo{URL: server.URL, Size: 6},
		accountID:   1,
		fileID:      "file",
		ua:          "test",
		refreshLeft: 2,
	}
	var out bytes.Buffer
	err := svc.pipeUpstreamRange(context.Background(), &out, lh, 0, 5)
	if err == nil {
		t.Fatal("两次 403 应返回错误")
	}
	if requests.Load() != 2 {
		t.Fatalf("上游请求次数 = %d，期望 2", requests.Load())
	}
	if drv.calls.Load() != 1 {
		t.Fatalf("最后一次失败不应再刷新直链，刷新次数 = %d，期望 1", drv.calls.Load())
	}
	if lh.refreshLeft != 1 {
		t.Fatalf("刷新额度剩余 = %d，期望 1", lh.refreshLeft)
	}
	if !strings.Contains(err.Error(), "403") {
		t.Fatalf("错误应带上上游状态码：%v", err)
	}
}
