package platform

import (
	"fmt"
	"net"
	"net/http"
	"os"
	"strings"
	"sync"
	"sync/atomic"
)

// Trusted proxies. Behind a reverse proxy (Traefik, nginx, Cloudflare)
// every request arrives from the proxy's address, so sign-in rate limits
// and the audit trail would see one client. ClientIP reads the client from
// X-Forwarded-For or Forwarded, but only on requests whose connecting peer
// is a trusted proxy; anyone else could write those headers themselves.
//
// The list comes from the TRUSTED_PROXIES environment variable (comma or
// space separated) and from authentication settings. Entries are CIDRs or
// single addresses, plus two shorthands: "private" (loopback, RFC 1918
// and unique-local IPv6, for a proxy on the same host or Docker network)
// and "cloudflare" (Cloudflare's published edge ranges).

var (
	envProxiesOnce sync.Once
	envProxies     []*net.IPNet
	envProxiesErr  error
	settingProxies atomic.Pointer[[]*net.IPNet]
)

// TrustedProxyShorthands expand to ranges.
var TrustedProxyShorthands = map[string][]string{
	"private": {"127.0.0.0/8", "::1/128", "10.0.0.0/8", "172.16.0.0/12", "192.168.0.0/16", "fc00::/7"},
	"cloudflare": {"173.245.48.0/20", "103.21.244.0/22", "103.22.200.0/22", "103.31.4.0/22", "141.101.64.0/18", "108.162.192.0/18",
		"190.93.240.0/20", "188.114.96.0/20", "197.234.240.0/22", "198.41.128.0/17", "162.158.0.0/15", "104.16.0.0/13", "104.24.0.0/14",
		"172.64.0.0/13", "131.0.72.0/22", "2400:cb00::/32", "2606:4700::/32", "2803:f800::/32", "2405:b500::/32", "2405:8100::/32",
		"2a06:98c0::/29", "2c0f:f248::/32"},
}

// ParseTrustedProxies reads CIDRs, single addresses and shorthands.
func ParseTrustedProxies(list []string) ([]*net.IPNet, error) {
	out := []*net.IPNet{}
	for _, raw := range list {
		entry := strings.ToLower(strings.TrimSpace(raw))
		if entry == "" {
			continue
		}
		if ranges, ok := TrustedProxyShorthands[entry]; ok {
			for _, c := range ranges {
				_, n, _ := net.ParseCIDR(c)
				out = append(out, n)
			}
			continue
		}
		if !strings.Contains(entry, "/") {
			ip := net.ParseIP(entry)
			if ip == nil {
				return nil, fmt.Errorf("%q is not an address, CIDR, private or cloudflare", raw)
			}
			if v4 := ip.To4(); v4 != nil {
				entry += "/32"
			} else {
				entry += "/128"
			}
		}
		_, n, err := net.ParseCIDR(entry)
		if err != nil {
			return nil, fmt.Errorf("%q is not an address, CIDR, private or cloudflare", raw)
		}
		ones, bits := n.Mask.Size()
		if ones == 0 && bits > 0 {
			return nil, fmt.Errorf("%q trusts every address: list the proxy's own range", raw)
		}
		out = append(out, n)
	}
	return out, nil
}

// EnvTrustedProxies is the TRUSTED_PROXIES environment variable, split.
func EnvTrustedProxies() []string {
	return strings.FieldsFunc(os.Getenv("TRUSTED_PROXIES"), func(r rune) bool { return r == ',' || r == ' ' || r == ';' })
}

func envTrusted() []*net.IPNet {
	envProxiesOnce.Do(func() {
		envProxies, envProxiesErr = ParseTrustedProxies(EnvTrustedProxies())
	})
	return envProxies
}

// TrustedProxiesError is why TRUSTED_PROXIES could not be read, if it
// could not; it is then ignored.
func TrustedProxiesError() error {
	envTrusted()
	return envProxiesErr
}

// SetTrustedProxies replaces the proxies trusted by settings; the
// environment's are always trusted too.
func SetTrustedProxies(nets []*net.IPNet) {
	copied := append([]*net.IPNet{}, nets...)
	settingProxies.Store(&copied)
}

// HasTrustedProxies reports whether any proxy is trusted.
func HasTrustedProxies() bool {
	if len(envTrusted()) > 0 {
		return true
	}
	p := settingProxies.Load()
	return p != nil && len(*p) > 0
}

// TrustedProxy reports whether ip belongs to a trusted proxy.
func TrustedProxy(ip net.IP) bool {
	if ip == nil {
		return false
	}
	for _, n := range envTrusted() {
		if n.Contains(ip) {
			return true
		}
	}
	if p := settingProxies.Load(); p != nil {
		for _, n := range *p {
			if n.Contains(ip) {
				return true
			}
		}
	}
	return false
}

// peerAddress is the connecting address without its port.
func peerAddress(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

// parseHop reads one forwarded address: a bare IP, IP:port or [IPv6]:port,
// quoted in Forwarded. Obfuscated or unknown hops return nil.
func parseHop(s string) net.IP {
	s = strings.Trim(strings.TrimSpace(s), `"`)
	if ip := net.ParseIP(s); ip != nil {
		return normalIP(ip)
	}
	if host, _, err := net.SplitHostPort(s); err == nil {
		if ip := net.ParseIP(host); ip != nil {
			return normalIP(ip)
		}
	}
	if strings.HasPrefix(s, "[") && strings.HasSuffix(s, "]") {
		if ip := net.ParseIP(s[1 : len(s)-1]); ip != nil {
			return normalIP(ip)
		}
	}
	return nil
}

func normalIP(ip net.IP) net.IP {
	if v4 := ip.To4(); v4 != nil {
		return v4
	}
	return ip
}

// forwardedChain lists the hops a proxy reported, client first: from
// every X-Forwarded-For line, or else from Forwarded for= parameters.
func forwardedChain(r *http.Request) []string {
	var out []string
	for _, line := range r.Header.Values("X-Forwarded-For") {
		for _, hop := range strings.Split(line, ",") {
			out = append(out, strings.TrimSpace(hop))
		}
	}
	if len(out) > 0 {
		return out
	}
	for _, line := range r.Header.Values("Forwarded") {
		for _, element := range strings.Split(line, ",") {
			for _, pair := range strings.Split(element, ";") {
				k, v, ok := strings.Cut(strings.TrimSpace(pair), "=")
				if ok && strings.EqualFold(k, "for") {
					out = append(out, v)
				}
			}
		}
	}
	return out
}

// ClientIP is the address of the client behind any trusted proxies. When
// the connecting peer is not a trusted proxy it is the peer itself, and
// forwarding headers are ignored. Otherwise the forwarded hops are read
// from the right (the hop the trusted proxy added) and the first one that
// is not itself a trusted proxy is the client.
func ClientIP(r *http.Request) string {
	if r == nil {
		return ""
	}
	peer := peerAddress(r)
	ip := net.ParseIP(peer)
	if ip == nil || !TrustedProxy(normalIP(ip)) {
		if ip != nil {
			return normalIP(ip).String()
		}
		return peer
	}
	client := normalIP(ip).String()
	chain := forwardedChain(r)
	for i := len(chain) - 1; i >= 0; i-- {
		hop := parseHop(chain[i])
		if hop == nil {
			break
		}
		client = hop.String()
		if !TrustedProxy(hop) {
			break
		}
	}
	return client
}

// AddressBucket is the key rate limits count an address under: the
// address itself for IPv4, and its /64 for IPv6, since one subscriber
// usually holds a whole /64.
func AddressBucket(address string) string {
	ip := net.ParseIP(address)
	if ip == nil || ip.To4() != nil {
		return address
	}
	return (&net.IPNet{IP: ip.Mask(net.CIDRMask(64, 128)), Mask: net.CIDRMask(64, 128)}).String()
}

// Forwarded reports whether a request carries a reverse proxy's
// forwarding headers.
func Forwarded(r *http.Request) bool {
	return r.Header.Get("X-Forwarded-For") != "" || r.Header.Get("Forwarded") != "" || r.Header.Get("X-Forwarded-Proto") != ""
}

// ProxyWarning explains, for administrators, why per-client limits and
// audit addresses are wrong on a request that came through a reverse
// proxy Core does not trust; it is empty when nothing is wrong. Clients
// can write these headers, so it only ever warns.
func ProxyWarning(r *http.Request) string {
	if r == nil || !Forwarded(r) {
		return ""
	}
	peer := net.ParseIP(peerAddress(r))
	if peer != nil && TrustedProxy(normalIP(peer)) {
		return ""
	}
	if !HasTrustedProxies() {
		return "Core is behind a reverse proxy but trusts none: every sign-in looks like it comes from " + peerAddress(r) +
			", so sign-in rate limits are shared by everyone and the audit trail records the proxy. List the proxy under trusted proxies (or set TRUSTED_PROXIES)."
	}
	return "This request came through a reverse proxy at " + peerAddress(r) + " that is not a trusted proxy: add its address or range to the trusted proxies."
}
