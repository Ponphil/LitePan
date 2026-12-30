package playback

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"litepan/internal/core/driverexec"
	"litepan/internal/domain"
)

func TestPipeUpstreamRangeDoesNotRefreshOnLocalTimeout(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		drv := &transferRefreshDriver{}
		svc := NewService(driverexec.New(transferProvider{drv}, nil), nil)
		release, err := svc.rangeLimits.acquire(t.Context(), 1, 1)
		if err != nil {
			t.Fatal(err)
		}
		defer release()

		lh := newLinkHolder(svc, domain.DownloadInfo{Concurrency: 1}, 1, "file", "test")
		before := lh.refreshLeft
		start := time.Now()
		err = svc.pipeUpstreamRange(t.Context(), io.Discard, lh, 0, 5)
		if drv.calls.Load() != 0 || lh.refreshLeft != before {
			t.Fatalf("本机等待超时不应换链，刷新次数 = %d，剩余额度 = %d", drv.calls.Load(), lh.refreshLeft)
		}
		if !errors.Is(err, errRangeLimitTimeout) || time.Since(start) != acquireTimeout {
			t.Fatalf("应只等待一次并返回原超时错误，耗时 = %v，错误 = %v", time.Since(start), err)
		}
	})
}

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
