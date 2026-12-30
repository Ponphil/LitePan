package settings

import (
	"net/url"
	"strings"

	"litepan/internal/domain"
	"litepan/internal/outboundproxy"
)

// 0028 和旧备份恢复都会带入旧 TMDB 地址。保留旧版优先使用独立账号密码的规则。
func splitProxyCredentials(values map[string]string) map[string]string {
	raw := strings.TrimSpace(values[KeyGlobalProxyURL])
	if !strings.Contains(raw, "@") {
		return nil
	}
	u, err := url.Parse(raw)
	if err != nil {
		delete(values, KeyGlobalProxyURL) // 畸形地址不回显，保留数据库原值。
		return nil
	}
	if u.User == nil {
		return nil
	}
	user := u.User
	u.User = nil
	split := map[string]string{KeyGlobalProxyURL: u.String()}
	if values[KeyGlobalProxyUsername] == "" || values[KeyGlobalProxyPassword] == "" {
		split[KeyGlobalProxyUsername] = user.Username()
		split[KeyGlobalProxyPassword], _ = user.Password()
	}
	return split
}

// SavedProxyPassword 只允许测试和保存时在同一个代理端点复用已有密码。
func (s *Service) SavedProxyPassword(address string) (string, error) {
	cfg := s.OutboundProxy()
	if cfg.Password == "" {
		return "", nil
	}
	old, oldErr := url.Parse(cfg.URL)
	next, err := url.Parse(address)
	if oldErr != nil || err != nil || old.Scheme != next.Scheme || !strings.EqualFold(old.Host, next.Host) {
		return "", domain.Errorf(domain.CodeValidation, "代理地址已变更，请重新输入密码，无需认证时请清空密码")
	}
	return cfg.Password, nil
}

// OutboundProxy 返回当前保存的全局出站代理配置；是否使用由各功能自行决定。
func (s *Service) OutboundProxy() outboundproxy.Config {
	if s == nil {
		return outboundproxy.Config{}
	}
	// 同一次读取不能混用两次保存的地址和密码。
	s.mu.RLock()
	defer s.mu.RUnlock()
	return outboundproxy.Config{
		Enabled:  parseBool(s.vals[KeyGlobalProxyEnabled]),
		URL:      s.vals[KeyGlobalProxyURL],
		Username: s.vals[KeyGlobalProxyUsername],
		Password: s.vals[KeyGlobalProxyPassword],
		Bypass:   s.vals[KeyGlobalProxyBypass],
	}
}
