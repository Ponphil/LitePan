package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"
)

const pluginVersion = "1.0"

type invokeRequest struct {
	Type      string         `json:"type"`
	RequestID string         `json:"request_id"`
	Tool      string         `json:"tool"`
	Input     map[string]any `json:"input"`
}

type resultItem struct {
	Label string `json:"label"`
	Value string `json:"value"`
	Tone  string `json:"tone,omitempty"`
}

type toolResult struct {
	OK      bool         `json:"ok"`
	Title   string       `json:"title"`
	Summary string       `json:"summary"`
	Items   []resultItem `json:"items"`
	Notes   []string     `json:"notes,omitempty"`
}

type wireResult struct {
	Type      string      `json:"type"`
	RequestID string      `json:"request_id"`
	Message   string      `json:"message,omitempty"`
	Result    *toolResult `json:"result,omitempty"`
}

type apiEnvelope struct {
	Success bool            `json:"success"`
	Message string          `json:"message"`
	Data    json.RawMessage `json:"data"`
}

type playbackDescription struct {
	FileID           string `json:"file_id"`
	FileName         string `json:"file_name"`
	FileSize         int64  `json:"file_size"`
	PlaybackAction   string `json:"playback_action"`
	ForceProxy       bool   `json:"force_proxy"`
	TargetHost       string `json:"target_host"`
	NeedsRequest     bool   `json:"needs_request"`
	DefaultUserAgent string `json:"default_user_agent"`
}

type playbackRequestResult struct {
	Attempted     bool   `json:"attempted"`
	OK            bool   `json:"ok"`
	Method        string `json:"method"`
	Status        int    `json:"status"`
	ElapsedMS     int64  `json:"elapsed_ms"`
	ContentType   string `json:"content_type"`
	ContentLength int64  `json:"content_length"`
	ContentRange  string `json:"content_range"`
	AcceptRanges  string `json:"accept_ranges"`
	ErrorCode     string `json:"error_code"`
}

type probeAttemptView struct {
	Method    string
	Status    int
	ElapsedMS int64
	OK        bool
	Error     string
}

type probeView struct {
	Attempted     bool
	OK            bool
	Method        string
	Status        int
	ElapsedMS     int64
	ContentType   string
	ContentLength int64
	ContentRange  string
	AcceptRanges  string
	Error         string
	Attempts      []probeAttemptView
}

type diagnosisView struct {
	OK             bool
	PlaybackAction string
	Reason         string
	TargetHost     string
	Probe          probeView
}

type apiClient struct {
	baseURL string
	token   string
	client  *http.Client
}

func main() {
	api := &apiClient{
		baseURL: strings.TrimRight(os.Getenv("LITEPAN_API_BASE_URL"), "/"),
		token:   os.Getenv("LITEPAN_PLUGIN_TOKEN"),
		client:  &http.Client{Timeout: 15 * time.Second},
	}
	scanner := bufio.NewScanner(os.Stdin)
	scanner.Buffer(make([]byte, 64<<10), 1<<20)
	writer := json.NewEncoder(os.Stdout)
	for scanner.Scan() {
		var request invokeRequest
		if err := json.Unmarshal(scanner.Bytes(), &request); err != nil {
			_ = writer.Encode(wireResult{Type: "error", Message: "请求格式不正确"})
			continue
		}
		if request.Type != "invoke" || request.RequestID == "" {
			_ = writer.Encode(wireResult{Type: "error", RequestID: request.RequestID, Message: "请求类型不正确"})
			continue
		}
		result, err := runDiagnosis(api, request)
		if err != nil {
			_ = writer.Encode(wireResult{Type: "error", RequestID: request.RequestID, Message: err.Error()})
			continue
		}
		_ = writer.Encode(wireResult{Type: "result", RequestID: request.RequestID, Result: result})
	}
}

func runDiagnosis(api *apiClient, request invokeRequest) (*toolResult, error) {
	if api.baseURL == "" || api.token == "" {
		return nil, errors.New("缺少宿主 API 配置")
	}
	accountID, ok := numberValue(request.Input["account_id"])
	if !ok || accountID <= 0 {
		return nil, errors.New("请选择网盘账号")
	}
	fileID, _ := request.Input["file_id"].(string)
	if strings.TrimSpace(fileID) == "" {
		return nil, errors.New("请选择要诊断的文件")
	}
	userAgent, _ := request.Input["user_agent"].(string)
	userAgent = strings.TrimSpace(userAgent)
	overrideUserAgent, _ := request.Input["override_user_agent"].(bool)

	var meta struct {
		APIVersion    int      `json:"api_version"`
		GrantedScopes []string `json:"granted_scopes"`
	}
	if err := api.getJSON(context.Background(), "/api/open/v1/meta", &meta); err != nil {
		return nil, fmt.Errorf("读取宿主能力失败：%w", err)
	}
	if meta.APIVersion != 1 || !contains(meta.GrantedScopes, "playback.read") {
		return nil, errors.New("宿主未授予 playback.read 权限")
	}

	describePayload := map[string]any{"account_id": accountID, "file_id": fileID, "user_agent": userAgent}
	var description playbackDescription
	if err := api.postJSON(context.Background(), "/api/open/v1/playback/describe", describePayload, &description); err != nil {
		return nil, err
	}
	if userAgent == "" {
		userAgent = strings.TrimSpace(description.DefaultUserAgent)
	}
	if userAgent == "" {
		userAgent = "LitePan-PlaybackDiagnosis/" + pluginVersion
	}
	payload := map[string]any{"account_id": accountID, "file_id": fileID, "user_agent": userAgent, "override_user_agent": overrideUserAgent}
	diagnosis := diagnosisView{
		PlaybackAction: description.PlaybackAction,
		Reason:         descriptionReason(description),
		TargetHost:     description.TargetHost,
	}
	if !description.NeedsRequest {
		diagnosis.OK = true
		return buildResult(diagnosis), nil
	}

	head := callPlaybackRequest(api, payload, "HEAD", "")
	diagnosis.Probe.Attempted = head.Attempted
	appendAttempt(&diagnosis.Probe, head)
	if head.OK {
		diagnosis.OK = true
		fillProbe(&diagnosis.Probe, head)
		return buildResult(diagnosis), nil
	}
	if shouldTryRangeAfterHead(head.Status) {
		get := callPlaybackRequest(api, payload, "GET", "bytes=0-0")
		appendAttempt(&diagnosis.Probe, get)
		if get.OK {
			diagnosis.OK = true
			fillProbe(&diagnosis.Probe, get)
			return buildResult(diagnosis), nil
		}
		diagnosis.Probe.Error = "探测请求未成功"
		if get.ErrorCode != "" {
			diagnosis.Probe.Error = requestErrorText(get.ErrorCode)
		} else {
			diagnosis.Probe.Status = get.Status
			diagnosis.Probe.Method = get.Method
		}
		return buildResult(diagnosis), nil
	}
	diagnosis.Probe.Error = requestErrorText(head.ErrorCode)
	diagnosis.Probe.Status = head.Status
	diagnosis.Probe.Method = head.Method
	diagnosis.Probe.ElapsedMS = head.ElapsedMS
	return buildResult(diagnosis), nil
}

func callPlaybackRequest(api *apiClient, payload map[string]any, method, rangeHeader string) playbackRequestResult {
	var result playbackRequestResult
	request := map[string]any{"method": method}
	for key, value := range payload {
		request[key] = value
	}
	if rangeHeader != "" {
		request["range"] = rangeHeader
	}
	if err := api.postJSON(context.Background(), "/api/open/v1/playback/request", request, &result); err != nil {
		result = playbackRequestResult{Attempted: true, Method: method, ErrorCode: "network"}
	}
	return result
}

func appendAttempt(out *probeView, result playbackRequestResult) {
	out.Attempts = append(out.Attempts, probeAttemptView{
		Method: result.Method, Status: result.Status, ElapsedMS: result.ElapsedMS,
		OK: result.OK, Error: requestErrorText(result.ErrorCode),
	})
}

func fillProbe(out *probeView, result playbackRequestResult) {
	out.OK = result.OK
	out.Method = result.Method
	out.Status = result.Status
	out.ElapsedMS = result.ElapsedMS
	out.ContentType = result.ContentType
	out.ContentLength = result.ContentLength
	out.ContentRange = result.ContentRange
	out.AcceptRanges = result.AcceptRanges
	out.Error = ""
}

func descriptionReason(description playbackDescription) string {
	switch description.PlaybackAction {
	case "local":
		return "内容位于本机文件，直接本地读取"
	case "redirect":
		return "当前播放会 302 跳转到上游直链"
	}
	if description.ForceProxy {
		return "链接标记为只能经 LitePan 代理"
	}
	return "当前播放会经 LitePan Range 代理"
}

func shouldTryRangeAfterHead(status int) bool {
	return status == http.StatusForbidden || status == http.StatusMethodNotAllowed || status == http.StatusNotImplemented
}

func requestErrorText(code string) string {
	switch code {
	case "timeout":
		return "探测超时"
	case "canceled":
		return "探测已取消"
	case "too_many_redirects":
		return "重定向次数过多"
	case "unsupported_redirect":
		return "不支持的跳转协议"
	case "network", "invalid_request":
		return "网络请求失败"
	default:
		return ""
	}
}

func buildResult(probe diagnosisView) *toolResult {
	result := &toolResult{OK: probe.OK, Title: "播放诊断"}
	actionLabel := "本地代理"
	actionTone := "muted"
	switch probe.PlaybackAction {
	case "redirect":
		actionLabel, actionTone = "302 直链", "success"
	case "local":
		actionLabel = "本地文件"
	}
	if probe.OK {
		result.Summary = "探测通过 · " + actionLabel
	} else {
		result.Summary = "探测未通过 · " + actionLabel
	}
	result.Items = append(result.Items, resultItem{Label: "解析动作", Value: actionLabel, Tone: actionTone})
	if probe.Reason != "" {
		result.Items = append(result.Items, resultItem{Label: "解析原因", Value: probe.Reason})
	}
	if probe.TargetHost != "" {
		result.Items = append(result.Items, resultItem{Label: "上游主机", Value: probe.TargetHost})
	}
	if probe.Probe.Attempted {
		if method := probe.Probe.Method; method != "" {
			result.Items = append(result.Items, resultItem{Label: "探测方法", Value: method})
		}
		if probe.Probe.Status != 0 {
			tone := "muted"
			if probe.Probe.Status >= 200 && probe.Probe.Status < 300 {
				tone = "success"
			} else {
				tone = "error"
			}
			result.Items = append(result.Items, resultItem{Label: "HTTP 状态", Value: strconv.Itoa(probe.Probe.Status), Tone: tone})
		}
		if probe.Probe.ElapsedMS >= 0 {
			result.Items = append(result.Items, resultItem{Label: "耗时", Value: fmt.Sprintf("%d ms", probe.Probe.ElapsedMS)})
		}
		if probe.Probe.ContentType != "" {
			result.Items = append(result.Items, resultItem{Label: "Content-Type", Value: probe.Probe.ContentType})
		}
		if probe.Probe.ContentLength > 0 {
			result.Items = append(result.Items, resultItem{Label: "Content-Length", Value: strconv.FormatInt(probe.Probe.ContentLength, 10)})
		}
		if probe.Probe.ContentRange != "" {
			result.Items = append(result.Items, resultItem{Label: "Content-Range", Value: probe.Probe.ContentRange})
		}
		if probe.Probe.AcceptRanges != "" {
			result.Items = append(result.Items, resultItem{Label: "Accept-Ranges", Value: probe.Probe.AcceptRanges})
		}
		if probe.Probe.Error != "" {
			result.Items = append(result.Items, resultItem{Label: "探测错误", Value: probe.Probe.Error, Tone: "error"})
		}
		if len(probe.Probe.Attempts) > 1 {
			parts := make([]string, 0, len(probe.Probe.Attempts))
			for _, attempt := range probe.Probe.Attempts {
				value := attempt.Method
				if attempt.Status != 0 {
					value += " " + strconv.Itoa(attempt.Status)
				}
				if attempt.Error != "" {
					value += "（" + attempt.Error + "）"
				}
				parts = append(parts, value)
			}
			result.Items = append(result.Items, resultItem{Label: "探测过程", Value: strings.Join(parts, " → ")})
		}
	} else if probe.PlaybackAction == "local" {
		result.Items = append(result.Items, resultItem{Label: "探测", Value: "本机文件无需 HTTP 探测"})
	}
	return result
}

func numberValue(v any) (int64, bool) {
	switch value := v.(type) {
	case float64:
		return int64(value), value == float64(int64(value))
	case int:
		return int64(value), true
	case int64:
		return value, true
	case json.Number:
		n, err := value.Int64()
		return n, err == nil
	case string:
		n, err := strconv.ParseInt(strings.TrimSpace(value), 10, 64)
		return n, err == nil
	default:
		return 0, false
	}
}

func contains(values []string, target string) bool {
	for _, value := range values {
		if value == target {
			return true
		}
	}
	return false
}

func (a *apiClient) getJSON(ctx context.Context, path string, dst any) error {
	return a.doJSON(ctx, http.MethodGet, path, nil, dst)
}

func (a *apiClient) postJSON(ctx context.Context, path string, payload, dst any) error {
	return a.doJSON(ctx, http.MethodPost, path, payload, dst)
}

func (a *apiClient) doJSON(ctx context.Context, method, path string, payload, dst any) error {
	var body io.Reader
	if payload != nil {
		raw, err := json.Marshal(payload)
		if err != nil {
			return errors.New("请求数据无法编码")
		}
		body = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, a.baseURL+path, body)
	if err != nil {
		return errors.New("请求地址不合法")
	}
	req.Header.Set("Authorization", "Bearer "+a.token)
	if payload != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := a.client.Do(req)
	if err != nil {
		return errors.New("宿主 API 请求失败")
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	if err != nil {
		return errors.New("读取宿主响应失败")
	}
	var envelope apiEnvelope
	if err := json.Unmarshal(raw, &envelope); err != nil {
		return errors.New("宿主响应格式不正确")
	}
	if !envelope.Success {
		message := strings.TrimSpace(envelope.Message)
		if message == "" {
			message = "宿主拒绝请求"
		}
		return errors.New(message)
	}
	if dst != nil && len(envelope.Data) > 0 {
		if err := json.Unmarshal(envelope.Data, dst); err != nil {
			return errors.New("宿主响应数据不正确")
		}
	}
	return nil
}
