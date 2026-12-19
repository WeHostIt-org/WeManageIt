package tenancy

import (
	"slices"
	"testing"
)

func TestCleanSources(t *testing.T) {
	got, problem := cleanSources([]string{" 192.0.2.7/24 ", "198.51.100.9", "192.0.2.0/24", "", "2001:db8::1/48", "::ffff:203.0.113.5"})
	if problem != "" || !slices.Equal(got, []string{"192.0.2.0/24", "198.51.100.9/32", "2001:db8::/48", "203.0.113.5/32"}) {
		t.Fatalf("cleaned %v %q", got, problem)
	}
	for _, bad := range []string{"example.com", "192.0.2.0/33", "fe80::1%eth0", "1.2.3"} {
		if _, problem := cleanSources([]string{bad}); problem == "" {
			t.Fatalf("%q was accepted", bad)
		}
	}
	many := make([]string, maxSources+1)
	if _, problem := cleanSources(many); problem == "" {
		t.Fatal("too many sources were accepted")
	}
	list := []string{"192.0.2.0/24", "2001:db8::/48"}
	for addr, want := range map[string]bool{"192.0.2.200": true, "::ffff:192.0.2.1": true, "2001:db8:0:1::5": true, "198.51.100.1": false, "": false, "not-an-ip": false} {
		if sourceAllowed(list, addr) != want {
			t.Fatalf("%q allowed is not %v", addr, want)
		}
	}
	if !sourceAllowed(nil, "198.51.100.1") {
		t.Fatal("an empty list allows any address")
	}
}
