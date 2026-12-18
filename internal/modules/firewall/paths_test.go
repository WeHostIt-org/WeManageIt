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
		agentprotocol.ListeningSocket{Proto: "tcp", Address: "172.18.0.5", Port: 8080, Container: "app"},
		agentprotocol.ListeningSocket{Proto: "tcp", Address: "172.18.0.6", Port: 9000, Container: "admin"},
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

// TestRoutePerPort (PX6 review): a proxy route lifts only the socket the
// outside cannot reach directly. A port the routed container also
// publishes on the host is a direct path and keeps docker_bypass,
// public_not_proxied and private_exposed.
func TestRoutePerPort(t *testing.T) {
	env := "11111111-1111-1111-1111-111111111111"
	f := pathFixture(
		agentprotocol.ListeningSocket{Proto: "tcp", Address: "172.18.0.5", Port: 8080, Container: "app"},
		agentprotocol.ListeningSocket{Proto: "tcp", Address: "0.0.0.0", Port: 8443, Container: "app"},
	)
	f.ingress["app"] = IngressRoute{Level: "unauthenticated", Detail: "app.example.com"}
	f.published = []agentprotocol.PublishedPort{{Container: "app", HostPort: 8443, Port: 8443, Proto: "tcp"}}
	in := pathInput{intents: map[string]Intent{}, tags: map[string][]string{}}
	rows := classify(f, in)
	if r := row(t, rows, 8080); r.Class != ClassProxyPublic {
		t.Errorf("routed port %+v", r)
	}
	r := row(t, rows, 8443)
	if r.Class != ClassDirect || !slices.Contains(r.Findings, "docker_bypass") {
		t.Errorf("published port of a routed container %+v", r)
	}
	for _, c := range []struct{ intent, finding string }{{"public", "public_not_proxied"}, {"private", "private_exposed"}} {
		in.intents = map[string]Intent{"server:" + env: {Scope: "server", Target: env, Intent: c.intent}}
		if r := row(t, classify(f, in), 8443); !slices.Contains(r.Findings, c.finding) {
			t.Errorf("%s suppressed by the route: %+v", c.finding, r)
		}
	}
}

// TestPublishedPortsDirect (PX6 review): a port Docker publishes on one
// public address is flagged, and a published port makes a row and its
// finding without a listening socket, even when the sockets were not read.
func TestPublishedPortsDirect(t *testing.T) {
	in := pathInput{private: []netip.Prefix{netip.MustParsePrefix("10.0.0.0/24")}, intents: map[string]Intent{}, tags: map[string][]string{}}
	f := pathFixture()
	f.listenOK = false
	f.published = []agentprotocol.PublishedPort{
		{Container: "db", HostIP: "203.0.113.10", HostPort: 5432, Port: 5432, Proto: "tcp"},
		{Container: "cache", HostIP: "10.0.0.4", HostPort: 6379, Port: 6379, Proto: "tcp"},
		{Container: "web", HostPort: 8081, Port: 80},
	}
	rows := classify(f, in)
	if r := row(t, rows, 5432); r.Class != ClassDirect || !slices.Contains(r.Findings, "docker_bypass") {
		t.Errorf("specific public address %+v", r)
	}
	if r := row(t, rows, 6379); slices.Contains(r.Findings, "docker_bypass") {
		t.Errorf("private address %+v", r)
	}
	if r := row(t, rows, 8081); !slices.Contains(r.Findings, "docker_bypass") || r.Proto != "tcp" {
		t.Errorf("all addresses %+v", r)
	}
	// Without a public address of its own, a port on every address is not one.
	f.owned = nil
	if r := row(t, classify(f, in), 8081); slices.Contains(r.Findings, "docker_bypass") {
		t.Errorf("no public address %+v", r)
	}
}

// TestTagIntentCase: tags match intents whatever their case.
func TestTagIntentCase(t *testing.T) {
	env := "11111111-1111-1111-1111-111111111111"
	in := pathInput{intents: map[string]Intent{"tag:production": {Scope: "tag", Target: "production", Intent: "mesh"}}, tags: map[string][]string{env: {"Production"}}}
	if i, by := in.declared(env, "tcp", 22); i != "mesh" || by != "tag:production" {
		t.Errorf("%s %s", i, by)
	}
}
