package proxy

import (
	"bufio"
	"context"
	"encoding/base64"
	"errors"
	"io"
	"net"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// startEcho starts a TCP echo server and returns its address.
func startEcho(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func() { defer c.Close(); _, _ = io.Copy(c, c) }()
		}
	}()
	return ln.Addr().String()
}

// dialTo returns a DialFunc that ignores the requested target and connects to echo.
func dialTo(echo string) DialFunc {
	return func(ctx context.Context, network, address string) (net.Conn, error) {
		var d net.Dialer
		return d.DialContext(ctx, network, echo)
	}
}

func newListener(t *testing.T, cfg Config, proto Protocol) *Listener {
	t.Helper()
	srv, err := NewServer(cfg)
	if err != nil {
		t.Fatal(err)
	}
	l, err := srv.Listen("127.0.0.1:0", proto)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	return l
}

func dialLocal(t *testing.T, addr string) net.Conn {
	t.Helper()
	c, err := net.DialTimeout("tcp", addr, 2*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	c.SetDeadline(time.Now().Add(5 * time.Second))
	t.Cleanup(func() { c.Close() })
	return c
}

// ---- construction and bind rules ----

func TestNewServerRequiresDial(t *testing.T) {
	if _, err := NewServer(Config{}); err == nil {
		t.Fatal("NewServer without Dial must fail")
	}
}

func TestNewServerRejectsBadCredentials(t *testing.T) {
	cases := []*Credentials{
		{},
		{Username: "u"},
		{Password: "p"},
		{Username: strings.Repeat("u", 256), Password: "p"},
	}
	for _, c := range cases {
		if _, err := NewServer(Config{Dial: dialTo(""), Credentials: c}); err == nil {
			t.Errorf("credentials %+v should be rejected", c)
		}
	}
}

func TestNewServerRejectsNegativeLimits(t *testing.T) {
	if _, err := NewServer(Config{Dial: dialTo(""), MaxConns: -1}); err == nil {
		t.Fatal("negative MaxConns must fail")
	}
}

func TestValidateBind(t *testing.T) {
	creds := &Credentials{Username: "u", Password: "p"}
	cases := []struct {
		addr  string
		creds *Credentials
		ok    bool
	}{
		{"127.0.0.1:1080", nil, true},
		{"[::1]:1080", nil, true},
		{"localhost:1080", nil, false}, // hostnames are refused without credentials
		{"localhost:1080", &Credentials{Username: "u", Password: "p"}, true},
		{"0.0.0.0:1080", nil, false},
		{":1080", nil, false},
		{"[::]:1080", nil, false},
		{"192.168.1.10:1080", nil, false},
		{"mybox.local:1080", nil, false},
		{"0.0.0.0:1080", creds, true},
		{"[::]:1080", creds, true},
		{"nonsense", nil, false},
	}
	for _, tc := range cases {
		err := ValidateBind(tc.addr, tc.creds)
		if (err == nil) != tc.ok {
			t.Errorf("ValidateBind(%q, creds=%v) error=%v, want ok=%v", tc.addr, tc.creds != nil, err, tc.ok)
		}
	}
}

func TestListenRefusesLANWithoutCredentials(t *testing.T) {
	srv, err := NewServer(Config{Dial: dialTo("")})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := srv.Listen("0.0.0.0:0", ProtocolSOCKS5); err == nil {
		t.Fatal("Listen on 0.0.0.0 without credentials must fail")
	}
	if _, err := srv.Listen(":0", ProtocolHTTPConnect); err == nil {
		t.Fatal("Listen on all interfaces without credentials must fail")
	}
}

func TestListenLANWithCredentials(t *testing.T) {
	srv, err := NewServer(Config{Dial: dialTo(""), Credentials: &Credentials{Username: "u", Password: "p"}})
	if err != nil {
		t.Fatal(err)
	}
	l, err := srv.Listen("0.0.0.0:0", ProtocolSOCKS5)
	if err != nil {
		t.Fatalf("LAN listen with credentials should work: %v", err)
	}
	l.Close()
}

func TestListenRejectsUnknownProtocol(t *testing.T) {
	srv, _ := NewServer(Config{Dial: dialTo("")})
	if _, err := srv.Listen("127.0.0.1:0", Protocol("vless")); err == nil {
		t.Fatal("unknown protocol must fail")
	}
}

// ---- SOCKS5 ----

func TestSOCKS5NoAuthEcho(t *testing.T) {
	l := newListener(t, Config{Dial: dialTo(startEcho(t))}, ProtocolSOCKS5)
	c := dialLocal(t, l.Addr())

	c.Write([]byte{5, 1, 0})
	resp := make([]byte, 2)
	io.ReadFull(c, resp)
	if resp[1] != 0 {
		t.Fatalf("expected no-auth method, got %d", resp[1])
	}
	req := append([]byte{5, 1, 0, 3, 11}, []byte("example.net")...)
	req = append(req, 0, 80)
	c.Write(req)
	rep := make([]byte, 10)
	io.ReadFull(c, rep)
	if rep[1] != repSuccess {
		t.Fatalf("expected success reply, got %d", rep[1])
	}
	c.Write([]byte("hello"))
	buf := make([]byte, 5)
	io.ReadFull(c, buf)
	if string(buf) != "hello" {
		t.Fatalf("echo mismatch: %q", buf)
	}
}

func socksHandshakeAuth(t *testing.T, c net.Conn, user, pass string) byte {
	t.Helper()
	c.Write([]byte{5, 1, 2})
	resp := make([]byte, 2)
	io.ReadFull(c, resp)
	if resp[1] != methodUserPass {
		t.Fatalf("expected user/pass method, got %d", resp[1])
	}
	msg := []byte{1, byte(len(user))}
	msg = append(msg, user...)
	msg = append(msg, byte(len(pass)))
	msg = append(msg, pass...)
	c.Write(msg)
	st := make([]byte, 2)
	io.ReadFull(c, st)
	return st[1]
}

func TestSOCKS5AuthSuccessAndFailure(t *testing.T) {
	creds := &Credentials{Username: "u", Password: "secret"}
	l := newListener(t, Config{Dial: dialTo(startEcho(t)), Credentials: creds}, ProtocolSOCKS5)

	ok := dialLocal(t, l.Addr())
	if st := socksHandshakeAuth(t, ok, "u", "secret"); st != 0 {
		t.Fatalf("valid credentials rejected: %d", st)
	}

	bad := dialLocal(t, l.Addr())
	if st := socksHandshakeAuth(t, bad, "u", "wrong"); st == 0 {
		t.Fatal("wrong password must be rejected")
	}
}

func TestSOCKS5RejectsEmptyCredentialFields(t *testing.T) {
	creds := &Credentials{Username: "u", Password: "secret"}
	l := newListener(t, Config{Dial: dialTo(startEcho(t)), Credentials: creds}, ProtocolSOCKS5)
	c := dialLocal(t, l.Addr())
	if st := socksHandshakeAuth(t, c, "", "secret"); st == 0 {
		t.Fatal("empty username must be rejected")
	}
}

func TestSOCKS5NoMethodOffered(t *testing.T) {
	l := newListener(t, Config{Dial: dialTo(startEcho(t))}, ProtocolSOCKS5)
	c := dialLocal(t, l.Addr())
	c.Write([]byte{5, 0}) // zero methods
	resp := make([]byte, 2)
	io.ReadFull(c, resp)
	if resp[1] != methodNoAccept {
		t.Fatalf("expected 0xFF, got %d", resp[1])
	}
}

func TestSOCKS5ProtocolStrictness(t *testing.T) {
	echo := startEcho(t)
	l := newListener(t, Config{Dial: dialTo(echo)}, ProtocolSOCKS5)

	type tc struct {
		name    string
		request []byte
		want    byte
	}
	cases := []tc{
		{"nonzero RSV", append([]byte{5, 1, 7, 1, 127, 0, 0, 1}, 0, 80), repGeneralFail},
		{"BIND unsupported", append([]byte{5, 2, 0, 1, 127, 0, 0, 1}, 0, 80), repCmdNotSupp},
		{"UDP ASSOCIATE unsupported", append([]byte{5, 3, 0, 1, 127, 0, 0, 1}, 0, 80), repCmdNotSupp},
		{"unknown address type", []byte{5, 1, 0, 9, 0, 80}, repAddrNotSupp},
		{"port zero", append([]byte{5, 1, 0, 1, 127, 0, 0, 1}, 0, 0), repNotAllowed},
		{"domain with space", append([]byte{5, 1, 0, 3, 3, 'a', ' ', 'b'}, 0, 80), repGeneralFail},
		{"empty domain", []byte{5, 1, 0, 3, 0, 0, 80}, repGeneralFail},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c := dialLocal(t, l.Addr())
			c.Write([]byte{5, 1, 0})
			io.ReadFull(c, make([]byte, 2))
			c.Write(tc.request)
			rep := make([]byte, 10)
			if _, err := io.ReadFull(c, rep); err != nil {
				t.Fatalf("no reply: %v", err)
			}
			if rep[1] != tc.want {
				t.Fatalf("reply code %d, want %d", rep[1], tc.want)
			}
		})
	}
}

func TestSOCKS5IPv6Address(t *testing.T) {
	l := newListener(t, Config{Dial: dialTo(startEcho(t))}, ProtocolSOCKS5)
	c := dialLocal(t, l.Addr())
	c.Write([]byte{5, 1, 0})
	io.ReadFull(c, make([]byte, 2))
	req := []byte{5, 1, 0, 4}
	req = append(req, net.ParseIP("2001:db8::1").To16()...)
	req = append(req, 1, 187)
	c.Write(req)
	rep := make([]byte, 10)
	io.ReadFull(c, rep)
	if rep[1] != repSuccess {
		t.Fatalf("IPv6 CONNECT failed: %d", rep[1])
	}
}

func TestSOCKS5TruncatedRequestClosesWithoutHang(t *testing.T) {
	l := newListener(t, Config{Dial: dialTo(startEcho(t)), HandshakeTimeout: time.Second}, ProtocolSOCKS5)
	c := dialLocal(t, l.Addr())
	c.Write([]byte{5, 1, 0})
	io.ReadFull(c, make([]byte, 2))
	c.Write([]byte{5, 1, 0, 1, 127}) // IPv4 address cut short
	c.(*net.TCPConn).CloseWrite()
	buf := make([]byte, 16)
	if _, err := c.Read(buf); err == nil {
		t.Fatal("expected connection to be closed")
	}
}

func TestSOCKS5DialFailureReplies(t *testing.T) {
	failing := func(ctx context.Context, network, address string) (net.Conn, error) {
		return nil, errors.New("unreachable")
	}
	l := newListener(t, Config{Dial: failing}, ProtocolSOCKS5)
	c := dialLocal(t, l.Addr())
	c.Write([]byte{5, 1, 0})
	io.ReadFull(c, make([]byte, 2))
	c.Write(append([]byte{5, 1, 0, 1, 127, 0, 0, 1}, 0, 80))
	rep := make([]byte, 10)
	io.ReadFull(c, rep)
	if rep[1] != repHostUnreach {
		t.Fatalf("expected host-unreachable reply, got %d", rep[1])
	}
}

// ---- handshake timeout, connection cap, panics, shutdown ----

func TestHandshakeTimeoutClosesIdleConnection(t *testing.T) {
	l := newListener(t, Config{Dial: dialTo(startEcho(t)), HandshakeTimeout: 200 * time.Millisecond}, ProtocolSOCKS5)
	c := dialLocal(t, l.Addr())
	start := time.Now()
	buf := make([]byte, 1)
	if _, err := c.Read(buf); err == nil {
		t.Fatal("idle connection should be closed by the server")
	}
	if elapsed := time.Since(start); elapsed > 3*time.Second {
		t.Fatalf("handshake timeout too slow: %v", elapsed)
	}
}

func TestMaxConnsRejectsThenRecovers(t *testing.T) {
	l := newListener(t, Config{Dial: dialTo(startEcho(t)), MaxConns: 1}, ProtocolSOCKS5)

	// Occupy the only slot with a connection that never completes the handshake.
	hold := dialLocal(t, l.Addr())
	time.Sleep(50 * time.Millisecond)

	extra := dialLocal(t, l.Addr())
	buf := make([]byte, 1)
	if _, err := extra.Read(buf); err == nil {
		t.Fatal("connection over the cap should be closed")
	}

	hold.Close()
	deadline := time.Now().Add(3 * time.Second)
	for {
		c := dialLocal(t, l.Addr())
		c.Write([]byte{5, 1, 0})
		resp := make([]byte, 2)
		if _, err := io.ReadFull(c, resp); err == nil && resp[1] == 0 {
			return // slot released, new client served
		}
		if time.Now().After(deadline) {
			t.Fatal("slot was not released after the client disconnected")
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestHTTPOverCapReturns503(t *testing.T) {
	l := newListener(t, Config{Dial: dialTo(startEcho(t)), MaxConns: 1}, ProtocolHTTPConnect)
	hold := dialLocal(t, l.Addr())
	time.Sleep(50 * time.Millisecond)
	extra := dialLocal(t, l.Addr())
	line, _ := bufio.NewReader(extra).ReadString('\n')
	if !strings.Contains(line, "503") {
		t.Fatalf("expected 503, got %q", line)
	}
	hold.Close()
}

func TestPanicInDialDoesNotKillServer(t *testing.T) {
	var calls atomic.Int32
	echo := startEcho(t)
	dial := func(ctx context.Context, network, address string) (net.Conn, error) {
		if calls.Add(1) == 1 {
			panic("boom")
		}
		var d net.Dialer
		return d.DialContext(ctx, network, echo)
	}
	l := newListener(t, Config{Dial: dial}, ProtocolSOCKS5)

	first := dialLocal(t, l.Addr())
	first.Write([]byte{5, 1, 0})
	io.ReadFull(first, make([]byte, 2))
	first.Write(append([]byte{5, 1, 0, 1, 127, 0, 0, 1}, 0, 80))
	if _, err := io.ReadFull(first, make([]byte, 10)); err == nil {
		t.Fatal("panicking connection should have been dropped")
	}

	second := dialLocal(t, l.Addr())
	second.Write([]byte{5, 1, 0})
	io.ReadFull(second, make([]byte, 2))
	second.Write(append([]byte{5, 1, 0, 1, 127, 0, 0, 1}, 0, 80))
	rep := make([]byte, 10)
	io.ReadFull(second, rep)
	if rep[1] != repSuccess {
		t.Fatalf("server did not recover after a panic: reply %d", rep[1])
	}
}

func TestCloseTerminatesActiveConnectionsAndIsIdempotent(t *testing.T) {
	l := newListener(t, Config{Dial: dialTo(startEcho(t))}, ProtocolSOCKS5)
	c := dialLocal(t, l.Addr())
	c.Write([]byte{5, 1, 0})
	io.ReadFull(c, make([]byte, 2))
	c.Write(append([]byte{5, 1, 0, 1, 127, 0, 0, 1}, 0, 80))
	io.ReadFull(c, make([]byte, 10))

	done := make(chan struct{})
	go func() { l.Close(); l.Close(); close(done) }()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("Close did not return")
	}
	buf := make([]byte, 1)
	if _, err := c.Read(buf); err == nil {
		t.Fatal("active relay should be closed by Close")
	}
}

// ---- HTTP CONNECT ----

func TestHTTPConnectRequiresAuth(t *testing.T) {
	l := newListener(t, Config{Dial: dialTo(startEcho(t)), Credentials: &Credentials{Username: "u", Password: "p"}}, ProtocolHTTPConnect)
	c := dialLocal(t, l.Addr())
	c.Write([]byte("CONNECT example.net:443 HTTP/1.1\r\nHost: example.net:443\r\n\r\n"))
	line, _ := bufio.NewReader(c).ReadString('\n')
	if !strings.Contains(line, "407") {
		t.Fatalf("expected 407, got %q", line)
	}
}

func TestHTTPConnectWrongPassword(t *testing.T) {
	l := newListener(t, Config{Dial: dialTo(startEcho(t)), Credentials: &Credentials{Username: "u", Password: "p"}}, ProtocolHTTPConnect)
	c := dialLocal(t, l.Addr())
	auth := base64.StdEncoding.EncodeToString([]byte("u:wrong"))
	c.Write([]byte("CONNECT example.net:443 HTTP/1.1\r\nHost: example.net:443\r\nProxy-Authorization: Basic " + auth + "\r\n\r\n"))
	line, _ := bufio.NewReader(c).ReadString('\n')
	if !strings.Contains(line, "407") {
		t.Fatalf("expected 407, got %q", line)
	}
}

func TestHTTPConnectWithAuthEcho(t *testing.T) {
	l := newListener(t, Config{Dial: dialTo(startEcho(t)), Credentials: &Credentials{Username: "u", Password: "p"}}, ProtocolHTTPConnect)
	c := dialLocal(t, l.Addr())
	auth := base64.StdEncoding.EncodeToString([]byte("u:p"))
	c.Write([]byte("CONNECT example.net:443 HTTP/1.1\r\nHost: example.net:443\r\nProxy-Authorization: Basic " + auth + "\r\n\r\n"))
	br := bufio.NewReader(c)
	line, _ := br.ReadString('\n')
	if !strings.Contains(line, "200") {
		t.Fatalf("expected 200, got %q", line)
	}
	br.ReadString('\n') // blank line
	c.Write([]byte("ping"))
	buf := make([]byte, 4)
	io.ReadFull(br, buf)
	if string(buf) != "ping" {
		t.Fatalf("echo mismatch: %q", buf)
	}
}

func TestHTTPConnectMalformedAndInvalidTargets(t *testing.T) {
	l := newListener(t, Config{Dial: dialTo(startEcho(t))}, ProtocolHTTPConnect)
	cases := map[string]string{
		"garbage request":   "this is not http\r\n\r\n",
		"GET not allowed":   "GET http://example.net/ HTTP/1.1\r\nHost: example.net\r\n\r\n",
		"no port":           "CONNECT example.net HTTP/1.1\r\nHost: example.net\r\n\r\n",
		"port zero":         "CONNECT example.net:0 HTTP/1.1\r\nHost: example.net\r\n\r\n",
		"port out of range": "CONNECT example.net:70000 HTTP/1.1\r\nHost: example.net\r\n\r\n",
		"empty host":        "CONNECT :443 HTTP/1.1\r\nHost: :443\r\n\r\n",
		"body on CONNECT":   "CONNECT example.net:443 HTTP/1.1\r\nHost: example.net:443\r\nContent-Length: 5\r\n\r\nhello",
	}
	for name, raw := range cases {
		t.Run(name, func(t *testing.T) {
			c := dialLocal(t, l.Addr())
			c.Write([]byte(raw))
			line, _ := bufio.NewReader(c).ReadString('\n')
			if strings.Contains(line, "200") {
				t.Fatalf("invalid request was accepted: %q", line)
			}
		})
	}
}

func TestHTTPConnectDialFailureReturns502(t *testing.T) {
	failing := func(ctx context.Context, network, address string) (net.Conn, error) {
		return nil, errors.New("unreachable")
	}
	l := newListener(t, Config{Dial: failing}, ProtocolHTTPConnect)
	c := dialLocal(t, l.Addr())
	c.Write([]byte("CONNECT example.net:443 HTTP/1.1\r\nHost: example.net:443\r\n\r\n"))
	line, _ := bufio.NewReader(c).ReadString('\n')
	if !strings.Contains(line, "502") {
		t.Fatalf("expected 502, got %q", line)
	}
}

func TestCredentialsCheck(t *testing.T) {
	c := &Credentials{Username: "user", Password: "pass"}
	if !c.Check("user", "pass") {
		t.Error("matching credentials rejected")
	}
	if c.Check("user", "passx") || c.Check("usex", "pass") || c.Check("", "") {
		t.Error("mismatching credentials accepted")
	}
}
