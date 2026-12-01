package quark

import (
	"context"
	"net/http"
	"strings"

	"litepan/internal/domain"
	"litepan/internal/driver"
)

func (d *Driver) SetAuthCredentials(creds domain.AuthCredentials) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if c := strings.TrimSpace(creds.Cookie); c != "" {
		d.cookie = c
		d.cookieDirty = false
	}
}

func (d *Driver) SetAuthPersister(fn driver.AuthPersistFunc) { d.persist = fn }

func (d *Driver) SetRequestIntervalGate(gate driver.RequestIntervalGate) { d.intervalGate = gate }

func (d *Driver) currentCookie() string {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.cookie
}

// consumeCookieChanged 读取并清空"上次请求是否吸收了新 Cookie"标记。
func (d *Driver) consumeCookieChanged() bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	changed := d.lastCookieChanged
	d.lastCookieChanged = false
	return changed
}

// RefreshAuth 健康检查；无 refresh_token，仅验 Cookie。
func (d *Driver) RefreshAuth(ctx context.Context, _ driver.RefreshCaller) (driver.RefreshOutcome, error) {
	if err := d.Ping(ctx); err != nil {
		if domain.IsAuthExpiredError(err) {
			return driver.RefreshFatal, err
		}
		return driver.RefreshRetryable, err
	}
	return driver.RefreshSuccess, nil
}

// absorbSetCookie 吸收夸克下发的 __puus/__pus 增量 Cookie，合并后回写 account_auth_states。
func (d *Driver) absorbSetCookie(ctx context.Context, header http.Header) {
	raw := header.Values("Set-Cookie")
	parsed := (&http.Response{Header: http.Header{"Set-Cookie": raw}}).Cookies()
	incoming := map[string]string{}
	for _, c := range parsed {
		if (c.Name == "__puus" || c.Name == "__pus") && c.Value != "" {
			incoming[c.Name] = c.Value
		}
	}
	d.mu.Lock()
	if len(incoming) > 0 {
		keys, vals := parseCookie(d.cookie)
		changed := false
		for name, val := range incoming {
			if vals[name] != val {
				if _, ok := vals[name]; !ok {
					keys = append(keys, name)
				}
				vals[name] = val
				changed = true
			}
		}
		if changed {
			d.cookie = buildCookie(keys, vals)
			d.cookieDirty = true
			d.lastCookieChanged = true
		}
	}
	if !d.cookieDirty || d.persist == nil {
		d.mu.Unlock()
		return
	}
	newCookie, persist := d.cookie, d.persist
	d.mu.Unlock()

	// 写库失败时先用内存中的 Cookie，并在后续响应重试落库。
	err := persist(ctx, domain.AuthCredentials{Cookie: newCookie})
	d.mu.Lock()
	d.cookieDirty = err != nil || d.cookie != newCookie
	d.mu.Unlock()
}

func parseCookie(s string) ([]string, map[string]string) {
	keys := []string{}
	vals := map[string]string{}
	for _, part := range strings.Split(s, ";") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		i := strings.Index(part, "=")
		if i < 0 {
			continue
		}
		k := strings.TrimSpace(part[:i])
		if k == "" {
			continue
		}
		if _, ok := vals[k]; !ok {
			keys = append(keys, k)
		}
		vals[k] = strings.TrimSpace(part[i+1:])
	}
	return keys, vals
}

func buildCookie(keys []string, vals map[string]string) string {
	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		parts = append(parts, k+"="+vals[k])
	}
	return strings.Join(parts, "; ")
}
