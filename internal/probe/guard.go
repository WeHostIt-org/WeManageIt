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
)

// metadataAddrs are the cloud instance metadata endpoints (AWS, GCP, Azure,
// OpenStack and DigitalOcean share 169.254.169.254; AWS's IPv6 one; Alibaba
// Cloud's). A check reaches them only when its monitor allows it.
var metadataAddrs = []netip.Addr{
	netip.MustParseAddr("169.254.169.254"),
	netip.MustParseAddr("fd00:ec2::254"),
	netip.MustParseAddr("100.100.100.200"),
}

// sharedAddrs is carrier-grade NAT space (RFC 6598), private in practice.
var sharedAddrs = netip.MustParsePrefix("100.64.0.0/10")

// IsMetadata says whether ip is a cloud metadata endpoint.
func IsMetadata(ip netip.Addr) bool {
	ip = ip.Unmap()
	for _, m := range metadataAddrs {
		if ip == m {
			return true
		}
	}
	return false
}

// IsPrivate says whether ip is not a public internet address: loopback,
// private, link-local, carrier-grade NAT, unspecified or multicast.
func IsPrivate(ip netip.Addr) bool {
	ip = ip.Unmap()
	return ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsInterfaceLocalMulticast() ||
		ip.IsMulticast() || ip.IsUnspecified() || sharedAddrs.Contains(ip)
}

var (
	errMetadata        = errors.New("cloud metadata address blocked")
	errPrivateRedirect = errors.New("redirect from a public address to a private one blocked")
)

// dialGuard is what a check's connections may reach. Every connection is
// checked against the address it actually connects to, after name
// resolution, so a name that resolves differently on a later lookup cannot
// slip past it.
type dialGuard struct {
	// allowMetadata lets the check reach the cloud metadata endpoints.
	allowMetadata bool

	mu sync.Mutex
	// dialed is set by the first connection; public says whether it went
	// to a public address.
	dialed, public bool
	// redirected is set once the request follows a redirect: from then on a
	// check that started at a public address cannot reach a private one.
	redirected bool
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
		g.dialed, g.public = true, !IsPrivate(ip)
		return nil
	}
	if g.redirected && g.public && IsPrivate(ip) {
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

// GuardedDialer is a dialer for requests Core makes on someone's behalf,
// such as a plugin's: every connection is checked against the address it
// actually connects to, after name resolution. Cloud metadata addresses
// are always refused; private, loopback, link-local and carrier-grade NAT
// addresses only unless allowPrivate (an address an administrator typed).
func GuardedDialer(allowPrivate bool, timeout time.Duration) *net.Dialer {
	return &net.Dialer{Timeout: timeout, Control: func(network, address string, _ syscall.RawConn) error {
		host, _, err := net.SplitHostPort(address)
		if err != nil {
			return err
		}
		ip, err := netip.ParseAddr(host)
		if err != nil {
			return err
		}
		switch {
		case IsMetadata(ip):
			return errMetadata
		case !allowPrivate && IsPrivate(ip):
			return errPrivate
		}
		return nil
	}}
}

var errPrivate = errors.New("private network address blocked")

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
