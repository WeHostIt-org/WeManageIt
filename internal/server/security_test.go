package server

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestCrossOriginProtection(t *testing.T) {
	h := Security(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(204) }))
	cases := []struct {
		origin, header string
		status         int
	}{{"", "", 403}, {"https://evil.example", "1", 403}, {"http://workspace.test", "1", 204}, {"", "1", 204}}
	for _, c := range cases {
		r := httptest.NewRequest("POST", "http://workspace.test/api/settings", nil)
		r.Header.Set("Origin", c.origin)
		r.Header.Set("X-WMI-Request", c.header)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != c.status {
			t.Errorf("%+v got %d", c, w.Code)
		}
		if w.Header().Get("X-Frame-Options") != "DENY" {
			t.Fatal("missing framing protection")
		}
	}
}

// TestLogPathHidesTokens: a public link's token is its key, so the access
// log never has one.
func TestLogPathHidesTokens(t *testing.T) {
	for _, path := range []string{"/start-links/wms_secret", "/start-links/wms_secret/live", "/start-links/wms_secret/other"} {
		r := httptest.NewRequest("GET", path, nil)
		if got := logPath(r.URL.Path); strings.Contains(got, "wms_secret") || !strings.HasPrefix(got, "/start-links/") {
			t.Errorf("%s is logged as %s", path, got)
		}
	}
}
