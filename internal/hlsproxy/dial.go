package hlsproxy

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"time"
)

// newRacingTLSContext 在多个解析地址间并行完成 TLS 握手，用第一个成功的连接。
// 一些源站的 DNS 同时返回可用 IP 和“TCP 连上但 TLS 卡死”的 IP；http.Transport
// 选中后者时会一直等到 TLSHandshakeTimeout，浏览器（Happy Eyeballs）则会避开。
func newRacingTLSContext(base *net.Dialer, baseTLS *tls.Config, timeout time.Duration, lookup func(context.Context, string) ([]net.IPAddr, error)) func(context.Context, string, string) (net.Conn, error) {
	configFor := func(host string) *tls.Config {
		cfg := &tls.Config{}
		if baseTLS != nil {
			cfg = baseTLS.Clone()
		}
		cfg.ServerName = host
		if len(cfg.NextProtos) == 0 {
			cfg.NextProtos = []string{"h2", "http/1.1"}
		}
		return cfg
	}
	dialOne := func(ctx context.Context, network, ip, port, serverName string) (net.Conn, error) {
		d := &tls.Dialer{NetDialer: base, Config: configFor(serverName)}
		return d.DialContext(ctx, network, net.JoinHostPort(ip, port))
	}

	return func(ctx context.Context, network, addr string) (net.Conn, error) {
		host, port, err := net.SplitHostPort(addr)
		if err != nil {
			return nil, err
		}
		addrs, err := lookup(ctx, host)
		if err != nil {
			return nil, err
		}
		if len(addrs) == 0 {
			return nil, fmt.Errorf("no address for %s", host)
		}
		if len(addrs) == 1 {
			ctx, cancel := context.WithTimeout(ctx, timeout)
			defer cancel()
			return dialOne(ctx, network, addrs[0].IP.String(), port, host)
		}

		raceCtx, cancel := context.WithTimeout(ctx, timeout)
		type result struct {
			conn net.Conn
			err  error
		}
		results := make(chan result, len(addrs))
		for _, ipAddr := range addrs {
			ip := ipAddr.IP.String()
			go func() {
				conn, err := dialOne(raceCtx, network, ip, port, host)
				results <- result{conn: conn, err: err}
			}()
		}
		drain := func(remaining int) {
			go func() {
				for j := 0; j < remaining; j++ {
					if rest := <-results; rest.conn != nil {
						_ = rest.conn.Close()
					}
				}
			}()
		}
		var errs []error
		for i := range addrs {
			select {
			case got := <-results:
				if got.err == nil {
					cancel()
					drain(len(addrs) - i - 1)
					return got.conn, nil
				}
				errs = append(errs, got.err)
			case <-ctx.Done():
				cancel()
				drain(len(addrs) - i)
				return nil, ctx.Err()
			}
		}
		cancel()
		return nil, errors.Join(errs...)
	}
}
