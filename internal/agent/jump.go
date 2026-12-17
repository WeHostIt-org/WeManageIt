package agent

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"time"

	"wemanageit/internal/probe"
	"wemanageit/internal/terminal"
)

// JumpMode is the terminal mode of a jump: a byte connection from this
// server to a host on its network, for Remote Access connections that use
// this server as their bastion.
const JumpMode = "jump"

// jumpResolver resolves jump hosts; tests replace it.
var jumpResolver = func(ctx context.Context, host string) ([]netip.Addr, error) {
	return net.DefaultResolver.LookupNetIP(ctx, "ip", host)
}

// jumpDial connects to an address the guard allowed; tests replace it.
var jumpDial = func(ctx context.Context, address string) (net.Conn, error) {
	d := net.Dialer{Timeout: 15 * time.Second}
	return d.DialContext(ctx, "tcp", address)
}

// ParseJumpNetworks reads -jump-networks: comma-separated networks in CIDR
// form, or single addresses.
func ParseJumpNetworks(s string) ([]netip.Prefix, error) {
	var out []netip.Prefix
	for _, part := range strings.Split(s, ",") {
		if part = strings.TrimSpace(part); part == "" {
			continue
		}
		if !strings.Contains(part, "/") {
			a, err := netip.ParseAddr(part)
			if err != nil {
				return nil, fmt.Errorf("%q is not a network or address", part)
			}
			out = append(out, netip.PrefixFrom(a.Unmap(), a.Unmap().BitLen()))
			continue
		}
		p, err := netip.ParsePrefix(part)
		if err != nil {
			return nil, fmt.Errorf("%q is not a network or address", part)
		}
		out = append(out, p.Masked())
	}
	return out, nil
}

// jumpSelf lists this server's own addresses, read when a jump is opened:
// every interface address and the gateways of its Docker bridge networks.
// Tests replace it.
var jumpSelf = func(ctx context.Context, c *Client) []netip.Addr {
	var out []netip.Addr
	addrs, _ := net.InterfaceAddrs()
	for _, a := range addrs {
		if ipnet, ok := a.(*net.IPNet); ok {
			if ip, ok := netip.AddrFromSlice(ipnet.IP); ok {
				out = append(out, ip.Unmap())
			}
		}
	}
	return append(out, c.dockerGateways(ctx)...)
}

// dockerGateways are the gateway addresses of this server's Docker
// networks, which are this server as seen from a container.
func (c *Client) dockerGateways(ctx context.Context) []netip.Addr {
	if c.docker == nil || c.config.Kubernetes {
		return nil
	}
	var list []struct {
		IPAM struct{ Config []struct{ Gateway string } }
	}
	if c.dockerJSON(ctx, "GET", "/networks", nil, &list) != nil {
		return nil
	}
	var out []netip.Addr
	for _, n := range list {
		for _, cfg := range n.IPAM.Config {
			if ip, err := netip.ParseAddr(cfg.Gateway); err == nil {
				out = append(out, ip.Unmap())
			}
		}
	}
	return out
}

// v4InV6 are the IPv6 forms that carry an IPv4 address in their last 32
// bits and are refused whole: IPv4-compatible (::/96) and IPv4-translated
// (::ffff:0:0:0/96).
var v4InV6 = []netip.Prefix{netip.MustParsePrefix("::/96"), netip.MustParsePrefix("::ffff:0:0:0/96")}

// cgnat is carrier-grade NAT space, private like RFC 1918 networks.
var cgnat = netip.MustParsePrefix("100.64.0.0/10")

// jumpAllowed checks one resolved address against the agent's own rules:
// never this machine (loopback, unspecified, "this network", its own
// addresses), link-local, multicast or a cloud metadata endpoint; only
// -jump-networks when set, and only private addresses when not.
func (c *Client) jumpAllowed(ip netip.Addr, self []netip.Addr) error {
	ip = ip.WithZone("").Unmap()
	switch {
	case probe.IsLocal(ip) || probe.IsLoopback(ip) || slices.Contains(self, ip):
		return errors.New("A jump never reaches this server itself or a link-local address; open a Server terminal instead")
	case probe.IsMetadata(ip):
		return errors.New("A jump never reaches a cloud metadata address")
	case ip.IsMulticast():
		return errors.New("A jump never reaches a multicast address")
	case ip.Is6() && (v4InV6[0].Contains(ip) || v4InV6[1].Contains(ip)):
		return errors.New("A jump never reaches an IPv4-compatible or IPv4-translated IPv6 address; use the IPv4 address")
	}
	if len(c.config.JumpNetworks) == 0 {
		if !ip.IsPrivate() && !cgnat.Contains(ip) {
			return errors.New("This server's agent allows jumps only to private addresses unless its -jump-networks names others")
		}
		return nil
	}
	for _, p := range c.config.JumpNetworks {
		if p.Contains(ip) {
			return nil
		}
	}
	return errors.New("This server's agent allows jumps only to its -jump-networks")
}

// openJump resolves the host here, checks every address it resolves to and
// connects to the first allowed one by address, so a name that resolves
// differently later cannot slip past the check.
func (c *Client) openJump(ctx context.Context, spec terminal.Spec) (terminal.Session, error) {
	if !c.config.Jump {
		return nil, errors.New("Jumps are disabled on this server. Restart the agent with -jump to use it as a bastion.")
	}
	ports := c.config.JumpPorts
	if len(ports) == 0 {
		ports = []int{22}
	}
	if !slices.Contains(ports, spec.Port) {
		return nil, errors.New("This server's agent allows jumps only to its -jump-ports")
	}
	host := strings.TrimSuffix(strings.Trim(strings.TrimSpace(spec.Host), "[]"), ".")
	if host == "" || len(host) > 253 || strings.ContainsAny(host, " /@?#\\%") {
		return nil, errors.New("Invalid jump host")
	}
	var addrs []netip.Addr
	if ip, err := netip.ParseAddr(host); err == nil {
		addrs = []netip.Addr{ip}
	} else {
		rctx, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		if addrs, err = jumpResolver(rctx, host); err != nil || len(addrs) == 0 {
			return nil, errors.New("Could not resolve " + host + " from this server")
		}
	}
	self := jumpSelf(ctx, c)
	var refused, last error
	for _, ip := range addrs {
		if err := c.jumpAllowed(ip, self); err != nil {
			refused = err
			continue
		}
		conn, err := jumpDial(ctx, net.JoinHostPort(ip.Unmap().String(), strconv.Itoa(spec.Port)))
		if err == nil {
			return jumpConn{conn}, nil
		}
		last = err
	}
	if last != nil {
		return nil, errors.New("Could not reach " + host + " from this server: " + last.Error())
	}
	return nil, refused
}

// jumpConn is a jump as a terminal session.
type jumpConn struct{ net.Conn }

func (j jumpConn) Resize(int, int) error { return nil }
func (j jumpConn) ExitCode() int         { return 0 }
