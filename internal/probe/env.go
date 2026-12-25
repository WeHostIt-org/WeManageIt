package probe

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"net"
	"strconv"
	"strings"
	"time"

	"wemanageit/internal/netguard"
)

// Env is what a check may use from the process running it.
type Env struct {
	// Dial replaces net.Dialer.DialContext (tests, agents' bound
	// interfaces). Network is already narrowed to tcp4/tcp6/udp4/udp6 by
	// the IP family.
	Dial func(ctx context.Context, network, address string) (net.Conn, error)
	// Resolver is used for host lookups; nil is net.DefaultResolver.
	Resolver *net.Resolver
	// Roots replaces the system roots (tests).
	Roots *x509.CertPool
	// Deno is the deno executable for GameDig; empty disables it.
	Deno string
	// GameDig is the directory holding the bundled GameDig module.
	GameDig string
	// Chromium is a local Chromium/Chrome executable for real-browser
	// checks; RemoteBrowser on the spec overrides it.
	Chromium string
	// Docker inspects a container (name or ID) on the monitor's engine and
	// returns its state and health. The uptime module resolves the engine
	// (an environment, an agent or a socket proxy).
	Docker func(ctx context.Context, container string) (ContainerState, error)
	// Resource checks a WeManageIt resource (stack, server, Kubernetes
	// workload, Swarm service); the uptime module wires it.
	Resource func(ctx context.Context, s *Spec) Result
	// Globalping is the Globalping API base (https://api.globalping.io).
	Globalping string
	// Exec runs a local command (agent-only checks); nil disables them.
	Exec func(ctx context.Context, name string, args ...string) ([]byte, error)
	// Now replaces time.Now in tests.
	Now func() time.Time
}

// ContainerState is a container's state as Docker reports it.
type ContainerState struct {
	Exists       bool
	State        string // running, exited, restarting, paused, dead, created
	Health       string // healthy, unhealthy, starting, "" without a health check
	ExitCode     int
	RestartCount int
	StartedAt    time.Time
}

func (e *Env) now() time.Time {
	if e != nil && e.Now != nil {
		return e.Now()
	}
	return time.Now()
}

// network narrows tcp/udp to the spec's IP family.
func (s *Spec) network(base string) string {
	switch s.IPFamily {
	case "4":
		return base + "4"
	case "6":
		return base + "6"
	}
	return base
}

// dial connects to address directly (proxies are HTTP-only), as ctx's guard
// allows.
func (e *Env) dial(ctx context.Context, network, address string) (net.Conn, error) {
	g := guardOf(ctx)
	if e != nil && e.Dial != nil {
		c, err := e.Dial(ctx, network, address)
		if err != nil {
			return nil, err
		}
		return g.checkConn(c)
	}
	d := netguard.Guard(&net.Dialer{Control: g.control})
	if e != nil && e.Resolver != nil {
		d.Resolver = e.Resolver
	}
	return d.DialContext(ctx, network, address)
}

// roots are the CAs to trust: nil is the system's.
func (e *Env) roots() *x509.CertPool {
	if e != nil {
		return e.Roots
	}
	return nil
}

func (e *Env) resolver() *net.Resolver {
	if e != nil && e.Resolver != nil {
		return e.Resolver
	}
	return net.DefaultResolver
}

// hostPort joins the spec's host and port, or a default port.
func (s *Spec) hostPort(defaultPort int) string {
	port := s.Port
	if port == 0 {
		port = defaultPort
	}
	return net.JoinHostPort(strings.Trim(s.Hostname, "[]"), strconv.Itoa(port))
}

// tlsConfig is the client TLS configuration for serverName: the monitor's
// CA and client certificate, and verification unless ignored.
func (s *Spec) tlsConfig(e *Env, serverName string) (*tls.Config, error) {
	c := &tls.Config{ServerName: serverName, MinVersion: tls.VersionTLS10, InsecureSkipVerify: s.IgnoreTLS}
	if e != nil && e.Roots != nil {
		c.RootCAs = e.Roots
	}
	if a := s.Auth; a != nil {
		if strings.TrimSpace(a.TLSCA) != "" {
			pool := x509.NewCertPool()
			if !pool.AppendCertsFromPEM([]byte(a.TLSCA)) {
				return nil, errors.New("the CA is not a PEM certificate")
			}
			c.RootCAs = pool
		}
		if strings.TrimSpace(a.TLSCert) != "" || strings.TrimSpace(a.TLSKey) != "" {
			pair, err := tls.X509KeyPair([]byte(a.TLSCert), []byte(a.TLSKey))
			if err != nil {
				return nil, fmt.Errorf("client certificate: %v", err)
			}
			c.Certificates = []tls.Certificate{pair}
		}
	}
	return c, nil
}

// certOf describes the chain of a finished handshake. Verification is
// repeated against the configured roots even when the check ignored TLS
// errors, so the monitor still shows whether the certificate is valid.
func certOf(cs *tls.ConnectionState, cfg *tls.Config, name string) *Cert {
	if cs == nil || len(cs.PeerCertificates) == 0 {
		return nil
	}
	leaf := cs.PeerCertificates[0]
	c := &Cert{Subject: leaf.Subject.CommonName, Issuer: leaf.Issuer.CommonName, Names: leaf.DNSNames,
		NotBefore: leaf.NotBefore, NotAfter: leaf.NotAfter, ChainNotAfter: leaf.NotAfter}
	if c.Subject == "" {
		c.Subject = leaf.Subject.String()
	}
	inter := x509.NewCertPool()
	for _, p := range cs.PeerCertificates[1:] {
		inter.AddCert(p)
		if p.NotAfter.Before(c.ChainNotAfter) {
			c.ChainNotAfter = p.NotAfter
		}
	}
	opts := x509.VerifyOptions{DNSName: name, Intermediates: inter}
	if cfg != nil {
		opts.Roots = cfg.RootCAs
	}
	if _, err := leaf.Verify(opts); err != nil {
		c.Error = err.Error()
	} else {
		c.Valid = true
	}
	return c
}

// compare applies a Kuma operator to a found value. Numbers compare as
// numbers when both sides parse.
func compare(found, op, want string) (bool, error) {
	f, ferr := strconv.ParseFloat(strings.TrimSpace(found), 64)
	w, werr := strconv.ParseFloat(strings.TrimSpace(want), 64)
	numeric := ferr == nil && werr == nil
	switch op {
	case "", "==", "equals":
		if numeric {
			return f == w, nil
		}
		return found == want, nil
	case "!=", "not_equals":
		if numeric {
			return f != w, nil
		}
		return found != want, nil
	case "contains":
		return strings.Contains(found, want), nil
	case "not_contains":
		return !strings.Contains(found, want), nil
	case "starts_with":
		return strings.HasPrefix(found, want), nil
	case "not_starts_with":
		return !strings.HasPrefix(found, want), nil
	case "ends_with":
		return strings.HasSuffix(found, want), nil
	case "not_ends_with":
		return !strings.HasSuffix(found, want), nil
	case "<", ">", "<=", ">=":
		if !numeric {
			return false, fmt.Errorf("%q and %q are not both numbers", found, want)
		}
		switch op {
		case "<":
			return f < w, nil
		case ">":
			return f > w, nil
		case "<=":
			return f <= w, nil
		}
		return f >= w, nil
	}
	return false, fmt.Errorf("unknown operator %q", op)
}

// Operators lists the comparison operators.
var Operators = []string{"==", "!=", "<", "<=", ">", ">=", "contains", "not_contains", "starts_with", "not_starts_with", "ends_with", "not_ends_with"}

// matchConditions evaluates conditions over found values: a condition holds
// when any found value satisfies it. Conditions join left to right with and
// or or.
func matchConditions(conds []Condition, values map[string][]string) (bool, error) {
	if len(conds) == 0 {
		return true, nil
	}
	result := false
	for i, c := range conds {
		op := c.Operator
		held := false
		for _, v := range values[c.Variable] {
			okv, err := compare(v, op, c.Value)
			if err != nil {
				return false, err
			}
			if okv {
				held = true
				break
			}
		}
		if i == 0 {
			result = held
		} else if c.Or {
			result = result || held
		} else {
			result = result && held
		}
	}
	return result, nil
}
