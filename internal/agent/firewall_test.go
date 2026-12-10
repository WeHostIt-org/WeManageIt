package agent

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"wemanageit/internal/agentprotocol"
)

func fixture(t testing.TB, name string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", "firewall", name))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func findRule(rules []agentprotocol.FirewallRule, ok func(agentprotocol.FirewallRule) bool) *agentprotocol.FirewallRule {
	for i := range rules {
		if ok(rules[i]) {
			return &rules[i]
		}
	}
	return nil
}

func TestParseNftJSON(t *testing.T) {
	p, err := parseNftJSON(fixture(t, "nft-ruleset.json"))
	if err != nil {
		t.Fatal(err)
	}
	if p.Version != "1.0.6" || len(p.Tables) != 1 || len(p.Rules) != 8 {
		t.Fatalf("version %q, tables %v, %d rules", p.Version, p.Tables, len(p.Rules))
	}
	if len(p.Policies) != 3 || p.Policies[0].Direction != "in" || p.Policies[0].Policy != "drop" {
		t.Fatalf("policies %+v", p.Policies)
	}
	est := p.Rules[0]
	if est.State != "established,related" || est.Action != "accept" || !est.Expressed || est.Direction != "in" {
		t.Fatalf("established rule %+v", est)
	}
	if lo := p.Rules[1]; lo.InInterface != "lo" {
		t.Fatalf("loopback rule %+v", lo)
	}
	set := p.Rules[2]
	if set.Set != "blocklist" || set.Action != "drop" || set.Packets != 42 || set.Bytes != 2520 {
		t.Fatalf("set rule %+v", set)
	}
	if strings.Join(set.Members, " ") != "198.51.100.7 203.0.113.0/24 192.0.2.10-192.0.2.20" {
		t.Fatalf("set members %v", set.Members)
	}
	ssh := p.Rules[3]
	if ssh.Source != "10.0.0.0/8" || ssh.Proto != "tcp" || ssh.Ports != "22" || ssh.Comment != "ssh from admins" || ssh.NativeID != "8" {
		t.Fatalf("ssh rule %+v", ssh)
	}
	if web := p.Rules[4]; web.Ports != "80,443" {
		t.Fatalf("web rule %+v", web)
	}
	if rej := p.Rules[5]; rej.Action != "reject" || !rej.Log || rej.Source != "203.0.113.99" {
		t.Fatalf("reject rule %+v", rej)
	}
	// A negated match and a statement outside the model stay native.
	if neg := p.Rules[6]; neg.Expressed || neg.Action != "jump" || neg.Target != "extra" {
		t.Fatalf("negated rule %+v", neg)
	}
	if lim := p.Rules[7]; lim.Expressed {
		t.Fatalf("limit rule %+v", lim)
	}
	if _, err := parseNftJSON("not json"); err == nil {
		t.Fatal("garbage parsed")
	}
}

func TestParseIptablesSave(t *testing.T) {
	p := parseIptablesSave(fixture(t, "iptables-save.txt"), agentprotocol.EngineIptables)
	if p.Version != "1.8.7" || p.Backend != "nf_tables" {
		t.Fatalf("version %q backend %q", p.Version, p.Backend)
	}
	if len(p.Rules) != 13 {
		t.Fatalf("%d rules", len(p.Rules))
	}
	in := findRule(p.Rules, func(r agentprotocol.FirewallRule) bool { return r.Source == "198.51.100.23" })
	if in == nil || in.Action != "drop" || in.Packets != 17 || in.Bytes != 1020 || in.Direction != "in" || in.Chain != "INPUT" {
		t.Fatalf("drop rule %+v", in)
	}
	ssh := findRule(p.Rules, func(r agentprotocol.FirewallRule) bool { return r.Ports == "22" })
	if ssh == nil || ssh.Comment != "SSH from anywhere" || ssh.Proto != "tcp" || !ssh.Expressed {
		t.Fatalf("ssh rule %+v", ssh)
	}
	if est := p.Rules[0]; est.State != "related,established" {
		t.Fatalf("state %+v", est)
	}
	if web := findRule(p.Rules, func(r agentprotocol.FirewallRule) bool { return r.Ports == "80,443" }); web == nil {
		t.Fatal("multiport rule missing")
	}
	if set := findRule(p.Rules, func(r agentprotocol.FirewallRule) bool { return r.Set == "crowdsec-blacklists" }); set == nil || set.Action != "drop" {
		t.Fatalf("set rule %+v", set)
	}
	if neg := findRule(p.Rules, func(r agentprotocol.FirewallRule) bool { return r.Ports == "9100" }); neg == nil || neg.Expressed || neg.Action != "reject" {
		t.Fatalf("negated rule %+v", neg)
	}
	du := findRule(p.Rules, func(r agentprotocol.FirewallRule) bool { return r.Chain == "DOCKER-USER" && r.Source != "" })
	if du == nil || du.Source != "192.0.2.66" || du.Direction != "forward" {
		t.Fatalf("DOCKER-USER rule %+v", du)
	}
	if nat := findRule(p.Rules, func(r agentprotocol.FirewallRule) bool { return r.Table == "nat" }); nat == nil || nat.Action != "nat" || nat.Target != "masquerade" {
		t.Fatalf("nat rule %+v", nat)
	}
	pol := map[string]string{}
	for _, x := range p.Policies {
		pol[x.Scope] = x.Policy
	}
	if pol["ip filter INPUT"] != "drop" || pol["ip filter OUTPUT"] != "accept" || pol["ip nat PREROUTING"] != "accept" {
		t.Fatalf("policies %v", pol)
	}
}

func TestParseUFW(t *testing.T) {
	conf := "# /etc/ufw/ufw.conf\nENABLED=yes\nLOGLEVEL=low\n"
	defaults := "IPV6=yes\nDEFAULT_INPUT_POLICY=\"DROP\"\nDEFAULT_OUTPUT_POLICY=\"ACCEPT\"\nDEFAULT_FORWARD_POLICY=\"DROP\"\n"
	p := parseUFW(conf, defaults, fixture(t, "ufw-user.rules"), "### tuple ### allow tcp 22 ::/0 any ::/0 in\n")
	if !p.Enabled || p.LogLevel != "low" || len(p.Policies) != 3 || p.Policies[0].Policy != "drop" {
		t.Fatalf("ufw %+v", p)
	}
	if len(p.Rules) != 8 {
		t.Fatalf("%d rules: %+v", len(p.Rules), p.Rules)
	}
	r := p.Rules
	if r[0].Action != "accept" || r[0].Ports != "22" || r[0].Proto != "tcp" || r[0].Source != "" || r[0].Direction != "in" {
		t.Fatalf("ssh %+v", r[0])
	}
	if r[1].Target != "WWW Secure" {
		t.Fatalf("app %+v", r[1])
	}
	if r[2].Action != "drop" || r[2].Source != "203.0.113.5" || r[2].Proto != "" {
		t.Fatalf("deny %+v", r[2])
	}
	if r[3].Target != "limit" || r[3].InInterface != "eth0" || r[3].Comment != "backup ssh" {
		t.Fatalf("limit %+v", r[3])
	}
	if r[4].Direction != "out" || !r[4].Log || r[4].Action != "drop" {
		t.Fatalf("deny_log %+v", r[4])
	}
	if r[5].Direction != "forward" || r[5].InInterface != "eth0" || r[5].OutIface != "docker0" || r[5].Destination != "10.0.0.5" {
		t.Fatalf("route %+v", r[5])
	}
	if r[6].Ports != "60000-61000" || r[6].Proto != "udp" {
		t.Fatalf("range %+v", r[6])
	}
	if r[7].Family != "ip6" {
		t.Fatalf("v6 %+v", r[7])
	}
	if off := parseUFW("ENABLED=no\n", ""); off.Enabled {
		t.Fatal("disabled UFW read as enabled")
	}
}

func TestParseFirewalld(t *testing.T) {
	zones := parseFirewalldZones(fixture(t, "firewalld-zones.txt"))
	if len(zones) != 3 || !zones[1].Default || !zones[1].Active || zones[0].Active || len(zones[1].Rich) != 3 {
		t.Fatalf("zones %+v", zones)
	}
	pol, rules := firewalldRules(zones)
	if len(pol) != 2 || pol[0].Scope != "zone public" || pol[1].Policy != "accept" {
		t.Fatalf("policies %+v", pol)
	}
	// public: 2 services, 2 ports, 3 rich rules; trusted: 1 source.
	if len(rules) != 8 {
		t.Fatalf("%d rules: %+v", len(rules), rules)
	}
	if r := findRule(rules, func(r agentprotocol.FirewallRule) bool { return r.Target == "service ssh" }); r == nil || r.InInterface != "eth0" {
		t.Fatalf("service %+v", r)
	}
	if r := findRule(rules, func(r agentprotocol.FirewallRule) bool { return r.Ports == "51820" }); r == nil || r.Proto != "udp" {
		t.Fatalf("port %+v", r)
	}
	if r := findRule(rules, func(r agentprotocol.FirewallRule) bool { return r.Source == "198.51.100.44" }); r == nil || r.Action != "reject" || r.Family != "ip" {
		t.Fatalf("rich reject %+v", r)
	}
	if r := findRule(rules, func(r agentprotocol.FirewallRule) bool { return r.Source == "10.0.0.0/8" }); r == nil || r.Ports != "9100" || r.Proto != "tcp" || r.Action != "accept" {
		t.Fatalf("rich port %+v", r)
	}
	if r := findRule(rules, func(r agentprotocol.FirewallRule) bool { return r.Source == "192.168.10.0/24" }); r == nil || r.Chain != "trusted" {
		t.Fatalf("source binding %+v", r)
	}
}

func TestParseFirewallLog(t *testing.T) {
	var events []agentprotocol.FirewallEvent
	for _, line := range strings.Split(fixture(t, "ufw.log"), "\n") {
		if ev, ok := parseFirewallLogLine(line, 2026, time.UTC); ok {
			events = append(events, ev)
		}
	}
	if len(events) != 5 {
		t.Fatalf("%d events: %+v", len(events), events)
	}
	first := events[0]
	if first.Action != "block" || first.Rule != "UFW BLOCK" || first.Source != "203.0.113.50" || first.Destination != "198.51.100.10" ||
		first.Port != 22 || first.Proto != "tcp" || first.InInterface != "eth0" || !first.At.Equal(time.Date(2026, 12, 10, 9, 59, 58, 0, time.UTC)) {
		t.Fatalf("syslog line %+v", first)
	}
	if events[1].Action != "log" || events[1].Rule != "UFW AUDIT" || events[1].At.Second() != 1 {
		t.Fatalf("audit %+v", events[1])
	}
	if events[2].Action != "allow" || events[2].Source != "2001:db8::5" {
		t.Fatalf("v6 %+v", events[2])
	}
	if events[3].Rule != "UFW LIMIT BLOCK" || events[3].Action != "block" || events[3].Port != 2222 {
		t.Fatalf("limit %+v", events[3])
	}
	if events[4].Rule != "nft drop" || events[4].Action != "block" || events[4].Proto != "udp" {
		t.Fatalf("plain prefix %+v", events[4])
	}
}

func TestSampleEvents(t *testing.T) {
	all := make([]agentprotocol.FirewallEvent, 1000)
	for i := range all {
		all[i].Port = i
	}
	kept, dropped := sampleEvents(all, 100)
	if len(kept) != 100 || dropped != 900 || kept[0].Port != 0 || kept[99].Port != 990 {
		t.Fatalf("kept %d dropped %d", len(kept), dropped)
	}
	if kept, dropped = sampleEvents(nil, 10); kept == nil || dropped != 0 {
		t.Fatal("empty sample")
	}
}

// TestReadFirewall runs the whole read against recorded output: only the
// commands of the allow-list run, Docker's published ports under UFW are
// warned about, and an engine whose command fails says so.
func TestReadFirewall(t *testing.T) {
	files := map[string]string{
		"etc/ufw/ufw.conf":   "ENABLED=yes\nLOGLEVEL=off\n",
		"etc/default/ufw":    "DEFAULT_INPUT_POLICY=\"DROP\"\n",
		"etc/ufw/user.rules": fixture(t, "ufw-user.rules"),
	}
	var ran []string
	h := hostSources{
		run: func(_ context.Context, name string) (string, error) {
			if _, ok := firewallCommands[name]; !ok {
				t.Fatalf("ran %q, which is not in the allow-list", name)
			}
			ran = append(ran, name)
			switch name {
			case "nft":
				return fixture(t, "nft-ruleset.json"), nil
			case "iptables-save":
				return fixture(t, "iptables-save.txt"), nil
			case "ip6tables-save":
				return "", errors.New("exit status 1")
			case "nft-version":
				return "nftables v1.0.6 (Lester Gooch #5)\n", nil
			}
			return "", errors.New("not found")
		},
		file: func(rel string, _ int64) (string, bool) { v, ok := files[rel]; return v, ok },
		binary: func(name string) bool {
			return name == "nft" || name == "iptables-save" || name == "ip6tables-save"
		},
		published: func(context.Context) []agentprotocol.PublishedPort {
			return []agentprotocol.PublishedPort{{Container: "web", HostPort: 8080, Port: 80, Proto: "tcp"}}
		},
	}
	res := readFirewall(context.Background(), h)
	byID := map[string]agentprotocol.FirewallEngine{}
	for _, e := range res.Engines {
		byID[e.ID] = e
	}
	if res.State != agentprotocol.FirewallOK || byID["nftables"].State != "ok" || byID["ufw"].State != "ok" || byID["ip6tables"].State != "error" ||
		byID["docker"].State != "ok" || byID["firewalld"].State != "not_installed" || byID["crowdsec"].State != "not_installed" {
		t.Fatalf("engines %+v", byID)
	}
	if byID["ufw"].Message == "" {
		t.Fatal("UFW logging off not mentioned")
	}
	if res.Controlling != "ufw" || len(res.Conflicts) != 1 || !strings.Contains(res.Conflicts[0], "bypass UFW") {
		t.Fatalf("controlling %q conflicts %v", res.Controlling, res.Conflicts)
	}
	if res.Digest == "" || len(res.Rules) != 8+13+7 {
		t.Fatalf("digest %q, %d rules", res.Digest, len(res.Rules))
	}
	// Counters do not change the digest; rules do.
	again := readFirewall(context.Background(), h)
	if again.Digest != res.Digest {
		t.Fatal("digest not stable")
	}
	for _, n := range ran {
		if strings.Contains(strings.Join(firewallCommands[n], " "), "-F") || strings.Contains(strings.Join(firewallCommands[n], " "), "--add") {
			t.Fatalf("command %q changes the firewall", n)
		}
	}
}

// TestFirewallCommandsReadOnly keeps the allow-list to reading commands.
func TestFirewallCommandsReadOnly(t *testing.T) {
	for name, argv := range firewallCommands {
		joined := " " + strings.Join(argv, " ") + " "
		for _, bad := range []string{" -A ", " -D ", " -I ", " -F ", " -X ", " -P ", " flush ", " add ", " delete ", " insert ", " --add", " --remove", " --reload", " --permanent", " -f ", "sh ", "bash"} {
			if strings.Contains(joined, bad) {
				t.Fatalf("%s runs %q", name, joined)
			}
		}
	}
}

func TestFirewallStateWithoutHostRoot(t *testing.T) {
	c := &Client{}
	res := c.firewallState(context.Background(), agentprotocol.Task{Kind: agentprotocol.FirewallStateTask})
	if res.State != agentprotocol.FirewallUnavailable || !strings.Contains(res.Message, "-host-root") {
		t.Fatalf("%+v", res)
	}
}

func FuzzParseNftJSON(f *testing.F) {
	f.Add(fixture(f, "nft-ruleset.json"))
	f.Add(`{"nftables":[{"rule":{"expr":[{"match":{"left":{"payload":{}},"right":{"prefix":{"addr":1}}}}]}}]}`)
	f.Fuzz(func(t *testing.T, s string) { _, _ = parseNftJSON(s) })
}

func FuzzParseIptablesSave(f *testing.F) {
	f.Add(fixture(f, "iptables-save.txt"))
	f.Add("[1:2] -A X \"unterminated")
	f.Fuzz(func(t *testing.T, s string) { _ = parseIptablesSave(s, agentprotocol.EngineIptables) })
}

func FuzzParseUFW(f *testing.F) {
	f.Add(fixture(f, "ufw-user.rules"))
	f.Add("### tuple ### allow tcp 22 0.0.0.0/0 any 0.0.0.0/0 in comment=zz")
	f.Fuzz(func(t *testing.T, s string) { _ = parseUFW("ENABLED=yes", "", s) })
}

func FuzzParseFirewalld(f *testing.F) {
	f.Add(fixture(f, "firewalld-zones.txt"))
	f.Fuzz(func(t *testing.T, s string) { _, _ = firewalldRules(parseFirewalldZones(s)) })
}

func FuzzParseFirewallLog(f *testing.F) {
	for _, line := range strings.Split(fixture(f, "ufw.log"), "\n") {
		f.Add(line)
	}
	f.Fuzz(func(t *testing.T, s string) { _, _ = parseFirewallLogLine(s, 2026, time.UTC) })
}
