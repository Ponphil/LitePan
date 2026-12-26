package pan123open

import (
	"context"
	"strings"

	"litepan/internal/domain"
	"litepan/internal/driver"
	"litepan/internal/httpx"
)

const oauthRefreshPath = "/api/oauth/refresh"

// RefreshAuth 主动/被动认证刷新入口。
func (d *Driver) RefreshAuth(ctx context.Context, _ driver.RefreshCaller) (driver.RefreshOutcome, error) {
	_, err := d.doRefresh(ctx)
	if err != nil {
		return driver.ClassifyOAuthRefreshError(err), err
	}
	return driver.RefreshSuccess, nil
}

func (d *Driver) currentToken() string {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.token
}

func (d *Driver) oauthServer() string {
	if s := strings.TrimSpace(d.oauthBase); s != "" {
		return strings.TrimRight(s, "/")
	}
	return domain.DefaultOAuthServerURL
}

// doRefresh 调用 oauth 代理换取新的 access_token/refresh_token，成功后回写 account_auth_states。
func (d *Driver) doRefresh(ctx context.Context) (string, error) {
	return d.RefreshToken(ctx, d.currentToken, d.exchangeToken, driver.ClassifyOAuthRefreshError)
}

func (d *Driver) exchangeToken(ctx context.Context) (string, error) {
	d.mu.Lock()
	refresh := d.refresh
	d.mu.Unlock()
	if refresh == "" {
		return "", domain.Errorf(domain.CodeAuthExpired, "缺少 refresh_token，无法刷新访问令牌")
	}

	tokens, err := httpx.RefreshOAuthToken(ctx, d.client, d.oauthServer()+oauthRefreshPath, config.OAuthName, refresh)
	if err != nil {
		return "", err
	}

	d.mu.Lock()
	d.token = tokens.AccessToken
	if tokens.RefreshToken != "" {
		d.refresh = tokens.RefreshToken
	}
	token := d.token
	refreshTok := d.refresh
	d.mu.Unlock()

	if d.persist != nil {
		if err := d.persist(ctx, domain.AuthCredentials{
			AccessToken:  token,
			RefreshToken: refreshTok,
		}); err != nil {
			return "", domain.Wrap(domain.CodeInternal, err)
		}
	}
	return token, nil
}
