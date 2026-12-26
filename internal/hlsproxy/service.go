package hlsproxy

import (
	"bufio"
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"io"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
)

const (
	// URLTTL 是签名子资源 URL 的有效期。过期的播放器可重新打开预览拿新地址。
	URLTTL = 24 * time.Hour
	// 单份 HLS 清单的读取上限。实际源常见 100–300 KiB，这里足够余量。
	maxPlaylistBytes = 4 << 20
	queryParamURL    = "u"
	queryParamExpiry = "e"
	queryParamSig    = "s"
)

var uriAttrRE = regexp.MustCompile(`URI="([^"]+)"`)

// Service 是只接受宿主签名 URL 的 HLS 网关。
type Service struct {
	secret []byte
	client *http.Client
	now    func() time.Time
}

func New(secret []byte, allowedEndpoints ...string) *Service {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = nil // 由本机校验最终拨号地址，不交由环境代理解析目标。
	transport.DisableCompression = true
	transport.ResponseHeaderTimeout = 20 * time.Second
	transport.TLSHandshakeTimeout = 15 * time.Second
	dialer := &net.Dialer{Timeout: 12 * time.Second, KeepAlive: 30 * time.Second}
	dialer.ControlContext = outboundControl(allowedEndpoints)
	transport.DialContext = dialer.DialContext
	transport.DialTLSContext = newRacingTLSContext(dialer, transport.TLSClientConfig, transport.TLSHandshakeTimeout, net.DefaultResolver.LookupIPAddr)
	transport.ForceAttemptHTTP2 = true
	return &Service{
		secret: append([]byte(nil), secret...),
		now:    time.Now,
		client: &http.Client{Transport: transport},
	}
}

// PlaybackURL 返回一个短期有效的同源 HLS 入口，后续清单和分片都经本服务。
func (s *Service) PlaybackURL(upstream string) string {
	return s.urlWithExpiry(upstream, s.now().Add(URLTTL).Unix())
}

func (s *Service) urlWithExpiry(upstream string, expires int64) string {
	q := url.Values{}
	q.Set(queryParamURL, upstream)
	q.Set(queryParamExpiry, strconv.FormatInt(expires, 10))
	q.Set(queryParamSig, s.sign(upstream, expires))
	return "/api/hls?" + q.Encode()
}

func (s *Service) sign(upstream string, expires int64) string {
	mac := hmac.New(sha256.New, s.secret)
	_, _ = io.WriteString(mac, "litepan-hls-v1\n")
	_, _ = io.WriteString(mac, upstream)
	_, _ = io.WriteString(mac, "\n")
	_, _ = io.WriteString(mac, strconv.FormatInt(expires, 10))
	return base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

func (s *Service) verify(upstream, rawExpiry, signature string) bool {
	if upstream == "" || rawExpiry == "" || signature == "" {
		return false
	}
	expires, err := strconv.ParseInt(rawExpiry, 10, 64)
	if err != nil || s.now().Unix() > expires {
		return false
	}
	expected := s.sign(upstream, expires)
	return subtle.ConstantTimeCompare([]byte(expected), []byte(signature)) == 1
}

func (s *Service) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Access-Control-Allow-Origin", "*")
	if len(s.secret) == 0 {
		http.Error(w, "HLS 网关未配置", http.StatusServiceUnavailable)
		return
	}
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		http.Error(w, "Method Not Allowed", http.StatusMethodNotAllowed)
		return
	}
	q := r.URL.Query()
	upstream := q.Get(queryParamURL)
	if !s.verify(upstream, q.Get(queryParamExpiry), q.Get(queryParamSig)) {
		http.Error(w, "HLS 链接无效或已过期", http.StatusForbidden)
		return
	}
	parsed, err := url.Parse(upstream)
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
		http.Error(w, "HLS 链接无效", http.StatusBadRequest)
		return
	}

	req, err := http.NewRequestWithContext(r.Context(), r.Method, upstream, nil)
	if err != nil {
		http.Error(w, "HLS 请求失败", http.StatusBadGateway)
		return
	}
	req.Header.Set("Accept", "*/*")
	if ua := r.UserAgent(); ua != "" {
		req.Header.Set("User-Agent", ua)
	}
	if rangeHeader := r.Header.Get("Range"); rangeHeader != "" {
		req.Header.Set("Range", rangeHeader)
	}
	resp, err := s.client.Do(req)
	if err != nil {
		http.Error(w, "HLS 上游请求失败", http.StatusBadGateway)
		return
	}
	defer resp.Body.Close()

	if r.Method == http.MethodHead {
		copyUpstreamHeaders(w.Header(), resp.Header)
		w.WriteHeader(resp.StatusCode)
		return
	}

	reader := bufio.NewReaderSize(resp.Body, 32<<10)
	isPlaylist := resp.StatusCode >= 200 && resp.StatusCode < 300 && playlistHeader(reader)
	if isPlaylist {
		body, err := io.ReadAll(io.LimitReader(reader, maxPlaylistBytes+1))
		if err != nil {
			http.Error(w, "HLS 清单读取失败", http.StatusBadGateway)
			return
		}
		if len(body) > maxPlaylistBytes {
			http.Error(w, "HLS 清单过大", http.StatusBadGateway)
			return
		}
		out := s.RewritePlaylist(string(body), resp.Request.URL)
		w.Header().Set("Content-Type", "application/vnd.apple.mpegurl; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(resp.StatusCode)
		_, _ = io.WriteString(w, out)
		return
	}

	copyUpstreamHeaders(w.Header(), resp.Header)
	w.WriteHeader(resp.StatusCode)
	_, _ = io.Copy(w, reader)
}

func playlistHeader(r *bufio.Reader) bool {
	const header = "#EXTM3U"
	const bom = "\uFEFF"
	for n := len(header); ; n = min(2*n, r.Size()) {
		b, err := r.Peek(n)
		b = bytes.TrimLeft(b, " \t\r\n")
		b = bytes.TrimPrefix(b, []byte(bom))
		if bytes.HasPrefix(b, []byte(header)) {
			return true
		}
		if err != nil || n == r.Size() || (!bytes.HasPrefix([]byte(header), b) && !bytes.HasPrefix([]byte(bom), b)) {
			return false
		}
	}
}

func copyUpstreamHeaders(dst, src http.Header) {
	for _, name := range []string{"Content-Type", "Content-Range", "Accept-Ranges", "Last-Modified", "ETag"} {
		if values := src.Values(name); len(values) > 0 {
			dst[name] = append([]string(nil), values...)
		}
	}
	if value := src.Get("Content-Length"); value != "" {
		dst.Set("Content-Length", value)
	}
}

// RewritePlaylist 重写清单里所有分片、子清单、key、init 段和媒体轨的 URI。
// 不解析播放列表语法细节之外的东西；其余标签原样保留。
func (s *Service) RewritePlaylist(content string, base *url.URL) string {
	childExpiry := s.now().Add(URLTTL).Unix()
	lines := strings.Split(strings.TrimPrefix(content, "\uFEFF"), "\n")
	for i, line := range lines {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			continue
		}
		if strings.HasPrefix(trimmed, "#") {
			if strings.Contains(trimmed, "URI=\"") {
				lines[i] = uriAttrRE.ReplaceAllStringFunc(line, func(match string) string {
					uri := strings.TrimSuffix(strings.TrimPrefix(match, `URI="`), `"`)
					return `URI="` + s.rewriteURI(base, uri, childExpiry) + `"`
				})
			}
			continue
		}
		lines[i] = s.rewriteURI(base, trimmed, childExpiry)
	}
	return strings.Join(lines, "\n")
}

func (s *Service) rewriteURI(base *url.URL, raw string, expires int64) string {
	raw = strings.TrimSpace(raw)
	if raw == "" || strings.HasPrefix(raw, "/api/hls?") {
		return raw
	}
	ref, err := url.Parse(raw)
	if err != nil || (ref.Scheme != "" && ref.Scheme != "http" && ref.Scheme != "https") {
		return raw
	}
	absolute := base.ResolveReference(ref)
	if absolute.Scheme != "http" && absolute.Scheme != "https" {
		return raw
	}
	return s.urlWithExpiry(absolute.String(), expires)
}
