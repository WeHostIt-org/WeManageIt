// Package guard is the outbound connection guard for observability: data
// sources, scrape targets, the optional telemetry engines and Grafana
// imports. Every connection is checked against the address it actually
// dials, after name resolution, so a name that resolves differently later
// cannot slip past (DNS rebinding). Cloud metadata addresses are always
// refused; private, loopback, link-local and shared addresses only when
// the caller allows them; and a redirect never goes from a public address
// to a private one.
package guard

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"strings"
	"sync"
	"syscall"
	"time"

	"wemanageit/internal/netguard"
	"wemanageit/internal/probe"
)

// Options say what a connection may reach.
type Options struct {
	// AllowPrivate lets connections reach private and loopback addresses
	// (an administrator's choice per data source, audited).
	AllowPrivate bool
	Timeout      time.Duration // whole request; default 30 s
	MaxRedirects int           // default 3
}

// Errors returned for refused addresses.
var (
	ErrMetadata        = errors.New("cloud metadata addresses are never reachable")
	ErrPrivate         = errors.New("private network addresses are not allowed for this connection; an administrator can allow them")
	ErrPrivateRedirect = errors.New("a redirect from a public address to a private one was blocked")
)

type state struct {
	opts       Options
	mu         sync.Mutex
	dialed     bool
	public     bool
	redirected bool
}

// Check reports whether ip may be reached under opts.
func Check(ip netip.Addr, opts Options) error {
	ip = ip.Unmap()
	if probe.IsMetadata(ip) {
		return ErrMetadata
	}
	if probe.IsPrivate(ip) && !opts.AllowPrivate {
		return ErrPrivate
	}
	return nil
}

func (s *state) check(ip netip.Addr) error {
	if err := Check(ip, s.opts); err != nil {
		return err
	}
	ip = ip.Unmap()
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.redirected && s.dialed && s.public && probe.IsPrivate(ip) {
		return ErrPrivateRedirect
	}
	if !s.dialed {
		s.dialed, s.public = true, !probe.IsPrivate(ip)
	}
	return nil
}

func (s *state) control(_, address string, _ syscall.RawConn) error {
	host, _, err := net.SplitHostPort(address)
	if err != nil {
		return err
	}
	ip, err := netip.ParseAddr(host)
	if err != nil {
		return err
	}
	return s.check(ip)
}

// Dialer returns a dialer whose connections are checked.
func Dialer(opts Options) *net.Dialer {
	s := &state{opts: opts}
	return netguard.Guard(&net.Dialer{Timeout: 10 * time.Second, Control: s.control})
}

// DialContext is a guarded dial function, for database drivers.
func DialContext(opts Options) func(ctx context.Context, network, addr string) (net.Conn, error) {
	d := Dialer(opts)
	return d.DialContext
}

// Client returns an HTTP client for one logical use: guarded dials, no
// proxy, limited redirects re-checked as they connect.
func Client(opts Options) *http.Client {
	if opts.Timeout <= 0 {
		opts.Timeout = 30 * time.Second
	}
	if opts.MaxRedirects <= 0 {
		opts.MaxRedirects = 3
	}
	s := &state{opts: opts}
	dialer := netguard.Guard(&net.Dialer{Timeout: 10 * time.Second, Control: s.control})
	transport := &http.Transport{
		Proxy:                  nil,
		DialContext:            dialer.DialContext,
		TLSHandshakeTimeout:    10 * time.Second,
		ResponseHeaderTimeout:  opts.Timeout,
		MaxResponseHeaderBytes: 64 << 10,
		MaxIdleConns:           4,
		IdleConnTimeout:        30 * time.Second,
	}
	return &http.Client{Transport: transport, Timeout: opts.Timeout, CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if len(via) > opts.MaxRedirects {
			return fmt.Errorf("more than %d redirects", opts.MaxRedirects)
		}
		if req.URL.Scheme != "http" && req.URL.Scheme != "https" {
			return errors.New("redirected away from http")
		}
		// Credentials are not forwarded to another host.
		if len(via) > 0 && !strings.EqualFold(req.URL.Host, via[0].URL.Host) {
			req.Header.Del("Authorization")
			req.Header.Del("Cookie")
		}
		s.mu.Lock()
		s.redirected = true
		s.mu.Unlock()
		if ip, err := netip.ParseAddr(strings.Trim(req.URL.Hostname(), "[]")); err == nil {
			return s.check(ip)
		}
		return nil
	}}
}

// ValidURL checks a configured URL's shape (http or https, a host, no user
// information) before it is stored.
func ValidURL(raw string) error {
	if raw == "" {
		return errors.New("URL is required")
	}
	u, err := parseURL(raw)
	if err != nil {
		return err
	}
	if u.scheme != "http" && u.scheme != "https" {
		return errors.New("URL must start with http:// or https://")
	}
	if u.host == "" {
		return errors.New("URL needs a host")
	}
	if u.user {
		return errors.New("put credentials in the credential fields, not in the URL")
	}
	if ip, err := netip.ParseAddr(strings.Trim(u.hostname, "[]")); err == nil && probe.IsMetadata(ip) {
		return ErrMetadata
	}
	return nil
}

// ReadLimited reads at most max bytes, failing beyond.
func ReadLimited(r io.Reader, max int64) ([]byte, error) {
	b, err := io.ReadAll(io.LimitReader(r, max+1))
	if err != nil {
		return nil, err
	}
	if int64(len(b)) > max {
		return nil, fmt.Errorf("response larger than %d bytes", max)
	}
	return b, nil
}

// Scrub removes user information and secret-looking query values from a
// URL or error text before it is shown or logged.
func Scrub(s string) string {
	out := userinfo.ReplaceAllString(s, "$1://***@")
	return secretQuery.ReplaceAllString(out, "$1=***")
}
