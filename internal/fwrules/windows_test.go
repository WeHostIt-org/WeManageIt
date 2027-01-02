package fwrules

import (
	"net/netip"
	"strings"
	"testing"
)

// decide is what Windows does with traffic: blocking wins, then allowing,
// and otherwise its default, "".
func decide(rules []WinRule, dir string, protocol int, remote string, port int) string {
	a, verdict := netip.MustParseAddr(remote), ""
	for _, r := range rules {
		if r.Direction != dir || r.Protocol != WinAny && r.Protocol != protocol {
			continue
		}
		in := r.Remote == ""
		for s := range strings.SplitSeq(r.Remote, ",") {
			if from, to, ok := strings.Cut(s, "-"); ok {
				in = in || netip.MustParseAddr(from).Compare(a) <= 0 && a.Compare(netip.MustParseAddr(to)) <= 0 && a.Is4() == netip.MustParseAddr(to).Is4()
			}
		}
		if r.Ports != "" {
			hit := false
			for p := range strings.SplitSeq(r.Ports, ",") {
				from, to, is := strings.Cut(p, "-")
				if !is {
					to = from
				}
				hit = hit || atoi(from) <= port && port <= atoi(to)
			}
			in = in && hit
		}
		if in && !r.Allow {
			return Drop
		}
		if in {
			verdict = Accept
		}
	}
	return verdict
}

func atoi(s string) (n int) {
	for _, c := range s {
		n = n*10 + int(c-'0')
	}
	return n
}

// Windows has no order, so each rule set must come out meaning what its
// order says.
func TestWindowsRulesKeepTheOrder(t *testing.T) {
	rs, err := Normalize(Ruleset{Engine: Windows, Rules: []Rule{
		{ID: "bad", Direction: In, Action: Drop, Remote: []string{"10.0.0.66"}},
		{ID: "rdp", Direction: In, Action: Accept, Proto: TCP, Ports: []PortRange{{3389, 3389}}, Remote: []string{"10.0.0.0/24", "fd00::/8"}},
		{ID: "web", Direction: In, Action: Accept, Proto: TCP, Ports: []PortRange{{80, 80}, {443, 443}}},
		{ID: "ping", Direction: In, Action: Accept, Proto: ICMP, Remote: []string{"10.0.0.0/8"}},
		{ID: "rest", Direction: In, Action: Drop},
		{ID: "mail", Direction: Out, Action: Drop, Proto: TCP, Ports: []PortRange{{25, 25}}, Comment: "No mail"},
	}})
	if err != nil {
		t.Fatal(err)
	}
	rules := WindowsRules(rs)
	numbers := map[string]int{TCP: 6, UDP: 17, ICMP: 1, ICMPv6: 58}
	for _, remote := range []string{"10.0.0.5", "10.0.0.66", "10.0.0.255", "10.0.1.0", "10.9.9.9", "9.255.255.255", "11.0.0.0", "203.0.113.5", "fd00::1", "fc00::1", "2001:db8::1", "0.0.0.0", "255.255.255.255"} {
		v6 := strings.Contains(remote, ":")
		for proto, n := range numbers {
			if proto == ICMP && v6 || proto == ICMPv6 && !v6 {
				continue
			}
			for _, port := range []int{1, 25, 79, 80, 81, 443, 3388, 3389, 3390, 65535} {
				p := Probe{Direction: In, Proto: proto, Remote: remote, Port: port}
				if n == 1 || n == 58 {
					p.Port = 0
				}
				want, _ := Evaluate(rs, p)
				if got := decide(rules, In, n, remote, port); got != want {
					t.Errorf("in %s %s %d: %q, want %q", proto, remote, port, got, want)
				}
			}
		}
		if got := decide(rules, In, 47, remote, 0); got != Drop {
			t.Errorf("GRE from %s: %q", remote, got)
		}
	}
	if decide(rules, Out, 6, "203.0.113.5", 25) != Drop || decide(rules, Out, 6, "203.0.113.5", 26) != "" {
		t.Error("outgoing mail")
	}
	if text := RenderTarget(&rs); !strings.Contains(text, "in allow tcp ports 80,443\n") || !strings.Contains(text, "out block tcp ports 25\n") {
		t.Errorf("preview:\n%s", text)
	}
}

func TestWindowsIsolation(t *testing.T) {
	keep := []Probe{{Name: "Remote Desktop from 10.0.0.5", Direction: In, Proto: TCP, Remote: "10.0.0.5", Port: 3389}, {Name: "The agent's connection to Core (203.0.113.9)", Direction: Out, Proto: TCP, Remote: "203.0.113.9", Port: 443}}
	rs, err := Isolation(Windows, keep, false)
	if err != nil {
		t.Fatal(err)
	}
	rules := WindowsRules(rs)
	for _, x := range []struct {
		dir, remote string
		n, port     int
		want        string
	}{{In, "10.0.0.5", 6, 3389, Accept}, {In, "10.0.0.6", 6, 3389, Drop}, {In, "10.0.0.5", 6, 445, Drop}, {Out, "203.0.113.9", 6, 443, Accept}, {Out, "203.0.113.9", 6, 80, Drop},
		{Out, "1.1.1.1", 6, 443, Drop}, {Out, "255.255.255.255", 17, 67, Accept}, {In, "fe80::1", 58, 0, Accept}, {In, "2001:db8::1", 58, 0, Drop}, {Out, "1.1.1.1", 17, 443, Drop}} {
		if got := decide(rules, x.dir, x.n, x.remote, x.port); got != x.want {
			t.Errorf("%s %s %d/%d: %q, want %q", x.dir, x.remote, x.n, x.port, got, x.want)
		}
	}
}

func TestWindowsRefuses(t *testing.T) {
	for _, r := range []Rule{{Action: Reject}, {Action: Drop, Interface: "eth0"}, {Action: Drop, Log: true}, {Action: Drop, Direction: Container}} {
		if r.ID = "x"; r.Direction == "" {
			r.Direction = In
		}
		if _, err := Normalize(Ruleset{Engine: Windows, Rules: []Rule{r}}); err == nil {
			t.Errorf("%+v was accepted", r)
		}
	}
}

func TestWindowsAddresses(t *testing.T) {
	for in, want := range map[string]string{"*": "", "10.0.0.0/255.0.0.0": "10.0.0.0-10.255.255.255", "1.2.3.4/255.255.255.255,1.2.3.5": "1.2.3.4-1.2.3.5", "fe80::/10": "fe80::-febf:ffff:ffff:ffff:ffff:ffff:ffff:ffff",
		"0.0.0.0-9.255.255.255": "0.0.0.0-9.255.255.255"} {
		if got, ok := WindowsAddresses(in); got != want || !ok {
			t.Errorf("%s: %q %v", in, got, ok)
		}
	}
	if _, ok := WindowsAddresses("LocalSubnet"); ok {
		t.Error("LocalSubnet is not an address")
	}
}

// The templates and the isolation hold on Windows too.
func TestForWindows(t *testing.T) {
	for _, info := range Templates {
		rs, err := Template(info.ID, []string{"198.51.100.0/24"}, PortRange{27015, 27030})
		if err != nil {
			t.Fatal(err)
		}
		win, err := ForWindows(rs)
		if err != nil || win.Engine != Windows || win.InputPolicy != Accept {
			t.Fatalf("%s: %+v %v", info.ID, win, err)
		}
		desktop := Probe{Direction: In, Proto: TCP, Remote: "198.51.100.7", Port: 3389}
		if v, why := Evaluate(win, desktop); v != Accept || why == "" {
			t.Errorf("%s: Remote Desktop %s %s", info.ID, v, why)
		}
		desktop.Remote = "203.0.113.1"
		if v, _ := Evaluate(win, desktop); info.ID == "ssh-admin" && v != Drop {
			t.Errorf("%s: from elsewhere %s", info.ID, v)
		}
		if len(WindowsRules(win)) == 0 {
			t.Errorf("%s: no rules", info.ID)
		}
	}
	rs, err := Isolation(Windows, []Probe{{Name: "Remote Desktop", Direction: In, Proto: TCP, Remote: "198.51.100.0/24", Port: 3389}, {Name: "Core", Direction: Out, Proto: TCP, Remote: "203.0.113.9", Port: 443}}, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(WindowsRules(rs)) == 0 {
		t.Fatal("no rules")
	}
}
