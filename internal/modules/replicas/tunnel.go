package replicas

import (
	"bufio"
	"context"
	"crypto/tls"
	"errors"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"wemanageit/internal/netguard"
)

// Tunnels carry a TCP connection a standby accepted for a protocol
// listener (SFTP) to the active Core (File Sharing §17): the standby sends
// a signed HTTP Upgrade request, exactly as it signs forwarded requests,
// and the active Core's handler takes the connection over with the
// client's original address.

type forwardedKey struct{}

// Forwarded reports whether a standby forwarded this request, with a
// signature Accept checked.
func Forwarded(r *http.Request) bool {
	v, _ := r.Context().Value(forwardedKey{}).(bool)
	return v
}

// TunnelProtocol is the Upgrade token tunnels use.
const TunnelProtocol = "wmi-tunnel"

// Tunnel opens a connection through the active Core's path (such as
// /files-tunnel/sftp) for a client at address client. It fails when no
// Core is active.
func (m *Module) Tunnel(ctx context.Context, path, client string) (net.Conn, error) {
	active := m.Active(ctx)
	if active == "" {
		return nil, errors.New("no Core is active")
	}
	u, err := url.Parse(active)
	if err != nil {
		return nil, err
	}
	host := u.Host
	if u.Port() == "" {
		if u.Scheme == "https" {
			host = net.JoinHostPort(u.Hostname(), "443")
		} else {
			host = net.JoinHostPort(u.Hostname(), "80")
		}
	}
	d := netguard.Guard(&net.Dialer{Timeout: 10 * time.Second})
	raw, err := d.DialContext(ctx, "tcp", host)
	if err != nil {
		return nil, err
	}
	conn := raw
	if u.Scheme == "https" {
		t := tls.Client(raw, &tls.Config{InsecureSkipVerify: true, VerifyConnection: m.verify, ServerName: u.Hostname(), NextProtos: []string{"http/1.1"}})
		if err = t.HandshakeContext(ctx); err != nil {
			raw.Close()
			return nil, err
		}
		conn = t
	}
	ts := strconv.FormatInt(time.Now().Unix(), 10)
	scheme := "http"
	if u.Scheme == "https" {
		scheme = "https"
	}
	req, _ := http.NewRequestWithContext(ctx, "GET", "http://"+u.Host+path, nil)
	req.Host = u.Host
	req.Header.Set("Connection", "Upgrade")
	req.Header.Set("Upgrade", TunnelProtocol)
	req.Header.Set(forwardedHeader, strings.Join([]string{m.ID, ts, client, scheme, m.sign(m.ID, ts, client, scheme, "GET", path)}, " "))
	_ = conn.SetDeadline(time.Now().Add(15 * time.Second))
	if err = req.Write(conn); err != nil {
		conn.Close()
		return nil, err
	}
	br := bufio.NewReader(conn)
	res, err := http.ReadResponse(br, req)
	if err != nil {
		conn.Close()
		return nil, err
	}
	if res.StatusCode != http.StatusSwitchingProtocols {
		conn.Close()
		return nil, errors.New("the active Core refused the tunnel: " + res.Status)
	}
	_ = conn.SetDeadline(time.Time{})
	if br.Buffered() > 0 {
		return &bufferedConn{Conn: conn, r: br}, nil
	}
	return conn, nil
}

type bufferedConn struct {
	net.Conn
	r *bufio.Reader
}

func (b *bufferedConn) Read(p []byte) (int, error) { return b.r.Read(p) }
