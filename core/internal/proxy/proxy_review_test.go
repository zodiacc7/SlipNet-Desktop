package proxy

import (
	"context"
	"errors"
	"io"
	"net"
	"testing"
	"time"
)

// plainConn hides any CloseWrite method, simulating a wrapped connection
// (for example TLS or an adapter) without TCP half-close support.
type plainConn struct{ net.Conn }

func TestLocalhostHostnameRefusedWithoutCredentials(t *testing.T) {
	if err := ValidateBind("localhost:1080", nil); err == nil {
		t.Fatal("hostname bind without credentials must be refused")
	}
	if err := ValidateBind("127.0.0.1:1080", nil); err != nil {
		t.Fatalf("literal loopback must be allowed: %v", err)
	}
	srv, err := NewServer(Config{Dial: dialTo("")})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := srv.Listen("localhost:0", ProtocolSOCKS5); err == nil {
		t.Fatal("Listen on localhost without credentials must fail")
	}
}

func TestLANListenerWarnsAboutCleartextCredentials(t *testing.T) {
	srv, err := NewServer(Config{Dial: dialTo(""), Credentials: &Credentials{Username: "u", Password: "p"}})
	if err != nil {
		t.Fatal(err)
	}
	lan, err := srv.Listen("0.0.0.0:0", ProtocolSOCKS5)
	if err != nil {
		t.Fatal(err)
	}
	defer lan.Close()
	if w := lan.Warnings(); len(w) != 1 || w[0] != LANCleartextWarning {
		t.Fatalf("LAN listener must carry the cleartext warning, got %v", w)
	}

	local, err := NewServer(Config{Dial: dialTo("")})
	if err != nil {
		t.Fatal(err)
	}
	lo, err := local.Listen("127.0.0.1:0", ProtocolSOCKS5)
	if err != nil {
		t.Fatal(err)
	}
	defer lo.Close()
	if w := lo.Warnings(); len(w) != 0 {
		t.Fatalf("loopback listener should have no warnings, got %v", w)
	}
}

func TestCredentialsCopiedAtConstruction(t *testing.T) {
	creds := &Credentials{Username: "u", Password: "original"}
	srv, err := NewServer(Config{Dial: dialTo(startEcho(t)), Credentials: creds})
	if err != nil {
		t.Fatal(err)
	}
	// The caller changes its own struct after construction.
	creds.Password = "changed"
	creds.Username = "mallory"

	l, err := srv.Listen("127.0.0.1:0", ProtocolSOCKS5)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })

	if st := socksHandshakeAuth(t, dialLocal(t, l.Addr()), "u", "original"); st != 0 {
		t.Fatal("original credentials must still work")
	}
	if st := socksHandshakeAuth(t, dialLocal(t, l.Addr()), "u", "changed"); st == 0 {
		t.Fatal("mutated caller credentials must not authenticate")
	}
}

// TestResponseSurvivesClientHalfCloseOnNonHalfCloseConn checks that when the
// client finishes sending, a wrapped upstream connection without CloseWrite
// still delivers the response. The old code closed the whole connection here.
func TestResponseSurvivesClientHalfCloseOnNonHalfCloseConn(t *testing.T) {
	// Upstream: read "ping", pause, then answer "pong".
	upLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { upLn.Close() })
	go func() {
		c, err := upLn.Accept()
		if err != nil {
			return
		}
		defer c.Close()
		buf := make([]byte, 4)
		if _, err := io.ReadFull(c, buf); err != nil {
			return
		}
		time.Sleep(150 * time.Millisecond)
		_, _ = c.Write([]byte("pong"))
	}()

	dial := func(ctx context.Context, network, address string) (net.Conn, error) {
		var d net.Dialer
		c, err := d.DialContext(ctx, network, upLn.Addr().String())
		if err != nil {
			return nil, err
		}
		return plainConn{c}, nil
	}
	l := newListener(t, Config{Dial: dial}, ProtocolSOCKS5)

	c := dialLocal(t, l.Addr())
	c.Write([]byte{5, 1, 0})
	io.ReadFull(c, make([]byte, 2))
	c.Write(append([]byte{5, 1, 0, 1, 127, 0, 0, 1}, 0, 80))
	if _, err := io.ReadFull(c, make([]byte, 10)); err != nil {
		t.Fatalf("no reply: %v", err)
	}
	c.Write([]byte("ping"))
	c.(*net.TCPConn).CloseWrite() // client is done sending

	got := make([]byte, 4)
	if _, err := io.ReadFull(c, got); err != nil {
		t.Fatalf("response lost after client half-close: %v", err)
	}
	if string(got) != "pong" {
		t.Fatalf("got %q, want pong", got)
	}
}


// deadlineErrorConn simulates a connection wrapper that cannot set read deadlines.
type deadlineErrorConn struct{ net.Conn }

func (c deadlineErrorConn) SetReadDeadline(time.Time) error {
	return errors.New("read deadlines unsupported")
}

func TestFinishDirectionClosesWhenReadDeadlineUnsupported(t *testing.T) {
	left, right := net.Pipe()
	defer right.Close()
	wrapped := deadlineErrorConn{Conn: left}
	finishDirection(wrapped)

	_ = right.SetReadDeadline(time.Now().Add(time.Second))
	if _, err := right.Write([]byte("x")); err == nil {
		t.Fatal("connection should be closed when read deadline cannot be set")
	}
}
