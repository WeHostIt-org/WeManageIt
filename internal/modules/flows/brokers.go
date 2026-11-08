package flows

import (
	"context"
	"crypto/tls"
	"fmt"
	"net"
	"slices"
	"strconv"
	"strings"
	"time"

	"wemanageit/internal/modules/credentials"
)

// Shared parts of the nodes that speak a service's own protocol rather
// than HTTP: Redis, MongoDB, Oracle Database, Kafka, RabbitMQ and MQTT,
// and their triggers. Each takes a Connection Resource in its credential
// slot, dials through the probe guard (egressDialer: cloud metadata never,
// private networks only for a resource an administrator saved or a host
// in the Flow settings' private hosts), and hides the resource's secrets
// in errors.

// protocolTypes are the node types that reach a service outside
// WeManageIt with its own protocol: an evaluation never runs them.
var protocolTypes = map[string]bool{}

// protoRes is an opened Connection Resource of a protocol node.
type protoRes struct {
	credentials.Resource
	c       *NodeCall
	secrets []string
}

// openProto opens the node's resource in its credential slot.
func (c *NodeCall) openProto(ctx context.Context, kinds ...string) (*protoRes, error) {
	res, _, err := c.Resource(ctx, "credential", kinds...)
	if err != nil {
		return nil, err
	}
	p := &protoRes{Resource: res, c: c, secrets: resourceSecrets(res.Values)}
	for _, k := range []string{"connectionString", "saslPassword"} {
		if s := p.text(k); s != "" {
			p.secrets = append(p.secrets, s)
			c.r.addSecret(s)
		}
	}
	return p, nil
}

// text, number and flag read the resource's fields.
func (p *protoRes) text(k string) string {
	s, _ := p.Values[k].(string)
	return strings.TrimSpace(s)
}

func (p *protoRes) number(k string, def int) int {
	if f, ok := num(p.Values[k]); ok {
		return int(f)
	}
	return def
}

func (p *protoRes) flag(k string) bool { return p.Values[k] == true }

// address is the resource's host and port, checked.
func (p *protoRes) address(defPort int) (string, int, error) {
	host := p.text("host")
	if host == "" {
		return "", 0, fmt.Errorf("resource %s names no host", p.Name)
	}
	port := p.number("port", defPort)
	if port < 1 || port > 65535 {
		return "", 0, fmt.Errorf("resource %s: port %d is not between 1 and 65535", p.Name, port)
	}
	return host, port, nil
}

// dial dials host through the probe guard, for the resource.
func (p *protoRes) dial(ctx context.Context, host string, timeout time.Duration) func(ctx context.Context, network, address string) (net.Conn, error) {
	d := p.c.r.egressDialer(ctx, host, p.AdminSaved, timeout)
	return d.DialContext
}

// dialHosts dials any of a cluster's hosts through the probe guard:
// private networks are allowed when an administrator saved the resource,
// or every host is one of the Flow settings' private hosts. With tlsOn,
// each connection is wrapped in TLS, naming the server it dialled.
func (p *protoRes) dialHosts(ctx context.Context, hosts []string, timeout time.Duration, tlsOn bool) func(ctx context.Context, network, address string) (net.Conn, error) {
	private := p.AdminSaved
	if !private && len(hosts) > 0 {
		allowed := p.c.r.m.settings(ctx).PrivateHosts
		private = true
		for _, h := range hosts {
			if host, _, err := net.SplitHostPort(h); err == nil {
				h = host
			}
			if !slices.Contains(allowed, strings.ToLower(h)) {
				private = false
			}
		}
	}
	d := p.c.r.egressDialer(ctx, "", private, timeout)
	if !tlsOn {
		return d.DialContext
	}
	return func(ctx context.Context, network, address string) (net.Conn, error) {
		host, _, err := net.SplitHostPort(address)
		if err != nil {
			return nil, err
		}
		return (&tls.Dialer{NetDialer: d, Config: p.tls(host)}).DialContext(ctx, network, address)
	}
}

// tls is the TLS configuration for host: TLS 1.2 or later, with the
// system's roots (and the tests' roots in tests).
func (p *protoRes) tls(host string) *tls.Config {
	return &tls.Config{ServerName: host, MinVersion: tls.VersionTLS12, RootCAs: testRoots}
}

// scrub hides the resource's secrets in a driver's error.
func (p *protoRes) scrub(err error) error { return scrubSecrets(err, p.secrets...) }

// hostPort joins a host and port.
func hostPort(host string, port int) string { return net.JoinHostPort(host, strconv.Itoa(port)) }

// splitList reads a list parameter: entries of a list, or text separated
// by commas or new lines; empty entries are dropped.
func splitList(v any) []string {
	var out []string
	add := func(s string) {
		for _, part := range strings.FieldsFunc(s, func(r rune) bool { return r == ',' || r == '\n' || r == '\r' }) {
			if part = strings.TrimSpace(part); part != "" {
				out = append(out, part)
			}
		}
	}
	switch x := v.(type) {
	case string:
		add(x)
	case []any:
		for _, e := range x {
			if m, ok := e.(map[string]any); ok {
				add(str(m["value"]))
				continue
			}
			add(str(e))
		}
	case []string:
		for _, e := range x {
			add(e)
		}
	}
	return out
}

// intParam reads a whole-number parameter, def when missing.
func intParam(p map[string]any, k string, def int) int {
	if f, ok := num(p[k]); ok {
		return int(f)
	}
	return def
}
