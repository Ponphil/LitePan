// Package outboundproxy 构造主机显式出站代理的地址、绕过规则和探测结果。
//
// 这里只提供能力，不代表所有请求都默认走代理；调用方需要明确选择使用。
package outboundproxy

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"golang.org/x/net/http/httpproxy"
)

// DefaultProbeTarget 是测试代理连通性时访问的固定外网地址。
const DefaultProbeTarget = "https://example.com/"

var defaultBypass = []string{
	"localhost",
	"127.0.0.0/8",
	"::1/128",
	"10.0.0.0/8",
	"172.16.0.0/12",
	"192.168.0.0/16",
	"100.64.0.0/10",
	"169.254.0.0/16",
	"fc00::/7",
	"fe80::/10",
	".local",
	"host.docker.internal",
	"host.containers.internal",
}

// Config 是一次出站代理的解析结果。
type Config struct {
	Enabled  bool
	URL      string
	Username string
	Password string
	Bypass   string
}

// ValidateURL 校验显式代理地址。空地址由调用方决定是否允许。
func ValidateURL(raw string) error {
	_, err := parseURL(raw)
	return err
}

func parseURL(raw string) (*url.URL, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, nil
	}
	parsed, err := url.Parse(raw)
	if err != nil || parsed.Host == "" || parsed.Hostname() == "" {
		return nil, errors.New("代理地址格式不正确")
	}
	if parsed.User != nil {
		return nil, errors.New("请将代理用户名和密码填入各自的输入框，代理地址中不要包含认证信息")
	}
	switch strings.ToLower(parsed.Scheme) {
	case "http", "https", "socks5", "socks5h":
		return parsed, nil
	default:
		return nil, errors.New("代理地址只支持 http://、https://、socks5:// 或 socks5h://")
	}
}

// NormalizeBypass 统一绕过列表的分隔符并去重，供设置保存和运行时使用。
func NormalizeBypass(raw string) string {
	parts := strings.FieldsFunc(raw, func(r rune) bool {
		return r == ',' || r == ';' || r == '\n' || r == '\r'
	})
	seen := make(map[string]struct{}, len(parts))
	out := make([]string, 0, len(parts))
	for _, part := range parts {
		value := strings.ToLower(strings.TrimSpace(part))
		if value == "" {
			continue
		}
		if _, ok := seen[value]; ok {
			continue
		}
		seen[value] = struct{}{}
		out = append(out, value)
	}
	return strings.Join(out, ",")
}

// ProxyURL 返回带认证信息、可直接交给 HTTP 客户端的代理地址。
func (c Config) ProxyURL() string {
	if !c.Enabled {
		return ""
	}
	parsed, err := parseURL(c.URL)
	if err != nil || parsed == nil {
		return ""
	}
	username := strings.TrimSpace(c.Username)
	password := strings.TrimSpace(c.Password)
	if username != "" && password != "" {
		parsed.User = url.UserPassword(username, password)
	}
	return parsed.String()
}

// Ready 表示代理已启用且地址可用。
func (c Config) Ready() bool {
	return c.ProxyURL() != ""
}

// ProxyFunc 返回仅供显式接入的调用方使用的传输层代理函数。
// 未启用、未填写地址或地址无效时返回 nil，避免无意把流量导向代理。
func (c Config) ProxyFunc() func(*http.Request) (*url.URL, error) {
	proxyURL := c.ProxyURL()
	if proxyURL == "" {
		return nil
	}
	inner := (&httpproxy.Config{
		HTTPProxy:  proxyURL,
		HTTPSProxy: proxyURL,
		NoProxy:    c.noProxy(),
	}).ProxyFunc()
	return func(req *http.Request) (*url.URL, error) {
		return inner(req.URL)
	}
}

// Environment 返回插件进程使用的代理环境变量。apiBaseURL 指向主程序，
// 其主机名会加入绕过列表，避免插件回连宿主时经过代理。
func (c Config) Environment(apiBaseURL string) []string {
	proxyURL := c.ProxyURL()
	if proxyURL == "" {
		return nil
	}
	noProxy := c.noProxy(apiBaseURL)
	return []string{
		"HTTP_PROXY=" + proxyURL,
		"HTTPS_PROXY=" + proxyURL,
		"http_proxy=" + proxyURL,
		"https_proxy=" + proxyURL,
		"NO_PROXY=" + noProxy,
		"no_proxy=" + noProxy,
	}
}

func (c Config) noProxy(extra ...string) string {
	entries := make([]string, 0, len(defaultBypass)+len(extra)+8)
	entries = append(entries, defaultBypass...)
	entries = append(entries, strings.Split(NormalizeBypass(c.Bypass), ",")...)
	for _, raw := range extra {
		if host := hostFromURL(raw); host != "" {
			entries = append(entries, host)
		}
	}
	seen := make(map[string]struct{}, len(entries))
	out := make([]string, 0, len(entries))
	for _, entry := range entries {
		entry = strings.ToLower(strings.TrimSpace(entry))
		if entry == "" {
			continue
		}
		if _, ok := seen[entry]; ok {
			continue
		}
		seen[entry] = struct{}{}
		out = append(out, entry)
	}
	return strings.Join(out, ",")
}

func hostFromURL(raw string) string {
	parsed, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return ""
	}
	return parsed.Hostname()
}

// ProbeResult 是代理连通性测试的结果。
type ProbeResult struct {
	OK        bool   `json:"ok"`
	Status    int    `json:"status,omitempty"`
	ElapsedMS int64  `json:"elapsed_ms,omitempty"`
	Message   string `json:"message,omitempty"`
}

// Probe 通过 cfg 的代理访问 target；绕过列表不参与测试，确保测到代理本身。
func Probe(ctx context.Context, cfg Config, target string) ProbeResult {
	started := time.Now()
	if !cfg.Enabled {
		return ProbeResult{Message: "请先启用全局代理"}
	}
	if err := ValidateURL(cfg.URL); err != nil {
		return ProbeResult{Message: err.Error()}
	}
	proxyURL := cfg.ProxyURL()
	if proxyURL == "" {
		return ProbeResult{Message: "请先填写代理地址"}
	}
	parsed, err := url.Parse(proxyURL)
	if err != nil {
		return ProbeResult{Message: "代理地址格式不正确"}
	}
	if strings.TrimSpace(target) == "" {
		return ProbeResult{Message: "缺少测试目标"}
	}
	transport := http.DefaultTransport.(*http.Transport).Clone()
	defer transport.CloseIdleConnections()
	transport.Proxy = http.ProxyURL(parsed)
	transport.TLSHandshakeTimeout = 6 * time.Second
	client := &http.Client{Transport: transport, Timeout: 8 * time.Second}
	requestCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(requestCtx, http.MethodGet, target, nil)
	if err != nil {
		return ProbeResult{ElapsedMS: time.Since(started).Milliseconds(), Message: "测试地址无效"}
	}
	resp, err := client.Do(req)
	if err != nil {
		return ProbeResult{
			ElapsedMS: time.Since(started).Milliseconds(),
			Message:   describeProbeError(err),
		}
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4<<10))
	_ = resp.Body.Close()
	result := ProbeResult{
		OK:        resp.StatusCode >= http.StatusOK && resp.StatusCode < http.StatusBadRequest,
		Status:    resp.StatusCode,
		ElapsedMS: time.Since(started).Milliseconds(),
	}
	if !result.OK {
		result.Message = fmt.Sprintf("代理返回 HTTP %d", resp.StatusCode)
	}
	return result
}

func describeProbeError(err error) string {
	lower := strings.ToLower(err.Error())
	switch {
	case errors.Is(err, context.DeadlineExceeded), strings.Contains(lower, "timeout"):
		return "连接超时"
	case strings.Contains(lower, "connection refused"):
		return "无法连接代理，请确认地址和端口"
	case strings.Contains(lower, "no such host"):
		return "无法解析代理地址"
	case strings.Contains(lower, "certificate"), strings.Contains(lower, "tls"):
		return "代理 TLS 握手失败"
	default:
		return "代理连接失败"
	}
}
