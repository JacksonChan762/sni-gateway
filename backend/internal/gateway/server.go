package gateway

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/netip"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
)

type Router interface{ ExitName(host string) string }

type SourceAccess interface{ Allowed(netip.Addr) bool }

// AccessStats counts completed source and published-route admission decisions.
type AccessStats struct {
	ExitDialFailures uint64 `json:"exit_dial_failures"`
	Allowed          uint64 `json:"allowed"`
	Denied           uint64 `json:"denied"`
}

// DefaultMaxConnections is the admission limit when no custom limit is set.
const DefaultMaxConnections = 2048

// TLSStats counts admitted connections and rejections by the TLS admission limit.
type TLSStats struct {
	Active   int    `json:"active"`
	Limit    int    `json:"limit"`
	Rejected uint64 `json:"rejected"`
}

// Server accepts clear HTTP redirects and TLS passthrough on separate ports.
type Server struct {
	Router Router
	// Backup is optional. It must return only a verified, published exit.
	Backup                        func(string) string
	upBytes, downBytes, failovers atomic.Uint64
	Access                        SourceAccess
	HTTPAddr                      string
	TLSAddr                       string
	IdleTimeout                   time.Duration
	MaxConnections                int // Zero selects DefaultMaxConnections.

	http         *http.Server
	listener     net.Listener
	httpListener net.Listener
	cancelAccept context.CancelFunc
	mu           sync.Mutex
	active       map[net.Conn]net.Conn
	closed       bool
	limit        int
	rejected     uint64
	wg           sync.WaitGroup
	allowed      atomic.Uint64
	denied       atomic.Uint64
	dialFailures atomic.Uint64
	httpReady    atomic.Bool
	tlsReady     atomic.Bool
	dialExit     func(context.Context, string, string, uint16) (net.Conn, error)
}

func (s *Server) Traffic() (up, down, failovers uint64) {
	return s.upBytes.Load(), s.downBytes.Load(), s.failovers.Load()
}

func (s *Server) AccessStats() AccessStats {
	return AccessStats{Allowed: s.allowed.Load(), Denied: s.denied.Load(), ExitDialFailures: s.dialFailures.Load()}
}

func (s *Server) Ready() bool { return s.httpReady.Load() && s.tlsReady.Load() }

func (s *Server) sourceAllowed(ip netip.Addr) bool {
	return s.Access == nil || s.Access.Allowed(ip.WithZone("").Unmap())
}

func (s *Server) connectionLimit() int {
	if s.MaxConnections == 0 {
		return DefaultMaxConnections
	}
	return s.MaxConnections
}

// TLSStats returns a snapshot for this server process. Active includes handshakes.
func (s *Server) TLSStats() TLSStats {
	s.mu.Lock()
	defer s.mu.Unlock()
	limit := s.limit
	if limit == 0 {
		limit = s.connectionLimit()
	}
	return TLSStats{Active: len(s.active), Limit: limit, Rejected: s.rejected}
}

func (s *Server) Start(ctx context.Context) error {
	limit := s.connectionLimit()
	if limit < 0 {
		return fmt.Errorf("maximum TLS connections must be non-negative, got %d", limit)
	}
	listener, err := net.Listen("tcp", s.TLSAddr)
	if err != nil {
		return err
	}
	httpListener, err := net.Listen("tcp", s.HTTPAddr)
	if err != nil {
		listener.Close()
		return err
	}
	s.mu.Lock()
	if s.closed || s.listener != nil {
		closed := s.closed
		s.mu.Unlock()
		listener.Close()
		httpListener.Close()
		if closed {
			return net.ErrClosed
		}
		return errors.New("gateway already started")
	}
	acceptCtx, cancelAccept := context.WithCancel(ctx)
	httpServer := &http.Server{
		Addr: s.HTTPAddr, ReadHeaderTimeout: 5 * time.Second, IdleTimeout: 30 * time.Second,
		ReadTimeout: 10 * time.Second, WriteTimeout: 10 * time.Second, MaxHeaderBytes: 32 << 10,
		Handler: http.HandlerFunc(s.redirect),
	}
	s.listener = listener
	s.httpListener = httpListener
	s.cancelAccept = cancelAccept
	s.active = make(map[net.Conn]net.Conn)
	s.limit = limit
	s.http = httpServer
	s.httpReady.Store(true)
	s.tlsReady.Store(true)
	s.wg.Add(1)
	s.mu.Unlock()
	go func() {
		defer s.httpReady.Store(false)
		if err := httpServer.Serve(httpListener); err != nil && !errors.Is(err, http.ErrServerClosed) && !errors.Is(err, net.ErrClosed) {
			log.Printf("HTTP ingress failed: %v", err)
		}
	}()
	go func() {
		<-acceptCtx.Done()
		if ctx.Err() != nil {
			s.Close()
		}
	}()
	go func() {
		defer s.wg.Done()
		defer s.tlsReady.Store(false)
		s.serveTLS(acceptCtx, listener)
	}()
	return nil
}

func (s *Server) serveTLS(ctx context.Context, listener net.Listener) {
	var retryDelay time.Duration
	for ctx.Err() == nil {
		conn, err := listener.Accept()
		if err != nil {
			if ctx.Err() != nil || errors.Is(err, net.ErrClosed) {
				return
			}
			if !retryableAcceptError(err) {
				log.Printf("TLS ingress failed: %v", err)
				return
			}
			if retryDelay == 0 {
				retryDelay = 5 * time.Millisecond
			} else {
				retryDelay = min(retryDelay*2, time.Second)
			}
			log.Printf("TLS ingress accept failed: %v, retrying in %s", err, retryDelay)
			timer := time.NewTimer(retryDelay)
			select {
			case <-ctx.Done():
				timer.Stop()
				return
			case <-timer.C:
				continue
			}
		}
		retryDelay = 0
		s.mu.Lock()
		if s.closed || ctx.Err() != nil {
			s.mu.Unlock()
			conn.Close()
			return
		}
		if len(s.active) >= s.limit {
			s.rejected++
			s.mu.Unlock()
			conn.Close()
			continue
		}
		s.active[conn] = nil
		s.wg.Add(1)
		s.mu.Unlock()
		go func() {
			defer func() {
				s.mu.Lock()
				delete(s.active, conn)
				s.mu.Unlock()
				s.wg.Done()
			}()
			s.handleTLS(ctx, conn)
		}()
	}
}

func retryableAcceptError(err error) bool {
	if errors.Is(err, syscall.EMFILE) || errors.Is(err, syscall.ENFILE) ||
		errors.Is(err, syscall.ENOBUFS) || errors.Is(err, syscall.ENOMEM) {
		return true
	}
	var networkError net.Error
	return errors.As(err, &networkError) && networkError.Temporary()
}

func (s *Server) Close() {
	s.mu.Lock()
	s.closed = true
	s.httpReady.Store(false)
	s.tlsReady.Store(false)
	if s.cancelAccept != nil {
		s.cancelAccept()
	}
	listener, httpListener, httpServer := s.listener, s.httpListener, s.http
	s.listener, s.httpListener = nil, nil
	connections := make([]net.Conn, 0, len(s.active)*2)
	for in, out := range s.active {
		connections = append(connections, in)
		if out != nil {
			connections = append(connections, out)
		}
	}
	s.mu.Unlock()
	if listener != nil {
		listener.Close()
	}
	if httpListener != nil {
		httpListener.Close()
	}
	for _, conn := range connections {
		conn.Close()
	}
	if httpServer != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		httpServer.Shutdown(ctx)
	}
	s.wg.Wait()
}

func (s *Server) redirect(w http.ResponseWriter, r *http.Request) {
	peer, _ := netip.ParseAddrPort(r.RemoteAddr)
	if !s.sourceAllowed(peer.Addr()) {
		s.denied.Add(1)
		http.Error(w, "Forbidden", http.StatusForbidden)
		return
	}
	host := strings.ToLower(r.Host)
	if name, _, err := net.SplitHostPort(host); err == nil {
		host = name
	}
	if !validDNSName(strings.TrimSuffix(host, ".")) || s.Router.ExitName(host) == "" {
		s.denied.Add(1)
		http.NotFound(w, r)
		return
	}
	s.allowed.Add(1)
	http.Redirect(w, r, "https://"+host+r.URL.RequestURI(), http.StatusPermanentRedirect)
}

func (s *Server) handleTLS(ctx context.Context, in net.Conn) {
	defer in.Close()
	peer, _ := in.RemoteAddr().(*net.TCPAddr)
	if peer == nil || !s.sourceAllowed(peer.AddrPort().Addr()) {
		s.denied.Add(1)
		return
	}
	host, preface, err := ReadServerName(in)
	if err != nil {
		s.denied.Add(1)
		return
	}
	exit := s.Router.ExitName(host)
	if exit == "" {
		s.denied.Add(1)
		return
	}
	s.allowed.Add(1)
	dial := s.dialExit
	if dial == nil {
		dial = DialSOCKSContext
	}
	out, err := s.connect(ctx, dial, exit, host)
	if err != nil {
		return
	}
	defer out.Close()
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return
	}
	s.active[in] = out
	s.mu.Unlock()
	timeout := s.IdleTimeout
	if timeout == 0 {
		timeout = 5 * time.Minute
	}
	in, out, stopIdle := watchIdle(in, out, timeout)
	client := in.(*activityConn)
	client.readBytes, client.writtenBytes = &s.upBytes, &s.downBytes
	defer stopIdle()
	if _, err := io.Copy(out, bytes.NewReader(preface)); err != nil {
		return
	}
	done := make(chan struct{})
	go func() {
		copyTraffic(out, in)
		if half, ok := out.(interface{ CloseWrite() error }); ok {
			half.CloseWrite()
		}
		close(done)
	}()
	copyTraffic(in, out)
	if half, ok := in.(interface{ CloseWrite() error }); ok {
		half.CloseWrite()
	}
	in.Close()
	<-done
}

func (s *Server) connect(ctx context.Context, dial func(context.Context, string, string, uint16) (net.Conn, error), exit, host string) (net.Conn, error) {
	out, err := dial(ctx, "singbox-"+exit+":1080", host, 443)
	if err == nil || ctx.Err() != nil {
		return out, err
	}
	s.dialFailures.Add(1)
	if s.Backup == nil {
		return nil, err
	}
	backup := s.Backup(exit)
	if backup == "" || backup == exit || ctx.Err() != nil {
		return nil, err
	}
	// Retry once and only before any application bytes have been sent.
	out, err = dial(ctx, "singbox-"+backup+":1080", host, 443)
	if err == nil {
		s.failovers.Add(1)
	} else if ctx.Err() == nil {
		s.dialFailures.Add(1)
	}
	return out, err
}

const trafficBufferSize = 32 * 1024

var trafficBuffers = sync.Pool{New: func() any { return new([trafficBufferSize]byte) }}

func copyTraffic(dst io.Writer, src io.Reader) (int64, error) {
	buffer := trafficBuffers.Get().(*[trafficBufferSize]byte)
	defer trafficBuffers.Put(buffer)
	return io.CopyBuffer(dst, src, buffer[:])
}

// watchIdle closes both sides when neither direction transfers data.
func watchIdle(in, out net.Conn, timeout time.Duration) (net.Conn, net.Conn, func()) {
	started := time.Now()
	var last atomic.Int64
	touch := func() {
		elapsed := time.Since(started).Nanoseconds()
		for {
			previous := last.Load()
			if elapsed <= previous || last.CompareAndSwap(previous, elapsed) {
				return
			}
		}
	}
	// Share the runtime timer queue. No goroutine sits waiting per stream.
	// Touch remains lock-free and rescheduling happens only at expiry.
	var mu sync.Mutex
	var timer *time.Timer
	stopped := false
	mu.Lock()
	timer = time.AfterFunc(timeout, func() {
		mu.Lock()
		defer mu.Unlock()
		if stopped {
			return
		}
		remaining := timeout - (time.Since(started) - time.Duration(last.Load()))
		if remaining > 0 {
			timer.Reset(remaining)
			return
		}
		in.Close()
		out.Close()
	})
	mu.Unlock()
	stop := func() { mu.Lock(); stopped = true; timer.Stop(); mu.Unlock() }
	return &activityConn{Conn: in, touch: touch}, &activityConn{Conn: out, touch: touch}, stop
}

type activityConn struct {
	net.Conn
	touch                   func()
	readBytes, writtenBytes *atomic.Uint64
}

func (c *activityConn) Read(p []byte) (int, error) {
	n, err := c.Conn.Read(p)
	if n > 0 && c.readBytes != nil {
		c.readBytes.Add(uint64(n))
	}
	if n > 0 {
		c.touch()
	}
	return n, err
}

func (c *activityConn) Write(p []byte) (int, error) {
	n, err := c.Conn.Write(p)
	if n > 0 && c.writtenBytes != nil {
		c.writtenBytes.Add(uint64(n))
	}
	if n > 0 {
		c.touch()
	}
	return n, err
}

func (c *activityConn) CloseWrite() error {
	if conn, ok := c.Conn.(interface{ CloseWrite() error }); ok {
		return conn.CloseWrite()
	}
	return nil
}
