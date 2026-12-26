package hlsproxy

import (
	"context"
	"crypto/tls"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
	"time"
)

// 一个 IP 正常 TLS，另一个 IP 只接受 TCP 不发 ServerHello；并行 dialer 必须用成功的那个。
func TestRacingTLSContextSkipsStalledAddress(t *testing.T) {
	good := httptest.NewTLSServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	defer good.Close()
	port := good.Listener.Addr().(*net.TCPAddr).Port

	stalled, err := net.Listen("tcp", net.JoinHostPort("127.0.0.2", strconv.Itoa(port)))
	if err != nil {
		t.Skipf("loopback alias unavailable: %v", err)
	}
	defer stalled.Close()
	stop := make(chan struct{})
	defer close(stop)
	go func() {
		for {
			c, err := stalled.Accept()
			if err != nil {
				return
			}
			go func() {
				<-stop
				_ = c.Close()
			}()
		}
	}()

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	lookup := func(context.Context, string) ([]net.IPAddr, error) {
		return []net.IPAddr{{IP: net.ParseIP("127.0.0.2")}, {IP: net.ParseIP("127.0.0.1")}}, nil
	}
	dial := newRacingTLSContext(&net.Dialer{Timeout: 2 * time.Second}, &tls.Config{InsecureSkipVerify: true}, 2*time.Second, lookup)
	start := time.Now()
	conn, err := dial(ctx, "tcp", net.JoinHostPort("race.test", strconv.Itoa(port)))
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer conn.Close()
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Fatalf("dial took %s; stalled address won", elapsed)
	}
	if tlsConn, ok := conn.(*tls.Conn); !ok || !tlsConn.ConnectionState().HandshakeComplete {
		t.Fatalf("returned connection is not a completed TLS connection: %T", conn)
	}
}
