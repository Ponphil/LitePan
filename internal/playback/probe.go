package playback

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"litepan/internal/domain"
)

const (
	RequestTimeout      = 10 * time.Second
	RequestMaxRedirects = 5
)

// Description 是一次播放解析的安全描述：只给插件判定所需的事实，不返回直链、签名、Cookie 或请求头。
type Description struct {
	FileID         string `json:"file_id"`
	FileName       string `json:"file_name,omitempty"`
	FileSize       int64  `json:"file_size,omitempty"`
	PlaybackAction string `json:"playback_action"`
	ForceProxy     bool   `json:"force_proxy,omitempty"`
	TargetHost     string `json:"target_host,omitempty"`
	NeedsRequest   bool   `json:"needs_request"`
	// DefaultUserAgent 是驱动要求的 UA；驱动没给时是本次请求的 UA。
	DefaultUserAgent string `json:"default_user_agent,omitempty"`
}

// RequestResult 是一次受控上游请求的结果。错误只给稳定的错误码，文案由插件生成。
type RequestResult struct {
	Attempted     bool   `json:"attempted"`
	OK            bool   `json:"ok"`
	Method        string `json:"method,omitempty"`
	Status        int    `json:"status,omitempty"`
	ElapsedMS     int64  `json:"elapsed_ms,omitempty"`
	ContentType   string `json:"content_type,omitempty"`
	ContentLength int64  `json:"content_length,omitempty"`
	ContentRange  string `json:"content_range,omitempty"`
	AcceptRanges  string `json:"accept_ranges,omitempty"`
	ErrorCode     string `json:"error_code,omitempty"`
}

const (
	RequestErrorTimeout             = "timeout"
	RequestErrorCanceled            = "canceled"
	RequestErrorTooManyRedirects    = "too_many_redirects"
	RequestErrorUnsupportedRedirect = "unsupported_redirect"
	RequestErrorInvalidRequest      = "invalid_request"
	RequestErrorNetwork             = "network"
)

// Describe 返回当前播放解析的受控描述，不发起额外网络请求。
func (s *Service) Describe(ctx context.Context, accountID int64, fileID, ua string) (Description, error) {
	res, err := s.Resolve(ctx, accountID, fileID, ua, false, true)
	if err != nil {
		return Description{}, err
	}
	if res.File.IsDir {
		return Description{}, domain.Errorf(domain.CodeValidation, "不能探测目录")
	}
	out := Description{FileID: fileID, FileName: res.File.Name, FileSize: res.File.Size, PlaybackAction: "proxy"}
	if res.Link.LocalPath != "" {
		out.PlaybackAction = "local"
		return out, nil
	}
	if PickAction(res.Mode, res.Link, Intent{}) == ActionRedirect {
		out.PlaybackAction = "redirect"
	}
	out.ForceProxy = res.Link.ForceProxy
	if strings.TrimSpace(res.Link.URL) == "" {
		return out, nil
	}
	out.NeedsRequest = true
	if parsed, parseErr := url.Parse(res.Link.URL); parseErr == nil {
		out.TargetHost = parsed.Host
	}
	out.DefaultUserAgent = strings.TrimSpace(res.Link.Headers.Get("User-Agent"))
	if out.DefaultUserAgent == "" {
		out.DefaultUserAgent = strings.TrimSpace(ua)
	}
	return out, nil
}

// Request 对按账号+文件解析出的目标发一次受限请求：HEAD，或 GET 且 Range 只能是 bytes=0-0。
// 插件只能用这两种方法得到状态/头摘要，不能指定 URL、Header，也不能读取响应体。
func (s *Service) Request(ctx context.Context, accountID int64, fileID, ua, method, rangeHeader string, overrideUserAgent bool) (RequestResult, error) {
	method = strings.ToUpper(strings.TrimSpace(method))
	rangeHeader = strings.TrimSpace(rangeHeader)
	switch method {
	case http.MethodHead:
		if rangeHeader != "" {
			return RequestResult{}, domain.Errorf(domain.CodeValidation, "HEAD 请求不能带 Range")
		}
	case http.MethodGet:
		if rangeHeader != "bytes=0-0" {
			return RequestResult{}, domain.Errorf(domain.CodeValidation, "GET 探测只支持 Range: bytes=0-0")
		}
	default:
		return RequestResult{}, domain.Errorf(domain.CodeValidation, "method 只能是 HEAD 或 GET")
	}
	res, err := s.Resolve(ctx, accountID, fileID, ua, false, true)
	if err != nil {
		return RequestResult{}, err
	}
	if res.File.IsDir {
		return RequestResult{}, domain.Errorf(domain.CodeValidation, "不能探测目录")
	}
	if res.Link.LocalPath != "" {
		return RequestResult{}, domain.Errorf(domain.CodeValidation, "本地文件无需 HTTP 请求")
	}
	if strings.TrimSpace(res.Link.URL) == "" {
		return RequestResult{}, domain.Errorf(domain.CodeValidation, "没有可探测的上游地址")
	}
	return s.requestLink(ctx, res.Link, ua, method, rangeHeader, overrideUserAgent), nil
}

func (s *Service) requestLink(ctx context.Context, link domain.DownloadInfo, ua, method, rangeHeader string, overrideUserAgent bool) RequestResult {
	probeCtx, cancel := context.WithTimeout(ctx, RequestTimeout)
	defer cancel()
	client := *s.upstreamClient(link)
	client.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if len(via) > RequestMaxRedirects {
			return errTooManyRedirects
		}
		if req.URL.Scheme != "http" && req.URL.Scheme != "https" {
			return errUnsupportedRedirect
		}
		return stripRedirectReferer(req, via)
	}
	start := time.Now()
	req, err := http.NewRequestWithContext(probeCtx, method, link.URL, nil)
	if err != nil {
		return RequestResult{Attempted: true, Method: method, ElapsedMS: time.Since(start).Milliseconds(), ErrorCode: RequestErrorInvalidRequest}
	}
	for key, values := range link.Headers {
		for _, value := range values {
			req.Header.Add(key, value)
		}
	}
	// 驱动可能已经按自身要求设置 UA（如夸克下载必须用客户端 UA）；仅用户显式要求覆盖时才替换。
	if (overrideUserAgent || req.Header.Get("User-Agent") == "") && strings.TrimSpace(ua) != "" {
		req.Header.Set("User-Agent", ua)
	}
	req.Header.Set("Accept-Encoding", "identity")
	req.Header.Del("If-Range")
	if rangeHeader != "" {
		req.Header.Set("Range", rangeHeader)
	} else {
		req.Header.Del("Range")
	}
	resp, err := client.Do(req)
	elapsed := time.Since(start).Milliseconds()
	if err != nil {
		result := RequestResult{Attempted: true, Method: method, ElapsedMS: elapsed, ErrorCode: requestErrorCode(err)}
		if resp != nil {
			result.Status = resp.StatusCode
		}
		return result
	}
	if method == http.MethodGet {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1024))
	}
	_ = resp.Body.Close()
	result := RequestResult{Attempted: true, Method: method, Status: resp.StatusCode, ElapsedMS: elapsed, OK: resp.StatusCode >= 200 && resp.StatusCode < 300}
	if result.OK {
		result.ContentType = resp.Header.Get("Content-Type")
		result.ContentLength = resp.ContentLength
		result.ContentRange = resp.Header.Get("Content-Range")
		result.AcceptRanges = resp.Header.Get("Accept-Ranges")
	}
	return result
}

var (
	errTooManyRedirects    = errors.New("too many redirects")
	errUnsupportedRedirect = errors.New("unsupported redirect scheme")
)

func requestErrorCode(err error) string {
	if err == nil {
		return ""
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return RequestErrorTimeout
	}
	if errors.Is(err, context.Canceled) {
		return RequestErrorCanceled
	}
	if errors.Is(err, errTooManyRedirects) {
		return RequestErrorTooManyRedirects
	}
	if errors.Is(err, errUnsupportedRedirect) {
		return RequestErrorUnsupportedRedirect
	}
	var netErr net.Error
	if errors.As(err, &netErr) && netErr.Timeout() {
		return RequestErrorTimeout
	}
	return RequestErrorNetwork
}
