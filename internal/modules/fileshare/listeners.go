package fileshare

import (
	"bufio"
	"context"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"sync"
	"time"

	"golang.org/x/crypto/ssh"

	"wemanageit/internal/platform"
)

// Protocol listeners (design §6.1, §17) run on every Core. The active
// Core serves connections; a standby forwards each one to the active Core
// through a signed tunnel (replicas.Tunnel), which keeps the client's
// address. Settings changed on any Core apply within 5 seconds.

// listener is one protocol's listening socket and its connections.
type listener struct {
	protocol string
	mu       sync.Mutex
	ln       net.Listener
	addr     string
	err      string
	sessions int
	total    int
	perAddr  map[netip.Addr]int
	opts     ProtocolOptions
	keys     sshKeys
	sealed   string
}

func (l *listener) session(d int) {
	l.mu.Lock()
	l.sessions += d
	l.mu.Unlock()
}

// admit counts a connection against the caps; release gives it back.
func (l *listener) admit(a netip.Addr) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.perAddr == nil {
		l.perAddr = map[netip.Addr]int{}
	}
	if l.total >= l.opts.MaxConnections || l.perAddr[a] >= l.opts.MaxPerAddress {
		return false
	}
	l.total++
	l.perAddr[a]++
	return true
}

func (l *listener) release(a netip.Addr) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.total--
	if l.perAddr[a]--; l.perAddr[a] <= 0 {
		delete(l.perAddr, a)
	}
}

func (m *Module) settingsChanged() { m.settings.Add(1) }

func (m *Module) listenerFor(protocol string) *listener {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.listeners == nil {
		m.listeners = map[string]*listener{}
	}
	l := m.listeners[protocol]
	if l == nil {
		l = &listener{protocol: protocol}
		m.listeners[protocol] = l
	}
	return l
}

func (m *Module) listenerState(protocol string) ListenerState {
	l := m.listenerFor(protocol)
	l.mu.Lock()
	defer l.mu.Unlock()
	st := ListenerState{Listening: l.ln != nil, Address: l.addr, Sessions: l.sessions, Error: l.err, Role: "active"}
	if m.Standby != nil && m.Standby() {
		st.Role = "standby"
	}
	return st
}

// RunListeners keeps the protocol listeners in step with their settings
// until ctx ends. Every Core runs it.
func (m *Module) RunListeners(ctx context.Context) {
	l := m.listenerFor("sftp")
	fl, ftp := m.listenerFor("ftps"), &ftpServers{}
	t := time.NewTicker(5 * time.Second)
	defer t.Stop()
	seen := int64(-1)
	var last time.Time
	for {
		// Reload at once after a change on this Core, and every 5 seconds
		// for changes on others.
		if n := m.settings.Load(); n != seen || time.Since(last) >= 5*time.Second {
			seen, last = n, time.Now()
			m.applySFTP(ctx, l)
			m.applyFTPS(ctx, fl, ftp)
			m.syncHostname(ctx)
		}
		select {
		case <-ctx.Done():
			ftp.stop()
			l.mu.Lock()
			if l.ln != nil {
				_ = l.ln.Close()
				l.ln = nil
			}
			l.mu.Unlock()
			return
		case <-t.C:
		}
	}
}

// applySFTP starts, restarts or stops the SSH listener for its settings.
func (m *Module) applySFTP(ctx context.Context, l *listener) {
	p, err := m.loadProtocol(ctx, "sftp")
	if err != nil {
		return
	}
	keys, kerr := m.sshKeysFor(p)
	l.mu.Lock()
	defer l.mu.Unlock()
	l.opts = p.Options
	if kerr == nil {
		l.keys = keys
	}
	want := ""
	if p.Enabled {
		want = p.Listen
	}
	if p.Enabled && kerr != nil {
		l.err = "The host key cannot be read: " + kerr.Error()
		want = ""
	}
	if l.ln != nil && l.addr == want {
		return
	}
	if l.ln != nil {
		_ = l.ln.Close()
		l.ln, l.addr = nil, ""
	}
	if want == "" {
		if !p.Enabled {
			l.err = ""
		}
		return
	}
	ln, err := net.Listen("tcp", want)
	if err != nil {
		l.err = "Cannot listen on " + want + ": " + err.Error()
		slog.ErrorContext(ctx, "File Sharing SFTP: cannot listen", "addr", want, "error", err)
		return
	}
	l.ln, l.addr, l.err = ln, want, ""
	slog.InfoContext(ctx, "File Sharing SFTP: listening", "addr", want)
	go m.acceptLoop(ctx, l, ln)
}

// sshKeysFor opens the host keys: during a rotation the previous key
// answers and the new one is announced.
func (m *Module) sshKeysFor(p protocolRow) (sshKeys, error) {
	cur, err := m.signer("sftp", p.hostKey)
	if err != nil {
		return sshKeys{}, err
	}
	keys := sshKeys{answer: cur}
	if p.oldKey != "" && p.oldUntil != nil && p.oldUntil.After(time.Now()) {
		if old, err := m.signer("sftp", p.oldKey); err == nil {
			keys = sshKeys{answer: old, announce: []ssh.Signer{cur}}
		}
	}
	if p.Options.RSAKey && p.rsaKey != "" {
		if k, err := m.signer("sftp", p.rsaKey); err == nil {
			keys.announce = append(keys.announce, k)
		}
	}
	return keys, nil
}

func (m *Module) acceptLoop(ctx context.Context, l *listener, ln net.Listener) {
	for {
		conn, err := ln.Accept()
		if err != nil {
			if errors.Is(err, net.ErrClosed) || ctx.Err() != nil {
				return
			}
			time.Sleep(50 * time.Millisecond)
			continue
		}
		ap, _ := netip.ParseAddrPort(conn.RemoteAddr().String())
		go m.handle(ctx, l, conn, netip.AddrPortFrom(ap.Addr().Unmap(), ap.Port()))
	}
}

// handle serves or forwards one accepted connection.
func (m *Module) handle(ctx context.Context, l *listener, conn net.Conn, client netip.AddrPort) {
	if !l.admit(client.Addr()) {
		_ = conn.Close()
		return
	}
	defer l.release(client.Addr())
	if m.Standby != nil && m.Standby() {
		m.forward(ctx, l.protocol, conn, client)
		return
	}
	l.mu.Lock()
	keys, opts := l.keys, l.opts
	l.mu.Unlock()
	if keys.answer == nil {
		_ = conn.Close()
		return
	}
	m.serveSSH(ctx, l, conn, client, keys, opts)
}

// forward carries a connection a standby accepted to the active Core.
func (m *Module) forward(ctx context.Context, protocol string, conn net.Conn, client netip.AddrPort) {
	defer conn.Close()
	if m.Tunnel == nil {
		return
	}
	tctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	up, err := m.Tunnel(tctx, "/files-tunnel/"+protocol, client.String())
	cancel()
	if err != nil {
		slog.ErrorContext(ctx, "File Sharing: cannot forward a connection to the active Core", "protocol", protocol, "error", err)
		return
	}
	defer up.Close()
	done := make(chan struct{}, 2)
	go func() { _, _ = copyConn(up, conn); done <- struct{}{} }()
	go func() { _, _ = copyConn(conn, up); done <- struct{}{} }()
	select {
	case <-done:
	case <-ctx.Done():
	}
}

func copyConn(dst, src net.Conn) (int64, error) {
	buf := make([]byte, 64<<10)
	var n int64
	for {
		k, err := src.Read(buf)
		if k > 0 {
			if _, werr := dst.Write(buf[:k]); werr != nil {
				return n, werr
			}
			n += int64(k)
		}
		if err != nil {
			if cw, ok := dst.(interface{ CloseWrite() error }); ok {
				_ = cw.CloseWrite()
			}
			return n, err
		}
	}
}

// RegisterTunnel adds the active Core's end of standby tunnels to mux
// (outside session authentication: the standby's signature is checked
// by replicas.Accept, and Forwarded says it was).
func (m *Module) RegisterTunnel(mux *http.ServeMux) {
	mux.HandleFunc("GET /files-tunnel/{protocol}", m.tunnel)
}

func (m *Module) tunnel(w http.ResponseWriter, r *http.Request) {
	if m.Forwarded == nil || !m.Forwarded(r) {
		platform.Error(w, 403, "Only another Core may open a tunnel")
		return
	}
	if m.Standby != nil && m.Standby() {
		platform.Error(w, 503, "This Core is a standby")
		return
	}
	protocol := r.PathValue("protocol")
	if protocol != "sftp" || r.Header.Get("Upgrade") != "wmi-tunnel" {
		platform.Error(w, 400, "Unknown tunnel")
		return
	}
	client, err := netip.ParseAddrPort(r.RemoteAddr)
	if err != nil {
		platform.Error(w, 400, "Invalid client address")
		return
	}
	client = netip.AddrPortFrom(client.Addr().Unmap(), client.Port())
	l := m.listenerFor(protocol)
	l.mu.Lock()
	keys, opts, on := l.keys, l.opts, l.ln != nil
	l.mu.Unlock()
	if !on || keys.answer == nil {
		platform.Error(w, 503, "SFTP is not listening on the active Core")
		return
	}
	conn, brw, err := http.NewResponseController(w).Hijack()
	if err != nil {
		platform.Error(w, 500, "Cannot take the connection over")
		return
	}
	_ = conn.SetDeadline(time.Time{})
	if _, err = brw.WriteString("HTTP/1.1 101 Switching Protocols\r\nConnection: Upgrade\r\nUpgrade: wmi-tunnel\r\n\r\n"); err == nil {
		err = brw.Flush()
	}
	if err != nil {
		_ = conn.Close()
		return
	}
	var c net.Conn = conn
	if brw.Reader.Buffered() > 0 {
		c = &readerConn{Conn: conn, r: brw.Reader}
	}
	if !l.admit(client.Addr()) {
		_ = c.Close()
		return
	}
	defer l.release(client.Addr())
	m.serveSSH(context.WithoutCancel(r.Context()), l, c, client, keys, opts)
}

type readerConn struct {
	net.Conn
	r *bufio.Reader
}

func (c *readerConn) Read(p []byte) (int, error) { return c.r.Read(p) }
