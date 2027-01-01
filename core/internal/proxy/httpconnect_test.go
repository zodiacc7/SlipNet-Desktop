package proxy

import (
	"net"
	"testing"
	"time"
)

func TestHTTPHandshakeTimeoutAndAbruptClose(t *testing.T) {
	srv, err := NewServer(Config{Dial: dialTo(startEcho(t)), HandshakeTimeout: 200 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	l, err := srv.Listen("127.0.0.1:0", ProtocolHTTPConnect)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()

	// Stalled client: sends half a request and then nothing.
	stalled, err := net.Dial("tcp", l.Addr())
	if err != nil {
		t.Fatal(err)
	}
	defer stalled.Close()
	stalled.Write([]byte("CONNECT example.net:443 HTTP/1.1\r\nHost: exa"))
	start := time.Now()
	buf := make([]byte, 64)
	stalled.SetReadDeadline(time.Now().Add(3 * time.Second))
	if _, err := stalled.Read(buf); err == nil {
		t.Fatal("stalled handshake should be closed by the server")
	}
	if time.Since(start) > 2*time.Second {
		t.Fatal("handshake timeout too slow")
	}

	// Abrupt close: client disconnects mid-request; the server must stay healthy.
	abrupt, _ := net.Dial("tcp", l.Addr())
	abrupt.Write([]byte("CONNECT exa"))
	abrupt.Close()
	ok, err := net.Dial("tcp", l.Addr())
	if err != nil {
		t.Fatal(err)
	}
	defer ok.Close()
	ok.SetDeadline(time.Now().Add(3 * time.Second))
	ok.Write([]byte("CONNECT example.net:443 HTTP/1.1\r\nHost: example.net:443\r\n\r\n"))
	line := make([]byte, 64)
	n, _ := ok.Read(line)
	if string(line[9:12]) != "200" || n < 12 {
		t.Fatalf("server unhealthy after abrupt close: %q", line[:n])
	}
}
