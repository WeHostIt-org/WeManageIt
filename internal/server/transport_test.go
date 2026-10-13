package server

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestHTTPSListeners(t *testing.T) {
	ok := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(204) })
	for addr, want := range map[string]int{"127.0.0.1:5000": 204, "[::1]:5000": 204, "10.0.0.5:5000": 403, "bad": 403} {
		r := httptest.NewRequest("GET", "/readyz", nil)
		r.RemoteAddr = addr
		w := httptest.NewRecorder()
		LoopbackOnly(ok).ServeHTTP(w, r)
		if w.Code != want {
			t.Errorf("loopback %s: %d", addr, w.Code)
		}
	}
	for _, c := range []struct {
		port, method, host, want string
		code                     int
	}{
		{"443", "GET", "wmi.test", "https://wmi.test/a?b=1", 301},
		{"8443", "GET", "wmi.test:80", "https://wmi.test:8443/a?b=1", 301},
		{"443", "POST", "[::1]:80", "https://[::1]/a?b=1", 308},
	} {
		r := httptest.NewRequest(c.method, "http://"+c.host+"/a?b=1", nil)
		w := httptest.NewRecorder()
		RedirectHTTPS(c.port).ServeHTTP(w, r)
		if w.Code != c.code || w.Header().Get("Location") != c.want {
			t.Errorf("redirect %+v: %d %s", c, w.Code, w.Header().Get("Location"))
		}
	}
	for hsts, want := range map[bool]string{true: "max-age=31536000", false: ""} {
		w := httptest.NewRecorder()
		Transport(ok, hsts).ServeHTTP(w, httptest.NewRequest("GET", "/", nil))
		if w.Header().Get("Strict-Transport-Security") != want {
			t.Errorf("hsts %v: %q", hsts, w.Header().Get("Strict-Transport-Security"))
		}
	}
}
