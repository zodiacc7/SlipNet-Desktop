package proxy

import (
	"bufio"
	"context"
	"encoding/base64"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"time"
)

// handleHTTPConnect runs one HTTP CONNECT session. Only CONNECT is accepted.
// Requests with a body are refused, because a CONNECT tunnel has none.
func (s *Server) handleHTTPConnect(ctx context.Context, c net.Conn) {
	_ = c.SetDeadline(time.Now().Add(s.cfg.HandshakeTimeout))
	br := bufio.NewReader(c)

	req, err := http.ReadRequest(br)
	if err != nil {
		_ = writeHTTPStatus(c, 400, "Bad Request")
		return
	}
	if req.Method != http.MethodConnect {
		_ = writeHTTPStatus(c, 405, "Method Not Allowed")
		return
	}
	if req.ContentLength > 0 || len(req.TransferEncoding) > 0 {
		_ = writeHTTPStatus(c, 400, "Bad Request")
		return
	}
	if s.creds != nil && !checkBasicAuth(req.Header.Get("Proxy-Authorization"), s.creds) {
		_ = writeHTTPStatus(c, 407, "Proxy Authentication Required")
		return
	}
	target, ok := validConnectTarget(req.Host)
	if !ok {
		_ = writeHTTPStatus(c, 400, "Bad Request")
		return
	}

	up, err := s.dial(ctx, target)
	if err != nil {
		_ = writeHTTPStatus(c, 502, "Bad Gateway")
		return
	}
	defer up.Close()
	if _, err := io.WriteString(c, "HTTP/1.1 200 Connection Established\r\n\r\n"); err != nil {
		return
	}
	_ = c.SetDeadline(time.Time{})
	relay(c, br, up)
}

// validConnectTarget checks host:port, with a non-empty host and a port in 1-65535.
func validConnectTarget(hostport string) (string, bool) {
	host, port, err := net.SplitHostPort(hostport)
	if err != nil || host == "" {
		return "", false
	}
	if _, err := parsePort(port); err != nil {
		return "", false
	}
	if strings.ContainsAny(host, " \t\r\n/@") {
		return "", false
	}
	return net.JoinHostPort(host, port), true
}

// checkBasicAuth validates a "Basic base64(user:pass)" Proxy-Authorization header.
func checkBasicAuth(header string, creds *Credentials) bool {
	const prefix = "Basic "
	if len(header) <= len(prefix) || !strings.EqualFold(header[:len(prefix)], prefix) {
		return false
	}
	raw, err := base64.StdEncoding.DecodeString(header[len(prefix):])
	if err != nil {
		return false
	}
	user, pass, ok := strings.Cut(string(raw), ":")
	return ok && user != "" && pass != "" && creds.Check(user, pass)
}

// writeHTTPStatus writes a bodiless status reply. Credentials are never echoed.
func writeHTTPStatus(c net.Conn, code int, text string) error {
	extra := ""
	if code == 407 {
		extra = "Proxy-Authenticate: Basic realm=\"slipnet\"\r\n"
	}
	_, err := fmt.Fprintf(c, "HTTP/1.1 %d %s\r\n%sContent-Length: 0\r\nConnection: close\r\n\r\n", code, text, extra)
	return err
}
