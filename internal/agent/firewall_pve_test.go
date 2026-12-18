package agent

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"wemanageit/internal/agentprotocol"
)

// TestPVEFirewall reads the Proxmox VE firewall's files: levels, default
// policies, macros, IP sets, disabled rules and security groups resolved
// where a level uses them.
func TestPVEFirewall(t *testing.T) {
	read := func(n string) string {
		b, err := os.ReadFile("testdata/firewall/" + n)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	p := parsePVEFirewall(read("pve-cluster.fw"), read("pve-host.fw"), map[int]string{100: read("pve-100.fw")})
	if !p.Enabled || len(p.Levels) != 3 || p.Aliases["mgmt"] != "10.0.0.0/24" || len(p.IPSets["trusted"]) != 2 || p.LogLevel["datacenter"] != "info" {
		t.Fatalf("%+v", p)
	}
	pol := map[string]string{}
	for _, x := range p.Policies {
		pol[x.Scope+"/"+x.Direction] = x.Policy
	}
	if pol["datacenter/in"] != "drop" || pol["guest 100/in"] != "reject" || pol["guest 100/out"] != "accept" {
		t.Fatalf("%v", pol)
	}
	by := map[string][]agentprotocol.FirewallRule{}
	for _, r := range p.Rules {
		by[r.Table] = append(by[r.Table], r)
	}
	dc := by["datacenter"]
	if len(dc) != 5 || dc[0].Target != "SSH" || dc[0].Action != "allow" || dc[0].Expressed || dc[0].Comment != "admins" {
		t.Fatalf("datacenter %+v", dc)
	}
	if dc[1].Ports != "8006" || dc[1].Set != "trusted" || dc[2].State != "disabled" || dc[3].Chain != "group webservers" || dc[4].Action != "drop" || dc[4].InInterface != "vmbr0" {
		t.Fatalf("datacenter %+v", dc)
	}
	g := by["guest 100"]
	if len(g) != 3 || g[0].Chain != "group webservers" || g[2].Direction != "out" || g[2].Destination != "198.51.100.0/24" {
		t.Fatalf("guest %+v", g)
	}
	if n := by["node"]; len(n) != 1 || n[0].Source != "10.0.0.0/24" {
		t.Fatalf("node %+v", n)
	}
}

// TestPVEFirewallState detects the engine on a Proxmox host and names UFW
// beside it as a conflict.
func TestPVEFirewallState(t *testing.T) {
	files := map[string]string{
		"etc/pve/firewall/cluster.fw": "[OPTIONS]\nenable: 1\n[RULES]\nIN ACCEPT -p tcp -dport 22\n",
		"etc/hostname":                "pve1\n",
		"etc/pve/nodes/pve1/host.fw":  "[OPTIONS]\nenable: 1\n",
		"etc/pve/firewall/100.fw":     "[RULES]\nIN DROP -p tcp -dport 23\n",
		"etc/ufw/ufw.conf":            "ENABLED=yes\n",
	}
	h := hostSources{
		run:    func(_ context.Context, name string) (string, error) { return "inactive\n", nil },
		file:   func(rel string, _ int64) (string, bool) { s, ok := files[rel]; return s, ok },
		binary: func(n string) bool { return n == "pve-firewall" },
		dir: func(rel string) []string {
			if rel == "etc/pve/firewall" {
				return []string{"cluster.fw", "100.fw", "notes.txt"}
			}
			return nil
		},
	}
	res := readFirewall(context.Background(), h)
	var pve *agentprotocol.FirewallEngine
	for i := range res.Engines {
		if res.Engines[i].ID == agentprotocol.EngineProxmox {
			pve = &res.Engines[i]
		}
	}
	if pve == nil || pve.State != agentprotocol.FirewallOK || pve.Rules != 2 || pve.Backend != "pve-firewall" || res.Controlling != agentprotocol.EngineProxmox {
		t.Fatalf("%+v %s", pve, res.Controlling)
	}
	conflict := false
	for _, c := range res.Conflicts {
		conflict = conflict || strings.Contains(c, "UFW is installed beside the Proxmox VE firewall")
	}
	if !conflict {
		t.Fatalf("%v", res.Conflicts)
	}
}

// TestPVEFirewallLog reads the Proxmox VE firewall's log lines.
func TestPVEFirewallLog(t *testing.T) {
	b, _ := os.ReadFile("testdata/firewall/pve-firewall.log")
	var evs []agentprotocol.FirewallEvent
	for _, l := range strings.Split(strings.TrimSpace(string(b)), "\n") {
		if ev, ok := parseFirewallLogLine(l, 2026, time.UTC); ok {
			evs = append(evs, ev)
		}
	}
	if len(evs) != 2 || evs[0].Action != "block" || evs[0].Source != "203.0.113.9" || evs[0].Port != 22 || evs[0].Rule != "tap100i0-IN policy REJECT" ||
		!evs[0].At.Equal(time.Date(2026, 12, 18, 9, 0, 0, 0, time.UTC)) || evs[1].Proto != "udp" && evs[1].Proto != "UDP" {
		t.Fatalf("%+v", evs)
	}
}

func FuzzPVEFirewall(f *testing.F) {
	for _, n := range []string{"pve-cluster.fw", "pve-host.fw", "pve-100.fw"} {
		b, _ := os.ReadFile("testdata/firewall/" + n)
		f.Add(string(b))
	}
	f.Add("[RULES]\nIN\n|\nGROUP\nIN X( -p\n")
	f.Fuzz(func(t *testing.T, s string) {
		p := parsePVEFirewall(s, s, map[int]string{100: s})
		for _, r := range p.Rules {
			if r.Engine != agentprotocol.EngineProxmox || r.Action == "" {
				t.Fatalf("%+v", r)
			}
		}
	})
}

// TestPVEFirewallReview covers the PX4 review: reading stops at the cap,
// a disabled group reference is marked disabled, and host.fw is found by
// the host name's first label.
func TestPVEFirewallReview(t *testing.T) {
	var b strings.Builder
	b.WriteString("[OPTIONS]\nenable: 1\n[RULES]\n")
	for i := 0; i < pveMaxRules+10; i++ {
		b.WriteString("IN ACCEPT -p tcp -dport 22\n")
	}
	if p := parsePVEFirewall(b.String(), "", nil); len(p.Rules) != pveMaxRules || !p.Truncated {
		t.Fatalf("read %d rules, truncated %v", len(p.Rules), p.Truncated)
	}
	cluster := "[OPTIONS]\nenable: 1\n[RULES]\n|GROUP web\n[group web]\nIN ACCEPT -p tcp -dport 80\n"
	p := parsePVEFirewall(cluster, "", nil)
	if len(p.Rules) != 1 || p.Rules[0].Action != "group" || p.Rules[0].State != "disabled" {
		t.Fatalf("disabled group reference %+v", p.Rules)
	}
	files := map[string]string{
		"etc/pve/firewall/cluster.fw": "[OPTIONS]\nenable: 1\n",
		"etc/hostname":                "pve1.example.com\n",
		"etc/pve/nodes/pve1/host.fw":  "[RULES]\nIN ACCEPT -p tcp -dport 2222\n",
	}
	h := hostSources{
		run:    func(_ context.Context, name string) (string, error) { return "inactive\n", nil },
		file:   func(rel string, _ int64) (string, bool) { s, ok := files[rel]; return s, ok },
		binary: func(n string) bool { return n == "pve-firewall" },
	}
	found := false
	for _, r := range readFirewall(context.Background(), h).Rules {
		found = found || r.Ports == "2222"
	}
	if !found {
		t.Fatal("host.fw of pve1.example.com was not read")
	}
}
