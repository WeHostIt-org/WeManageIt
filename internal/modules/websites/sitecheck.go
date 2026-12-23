package websites

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/netip"
	"strings"
	"sync"
	"syscall"
	"time"

	"wemanageit/internal/netguard"
)

// The site check fetches an address an administrator set, so its
// connections are guarded like uptime probes: every connection is checked
// against the address it actually reaches, after name resolution and on
// every redirect. Cloud metadata, loopback, link-local, multicast and
// unspecified addresses are refused; private networks are allowed, since
// sites often run on them, but a check that starts at a public address may
// not be redirected to a private one. No proxy from the environment is
// used. (internal/probe's dial guard follows the same rules; the site check
// moves to it once it is on main.)

var (
	siteMetadata = []netip.Addr{
		netip.MustParseAddr("169.254.169.254"),
		netip.MustParseAddr("fd00:ec2::254"),
		netip.MustParseAddr("100.100.100.200"),
	}
	siteShared = netip.MustParsePrefix("100.64.0.0/10")

	errSiteBlocked         = errors.New("the address is loopback, link-local or a cloud metadata endpoint, which the site check never reaches")
	errSitePrivateRedirect = errors.New("a redirect from a public address to a private one is not followed")
)

// blockedSiteAddr reports whether the site check may never connect to ip.
func blockedSiteAddr(ip netip.Addr) bool {
	ip = ip.Unmap()
	for _, m := range siteMetadata {
		if ip == m {
			return true
		}
	}
	return ip.IsLoopback() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsInterfaceLocalMulticast() || ip.IsMulticast() || ip.IsUnspecified()
}

func privateSiteAddr(ip netip.Addr) bool {
	ip = ip.Unmap()
	return ip.IsPrivate() || siteShared.Contains(ip)
}

// siteGuard checks one site check's connections.
type siteGuard struct {
	mu             sync.Mutex
	dialed, public bool
	redirected     bool
	lastErr        error
}

func (g *siteGuard) check(ip netip.Addr) error {
	ip = ip.Unmap()
	g.mu.Lock()
	defer g.mu.Unlock()
	var err error
	switch {
	case blockedSiteAddr(ip):
		err = errSiteBlocked
	case !g.dialed:
		g.dialed, g.public = true, !privateSiteAddr(ip)
	case g.redirected && g.public && privateSiteAddr(ip):
		err = errSitePrivateRedirect
	}
	if err != nil {
		g.lastErr = err
	}
	return err
}

func (g *siteGuard) control(network, address string, _ syscall.RawConn) error {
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

// guardedSiteClient is an HTTP client for one site check: guarded dials,
// no proxy, at most 5 redirects, each re-checked as it connects.
func guardedSiteClient() (*http.Client, *siteGuard) {
	g := &siteGuard{}
	dialer := netguard.Guard(&net.Dialer{Timeout: 10 * time.Second, Control: g.control})
	transport := &http.Transport{
		Proxy: nil,
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			return dialer.DialContext(ctx, network, addr)
		},
		TLSHandshakeTimeout:    10 * time.Second,
		ResponseHeaderTimeout:  10 * time.Second,
		MaxResponseHeaderBytes: 64 << 10,
		DisableKeepAlives:      true,
	}
	client := &http.Client{Transport: transport, Timeout: 10 * time.Second, CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if len(via) >= 5 {
			return errors.New("more than 5 redirects")
		}
		if req.URL.Scheme != "http" && req.URL.Scheme != "https" {
			return errors.New("redirected away from http")
		}
		g.mu.Lock()
		g.redirected = true
		g.mu.Unlock()
		// A literal address is refused before connecting, for clearer errors.
		if ip, err := netip.ParseAddr(strings.Trim(req.URL.Hostname(), "[]")); err == nil {
			return g.check(ip)
		}
		return nil
	}}
	return client, g
}
