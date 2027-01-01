package proxy

import (
	"bufio"
	"context"
	"errors"
	"io"
	"net"
	"strconv"
	"time"
)

// SOCKS5 constants (RFC 1928 and RFC 1929).
const (
	socksVersion   = 0x05
	authVersion    = 0x01
	methodNoAuth   = 0x00
	methodUserPass = 0x02
	methodNoAccept = 0xFF
	cmdConnect     = 0x01
	cmdBind        = 0x02
	cmdUDPAssoc    = 0x03
	atypIPv4       = 0x01
	atypDomain     = 0x03
	atypIPv6       = 0x04
	repSuccess     = 0x00
	repGeneralFail = 0x01
	repNotAllowed  = 0x02
	repHostUnreach = 0x04
	repCmdNotSupp  = 0x07
	repAddrNotSupp = 0x08
)

var (
	errUnsupportedAddr = errors.New("unsupported address type")
	errBadAddr         = errors.New("malformed address")
)

// handleSOCKS5 runs one SOCKS5 session: method negotiation, optional
// username/password auth, then a CONNECT request.
// Only CONNECT is supported. BIND and UDP ASSOCIATE are refused with reply 0x07.
func (s *Server) handleSOCKS5(ctx context.Context, c net.Conn) {
	_ = c.SetDeadline(time.Now().Add(s.cfg.HandshakeTimeout))
	br := bufio.NewReader(c)

	// Greeting: VER NMETHODS METHODS...
	hdr := make([]byte, 2)
	if _, err := io.ReadFull(br, hdr); err != nil || hdr[0] != socksVersion {
		return
	}
	if hdr[1] == 0 {
		_, _ = c.Write([]byte{socksVersion, methodNoAccept})
		return
	}
	methods := make([]byte, hdr[1])
	if _, err := io.ReadFull(br, methods); err != nil {
		return
	}
	want := byte(methodNoAuth)
	if s.creds != nil {
		want = methodUserPass
	}
	if !containsByte(methods, want) {
		_, _ = c.Write([]byte{socksVersion, methodNoAccept})
		return
	}
	if _, err := c.Write([]byte{socksVersion, want}); err != nil {
		return
	}
	if want == methodUserPass && !s.socksAuth(br, c) {
		return
	}

	// Request: VER CMD RSV ATYP DST.ADDR DST.PORT
	req := make([]byte, 4)
	if _, err := io.ReadFull(br, req); err != nil || req[0] != socksVersion {
		return
	}
	if req[2] != 0x00 { // RSV must be zero
		_ = writeSOCKSReply(c, repGeneralFail)
		return
	}
	if req[1] != cmdConnect {
		// BIND and UDP ASSOCIATE are not supported; other codes are invalid.
		_ = writeSOCKSReply(c, repCmdNotSupp)
		return
	}
	host, err := readSOCKSAddr(br, req[3])
	switch {
	case err == nil:
	case errors.Is(err, errUnsupportedAddr):
		_ = writeSOCKSReply(c, repAddrNotSupp)
		return
	case errors.Is(err, errBadAddr):
		_ = writeSOCKSReply(c, repGeneralFail)
		return
	default:
		return // truncated or broken request
	}
	portBuf := make([]byte, 2)
	if _, err := io.ReadFull(br, portBuf); err != nil {
		return
	}
	port := int(portBuf[0])<<8 | int(portBuf[1])
	if port == 0 {
		_ = writeSOCKSReply(c, repNotAllowed)
		return
	}

	up, err := s.dial(ctx, net.JoinHostPort(host, strconv.Itoa(port)))
	if err != nil {
		_ = writeSOCKSReply(c, repHostUnreach)
		return
	}
	defer up.Close()
	if err := writeSOCKSReply(c, repSuccess); err != nil {
		return
	}
	_ = c.SetDeadline(time.Time{})
	relay(c, br, up)
}

// socksAuth performs RFC 1929 username/password authentication.
// Empty usernames or passwords are rejected.
func (s *Server) socksAuth(br *bufio.Reader, c net.Conn) bool {
	ver, err := br.ReadByte()
	if err != nil || ver != authVersion {
		return false
	}
	ulen, err := br.ReadByte()
	if err != nil {
		return false
	}
	user := make([]byte, ulen)
	if _, err := io.ReadFull(br, user); err != nil {
		return false
	}
	plen, err := br.ReadByte()
	if err != nil {
		return false
	}
	pass := make([]byte, plen)
	if _, err := io.ReadFull(br, pass); err != nil {
		return false
	}
	ok := ulen > 0 && plen > 0 && s.creds.Check(string(user), string(pass))
	status := byte(0x00)
	if !ok {
		status = 0x01
	}
	_, _ = c.Write([]byte{authVersion, status})
	return ok
}

// readSOCKSAddr reads DST.ADDR for the given address type.
func readSOCKSAddr(br *bufio.Reader, atyp byte) (string, error) {
	switch atyp {
	case atypIPv4:
		b := make([]byte, 4)
		if _, err := io.ReadFull(br, b); err != nil {
			return "", err
		}
		return net.IP(b).String(), nil
	case atypIPv6:
		b := make([]byte, 16)
		if _, err := io.ReadFull(br, b); err != nil {
			return "", err
		}
		return net.IP(b).String(), nil
	case atypDomain:
		n, err := br.ReadByte()
		if err != nil {
			return "", err
		}
		if n == 0 {
			return "", errBadAddr
		}
		b := make([]byte, n)
		if _, err := io.ReadFull(br, b); err != nil {
			return "", err
		}
		if !printableHost(b) {
			return "", errBadAddr
		}
		return string(b), nil
	default:
		return "", errUnsupportedAddr
	}
}

// printableHost accepts only visible ASCII without spaces, as hostnames require.
func printableHost(b []byte) bool {
	for _, c := range b {
		if c <= 0x20 || c >= 0x7F {
			return false
		}
	}
	return true
}

// writeSOCKSReply sends a reply with the zero bound address 0.0.0.0:0.
func writeSOCKSReply(c net.Conn, rep byte) error {
	_, err := c.Write([]byte{socksVersion, rep, 0x00, atypIPv4, 0, 0, 0, 0, 0, 0})
	return err
}

func containsByte(b []byte, v byte) bool {
	for _, x := range b {
		if x == v {
			return true
		}
	}
	return false
}
