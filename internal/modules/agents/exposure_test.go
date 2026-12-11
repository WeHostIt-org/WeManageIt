package agents

import (
	"net/http/httptest"
	"testing"
)

// TestPeerAddress: the connecting address counts as proof only when the
// agent reached Core's own TLS without a proxy in between.
func TestPeerAddress(t *testing.T) {
	r := httptest.NewRequest("POST", "/api/agent/tasks", nil)
	r.RemoteAddr = "100.24.0.11:51234"
	if got, ok := peerAddress(r, "mtls"); !ok || got != "100.24.0.11" {
		t.Fatalf("mtls %q %v", got, ok)
	}
	r.RemoteAddr = "[::ffff:100.24.0.11]:51234"
	if got, ok := peerAddress(r, "tls"); !ok || got != "100.24.0.11" {
		t.Fatalf("mapped %q %v", got, ok)
	}
	for _, transport := range []string{"proxy", "plain", "local"} {
		if _, ok := peerAddress(r, transport); ok {
			t.Fatalf("%s counted", transport)
		}
	}
	r.Header.Set("X-Forwarded-For", "100.24.0.99")
	if _, ok := peerAddress(r, "tls"); ok {
		t.Fatal("a forwarded request counted")
	}
}
