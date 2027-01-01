// Package proxy implements the local SOCKS5 (CONNECT only) and HTTP CONNECT
// gateway. It relays TCP streams through a DialFunc supplied by the session layer.
//
// Security rules enforced here, not by callers:
//   - A Server cannot exist without a DialFunc.
//   - A listener on any non-loopback address requires credentials. Listen
//     checks this, so there is no way to bind to the LAN without them.
//   - Each connection has a handshake deadline. Concurrent connections are capped.
//   - A panic in one connection handler closes that connection only.
//   - Nothing in this package logs request content, addresses or credentials.
package proxy

import (
	"context"
	"crypto/subtle"
	"errors"
	"fmt"
	"io"
	"net"
	"strconv"
	"sync"
	"time"
)

// Default limits used when Config leaves a field at zero.
const (
	DefaultHandshakeTimeout = 10 * time.Second
	DefaultDialTimeout      = 15 * time.Second
	DefaultMaxConns         = 256
	maxCredentialBytes      = 255 // SOCKS5 (RFC 1929) length limit
)

// Protocol selects which wire protocol a listener speaks.
type Protocol string

const (
	ProtocolSOCKS5      Protocol = "socks5"
	ProtocolHTTPConnect Protocol = "http-connect"
)

// DialFunc opens an outbound TCP connection through the tunnel.
type DialFunc func(ctx context.Context, network, address string) (net.Conn, error)

// Credentials protect a gateway. A nil *Credentials means no authentication.
type Credentials struct {
	Username string
	Password string
}

// Validate requires a non-empty username and password of at most 255 bytes each.
func (c *Credentials) Validate() error {
	if c == nil {
		return errors.New("credentials are nil")
	}
	if c.Username == "" || c.Password == "" {
		return errors.New("username and password are required")
	}
	if len(c.Username) > maxCredentialBytes || len(c.Password) > maxCredentialBytes {
		return errors.New("username and password must be at most 255 bytes")
	}
	return nil
}

// Check reports whether user and password match. Both comparisons always run,
// so the timing does not reveal which one failed.
func (c *Credentials) Check(user, pass string) bool {
	u := subtle.ConstantTimeCompare([]byte(user), []byte(c.Username))
	p := subtle.ConstantTimeCompare([]byte(pass), []byte(c.Password))
	return u&p == 1
}

// Config configures a Server. Zero values take the defaults above.
type Config struct {
	Dial             DialFunc
	Credentials      *Credentials
	MaxConns         int
	HandshakeTimeout time.Duration
	DialTimeout      time.Duration
}

// Server holds the shared configuration for the listeners it starts.
type Server struct {
	cfg   Config
	creds *Credentials // server-owned copy; the caller's pointer is never used after NewServer
}

// LANCleartextWarning is shown to the owner whenever a listener is reachable
// from other devices. Credentials on such a listener are not encrypted.
const LANCleartextWarning = "LAN listener: SOCKS5/HTTP credentials are sent unencrypted. Use LAN sharing only on trusted networks."

// NewServer validates cfg and returns a Server. It fails if Dial is nil,
// if the credentials are incomplete, or if a limit is negative.
func NewServer(cfg Config) (*Server, error) {
	if cfg.Dial == nil {
		return nil, errors.New("proxy: Dial is required")
	}
	var creds *Credentials
	if cfg.Credentials != nil {
		if err := cfg.Credentials.Validate(); err != nil {
			return nil, fmt.Errorf("proxy: %w", err)
		}
		// Copy the values so later changes by the caller cannot affect authentication.
		c := Credentials{Username: cfg.Credentials.Username, Password: cfg.Credentials.Password}
		creds = &c
	}
	cfg.Credentials = nil
	if cfg.MaxConns < 0 || cfg.HandshakeTimeout < 0 || cfg.DialTimeout < 0 {
		return nil, errors.New("proxy: limits must not be negative")
	}
	if cfg.MaxConns == 0 {
		cfg.MaxConns = DefaultMaxConns
	}
	if cfg.HandshakeTimeout == 0 {
		cfg.HandshakeTimeout = DefaultHandshakeTimeout
	}
	if cfg.DialTimeout == 0 {
		cfg.DialTimeout = DefaultDialTimeout
	}
	return &Server{cfg: cfg, creds: creds}, nil
}

// Listen binds addr and serves proto in the background. It refuses any
// non-loopback address unless the server has credentials.
func (s *Server) Listen(addr string, proto Protocol) (*Listener, error) {
	if proto != ProtocolSOCKS5 && proto != ProtocolHTTPConnect {
		return nil, fmt.Errorf("proxy: unknown protocol %q", proto)
	}
	if err := ValidateBind(addr, s.creds); err != nil {
		return nil, err
	}
	host, _, _ := net.SplitHostPort(addr)
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return nil, fmt.Errorf("proxy: listen: %w", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	l := &Listener{
		lan:    !isLoopbackHost(host),
		ln:     ln,
		srv:    s,
		proto:  proto,
		ctx:    ctx,
		cancel: cancel,
		sem:    make(chan struct{}, s.cfg.MaxConns),
		conns:  make(map[net.Conn]struct{}),
	}
	l.wg.Add(1)
	go l.acceptLoop()
	return l, nil
}

// ValidateBind returns an error if addr is not a literal loopback IP and creds is nil.
//
// Only literal loopback IPs (127.0.0.0/8 and ::1) count as loopback without
// credentials. Hostnames are refused, including "localhost", because a name
// can resolve differently depending on the machine's hosts configuration.
// An empty host means all interfaces, so it also needs credentials.
func ValidateBind(addr string, creds *Credentials) error {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return fmt.Errorf("invalid listen address: %w", err)
	}
	if creds != nil {
		if err := creds.Validate(); err != nil {
			return fmt.Errorf("invalid credentials: %w", err)
		}
	}
	if isLoopbackHost(host) {
		return nil
	}
	if creds == nil {
		return errors.New("authentication is required when listening beyond a literal loopback IP")
	}
	return nil
}

// isLoopbackHost reports whether host is a literal loopback IP address.
func isLoopbackHost(host string) bool {
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// Listener is a running gateway listener.
type Listener struct {
	lan    bool // reachable beyond loopback
	ln     net.Listener
	srv    *Server
	proto  Protocol
	ctx    context.Context
	cancel context.CancelFunc
	sem    chan struct{}

	mu      sync.Mutex
	closing bool
	conns   map[net.Conn]struct{}

	wg        sync.WaitGroup
	closeOnce sync.Once
	closeErr  error
}

// Addr returns the bound address, for example "127.0.0.1:1080".
func (l *Listener) Addr() string { return l.ln.Addr().String() }

// Warnings returns messages the UI must show to the owner. A LAN listener
// always carries the cleartext-credential warning.
func (l *Listener) Warnings() []string {
	if l.lan {
		return []string{LANCleartextWarning}
	}
	return nil
}

// Close stops accepting, closes active connections and waits for handlers to
// exit. It is safe to call more than once.
func (l *Listener) Close() error {
	l.closeOnce.Do(func() {
		l.mu.Lock()
		l.closing = true
		for c := range l.conns {
			_ = c.Close()
		}
		l.mu.Unlock()
		l.cancel()
		l.closeErr = l.ln.Close()
		l.wg.Wait()
	})
	return l.closeErr
}

func (l *Listener) acceptLoop() {
	defer l.wg.Done()
	for {
		c, err := l.ln.Accept()
		if err != nil {
			return // listener closed
		}
		select {
		case l.sem <- struct{}{}:
		default:
			l.reject(c)
			continue
		}
		if !l.track(c) {
			_ = c.Close()
			<-l.sem
			continue
		}
		l.wg.Add(1)
		go l.serveConn(c)
	}
}

// reject refuses a connection when the concurrency cap is reached.
func (l *Listener) reject(c net.Conn) {
	defer c.Close()
	_ = c.SetWriteDeadline(time.Now().Add(time.Second))
	if l.proto == ProtocolHTTPConnect {
		_ = writeHTTPStatus(c, 503, "Service Unavailable")
	}
}

func (l *Listener) track(c net.Conn) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.closing {
		return false
	}
	l.conns[c] = struct{}{}
	return true
}

func (l *Listener) untrack(c net.Conn) {
	l.mu.Lock()
	delete(l.conns, c)
	l.mu.Unlock()
}

func (l *Listener) serveConn(c net.Conn) {
	defer l.wg.Done()
	defer func() { <-l.sem }()
	defer l.untrack(c)
	defer c.Close()
	// A panic must not take down the process. The connection is simply dropped.
	defer func() { _ = recover() }()

	switch l.proto {
	case ProtocolSOCKS5:
		l.srv.handleSOCKS5(l.ctx, c)
	case ProtocolHTTPConnect:
		l.srv.handleHTTPConnect(l.ctx, c)
	}
}

// dial opens the upstream connection under the dial timeout and the listener context.
func (s *Server) dial(parent context.Context, target string) (net.Conn, error) {
	ctx, cancel := context.WithTimeout(parent, s.cfg.DialTimeout)
	defer cancel()
	c, err := s.cfg.Dial(ctx, "tcp", target)
	if err != nil {
		return nil, err
	}
	if c == nil {
		return nil, errors.New("dialer returned no connection")
	}
	return c, nil
}

// RelayLinger bounds how long the opposite direction may keep running after one
// direction ended, when the peer cannot be half-closed. It is a variable for tests.
var RelayLinger = 30 * time.Second

// closeWriter is implemented by connections that support TCP half-close.
type closeWriter interface {
	CloseWrite() error
}

// relay copies data in both directions until both sides finish.
// clientR is the buffered reader for the client, so bytes received before the
// handshake finished are still forwarded.
//
// When one direction ends, the peer is half-closed if it supports that. If it
// does not, the connection is not closed, because the reverse direction may
// still be delivering data. A read deadline is set instead, so the reverse
// direction still ends within RelayLinger.
func relay(client net.Conn, clientR io.Reader, upstream net.Conn) {
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		_, _ = io.Copy(upstream, clientR)
		finishDirection(upstream)
	}()
	go func() {
		defer wg.Done()
		_, _ = io.Copy(client, upstream)
		finishDirection(client)
	}()
	wg.Wait()
}

// finishDirection signals end-of-stream to dst after a copy into dst has ended.
func finishDirection(dst net.Conn) {
	if cw, ok := dst.(closeWriter); ok {
		_ = cw.CloseWrite()
		return
	}
	// No half-close support: bound the reverse direction instead of closing it.
	// Reads from dst are what the reverse direction depends on.
	if err := dst.SetReadDeadline(time.Now().Add(RelayLinger)); err != nil {
		// Without a deadline or half-close, the reverse copy could block forever.
		_ = dst.Close()
	}
}

func parsePort(s string) (int, error) {
	p, err := strconv.Atoi(s)
	if err != nil || p < 1 || p > 65535 {
		return 0, errors.New("invalid port")
	}
	return p, nil
}
