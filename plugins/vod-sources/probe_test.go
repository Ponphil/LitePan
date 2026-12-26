package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func probeTestServer(t *testing.T, loseCORS string) *httptest.Server {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if loseCORS == r.URL.Path {
			w.Header().Set("Content-Type", "application/vnd.apple.mpegurl")
			_, _ = w.Write([]byte("#EXTM3U\n"))
			return
		}
		w.Header().Set("Access-Control-Allow-Origin", "*")
		switch r.URL.Path {
		case "/master.m3u8":
			w.Header().Set("Content-Type", "application/vnd.apple.mpegurl")
			_, _ = w.Write([]byte("#EXTM3U\n#EXT-X-STREAM-INF:BANDWIDTH=1000\nvariant.m3u8\n"))
		case "/variant.m3u8":
			w.Header().Set("Content-Type", "application/vnd.apple.mpegurl")
			_, _ = w.Write([]byte("#EXTM3U\n#EXT-X-KEY:METHOD=AES-128,URI=\"key.bin\"\n#EXTINF:4,\nseg.ts\n"))
		case "/key.bin":
			_, _ = w.Write([]byte("0123456789abcdef"))
		case "/seg.ts":
			if strings.Contains(r.Header.Get("Range"), "bytes=") {
				w.WriteHeader(http.StatusPartialContent)
			}
			_, _ = w.Write([]byte{0x47})
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(server.Close)
	return server
}

func TestProbeStreamHLSValidation(t *testing.T) {
	server := probeTestServer(t, "")
	out := probeStreamURL(context.Background(), server.URL+"/master.m3u8", "http://127.0.0.1:5211")
	if !out.Playable || !out.HLS {
		t.Fatalf("expected playable HLS: %+v", out)
	}
	missingMaster := probeTestServer(t, "/master.m3u8")
	out = probeStreamURL(context.Background(), missingMaster.URL+"/master.m3u8", "http://127.0.0.1:5211")
	if out.Playable || out.CORS {
		t.Fatalf("missing CORS should not be playable: %+v", out)
	}
	missingSeg := probeTestServer(t, "/seg.ts")
	out = probeStreamURL(context.Background(), missingSeg.URL+"/master.m3u8", "http://127.0.0.1:5211")
	if out.Playable {
		t.Fatalf("missing segment CORS should not be playable: %+v", out)
	}
	server.Close()
	out = probeStreamURL(context.Background(), server.URL+"/master.m3u8", "http://127.0.0.1:5211")
	if out.Playable || out.Message == "" {
		t.Fatalf("closed server should fail: %+v", out)
	}
}
