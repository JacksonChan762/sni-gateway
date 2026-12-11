package gateway

import (
	"context"
	"crypto/tls"
	"errors"
	"io"
	"net"
	"net/http"
	"net/netip"
	"sync/atomic"
	"testing"
	"time"
)

type accessFunc func(netip.Addr) bool

func (f accessFunc) Allowed(ip netip.Addr) bool { return f(ip) }

type onlyApproved struct{}

func (onlyApproved) ExitName(host string) string {
	if host == "approved.example" {
		return "test"
	}
	return ""
}

func TestAccessChecksRealPeersOnBothPorts(t *testing.T) {
	for _, loopback := range []string{"127.0.0.1", "::1"} {
		t.Run(loopback, func(t *testing.T) {
			ip := netip.MustParseAddr(loopback)
			var allow atomic.Bool
			dials := make(chan string, 2)
			addr := net.JoinHostPort(loopback, "0")
			server := &Server{
				Router: onlyApproved{}, HTTPAddr: addr, TLSAddr: addr,
				Access: accessFunc(func(peer netip.Addr) bool {
					return peer == netip.MustParseAddr("192.0.2.10") || peer == ip && allow.Load()
				}),
				dialExit: func(_ context.Context, proxyAddr, host string, port uint16) (net.Conn, error) {
					if proxyAddr != "singbox-test:1080" || port != 443 {
						t.Errorf("unexpected exit address %q or destination port %d", proxyAddr, port)
					}
					dials <- host
					return nil, errors.New("test exit unavailable")
				},
			}
			if err := server.Start(context.Background()); err != nil {
				if loopback == "::1" {
					t.Skipf("IPv6 loopback unavailable: %v", err)
				}
				t.Fatal(err)
			}
			t.Cleanup(server.Close)
			client := &http.Client{Timeout: time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }, Transport: &http.Transport{}}
			t.Cleanup(client.CloseIdleConnections)
			request := func(host string, want int) {
				t.Helper()
				req, err := http.NewRequest(http.MethodGet, "http://"+server.httpListener.Addr().String()+"/hello?q=1", nil)
				if err != nil {
					t.Fatal(err)
				}
				req.Host = host
				req.Header.Set("X-Forwarded-For", "192.0.2.10")
				req.Header.Set("Forwarded", "for=192.0.2.10")
				res, err := client.Do(req)
				if err != nil {
					t.Fatal(err)
				}
				defer res.Body.Close()
				_, _ = io.Copy(io.Discard, res.Body)
				if res.StatusCode != want {
					t.Fatalf("%s status = %d, want %d", host, res.StatusCode, want)
				}
				if want == http.StatusPermanentRedirect && res.Header.Get("Location") != "https://approved.example/hello?q=1" {
					t.Fatalf("unexpected redirect: %s", res.Header.Get("Location"))
				}
			}
			handshake := func(host string) {
				t.Helper()
				conn, err := net.DialTimeout("tcp", server.listener.Addr().String(), time.Second)
				if err != nil {
					t.Fatal(err)
				}
				defer conn.Close()
				_ = conn.SetDeadline(time.Now().Add(time.Second))
				err = tls.Client(conn, &tls.Config{ServerName: host}).Handshake()
				var timeout net.Error
				if err == nil || errors.As(err, &timeout) && timeout.Timeout() {
					t.Fatalf("test exit should close the handshake promptly: %v", err)
				}
			}
			request("approved.example", http.StatusForbidden)
			handshake("approved.example")
			allow.Store(true)
			request("approved.example", http.StatusPermanentRedirect)
			request("other.example", http.StatusNotFound)
			handshake("other.example")
			handshake("approved.example")
			if len(dials) != 1 || <-dials != "approved.example" {
				t.Fatal("unexpected exit admission")
			}
			if got := server.AccessStats(); got != (AccessStats{Allowed: 2, Denied: 4, ExitDialFailures: 1}) {
				t.Fatalf("access counts = %+v", got)
			}
		})
	}
}

func TestIngressReadinessTracksListeners(t *testing.T) {
	for _, listener := range []string{"http", "tls"} {
		t.Run(listener, func(t *testing.T) {
			s := &Server{HTTPAddr: "127.0.0.1:0", TLSAddr: "127.0.0.1:0"}
			if s.Ready() {
				t.Fatal("ready before start")
			}
			if err := s.Start(context.Background()); err != nil {
				t.Fatal(err)
			}
			defer s.Close()
			if !s.Ready() {
				t.Fatal("listeners not ready")
			}
			if listener == "http" {
				s.httpListener.Close()
			} else {
				s.listener.Close()
			}
			deadline := time.Now().Add(time.Second)
			for s.Ready() && time.Now().Before(deadline) {
				time.Sleep(time.Millisecond)
			}
			if s.Ready() {
				t.Fatal("stopped listener still ready")
			}
		})
	}
}
