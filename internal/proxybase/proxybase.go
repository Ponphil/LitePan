// Package proxybase 提供 Emby / 飞牛影视反代共用的只读辅助：STRM play URL 解析、URL 规范化与超时常量。
package proxybase

import (
	"bytes"
	"context"
	"crypto/sha256"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"litepan/internal/domain"
	"litepan/internal/strm"
)

// StrmPlayPathRE 匹配 LitePan STRM play URL（与 internal/strm 播放链接格式一致）。
var StrmPlayPathRE = strm.PlayPathRE

// StrmPathPlayPathRE 匹配延迟按路径解析的 LitePan STRM URL。
var StrmPathPlayPathRE = strm.PathPlayPathRE

type STRMReference = strm.PlayReference

// ParseLitePanSTRMReference 同时解析文件 ID 与路径两种 STRM 地址。
func ParseLitePanSTRMReference(value string) (STRMReference, bool) {
	return strm.ParsePlayReference(value)
}

func IsLitePanSTRMPath(value string) bool {
	pathValue := LitePanPath(value)
	return StrmPlayPathRE.MatchString(pathValue) || StrmPathPlayPathRE.MatchString(pathValue)
}

type PathResolver func(context.Context, int64, string, string) (string, error)

func HasLitePanSTRMPrefix(value string) bool {
	pathValue := strings.ToLower(LitePanPath(value))
	if strings.HasPrefix(pathValue, "/api/strm/play/") || strings.HasPrefix(pathValue, "/api/strm/path/") {
		return true
	}
	// 媒体库中带基址子路径的链接须完整匹配，直访路由仍只认根路径。
	if !strings.Contains(pathValue, "/api/strm/") {
		return false
	}
	_, ok := strm.ParsePlayReference(value)
	return ok
}

// ResolveSTRMRequest 直接访问播放入口时，必须先验证原始转义路径，再查网盘。
func ResolveSTRMRequest(w http.ResponseWriter, r *http.Request, svc *strm.Service, resolvePath PathResolver) (STRMReference, bool) {
	path := r.URL.EscapedPath()
	ref, ok := ParseLitePanSTRMReference(path)
	if !ok {
		http.NotFound(w, r)
		return STRMReference{}, false
	}
	valid, err := svc.MatchToken(r.Context(), ref.Token)
	if err != nil || !valid {
		http.Error(w, "permission denied", http.StatusForbidden)
		return STRMReference{}, false
	}
	if svc.SignatureEnabled() {
		unsigned := strings.TrimSuffix(path, "/s/"+ref.Signature)
		if ref.Signature == "" || !svc.VerifySignature(unsigned, ref.Signature) {
			http.Error(w, "permission denied", http.StatusForbidden)
			return STRMReference{}, false
		}
	}
	ref.FileID, err = resolveFileID(r.Context(), ref, resolvePath)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadGateway)
		return STRMReference{}, false
	}
	return ref, true
}

// ResolveLitePanSTRM 用于媒体服务器已提供的播放地址和预热，不作为外部请求的鉴权入口。
func ResolveLitePanSTRM(ctx context.Context, value string, resolvePath PathResolver) (int64, string, bool, error) {
	ref, ok := ParseLitePanSTRMReference(value)
	if !ok {
		return 0, "", false, nil
	}
	fileID, err := resolveFileID(ctx, ref, resolvePath)
	if err != nil {
		return 0, "", true, err
	}
	return ref.AccountID, fileID, true, nil
}

func resolveFileID(ctx context.Context, ref STRMReference, resolvePath PathResolver) (string, error) {
	if !ref.PathBased {
		return ref.FileID, nil
	}
	if resolvePath == nil {
		return "", domain.Errf(domain.CodeNotImplement)
	}
	return resolvePath(ctx, ref.AccountID, ref.RootID, ref.RelativePath)
}

var (
	baseHTMLPlayerPathRE = regexp.MustCompile(`(?i)^(?:/?emby)?/?web/modules/htmlvideoplayer/basehtmlplayer\.js$`)
	htmlCrossOriginRE    = regexp.MustCompile(`mediaSource\.IsRemote\s*&&\s*(?:"DirectPlay"\s*===\s*playMethod|playMethod\s*===\s*"DirectPlay")\s*\?\s*null\s*:\s*"anonymous"`)
)

func IsBaseHTMLPlayer(fullPath string) bool {
	return baseHTMLPlayerPathRE.MatchString(fullPath)
}

func PatchBaseHTMLPlayer(resp *BufferedResponse) {
	if resp.StatusCode != http.StatusOK || len(resp.Body) == 0 {
		return
	}
	body := resp.Body
	crossOriginGuard := []byte(";try{(function(){var s=Element.prototype.setAttribute;Element.prototype.setAttribute=function(n,v){if(this&&this.tagName&&/^(VIDEO|AUDIO)$/i.test(this.tagName)&&String(n).toLowerCase()==='crossorigin')return;return s.call(this,n,v)};try{Object.defineProperty(HTMLMediaElement.prototype,'crossOrigin',{get:function(){return null},set:function(){return null},configurable:true})}catch(e){}})()}catch(e){};")
	body = htmlCrossOriginRE.ReplaceAll(body, []byte("null"))
	if !bytes.Contains(body, []byte("HTMLMediaElement.prototype,'crossOrigin'")) {
		body = append(crossOriginGuard, body...)
	}
	resp.Body = body
	resp.Header.Set("Content-Length", strconv.Itoa(len(body)))
	resp.Header.Set("Cache-Control", "no-store")
	resp.Header.Del("Content-Encoding")
}

// 普通转发不复制逐跳头；升级请求由 ReverseProxy 单独处理。
var hopByHopHeaderNames = map[string]struct{}{
	"connection": {}, "keep-alive": {}, "proxy-authenticate": {}, "proxy-authorization": {},
	"te": {}, "trailers": {}, "transfer-encoding": {}, "upgrade": {}, "host": {},
}

func CopyHeaders(dst, src http.Header) {
	for key, values := range src {
		if _, skip := hopByHopHeaderNames[strings.ToLower(key)]; skip {
			continue
		}
		for _, value := range values {
			dst.Add(key, value)
		}
	}
}

type BufferedResponse struct {
	StatusCode int
	Header     http.Header
	Body       []byte
}

// DoBuffered 用于需要检查或改写内容的响应，普通媒体流不经此处。
func DoBuffered(client *http.Client, req *http.Request) (*BufferedResponse, error) {
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}
	return &BufferedResponse{StatusCode: resp.StatusCode, Header: resp.Header, Body: body}, nil
}

func (r *BufferedResponse) WriteTo(w http.ResponseWriter) {
	CopyHeaders(w.Header(), r.Header)
	w.WriteHeader(r.StatusCode)
	_, _ = w.Write(r.Body)
}

// IsUpgradeRequest 判断是否为 HTTP 升级请求（WebSocket 等）。
func IsUpgradeRequest(r *http.Request) bool {
	if r == nil {
		return false
	}
	return strings.TrimSpace(r.Header.Get("Upgrade")) != ""
}

// NewUpgradeProxy 构造升级请求（WebSocket）用的反向代理，靠 Go 原生 ReverseProxy 保留 Upgrade/Connection
// 并在上游返回 101 时 Hijack 做双向转发；target 需含完整路径与 query，transport 为 nil 时用默认。
func NewUpgradeProxy(target *url.URL, transport http.RoundTripper, log *slog.Logger) *httputil.ReverseProxy {
	if target == nil {
		return nil
	}
	return &httputil.ReverseProxy{
		Transport: transport,
		// -1 表示不缓冲，立即回写（升级隧道必须逐字节转发）。
		FlushInterval: -1,
		Rewrite: func(pr *httputil.ProxyRequest) {
			out := pr.Out
			// 直接设定上游地址：不能走 SetURL，否则会把请求路径再拼一次。
			out.URL.Scheme = target.Scheme
			out.URL.Host = target.Host
			out.URL.Path = target.Path
			out.URL.RawPath = target.RawPath
			out.URL.RawQuery = target.RawQuery
			out.Host = target.Host
			pr.SetXForwarded()
		},
		ErrorHandler: func(w http.ResponseWriter, r *http.Request, err error) {
			if log != nil {
				log.Warn("反代升级请求失败", "path", r.URL.Path, "error", err)
			}
			w.WriteHeader(http.StatusBadGateway)
		},
	}
}

// TestRequestTimeout 是反代连通性测试的上游请求超时。
const TestRequestTimeout = 20 * time.Second

// LitePanPath 从 STRM 播放地址中提取路径部分（去掉 host 与 query）。
func LitePanPath(value string) string {
	text := CleanWrappedURL(value)
	if text == "" {
		return ""
	}
	if strings.HasPrefix(text, "http://") || strings.HasPrefix(text, "https://") {
		u, err := url.Parse(text)
		if err != nil {
			return ""
		}
		return u.EscapedPath()
	}
	pathOnly, _, _ := strings.Cut(text, "?")
	return pathOnly
}

// CleanWrappedURL 去掉字符串外层包裹字符（引号/反引号/空格）。
func CleanWrappedURL(value string) string {
	text := strings.TrimSpace(value)
	for {
		trimmed := strings.Trim(text, "`\"' ")
		if trimmed == text {
			return trimmed
		}
		text = strings.TrimSpace(trimmed)
	}
}

// CleanRequestPath 合并请求路径中连续的斜杠，供反代路由匹配使用。
// 部分客户端（如 Emby for Kodi）会把地址和 /emby 前缀拼成 //emby/...，
// 若不先规范化，锚定的路由正则会把请求当作普通请求直接透传。
func CleanRequestPath(path string) string {
	if !strings.Contains(path, "//") {
		return path
	}
	var b strings.Builder
	b.Grow(len(path))
	for i := 0; i < len(path); i++ {
		if path[i] == '/' && i > 0 && path[i-1] == '/' {
			continue
		}
		b.WriteByte(path[i])
	}
	return b.String()
}

// NormalizeOptionalPort 校验并规范化可选端口号，空值返回空。
func NormalizeOptionalPort(raw string) (string, error) {
	v := strings.TrimSpace(raw)
	if v == "" {
		return "", nil
	}
	n, err := strconv.Atoi(v)
	if err != nil || n < 1 || n > 65535 {
		return "", domain.Errorf(domain.CodeValidation, "反代端口必须是 1-65535")
	}
	return strconv.Itoa(n), nil
}

// PublicBase 根据请求头与反代端口构造对外 base URL。
func PublicBase(r *http.Request, port string) string {
	if r == nil {
		if port == "" {
			return ""
		}
		return "http://127.0.0.1:" + port
	}
	scheme := strings.TrimSpace(r.Header.Get("X-Forwarded-Proto"))
	if scheme == "" {
		scheme = "http"
		if r.TLS != nil {
			scheme = "https"
		}
	}
	host := strings.TrimSpace(r.Header.Get("X-Forwarded-Host"))
	if host == "" {
		host = r.Host
	}
	if port != "" {
		if h, _, err := net.SplitHostPort(host); err == nil {
			host = net.JoinHostPort(h, port)
		} else {
			host = net.JoinHostPort(strings.Trim(host, "[]"), port)
		}
	}
	return scheme + "://" + host
}

// EmbyClientName 从媒体服务器请求头中提取客户端名称。
func EmbyClientName(r *http.Request) string {
	if r == nil {
		return ""
	}
	if client := EmbyAuthorizationField(r, "Client"); client != "" {
		return client
	}
	return strings.TrimSpace(r.Header.Get("X-Emby-Client"))
}

func EmbyAuthorizationField(r *http.Request, field string) string {
	for _, key := range []string{"X-Emby-Authorization", "Authorization"} {
		if value, _ := parseAuthorizationField(r.Header.Get(key), field); value != "" {
			return value
		}
	}
	return ""
}

func parseAuthorizationField(raw, field string) (value string, unambiguous bool) {
	unambiguous = true
	for part := range strings.SplitSeq(raw, ",") {
		// 分隔符落在引号内时，不能据此将认证头合并为单一令牌。
		if strings.Count(part, `"`)%2 != 0 {
			unambiguous = false
		}
		part = strings.TrimSpace(part)
		if len(part) >= len("MediaBrowser ") && strings.EqualFold(part[:len("MediaBrowser ")], "MediaBrowser ") {
			part = strings.TrimSpace(part[len("MediaBrowser "):])
		}
		if key, v, ok := strings.Cut(part, "="); ok && strings.EqualFold(strings.TrimSpace(key), field) {
			if value != "" {
				return value, false
			}
			value = strings.Trim(v, `"' `)
		}
	}
	return value, unambiguous
}

// NormalizeClientKeywords 规范化用分号分隔的客户端关键字列表。
func NormalizeClientKeywords(value string) string {
	seen := make(map[string]struct{})
	keywords := make([]string, 0)
	for _, keyword := range splitClientKeywords(value) {
		key := strings.ToLower(keyword)
		if _, ok := seen[key]; ok {
			continue
		}
		seen[key] = struct{}{}
		keywords = append(keywords, keyword)
	}
	return strings.Join(keywords, ";")
}

// MatchesClientKeywords 判断请求的客户端名称或 User-Agent 是否命中关键字列表。
func MatchesClientKeywords(r *http.Request, value string) bool {
	if r == nil {
		return false
	}
	return MatchesClientText(value, EmbyClientName(r), r.UserAgent())
}

// MatchesClientText 判断客户端标识文本是否命中关键字，用于只拿得到 User-Agent 的解析钩子。
func MatchesClientText(value string, candidates ...string) bool {
	haystack := strings.ToLower(strings.Join(candidates, "\n"))
	for _, keyword := range splitClientKeywords(value) {
		if strings.Contains(haystack, strings.ToLower(keyword)) {
			return true
		}
	}
	return false
}

// ServeSTRMDescriptor 把原 STRM 地址作为单行文本交给播放终端。
func ServeSTRMDescriptor(w http.ResponseWriter, r *http.Request, playURL string) {
	data := []byte(strings.TrimSpace(playURL) + "\n")
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	http.ServeContent(w, r, "media.strm", time.Time{}, bytes.NewReader(data))
}

func splitClientKeywords(value string) []string {
	parts := strings.FieldsFunc(value, func(r rune) bool { return r == ';' || r == '；' })
	keywords := make([]string, 0, len(parts))
	for _, part := range parts {
		if keyword := strings.TrimSpace(part); keyword != "" {
			keywords = append(keywords, keyword)
		}
	}
	return keywords
}

// ViewerQuery 只把播放器的认证参数带给条目查询。
func ViewerQuery(r *http.Request) url.Values {
	q := r.URL.Query()
	for key := range q {
		switch strings.ToLower(key) {
		case "api_key", "apikey", "x-emby-token", "x-mediabrowser-token", "access_token":
		default:
			delete(q, key)
		}
	}
	return q
}

// PlaybackViewer 仅用于隔离上游已授权的播放缓存，不单独作为授权依据。
func PlaybackViewer(r *http.Request) string {
	q := ViewerQuery(r)
	for _, key := range []string{"Authorization", "X-Emby-Authorization", "X-Emby-Token", "X-MediaBrowser-Token", "Cookie"} {
		for _, v := range r.Header.Values(key) {
			if v != "" {
				q.Add("header:"+key, v)
			}
		}
	}
	// 取流时播放器可能只保留查询参数。只合并明确相同的令牌，Cookie 和其他认证方式仍独立隔离。
	viewer := url.Values{}
	for key, values := range q {
		for _, value := range values {
			if key == "header:Cookie" {
				viewer.Add(key, value)
				continue
			}
			if key == "header:Authorization" || key == "header:X-Emby-Authorization" {
				scheme, _, _ := strings.Cut(value, " ")
				token, ok := parseAuthorizationField(value, "Token")
				if !strings.EqualFold(scheme, "MediaBrowser") || !ok && token != "" {
					viewer.Add(key, value)
					continue
				}
				value = token
			}
			if value == "" {
				continue
			}
			if token := viewer.Get("token"); token != "" && token != value {
				// 无法判断上游优先采用哪份凭据，沿用完整请求的隔离边界。
				return viewerHash(q)
			}
			viewer.Set("token", value)
		}
	}
	return viewerHash(viewer)
}

func viewerHash(q url.Values) string {
	if len(q) == 0 {
		return ""
	}
	sum := sha256.Sum256([]byte(q.Encode()))
	return string(sum[:])
}

func MediaSourceID(source map[string]any) string {
	for _, key := range []string{"Id", "ID"} {
		if v := source[key]; v != nil {
			return strings.TrimSpace(fmt.Sprint(v))
		}
	}
	return ""
}

func StripMediaSourcePrefix(value string) string {
	return strings.TrimPrefix(value, "mediasource_")
}

// SelectMediaSource 匹配指定版本。只有条目和播放信息都没有其他版本时，才允许回退到公共 Path。
func SelectMediaSource(sources []map[string]any, mediaSourceID string, multiple bool) (source map[string]any, allowItemPath bool) {
	target := StripMediaSourcePrefix(mediaSourceID)
	single := !multiple && len(sources) <= 1
	for _, src := range sources {
		id := StripMediaSourcePrefix(MediaSourceID(src))
		if target != "" && id == target || single && (id == "" || target == "") {
			return src, single
		}
	}
	return nil, single && len(sources) == 0
}
