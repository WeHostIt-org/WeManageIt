// Package intrusion holds what Fail2ban and CrowdSec share when they block
// and unblock addresses: the protected addresses a ban never reaches (the
// Never Ban list, WeManageIt's own address and the requester's), the
// approval policy for Ban and Unban requests, and how addresses kept in
// history are truncated once they are old.
package intrusion

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"net/url"
	"strings"
	"time"
)

// ErrStale is a Never Ban list change made on an older version.
var ErrStale = errors.New("The Never Ban list changed since you opened it; reload and try again")

// ParsePrefix reads an address or a range.
func ParsePrefix(s string) (netip.Prefix, error) {
	s = strings.TrimSpace(s)
	if strings.Contains(s, "/") {
		p, err := netip.ParsePrefix(s)
		return p.Masked(), err
	}
	a, err := netip.ParseAddr(s)
	if err != nil {
		return netip.Prefix{}, err
	}
	a = a.Unmap()
	return netip.PrefixFrom(a, a.BitLen()), nil
}

// Covers reports whether one of ranges holds a.
func Covers(ranges []netip.Prefix, a netip.Addr) bool {
	a = a.Unmap()
	for _, p := range ranges {
		if p.Contains(a) {
			return true
		}
	}
	return false
}

// Overlaps reports whether a range shares any address with one of ranges:
// banning it would ban a protected address.
func Overlaps(ranges []netip.Prefix, p netip.Prefix) bool {
	p = p.Masked()
	if p.Addr().Is4In6() {
		p = netip.PrefixFrom(p.Addr().Unmap(), max(p.Bits()-96, 0))
	}
	for _, r := range ranges {
		if r.Overlaps(p) {
			return true
		}
	}
	return false
}

// Protected are the ranges never banned: the Never Ban list, the
// requester's address (client, when known) and WeManageIt's own, from its
// public URL (resolved when it is a name).
func Protected(ctx context.Context, never []string, client, publicURL string) []netip.Prefix {
	var out []netip.Prefix
	for _, p := range never {
		if pr, err := ParsePrefix(p); err == nil {
			out = append(out, pr)
		}
	}
	if client != "" {
		if pr, err := ParsePrefix(client); err == nil {
			out = append(out, pr)
		}
	}
	if publicURL != "" {
		if u, err := url.Parse(publicURL); err == nil && u.Hostname() != "" {
			if a, err := netip.ParseAddr(u.Hostname()); err == nil {
				out = append(out, netip.PrefixFrom(a.Unmap(), a.Unmap().BitLen()))
			} else {
				ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
				ips, _ := net.DefaultResolver.LookupNetIP(ctx, "ip", u.Hostname())
				cancel()
				for _, a := range ips {
					out = append(out, netip.PrefixFrom(a.Unmap(), a.Unmap().BitLen()))
				}
			}
		}
	}
	return out
}

// ApprovalPolicy is which requests wait for an approval: none, unban
// (only unbanning) or all; answered in Workspace (the default workspace
// when empty) by an administrator or operator, of Groups when set, and not
// the requester with NoSelfApproval. An approval waits ExpiresHours.
type ApprovalPolicy struct {
	Mode           string   `json:"mode"`
	Workspace      string   `json:"workspace"`
	Groups         []string `json:"groups"`
	NoSelfApproval bool     `json:"noSelfApproval"`
	ExpiresHours   int      `json:"expiresHours"`
}

// Needs reports whether the policy holds a request to op (ban or unban).
func (p ApprovalPolicy) Needs(op string) bool {
	return p.Mode == "all" || p.Mode == "unban" && op == "unban"
}

// FullDays is how long history keeps full addresses; after that they are
// kept truncated (the owner's privacy rule for stored addresses).
const FullDays = 30

// Truncate shortens an address or range to its network: an IPv4 address
// to its /24, an IPv6 one to its /48. Ranges already that wide stay as
// they are; anything else that is not an address is returned unchanged.
func Truncate(s string) string {
	p, err := ParsePrefix(s)
	if err != nil {
		return s
	}
	bits := 24
	if p.Addr().Is6() {
		bits = 48
	}
	if p.Bits() <= bits {
		return p.String()
	}
	q, err := p.Addr().Prefix(bits)
	if err != nil {
		return s
	}
	return q.String()
}
