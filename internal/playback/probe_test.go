package playback

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"litepan/internal/domain"
)

func TestRequestLinkFollowsHeadThenRangeOnlyByCaller(t *testing.T) {
	var methods []string
	var rangeHeader string
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		methods = append(methods, r.Method)
		if r.Header.Get("X-Test-Header") != "probe-secret" || r.UserAgent() != "TestPlayer/1.0" {
			http.Error(w, "bad headers", http.StatusBadRequest)
			return
		}
		if r.Method == http.MethodGet {
			rangeHeader = r.Header.Get("Range")
		}
		if r.Method == http.MethodHead {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		w.Header().Set("Content-Type", "video/x-matroska")
		w.Header().Set("Content-Range", "bytes 0-0/100")
		w.Header().Set("Accept-Ranges", "bytes")
		w.WriteHeader(http.StatusPartialContent)
		_, _ = w.Write([]byte("x"))
	}))
	defer upstream.Close()
	svc := NewService(nil, nil)
	link := domain.DownloadInfo{URL: upstream.URL + "/secret-signature", Headers: http.Header{"X-Test-Header": {"probe-secret"}}}
	head := svc.requestLink(context.Background(), link, "TestPlayer/1.0", http.MethodHead, "", false)
	if head.OK || head.Status != http.StatusMethodNotAllowed || len(methods) != 1 {
		t.Fatalf("HEAD result = %+v, methods = %#v", head, methods)
	}
	result := svc.requestLink(context.Background(), link, "TestPlayer/1.0", http.MethodGet, "bytes=0-0", false)
	if !result.OK || result.Status != http.StatusPartialContent || result.Method != http.MethodGet {
		t.Fatalf("request result = %+v", result)
	}
	if len(methods) != 2 || methods[0] != http.MethodHead || methods[1] != http.MethodGet || rangeHeader != "bytes=0-0" {
		t.Fatalf("requests = %#v, range=%q", methods, rangeHeader)
	}
	if result.ContentType != "video/x-matroska" || result.ContentRange != "bytes 0-0/100" || result.AcceptRanges != "bytes" {
		t.Fatalf("headers = %+v", result)
	}
	if strings.Contains(result.ErrorCode, "secret-signature") {
		t.Fatalf("request error leaked URL: %q", result.ErrorCode)
	}
}

func TestRequestLinkDoesNotFollowNonHTTPRedirect(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Location", "file:///etc/passwd")
		w.WriteHeader(http.StatusFound)
	}))
	defer upstream.Close()
	svc := NewService(nil, nil)
	result := svc.requestLink(context.Background(), domain.DownloadInfo{URL: upstream.URL + "/video"}, "TestPlayer/1.0", http.MethodHead, "", false)
	if result.OK || result.ErrorCode != RequestErrorUnsupportedRedirect || result.Status != http.StatusFound {
		t.Fatalf("result = %+v", result)
	}
}

func TestRequestLinkNetworkErrorUsesCode(t *testing.T) {
	svc := NewService(nil, nil)
	result := svc.requestLink(context.Background(), domain.DownloadInfo{URL: "http://127.0.0.1:1/secret-signature"}, "TestPlayer/1.0", http.MethodHead, "", false)
	if result.OK || result.ErrorCode != RequestErrorNetwork {
		t.Fatalf("result = %+v", result)
	}
	if strings.Contains(result.ErrorCode, "secret-signature") {
		t.Fatalf("request error leaked URL: %q", result.ErrorCode)
	}
}

func TestRequestRejectsUnsafeMethodOrRange(t *testing.T) {
	svc := NewService(nil, nil)
	for _, tt := range []struct{ method, rangeHeader string }{
		{"DELETE", ""},
		{http.MethodHead, "bytes=0-0"},
		{http.MethodGet, "bytes=0-100"},
		{http.MethodGet, ""},
	} {
		if _, err := svc.Request(context.Background(), 1, "file", "ua", tt.method, tt.rangeHeader, false); err == nil {
			t.Fatalf("method=%q range=%q 应被拒绝", tt.method, tt.rangeHeader)
		}
	}
}

func TestRequestLinkPreservesDriverUserAgent(t *testing.T) {
	var got string
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r.UserAgent()
		if got != "QuarkClient/required" {
			http.Error(w, "bad UA", http.StatusForbidden)
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer upstream.Close()
	svc := NewService(nil, nil)
	link := domain.DownloadInfo{URL: upstream.URL, Headers: http.Header{"User-Agent": {"QuarkClient/required"}}}
	result := svc.requestLink(context.Background(), link, "Browser/UA", http.MethodHead, "", false)
	if !result.OK || result.Status != http.StatusOK {
		t.Fatalf("result = %+v", result)
	}
	if got != "QuarkClient/required" {
		t.Fatalf("driver UA was overridden: %q", got)
	}
}

func TestRequestLinkFallsBackToCallerUserAgent(t *testing.T) {
	var got string
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r.UserAgent()
		w.WriteHeader(http.StatusOK)
	}))
	defer upstream.Close()
	svc := NewService(nil, nil)
	result := svc.requestLink(context.Background(), domain.DownloadInfo{URL: upstream.URL}, "Browser/UA", http.MethodHead, "", false)
	if !result.OK || got != "Browser/UA" {
		t.Fatalf("result=%+v ua=%q", result, got)
	}
}

func TestRequestLinkAllowsExplicitUserAgentOverride(t *testing.T) {
	var got []string
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = append(got, r.UserAgent())
		w.WriteHeader(http.StatusOK)
	}))
	defer upstream.Close()
	svc := NewService(nil, nil)
	link := domain.DownloadInfo{URL: upstream.URL, Headers: http.Header{"User-Agent": {"DriverUA"}}}
	svc.requestLink(context.Background(), link, "CallerUA", http.MethodHead, "", false)
	svc.requestLink(context.Background(), link, "CallerUA", http.MethodHead, "", true)
	if len(got) != 2 || got[0] != "DriverUA" || got[1] != "CallerUA" {
		t.Fatalf("user agents = %#v", got)
	}
}
