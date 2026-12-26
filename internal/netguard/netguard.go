// Package netguard classifies network addresses (cloud metadata, private,
// local, loopback) and has the dialers that refuse them, for connections
// Core makes on someone's behalf. It needs nothing beyond the standard
// library, so small programs such as the CLI can use it without the
// probes' database and broker drivers.
package netguard

import (
	"errors"
	"net"
	"net/netip"
	"syscall"
	"time"
)

// The errors a guarded dialer refuses a connection with.
var (
	ErrMetadata   = errors.New("cloud metadata address blocked")
	ErrPrivate    = errors.New("private network address blocked")
	ErrNotPrivate = errors.New("only private network addresses may be reached for a local AI provider")
	ErrLinkLocal  = errors.New("link-local address blocked")
)

// metadataAddrs are the cloud instance metadata endpoints (AWS, GCP, Azure,
// OpenStack and DigitalOcean share 169.254.169.254; Alibaba Cloud's; Azure's
// wire server; Oracle Cloud's). A check reaches them only when its monitor
// allows it.
var metadataAddrs = []netip.Addr{
	netip.MustParseAddr("169.254.169.254"),
	netip.MustParseAddr("100.100.100.200"),
	netip.MustParseAddr("168.63.129.16"),
	netip.MustParseAddr("192.0.0.192"),
}

// metadataV6 is where AWS has its services for instances over IPv6: the
// metadata at ::254, and others next to it that also hand out credentials.
var metadataV6 = netip.MustParsePrefix("fd00:ec2::/32")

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
	ip = ip.Unmap().WithZone("")
	if v4, ok := embeddedV4(ip); ok {
		ip = v4
	}
	if metadataV6.Contains(ip) {
		return true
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

// IsLinkLocal says whether ip is on this machine's own link, also when
// written as an IPv4-mapped, NAT64 or 6to4 address. Clouds have more
// services for their machines there than the metadata one.
func IsLinkLocal(ip netip.Addr) bool {
	ip = ip.Unmap()
	if v4, ok := embeddedV4(ip); ok {
		ip = v4
	}
	return ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast()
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

// GuardedDialer is a dialer for requests Core makes on someone's behalf,
// such as a plugin's: every connection is checked against the address it
// actually connects to, after name resolution. Cloud metadata addresses
// are always refused; private, loopback, link-local and carrier-grade NAT
// addresses only unless allowPrivate (an address an administrator typed).
func GuardedDialer(allowPrivate bool, timeout time.Duration) *net.Dialer {
	return checkedDialer(timeout, func(ip netip.Addr) error {
		switch {
		case IsMetadata(ip):
			return ErrMetadata
		case !allowPrivate && IsPrivate(ip):
			return ErrPrivate
		}
		return nil
	})
}

// CloudDialer is GuardedDialer for a cloud's public services, which are
// never link-local: those addresses are refused even with allowPrivate.
func CloudDialer(allowPrivate bool, timeout time.Duration) *net.Dialer {
	return checkedDialer(timeout, func(ip netip.Addr) error { return CheckCloud(ip, allowPrivate) })
}

// CheckCloud is what CloudDialer asks about an address.
func CheckCloud(ip netip.Addr, allowPrivate bool) error {
	switch {
	case IsMetadata(ip):
		return ErrMetadata
	case IsLinkLocal(ip):
		return ErrLinkLocal
	case !allowPrivate && IsPrivate(ip):
		return ErrPrivate
	}
	return nil
}

func checkedDialer(timeout time.Duration, check func(netip.Addr) error) *net.Dialer {
	return Guard(&net.Dialer{Timeout: timeout, Control: func(network, address string, _ syscall.RawConn) error {
		host, _, err := net.SplitHostPort(address)
		if err != nil {
			return err
		}
		ip, err := netip.ParseAddr(host)
		if err != nil {
			return err
		}
		return check(ip)
	}})
}

// PrivateOnlyDialer dials private and loopback addresses only, never
// link-local or metadata ones: for calls the AI policy allowed because
// they stay on the private network, checked against the address actually
// dialled.
func PrivateOnlyDialer(timeout time.Duration) *net.Dialer {
	return Guard(&net.Dialer{Timeout: timeout, Control: func(network, address string, _ syscall.RawConn) error {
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
			return ErrNotPrivate
		}
		return nil
	}})
}
