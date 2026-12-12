package gateway

import (
	"bytes"
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"runtime"
	"testing"
	"time"
)

func TestFailoverBeforeRelayOnly(t *testing.T) {
	s := &Server{}
	calls := 0
	dial := func(ctx context.Context, addr, host string, port uint16) (net.Conn, error) {
		calls++
		if host != "approved.example" || port != 443 {
			t.Fatal("destination changed")
		}
		if addr == "singbox-main:1080" {
			return nil, errors.New("offline")
		}
		if addr != "singbox-reserve:1080" {
			t.Fatal("unknown fallback")
		}
		c, p := net.Pipe()
		p.Close()
		return c, nil
	}
	if _, err := s.connect(t.Context(), dial, "main", "approved.example"); err == nil || calls != 1 {
		t.Fatal("unexpected implicit failover")
	}
	s.Backup = func(string) string { return "reserve" }
	c, err := s.connect(t.Context(), dial, "main", "approved.example")
	if err != nil || calls != 3 || s.failovers.Load() != 1 {
		t.Fatal("expected one retry")
	}
	c.Close()
}

// Exercise actual loopback TLS admission, SNI extraction, bidirectional copying
// and shutdown. The SOCKS destination is an in-memory echo peer.
func TestLoopbackRelayLoad(t *testing.T) {
	if os.Getenv("SNI_LOAD_TEST") != "1" {
		t.Skip("opt-in high descriptor count")
	}
	a, b := net.Pipe()
	go func() { defer a.Close(); _ = tls.Client(a, &tls.Config{ServerName: "approved.example"}).Handshake() }()
	_, wire, err := ReadServerName(b)
	b.Close()
	if err != nil {
		t.Fatal(err)
	}
	for _, size := range []int{1000, 5000, 10000} {
		t.Run(fmt.Sprint(size), func(t *testing.T) {
			s := &Server{Router: onlyApproved{}, HTTPAddr: "127.0.0.1:0", TLSAddr: "127.0.0.1:0", MaxConnections: size}
			s.dialExit = func(context.Context, string, string, uint16) (net.Conn, error) {
				relay, echo := net.Pipe()
				go func() { defer echo.Close(); _, _ = io.Copy(echo, echo) }()
				return relay, nil
			}
			if err := s.Start(t.Context()); err != nil {
				t.Fatal(err)
			}
			defer s.Close()
			clients := make([]net.Conn, 0, size)
			defer func() {
				for _, c := range clients {
					c.Close()
				}
			}()
			started := time.Now()
			buf := make([]byte, len(wire))
			for i := 0; i < size; i++ {
				c, err := net.DialTimeout("tcp", s.listener.Addr().String(), 3*time.Second)
				if err != nil {
					t.Fatal(i, err)
				}
				clients = append(clients, c)
				c.SetDeadline(time.Now().Add(10 * time.Second))
				if _, err := c.Write(wire); err != nil {
					t.Fatal(i, err)
				}
				if _, err := io.ReadFull(c, buf); err != nil || !bytes.Equal(buf, wire) {
					t.Fatal(i, err)
				}
			}
			if s.TLSStats().Active != size || s.TLSStats().Rejected != 0 {
				t.Fatal(s.TLSStats())
			}
			var mem runtime.MemStats
			runtime.ReadMemStats(&mem)
			t.Logf("held=%d rejected=0 elapsed=%v goroutines=%d heapMiB=%.1f", size, time.Since(started), runtime.NumGoroutine(), float64(mem.HeapAlloc)/(1<<20))
			s.Close()
			if s.TLSStats().Active != 0 {
				t.Fatal("leaked connections")
			}
		})
	}
}
