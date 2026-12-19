package proxmox

import (
	"net/netip"
	"net/url"
	"strings"
	"testing"
)

// TestFirewallChecks covers scopes, rule and option checks, the lockout
// guard's matching and the dead-man switch's scripts.
func TestFirewallChecks(t *testing.T) {
	for in, ok := range map[string]bool{"datacenter": true, "node:pve1": true, "guest:100": true, "group:web": true,
		"guest:99": false, "node:a b": false, "group:x;rm": false, "cluster": false, "datacenter:x": false} {
		if _, err := parseScope(in); (err == nil) != ok {
			t.Errorf("parseScope(%q)", in)
		}
	}
	dc, _ := parseScope("datacenter")
	f, err := ruleForm(FirewallRuleInput{Type: "in", Action: "accept", Proto: "tcp", Dport: "22,8006", Source: "+trusted", Comment: "admins", Enable: true}, dc)
	if err != nil || f.Get("action") != "ACCEPT" || f.Get("dport") != "22,8006" || f.Get("enable") != "1" {
		t.Fatalf("%v %v", f, err)
	}
	for _, bad := range []FirewallRuleInput{
		{Type: "in", Action: "ALLOW"},
		{Type: "in", Action: "ACCEPT", Dport: "22"},
		{Type: "in", Action: "ACCEPT", Proto: "tcp", Dport: "22; rm -rf /"},
		{Type: "in", Action: "ACCEPT", Source: "$(id)"},
		{Type: "in", Action: "ACCEPT", Comment: "two\nlines"},
		{Type: "group", Action: "x"},
		{Type: "in", Action: "ACCEPT", Log: "loud"},
	} {
		if _, err := ruleForm(bad, dc); err == nil {
			t.Errorf("accepted %+v", bad)
		}
	}
	guest, _ := parseScope("guest:100")
	if _, err := ruleForm(FirewallRuleInput{Type: "forward", Action: "DROP"}, guest); err == nil {
		t.Error("forward rule on a guest")
	}
	if o, err := optionsForm(map[string]string{"enable": "1", "policy_in": "drop"}, dc); err != nil || o.Get("policy_in") != "DROP" {
		t.Fatalf("%v %v", o, err)
	}
	if _, err := optionsForm(map[string]string{"hookscript": "x"}, dc); err == nil {
		t.Error("unknown option")
	}
	if _, err := optionsForm(map[string]string{"enable": "1"}, FirewallScope{Kind: "group", Name: "web"}); err == nil {
		t.Error("group options")
	}

	if _, err := normalizeAllows([]AllowRule{{Proto: "icmp", Port: 1}}); err == nil {
		t.Error("bad required rule")
	}
	if !portIn("22,80:90", 85) || portIn("22,80:90", 91) {
		t.Error("portIn")
	}

	id := "0f6c2a1e-1111-4222-8333-944455556666"
	arm := armScript(id, fwTouched(FirewallScope{Kind: "node", Name: "pve1"}), 120)
	for _, want := range []string{"f=/etc/pve/nodes/pve1/host.fw", "--on-active=120s", "wmi-pvefw-" + id, "echo armed", `cmp -s "$f" "$d/saved"`, "flock 9", "retry"} {
		if !strings.Contains(arm, want) {
			t.Errorf("arm script lacks %q", want)
		}
	}
	// Only the touched file is saved and restored (PX4 review).
	if strings.Contains(arm, "/etc/pve/firewall/.") || strings.Contains(arm, "|| true\nif") {
		t.Error("the arm script copies more than the touched file or ignores a failed copy")
	}
	confirm := confirmScript(id)
	for _, want := range []string{"flock 9", "systemctl is-active --quiet wmi-pvefw-" + id + ".timer", "echo restoring", "already-restored", "systemctl stop wmi-pvefw-" + id + ".timer"} {
		if !strings.Contains(confirm, want) {
			t.Errorf("confirm script lacks %q", want)
		}
	}
	if !strings.Contains(rollbackScript(id), id+"/restore.sh") || !strings.Contains(outcomeScript(id), id+".outcome") {
		t.Error("rollback or outcome script")
	}
	if fwTouched(FirewallScope{Kind: "group", Name: "web"}) != "/etc/pve/firewall/cluster.fw" || !fwFile.MatchString(fwTouched(FirewallScope{Kind: "node", Name: "pve1"})) {
		t.Error("touched file")
	}
	if fwChangeID.MatchString("x; reboot") {
		t.Error("change ID pattern")
	}
}

// TestLockoutGuard covers the PX4 review's lockout guard: order, DROP and
// REJECT before an ACCEPT, interfaces, sources by family, IP sets, groups,
// the management IP set and the policy.
func TestLockoutGuard(t *testing.T) {
	ssh := AllowRule{Name: "SSH", Proto: "tcp", Port: 22}
	web := AllowRule{Name: "Web", Proto: "tcp", Port: 8006}
	on := map[string]string{"enable": "1", "policy_in": "DROP"}
	rule := func(action, proto, dport, source string) FirewallRuleView {
		return FirewallRuleView{Type: "in", Action: action, Proto: proto, Dport: dport, Source: source, Enable: true}
	}
	model := func(dc []FirewallRuleView, node []FirewallRuleView) fwModel {
		return fwModel{DC: FirewallLevel{Options: map[string]string{"enable": "1", "policy_in": on["policy_in"]}, Rules: renumber(dc)},
			Nodes: map[string]FirewallLevel{"pve1": {Options: map[string]string{}, Rules: renumber(node)}}, Groups: map[string][]FirewallRuleView{}}
	}
	// Off: nothing is blocked.
	md := model(nil, nil)
	md.DC.Options["enable"] = "0"
	if md.blocked("pve1", ssh) != "" {
		t.Error("an off firewall blocks")
	}
	// On with no rules: the policy drops.
	if model(nil, nil).blocked("pve1", ssh) == "" {
		t.Error("the DROP policy lets SSH through")
	}
	// An ACCEPT from anywhere for IPv4 only does not cover IPv6.
	if model([]FirewallRuleView{rule("ACCEPT", "tcp", "22", "0.0.0.0/0")}, nil).blocked("pve1", ssh) == "" {
		t.Error("an IPv4-only rule covered IPv6")
	}
	if b := model([]FirewallRuleView{rule("ACCEPT", "tcp", "22", "")}, nil).blocked("pve1", ssh); b != "" {
		t.Errorf("SSH blocked: %s", b)
	}
	// A DROP before the ACCEPT wins; a node's host rule comes before the
	// datacenter's.
	if model([]FirewallRuleView{rule("DROP", "", "", "10.0.0.0/8"), rule("ACCEPT", "tcp", "22", "")}, nil).blocked("pve1", ssh) == "" {
		t.Error("a DROP before the ACCEPT was ignored")
	}
	if model([]FirewallRuleView{rule("ACCEPT", "tcp", "22", "")}, []FirewallRuleView{rule("REJECT", "tcp", "22", "")}).blocked("pve1", ssh) == "" {
		t.Error("the node's REJECT was ignored")
	}
	if b := model([]FirewallRuleView{rule("DROP", "tcp", "22", "")}, []FirewallRuleView{rule("ACCEPT", "tcp", "", "")}).blocked("pve1", ssh); b != "" {
		t.Errorf("the node's ACCEPT comes first: %s", b)
	}
	// A disabled ACCEPT, one bound to another interface, or one from a
	// narrower source does not count.
	disabled := rule("ACCEPT", "tcp", "22", "")
	disabled.Enable = false
	bound := rule("ACCEPT", "tcp", "22", "")
	bound.Iface = "vmbr9"
	for _, r := range []FirewallRuleView{disabled, bound, rule("ACCEPT", "tcp", "22", "10.0.0.0/24")} {
		if model([]FirewallRuleView{r}, nil).blocked("pve1", ssh) == "" {
			t.Errorf("%+v counted", r)
		}
	}
	// A source covering the operator's counts, through an IP set too.
	narrow := AllowRule{Name: "SSH", Proto: "tcp", Port: 22, Source: "10.0.0.5"}
	if b := model([]FirewallRuleView{rule("ACCEPT", "tcp", "22", "10.0.0.0/24")}, nil).blocked("pve1", narrow); b != "" {
		t.Errorf("covered source blocked: %s", b)
	}
	md = model([]FirewallRuleView{rule("ACCEPT", "tcp", "22", "+admins")}, nil)
	md.DC.IPSets = []FirewallIPSet{{Name: "admins", Entries: []string{"10.0.0.0/24", "!10.0.0.5"}}}
	if md.blocked("pve1", narrow) == "" {
		t.Error("a nomatch entry was ignored")
	}
	// Macros and security groups.
	if b := model([]FirewallRuleView{{Type: "in", Action: "ACCEPT", Macro: "SSH", Enable: true}}, nil).blocked("pve1", ssh); b != "" {
		t.Errorf("the SSH macro: %s", b)
	}
	md = model([]FirewallRuleView{{Type: "group", Action: "admin", Enable: true}}, nil)
	md.Groups["admin"] = []FirewallRuleView{rule("ACCEPT", "tcp", "22", "")}
	if b := md.blocked("pve1", ssh); b != "" {
		t.Errorf("a group's ACCEPT: %s", b)
	}
	md.DC.Rules[0].Enable = false
	if md.blocked("pve1", ssh) == "" {
		t.Error("a disabled group reference counted")
	}
	// The management IP set lets the web interface through, not other ports.
	md = model(nil, nil)
	md.DC.IPSets = []FirewallIPSet{{Name: "management", Entries: []string{"0.0.0.0/0", "::/0"}}}
	if b := md.blocked("pve1", web); b != "" {
		t.Errorf("the management IP set: %s", b)
	}
	if md.blocked("pve1", AllowRule{Proto: "tcp", Port: 443}) == "" {
		t.Error("the management IP set opened 443")
	}
	// Simulation: deleting a management IP set entry or the only ACCEPT
	// is a new block; adding an ACCEPT is not.
	before := model([]FirewallRuleView{rule("ACCEPT", "tcp", "22", "")}, nil)
	before.DC.IPSets = []FirewallIPSet{{Name: "management", Entries: []string{"0.0.0.0/0", "::/0"}}}
	dc := FirewallScope{Kind: "datacenter"}
	after := before.clone()
	in := FirewallChangeInput{Op: "delete-ipset-entry", Name: "management", Value: "::/0"}
	simulate(&after, dc, in, []fwStep{{"DELETE", "/cluster/firewall/ipset/management/::%2F0", nil}})
	if len(newBlocks(before, after, []string{"pve1"}, []AllowRule{ssh, web})) != 1 {
		t.Errorf("removing a management entry: %v", newBlocks(before, after, []string{"pve1"}, []AllowRule{ssh, web}))
	}
	// The management IP set still lets SSH through; without it, deleting
	// the only SSH rule blocks it.
	after = before.clone()
	simulate(&after, dc, FirewallChangeInput{Op: "delete-rule", Pos: 0}, []fwStep{{"DELETE", "/cluster/firewall/rules/0", nil}})
	if len(newBlocks(before, after, []string{"pve1"}, []AllowRule{ssh})) != 0 {
		t.Error("the management IP set was ignored")
	}
	bare := model([]FirewallRuleView{rule("ACCEPT", "tcp", "22", "")}, nil)
	after = bare.clone()
	simulate(&after, dc, FirewallChangeInput{Op: "delete-rule", Pos: 0}, []fwStep{{"DELETE", "/cluster/firewall/rules/0", nil}})
	if len(newBlocks(bare, after, []string{"pve1"}, []AllowRule{ssh})) != 1 {
		t.Error("deleting the only SSH rule")
	}
	after = before.clone()
	simulate(&after, dc, FirewallChangeInput{Op: "options"}, []fwStep{{"PUT", "/cluster/firewall/options", url.Values{"policy_in": {"ACCEPT"}}}})
	if len(newBlocks(before, after, []string{"pve1"}, []AllowRule{ssh, web})) != 0 {
		t.Error("an ACCEPT policy blocks")
	}
	// The original rule list is not changed by a simulation.
	if len(before.DC.Rules) != 1 || len(before.DC.IPSets[0].Entries) != 2 {
		t.Error("simulation changed the model it was cloned from")
	}
}

// TestNetworkManagement covers the PX4 review's management path: the
// running side of Proxmox's diff, IPv6, the connection's host and dotted
// VLAN names; nothing marked means every change asks.
func TestNetworkManagement(t *testing.T) {
	diff := "--- /etc/network/interfaces\n+++ /etc/network/interfaces.new\n@@ -1,6 +1,6 @@\n auto vmbr0\n iface vmbr0 inet static\n-\taddress 10.0.0.11/24\n+\taddress 10.0.0.99/24\n \tbridge-ports eno1.20\n"
	running, changed := diffSides(diff)
	if !changed["vmbr0"] || !strings.Contains(running, "10.0.0.11/24") || strings.Contains(running, "10.0.0.99") {
		t.Fatalf("running %q changed %v", running, changed)
	}
	pending := []Interface{{Iface: "vmbr0", Type: "bridge", CIDR: "10.0.0.99/24", Ports: []string{"eno1.20"}}, {Iface: "eno1"}, {Iface: "eno1.20"}, {Iface: "vmbr1", CIDR6: "2001:db8::11/64"}}
	mgmt := markManagement([][]Interface{pending, parseInterfacesText(running)}, []netip.Addr{netip.MustParseAddr("10.0.0.11")})
	if !mgmt["vmbr0"] || !mgmt["eno1.20"] || !mgmt["eno1"] || mgmt["vmbr1"] {
		t.Fatalf("marked %v", mgmt)
	}
	if m6 := markManagement([][]Interface{pending}, []netip.Addr{netip.MustParseAddr("2001:db8::11")}); !m6["vmbr1"] {
		t.Fatalf("IPv6 %v", m6)
	}
	n := NodeNetwork{management: mgmt}
	if pathRisk(n, "eno1", "pve1", "") == nil || pathRisk(n, "vmbr1", "pve1", "") != nil || pathRisk(n, "eno1", "pve1", "pve1") != nil {
		t.Error("pathRisk")
	}
	if pathRisk(NodeNetwork{ManagementUnknown: true}, "vmbr7", "pve1", "") == nil {
		t.Error("nothing marked lets a change through")
	}
}
