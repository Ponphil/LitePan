package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"path"
	"strings"
	"time"
)

const cmsUserAgent = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/122.0.0.0 Safari/537.36"

var cmsHTTPClient = &http.Client{
	Timeout:   25 * time.Second,
	Transport: newCMSHTTPTransport(),
}

func newCMSHTTPTransport() *http.Transport {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.DialContext = cmsDialContext
	return transport
}

// cmsDialContext 优先拨 IPv4。部分 IPv6 链路 TCP 能连上但 HTTPS 一直没响应，
// Happy Eyeballs 只在拨号失败时切换，连接建立后会一直卡到超时。
func cmsDialContext(ctx context.Context, network, addr string) (net.Conn, error) {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return nil, err
	}
	if net.ParseIP(host) != nil {
		return (&net.Dialer{Timeout: 10 * time.Second}).DialContext(ctx, network, addr)
	}
	ips, err := net.DefaultResolver.LookupIPAddr(ctx, host)
	if err != nil {
		return nil, err
	}
	ips = ipv4First(ips)
	var lastErr error
	for _, ip := range ips {
		attemptCtx, cancel := context.WithTimeout(ctx, 4*time.Second)
		conn, err := (&net.Dialer{Timeout: 4 * time.Second, KeepAlive: 30 * time.Second}).DialContext(attemptCtx, "tcp", net.JoinHostPort(ip.String(), port))
		cancel()
		if err == nil {
			return conn, nil
		}
		lastErr = err
	}
	if lastErr == nil {
		lastErr = fmt.Errorf("没有可用地址")
	}
	return nil, lastErr
}

func ipv4First(ips []net.IPAddr) []net.IPAddr {
	out := make([]net.IPAddr, 0, len(ips))
	for _, ip := range ips {
		if ip.IP.To4() != nil {
			out = append(out, ip)
		}
	}
	for _, ip := range ips {
		if ip.IP.To4() == nil {
			out = append(out, ip)
		}
	}
	return out
}

type cmsEpisode struct {
	Label string `json:"label"`
	URL   string `json:"url"`
}

type cmsDetail struct {
	Title    string       `json:"title"`
	Year     string       `json:"year"`
	TypeName string       `json:"type_name"`
	Episodes []cmsEpisode `json:"episodes"`
}

type cmsSearchHit struct {
	SourceID   string `json:"source_id"`
	SourceName string `json:"source_name"`
	VodID      string `json:"vod_id"`
	Title      string `json:"title"`
	Year       string `json:"year,omitempty"`
	TypeName   string `json:"type_name,omitempty"`
	Remarks    string `json:"remarks,omitempty"`
	Pic        string `json:"pic,omitempty"`
}

type cmsSearchFailure struct {
	SourceID   string `json:"source_id"`
	SourceName string `json:"source_name"`
	Error      string `json:"error"`
}

func normalizeSourceURL(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return "", fmt.Errorf("源 API 必须是 http/https 地址")
	}
	u.Fragment = ""
	return u.String(), nil
}

func cmsURL(base string, kv ...string) (string, error) {
	u, err := url.Parse(base)
	if err != nil {
		return "", err
	}
	q := u.Query()
	for i := 0; i+1 < len(kv); i += 2 {
		q.Set(kv[i], kv[i+1])
	}
	u.RawQuery = q.Encode()
	return u.String(), nil
}

func getCMS(ctx context.Context, rawURL string) (map[string]any, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", cmsUserAgent)
	req.Header.Set("Accept", "application/json")
	resp, err := cmsHTTPClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
	if err != nil {
		return nil, err
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var payload map[string]any
	if err := dec.Decode(&payload); err != nil {
		return nil, fmt.Errorf("响应不是有效 JSON：%w", err)
	}
	return payload, nil
}

func fieldText(v any) string {
	switch x := v.(type) {
	case string:
		return strings.TrimSpace(x)
	case json.Number:
		return x.String()
	case float64:
		return fmt.Sprint(x)
	case bool:
		if x {
			return "true"
		}
		return "false"
	default:
		return ""
	}
}

func textField(obj map[string]any, key string) string { return fieldText(obj[key]) }

func searchSource(ctx context.Context, source Source, keyword string) ([]cmsSearchHit, error) {
	reqURL, err := cmsURL(source.URL, "ac", "videolist", "wd", keyword, "pg", "1")
	if err != nil {
		return nil, err
	}
	callCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	payload, err := getCMS(callCtx, reqURL)
	if err != nil {
		return nil, err
	}
	list, _ := payload["list"].([]any)
	out := make([]cmsSearchHit, 0, len(list))
	for _, raw := range list {
		obj, _ := raw.(map[string]any)
		if obj == nil {
			continue
		}
		hit := cmsSearchHit{
			SourceID:   source.ID,
			SourceName: source.Name,
			VodID:      textField(obj, "vod_id"),
			Title:      textField(obj, "vod_name"),
			Year:       textField(obj, "vod_year"),
			TypeName:   textField(obj, "type_name"),
			Remarks:    textField(obj, "vod_remarks"),
			Pic:        textField(obj, "vod_pic"),
		}
		if hit.VodID != "" && hit.Title != "" {
			out = append(out, hit)
		}
	}
	return out, nil
}

func fetchDetail(ctx context.Context, sourceURL, vodID string) (*cmsDetail, error) {
	reqURL, err := cmsURL(sourceURL, "ac", "videolist", "ids", vodID)
	if err != nil {
		return nil, err
	}
	callCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	payload, err := getCMS(callCtx, reqURL)
	if err != nil {
		return nil, err
	}
	list, _ := payload["list"].([]any)
	if len(list) == 0 {
		return nil, fmt.Errorf("源站未返回详情")
	}
	obj, _ := list[0].(map[string]any)
	if obj == nil {
		return nil, fmt.Errorf("详情格式无效")
	}
	eps := parsePlayURL(textField(obj, "vod_play_url"))
	if len(eps) == 0 {
		return nil, fmt.Errorf("未解析到分集播放地址")
	}
	return &cmsDetail{
		Title:    textField(obj, "vod_name"),
		Year:     textField(obj, "vod_year"),
		TypeName: textField(obj, "type_name"),
		Episodes: eps,
	}, nil
}

func validStreamURL(raw string) bool {
	u, err := url.Parse(strings.TrimSpace(raw))
	return err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Host != ""
}

// parsePlayURL 解析苹果 CMS 的 vod_play_url：组间用 $$$，集之间用 #，集名和地址用 $ 分隔。
// 优先选择含 m3u8 的线路；没有 m3u8 时回退第一条有地址的线路。
func parsePlayURL(raw string) []cmsEpisode {
	var fallback []cmsEpisode
	for _, group := range strings.Split(raw, "$$$") {
		eps := make([]cmsEpisode, 0)
		for _, item := range strings.Split(group, "#") {
			label, addr, ok := strings.Cut(strings.TrimSpace(item), "$")
			if !ok {
				continue
			}
			addr = strings.TrimSpace(addr)
			if !validStreamURL(addr) {
				continue
			}
			eps = append(eps, cmsEpisode{Label: strings.TrimSpace(label), URL: addr})
		}
		if len(eps) == 0 {
			continue
		}
		hasHLS := false
		for _, ep := range eps {
			if strings.Contains(ep.URL, ".m3u8") {
				hasHLS = true
				break
			}
		}
		if hasHLS {
			return eps
		}
		if fallback == nil {
			fallback = eps
		}
	}
	if fallback == nil {
		return []cmsEpisode{}
	}
	return fallback
}

func mediaExt(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return ".m3u8"
	}
	ext := strings.ToLower(path.Ext(u.Path))
	switch ext {
	case ".m3u8", ".mp4", ".flv", ".webm", ".mkv", ".ts", ".m4v", ".mov":
		return ext
	default:
		return ".m3u8"
	}
}
