package firewall

import (
	"context"
	"encoding/json"
	"fmt"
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
	l := m.readMesh(context.Background(), []*facts{f})
	rows, links := l.Mesh, l.MeshLinks
	if !l.MeshAvailable || !l.MeshOK || len(l.Reported) != 1 || !slices.Equal(l.Reported[0].Ranges, []string{"100.64.0.0/10"}) || len(l.Reported[0].Refused) != 1 {
		t.Fatalf("layers %+v", l)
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
	m.Mesh = func(context.Context) ([]MeshReport, error) {
		return []MeshReport{{Source: "x", Raw: json.RawMessage(`"not an object"`)}}, nil
	}
	if l := m.readMesh(context.Background(), nil); l.MeshOK {
		t.Error("an unreadable report is not complete")
	}
}

// TestMeshRangesRefused: a mesh plugin cannot call public space, or a
// range wider than /8 or /32, its mesh; its ranges count only once an
// administrator approved exactly that set, and a changed set needs
// approval again; one report names at most meshRangeLimit ranges
// (review PX7 2).
func TestMeshRangesRefused(t *testing.T) {
	for r, want := range map[string]bool{"100.64.0.0/10": true, "10.0.0.0/8": true, "10.1.0.0/16": true, "192.168.1.0/24": true, "fd00:1234::/32": true,
		"0.0.0.0/0": false, "8.8.8.0/24": false, "203.0.113.0/24": false, "10.0.0.0/7": false, "fc00::/7": false, "2001:db8::/32": false, "::/0": false, "100.0.0.0/8": false} {
		if got := meshRangeRefusal(netip.MustParsePrefix(r)) == ""; got != want {
			t.Errorf("%s: accepted %v, want %v", r, got, want)
		}
	}
	ranges := []string{"0.0.0.0/0", "100.64.0.0/10"}
	for i := 0; i < 40; i++ {
		ranges = append(ranges, fmt.Sprintf("10.%d.0.0/16", i))
	}
	raw, _ := json.Marshal(map[string]any{"ranges": ranges})
	m := &Module{Now: time.Now, Mesh: func(context.Context) ([]MeshReport, error) {
		return []MeshReport{{Source: "Mesh (default)", Raw: raw}}, nil
	}}
	l := m.readMesh(context.Background(), nil)
	if len(l.Reported) != 1 || len(l.Reported[0].Ranges) != meshRangeLimit {
		t.Fatalf("reported %+v", l.Reported)
	}
	pr := l.Reported[0]
	if pr.Refused[0].Range != "0.0.0.0/0" || !strings.Contains(pr.Refused[len(pr.Refused)-1].Reason, "More than") {
		t.Fatalf("refused %+v", pr.Refused)
	}
	// Nothing counts before approval, and the public socket stays direct.
	if got := approvedMesh(l.Reported, nil); len(got) != 0 || l.Reported[0].Approved {
		t.Fatalf("unapproved ranges counted: %v", got)
	}
	in := pathInput{intents: map[string]Intent{}, tags: map[string][]string{}, pve: map[string]string{}, mesh: approvedMesh(l.Reported, nil)}
	f := pathFixture(agentprotocol.ListeningSocket{Proto: "tcp", Address: "0.0.0.0", Port: 5432})
	if r := row(t, classify(f, in), 5432); r.Class == ClassMesh {
		t.Fatalf("a plugin's unapproved range made a public socket mesh: %+v", r)
	}
	approved := map[string][]string{"Mesh (default)": append([]string(nil), pr.Ranges...)}
	if got := approvedMesh(l.Reported, approved); len(got) != meshRangeLimit || !l.Reported[0].Approved {
		t.Fatalf("approved %v", got)
	}
	// A changed set counts only once approved again.
	approved["Mesh (default)"] = approved["Mesh (default)"][1:]
	if got := approvedMesh(l.Reported, approved); len(got) != 0 {
		t.Fatalf("a changed set counted: %v", got)
	}
	// An administrator cannot approve public space either.
	s := PathSettings{ApprovedMeshRanges: map[string][]string{"x": {"0.0.0.0/0"}}}
	if msg := cleanApproved(&s); msg == "" {
		t.Fatal("approved 0.0.0.0/0")
	}
	s = PathSettings{ApprovedMeshRanges: map[string][]string{"x": {"100.64.0.0/10", " 100.64.0.0/10"}}}
	if msg := cleanApproved(&s); msg != "" || len(s.ApprovedMeshRanges["x"]) != 1 {
		t.Fatalf("%q %v", msg, s.ApprovedMeshRanges)
	}
}

// TestEngineFreshness: the host firewall's state carries its report time
// and is marked stale after a day; the Proxmox firewall is worded as the
// cards' flag only (review PX7 9 and 10).
func TestEngineFreshness(t *testing.T) {
	now := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	old := now.Add(-48 * time.Hour)
	f := &facts{engines: []agentprotocol.FirewallEngine{{ID: "nftables", State: "active", Rules: 3}}, enginesAt: &old}
	if s := engineSummary(f, now); !strings.Contains(s, "reported 2026-12-16 12:00 UTC (stale)") {
		t.Fatalf("summary %q", s)
	}
	fresh := now.Add(-time.Hour)
	f.enginesAt = &fresh
	if s := engineSummary(f, now); strings.Contains(s, "stale") || !strings.Contains(s, "reported") {
		t.Fatalf("summary %q", s)
	}
	if s := pveFirewall(GuestEgress{Cluster: "lab", VMID: 101, Firewall: true}); !strings.Contains(s, "flag on the network cards on") || !strings.Contains(s, "switches not read") {
		t.Fatalf("pve %q", s)
	}
}
