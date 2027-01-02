package fwrules

import (
	"os"
	"os/exec"
	"reflect"
	"strings"
	"testing"
)

func nativeFixture(t *testing.T, engine string, more ...Rule) Ruleset {
	t.Helper()
	rs, err := Normalize(Ruleset{Engine: engine, Rules: append([]Rule{
		{ID: "ssh", Direction: In, Action: Accept, Proto: TCP, Ports: []PortRange{{22, 22}}, Remote: []string{"203.0.113.7", "2001:db8:10::/48"}, Comment: "SSH from the office"},
		{ID: "game", Direction: In, Action: Drop, Proto: UDP, Ports: []PortRange{{27015, 27030}, {28000, 28000}}, Log: true},
		{ID: "no-smtp", Direction: Out, Action: Reject, Proto: TCP, Ports: []PortRange{{25, 25}}},
	}, more...)})
	if err != nil {
		t.Fatal(err)
	}
	return rs
}

// TestNativeRender: what each engine is given, line by line.
func TestNativeRender(t *testing.T) {
	db := Rule{ID: "db", Direction: Container, Action: Drop, Proto: TCP, Ports: []PortRange{{5432, 5432}, {6000, 6010}}, Remote: []string{"0.0.0.0/0"}}
	want := `*filter
:WMI-INPUT - [0:0]
:WMI-OUTPUT - [0:0]
:WMI-DOCKER - [0:0]
-A WMI-INPUT -i lo -j RETURN
-A WMI-INPUT -m conntrack --ctstate RELATED,ESTABLISHED -j RETURN
-A WMI-INPUT -s 203.0.113.7/32 -p tcp -m tcp --dport 22 -m comment --comment "wmi:ssh SSH from the office" -j ACCEPT
-A WMI-INPUT -p udp -m multiport --dports 27015:27030,28000 -m comment --comment "wmi:game" -j LOG --log-prefix "wmi:game "
-A WMI-INPUT -p udp -m multiport --dports 27015:27030,28000 -m comment --comment "wmi:game" -j DROP
-A WMI-OUTPUT -o lo -j RETURN
-A WMI-OUTPUT -m conntrack --ctstate RELATED,ESTABLISHED -j RETURN
-A WMI-OUTPUT -p tcp -m tcp --dport 25 -m comment --comment "wmi:no-smtp" -j REJECT --reject-with icmp-port-unreachable
-A WMI-DOCKER -m conntrack --ctstate RELATED,ESTABLISHED -j RETURN
-A WMI-DOCKER -p tcp -m conntrack --ctstate DNAT --ctorigdstport 5432 -m comment --comment "wmi:db" -j DROP
-A WMI-DOCKER -p tcp -m conntrack --ctstate DNAT --ctorigdstport 6000:6010 -m comment --comment "wmi:db" -j DROP
COMMIT
`
	if got := ChainScript(nativeFixture(t, IPTables, db), false); got != want {
		t.Fatalf("iptables:\n%s", got)
	}
	six := ChainScript(nativeFixture(t, IPTables, db), true)
	if strings.Contains(six, "203.0.113.7") || strings.Contains(six, "5432") || !strings.Contains(six, "-s 2001:db8:10::/48 -p tcp") || !strings.Contains(six, "icmp6-port-unreachable") {
		t.Fatalf("ip6tables:\n%s", six)
	}
	ufw := UFWBlock(nativeFixture(t, UFW), true)
	if !strings.HasPrefix(ufw, BlockBegin+"\n-A ufw6-before-input -s 2001:db8:10::/48 ") || !strings.Contains(ufw, "\n-A ufw6-before-output -p tcp ") || !strings.HasSuffix(ufw, BlockEnd+"\n") {
		t.Fatalf("ufw:\n%s", ufw)
	}
	in := FirewalldPolicy(nativeFixture(t, Firewalld), In)
	for _, s := range []string{`<policy priority="-100" target="CONTINUE">`, `<rule priority="-31999" family="ipv4">`, `<source address="203.0.113.7`, `<port port="27015-27030" protocol="udp">`, `<log prefix="wmi:game ">`, `<ingress-zone name="ANY">`, `<egress-zone name="HOST">`} {
		if !strings.Contains(in, s) {
			t.Fatalf("firewalld has no %s:\n%s", s, in)
		}
	}
	if strings.Contains(in, `port="25"`) || !strings.Contains(FirewalldPolicy(nativeFixture(t, Firewalld), Out), `port="25"`) {
		t.Fatal("an outgoing rule is in the wrong policy")
	}
}

// TestNativeRefuses: what an engine cannot say is refused, not dropped.
func TestNativeRefuses(t *testing.T) {
	db := Rule{ID: "db", Direction: Container, Action: Drop, Proto: TCP, Ports: []PortRange{{5432, 5432}}}
	iface := Rule{ID: "lan", Direction: In, Action: Accept, Interface: "eth1"}
	for name, rs := range map[string]Ruleset{
		"unknown engine":     {Engine: "pf"},
		"default drop":       {Engine: UFW, InputPolicy: Drop},
		"containers in UFW":  {Engine: UFW, Rules: []Rule{db}},
		"containers there":   {Engine: Firewalld, Rules: []Rule{db}},
		"an interface there": {Engine: Firewalld, Rules: []Rule{iface}},
		"ping to containers": {Rules: []Rule{{ID: "p", Direction: Container, Action: Drop, Proto: ICMP}}},
	} {
		if _, err := Normalize(rs); err == nil {
			t.Errorf("%s was accepted", name)
		}
	}
	for _, e := range NativeEngines {
		if e != Firewalld && e != Windows {
			if _, err := Normalize(Ruleset{Engine: e, Rules: []Rule{iface}}); err != nil {
				t.Errorf("%s: %v", e, err)
			}
		}
	}
	// A rule set for the table keeps the digest it had before engines.
	a, _ := Normalize(fixtureRuleset())
	b := a
	b.Engine = UFW
	if Digest(&a) == Digest(&b) {
		t.Fatal("the engine is not part of the digest")
	}
}

// TestReplaceBlock: WeManageIt's lines go in, are replaced and leave a file
// as it was.
func TestReplaceBlock(t *testing.T) {
	file := "*nat\n:X - [0:0]\nCOMMIT\n*filter\n:ufw-before-input - [0:0]\n-A ufw-before-input -i lo -j ACCEPT\n# don't delete the 'COMMIT' line\nCOMMIT\n"
	one := BlockBegin + "\n-A a\n" + BlockEnd + "\n"
	got, err := ReplaceBlock(file, one, UFWInsertAt)
	if err != nil || !strings.HasSuffix(got, "'COMMIT' line\n"+one+"COMMIT\n") || Block(got) != one {
		t.Fatalf("%v\n%s", err, got)
	}
	if back, err := ReplaceBlock(got, "", UFWInsertAt); err != nil || back != file {
		t.Fatalf("%v\n%s", err, back)
	}
	for _, bad := range []string{strings.Replace(got, BlockEnd, "", 1), got + one} {
		if _, err := ReplaceBlock(bad, one, UFWInsertAt); err == nil {
			t.Fatal("half a block was accepted")
		}
	}
	if _, err := ReplaceBlock("*nat\nCOMMIT\n", one, UFWInsertAt); err == nil {
		t.Fatal("a file without a filter table was accepted")
	}
}

// TestContainerRules: rules about published ports come back from nft's
// listing, and are loaded by the real nft where it can run.
func TestContainerRules(t *testing.T) {
	rs, err := Normalize(Ruleset{InputPolicy: Accept, Rules: []Rule{
		{ID: "db-office", Direction: Container, Action: Accept, Proto: TCP, Ports: []PortRange{{5432, 5432}}, Remote: []string{"198.51.100.0/24", "2001:db8::/32"}},
		{ID: "db", Direction: Container, Action: Drop, Proto: TCP, Ports: []PortRange{{5432, 5432}, {6000, 6010}}, Log: true},
		{ID: "udp", Direction: Container, Action: Reject, Proto: UDP},
		{ID: "all", Direction: Container, Action: Drop, Interface: "eth0"},
		{ID: "ssh", Direction: In, Action: Accept, Proto: TCP, Ports: []PortRange{{22, 22}}},
	}})
	if err != nil {
		t.Fatal(err)
	}
	check := func(raw []byte) {
		t.Helper()
		got, ok, err := Parse(raw)
		if err != nil || !ok || !reflect.DeepEqual(got, rs) {
			t.Fatalf("read back %v %v:\n%+v\nwant\n%+v\n%s", ok, err, got, rs, raw)
		}
	}
	check(JSON(rs))
	if os.Geteuid() != 0 || exec.Command("unshare", "-n", "nft", "list", "tables").Run() != nil {
		t.Skip("nft cannot run in a network namespace here")
	}
	cmd := exec.Command("unshare", "-n", "sh", "-c", "nft -f - && nft -j list table inet "+Table)
	cmd.Stdin = strings.NewReader(Render(rs))
	raw, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("nft: %v\n%s\n%s", err, raw, Render(rs))
	}
	check(raw)
}

// TestOpened: which rule keeps a path open, so removing it can be flagged.
func TestOpened(t *testing.T) {
	rs := nativeFixture(t, UFW)
	ssh := Probe{Name: "SSH", Direction: In, Proto: TCP, Remote: "203.0.113.7", Port: 22}
	if got := Opened(&rs, ssh); !strings.HasPrefix(got, "ssh") {
		t.Fatalf("%q", got)
	}
	ssh.Remote = "192.0.2.1"
	if got := Opened(&rs, ssh); got != "" || Opened(nil, ssh) != "" {
		t.Fatalf("%q", got)
	}
}
