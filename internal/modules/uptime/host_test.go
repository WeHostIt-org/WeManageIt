package uptime

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestStatusHosts(t *testing.T) {
	m := &Module{}
	m.hosts.byHost = map[string]statusHost{
		"status.example.org":    {slug: "acme", token: "tok-verified", verified: true, noindex: true},
		"xn--bcher-kva.example": {slug: "books", token: "tok-books", verified: true},
		"pending.example.org":   {slug: "acme", token: "tok-pending"},
	}
	m.hosts.at = time.Now()
	m.hosts.status = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, "status "+r.URL.Path) })
	m.hosts.once.Do(func() {})
	h := m.StatusHosts(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, "next "+r.URL.Path) }))
	do := func(method, host, path string) (int, string) {
		r := httptest.NewRequest(method, "http://placeholder"+path, nil)
		r.Host = host
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w.Code, w.Body.String()
	}
	for _, c := range []struct {
		method, host, path string
		code               int
		body               string
	}{
		{"GET", "status.example.org", "/", 200, "status /status/acme"},
		{"HEAD", "STATUS.example.org:8443", "/", 200, "status /status/acme"},
		{"GET", "status.example.org", "/feed.rss", 200, "status /status/acme/feed.rss"},
		{"GET", "status.example.org", "/feed.atom", 200, "status /status/acme/feed.atom"},
		{"GET", "status.example.org", "/assets/0b6f6a6e-0000-4000-8000-000000000000", 200, "status /status/acme/assets/0b6f6a6e-0000-4000-8000-000000000000"},
		{"GET", "status.example.org", "/status/acme", 200, "status /status/acme"},
		{"GET", "status.example.org", "/status/acme/feed.rss", 200, "status /status/acme/feed.rss"},
		{"GET", "status.example.org", "/api/status-page/acme", 200, "status /api/status-page/acme"},
		{"GET", "status.example.org", "/api/status-page/heartbeat/acme", 200, "status /api/status-page/heartbeat/acme"},
		{"GET", "status.example.org", "/api/badge/x/status", 200, "status /api/badge/x/status"},
		{"GET", "status.example.org", "/robots.txt", 200, "Disallow: /"},
		{"GET", "bücher.example", "/robots.txt", 200, "Allow: /"},
		{"GET", "bücher.example", "/", 200, "status /status/books"},
		{"GET", "status.example.org", "/.well-known/wemanageit-status/tok-verified", 200, "tok-verified"},
		{"GET", "status.example.org", "/.well-known/wemanageit-status/tok-pending", 404, "Not found"},
		{"GET", "status.example.org", "/.well-known/acme-challenge/abc", 200, "next /.well-known/acme-challenge/abc"},
		// Another page, and everything that is not a status route.
		{"GET", "status.example.org", "/status/books", 404, "There is no status page here"},
		{"GET", "status.example.org", "/api/status-page/books", 404, "There is no status page here"},
		{"GET", "status.example.org", "/api/uptime/monitors", 404, "There is no status page here"},
		{"GET", "status.example.org", "/api/auth/status", 404, "There is no status page here"},
		{"GET", "status.example.org", "/api/push/abcdefgh", 404, "There is no status page here"},
		{"POST", "status.example.org", "/agent/v1/poll", 404, "There is no status page here"},
		{"GET", "status.example.org", "/r/abc", 404, "There is no status page here"},
		{"GET", "status.example.org", "/scim/v2/Users", 404, "There is no status page here"},
		{"POST", "status.example.org", "/api/webhooks/x", 404, "There is no status page here"},
		{"GET", "status.example.org", "/index.html", 404, "There is no status page here"},
		{"GET", "status.example.org", "/assets/index.js", 200, "status /status/acme/assets/index.js"},
		{"POST", "status.example.org", "/", 404, "There is no status page here"},
		// Pending: only the proof.
		{"GET", "pending.example.org", "/.well-known/wemanageit-status/tok-pending", 200, "tok-pending"},
		{"GET", "pending.example.org", "/", 404, "There is no status page here"},
		{"GET", "pending.example.org", "/status/acme", 404, "There is no status page here"},
		// Other hosts reach the app unchanged.
		{"GET", "manage.example.org", "/", 200, "next /"},
		{"GET", "manage.example.org", "/api/uptime/monitors", 200, "next /api/uptime/monitors"},
		{"GET", "localhost:8080", "/", 200, "next /"},
		{"GET", "192.0.2.1", "/", 200, "next /"},
		{"GET", "[2001:db8::1]:443", "/", 200, "next /"},
	} {
		code, body := do(c.method, c.host, c.path)
		if code != c.code || (c.method != "HEAD" && !strings.Contains(body, c.body)) {
			t.Errorf("%s %s%s: %d %q, want %d %q", c.method, c.host, c.path, code, body, c.code, c.body)
		}
	}
	r := httptest.NewRequest("GET", "http://status.example.org/.well-known/wemanageit-status/tok-verified", nil)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Header().Get("Content-Type") != "text/plain; charset=utf-8" || w.Body.String() != "tok-verified" {
		t.Errorf("proof answer %v %q", w.Header(), w.Body.String())
	}
}
