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
		Transport(ok, func(*http.Request) bool { return hsts }).ServeHTTP(w, httptest.NewRequest("GET", "https://wmi.test/", nil))
		if w.Header().Get("Strict-Transport-Security") != want {
			t.Errorf("hsts %v: %q", hsts, w.Header().Get("Strict-Transport-Security"))
		}
	}
	// Never over plain HTTP.
	w := httptest.NewRecorder()
	Transport(ok, func(*http.Request) bool { return true }).ServeHTTP(w, httptest.NewRequest("GET", "http://wmi.test/", nil))
	if w.Header().Get("Strict-Transport-Security") != "" {
		t.Error("HSTS sent over plain HTTP")
	}
}

// TestCheckCallback refuses the scheme and port mismatches that make TLS
// clients fail with errors such as InvalidContentType.
func TestCheckCallback(t *testing.T) {
	for _, c := range []struct {
		url, listen, local string
		tls, ok            bool
	}{
		{"http://127.0.0.1:8081", "0.0.0.0:8080", "127.0.0.1:8081", true, true},
		{"https://127.0.0.1:8081", "0.0.0.0:8080", "127.0.0.1:8081", true, false},
		{"https://localhost:8080", "0.0.0.0:8080", "127.0.0.1:8081", true, true},
		{"http://127.0.0.1:8080", "0.0.0.0:8080", "127.0.0.1:8081", true, true},
		{"https://127.0.0.1:8080", "127.0.0.1:8080", "", false, false},
		{"http://127.0.0.1:8080", "127.0.0.1:8080", "", false, true},
		{"https://wmi.example.org", "0.0.0.0:8080", "", false, true},
		{"ftp://127.0.0.1", "0.0.0.0:8080", "", false, false},
	} {
		if err := CheckCallback(c.url, c.listen, c.local, c.tls); (err == nil) != c.ok {
			t.Errorf("%s (listen %s, local %q, tls %v): %v", c.url, c.listen, c.local, c.tls, err)
		}
	}
}

func TestPlainHTTPOnTLSPort(t *testing.T) {
	ok := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(204) })
	seen := map[Plain]int{}
	h := PlainHTTP(ok, nil, func(p Plain) { seen[p]++ })
	for _, c := range []struct {
		name, remote, method, host string
		header                     map[string]string
		code                       int
		location                   string
	}{
		{"loopback health check", "127.0.0.1:4000", "GET", "127.0.0.1:8080", nil, 204, ""},
		{"proxy terminated HTTPS", "172.18.0.4:4000", "GET", "wmi.test", map[string]string{"X-Forwarded-Proto": "https"}, 204, ""},
		{"RFC 7239 proxy", "172.18.0.4:4000", "GET", "wmi.test", map[string]string{"Forwarded": `for=1.2.3.4;proto="https"`}, 204, ""},
		{"proxy that saw plain HTTP", "172.18.0.4:4000", "GET", "wmi.test:9387", map[string]string{"X-Forwarded-Proto": "http"}, 301, "https://wmi.test:9387/a?b=1"},
		{"old bookmark keeps the mapped port", "10.0.0.9:4000", "GET", "wmi.test:9387", nil, 301, "https://wmi.test:9387/a?b=1"},
		{"form post", "10.0.0.9:4000", "POST", "[2001:db8::1]:9387", nil, 308, "https://[2001:db8::1]:9387/a?b=1"},
	} {
		r := httptest.NewRequest(c.method, "http://"+c.host+"/a?b=1", nil)
		r.RemoteAddr = c.remote
		for k, v := range c.header {
			r.Header.Set(k, v)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != c.code || w.Header().Get("Location") != c.location {
			t.Errorf("%s: %d %q", c.name, w.Code, w.Header().Get("Location"))
		}
	}
	if seen[PlainLoopback] != 1 || seen[PlainProxy] != 2 || seen[PlainRedirected] != 3 {
		t.Errorf("observed %v", seen)
	}
	// A Host header cannot turn the redirect into another URL.
	r := httptest.NewRequest("GET", "http://wmi.test/", nil)
	r.RemoteAddr, r.Host = "10.0.0.9:4000", "evil.test/@x"
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != 400 {
		t.Errorf("odd host: %d %q", w.Code, w.Header().Get("Location"))
	}
}

// A status domain's routing proof is answered over plain HTTP on any host,
// like ACME's challenge; everything else on that host is still redirected.
func TestPlainHTTPStatusProof(t *testing.T) {
	ok := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(204) })
	h := PlainHTTP(ok, nil, nil)
	for path, want := range map[string]int{StatusProofPath + "abc": 204, "/": 301, "/.well-known/wemanageit-statusx": 301, "/api/auth/status": 301} {
		r := httptest.NewRequest("GET", "http://status.example.org"+path, nil)
		r.RemoteAddr = "198.51.100.7:4000"
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != want {
			t.Errorf("%s: %d, want %d", path, w.Code, want)
		}
	}
}
