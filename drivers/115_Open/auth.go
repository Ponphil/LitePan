package pan115open

import (
	"context"
	"net/url"

	"litepan/internal/domain"
	"litepan/internal/driver"
)

func (d *Driver) RefreshAuth(ctx context.Context, _ driver.RefreshCaller) (driver.RefreshOutcome, error) {
	if err := d.beforeCall(ctx); err != nil {
		return driver.RefreshRetryable, err
	}
	_, err := d.doRefresh(ctx)
	if err != nil {
		return driver.ClassifyOAuthRefreshError(err), err
	}
	return driver.RefreshSuccess, nil
}

type refreshData struct {
	AccessToken  string `json:"access_token"`
	RefreshToken string `json:"refresh_token"`
}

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
	form := urlValues(map[string]string{"refresh_token": refresh})
	var data refreshData
	if err := d.postPassport(ctx, refreshURL, form, &data); err != nil {
		return "", err
	}
	if data.AccessToken == "" {
		return "", domain.Errorf(domain.CodeDriverError, "115 刷新响应缺少 access_token")
	}
	d.mu.Lock()
	d.token = data.AccessToken
	if data.RefreshToken != "" {
		d.refresh = data.RefreshToken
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

func urlValues(values map[string]string) url.Values {
	out := url.Values{}
	for k, v := range values {
		out.Set(k, v)
	}
	return out
}
