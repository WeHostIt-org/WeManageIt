package server

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// TestShellHeaders sends Cross-Origin-Opener-Policy on the app shell (not
// on apps' pages, which WeManageIt frames and opens) and a
// Permissions-Policy everywhere.
func TestShellHeaders(t *testing.T) {
	h := Security(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	for path, coop := range map[string]string{"/": "same-origin", "/settings": "same-origin", "/apps/demo/": "", "/api/me": ""} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest("GET", path, nil))
		if got := rec.Header().Get("Cross-Origin-Opener-Policy"); got != coop {
			t.Errorf("%s: Cross-Origin-Opener-Policy %q, want %q", path, got, coop)
		}
		pp := rec.Header().Get("Permissions-Policy")
		if !strings.Contains(pp, "camera=()") || !strings.Contains(pp, "geolocation=()") || strings.Contains(pp, "publickey-credentials") || strings.Contains(pp, "ambient-light-sensor") {
			t.Errorf("%s: Permissions-Policy %q", path, pp)
		}
	}
}
