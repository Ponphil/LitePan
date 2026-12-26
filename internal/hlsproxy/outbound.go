package hlsproxy

import (
	"context"
	"errors"
	"net/netip"
	"syscall"
)

func publicMediaIP(ip netip.Addr) bool {
	ip = ip.Unmap()
	if !ip.IsGlobalUnicast() || ip.IsPrivate() || ip.Zone() != "" {
		return false
	}
	if ip.Is6() && !netip.MustParsePrefix("2000::/3").Contains(ip) {
		return false
	}
	for _, reserved := range []string{
		"0.0.0.0/8", "100.64.0.0/10", "192.0.0.0/24", "192.0.2.0/24", "192.88.99.0/24",
		"198.18.0.0/15", "198.51.100.0/24", "203.0.113.0/24", "240.0.0.0/4",
		"2001::/23", "2001:db8::/32", "2002::/16", "3fff::/20",
	} {
		if netip.MustParsePrefix(reserved).Contains(ip) {
			return false
		}
	}
	return true
}

// 在 DNS 解析后、每次 connect 前检查实际端点。HTTP、TLS 竞速和重定向共用同一拨号器。
func outboundControl(allowed []string) func(context.Context, string, string, syscall.RawConn) error {
	private := make(map[netip.AddrPort]bool, len(allowed))
	for _, value := range allowed {
		if ap, err := netip.ParseAddrPort(value); err == nil {
			private[netip.AddrPortFrom(ap.Addr().Unmap(), ap.Port())] = true
		}
	}
	return func(_ context.Context, _, address string, _ syscall.RawConn) error {
		ap, err := netip.ParseAddrPort(address)
		if err != nil || (!publicMediaIP(ap.Addr()) && !private[netip.AddrPortFrom(ap.Addr().Unmap(), ap.Port())]) {
			return errors.New("HLS 上游不在允许的网络范围内")
		}
		return nil
	}
}
