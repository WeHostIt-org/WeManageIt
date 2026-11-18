// Package lanaddr says which addresses belong to a private network, for
// File Sharing's LAN connectors: Core checks what an administrator enters,
// and the agent checks again whatever Core sends.
package lanaddr

import "net/netip"

// Private reports whether a is a private unicast address: RFC 1918, or
// IPv6 unique local. Loopback, link-local, CGNAT, unspecified, multicast
// and public addresses are not.
func Private(a netip.Addr) bool {
	a = a.Unmap()
	if !a.IsValid() || a.IsUnspecified() || a.IsLoopback() || a.IsLinkLocalUnicast() || a.IsMulticast() {
		return false
	}
	return a.IsPrivate()
}

// ranges are the private networks a client network must fall within.
var ranges = []netip.Prefix{
	netip.MustParsePrefix("10.0.0.0/8"), netip.MustParsePrefix("172.16.0.0/12"),
	netip.MustParsePrefix("192.168.0.0/16"), netip.MustParsePrefix("fc00::/7"),
}

// PrivatePrefix reports whether p lies within one private range (so every
// address in it is private, and it is no wider than that range).
func PrivatePrefix(p netip.Prefix) bool {
	p = p.Masked()
	if !p.IsValid() {
		return false
	}
	for _, r := range ranges {
		if p.Addr().Is4() == r.Addr().Is4() && p.Bits() >= r.Bits() && r.Contains(p.Addr()) {
			return true
		}
	}
	return false
}
