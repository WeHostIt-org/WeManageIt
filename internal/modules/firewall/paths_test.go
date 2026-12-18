package firewall

import (
	"net/netip"
	"slices"
	"testing"

	"wemanageit/internal/agentprotocol"
)

// pathFixture is a Server with a public address of its own and the
// sockets given.
func pathFixture(sockets ...agentprotocol.ListeningSocket) *facts {
	return &facts{env: "11111111-1111-1111-1111-111111111111", name: "web", listenOK: true, sockets: sockets,
		owned: []OwnedAddress{{Address: "203.0.113.10"}}, ingress: map[string]IngressRoute{}, scan: map[string]scanSeen{}, expected: map[string]ExpectedPort{}}
}

func row(t *testing.T, rows []PathRow, port int) PathRow {
	t.Helper()
	for _, r := range rows {
		if r.Port == port {
			return r
		}
	}
	t.Fatalf("no row for port %d in %+v", port, rows)
	return PathRow{}
}

func TestPathClasses(t *testing.T) {
	f := pathFixture(
		agentprotocol.ListeningSocket{Proto: "tcp", Address: "127.0.0.1", Port: 5432},
		agentprotocol.ListeningSocket{Proto: "tcp", Address: "0.0.0.0", Port: 8080, Container: "app"},
		agentprotocol.ListeningSocket{Proto: "tcp", Address: "0.0.0.0", Port: 9000, Container: "admin"},
		agentprotocol.ListeningSocket{Proto: "tcp", Address: "100.64.0.5", Port: 22},
		agentprotocol.ListeningSocket{Proto: "tcp", Address: "0.0.0.0", Port: 3000},
		agentprotocol.ListeningSocket{Proto: "tcp", Address: "10.0.0.4", Port: 6379},
		agentprotocol.ListeningSocket{Proto: "tcp", Address: "0.0.0.0", Port: 443, Process: "traefik"},
	)
	f.proxy = true
	f.ingress["app"] = IngressRoute{Level: "unauthenticated", Detail: "app.example.com"}
	f.ingress["admin"] = IngressRoute{Level: "sso", Detail: "admin.example.com"}
	in := pathInput{mesh: []netip.Prefix{netip.MustParsePrefix("100.64.0.0/10")}, private: []netip.Prefix{netip.MustParsePrefix("10.0.0.0/24")}, intents: map[string]Intent{}, tags: map[string][]string{}}
	rows := classify(f, in)
	for port, want := range map[int]string{5432: ClassTunnel, 8080: ClassProxyPublic, 9000: ClassProxyAuth, 22: ClassMesh, 3000: ClassDirect, 6379: ClassInternal, 443: ClassProxyPublic} {
		if got := row(t, rows, port).Class; got != want {
			t.Errorf("port %d: %s, want %s", port, got, want)
		}
	}
	if r := row(t, rows, 9000); r.Auth != "sso" {
		t.Errorf("auth %s", r.Auth)
	}
	// Without a public address of its own, a wildcard socket is internal.
	f.owned = []OwnedAddress{{Address: "10.0.0.4"}}
	if got := row(t, classify(f, in), 3000).Class; got != ClassInternal {
		t.Errorf("no public address: %s", got)
	}
}

func TestPathFindings(t *testing.T) {
	env := "11111111-1111-1111-1111-111111111111"
	in := func(intents ...Intent) pathInput {
		p := pathInput{mesh: []netip.Prefix{netip.MustParsePrefix("100.64.0.0/10")}, intents: map[string]Intent{}, tags: map[string][]string{env: {"production"}}}
		for _, i := range intents {
			p.intents[i.Scope+":"+i.Target] = i
		}
		return p
	}
	has := func(r PathRow, kind string) bool { return slices.Contains(r.Findings, kind) }

	// private_exposed: declared private, reachable directly.
	f := pathFixture(agentprotocol.ListeningSocket{Proto: "tcp", Address: "0.0.0.0", Port: 3000})
	r := row(t, classify(f, in(Intent{Scope: "service", Target: serviceTarget(env, "tcp", 3000), Intent: "private"})), 3000)
	if !has(r, "private_exposed") || r.DeclaredBy != "service" {
		t.Errorf("private_exposed %+v", r)
	}
	// public_not_proxied: declared public (by the Server), reachable but not proxied.
	r = row(t, classify(f, in(Intent{Scope: "server", Target: env, Intent: "public"})), 3000)
	if !has(r, "public_not_proxied") || r.DeclaredBy != "server" {
		t.Errorf("public_not_proxied %+v", r)
	}
	// public_no_route: open from outside on a public address, no route, not declared public.
	f.scan["203.0.113.10/3000"] = scanSeen{State: "open", Vantage: "Core"}
	r = row(t, classify(f, in()), 3000)
	if !has(r, "public_no_route") || r.Declared != "undeclared" {
		t.Errorf("public_no_route %+v", r)
	}
	// docker_bypass: Docker publishes on all addresses, not behind the proxy.
	f = pathFixture(agentprotocol.ListeningSocket{Proto: "tcp", Address: "0.0.0.0", Port: 8081, Container: "db-admin"})
	f.published = []agentprotocol.PublishedPort{{Container: "db-admin", HostPort: 8081, Port: 80, Proto: "tcp"}}
	if r = row(t, classify(f, in()), 8081); !has(r, "docker_bypass") {
		t.Errorf("docker_bypass %+v", r)
	}
	// Bound to one private address by Docker: no bypass.
	f.published[0].HostIP = "127.0.0.1"
	if r = row(t, classify(f, in()), 8081); has(r, "docker_bypass") {
		t.Errorf("docker on loopback %+v", r)
	}
	// class_mismatch: a tag declares mesh, the socket is direct.
	f = pathFixture(agentprotocol.ListeningSocket{Proto: "tcp", Address: "0.0.0.0", Port: 22})
	r = row(t, classify(f, in(Intent{Scope: "tag", Target: "production", Intent: "mesh"})), 22)
	if !has(r, "class_mismatch") || r.DeclaredBy != "tag:production" {
		t.Errorf("class_mismatch %+v", r)
	}
	// Matching intents raise nothing.
	f = pathFixture(agentprotocol.ListeningSocket{Proto: "tcp", Address: "100.64.0.5", Port: 22})
	if r = row(t, classify(f, in(Intent{Scope: "server", Target: env, Intent: "mesh"})), 22); len(r.Findings) != 0 {
		t.Errorf("mesh as declared %+v", r)
	}
	// A service intent wins over the Server's.
	f = pathFixture(agentprotocol.ListeningSocket{Proto: "tcp", Address: "0.0.0.0", Port: 3000})
	if r = row(t, classify(f, in(Intent{Scope: "server", Target: env, Intent: "private"}, Intent{Scope: "service", Target: serviceTarget(env, "tcp", 3000), Intent: "public"})), 3000); r.Declared != "public" || has(r, "private_exposed") {
		t.Errorf("service intent %+v", r)
	}
	// no_outbound: a guest whose bridges lack an uplink; unknown is not one.
	if !noOutbound(EgressRow{Kind: "proxmox-guest", Path: "internal"}) || noOutbound(EgressRow{Kind: "proxmox-guest", Path: "unknown"}) || noOutbound(EgressRow{Kind: "agent", Path: "internal"}) {
		t.Error("noOutbound")
	}
}
