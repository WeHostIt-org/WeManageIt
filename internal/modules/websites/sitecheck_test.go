package websites

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestSiteCheckGuard(t *testing.T) {
	for addr, blocked := range map[string]bool{
		"127.0.0.1": true, "::1": true, "169.254.169.254": true, "fd00:ec2::254": true, "100.100.100.200": true,
		"0.0.0.0": true, "224.0.0.1": true, "fe80::1": true, "::ffff:127.0.0.1": true,
		"10.0.0.5": false, "192.168.1.20": false, "8.8.8.8": false, "2001:4860:4860::8888": false,
	} {
		if got := blockedSiteAddr(netip.MustParseAddr(addr)); got != blocked {
			t.Fatalf("blockedSiteAddr(%s) = %v", addr, got)
		}
	}
	// A check that starts at a public address may not be redirected to a
	// private one; one that starts on a private network may stay there.
	g := &siteGuard{}
	if g.check(netip.MustParseAddr("203.0.113.10")) != nil {
		t.Fatal("public start refused")
	}
	g.redirected = true
	if g.check(netip.MustParseAddr("10.0.0.5")) != errSitePrivateRedirect || g.check(netip.MustParseAddr("198.51.100.7")) != nil {
		t.Fatal("redirect rules")
	}
	g = &siteGuard{}
	_ = g.check(netip.MustParseAddr("10.0.0.5"))
	g.redirected = true
	if g.check(netip.MustParseAddr("10.0.0.6")) != nil {
		t.Fatal("private to private refused")
	}

	// The guarded client never connects to loopback, also through a
	// redirect from a server it could reach.
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { hits.Add(1) }))
	defer srv.Close()
	client, guard := guardedSiteClient()
	if _, err := client.Get(srv.URL); err == nil || guard.lastErr != errSiteBlocked {
		t.Fatalf("loopback reached: %v %v", err, guard.lastErr)
	}
	if hits.Load() != 0 {
		t.Fatal("the server was reached")
	}

	// A site check refused by the guard fails at once, without network
	// details beyond the address the administrator set.
	SetTimings(time.Second, 50*time.Millisecond, 5*time.Second)
	defer SetTimings(45*time.Minute, 15*time.Second, 90*time.Second)
	m := &Module{}
	start := time.Now()
	err := m.checkSite(context.Background(), Site{CheckURL: "http://169.254.169.254/latest/meta-data/"}, io.Discard)
	if err == nil || !strings.Contains(err.Error(), "cloud metadata endpoint") || time.Since(start) > 2*time.Second {
		t.Fatalf("metadata check: %v after %s", err, time.Since(start))
	}
	if msg := siteCheckError(&timeoutErr{}, nil); msg != "it timed out" {
		t.Fatal(msg)
	}
}

type timeoutErr struct{}

func (timeoutErr) Error() string   { return "dial tcp 10.1.2.3:443: i/o timeout" }
func (timeoutErr) Timeout() bool   { return true }
func (timeoutErr) Temporary() bool { return true }
