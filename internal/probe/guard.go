package probe

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"strings"
	"sync"
	"syscall"
	"time"

	"wemanageit/internal/netguard"
)

// The address classification and guarded dialers live in netguard, which
// needs only the standard library; these keep probe's names for them.

// IsMetadata is netguard.IsMetadata.
func IsMetadata(ip netip.Addr) bool { return netguard.IsMetadata(ip) }

// IsPrivate is netguard.IsPrivate.
func IsPrivate(ip netip.Addr) bool { return netguard.IsPrivate(ip) }

// IsLocal is netguard.IsLocal.
func IsLocal(ip netip.Addr) bool { return netguard.IsLocal(ip) }

// IsLoopback is netguard.IsLoopback.
func IsLoopback(ip netip.Addr) bool { return netguard.IsLoopback(ip) }

// GuardedDialer is netguard.GuardedDialer.
func GuardedDialer(allowPrivate bool, timeout time.Duration) *net.Dialer {
	return netguard.GuardedDialer(allowPrivate, timeout)
}

// PrivateOnlyDialer is netguard.PrivateOnlyDialer.
func PrivateOnlyDialer(timeout time.Duration) *net.Dialer {
	return netguard.PrivateOnlyDialer(timeout)
}

var (
	errMetadata        = netguard.ErrMetadata
	errPrivateRedirect = errors.New("redirect from a public address to a private one blocked")
	errNotPublic       = errors.New("this address is not on the public internet")
	errHost            = errors.New("this host is not among the outgoing addresses your provider allows")
)

// dialGuard is what a check's connections may reach. Every connection is
// checked against the address it actually connects to, after name
// resolution, so a name that resolves differently on a later lookup cannot
// slip past it.
type dialGuard struct {
	// allowMetadata lets the check reach the cloud metadata endpoints.
	allowMetadata bool
	// public refuses every address that is not a public one, and hosts,
	// when it has any, every other host.
	public bool
	hosts  []string

	mu sync.Mutex
	// dialed is set by the first connection; started says whether it went
	// to a public address.
	dialed, started bool
	// redirected is set once the request follows a redirect: from then on a
	// check that started at a public address cannot reach a private one.
	redirected bool
}

// guardFor is the guard of a check of s.
func guardFor(s *Spec) *dialGuard {
	return &dialGuard{allowMetadata: s.AllowMetadata, public: s.Public, hosts: s.Hosts}
}

// allowed says whether the check may connect to the named host.
func (g *dialGuard) allowed(host string) error {
	if !netguard.HostAllowed(g.hosts, host) {
		return errHost
	}
	return nil
}

type guardKey struct{}

// withGuard has the connections dialed under ctx checked by g.
func withGuard(ctx context.Context, g *dialGuard) context.Context {
	return context.WithValue(ctx, guardKey{}, g)
}

// guardOf is ctx's guard. Without one, metadata endpoints are still
// blocked.
func guardOf(ctx context.Context) *dialGuard {
	if g, ok := ctx.Value(guardKey{}).(*dialGuard); ok && g != nil {
		return g
	}
	return &dialGuard{}
}

// redirect records that the request is following a redirect.
func (g *dialGuard) redirect() {
	g.mu.Lock()
	g.redirected = true
	g.mu.Unlock()
}

// check says whether a connection to ip may be made.
func (g *dialGuard) check(ip netip.Addr) error {
	ip = ip.Unmap()
	if g.public && (IsMetadata(ip) || IsPrivate(ip)) {
		return errNotPublic
	}
	if IsMetadata(ip) {
		if !g.allowMetadata {
			return errMetadata
		}
		// Allowed by the monitor, also after a redirect.
		return nil
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if !g.dialed {
		g.dialed, g.started = true, !IsPrivate(ip)
		return nil
	}
	if g.redirected && g.started && IsPrivate(ip) {
		return errPrivateRedirect
	}
	return nil
}

// checkHost checks a literal IP host (a redirect through a proxy, where the
// proxy and not the check connects); names pass.
func (g *dialGuard) checkHost(host string) error {
	ip, err := netip.ParseAddr(host)
	if err != nil {
		return nil
	}
	return g.check(ip)
}

// control is net.Dialer.Control: it sees the resolved address of every
// connection attempt.
func (g *dialGuard) control(network, address string, _ syscall.RawConn) error {
	if strings.HasPrefix(network, "unix") {
		return nil
	}
	host, _, err := net.SplitHostPort(address)
	if err != nil {
		return err
	}
	ip, err := netip.ParseAddr(host)
	if err != nil {
		return err
	}
	return g.check(ip)
}

// checkConn checks a connection made by a replaced dial function (tests,
// agents' bound interfaces) by its remote address, closing it when it may
// not be used.
func (g *dialGuard) checkConn(c net.Conn) (net.Conn, error) {
	if c == nil {
		return c, nil
	}
	ap, err := netip.ParseAddrPort(c.RemoteAddr().String())
	if err != nil {
		// Not an IP connection (a pipe in tests).
		return c, nil
	}
	if err := g.check(ap.Addr()); err != nil {
		c.Close()
		return nil, &net.OpError{Op: "dial", Net: c.RemoteAddr().Network(), Addr: c.RemoteAddr(), Err: err}
	}
	return c, nil
}
