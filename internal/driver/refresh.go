package driver

import (
	"context"
	"errors"
	"time"
)

type RefreshOutcome int

const (
	RefreshSuccess       RefreshOutcome = iota // 刷新成功
	RefreshRetryable                           // 网络超时等，可重试
	RefreshTokenRejected                       // 上游明确拒绝旧刷新令牌，等待重新授权
)

func (o RefreshOutcome) String() string {
	switch o {
	case RefreshSuccess:
		return "success"
	case RefreshRetryable:
		return "retryable"
	case RefreshTokenRejected:
		return "refresh_token_rejected"
	default:
		return "unknown"
	}
}

// RefreshCaller 区分主动调度与被动兜底。
type RefreshCaller int

const (
	CallerActive  RefreshCaller = iota // 主动调度器
	CallerPassive                      // 被动请求拦截
)

// AuthRefresher 由支持认证刷新的驱动实现；公共层据此托管到认证调度器。
type AuthRefresher interface {
	RefreshAuth(ctx context.Context, caller RefreshCaller) (RefreshOutcome, error)
}

// AccessTokenExpiryReader 从凭据读取到期时间，供调度使用。
type AccessTokenExpiryReader interface {
	AccessTokenExpiry(token string) time.Time
}

// ClassifyOAuthRefreshError 只有驱动明确标明旧令牌被拒绝时才停止重试。
func ClassifyOAuthRefreshError(err error) RefreshOutcome {
	var refreshErr *AuthRefreshError
	if errors.As(err, &refreshErr) {
		return refreshErr.Outcome
	}
	return RefreshRetryable
}

// AuthRefreshError 保留驱动的协议判断，初始化失败时也不丢失可重试/需重授权的区别。
type AuthRefreshError struct {
	Outcome RefreshOutcome
	Err     error
}

func (e *AuthRefreshError) Error() string { return e.Err.Error() }
func (e *AuthRefreshError) Unwrap() error { return e.Err }

type rejectedAccessTokenKey struct{}

// WithRejectedAccessToken 指明该请求使用的访问令牌已经被上游明确拒绝。
func WithRejectedAccessToken(ctx context.Context, token string) context.Context {
	return context.WithValue(ctx, rejectedAccessTokenKey{}, token)
}

func RejectedAccessToken(ctx context.Context) string {
	token, _ := ctx.Value(rejectedAccessTokenKey{}).(string)
	return token
}
