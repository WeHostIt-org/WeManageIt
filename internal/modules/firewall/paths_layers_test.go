package firewall

import (
	"context"
	"encoding/json"
	"net/netip"
	"slices"
	"strings"
	"testing"
	"time"

	"wemanageit/internal/agentprotocol"
)

// TestProxyTargetPublic: a proxy route through a tunnel that sends to a
// public address is a finding; to a private address, or without a tunnel,
// it is not.
func TestProxyTargetPublic(t *testing.T) {
	in := pathInput{private: []netip.Prefix{netip.MustParsePrefix("10.0.0.0/24")}, intents: map[string]Intent{}, tags: map[string][]string{}, pve: map[string]string{}}
	for target, want := range map[string]bool{"203.0.113.10": true, "203.0.113.10:8080": true, "10.0.0.4": false, "127.0.0.1": false, "not an address": false} {
		if got := proxyTargetPublic(IngressRoute{Level: "authenticated", Target: target, Tunnel: true}, in, []string{"203.0.113.10"}); got != want {
			t.Errorf("%s: %v, want %v", target, got, want)
		}
	}
	if proxyTargetPublic(IngressRoute{Level: "authenticated", Target: "203.0.113.10"}, in, []string{"203.0.113.10"}) {
		t.Error("without a tunnel a public target is how the proxy reaches it")
	}
	f := pathFixture(agentprotocol.ListeningSocket{Proto: "tcp", Address: "172.18.0.5", Port: 8080, Container: "app"})
	f.ingress["app"] = IngressRoute{Level: "authenticated", Detail: "app.example.com", Target: "203.0.113.10:8080", Tunnel: true}
	r := row(t, classify(f, in), 8080)
	if !slices.Contains(r.Findings, "proxy_target_public") || !strings.Contains(strings.Join(r.Configured, ";"), "through a tunnel") {
		t.Fatalf("row %+v", r)
	}
}

// TestConfiguredLayer: the Firewall column carries the host firewall
// engines and the Proxmox firewall; a public row names the DNS records
// and whether the CDN proxies them.
func TestConfiguredLayer(t *testing.T) {
	f := pathFixture(agentprotocol.ListeningSocket{Proto: "tcp", Address: "0.0.0.0", Port: 3000})
	f.engines = []agentprotocol.FirewallEngine{{ID: "nftables", State: "active", Rules: 12}}
	f.records = []dnsRecord{{Name: "app.example.com", Type: "A", Content: "203.0.113.10", Proxied: true}}
	in := pathInput{intents: map[string]Intent{}, tags: map[string][]string{}, pve: map[string]string{f.env: "Proxmox firewall off (lab guest 101)"}}
	r := row(t, classify(f, in), 3000)
	for _, want := range []string{"Not scanned", "nftables active (12 rules)", "Proxmox firewall off"} {
		if !strings.Contains(r.Firewall, want) {
			t.Errorf("firewall %q lacks %q", r.Firewall, want)
		}
	}
	if !slices.Contains(r.Configured, "DNS app.example.com points at 203.0.113.10 through the CDN") {
		t.Errorf("configured %v", r.Configured)
	}
	if e := cdnEgress([]*facts{f}); len(e) != 1 || e[0].Kind != "cdn" || e[0].Name != "app.example.com" {
		t.Errorf("cdn egress %+v", e)
	}
}

// TestEgressMismatch: a guest whose path differs from its profile's is a
// finding; an unknown path or no expectation is not.
func TestEgressMismatch(t *testing.T) {
	for _, c := range []struct {
		g    GuestEgress
		want bool
	}{
		{GuestEgress{Egress: "uplink", Expected: "internal"}, true},
		{GuestEgress{Egress: "internal", Expected: "uplink"}, true},
		{GuestEgress{Egress: "uplink", Expected: "uplink"}, false},
		{GuestEgress{Egress: "unknown", Expected: "internal"}, false},
		{GuestEgress{Egress: "uplink"}, false},
	} {
		if got := egressMismatch(c.g); got != c.want {
			t.Errorf("%+v: %v", c.g, got)
		}
	}
}

// TestReadMesh: a mesh plugin's report gives rows, ranges and links;
// objects with no access rules are findings, and a hostile report is
// bounded and checked.
func TestReadMesh(t *testing.T) {
	now := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	used := now.Add(-time.Hour)
	raw, _ := json.Marshal(map[string]any{
		"ranges": []string{"100.64.0.0/10", "not a range"},
		"peers":  []map[string]any{{"id": "p1", "name": "web", "address": "203.0.113.10", "rules": 0}, {"id": "", "name": "no id"}},
		"routes": []map[string]any{{"id": "r1", "network": "10.0.0.0/24", "peer": "p1", "rules": 2, "lastUsed": used}, {"id": "r2", "network": "bad"}},
		"groups": []map[string]any{{"id": "g1", "name": "ops", "rules": 3}},
	})
	m := &Module{Now: func() time.Time { return now }, Mesh: func(context.Context) ([]MeshReport, error) {
		return []MeshReport{{Source: "Mesh (default)", Raw: raw}}, nil
	}}
	f := pathFixture()
	rows, ranges, links, available, ok := m.readMesh(context.Background(), []*facts{f})
	if !available || !ok || len(ranges) != 1 || ranges[0].String() != "100.64.0.0/10" {
		t.Fatalf("available %v ok %v ranges %v", available, ok, ranges)
	}
	if len(rows) != 3 {
		t.Fatalf("rows %+v", rows)
	}
	for _, r := range rows {
		switch r.ID {
		case "p1":
			if !slices.Contains(r.Findings, "mesh_no_rules") || r.EnvironmentID != f.env {
				t.Errorf("peer %+v", r)
			}
		case "r1", "g1":
			if len(r.Findings) != 0 {
				t.Errorf("%s: %v", r.ID, r.Findings)
			}
		}
	}
	if len(links) != 1 || links[0].Kind != "mesh" || links[0].EnvironmentID != f.env {
		t.Errorf("links %+v", links)
	}
	m.Mesh = func(context.Context) ([]MeshReport, error) { return []MeshReport{{Source: "x", Raw: json.RawMessage(`"not an object"`)}}, nil }
	if _, _, _, _, ok := m.readMesh(context.Background(), nil); ok {
		t.Error("an unreadable report is not complete")
	}
}
