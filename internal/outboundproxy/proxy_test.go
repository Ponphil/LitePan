package outboundproxy

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestConfigProxyURLAndBypass(t *testing.T) {
	cfg := Config{
		Enabled:  true,
		URL:      "http://127.0.0.1:7890",
		Username: "user",
		Password: "p@ss",
		Bypass:   "example.org, .internal\nfoo.test;example.org",
	}
	if got, want := cfg.ProxyURL(), "http://user:p%40ss@127.0.0.1:7890"; got != want {
		t.Fatalf("ProxyURL() = %q, want %q", got, want)
	}
	if got, want := NormalizeBypass(cfg.Bypass), "example.org,.internal,foo.test"; got != want {
		t.Fatalf("NormalizeBypass() = %q, want %q", got, want)
	}
	proxyFunc := cfg.ProxyFunc()
	if proxyFunc == nil {
		t.Fatal("ProxyFunc() 应返回代理函数")
	}
	cases := []struct {
		raw     string
		proxied bool
	}{
		{"https://api.themoviedb.org/3/search", true},
		{"http://example.org/", false},
		{"https://foo.example.org/", false},
		{"http://192.168.1.8:6800/jsonrpc", false},
		{"http://10.0.0.2/", false},
		{"http://100.64.0.2/", false},
		{"http://[fd12::1]/", false},
		{"http://station.local/", false},
		{"http://localhost:5211/", false},
		{"http://127.0.0.2/", false},
		{"http://8.8.8.8/", true},
	}
	for _, tc := range cases {
		req, err := http.NewRequest(http.MethodGet, tc.raw, nil)
		if err != nil {
			t.Fatal(err)
		}
		got, err := proxyFunc(req)
		if err != nil {
			t.Fatalf("ProxyFunc(%s): %v", tc.raw, err)
		}
		if (got != nil) != tc.proxied {
			t.Errorf("ProxyFunc(%s) = %v, want proxied=%v", tc.raw, got, tc.proxied)
		}
		if tc.proxied && (got.Scheme != "http" || got.Host != "127.0.0.1:7890") {
			t.Errorf("ProxyFunc(%s) = %v，代理目标不正确", tc.raw, got)
		}
		if tc.proxied && got.User == nil {
			t.Errorf("ProxyFunc(%s) 缺少认证信息", tc.raw)
		}
	}
}

func TestConfigEnvironment(t *testing.T) {
	cfg := Config{
		Enabled:  true,
		URL:      "http://127.0.0.1:7890",
		Username: "user",
		Password: "secret",
		Bypass:   "example.org;LOCALHOST\nlitepan.example.com",
	}
	if got := cfg.noProxy("http://litepan.example.com:5211"); got != strings.Join(defaultBypass, ",")+",example.org,litepan.example.com" {
		t.Fatalf("默认、用户和主程序的绕过地址应合并去重，实际为 %q", got)
	}
	env := cfg.Environment("http://litepan.example.com:5211")
	joined := "\n" + strings.Join(env, "\n") + "\n"
	for _, want := range []string{
		"\nHTTP_PROXY=http://user:secret@127.0.0.1:7890\n",
		"\nhttps_proxy=http://user:secret@127.0.0.1:7890\n",
		"\nno_proxy=",
		"litepan.example.com",
		"example.org",
		"127.0.0.0/8",
		"host.docker.internal",
	} {
		if !strings.Contains(joined, want) {
			t.Errorf("环境变量缺少 %q：%v", want, env)
		}
	}
	if env := (&Config{Enabled: false, URL: "http://127.0.0.1:7890"}).Environment("http://127.0.0.1:5211"); env != nil {
		t.Fatalf("未启用时不应注入环境变量：%v", env)
	}
}

func TestValidateURL(t *testing.T) {
	for _, raw := range []string{
		"http://127.0.0.1:7890",
		"https://proxy.example.com",
		"socks5://127.0.0.1:1080",
		"socks5h://proxy.example.com:1080",
		"",
	} {
		if err := ValidateURL(raw); err != nil {
			t.Errorf("ValidateURL(%q) = %v", raw, err)
		}
	}
	for _, raw := range []string{
		"127.0.0.1:7890",
		"ftp://127.0.0.1:21",
		"http://",
		"http:///missing-host",
		"http://user@proxy.example.com",
		"socks5h://user:pass@proxy.example.com:1080",
	} {
		if err := ValidateURL(raw); err == nil {
			t.Errorf("ValidateURL(%q) 应失败", raw)
		}
	}
}

func TestConfigReadyRequiresURL(t *testing.T) {
	if (Config{Enabled: true}).Ready() {
		t.Fatal("启用但没有地址时不应 Ready")
	}
	if !(Config{Enabled: true, URL: "http://127.0.0.1:7890"}).Ready() {
		t.Fatal("启用并填写地址时应 Ready")
	}
	if (Config{Enabled: false, URL: "http://127.0.0.1:7890"}).Ready() {
		t.Fatal("未启用时不应 Ready")
	}
}

func TestProbeThroughHTTPProxy(t *testing.T) {
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.Header.Set("Authorization", r.Header.Get("Proxy-Authorization"))
		if user, password, ok := r.BasicAuth(); !ok || user != "user" || password != "p@ss" {
			t.Error("代理测试未使用配置的认证信息")
		}
		if r.URL.Host != "probe.invalid" {
			http.Error(w, "unexpected target", http.StatusBadGateway)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer proxy.Close()
	result := Probe(context.Background(), Config{Enabled: true, URL: proxy.URL, Username: "user", Password: "p@ss", Bypass: "probe.invalid"}, "http://probe.invalid/path")
	if !result.OK || result.Status != http.StatusNoContent {
		t.Fatalf("Probe() = %+v", result)
	}
	if result.ElapsedMS < 0 {
		t.Fatalf("ElapsedMS = %d", result.ElapsedMS)
	}
	if got := Probe(context.Background(), Config{Enabled: false, URL: proxy.URL}, "http://probe.invalid/"); got.OK {
		t.Fatalf("未启用时代理测试不应成功：%+v", got)
	}
}

func TestProxyURLRejectsEmbeddedCredentials(t *testing.T) {
	cfg := Config{Enabled: true, URL: "http://user:pass@127.0.0.1:7890"}
	if cfg.Ready() || cfg.ProxyFunc() != nil || len(cfg.Environment("")) != 0 {
		t.Fatal("含认证信息的地址不能直接交给 TMDB 或插件")
	}
}
