// Package fileconnector is the agent's side of a LAN connector
// (docs/design/file-sharing.md §8): it presents shares to the server's own
// network over NFS (v3, read-only) and reaches them through Core. Core
// serves the shares as SFTP over the connector's signed WebSocket, with the
// connector's identity, grants and Activity; the agent only translates NFS
// requests into SFTP ones. Nothing here listens unless the agent was
// started with -file-connector, on private addresses only, and connections
// from outside the allowed client networks are closed before a byte is read.
package fileconnector

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/netip"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/pkg/sftp"
	nfs "github.com/willscott/go-nfs"
	nfshelper "github.com/willscott/go-nfs/helpers"
	"wemanageit/internal/lanaddr"
	"wemanageit/internal/terminal"
)

// Mode is the terminal mode of a connector's WebSocket.
const Mode = "connector"

// Protocols the agent can present. SMB is not offered (design §8.3: no
// sound pure-Go SMB server; see FILE-SHARING.md).
var Protocols = []string{"nfs"}

// Spec is a connector's settings, sent by Core in the signed terminal task.
type Spec = terminal.ConnectorSpec

// MaxClients bounds the connections a connector accepts at once.
const MaxClients = 64

// Errors whose text Core turns into a connector's state.
var (
	ErrOptionMissing = errors.New("This server's agent was not started with -file-connector for this protocol")
	ErrNotPrivate    = errors.New("Connectors listen on, and admit clients from, private network addresses only")
)

// Private reports whether a is an address a connector may use: RFC 1918,
// or IPv6 unique local. Loopback, link-local, CGNAT, unspecified and
// public addresses are refused.
func Private(a netip.Addr) bool {
	a = a.Unmap()
	if testLoopback && a.IsLoopback() {
		return true
	}
	return lanaddr.Private(a)
}

// PrivatePrefix reports whether every address of p is private, and p is
// not wider than its private range (10/8, 172.16/12, 192.168/16, fc00::/7).
func PrivatePrefix(p netip.Prefix) bool {
	p = p.Masked()
	if !p.IsValid() {
		return false
	}
	if testLoopback && p.Addr().IsLoopback() {
		return true
	}
	return lanaddr.PrivatePrefix(p)
}

// Check validates a spec against the protocols the agent was started
// with. The agent checks again whatever Core sends.
func Check(s Spec, enabled []string) (listen []netip.AddrPort, allow []netip.Prefix, err error) {
	if !slices.Contains(Protocols, s.Protocol) {
		return nil, nil, fmt.Errorf("This agent cannot present %q", s.Protocol)
	}
	if !slices.Contains(enabled, s.Protocol) {
		return nil, nil, ErrOptionMissing
	}
	if len(s.Listen) == 0 || len(s.Listen) > 8 || len(s.AllowCIDRs) == 0 || len(s.AllowCIDRs) > 64 {
		return nil, nil, errors.New("A connector needs 1 to 8 listen addresses and 1 to 64 client networks")
	}
	for _, l := range s.Listen {
		ap, err := netip.ParseAddrPort(l)
		if err != nil || ap.Port() == 0 || !Private(ap.Addr()) {
			return nil, nil, fmt.Errorf("%w: %s", ErrNotPrivate, l)
		}
		listen = append(listen, ap)
	}
	for _, c := range s.AllowCIDRs {
		p, err := netip.ParsePrefix(c)
		if err != nil || !PrivatePrefix(p) {
			return nil, nil, fmt.Errorf("%w: %s", ErrNotPrivate, c)
		}
		allow = append(allow, p.Masked())
	}
	return listen, allow, nil
}

// Listening is a connector whose listeners are up, waiting for Serve.
type Listening struct {
	spec      Spec
	allow     []netip.Prefix
	listeners []net.Listener
}

// Listen checks a spec and opens its listeners, so that an address in use
// or not on this server is reported before Core is told it is running.
func Listen(ctx context.Context, s Spec, enabled []string) (*Listening, error) {
	listen, allow, err := Check(s, enabled)
	if err != nil {
		return nil, err
	}
	l := &Listening{spec: s, allow: allow}
	lc := net.ListenConfig{}
	for _, ap := range listen {
		ln, err := lc.Listen(ctx, "tcp", ap.String())
		if err != nil {
			l.Close()
			return nil, fmt.Errorf("Cannot listen on %s: %w", ap, err)
		}
		l.listeners = append(l.listeners, ln)
	}
	return l, nil
}

// Close stops listening.
func (l *Listening) Close() {
	for _, ln := range l.listeners {
		ln.Close()
	}
}

// Run serves a connector until ctx ends or Core's side of conn closes.
func Run(ctx context.Context, s Spec, enabled []string, conn io.ReadWriteCloser) error {
	l, err := Listen(ctx, s, enabled)
	if err != nil {
		conn.Close()
		return err
	}
	return l.Serve(ctx, conn)
}

// Serve presents the shares until ctx ends or Core's side of conn (SFTP)
// closes, then closes the listeners and every client connection.
func (l *Listening) Serve(ctx context.Context, conn io.ReadWriteCloser) error {
	defer conn.Close()
	defer l.Close()
	client, err := sftp.NewClientPipe(conn, conn, sftp.UseConcurrentReads(true))
	if err != nil {
		return fmt.Errorf("The connection to Core failed: %w", err)
	}
	defer client.Close()
	fs := newRemoteFS(client, l.spec.UID, l.spec.GID)
	defer fs.closeAll()
	handler := nfshelper.NewCachingHandler(&handler{fs: fs}, 4096)
	open := &clients{slots: make(chan struct{}, MaxClients), conns: map[*slotConn]bool{}}
	var wg sync.WaitGroup
	for _, ln := range l.listeners {
		wg.Add(1)
		go func(ln net.Listener) {
			defer wg.Done()
			_ = nfs.Serve(&allowListener{Listener: ln, allow: l.allow, open: open}, handler)
		}(ln)
	}
	done := make(chan error, 1)
	go func() { done <- client.Wait() }()
	stopped := false
	select {
	case <-ctx.Done():
		stopped = true
	case err = <-done:
	}
	l.Close()
	open.closeAll()
	client.Close()
	wg.Wait()
	if stopped || err == nil || errors.Is(err, io.EOF) || errors.Is(err, io.ErrClosedPipe) {
		return nil
	}
	return err
}

// allowListener closes connections from outside the allowed networks
// before reading anything, and holds at most MaxClients at once.
type allowListener struct {
	net.Listener
	allow []netip.Prefix
	open  *clients
}

// clients are a connector's open client connections.
type clients struct {
	slots  chan struct{}
	mu     sync.Mutex
	conns  map[*slotConn]bool
	closed bool
}

func (c *clients) closeAll() {
	c.mu.Lock()
	c.closed = true
	conns := c.conns
	c.conns = map[*slotConn]bool{}
	c.mu.Unlock()
	for sc := range conns {
		sc.Close()
	}
}

// Count is how many clients are connected.
func (c *clients) Count() int { return len(c.slots) }

func (l *allowListener) Accept() (net.Conn, error) {
	for {
		c, err := l.Listener.Accept()
		if err != nil {
			return nil, err
		}
		ap, err := netip.ParseAddrPort(c.RemoteAddr().String())
		if err != nil || !slices.ContainsFunc(l.allow, func(p netip.Prefix) bool { return p.Contains(ap.Addr().Unmap()) }) {
			c.Close()
			continue
		}
		select {
		case l.open.slots <- struct{}{}:
		default:
			c.Close()
			continue
		}
		sc := &slotConn{Conn: c, open: l.open}
		l.open.mu.Lock()
		if l.open.closed {
			l.open.mu.Unlock()
			sc.Close()
			return nil, net.ErrClosed
		}
		l.open.conns[sc] = true
		l.open.mu.Unlock()
		return sc, nil
	}
}

type slotConn struct {
	net.Conn
	once sync.Once
	open *clients
}

func (c *slotConn) Close() error {
	c.once.Do(func() {
		c.open.mu.Lock()
		delete(c.open.conns, c)
		c.open.mu.Unlock()
		<-c.open.slots
	})
	return c.Conn.Close()
}

// Idle connections from NFS clients are kept; a client that sends nothing
// for this long is dropped (NFS clients reconnect on their own).
const idleTimeout = 15 * time.Minute

func (c *slotConn) Read(p []byte) (int, error) {
	_ = c.Conn.SetReadDeadline(time.Now().Add(idleTimeout))
	return c.Conn.Read(p)
}

// testLoopback lets tests use 127.0.0.1 as if it were private.
var testLoopback bool

// TestingAllowLoopback lets other packages' tests use loopback addresses
// as if they were private. Never set outside tests.
func TestingAllowLoopback(on bool) { testLoopback = on }

// Describe is the agent's answer to Core's connector question: the
// protocols it may present and its private addresses.
type Describe struct {
	Protocols  []string    `json:"protocols"`
	Interfaces []Interface `json:"interfaces"`
}

// Interface is one address of the server.
type Interface struct {
	Name    string `json:"name"`
	Address string `json:"address"`
	Private bool   `json:"private"`
}

// Interfaces lists the server's unicast addresses (not loopback).
func Interfaces() []Interface {
	out := []Interface{}
	ifs, err := net.Interfaces()
	if err != nil {
		return out
	}
	for _, i := range ifs {
		addrs, _ := i.Addrs()
		for _, a := range addrs {
			p, err := netip.ParsePrefix(a.String())
			if err != nil || p.Addr().IsLoopback() || p.Addr().IsLinkLocalUnicast() {
				continue
			}
			out = append(out, Interface{Name: i.Name, Address: p.Addr().String(), Private: Private(p.Addr())})
		}
	}
	return out
}

// Enabled parses the -file-connector option ("nfs", "smb,nfs").
func Enabled(option string) ([]string, error) {
	out := []string{}
	for _, p := range strings.Split(option, ",") {
		p = strings.ToLower(strings.TrimSpace(p))
		switch p {
		case "":
		case "nfs":
			out = append(out, p)
		case "smb":
			return nil, errors.New("-file-connector: SMB is not available (see docs/FILE-SHARING.md#smb); use nfs")
		default:
			return nil, fmt.Errorf("-file-connector: unknown protocol %q (nfs)", p)
		}
	}
	return out, nil
}
