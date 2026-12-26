package hlsproxy

import (
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"strings"
	"testing"
	"time"
)

func TestSignedURLExpiryAndTamper(t *testing.T) {
	svc := New([]byte("secret"))
	now := time.Now()
	svc.now = func() time.Time { return now }
	path := svc.PlaybackURL("https://example.com/a.m3u8")
	u, err := url.Parse(path)
	if err != nil {
		t.Fatal(err)
	}
	q := u.Query()
	if !svc.verify(q.Get("u"), q.Get("e"), q.Get("s")) {
		t.Fatal("fresh signed URL should verify")
	}
	if svc.verify("https://evil.example/x", q.Get("e"), q.Get("s")) {
		t.Fatal("changed URL must not verify")
	}
	if svc.verify(q.Get("u"), q.Get("e"), q.Get("s")+"x") {
		t.Fatal("tampered signature must not verify")
	}
	svc.now = func() time.Time { return now.Add(URLTTL + time.Minute) }
	if svc.verify(q.Get("u"), q.Get("e"), q.Get("s")) {
		t.Fatal("expired URL must not verify")
	}
}

func TestRewritePlaylistAllURIForms(t *testing.T) {
	svc := New([]byte("secret"))
	base, _ := url.Parse("https://cdn.example.com/vod/index.m3u8")
	in := strings.Join([]string{
		"#EXTM3U",
		`#EXT-X-MEDIA:TYPE=AUDIO,GROUP-ID="a",NAME="en",URI="audio/en.m3u8"`,
		`#EXT-X-KEY:METHOD=AES-128,URI="key.bin",IV=0x01`,
		`#EXT-X-MAP:URI="init.mp4"`,
		"#EXT-X-STREAM-INF:BANDWIDTH=1000",
		"720p/index.m3u8",
		"#EXTINF:4,",
		"seg/one.ts",
		"#EXTINF:4,",
		"https://other.example.com/two.ts?x=1",
	}, "\n")
	out := svc.RewritePlaylist(in, base)
	if got := svc.RewritePlaylist("\uFEFF"+in, base); !strings.HasPrefix(got, "#EXTM3U\n") {
		t.Fatalf("BOM 破坏了清单首行：%q", strings.SplitN(got, "\n", 2)[0])
	}
	lines := strings.Split(out, "\n")
	for _, line := range []string{lines[1], lines[2], lines[3], lines[5], lines[7], lines[9]} {
		if !strings.Contains(line, "/api/hls?") {
			t.Fatalf("URI not rewritten: %q", line)
		}
	}
	audioURI := strings.TrimSuffix(strings.SplitN(lines[1], `URI="`, 2)[1], `"`)
	audioURL, _ := url.Parse(audioURI)
	if audioURL.Query().Get("u") != "https://cdn.example.com/vod/audio/en.m3u8" {
		t.Fatalf("media URI resolved wrong: %q", audioURL.Query().Get("u"))
	}
	outURL, _ := url.Parse(lines[9])
	if outURL.Query().Get("u") != "https://other.example.com/two.ts?x=1" {
		t.Fatalf("absolute URI resolved wrong: %q", outURL.Query().Get("u"))
	}
	keyURI := strings.TrimSuffix(strings.SplitN(lines[2], `URI="`, 2)[1], `",IV=0x01`)
	keyURL, _ := url.Parse(keyURI)
	if keyURL.Path != "/api/hls" || keyURL.Query().Get("u") != "https://cdn.example.com/vod/key.bin" {
		t.Fatalf("key URI not rewritten in tag: %q", lines[2])
	}
}

type hlsTestUpstream struct {
	server *httptest.Server
	hits   map[string]int
}

func newHLSTestUpstream(t *testing.T) *hlsTestUpstream {
	t.Helper()
	u := &hlsTestUpstream{hits: map[string]int{}}
	u.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u.hits[r.URL.Path]++
		switch r.URL.Path {
		case "/vod/master.m3u8":
			w.Header().Set("Content-Type", "application/vnd.apple.mpegurl")
			_, _ = w.Write([]byte("#EXTM3U\n#EXT-X-STREAM-INF:BANDWIDTH=1000\nvariants/720.m3u8\n"))
		case "/vod/variants/720.m3u8":
			w.Header().Set("Content-Type", "application/vnd.apple.mpegurl")
			_, _ = w.Write([]byte("#EXTM3U\n#EXT-X-KEY:METHOD=AES-128,URI=\"../../keys/k.bin\"\n#EXTINF:4,\n../seg/one.ts\n#EXT-X-ENDLIST\n"))
		case "/keys/k.bin":
			w.Header().Set("Content-Type", "application/octet-stream")
			_, _ = w.Write([]byte("0123456789abcdef"))
		case "/vod/seg/one.ts":
			if r.Header.Get("Range") == "bytes=0-1" {
				w.Header().Set("Content-Range", "bytes 0-1/4")
				w.WriteHeader(http.StatusPartialContent)
				_, _ = w.Write([]byte{0x47, 0x40})
				return
			}
			w.Header().Set("Content-Type", "video/mp2t")
			_, _ = w.Write([]byte{0x47, 0x40, 0x11, 0x10})
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(u.server.Close)
	return u
}

func getGateway(t *testing.T, svc *Service, path string, hdr http.Header) (int, string) {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, path, nil)
	for k, v := range hdr {
		req.Header[k] = v
	}
	w := httptest.NewRecorder()
	svc.ServeHTTP(w, req)
	return w.Code, w.Body.String()
}

func TestGatewayRewritesAndProxiesHLS(t *testing.T) {
	up := newHLSTestUpstream(t)
	svc := New([]byte("secret"), up.server.Listener.Addr().String())
	masterPath := svc.PlaybackURL(up.server.URL + "/vod/master.m3u8")
	code, master := getGateway(t, svc, masterPath, nil)
	if code != http.StatusOK || !strings.Contains(master, "/api/hls?") {
		t.Fatalf("master status=%d body=%q", code, master)
	}
	// Extract the rewritten variant URL from the master and download it through the gateway.
	lines := strings.Split(strings.TrimSpace(master), "\n")
	variantPath := lines[len(lines)-1]
	code, variant := getGateway(t, svc, variantPath, nil)
	if code != http.StatusOK || !strings.Contains(variant, `URI="/api/hls?`) {
		t.Fatalf("variant status=%d body=%q", code, variant)
	}
	// Find the rewritten segment line and request it with Range; upstream should see the Range.
	segPath := ""
	for _, line := range strings.Split(variant, "\n") {
		if strings.HasPrefix(line, "/api/hls?") {
			segPath = line
		}
	}
	if segPath == "" {
		t.Fatal("no rewritten segment")
	}
	code, body := getGateway(t, svc, segPath, http.Header{"Range": []string{"bytes=0-1"}})
	if code != http.StatusPartialContent || len(body) != 2 {
		t.Fatalf("segment range status=%d bodylen=%d", code, len(body))
	}
	if up.hits["/vod/seg/one.ts"] != 1 || up.hits["/vod/variants/720.m3u8"] != 1 || up.hits["/vod/master.m3u8"] != 1 {
		t.Fatalf("unexpected upstream hits: %#v", up.hits)
	}
	// Key is an URI attribute that resolves to ../../keys/k.bin; proxy it through the gateway.
	keyStart := strings.Index(variant, `URI="`) + len(`URI="`)
	keyEnd := strings.Index(variant[keyStart:], `"`) + keyStart
	keyPath := variant[keyStart:keyEnd]
	code, key := getGateway(t, svc, keyPath, nil)
	if code != http.StatusOK || key != "0123456789abcdef" {
		t.Fatalf("key status=%d key=%q", code, key)
	}
	if up.hits["/keys/k.bin"] != 1 {
		t.Fatalf("key not fetched: %#v", up.hits)
	}
}

func TestMediaDialPolicy(t *testing.T) {
	for _, ip := range []string{"127.0.0.1", "::1", "::ffff:192.168.0.1", "100.64.0.1", "169.254.1.1", "fd00::1", "fe80::1", "0.0.0.1", "64:ff9b::1"} {
		if publicMediaIP(netip.MustParseAddr(ip)) {
			t.Errorf("错误放行 %s", ip)
		}
	}
	for _, ip := range []string{"93.184.216.34", "2606:4700:4700::1111"} {
		if !publicMediaIP(netip.MustParseAddr(ip)) {
			t.Errorf("错误拦截 %s", ip)
		}
	}
	dst := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { t.Error("未放行的端点收到请求") }))
	defer dst.Close()
	src := httptest.NewServer(http.RedirectHandler(dst.URL, http.StatusFound))
	defer src.Close()
	svc := New([]byte("secret"), src.Listener.Addr().String())
	for _, target := range []string{src.URL, dst.URL} {
		if code, _ := getGateway(t, svc, svc.PlaybackURL(target), nil); code != http.StatusBadGateway {
			t.Errorf("地址或重定向未被拦截：%d", code)
		}
	}
}

func TestMislabeledRangeSegmentStreamsInFull(t *testing.T) {
	body := strings.Repeat("x", maxPlaylistBytes+100)
	src := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/vnd.apple.mpegurl")
		w.Header().Set("Content-Range", "bytes 0-4194403/5000000")
		w.WriteHeader(http.StatusPartialContent)
		_, _ = w.Write([]byte(body))
	}))
	defer src.Close()
	svc := New([]byte("secret"), src.Listener.Addr().String())
	code, got := getGateway(t, svc, svc.PlaybackURL(src.URL), http.Header{"Range": {"bytes=0-4194403"}})
	if code != http.StatusPartialContent || got != body {
		t.Fatalf("分片状态 %d，长度 %d，期望 %d", code, len(got), len(body))
	}
}

func TestGatewayRejectsBadSignature(t *testing.T) {
	up := newHLSTestUpstream(t)
	svc := New([]byte("secret"))
	path := svc.PlaybackURL(up.server.URL + "/vod/master.m3u8")
	path += "x"
	code, _ := getGateway(t, svc, path, nil)
	if code != http.StatusForbidden {
		t.Fatalf("bad signature status=%d", code)
	}
	if up.hits["/vod/master.m3u8"] != 0 {
		t.Fatalf("upstream hit on invalid request")
	}
}
