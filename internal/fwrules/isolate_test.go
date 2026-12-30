package fwrules

import (
	"strings"
	"testing"
)

// TestIsolation keeps only the ways back in and out, on every engine, and
// is read back as written.
func TestIsolation(t *testing.T) {
	keep := []Probe{
		{Name: "Loopback", Direction: In, Proto: TCP, Remote: "127.0.0.1", Interface: "lo"},
		{Name: "Replies on established connections", Direction: In, Proto: TCP, Remote: "0.0.0.0/0", Established: true},
		{Name: "IPv6 neighbour discovery", Direction: In, Proto: ICMPv6, Remote: "fe80::/10"},
		{Name: "SSH on port 22 from 10.0.0.0/8", Direction: In, Proto: TCP, Remote: "10.0.0.0/8", Port: 22},
		{Name: "SSH on port 22 from 2001:db8::/64", Direction: In, Proto: TCP, Remote: "2001:db8::/64", Port: 22},
		{Name: "The agent's connection to Core (198.51.100.7)", Direction: Out, Proto: TCP, Remote: "198.51.100.7", Port: 443},
		{Name: "DNS to 10.0.0.53", Direction: Out, Proto: UDP, Remote: "10.0.0.53", Port: 53},
	}
	for _, engine := range append([]string{""}, NativeEngines...) {
		rs, err := Isolation(engine, keep, true)
		if err != nil {
			t.Fatal(engine, err)
		}
		for name, p := range map[string]Probe{
			"web in":         {Direction: In, Proto: TCP, Remote: "10.1.2.3", Port: 80},
			"ssh elsewhere":  {Direction: In, Proto: TCP, Remote: "203.0.113.1", Port: 22},
			"web out":        {Direction: Out, Proto: TCP, Remote: "203.0.113.1", Port: 443},
			"dns elsewhere":  {Direction: Out, Proto: UDP, Remote: "8.8.8.8", Port: 53},
			"core, other in": {Direction: In, Proto: TCP, Remote: "198.51.100.7", Port: 443},
		} {
			if v, _ := Evaluate(rs, p); v == Accept {
				t.Errorf("%q: %s is let through", engine, name)
			}
		}
		if (engine == "") != (rs.ForwardPolicy == Drop) || (engine == IPTables) != (usesDocker(rs) && engine == IPTables) {
			t.Errorf("%q: containers %+v", engine, rs)
		}
	}
	rs, _ := Isolation("", keep, false)
	if s := Render(rs); !strings.Contains(s, "hook forward priority 10; policy drop;") {
		t.Fatal(s)
	}
	back, present, err := Parse(JSON(rs))
	if err != nil || !present || Digest(&back) != Digest(&rs) {
		t.Fatalf("read back: %v %+v", err, back)
	}
	// A rule set without it is what it was, byte for byte.
	plain, _ := Normalize(Ruleset{InputPolicy: Drop, ForwardPolicy: Accept})
	if plain.ForwardPolicy != "" || strings.Contains(Render(plain), "forward") {
		t.Fatalf("%+v", plain)
	}
	if _, err := Normalize(Ruleset{Engine: UFW, ForwardPolicy: Drop}); err == nil {
		t.Fatal("UFW takes a default for traffic passed on")
	}
	if _, err := Isolation("", []Probe{{Name: "x", Direction: In, Proto: TCP, Remote: "10.0.0.1"}}, false); err == nil {
		t.Fatal("a path without a port")
	}
}
