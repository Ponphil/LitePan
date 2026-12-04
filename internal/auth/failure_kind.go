package auth

import "litepan/internal/domain"

func classifyFailureKind(cause error) domain.AuthFailureKind {
	if domain.IsNetworkError(cause) {
		return domain.AuthFailureNetwork
	}
	if domain.IsAuthExpiredError(cause) {
		return domain.AuthFailureAuth
	}
	return domain.AuthFailureUpstream
}
