package agentprotocol

import (
	"net/netip"
	"testing"
)

func TestScanRefusal(t *testing.T) {
	for addr, want := range map[string]string{
		"100.24.0.10":     "",
		"2600:1f18::10":   "",
		"8.8.8.8":         "",
		"10.1.2.3":        "Private network",
		"172.16.0.1":      "Private network",
		"172.31.255.255":  "Private network",
		"192.168.0.1":     "Private network",
		"127.0.0.1":       "Loopback",
		"127.8.8.8":       "Loopback",
		"::1":             "Loopback",
		"169.254.10.10":   "Link-local",
		"fe80::1":         "Link-local",
		"169.254.169.254": "Cloud metadata service",
		"fd00:ec2::254":   "Cloud metadata service",
		"100.100.100.200": "Cloud metadata service",
		"168.63.129.16":   "Cloud platform service",
		"100.64.0.1":      "Shared address space (carrier-grade NAT)",
		"0.0.0.0":         "This network",
		"::":              "Unspecified",
		"224.0.0.1":       "Multicast",
		"ff02::1":         "Multicast",
		"255.255.255.255": "Reserved",
		"240.0.0.1":       "Reserved",
		"192.0.2.10":      "Documentation",
		"2001:db8::1":     "Documentation",
		"fd12:3456::1":    "Unique local (private) network",
		"::ffff:10.0.0.1": "Private network",
		"::ffff:8.8.8.8":  "",
		"64:ff9b::a00:1":  "NAT64",
		"2002:a00:1::":    "6to4",
		"198.18.0.1":      "Benchmarking",
	} {
		if got := ScanRefusal(netip.MustParseAddr(addr)); got != want {
			t.Errorf("%s: got %q want %q", addr, got, want)
		}
	}
	if ScanRefusal(netip.Addr{}) == "" || ScanRefusal(netip.MustParseAddr("2600:1f18::10%eth0")) != "Scoped address" {
		t.Fatal("invalid and scoped addresses must be refused")
	}
}

func FuzzScanRefusal(f *testing.F) {
	f.Add([]byte{100, 24, 0, 10})
	f.Add([]byte{10, 0, 0, 1})
	f.Add(make([]byte, 16))
	f.Fuzz(func(t *testing.T, b []byte) {
		a, ok := netip.AddrFromSlice(b)
		if !ok {
			return
		}
		if ScanRefusal(a) == "" {
			u := a.Unmap()
			if !u.IsGlobalUnicast() || u.IsPrivate() || u.IsLoopback() || u.IsLinkLocalUnicast() {
				t.Fatalf("allowed %s", a)
			}
			for _, r := range scanRules {
				if r.prefix.Contains(u) {
					t.Fatalf("allowed %s inside %s", a, r.prefix)
				}
			}
		}
	})
}
