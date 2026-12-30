package main

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const sendTimeout = 12 * time.Second

type NotifyMessage struct {
	Event       string `json:"event"`
	Level       string `json:"level"`
	Category    string `json:"category"`
	Title       string `json:"title"`
	Message     string `json:"message"`
	AccountID   int64  `json:"account_id,omitempty"`
	AccountName string `json:"account_name,omitempty"`
	RefID       int64  `json:"ref_id,omitempty"`
	TaskID      string `json:"task_id,omitempty"`
	CreatedAt   string `json:"created_at,omitempty"`
}

func defaultProviderName(providerType string) string {
	switch providerType {
	case "bark":
		return "Bark"
	case "telegram":
		return "Telegram"
	case "wecom":
		return "企业微信"
	case "feishu":
		return "飞书"
	case "webhook":
		return "Webhook"
	default:
		return providerType
	}
}

func validateChannel(ch Channel) error {
	if len([]rune(strings.TrimSpace(ch.Name))) > 60 {
		return errors.New("备注名称不能超过 60 个字符")
	}
	cfg := ch.Config
	switch ch.Type {
	case "bark":
		if err := validateHTTPURL(cfg["url"], "Bark 推送地址"); err != nil {
			return err
		}
	case "telegram":
		if strings.TrimSpace(cfg["bot_token"]) == "" {
			return errors.New("请填写 Telegram Bot Token")
		}
		if strings.TrimSpace(cfg["chat_id"]) == "" {
			return errors.New("请填写 Telegram Chat ID")
		}
		if host := strings.TrimSpace(cfg["api_host"]); host != "" {
			if err := validateHTTPURL(host, "Telegram 反代地址"); err != nil {
				return err
			}
		}
	case "wecom":
		if err := validateHTTPURL(cfg["webhook"], "企业微信 Webhook 地址"); err != nil {
			return err
		}
	case "feishu":
		if err := validateHTTPURL(cfg["webhook"], "飞书 Webhook 地址"); err != nil {
			return err
		}
	case "webhook":
		if err := validateHTTPURL(cfg["url"], "Webhook POST 地址"); err != nil {
			return err
		}
		if hdr := strings.TrimSpace(cfg["header"]); hdr != "" {
			if _, _, err := parseCustomHeader(hdr); err != nil {
				return err
			}
		}
	default:
		return fmt.Errorf("不支持的推送平台：%s", ch.Type)
	}
	return nil
}

func validateHTTPURL(raw, label string) error {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return fmt.Errorf("请填写%s", label)
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return fmt.Errorf("%s格式不正确，需以 http:// 或 https:// 开头", label)
	}
	return nil
}

func parseCustomHeader(raw string) (string, string, error) {
	if strings.ContainsAny(raw, "\r\n") {
		return "", "", errors.New("自定义 Header 不能包含换行符")
	}
	k, v, ok := strings.Cut(raw, ":")
	k = strings.TrimSpace(k)
	v = strings.TrimSpace(v)
	if !ok || k == "" || v == "" {
		return "", "", errors.New("自定义 Header 格式应为 Key: Value")
	}
	return k, v, nil
}

func sendToChannel(ctx context.Context, client *http.Client, ch Channel, msg NotifyMessage) error {
	if client == nil {
		client = &http.Client{Timeout: sendTimeout}
	}
	switch ch.Type {
	case "bark":
		return sendBark(ctx, client, ch.Config, msg)
	case "telegram":
		return sendTelegram(ctx, client, ch.Config, msg)
	case "wecom":
		return sendWeCom(ctx, client, ch.Config, msg)
	case "feishu":
		return sendFeishu(ctx, client, ch.Config, msg)
	case "webhook":
		return sendWebhook(ctx, client, ch.Config, msg)
	default:
		return fmt.Errorf("不支持的推送平台：%s", ch.Type)
	}
}

func sanitizeRequestError(endpoint string, err error) error {
	host := "目标服务"
	if u, parseErr := url.Parse(endpoint); parseErr == nil && u.Host != "" {
		host = u.Host
	}
	cause := err
	var urlErr *url.Error
	for errors.As(cause, &urlErr) {
		if urlErr.Err == nil {
			break
		}
		cause = urlErr.Err
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return fmt.Errorf("请求 %s 超时", host)
	}
	return fmt.Errorf("请求 %s 失败：%v", host, cause)
}

func postJSON(ctx context.Context, client *http.Client, endpoint string, payload any, headers map[string]string) ([]byte, int, error) {
	raw, err := json.Marshal(payload)
	if err != nil {
		return nil, 0, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(raw))
	if err != nil {
		return nil, 0, errors.New("推送地址格式无效")
	}
	req.Header.Set("Content-Type", "application/json; charset=utf-8")
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, 0, sanitizeRequestError(endpoint, err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	return body, resp.StatusCode, nil
}

func sendBark(ctx context.Context, client *http.Client, cfg map[string]string, msg NotifyMessage) error {
	endpoint := strings.TrimRight(strings.TrimSpace(cfg["url"]), "/")
	payload := map[string]any{
		"title": msg.Title,
		"body":  msg.Message,
		"group": "LitePan",
	}
	if msg.Level == "error" {
		payload["level"] = "timeSensitive"
	}
	body, code, err := postJSON(ctx, client, endpoint, payload, nil)
	if err != nil {
		return errors.New("连接 Bark 失败，请检查网络和推送地址")
	}
	// Bark 可能在错误正文中回显设备 Key，只向用户返回状态码和本地提示。
	if code == http.StatusBadRequest {
		return errors.New("推送 Bark 失败（HTTP 400），请检查推送地址和 Key")
	}
	if code < 200 || code >= 300 {
		return fmt.Errorf("推送 Bark 失败（HTTP %d）", code)
	}
	var out struct {
		Code int `json:"code"`
	}
	if err := json.Unmarshal(body, &out); err != nil || out.Code == 0 {
		return fmt.Errorf("推送 Bark 响应异常（HTTP %d）", code)
	}
	if out.Code != http.StatusOK {
		return fmt.Errorf("推送 Bark 被拒绝（错误码 %d），请检查推送地址和 Key", out.Code)
	}
	return nil
}

func sendTelegram(ctx context.Context, client *http.Client, cfg map[string]string, msg NotifyMessage) error {
	base := strings.TrimRight(strings.TrimSpace(cfg["api_host"]), "/")
	if base == "" {
		base = "https://api.telegram.org"
	}
	token := strings.TrimSpace(cfg["bot_token"])
	endpoint := base + "/bot" + token + "/sendMessage"
	text := msg.Title
	if strings.TrimSpace(msg.Message) != "" {
		text += "\n\n" + msg.Message
	}
	payload := map[string]any{
		"chat_id":                  strings.TrimSpace(cfg["chat_id"]),
		"text":                     text,
		"disable_web_page_preview": true,
	}
	body, code, err := postJSON(ctx, client, endpoint, payload, nil)
	if err != nil {
		return err
	}
	var out struct {
		OK          *bool  `json:"ok"`
		Description string `json:"description"`
	}
	if err := json.Unmarshal(body, &out); err != nil || out.OK == nil {
		return fmt.Errorf("推送 Telegram 响应异常（HTTP %d）：%s", code, compactBody(body))
	}
	if !*out.OK {
		if out.Description != "" {
			return fmt.Errorf("推送 Telegram 被拒绝：%s", out.Description)
		}
		return fmt.Errorf("推送 Telegram 失败（HTTP %d）", code)
	}
	if code < 200 || code >= 300 {
		return fmt.Errorf("推送 Telegram 失败（HTTP %d）：%s", code, compactBody(body))
	}
	return nil
}

func sendWeCom(ctx context.Context, client *http.Client, cfg map[string]string, msg NotifyMessage) error {
	content := msg.Title
	if strings.TrimSpace(msg.Message) != "" {
		content += "\n" + msg.Message
	}
	payload := map[string]any{
		"msgtype": "text",
		"text":    map[string]string{"content": content},
	}
	body, code, err := postJSON(ctx, client, strings.TrimSpace(cfg["webhook"]), payload, nil)
	if err != nil {
		return err
	}
	var out struct {
		ErrCode *int   `json:"errcode"`
		ErrMsg  string `json:"errmsg"`
	}
	if err := json.Unmarshal(body, &out); err != nil || out.ErrCode == nil {
		return fmt.Errorf("企业微信响应异常（HTTP %d）：%s", code, compactBody(body))
	}
	if *out.ErrCode != 0 {
		return fmt.Errorf("企业微信拒绝（%d）：%s", *out.ErrCode, out.ErrMsg)
	}
	if code < 200 || code >= 300 {
		return fmt.Errorf("企业微信返回 HTTP %d：%s", code, compactBody(body))
	}
	return nil
}

func sendFeishu(ctx context.Context, client *http.Client, cfg map[string]string, msg NotifyMessage) error {
	text := msg.Title
	if strings.TrimSpace(msg.Message) != "" {
		text += "\n" + msg.Message
	}
	payload := map[string]any{
		"msg_type": "text",
		"content":  map[string]string{"text": text},
	}
	if secret := strings.TrimSpace(cfg["secret"]); secret != "" {
		ts := strconv.FormatInt(time.Now().Unix(), 10)
		payload["timestamp"] = ts
		payload["sign"] = feishuSign(ts, secret)
	}
	body, code, err := postJSON(ctx, client, strings.TrimSpace(cfg["webhook"]), payload, nil)
	if err != nil {
		return err
	}
	var out struct {
		Code          *int   `json:"code"`
		Msg           string `json:"msg"`
		StatusCode    *int   `json:"StatusCode"`
		StatusMessage string `json:"StatusMessage"`
	}
	if err := json.Unmarshal(body, &out); err != nil || (out.Code == nil && out.StatusCode == nil) {
		return fmt.Errorf("飞书响应异常（HTTP %d）：%s", code, compactBody(body))
	}
	if (out.Code != nil && *out.Code != 0) || (out.StatusCode != nil && *out.StatusCode != 0) {
		msgText := out.Msg
		if msgText == "" {
			msgText = out.StatusMessage
		}
		return fmt.Errorf("飞书拒绝：%s", msgText)
	}
	if code < 200 || code >= 300 {
		return fmt.Errorf("飞书返回 HTTP %d：%s", code, compactBody(body))
	}
	return nil
}

func feishuSign(timestamp, secret string) string {
	mac := hmac.New(sha256.New, []byte(timestamp+"\n"+secret))
	return base64.StdEncoding.EncodeToString(mac.Sum(nil))
}

func sendWebhook(ctx context.Context, client *http.Client, cfg map[string]string, msg NotifyMessage) error {
	var headers map[string]string
	if raw := strings.TrimSpace(cfg["header"]); raw != "" {
		k, v, err := parseCustomHeader(raw)
		if err != nil {
			return err
		}
		headers = map[string]string{k: v}
	}
	// 自定义鉴权头和通知正文只允许转发到同源地址。
	hookClient := *client
	hookClient.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		origin := via[0].URL
		if req.Method != http.MethodPost || len(via) >= 10 ||
			req.URL.Scheme != origin.Scheme || !strings.EqualFold(req.URL.Host, origin.Host) {
			return http.ErrUseLastResponse
		}
		return nil
	}
	body, code, err := postJSON(ctx, &hookClient, strings.TrimSpace(cfg["url"]), msg, headers)
	if err != nil {
		return err
	}
	if code < 200 || code >= 300 {
		return fmt.Errorf("推送 Webhook 失败（HTTP %d）：%s", code, compactBody(body))
	}
	return nil
}

func compactBody(raw []byte) string {
	text := strings.TrimSpace(string(raw))
	if chars := []rune(text); len(chars) > 120 {
		return string(chars[:120]) + "..."
	}
	return text
}
