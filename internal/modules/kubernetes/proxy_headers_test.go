package kubernetes

import (
	"net/http"
	"testing"
)

// TestSecureProxyResponse checks what the API proxy lets a cluster's (or a
// workload's) response do on Core's origin (security record 17, H-9).
func TestSecureProxyResponse(t *testing.T) {
	h := http.Header{}
	h.Set("Content-Type", "text/html; charset=utf-8")
	h.Set("Set-Cookie", "__Host-wmi_session=attacker; Path=/; Secure")
	h.Set("Service-Worker-Allowed", "/")
	h.Set("Content-Security-Policy", "script-src *")
	h.Set("Clear-Site-Data", `"*"`)
	h.Set("Refresh", "0; url=https://evil.example")
	secureProxyResponse(h)
	for _, k := range []string{"Set-Cookie", "Service-Worker-Allowed", "Clear-Site-Data", "Refresh"} {
		if h.Get(k) != "" {
			t.Errorf("%s kept", k)
		}
	}
	if h.Get("Content-Security-Policy") != "sandbox; default-src 'none'" || h.Get("Content-Disposition") != "attachment" || h.Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("headers %v", h)
	}
	// The API's own answers stay readable for kubectl.
	j := http.Header{}
	j.Set("Content-Type", "application/json")
	secureProxyResponse(j)
	if j.Get("Content-Disposition") != "" || j.Get("Content-Security-Policy") == "" {
		t.Fatalf("json headers %v", j)
	}
}
