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
// Cloud's; Azure's wire server). A check reaches them only when its monitor allows it.
var metadataAddrs = []netip.Addr{
	netip.MustParseAddr("169.254.169.254"),
	netip.MustParseAddr("fd00:ec2::254"),
	netip.MustParseAddr("100.100.100.200"),
	netip.MustParseAddr("168.63.129.16"),
}

// sharedAddrs is carrier-grade NAT space (RFC 6598), private in practice.
var sharedAddrs = netip.MustParsePrefix("100.64.0.0/10")

// specialAddrs are IPv4 ranges that are not public internet addresses but
// that netip does not classify: "this network", IETF protocol assignments,
// benchmarking and the reserved class E space with the broadcast address
// (audit 2026-11 L-13).
var specialAddrs = []netip.Prefix{netip.MustParsePrefix("0.0.0.0/8"), netip.MustParsePrefix("192.0.0.0/24"),
	netip.MustParsePrefix("198.18.0.0/15"), netip.MustParsePrefix("240.0.0.0/4")}

// translated are IPv6 prefixes that carry an IPv4 address, which is what
// the connection really reaches: NAT64 (the address is the last 32 bits)
// and 6to4 (bits 16–48). Teredo hides its address and is never public
// for a check.
var (
	nat64  = []netip.Prefix{netip.MustParsePrefix("64:ff9b::/96"), netip.MustParsePrefix("64:ff9b:1::/48")}
	sixTo4 = netip.MustParsePrefix("2002::/16")
	teredo = netip.MustParsePrefix("2001::/32")
)

// embeddedV4 is the IPv4 address a NAT64 or 6to4 address reaches.
func embeddedV4(ip netip.Addr) (netip.Addr, bool) {
	if !ip.Is6() {
		return netip.Addr{}, false
	}
	b := ip.As16()
	for _, p := range nat64 {
		if p.Contains(ip) {
			return netip.AddrFrom4([4]byte{b[12], b[13], b[14], b[15]}), true
		}
	}
	if sixTo4.Contains(ip) {
		return netip.AddrFrom4([4]byte{b[2], b[3], b[4], b[5]}), true
	}
	return netip.Addr{}, false
}

// IsMetadata says whether ip is a cloud metadata endpoint, also when
// reached through a NAT64 or 6to4 address.
func IsMetadata(ip netip.Addr) bool {
	ip = ip.Unmap()
	if v4, ok := embeddedV4(ip); ok {
		ip = v4
	}
	for _, m := range metadataAddrs {
		if ip == m {
			return true
		}
	}
	return false
}

// IsPrivate says whether ip is not a public internet address: loopback,
// private, link-local, carrier-grade NAT, unspecified, multicast, the
// special IPv4 ranges, Teredo, or a NAT64 or 6to4 address that reaches
// any of them.
func IsPrivate(ip netip.Addr) bool {
	ip = ip.Unmap()
	if v4, ok := embeddedV4(ip); ok {
		return IsPrivate(v4)
	}
	if teredo.Contains(ip) {
		return true
	}
	for _, p := range specialAddrs {
		if p.Contains(ip) {
			return true
		}
	}
	return ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsInterfaceLocalMulticast() ||
		ip.IsMulticast() || ip.IsUnspecified() || sharedAddrs.Contains(ip)
}

// IsLocal says whether ip is this machine or its own link: loopback,
// unspecified, "this network" (0.0.0.0/8) or link-local, also when written
// as an IPv4-mapped, NAT64 or 6to4 address. A private network switch never
// reaches these by name (plugins, API 10 review): only an address typed
// as loopback reaches loopback.
func IsLocal(ip netip.Addr) bool {
	ip = ip.Unmap()
	if v4, ok := embeddedV4(ip); ok {
		ip = v4
	}
	return ip.IsLoopback() || ip.IsUnspecified() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() ||
		ip.IsInterfaceLocalMulticast() || specialAddrs[0].Contains(ip)
}

// IsLoopback is ip.IsLoopback, also when written as an IPv4-mapped, NAT64
// or 6to4 address.
func IsLoopback(ip netip.Addr) bool {
	ip = ip.Unmap()
	if v4, ok := embeddedV4(ip); ok {
		ip = v4
	}
	return ip.IsLoopback()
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

// PrivateOnlyDialer dials private and loopback addresses only, never
// link-local or metadata ones: for calls the AI policy allowed because
// they stay on the private network, checked against the address actually
// dialled.
func PrivateOnlyDialer(timeout time.Duration) *net.Dialer {
	return &net.Dialer{Timeout: timeout, Control: func(network, address string, _ syscall.RawConn) error {
		host, _, err := net.SplitHostPort(address)
		if err != nil {
			return err
		}
		ip, err := netip.ParseAddr(host)
		if err != nil {
			return err
		}
		ip = ip.Unmap()
		if IsMetadata(ip) || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || !IsPrivate(ip) {
			return errNotPrivate
		}
		return nil
	}}
}

var errNotPrivate = errors.New("only private network addresses may be reached for a local AI provider")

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
