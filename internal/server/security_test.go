package server

import (
	"net/http"
	"net/http/httptest"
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
