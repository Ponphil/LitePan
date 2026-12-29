package settings

import "litepan/internal/outboundproxy"

// OutboundProxy 返回当前保存的全局出站代理配置；是否使用由各功能自行决定。
func (s *Service) OutboundProxy() outboundproxy.Config {
	if s == nil {
		return outboundproxy.Config{}
	}
	return outboundproxy.Config{
		Enabled:  s.Bool(KeyGlobalProxyEnabled),
		URL:      s.String(KeyGlobalProxyURL),
		Username: s.String(KeyGlobalProxyUsername),
		Password: s.String(KeyGlobalProxyPassword),
		Bypass:   s.String(KeyGlobalProxyBypass),
	}
}
