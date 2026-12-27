package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"mime/multipart"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"time"

	"litepan/plugins/internal/ffmpegrt"
)

type invokeRequest struct {
	Type      string         `json:"type"`
	RequestID string         `json:"request_id"`
	Tool      string         `json:"tool"`
	Input     map[string]any `json:"input"`
}

type wireResult struct {
	Type      string      `json:"type"`
	RequestID string      `json:"request_id,omitempty"`
	Result    *toolResult `json:"result,omitempty"`
	Message   string      `json:"message,omitempty"`
}

type toolResult struct {
	OK    bool           `json:"ok"`
	Title string         `json:"title"`
	Data  map[string]any `json:"data,omitempty"`
}

type pluginEnv struct {
	baseURL string
	token   string
}

func (e pluginEnv) sourceURL(accountID int64, fileID string) string {
	return e.baseURL + "/api/open/v1/files/content?account_id=" + strconv.FormatInt(accountID, 10) + "&file_id=" + url.QueryEscape(fileID)
}

func main() {
	env := pluginEnv{
		baseURL: strings.TrimRight(os.Getenv("LITEPAN_API_BASE_URL"), "/"),
		token:   os.Getenv("LITEPAN_PLUGIN_TOKEN"),
	}
	scanner := bufio.NewScanner(os.Stdin)
	scanner.Buffer(make([]byte, 64<<10), 16<<20)
	writer := json.NewEncoder(os.Stdout)
	for scanner.Scan() {
		var request invokeRequest
		if err := json.Unmarshal(scanner.Bytes(), &request); err != nil || request.Type != "invoke" {
			_ = writer.Encode(wireResult{Type: "error", Message: "请求格式不正确"})
			continue
		}
		result, err := run(env, request)
		if err != nil {
			_ = writer.Encode(wireResult{Type: "error", RequestID: request.RequestID, Message: err.Error()})
			continue
		}
		_ = writer.Encode(wireResult{Type: "result", RequestID: request.RequestID, Result: result})
	}
}

func run(env pluginEnv, request invokeRequest) (*toolResult, error) {
	if env.baseURL == "" || env.token == "" {
		return nil, errors.New("缺少宿主 API 配置")
	}
	action := textValue(request.Input["action"])
	switch action {
	case "probe":
		return probeAction(env, request.Input)
	case "extract":
		return extractAction(env, request.Input)
	case "save_poster":
		return savePosterAction(env, request.Input)
	default:
		return nil, fmt.Errorf("未知的视频海报操作：%s", action)
	}
}

func probeAction(env pluginEnv, input map[string]any) (*toolResult, error) {
	accountID, fileID, err := fileInput(input)
	if err != nil {
		return nil, err
	}
	ffmpeg, err := ffmpegrt.Resolve()
	if err != nil {
		return nil, err
	}
	duration, err := probeDuration(context.Background(), ffmpeg, env.sourceURL(accountID, fileID), env.token)
	if err != nil {
		return nil, err
	}
	return &toolResult{OK: true, Title: "视频海报生成", Data: map[string]any{"duration_ms": duration}}, nil
}

func extractAction(env pluginEnv, input map[string]any) (*toolResult, error) {
	accountID, fileID, err := fileInput(input)
	if err != nil {
		return nil, err
	}
	timestampMS, _ := int64Value(input["timestamp_ms"])
	if timestampMS < 0 {
		return nil, errors.New("取帧时间不能为负数")
	}
	approx := boolValue(input["approx"])
	ffmpeg, err := ffmpegrt.Resolve()
	if err != nil {
		return nil, err
	}
	source := env.sourceURL(accountID, fileID)
	duration, err := probeDuration(context.Background(), ffmpeg, source, env.token)
	if err != nil {
		return nil, err
	}
	if timestampMS >= duration {
		return nil, errors.New("取帧时间必须在视频时长内")
	}
	data, err := extractOneFrame(context.Background(), ffmpeg, source, env.token, timestampMS, duration, !approx)
	if err != nil {
		return nil, err
	}
	return &toolResult{OK: true, Title: "视频海报生成", Data: map[string]any{
		"duration_ms": duration,
		"frames": []map[string]any{{
			"time_ms":     timestampMS,
			"data_base64": base64.StdEncoding.EncodeToString(data),
		}},
	}}, nil
}

func savePosterAction(env pluginEnv, input map[string]any) (*toolResult, error) {
	accountID, _ := int64Value(input["account_id"])
	if accountID <= 0 {
		return nil, errors.New("account_id 必须是正整数")
	}
	parentID, _ := input["parent_id"].(string)
	filename := textValue(input["filename"])
	if filename == "" {
		filename = "poster.jpg"
	}
	rawBase64 := textValue(input["data_base64"])
	if comma := strings.IndexByte(rawBase64, ','); strings.HasPrefix(rawBase64, "data:") && comma >= 0 {
		rawBase64 = rawBase64[comma+1:]
	}
	data, err := base64.StdEncoding.DecodeString(rawBase64)
	if err != nil || len(data) == 0 {
		return nil, errors.New("海报图片数据无效")
	}
	policy := "fail"
	if boolValue(input["overwrite"]) {
		policy = "overwrite"
	}
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	_ = writer.WriteField("account_id", strconv.FormatInt(accountID, 10))
	_ = writer.WriteField("parent_id", parentID)
	_ = writer.WriteField("filename", filename)
	_ = writer.WriteField("conflict_policy", policy)
	part, err := writer.CreateFormFile("file", filename)
	if err != nil {
		return nil, err
	}
	if _, err := part.Write(data); err != nil {
		return nil, err
	}
	if err := writer.Close(); err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, env.baseURL+"/api/open/v1/files/upload", &body)
	if err != nil {
		return nil, err
	}
	request.Header.Set("Authorization", "Bearer "+env.token)
	request.Header.Set("Content-Type", writer.FormDataContentType())
	response, err := (&http.Client{Timeout: 120 * time.Second}).Do(request)
	if err != nil {
		return nil, fmt.Errorf("上传海报失败：%w", err)
	}
	defer response.Body.Close()
	var payload struct {
		Success bool           `json:"success"`
		Message string         `json:"message"`
		Data    map[string]any `json:"data"`
	}
	if err := json.NewDecoder(response.Body).Decode(&payload); err != nil {
		return nil, errors.New("上传海报响应格式不正确")
	}
	if !payload.Success {
		if payload.Message != "" {
			return nil, errors.New(payload.Message)
		}
		return nil, fmt.Errorf("上传海报失败（HTTP %d）", response.StatusCode)
	}
	return &toolResult{OK: true, Title: "视频海报生成", Data: payload.Data}, nil
}

func fileInput(input map[string]any) (int64, string, error) {
	accountID, _ := int64Value(input["account_id"])
	if accountID <= 0 {
		return 0, "", errors.New("account_id 必须是正整数")
	}
	fileID, _ := input["file_id"].(string)
	if strings.TrimSpace(fileID) == "" {
		return 0, "", errors.New("缺少 file_id")
	}
	return accountID, fileID, nil
}

func textValue(value any) string {
	text, _ := value.(string)
	return strings.TrimSpace(text)
}

func int64Value(value any) (int64, bool) {
	switch v := value.(type) {
	case float64:
		return int64(v), true
	case int:
		return int64(v), true
	case int64:
		return v, true
	case json.Number:
		n, err := v.Int64()
		return n, err == nil
	case string:
		n, err := strconv.ParseInt(strings.TrimSpace(v), 10, 64)
		return n, err == nil
	default:
		return 0, false
	}
}

func boolValue(value any) bool {
	switch v := value.(type) {
	case bool:
		return v
	case string:
		return strings.EqualFold(v, "true")
	default:
		return false
	}
}

var durationPattern = regexp.MustCompile(`Duration:\s*(\d+):(\d+):(\d+(?:\.\d+)?)`)

func probeDuration(parent context.Context, bin, url, token string) (int64, error) {
	ctx, cancel := context.WithTimeout(parent, 60*time.Second)
	defer cancel()
	args := []string{"-hide_banner", "-headers", "Authorization: Bearer " + token + "\r\n", "-i", url}
	out, _ := exec.CommandContext(ctx, bin, args...).CombinedOutput()
	match := durationPattern.FindSubmatch(out)
	if len(match) != 4 {
		detail := strings.TrimSpace(string(out))
		if len(detail) > 800 {
			detail = detail[len(detail)-800:]
		}
		return 0, fmt.Errorf("FFmpeg 未返回有效时长: %s", detail)
	}
	hours, _ := strconv.ParseInt(string(match[1]), 10, 64)
	minutes, _ := strconv.ParseInt(string(match[2]), 10, 64)
	seconds, err := strconv.ParseFloat(string(match[3]), 64)
	if err != nil {
		return 0, errors.New("FFmpeg 时长格式无效")
	}
	return int64((float64(hours*3600+minutes*60) + seconds) * 1000), nil
}

func extractOneFrame(parent context.Context, bin, url, token string, ts, duration int64, exact bool) ([]byte, error) {
	var errs []string
	for _, attempt := range frameAttempts(ts, duration, exact) {
		timeout := 20 * time.Second
		if !attempt.KeyframeOnly {
			timeout = 40 * time.Second
		}
		ctx, cancel := context.WithTimeout(parent, timeout)
		data, err := runFrameCommand(ctx, bin, url, token, attempt.TimeMS, attempt.KeyframeOnly)
		cancel()
		if err == nil && len(data) > 0 {
			return data, nil
		}
		if err != nil {
			errs = append(errs, err.Error())
		}
		if parent.Err() != nil {
			return nil, parent.Err()
		}
	}
	return nil, errors.New(strings.Join(errs, "; "))
}

type frameAttempt struct {
	TimeMS       int64
	KeyframeOnly bool
}

func frameAttempts(ts, duration int64, exact bool) []frameAttempt {
	if exact {
		return []frameAttempt{{TimeMS: ts}}
	}
	attempts := []frameAttempt{{TimeMS: ts, KeyframeOnly: true}}
	seen := map[int64]struct{}{ts: {}}
	for _, offset := range []int64{2000, -2000} {
		nearby := ts + offset
		if nearby < 0 {
			nearby = 0
		}
		if duration > 0 && nearby >= duration {
			nearby = duration - 1
		}
		if nearby < 0 {
			continue
		}
		if _, ok := seen[nearby]; ok {
			continue
		}
		seen[nearby] = struct{}{}
		attempts = append(attempts, frameAttempt{TimeMS: nearby, KeyframeOnly: true})
	}
	return attempts
}

func runFrameCommand(ctx context.Context, bin, url, token string, ts int64, keyframeOnly bool) ([]byte, error) {
	stamp := fmt.Sprintf("%.3f", float64(ts)/1000)
	args := []string{"-nostdin", "-hide_banner", "-loglevel", "error", "-ss", stamp}
	if keyframeOnly {
		args = append(args, "-noaccurate_seek", "-skip_frame", "nokey")
	}
	args = append(args, "-headers", "Authorization: Bearer "+token+"\r\n")
	args = append(args,
		"-i", url,
		"-map", "0:V:0",
		"-an", "-sn", "-dn",
		"-frames:v", "1",
		"-vf", "scale=w='min(1280,iw)':h='min(1280,ih)':force_original_aspect_ratio=decrease:force_divisible_by=2",
		"-q:v", "3",
		"-f", "image2pipe", "-c:v", "mjpeg", "pipe:1",
	)
	var stdout, stderr bytes.Buffer
	cmd := exec.CommandContext(ctx, bin, args...)
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		strategy := "普通"
		if keyframeOnly {
			strategy = "关键帧"
		}
		detail := strings.TrimSpace(stderr.String())
		if len(detail) > 500 {
			detail = detail[len(detail)-500:]
		}
		return nil, fmt.Errorf("%s取帧失败(%s): %s", strategy, stamp, detail)
	}
	if stdout.Len() == 0 {
		return nil, fmt.Errorf("FFmpeg 未返回画面(%s)", stamp)
	}
	return stdout.Bytes(), nil
}
