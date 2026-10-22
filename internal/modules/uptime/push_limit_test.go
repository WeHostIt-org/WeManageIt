package uptime

import (
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// TestPushMissLimiter: a client that fails too many push lookups is
// refused for a while; others are not.
func TestPushMissLimiter(t *testing.T) {
	now := time.Date(2026, 10, 20, 12, 0, 0, 0, time.UTC)
	client := "203.0.113.7-test"
	for range pushMisses {
		if pushBlocked(client, now) {
			t.Fatal("blocked early")
		}
		pushMissed(client, now)
	}
	if !pushBlocked(client, now.Add(time.Minute)) {
		t.Fatal("not blocked after the misses")
	}
	if pushBlocked("198.51.100.1-test", now) {
		t.Fatal("another client was blocked")
	}
	if pushBlocked(client, now.Add(pushMissWindow+time.Second)) {
		t.Fatal("still blocked after the window")
	}
	// IPv6 clients are counted by /64.
	a, b := httptest.NewRequest("GET", "/", nil), httptest.NewRequest("GET", "/", nil)
	a.RemoteAddr, b.RemoteAddr = "[2001:db8:1:2::1]:443", "[2001:db8:1:2:ffff::9]:443"
	if pushClient(a) != pushClient(b) {
		t.Fatalf("%s and %s differ", pushClient(a), pushClient(b))
	}
}

// TestDecodeLarge: Kuma imports may be up to maxKumaUpload, beyond
// platform.Decode's 2 MiB, and no more.
func TestDecodeLarge(t *testing.T) {
	big := `{"source":"backup","file":"` + strings.Repeat("x", 3<<20) + `"}`
	var in KumaSource
	w := httptest.NewRecorder()
	if !decodeLarge(w, httptest.NewRequest("POST", "/", strings.NewReader(big)), &in, maxKumaUpload) || len(in.File) != 3<<20 {
		t.Fatalf("3 MiB refused: %d %s", w.Code, w.Body)
	}
	w = httptest.NewRecorder()
	if decodeLarge(w, httptest.NewRequest("POST", "/", strings.NewReader(big)), &in, 1<<20) || w.Code != 413 {
		t.Fatalf("over the limit: %d", w.Code)
	}
	w = httptest.NewRecorder()
	if decodeLarge(w, httptest.NewRequest("POST", "/", strings.NewReader(`{"source":"backup","nope":1}`)), &in, maxKumaUpload) || w.Code != 400 {
		t.Fatalf("unknown field: %d", w.Code)
	}
}
