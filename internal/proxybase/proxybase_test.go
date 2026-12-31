package proxybase

import (
	"bufio"
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"testing"

	"litepan/internal/domain"
	"litepan/internal/settings"
	"litepan/internal/strm"
)

func TestCleanRequestPath(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"/emby/videos/5880/stream", "/emby/videos/5880/stream"},
		{"//emby/videos/5880/stream", "/emby/videos/5880/stream"},
		{"/emby//Items/5880/PlaybackInfo", "/emby/Items/5880/PlaybackInfo"},
		{"//emby/电影/5880/stream", "/emby/电影/5880/stream"},
		{"//web/modules/htmlvideoplayer/basehtmlplayer.js", "/web/modules/htmlvideoplayer/basehtmlplayer.js"},
		{"/", "/"},
		{"", ""},
		{"/literal%20space//path", "/literal%20space/path"},
	}
	for _, tc := range cases {
		if got := CleanRequestPath(tc.in); got != tc.want {
			t.Errorf("CleanRequestPath(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestIsUpgradeRequest(t *testing.T) {
	if IsUpgradeRequest(nil) {
		t.Fatal("nil 不应判定为升级请求")
	}
	req := httptest.NewRequest(http.MethodGet, "/embywebsocket", nil)
	if IsUpgradeRequest(req) {
		t.Fatal("无 Upgrade 头不应判定为升级请求")
	}
	req.Header.Set("Upgrade", "websocket")
	if !IsUpgradeRequest(req) {
		t.Fatal("带 Upgrade 头应判定为升级请求")
	}
}

type upgradeProbe struct {
	mu     sync.Mutex
	path   string
	query  string
	header http.Header
	hits   int
}

func (p *upgradeProbe) record(r *http.Request) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.hits++
	p.path = r.URL.Path
	p.query = r.URL.RawQuery
	p.header = r.Header.Clone()
}

func (p *upgradeProbe) snapshot() (path, query string, header http.Header, hits int) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.path, p.query, p.header, p.hits
}

// newUpgradeEchoUpstream 模拟带 WebSocket 端点的上游。
func newUpgradeEchoUpstream(t *testing.T, probe *upgradeProbe) *httptest.Server {
	t.Helper()
	return httptest.NewServer(upgradeEchoHandler(probe))
}

// wsHandshake 以裸 TCP 完成一次 WebSocket 握手，返回连接与响应头/状态行。
func wsHandshake(t *testing.T, serverURL, path string) (net.Conn, *bufio.Reader, string, []string) {
	t.Helper()
	conn, err := net.Dial("tcp", strings.TrimPrefix(serverURL, "http://"))
	if err != nil {
		t.Fatalf("连接代理失败: %v", err)
	}
	req := "GET " + path + " HTTP/1.1\r\n" +
		"Host: litepan.test\r\n" +
		"Upgrade: websocket\r\n" +
		"Connection: Upgrade\r\n" +
		"Sec-WebSocket-Key: dGhlIHNhbXBsZSBub25jZQ==\r\n" +
		"Sec-WebSocket-Version: 13\r\n" +
		"X-Emby-Token: test-key\r\n\r\n"
	if _, err := conn.Write([]byte(req)); err != nil {
		t.Fatalf("发送握手失败: %v", err)
	}
	br := bufio.NewReader(conn)
	status, err := br.ReadString('\n')
	if err != nil {
		t.Fatalf("读取状态行失败: %v", err)
	}
	var headers []string
	for {
		line, err := br.ReadString('\n')
		if err != nil {
			t.Fatalf("读取响应头失败: %v", err)
		}
		headers = append(headers, strings.TrimRight(line, "\r\n"))
		if strings.TrimSpace(line) == "" {
			break
		}
	}
	return conn, br, strings.TrimSpace(status), headers
}

func TestUpgradeProxyTunnelsWebSocket(t *testing.T) {
	probe := &upgradeProbe{}
	upstream := newUpgradeEchoUpstream(t, probe)
	defer upstream.Close()

	target, err := url.Parse(upstream.URL + "/embywebsocket?api_key=k&deviceId=kodi")
	if err != nil {
		t.Fatal(err)
	}
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		NewUpgradeProxy(target, nil, nil).ServeHTTP(w, r)
	}))
	defer proxy.Close()

	conn, br, status, headers := wsHandshake(t, proxy.URL, "/embywebsocket?api_key=k&deviceId=kodi")
	defer conn.Close()

	if !strings.Contains(status, "101") {
		t.Fatalf("状态行=%q，期望 101", status)
	}
	upgradeHeader := ""
	for _, h := range headers {
		if strings.HasPrefix(strings.ToLower(h), "upgrade:") {
			upgradeHeader = h
		}
	}
	if !strings.Contains(strings.ToLower(upgradeHeader), "websocket") {
		t.Fatalf("缺少 Upgrade 响应头: %v", headers)
	}

	// 双向通道可用：写一行能拿回回显。
	if _, err := conn.Write([]byte("ping\n")); err != nil {
		t.Fatalf("写入隧道失败: %v", err)
	}
	line, err := br.ReadString('\n')
	if err != nil {
		t.Fatalf("读取隧道回显失败: %v", err)
	}
	if line != "echo:ping\n" {
		t.Fatalf("回显=%q，希望 echo:ping", line)
	}

	path, query, header, hits := probe.snapshot()
	if hits != 1 {
		t.Fatalf("上游被访问 %d 次", hits)
	}
	if path != "/embywebsocket" || query != "api_key=k&deviceId=kodi" {
		t.Fatalf("上游路径=%q query=%q", path, query)
	}
	if got := header.Get("Upgrade"); !strings.EqualFold(got, "websocket") {
		t.Fatalf("上游收到的 Upgrade=%q（应在隧道中保留）", got)
	}
	if got := header.Get("X-Emby-Token"); got != "test-key" {
		t.Fatalf("认证头未透传: %q", got)
	}
}

func TestUpgradeProxyRejectsNilTarget(t *testing.T) {
	if NewUpgradeProxy(nil, nil, nil) != nil {
		t.Fatal("目标为空时应返回 nil")
	}
}

func TestPublicBaseHandlesIPv6HostWithoutPort(t *testing.T) {
	for _, tc := range []struct {
		name, host, port, want string
	}{
		{"IPv6 无端口", "[2001:db8::1]", "8096", "http://[2001:db8::1]:8096"},
		{"IPv6 已有端口", "[2001:db8::1]:8443", "8096", "http://[2001:db8::1]:8096"},
		{"普通域名", "media.example.com", "8096", "http://media.example.com:8096"},
		{"域名已有端口", "media.example.com:8443", "8096", "http://media.example.com:8096"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := httptest.NewRequest(http.MethodGet, "http://example.test/", nil)
			r.Host = tc.host
			if got := PublicBase(r, tc.port); got != tc.want {
				t.Fatalf("PublicBase = %q，期望 %q", got, tc.want)
			}
		})
	}
}

func TestPublicBaseHandlesForwardedIPv6Host(t *testing.T) {
	r := httptest.NewRequest(http.MethodGet, "http://example.test/", nil)
	r.Header.Set("X-Forwarded-Proto", "https")
	r.Header.Set("X-Forwarded-Host", "[2001:db8::1]")
	if got, want := PublicBase(r, "8096"), "https://[2001:db8::1]:8096"; got != want {
		t.Fatalf("PublicBase = %q，期望 %q", got, want)
	}
}

type strmConfigRepo struct{ domain.ConfigRepository }

func (strmConfigRepo) All(context.Context) (map[string]string, error) {
	return map[string]string{settings.KeyStrmToken: "test-token", settings.KeyStrmSignatureEnabled: "true"}, nil
}

func TestSTRMSubpathOnlyForMediaSources(t *testing.T) {
	for _, path := range []string{
		strm.BuildPlayPath(7, "video", "影片 100%.mkv", "token", true, []byte("secret")),
		strm.BuildPathPlayPath(7, "root", "dir/demo.mkv", "demo.mkv", "token", false, nil),
	} {
		if !HasLitePanSTRMPrefix("https://media.example/litepan"+path+"?a=1") || !HasLitePanSTRMPrefix("/litepan"+path) {
			t.Fatal("未识别媒体库中的子路径链接")
		}
		if IsLitePanSTRMPath("/litepan"+path) || HasLitePanSTRMPrefix("https://media.example/watch?src="+path) {
			t.Fatal("子路径不能扩展直访路由或匹配查询参数")
		}
	}
}

func TestResolveSTRMRequest(t *testing.T) {
	cfg, err := settings.New(t.Context(), strmConfigRepo{})
	if err != nil {
		t.Fatal(err)
	}
	secret := []byte("sample-secret")
	svc := strm.NewService(strm.ServiceOptions{Settings: cfg, Secret: secret})
	const name = "示例 100%.mkv"
	byID := strm.BuildPlayPath(7, "video", name, "test-token", true, secret)
	byPath := strm.BuildPathPlayPath(7, "root", "dir/"+name, name, "test-token", true, secret)
	noSign, _, _ := strings.Cut(byPath, "/s/")
	for _, tc := range []struct {
		path   string
		status int
		calls  int
	}{
		{byID + "?x=1", 200, 0}, {byPath, 200, 1},
		{strm.BuildPathPlayPath(7, "root", "dir/"+name, name, "other", true, secret), 403, 0},
		{noSign, 403, 0}, {byPath + "x", 403, 0}, {strings.Replace(byPath, "%20", "+", 1), 403, 0},
		{"/api/strm/play/bad", 404, 0},
	} {
		calls := 0
		w := httptest.NewRecorder()
		req := httptest.NewRequest("GET", tc.path, nil)
		ref, ok := ResolveSTRMRequest(w, req, svc, func(_ context.Context, id int64, root, relative string) (string, error) {
			calls++
			if id != 7 || root != "root" || relative != "dir/"+name {
				t.Fatalf("路径信息错误: %d %s %s", id, root, relative)
			}
			return "video", nil
		})
		if w.Code != tc.status || ok != (tc.status == 200) || calls != tc.calls {
			t.Fatalf("状态 %d，解析次数 %d，期望 %d/%d", w.Code, calls, tc.status, tc.calls)
		}
		if ok && (ref.AccountID != 7 || ref.FileID != "video" || ref.FileName != name) {
			t.Fatal("播放文件信息错误")
		}
	}
	w := httptest.NewRecorder()
	if _, ok := ResolveSTRMRequest(w, httptest.NewRequest("GET", byPath, nil), svc, nil); ok || w.Code != 502 {
		t.Fatal("缺少路径解析能力应报 502")
	}
}

func TestPatchBaseHTMLPlayer(t *testing.T) {
	for _, code := range []int{304, 403, 500} {
		resp := &BufferedResponse{StatusCode: code, Header: http.Header{}, Body: []byte("original")}
		PatchBaseHTMLPlayer(resp)
		if string(resp.Body) != "original" || len(resp.Header) != 0 {
			t.Fatal("非成功响应被改写")
		}
	}
	resp := &BufferedResponse{StatusCode: http.StatusOK, Header: http.Header{"Content-Encoding": {"gzip"}}, Body: []byte(`a=mediaSource.IsRemote&&"DirectPlay"===playMethod?null:"anonymous";b=mediaSource.IsRemote && playMethod === "DirectPlay" ? null : "anonymous";`)}
	PatchBaseHTMLPlayer(resp)
	once := string(resp.Body)
	PatchBaseHTMLPlayer(resp)
	if string(resp.Body) != once || strings.Count(once, "HTMLMediaElement.prototype,'crossOrigin'") != 1 || !strings.HasSuffix(once, "a=null;b=null;") {
		t.Fatal("播放器脚本替换或重复注入异常")
	}
	if resp.Header.Get("Content-Encoding") != "" || resp.Header.Get("Cache-Control") != "no-store" || resp.Header.Get("Content-Length") != strconv.Itoa(len(resp.Body)) {
		t.Fatalf("响应头错误: %v", resp.Header)
	}
}

func TestViewerIsolation(t *testing.T) {
	r := httptest.NewRequest(http.MethodGet, "/Videos/1/stream?MediaSourceId=1", nil)
	r.Header.Set("X-Emby-Authorization", "MediaBrowser Client=\"LitePan\"")
	if PlaybackViewer(r) != "" {
		t.Fatal("客户端名称不是播放凭据")
	}
	r.Header.Set("X-Emby-Token", "viewer")
	key := PlaybackViewer(r)
	r.Header.Set("Range", "bytes=42-")
	if key == "" || PlaybackViewer(r) != key {
		t.Fatal("同一账号跳转进度应复用播放缓存")
	}
	r.Header.Set("X-Emby-Token", "other")
	if PlaybackViewer(r) == key {
		t.Fatal("不同账号不得复用缓存")
	}
}

func TestPlaybackViewerCredentials(t *testing.T) {
	key := func(query, header, value, cookie string) string {
		r := httptest.NewRequest(http.MethodGet, "/?"+query, nil)
		if header != "" {
			r.Header.Set(header, value)
		}
		if cookie != "" {
			r.Header.Set("Cookie", cookie)
		}
		return PlaybackViewer(r)
	}
	viewer := key("api_key=viewer", "", "", "")
	other := key("api_key=other", "", "", "")
	if viewer == "" || viewer == other {
		t.Fatal("不同令牌必须独立")
	}
	for _, tc := range []struct{ query, header, value string }{
		{"ApiKey=viewer", "X-Emby-Token", "viewer"},
		{"access_token=viewer", "X-MediaBrowser-Token", "viewer"},
		{"", "Authorization", `MediaBrowser Client="Web", DeviceId="abc", Token="viewer"`},
		{"api_key=viewer", "X-Emby-Authorization", `MediaBrowser Token="viewer", Client="TV"`},
	} {
		if got := key(tc.query, tc.header, tc.value, ""); got != viewer {
			t.Errorf("同一令牌经 %s 传递后缓存未命中", tc.header)
		}
	}
	for _, tc := range []struct{ query, header, value string }{
		{"api_key=viewer&api_key=other", "", ""},
		{"api_key=viewer", "X-Emby-Token", "other"},
		{"api_key=viewer", "Authorization", `MediaBrowser Token="other"`},
		{"api_key=viewer", "X-Emby-Authorization", `MediaBrowser Token="viewer", Token="other"`},
		{"api_key=viewer", "Authorization", "Bearer other"},
	} {
		if got := key(tc.query, tc.header, tc.value, ""); got == viewer || got == other {
			t.Errorf("冲突凭据与单一令牌合并，来源 %s", tc.header)
		}
	}
	for _, query := range []string{"", "api_key=viewer"} {
		got := key(query, "", "", "sid=A")
		if got == "" || got == viewer || got == key(query, "", "", "sid=B") {
			t.Error("不同 Cookie 不应共用缓存")
		}
	}
}
