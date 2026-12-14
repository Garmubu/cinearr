package proxy

import (
	"bufio"
	"context"
	"encoding/base64"
	"errors"
	"io"
	"net"
	"net/http"
	"strconv"
	"time"

	"cinearr/internal/i18n"
)

// Dial opens a TCP connection to addr ("host:port") through the proxy of s:
// SOCKS5 (the host name is resolved by the proxy), or HTTP with CONNECT.
// Without proxy, and for local addresses, the connection is direct. It is
// what the integrated torrent client uses to reach its peers.
func Dial(ctx context.Context, s Settings, addr string) (net.Conn, error) {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return nil, err
	}
	var d net.Dialer
	if s.URL() == nil || Local(host) {
		return d.DialContext(ctx, "tcp", addr)
	}
	c, err := d.DialContext(ctx, "tcp", net.JoinHostPort(s.Host, strconv.Itoa(s.Port)))
	if err != nil {
		return nil, i18n.Errorf("proxy unreachable: %w", err)
	}
	deadline := time.Now().Add(15 * time.Second)
	if dl, ok := ctx.Deadline(); ok && dl.Before(deadline) {
		deadline = dl
	}
	_ = c.SetDeadline(deadline)
	if s.Type == "http" {
		c, err = connectHTTP(c, s, addr)
	} else {
		p, _ := strconv.Atoi(port)
		err = connectSOCKS5(c, s, host, p)
	}
	if err != nil {
		c.Close()
		return nil, err
	}
	_ = c.SetDeadline(time.Time{})
	return c, nil
}

// connectSOCKS5 asks a SOCKS5 proxy for a connection (RFC 1928), with the
// user name and password of RFC 1929 when there are some.
func connectSOCKS5(c net.Conn, s Settings, host string, port int) error {
	methods := []byte{0}
	if s.Username != "" {
		methods = []byte{2}
	}
	if _, err := c.Write(append([]byte{5, byte(len(methods))}, methods...)); err != nil {
		return err
	}
	var r [2]byte
	if _, err := io.ReadFull(c, r[:]); err != nil {
		return err
	}
	if r[0] != 5 || r[1] == 0xff {
		return i18n.New("the proxy refuses the authentication (SOCKS5)")
	}
	if r[1] == 2 {
		if len(s.Username) > 255 || len(s.Password) > 255 {
			return i18n.New("proxy user name or password too long")
		}
		msg := append([]byte{1, byte(len(s.Username))}, s.Username...)
		msg = append(append(msg, byte(len(s.Password))), s.Password...)
		if _, err := c.Write(msg); err != nil {
			return err
		}
		if _, err := io.ReadFull(c, r[:]); err != nil {
			return err
		}
		if r[1] != 0 {
			return i18n.New("the proxy refuses the user name or the password")
		}
	} else if r[1] != 0 {
		return i18n.New("the proxy refuses the authentication (SOCKS5)")
	}
	req := []byte{5, 1, 0}
	if ip := net.ParseIP(host); ip != nil && ip.To4() != nil {
		req = append(append(req, 1), ip.To4()...)
	} else if ip != nil {
		req = append(append(req, 4), ip.To16()...)
	} else {
		if len(host) > 255 {
			return errors.New("host name too long")
		}
		req = append(append(req, 3, byte(len(host))), host...)
	}
	req = append(req, byte(port>>8), byte(port))
	if _, err := c.Write(req); err != nil {
		return err
	}
	var head [4]byte
	if _, err := io.ReadFull(c, head[:]); err != nil {
		return err
	}
	if head[1] != 0 {
		return i18n.Errorf("the proxy could not reach the peer (SOCKS5 error %d)", int(head[1]))
	}
	var n int
	switch head[3] {
	case 1:
		n = 4
	case 4:
		n = 16
	case 3:
		var l [1]byte
		if _, err := io.ReadFull(c, l[:]); err != nil {
			return err
		}
		n = int(l[0])
	default:
		return errors.New("invalid SOCKS5 answer")
	}
	_, err := io.ReadFull(c, make([]byte, n+2))
	return err
}

// connectHTTP asks an HTTP proxy for a tunnel (CONNECT).
func connectHTTP(c net.Conn, s Settings, addr string) (net.Conn, error) {
	req := "CONNECT " + addr + " HTTP/1.1\r\nHost: " + addr + "\r\n"
	if s.Username != "" {
		req += "Proxy-Authorization: Basic " + base64.StdEncoding.EncodeToString([]byte(s.Username+":"+s.Password)) + "\r\n"
	}
	if _, err := io.WriteString(c, req+"\r\n"); err != nil {
		return nil, err
	}
	br := bufio.NewReader(c)
	resp, err := http.ReadResponse(br, nil)
	if err != nil {
		return nil, err
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, i18n.Errorf("the proxy refuses the connection (HTTP %d)", resp.StatusCode)
	}
	if br.Buffered() > 0 {
		return &bufferedConn{Conn: c, r: br}, nil
	}
	return c, nil
}

type bufferedConn struct {
	net.Conn
	r *bufio.Reader
}

func (b *bufferedConn) Read(p []byte) (int, error) { return b.r.Read(p) }
