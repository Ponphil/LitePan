package httpx

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"litepan/internal/domain"
)

// captureTransport 记录最后一个请求的 User-Agent，并返回 200 空响应。
type captureTransport struct {
	ua string
}

func TestOAuthFailureClassification(t *testing.T) {
	for _, tc := range []struct {
		status int
		body   string
		want   domain.ErrorCode
	}{
		{401, `{"error":"invalid_token"}`, domain.CodeAuthExpired},
		{400, `{"error":"invalid_grant"}`, domain.CodeAuthExpired},
		{400, `{"error":"invalid_request"}`, domain.CodeDriverError},
		{429, `{"error":"refresh token failed"}`, domain.CodeRateLimited},
		{403, `unauthorized`, domain.CodePermissionDenied},
		{500, `upstream 401 unauthorized`, domain.CodeDriverError},
		{502, `刷新访问令牌失败`, domain.CodeDriverError},
	} {
		err := OAuthProxyHTTPError(tc.status, tc.body)
		ae, ok := domain.AsAppError(err)
		if !ok || ae.Code != tc.want {
			t.Fatalf("status=%d error=%v，期望 %s", tc.status, err, tc.want)
		}
		if domain.IsAuthExpiredError(err) != (tc.want == domain.CodeAuthExpired) {
			t.Fatalf("文本误覆盖结构化错误：%v", err)
		}
	}
	for _, message := range []string{"刷新访问令牌失败", "temporarily unavailable", "success but empty token"} {
		if domain.IsAuthExpiredError(OAuthProxyResponseError(message)) {
			t.Fatalf("普通失败误判为认证失效：%s", message)
		}
	}
}

func (t *captureTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	t.ua = req.Header.Get("User-Agent")
	return &http.Response{
		StatusCode: http.StatusOK,
		Header:     make(http.Header),
		Body:       io.NopCloser(strings.NewReader(`{}`)),
		Request:    req,
	}, nil
}

// TestPostOAuthProxyJSONCarriesUserAgent 保证发给 OAuth 代理的请求显式携带程序 UA，
// 便于服务端区分官方 litepan 与其它调用方。
func TestPostOAuthProxyJSONCarriesUserAgent(t *testing.T) {
	tr := &captureTransport{}
	client := NewClient(ClientOptions{})
	client.Transport = tr
	body := map[string]string{"driver_type": "onedrive", "refresh_token": "token"}
	if err := PostOAuthProxyJSON(context.Background(), client, "http://oauth.invalid/api/oauth/refresh", body, nil); err != nil {
		t.Fatal(err)
	}
	if tr.ua != DefaultUserAgent {
		t.Fatalf("User-Agent = %q，期望 %q", tr.ua, DefaultUserAgent)
	}
}

func TestRefreshOAuthTokenSuccessAndRequestShape(t *testing.T) {
	var requestBody map[string]string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/api/oauth/refresh" {
			t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
		}
		_ = json.NewDecoder(r.Body).Decode(&requestBody)
		_, _ = io.WriteString(w, `{"success":true,"data":{"access_token":"new-access","refresh_token":"new-refresh"}}`)
	}))
	defer server.Close()

	tokens, err := RefreshOAuthToken(context.Background(), server.Client(), server.URL+"/api/oauth/refresh", "123云盘Open", "old-refresh")
	if err != nil {
		t.Fatal(err)
	}
	if tokens.AccessToken != "new-access" || tokens.RefreshToken != "new-refresh" {
		t.Fatalf("tokens = %+v", tokens)
	}
	if requestBody["driver_type"] != "123云盘Open" || requestBody["refresh_token"] != "old-refresh" {
		t.Fatalf("request body = %+v", requestBody)
	}
}

func TestRefreshOAuthTokenErrors(t *testing.T) {
	for _, tc := range []struct {
		name, body string
		status     int
		wantCode   domain.ErrorCode
		wantText   string
	}{
		{"business failure", `{"success":false,"message":"刷新失败"}`, http.StatusOK, domain.CodeDriverError, "刷新失败"},
		{"success missing access token", `{"success":true,"data":{"refresh_token":"new-refresh"}}`, http.StatusOK, domain.CodeDriverError, "刷新访问令牌失败"},
		{"empty failure message", `{"success":false}`, http.StatusOK, domain.CodeDriverError, "刷新访问令牌失败"},
		{"invalid json", `not-json`, http.StatusOK, domain.CodeDriverError, "网盘服务异常"},
		{"unauthorized", `{"error":"invalid_token"}`, http.StatusUnauthorized, domain.CodeAuthExpired, "invalid_token"},
		{"forbidden", `unauthorized`, http.StatusForbidden, domain.CodePermissionDenied, "拒绝"},
		{"rate limited", `{"error":"refresh token failed"}`, http.StatusTooManyRequests, domain.CodeRateLimited, "频繁"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(tc.status)
				_, _ = io.WriteString(w, tc.body)
			}))
			defer server.Close()
			_, err := RefreshOAuthToken(context.Background(), server.Client(), server.URL, "百度网盘Open", "old-refresh")
			if err == nil {
				t.Fatal("期望刷新失败")
			}
			appErr, ok := domain.AsAppError(err)
			if !ok || appErr.Code != tc.wantCode || !strings.Contains(appErr.Message, tc.wantText) {
				t.Fatalf("error = %v, code=%v, want %s / %q", err, appErr, tc.wantCode, tc.wantText)
			}
		})
	}
}

func TestDataEnvelopeDecodesOnlySuccess(t *testing.T) {
	var v struct{ ID int }
	env, err := ParseDataEnvelope([]byte(`{"code":401,"data":"expired"}`), &v)
	if err != nil || env.Code != 401 {
		t.Fatalf("业务错误被覆盖: %+v %v", env, err)
	}
	if _, err := ParseDataEnvelope([]byte(`{"code":0,"data":"bad"}`), &v); err == nil {
		t.Fatal("未检查成功响应的结构")
	}
}
