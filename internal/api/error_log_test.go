package api

import (
	"bytes"
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"litepan/internal/domain"
)

func TestLogAPIErrorLevelForVirtualSourceFailure(t *testing.T) {
	tests := []struct {
		name string
		code domain.ErrorCode
		want string
	}{
		{name: "source failure", code: domain.CodeSourceError, want: "level=WARN"},
		{name: "driver failure", code: domain.CodeDriverError, want: "level=ERROR"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var buf bytes.Buffer
			logger := slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelDebug}))
			req := httptest.NewRequest(http.MethodGet, "/api/files/download?account_id=54", nil)
			ctx := context.WithValue(req.Context(), requestLoggerCtxKey{}, logger)
			logAPIError(req.WithContext(ctx), domain.Errorf(tc.code, "虚拟源解析播放地址失败：context deadline exceeded"))
			if !strings.Contains(buf.String(), tc.want) {
				t.Fatalf("log level = %q, want %q", buf.String(), tc.want)
			}
		})
	}
}
