package intrusion

import (
	"context"
	"net/netip"
	"testing"
)

func TestProtectedAndOverlaps(t *testing.T) {
	ranges := Protected(context.Background(), []string{"10.0.0.0/8", "2001:db8::/32", "bad"}, "192.0.2.50", "https://198.51.100.10:8443")
	if len(ranges) != 4 {
		t.Fatalf("ranges %v", ranges)
	}
	for addr, want := range map[string]bool{"10.1.2.3": true, "::ffff:10.1.2.3": true, "2001:db8::5": true, "192.0.2.50": true, "198.51.100.10": true, "192.0.2.51": false} {
		if Covers(ranges, netip.MustParseAddr(addr)) != want {
			t.Errorf("covers %s", addr)
		}
	}
	for p, want := range map[string]bool{"192.0.2.0/24": true, "198.51.100.8/30": true, "198.51.100.0/30": false, "203.0.113.0/24": false, "0.0.0.0/0": true, "::ffff:10.0.0.0/104": true} {
		if Overlaps(ranges, netip.MustParsePrefix(p)) != want {
			t.Errorf("overlaps %s", p)
		}
	}
	if !(ApprovalPolicy{Mode: "unban"}).Needs("unban") || (ApprovalPolicy{Mode: "unban"}).Needs("ban") || !(ApprovalPolicy{Mode: "all"}).Needs("ban") {
		t.Fatal("policy")
	}
}

// TestTruncate keeps the network of an address: /24 for IPv4, /48 for
// IPv6.
func TestTruncate(t *testing.T) {
	for in, want := range map[string]string{
		"203.0.113.77":        "203.0.113.0/24",
		"::ffff:203.0.113.77": "203.0.113.0/24",
		"2001:db8:1:2::9":     "2001:db8:1::/48",
		"198.51.100.0/28":     "198.51.100.0/24",
		"198.51.0.0/16":       "198.51.0.0/16",
		"NL":                  "NL",
	} {
		if got := Truncate(in); got != want {
			t.Errorf("Truncate(%s) = %s, want %s", in, got, want)
		}
	}
}
