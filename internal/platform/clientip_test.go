package platform

import (
	"net/http/httptest"
	"strings"
	"testing"
)

func trust(t *testing.T, list ...string) {
	t.Helper()
	nets, err := ParseTrustedProxies(list)
	if err != nil {
		t.Fatal(err)
	}
	SetTrustedProxies(nets)
	t.Cleanup(func() { SetTrustedProxies(nil) })
}

// Forwarding headers count only from a trusted proxy, and the client is
// the first untrusted hop from the right.
func TestClientIPTrustsOnlyConfiguredProxies(t *testing.T) {
	r := httptest.NewRequest("GET", "/", nil)
	r.RemoteAddr = "10.0.0.5:4000"
	r.Header.Set("X-Forwarded-For", "203.0.113.9")
	if got := ClientIP(r); got != "10.0.0.5" {
		t.Fatalf("untrusted peer's header was believed: %s", got)
	}
	trust(t, "10.0.0.0/8")
	if got := ClientIP(r); got != "203.0.113.9" {
		t.Fatalf("client behind proxy: %s", got)
	}
	// A client cannot spoof its address by prepending hops.
	r.Header.Set("X-Forwarded-For", "1.1.1.1, 198.51.100.4")
	if got := ClientIP(r); got != "198.51.100.4" {
		t.Fatalf("spoofed hop: %s", got)
	}
	// Chained trusted proxies are skipped; several header lines join.
	r.Header.Del("X-Forwarded-For")
	r.Header.Add("X-Forwarded-For", "198.51.100.4")
	r.Header.Add("X-Forwarded-For", "10.1.2.3")
	if got := ClientIP(r); got != "198.51.100.4" {
		t.Fatalf("proxy chain: %s", got)
	}
	// Garbage stops the walk at the last good hop.
	r.Header.Set("X-Forwarded-For", "nonsense")
	if got := ClientIP(r); got != "10.0.0.5" {
		t.Fatalf("malformed hop: %s", got)
	}
	// Forwarded (RFC 7239) with an IPv6 client and port.
	r.Header.Del("X-Forwarded-For")
	r.Header.Set("Forwarded", `for=192.0.2.60;proto=https, for="[2001:db8:cafe::17]:4711"`)
	if got := ClientIP(r); got != "2001:db8:cafe::17" {
		t.Fatalf("Forwarded: %s", got)
	}
	// IPv4-mapped peers match IPv4 ranges.
	r.RemoteAddr = "[::ffff:10.0.0.5]:4000"
	r.Header.Set("Forwarded", "for=192.0.2.60")
	if got := ClientIP(r); got != "192.0.2.60" {
		t.Fatalf("mapped peer: %s", got)
	}
	if ClientAddress(r) != "192.0.2.60" {
		t.Fatal("audit addresses ignore trusted proxies")
	}
}

func TestParseTrustedProxies(t *testing.T) {
	nets, err := ParseTrustedProxies([]string{"private", "cloudflare", "192.0.2.1", "2001:db8::1", " 172.18.0.0/16 "})
	if err != nil || len(nets) < 20 {
		t.Fatalf("%d %v", len(nets), err)
	}
	for _, bad := range []string{"0.0.0.0/0", "::/0", "proxy.example.com", "10.0.0.0/33"} {
		if _, err := ParseTrustedProxies([]string{bad}); err == nil {
			t.Fatalf("%s accepted", bad)
		}
	}
}

func TestAddressBucketGroupsIPv6By64(t *testing.T) {
	if AddressBucket("2001:db8:1:2:aaaa::1") != AddressBucket("2001:db8:1:2:bbbb::9") {
		t.Fatal("one /64 got two buckets")
	}
	if AddressBucket("2001:db8:1:2::1") == AddressBucket("2001:db8:1:3::1") {
		t.Fatal("two /64s share a bucket")
	}
	if AddressBucket("192.0.2.1") != "192.0.2.1" {
		t.Fatal("IPv4 bucket")
	}
}

func TestProxyWarning(t *testing.T) {
	r := httptest.NewRequest("GET", "/", nil)
	r.RemoteAddr = "172.18.0.2:4000"
	if ProxyWarning(r) != "" {
		t.Fatal("warned without a proxy")
	}
	r.Header.Set("X-Forwarded-For", "203.0.113.9")
	if w := ProxyWarning(r); !strings.Contains(w, "trusts none") {
		t.Fatalf("no proxies: %q", w)
	}
	trust(t, "10.0.0.0/8")
	if w := ProxyWarning(r); !strings.Contains(w, "not a trusted proxy") {
		t.Fatalf("wrong proxy: %q", w)
	}
	trust(t, "private")
	if w := ProxyWarning(r); w != "" {
		t.Fatalf("trusted proxy warned: %q", w)
	}
}
