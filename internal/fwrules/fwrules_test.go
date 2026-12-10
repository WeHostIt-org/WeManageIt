package fwrules

import (
	"errors"
	"fmt"
	"os"
	"reflect"
	"regexp"
	"strings"
	"testing"
)

// fixtureRuleset is the rule set testdata/managed.nft.json lists and
// testdata/managed.nft renders.
func fixtureRuleset() Ruleset {
	return Ruleset{InputPolicy: Drop, Rules: []Rule{
		{ID: "ssh", Direction: In, Action: Accept, Proto: TCP, Ports: []PortRange{{22, 22}}, Remote: []string{"203.0.113.7", "198.51.100.0/24", "2001:db8:10::/48"}, Comment: "SSH from the office"},
		{ID: "game", Direction: In, Action: Accept, Proto: UDP, Ports: []PortRange{{28000, 28000}, {27015, 27030}}, Log: true, Comment: "Game server"},
		{ID: "no-smtp", Direction: Out, Action: Reject, Proto: TCP, Ports: []PortRange{{25, 25}}},
		{ID: "containers", Direction: In, Action: Accept, Interface: "br-*"},
		{ID: "icmpv6", Direction: In, Action: Accept, Proto: ICMPv6},
	}}
}

func readFixture(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return strings.ReplaceAll(string(b), "\r\n", "\n")
}

// TestRenderFixture: the script is what nft(8) documents, and the golden
// file is kept in sync with it.
func TestRenderFixture(t *testing.T) {
	rs, err := Normalize(fixtureRuleset())
	if err != nil {
		t.Fatal(err)
	}
	got := Render(rs)
	if want := readFixture(t, "managed.nft"); got != want {
		t.Fatalf("rendered:\n%s\nwant:\n%s", got, want)
	}
	for _, bad := range []string{"flush ruleset", "hook forward", "hook prerouting", "hook postrouting", "table ip ", "table ip6 "} {
		if strings.Contains(got, bad) {
			t.Fatalf("the script touches more than its own table: %q", bad)
		}
	}
	if RenderRemove() != "add table inet wmi_managed\ndelete table inet wmi_managed\n" {
		t.Fatal(RenderRemove())
	}
}

// TestParseFixture reads nft's JSON listing (libnftables-json(5)) of the
// same table back into the model, merging a rule split by address family.
func TestParseFixture(t *testing.T) {
	rs, present, err := Parse([]byte(readFixture(t, "managed.nft.json")))
	if err != nil || !present {
		t.Fatal(present, err)
	}
	want, _ := Normalize(fixtureRuleset())
	if !reflect.DeepEqual(rs, want) {
		t.Fatalf("parsed %+v\nwant %+v", rs, want)
	}
	if Digest(&rs) != Digest(&want) || Digest(nil) != DigestAbsent {
		t.Fatal("digests")
	}
}

// TestParseRefusesForeign: a rule added by hand, another table or chain,
// or a changed built-in rule is not taken for WeManageIt's own.
func TestParseRefusesForeign(t *testing.T) {
	if _, present, err := Parse([]byte(readFixture(t, "foreign.nft.json"))); err == nil || !present {
		t.Fatalf("a rule written by hand was read as WeManageIt's: %v", err)
	}
	good := readFixture(t, "managed.nft.json")
	for name, change := range map[string][2]string{
		"other table":      {`"name": "wmi_managed", "handle": 7`, `"name": "filter", "handle": 7`},
		"forward chain":    {`"name": "output", "handle": 2, "type": "filter", "hook": "output"`, `"name": "output", "handle": 2, "type": "filter", "hook": "forward"`},
		"loopback changed": {`"right": "lo"}}, {"accept": null}]}}, {"rule": {"family": "inet", "table": "wmi_managed", "chain": "input", "handle": 4`, `"right": "eth0"}}, {"accept": null}]}}, {"rule": {"family": "inet", "table": "wmi_managed", "chain": "input", "handle": 4`},
		"jump":             {`{"reject": null}`, `{"jump": {"target": "elsewhere"}}`},
		"priority":         {`"hook": "input", "prio": 10`, `"hook": "input", "prio": -300`},
		"output policy":    {`"hook": "output", "prio": 10, "policy": "accept"`, `"hook": "output", "prio": 10, "policy": "drop"`},
	} {
		raw := strings.Replace(good, change[0], change[1], 1)
		if raw == good {
			t.Fatalf("%s: fixture text not found", name)
		}
		if _, _, err := Parse([]byte(raw)); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	// No table at all.
	if _, present, err := Parse([]byte(`{"nftables":[{"metainfo":{"version":"1.0.6"}}]}`)); err != nil || present {
		t.Fatal("an empty listing", present, err)
	}
}

// TestRoundTrip: what Render writes, nft lists back as the same model.
func TestRoundTrip(t *testing.T) {
	for _, id := range []string{"default-deny", "ssh-admin", "game-server", "pangolin-netbird"} {
		rs, err := Template(id, []string{"198.51.100.0/24", "2001:db8::/32"}, PortRange{27015, 27030})
		if err != nil {
			t.Fatal(id, err)
		}
		got, present, err := Parse(JSON(rs))
		if err != nil || !present || !Equal(&got, &rs) {
			t.Fatalf("%s: %v %+v", id, err, got)
		}
	}
	empty, _ := Normalize(Ruleset{})
	if got, _, err := Parse(JSON(empty)); err != nil || !Equal(&got, &empty) {
		t.Fatal("empty", err)
	}
}

// TestNormalizeRefusesInjection: no token can carry quotes, braces,
// semicolons, newlines or anything but what its pattern allows.
func TestNormalizeRefusesInjection(t *testing.T) {
	base := Rule{ID: "r1", Direction: In, Action: Accept, Proto: TCP, Ports: []PortRange{{22, 22}}}
	for name, change := range map[string]func(*Rule){
		"quote in comment":     func(r *Rule) { r.Comment = `x" ; flush ruleset ; "` },
		"newline in comment":   func(r *Rule) { r.Comment = "a\nflush ruleset" },
		"brace in comment":     func(r *Rule) { r.Comment = "a } table ip x {" },
		"long comment":         func(r *Rule) { r.Comment = strings.Repeat("a", 65) },
		"quote in interface":   func(r *Rule) { r.Interface = `eth0"` },
		"long interface":       func(r *Rule) { r.Interface = "abcdefghijklmnop" },
		"bare wildcard":        func(r *Rule) { r.Interface = "*" },
		"inner wildcard":       func(r *Rule) { r.Interface = "e*h0" },
		"id with space":        func(r *Rule) { r.ID = "a b" },
		"id upper":             func(r *Rule) { r.ID = "SSH" },
		"address with zone":    func(r *Rule) { r.Remote = []string{"fe80::1%eth0"} },
		"address with set":     func(r *Rule) { r.Remote = []string{"1.2.3.4, 5.6.7.8"} },
		"name for address":     func(r *Rule) { r.Remote = []string{"example.com"} },
		"port zero":            func(r *Rule) { r.Ports = []PortRange{{0, 0}} },
		"port too high":        func(r *Rule) { r.Ports = []PortRange{{1, 65536}} },
		"range backwards":      func(r *Rule) { r.Ports = []PortRange{{80, 79}} },
		"overlapping ports":    func(r *Rule) { r.Ports = []PortRange{{80, 90}, {85, 85}} },
		"ports without proto":  func(r *Rule) { r.Proto = "" },
		"ports with icmp":      func(r *Rule) { r.Proto = ICMP },
		"icmp with ipv6":       func(r *Rule) { r.Proto, r.Ports, r.Remote = ICMP, nil, []string{"2001:db8::1"} },
		"unknown proto":        func(r *Rule) { r.Proto = "sctp" },
		"unknown action":       func(r *Rule) { r.Action = "jump" },
		"unknown direction":    func(r *Rule) { r.Direction = "forward" },
		"too many addresses":   func(r *Rule) { r.Remote = make([]string, MaxRemotes+1) },
		"too many port ranges": func(r *Rule) { r.Ports = make([]PortRange, MaxPorts+1) },
	} {
		r := base
		change(&r)
		if _, err := Normalize(Ruleset{InputPolicy: Accept, Rules: []Rule{r}}); err == nil {
			t.Errorf("%s accepted", name)
		}
	}
	if _, err := Normalize(Ruleset{InputPolicy: "reject"}); err == nil {
		t.Error("policy reject accepted")
	}
	if _, err := Normalize(Ruleset{Rules: []Rule{base, base}}); err == nil {
		t.Error("a duplicate ID accepted")
	}
	// Canonical forms.
	r := base
	r.Remote = []string{"::ffff:203.0.113.9", "198.51.100.77/24", "198.51.100.0/24"}
	rs, err := Normalize(Ruleset{Rules: []Rule{r}})
	if err != nil || strings.Join(rs.Rules[0].Remote, ",") != "198.51.100.0/24,203.0.113.9" || rs.InputPolicy != Accept {
		t.Fatalf("%v %+v", err, rs)
	}
}

// TestCheck evaluates management paths against the resulting ruleset.
func TestCheck(t *testing.T) {
	office := []string{"198.51.100.0/24"}
	deny, _ := Template("default-deny", office, PortRange{})
	probes := []Probe{
		{Name: "SSH from the office", Direction: In, Proto: TCP, Remote: "198.51.100.0/24", Port: 22},
		{Name: "Loopback", Direction: In, Proto: TCP, Remote: "127.0.0.1", Interface: "lo"},
		{Name: "Replies from Core", Direction: In, Proto: TCP, Remote: "203.0.113.10", Established: true},
		{Name: "Agent to Core", Direction: Out, Proto: TCP, Remote: "203.0.113.10", Port: 443},
		{Name: "Neighbour discovery", Direction: In, Proto: ICMPv6, Remote: "fe80::/10"},
	}
	if b := Check(deny, probes); len(b) != 0 {
		t.Fatalf("blocked %+v", b)
	}
	// SSH from an address outside the office is dropped by the default.
	if b := Check(deny, []Probe{{Name: "SSH from home", Direction: In, Proto: TCP, Remote: "192.0.2.5", Port: 22}}); len(b) != 1 || !strings.Contains(b[0].Rule, "default") {
		t.Fatalf("%+v", b)
	}
	// A range is allowed only as a whole.
	if b := Check(deny, []Probe{{Name: "wide", Direction: In, Proto: TCP, Remote: "198.51.0.0/16", Port: 22}}); len(b) != 1 {
		t.Fatal("a wider range passed")
	}
	// A drop that may match blocks, before an accept that would.
	rs, _ := Normalize(Ruleset{InputPolicy: Accept, Rules: []Rule{
		{ID: "no-out", Direction: Out, Action: Drop, Proto: TCP, Remote: []string{"203.0.113.0/24"}},
		{ID: "maybe-iface", Direction: In, Action: Drop, Interface: "eth1"},
	}})
	b := Check(rs, probes)
	if len(b) != 3 || b[0].Probe.Name != "SSH from the office" || b[1].Probe.Name != "Agent to Core" || b[2].Probe.Name != "Neighbour discovery" {
		t.Fatalf("%+v", b)
	}
	// Loopback and established are accepted whatever the rules say.
	all, _ := Normalize(Ruleset{InputPolicy: Drop, Rules: []Rule{{ID: "x", Direction: In, Action: Drop}}})
	if b := Check(all, probes[1:3]); len(b) != 0 {
		t.Fatalf("%+v", b)
	}
	if ValidateProbes([]Probe{{Direction: "forward", Proto: TCP, Remote: "1.2.3.4"}}) == nil || ValidateProbes(probes) != nil {
		t.Fatal("probe validation")
	}
}

func TestDiff(t *testing.T) {
	a := "a\nb\nc\n"
	b := "a\nc\nd\n"
	d := Diff(a, b)
	var s []string
	for _, l := range d {
		s = append(s, l.Op+l.Text)
	}
	if strings.Join(s, "|") != " a|-b| c|+d" {
		t.Fatal(s)
	}
	if added, removed := Changed(d); added != 1 || removed != 1 {
		t.Fatal(added, removed)
	}
	if len(Diff("", "")) != 0 {
		t.Fatal("empty")
	}
}

// FuzzParse: no listing makes Parse panic, and whatever it accepts renders
// to a script built only from validated tokens.
func FuzzParse(f *testing.F) {
	for _, name := range []string{"managed.nft.json", "foreign.nft.json"} {
		b, _ := os.ReadFile("testdata/" + name)
		f.Add(b)
	}
	f.Add([]byte(`{"nftables":[]}`))
	f.Fuzz(func(t *testing.T, raw []byte) {
		rs, present, err := Parse(raw)
		if err != nil || !present {
			return
		}
		again, err := Normalize(rs)
		if err != nil || !Equal(&again, &rs) {
			t.Fatalf("accepted a listing that does not normalise: %v", err)
		}
		if s := Render(rs); strings.Count(s, "table inet wmi_managed") != 3 {
			t.Fatalf("script names another table:\n%s", s)
		}
	})
}

// ruleLineRE is every line a rule may render to: nothing but the matches,
// counter, log, verdict and comment Render writes, from validated tokens.
var ruleLineRE = regexp.MustCompile(`^\t\t(?:[io]ifname "[A-Za-z0-9_.-]{1,15}\*?" )?(?:ip6? [sd]addr (?:[0-9a-f.:/]+|\{ [0-9a-f.:/]+(?:, [0-9a-f.:/]+)+ \}) )?(?:(?:tcp|udp) dport (?:[0-9]+(?:-[0-9]+)?|\{ [0-9]+(?:-[0-9]+)?(?:, [0-9]+(?:-[0-9]+)?)+ \}) |meta l4proto (?:tcp|udp|icmp|ipv6-icmp) )?counter (?:log prefix "wmi:[a-z0-9-]{1,24} " )?(?:accept|drop|reject) comment "wmi:[a-z0-9-]{1,24}(?: [A-Za-z0-9 _.,:/()+@#-]{1,64})?"$`)

// scriptLinesOK checks a script line by line against what Render may
// write: the fixed head that replaces only WeManageIt's table, the two
// chains with their fixed type, hook and priority, the built-in rules, and
// rule lines that match ruleLineRE.
func scriptLinesOK(s string, policy string) error {
	fixed := []string{
		"add table inet wmi_managed", "delete table inet wmi_managed", "table inet wmi_managed {",
		"\tchain input {", "\t\ttype filter hook input priority 10; policy " + policy + ";",
		"\t\tiif \"lo\" accept comment \"wmi:loopback\"", "\t\tct state established,related accept comment \"wmi:established\"",
	}
	lines := strings.Split(strings.TrimSuffix(s, "\n"), "\n")
	for i, want := range fixed {
		if i >= len(lines) || lines[i] != want {
			return fmt.Errorf("line %d is %q, want %q", i+1, lines[min(i, len(lines)-1)], want)
		}
	}
	out := false
	for i := len(fixed); i < len(lines); i++ {
		l := lines[i]
		switch {
		case l == "\t}" && !out:
			if i+4 >= len(lines) || lines[i+1] != "\tchain output {" || lines[i+2] != "\t\ttype filter hook output priority 10; policy accept;" ||
				lines[i+3] != "\t\toif \"lo\" accept comment \"wmi:loopback\"" || lines[i+4] != "\t\tct state established,related accept comment \"wmi:established\"" {
				return fmt.Errorf("the output chain is not as written at line %d", i+2)
			}
			out, i = true, i+4
		case l == "\t}" && out:
			if i != len(lines)-2 || lines[i+1] != "}" {
				return fmt.Errorf("text after the table at line %d", i+2)
			}
			return nil
		case !ruleLineRE.MatchString(l):
			return fmt.Errorf("line %d is not a rule line: %q", i+1, l)
		}
	}
	return errors.New("the table is not closed")
}

// FuzzRender: whatever any field of a rule holds, a rule set that passes
// Normalize renders only lines from the fixed grammar, so it cannot touch
// another table or change a chain's type, hook, priority or policy, and it
// reads back from nft's listing as itself.
func FuzzRender(f *testing.F) {
	f.Add("ssh", "in", "accept", "tcp", "eth0", "SSH", "198.51.100.0/24", "2001:db8::/32", 22, 22, true, "drop")
	f.Add("x", "out", "reject", "udp", "br-*", `a"; flush ruleset; table ip x {`, "0.0.0.0/0", "::/0", 1, 65535, false, "accept")
	f.Add("y", "in", "drop", "icmpv6", "wg0", "include \"/etc/x\"", "fe80::/10", "::ffff:1.2.3.4", 0, 0, false, "drop")
	f.Add("z", "in", "drop", "", "", "define $x = 1", "", "", 0, 0, true, "")
	f.Fuzz(func(t *testing.T, id, dir, action, proto, iface, comment, a1, a2 string, from, to int, log bool, policy string) {
		r := Rule{ID: id, Direction: dir, Action: action, Proto: proto, Interface: iface, Comment: comment, Log: log}
		for _, a := range []string{a1, a2} {
			if a != "" {
				r.Remote = append(r.Remote, a)
			}
		}
		if from != 0 || to != 0 {
			r.Ports = []PortRange{{from, to}}
		}
		rs, err := Normalize(Ruleset{InputPolicy: policy, Rules: []Rule{r, {ID: "last", Direction: Out, Action: Accept}}})
		if err != nil {
			return
		}
		s := Render(rs)
		if err := scriptLinesOK(s, rs.InputPolicy); err != nil {
			t.Fatalf("%v\n%s", err, s)
		}
		if got, present, err := Parse(JSON(rs)); err != nil || !present || !Equal(&got, &rs) {
			t.Fatalf("round trip: %v", err)
		}
	})
}

// TestRenderGrammar runs the line grammar over the templates and the
// injection attempts that Normalize must refuse, including Unicode
// look-alikes of quotes, semicolons and letters.
func TestRenderGrammar(t *testing.T) {
	for _, id := range []string{"default-deny", "ssh-admin", "game-server", "pangolin-netbird"} {
		rs, err := Template(id, []string{"198.51.100.0/24", "2001:db8::/32"}, PortRange{27015, 27030})
		if err != nil {
			t.Fatal(err)
		}
		if err := scriptLinesOK(Render(rs), rs.InputPolicy); err != nil {
			t.Fatalf("%s: %v", id, err)
		}
	}
	base := Rule{ID: "r1", Direction: In, Action: Drop}
	for name, change := range map[string]func(*Rule){
		"fullwidth quote in comment":  func(r *Rule) { r.Comment = "a＂b" },
		"right quote in comment":      func(r *Rule) { r.Comment = "a”b" },
		"greek question mark":         func(r *Rule) { r.Comment = "a; flush ruleset" },
		"cyrillic letter in iface":    func(r *Rule) { r.Interface = "еth0" },
		"cyrillic letter in id":       func(r *Rule) { r.ID = "rе" },
		"variable in comment":         func(r *Rule) { r.Comment = "$x" },
		"line separator in comment":   func(r *Rule) { r.Comment = "a b" },
		"nul in interface":            func(r *Rule) { r.Interface = "eth0\x00" },
		"backslash in comment":        func(r *Rule) { r.Comment = `a\"b` },
		"long id":                     func(r *Rule) { r.ID = strings.Repeat("a", 25) },
		"very long address":           func(r *Rule) { r.Remote = []string{strings.Repeat("1", 5000)} },
		"address with trailing junk":  func(r *Rule) { r.Remote = []string{"1.2.3.4/32 }"} },
		"direction with chain":        func(r *Rule) { r.Direction = "in; chain x" },
		"policy-like action":          func(r *Rule) { r.Action = "accept;" },
		"protocol with statement":     func(r *Rule) { r.Proto = "tcp flush" },
		"interface with set":          func(r *Rule) { r.Interface = "{eth0}" },
		"interface dash dash":         func(r *Rule) { r.Interface = "--" + strings.Repeat("x", 14) },
		"comment with only brackets":  func(r *Rule) { r.Comment = "[]" },
		"comment with angle brackets": func(r *Rule) { r.Comment = "<x>" },
	} {
		r := base
		change(&r)
		if _, err := Normalize(Ruleset{InputPolicy: Accept, Rules: []Rule{r}}); err == nil {
			t.Errorf("%s accepted", name)
		}
	}
	if _, err := Normalize(Ruleset{InputPolicy: "drop; flush ruleset"}); err == nil {
		t.Error("a policy with a statement accepted")
	}
}

// FuzzNormalize: a comment or interface that passes never breaks out of
// its quotes in the script.
func FuzzNormalize(f *testing.F) {
	f.Add("SSH", "eth0", "203.0.113.0/24")
	f.Add(`a"b`, "br-*", "2001:db8::/32")
	f.Fuzz(func(t *testing.T, comment, iface, addr string) {
		rs, err := Normalize(Ruleset{InputPolicy: Drop, Rules: []Rule{{ID: "r", Direction: In, Action: Drop, Comment: comment, Interface: iface, Remote: []string{addr}}}})
		if err != nil {
			return
		}
		s := Render(rs)
		if strings.Count(s, "\"")%2 != 0 || strings.ContainsAny(rs.Rules[0].Comment+rs.Rules[0].Interface, "\"\\;{}\n\r") {
			t.Fatalf("unsafe token in %q", s)
		}
		if got, _, err := Parse(JSON(rs)); err != nil || !Equal(&got, &rs) {
			t.Fatalf("round trip: %v", err)
		}
	})
}
