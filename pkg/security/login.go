package security

import (
	"net"
	"net/http"
	"sync"
	"time"
)

// 未配置可信代理时，限流只认 TCP 对端。
func PeerIP(r *http.Request) string {
	if ip, _, err := net.SplitHostPort(r.RemoteAddr); err == nil {
		return ip
	}
	return r.RemoteAddr
}

type LoginAttempts struct {
	mu    sync.Mutex
	peers map[string]loginWindow
}

type loginWindow struct {
	start time.Time
	count int
}

// 先占用一次尝试，验证成功后清除，避免并发请求绕过次数限制。
func (a *LoginAttempts) Allow(ip string) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	now := time.Now()
	if a.peers == nil {
		a.peers = make(map[string]loginWindow)
	}
	w, ok := a.peers[ip]
	if !ok && len(a.peers) >= 1024 {
		var oldest string
		var first time.Time
		for key, entry := range a.peers {
			if first.IsZero() || entry.start.Before(first) {
				oldest, first = key, entry.start
			}
		}
		delete(a.peers, oldest)
	}
	if !ok || now.Sub(w.start) >= 5*time.Minute {
		w = loginWindow{start: now}
	}
	if w.count >= 8 {
		return false
	}
	w.count++
	a.peers[ip] = w
	return true
}

func (a *LoginAttempts) Clear(ip string) {
	a.mu.Lock()
	delete(a.peers, ip)
	a.mu.Unlock()
}
