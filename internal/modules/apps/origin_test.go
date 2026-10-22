package apps

import (
	"net/http/httptest"
	"testing"
)

// TestOriginFor names the configured public URL in app files' policy, not
// the request's Host header.
func TestOriginFor(t *testing.T) {
	r := httptest.NewRequest("GET", "/apps/x/files/b/index.html", nil)
	r.Host = "evil.example; script-src *"
	for _, c := range []struct{ public, host, want string }{
		{"https://wmi.example.org", "evil.example", "https://wmi.example.org"},
		{"https://WMI.example.org:8443/base/", "evil.example", "https://wmi.example.org:8443"},
		{"", "localhost:8080", "http://localhost:8080"},
		{"", "evil.example; script-src *", "'none'"},
		{"javascript:alert(1)", "[::1]:8080", "http://[::1]:8080"},
	} {
		r.Host = c.host
		if got := originFor(c.public, r); got != c.want {
			t.Errorf("originFor(%q, host %q) = %q, want %q", c.public, c.host, got, c.want)
		}
	}
}
