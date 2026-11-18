package auth

import (
	"net/http/httptest"
	"testing"
)

func TestShareAllowed(t *testing.T) {
	for _, c := range []struct {
		method, path string
		want         bool
	}{
		{"GET", "/files-api/me", true},
		{"POST", "/files-api/shares/x/uploads", true},
		{"GET", "/api/me", true},
		{"GET", "/api/me/sessions", true},
		{"DELETE", "/api/me/sessions/abc", true},
		{"POST", "/api/me/password", true},
		{"POST", "/api/me/file-access", true},
		{"POST", "/api/me/file-access/abc/revoke", true},
		{"POST", "/api/me/file-access/abc", false},
		{"GET", "/api/me/api-keys", false},
		{"POST", "/api/me/api-keys", false},
		{"POST", "/api/me/elevations", false},
		{"GET", "/api/file-shares", false},
		{"GET", "/api/users", false},
		{"GET", "/app-api/x", false},
		{"GET", "/api/me/../users", false},
		{"GET", "/files-api", false},
	} {
		r := httptest.NewRequest(c.method, "http://core.example"+c.path, nil)
		if got := shareAllowed(r); got != c.want {
			t.Errorf("%s %s: %v, want %v", c.method, c.path, got, c.want)
		}
	}
}
