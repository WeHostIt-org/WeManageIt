package probe

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"time"

	"golang.org/x/net/proxy"
)

// httpProxyURL is the proxy URL for an http or https proxy, credentials
// included, or nil for none or a SOCKS proxy.
func httpProxyURL(p *Proxy) *url.URL {
	if p == nil || (p.Protocol != "http" && p.Protocol != "https") {
		return nil
	}
	u := &url.URL{Scheme: p.Protocol, Host: net.JoinHostPort(p.Host, strconv.Itoa(p.Port))}
	if p.Username != "" || p.Password != "" {
		u.User = url.UserPassword(p.Username, p.Password)
	}
	return u
}

// httpDialer is the transport's dial function: direct, or through a SOCKS
// proxy. HTTP proxies are handled by the transport and dial the proxy
// directly. Direct connections are checked by g; a proxy's own connection
// only for metadata addresses, since the proxy and not this dial reaches
// the target.
func httpDialer(s *Spec, env *Env, g *dialGuard) func(ctx context.Context, network, addr string) (net.Conn, error) {
	dg := g
	if s.Proxy != nil {
		dg = &dialGuard{allowMetadata: g.allowMetadata}
	}
	direct := func(ctx context.Context, _, addr string) (net.Conn, error) {
		return env.dial(withGuard(ctx, dg), s.network("tcp"), addr)
	}
	p := s.Proxy
	if p == nil {
		return direct
	}
	proxyAddr := net.JoinHostPort(p.Host, strconv.Itoa(p.Port))
	switch p.Protocol {
	case "socks5", "socks5h":
		var auth *proxy.Auth
		if p.Username != "" || p.Password != "" {
			auth = &proxy.Auth{User: p.Username, Password: p.Password}
		}
		remote := p.Protocol == "socks5h"
		return func(ctx context.Context, _, addr string) (net.Conn, error) {
			d, err := proxy.SOCKS5("tcp", proxyAddr, auth, proxyCtxDialer(direct))
			if err != nil {
				return nil, err
			}
			if !remote {
				if addr, err = proxyResolveAddr(ctx, s, env, addr); err != nil {
					return nil, err
				}
			}
			c, err := d.(proxy.ContextDialer).DialContext(ctx, "tcp", addr)
			if err != nil {
				return nil, fmt.Errorf("SOCKS proxy: %w", err)
			}
			return c, nil
		}
	case "socks4":
		return func(ctx context.Context, _, addr string) (net.Conn, error) {
			return socks4Dial(ctx, s, env, proxyAddr, p.Username, addr, direct)
		}
	}
	return direct
}

// proxyCtxDialer adapts a dial function to proxy.Dialer and proxy.ContextDialer.
type proxyCtxDialer func(ctx context.Context, network, addr string) (net.Conn, error)

func (d proxyCtxDialer) Dial(network, addr string) (net.Conn, error) {
	return d(context.Background(), network, addr)
}

func (d proxyCtxDialer) DialContext(ctx context.Context, network, addr string) (net.Conn, error) {
	return d(ctx, network, addr)
}

// proxyResolveAddr resolves addr's host locally in the spec's IP family.
func proxyResolveAddr(ctx context.Context, s *Spec, env *Env, addr string) (string, error) {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return "", err
	}
	if _, err := netip.ParseAddr(host); err == nil {
		return addr, nil
	}
	ip, err := proxyLookup(ctx, s, env, host, false)
	if err != nil {
		return "", err
	}
	return net.JoinHostPort(ip.String(), port), nil
}

// proxyLookup resolves host to one address of the spec's IP family, or to an
// IPv4 address when v4 is set.
func proxyLookup(ctx context.Context, s *Spec, env *Env, host string, v4 bool) (netip.Addr, error) {
	network := "ip"
	switch {
	case v4 || s.IPFamily == "4":
		network = "ip4"
	case s.IPFamily == "6":
		network = "ip6"
	}
	ips, err := env.resolver().LookupNetIP(ctx, network, host)
	if err != nil {
		return netip.Addr{}, err
	}
	if len(ips) == 0 {
		return netip.Addr{}, fmt.Errorf("no address for %s", host)
	}
	return ips[0].Unmap(), nil
}

// socks4Dial connects to addr through a SOCKS4 proxy, resolving the host
// locally and falling back to SOCKS4a (resolution by the proxy) when that
// fails.
func socks4Dial(ctx context.Context, s *Spec, env *Env, proxyAddr, user, addr string,
	direct func(context.Context, string, string) (net.Conn, error)) (net.Conn, error) {
	host, portStr, err := net.SplitHostPort(addr)
	if err != nil {
		return nil, err
	}
	port, err := strconv.Atoi(portStr)
	if err != nil || port <= 0 || port > 65535 {
		return nil, fmt.Errorf("bad port %q", portStr)
	}
	req := []byte{4, 1, 0, 0}
	binary.BigEndian.PutUint16(req[2:], uint16(port))
	var domain string
	ip, err := netip.ParseAddr(host)
	if err != nil {
		if ip, err = proxyLookup(ctx, s, env, host, true); err != nil {
			domain = host
		}
	}
	if domain == "" && !ip.Is4() {
		return nil, errors.New("SOCKS4 proxies only reach IPv4 addresses")
	}
	if domain != "" {
		req = append(req, 0, 0, 0, 1)
	} else {
		a := ip.As4()
		req = append(req, a[:]...)
	}
	req = append(req, user...)
	req = append(req, 0)
	if domain != "" {
		req = append(req, domain...)
		req = append(req, 0)
	}
	c, err := direct(ctx, "tcp", proxyAddr)
	if err != nil {
		return nil, err
	}
	if d, ok := ctx.Deadline(); ok {
		_ = c.SetDeadline(d)
	}
	resp := make([]byte, 8)
	if _, err = c.Write(req); err == nil {
		_, err = io.ReadFull(c, resp)
	}
	if err != nil {
		c.Close()
		return nil, fmt.Errorf("SOCKS proxy: %w", err)
	}
	if resp[1] != 0x5a {
		c.Close()
		return nil, fmt.Errorf("SOCKS proxy refused the connection (code %d)", resp[1])
	}
	_ = c.SetDeadline(time.Time{})
	return c, nil
}

// httpProxyFunc is the transport's Proxy setting for the spec.
func httpProxyFunc(s *Spec) func(*http.Request) (*url.URL, error) {
	if u := httpProxyURL(s.Proxy); u != nil {
		return http.ProxyURL(u)
	}
	return nil
}
