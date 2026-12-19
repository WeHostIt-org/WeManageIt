package tenancy

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/png"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
	"wemanageit/internal/platform"
	"wemanageit/internal/platform/perfcache"

	"wemanageit/internal/platform/tenant"
)

func TestContrast(t *testing.T) {
	if c := Contrast("#000000", "#ffffff"); math.Abs(c-21) > 0.01 {
		t.Fatalf("black on white is %.2f, want 21", c)
	}
	if c := Contrast("#777777", "#777777"); c != 1 {
		t.Fatalf("a colour on itself is %.2f, want 1", c)
	}
	// Graphite's own accents pass their themes.
	if p := accentProblem("#00788c", "light"); p != "" {
		t.Fatalf("Graphite's light accent refused: %s", p)
	}
	if p := accentProblem("#00cbea", "dark"); p != "" {
		t.Fatalf("Graphite's dark accent refused: %s", p)
	}
	for _, c := range []struct{ colour, theme, want string }{
		{"#ffff00", "light", "darker"},
		{"#00cbea", "light", "darker"},
		{"#00788c", "dark", "lighter"},
		{"#123456", "dark", "lighter"},
		{"red", "light", "#rrggbb"},
		{"#FFF", "light", "#rrggbb"},
		{"#00788c;x", "light", "#rrggbb"},
	} {
		if p := accentProblem(c.colour, c.theme); !strings.Contains(p, c.want) {
			t.Errorf("%s on %s: %q, want it to say %q", c.colour, c.theme, p, c.want)
		}
	}
}

func TestSignInText(t *testing.T) {
	if s, ok := signInText("  Welcome\r\nto the panel  "); !ok || s != "Welcome\nto the panel" {
		t.Fatalf("got %q %v", s, ok)
	}
	if _, ok := signInText("bad\x00text"); ok {
		t.Fatal("a control character passed")
	}
	// Invisible format characters could make the text read as something it
	// is not (an address reversed by a bidi override): refused.
	for _, s := range []string{"bidi\u202etext", "isolate\u2066x\u2069", "zero\u200bwidth", "mark\u200f", "bom\ufeff", "line\u2028sep", "bad\ufffd"} {
		if _, ok := signInText(s); ok {
			t.Errorf("%q passed", s)
		}
	}
	for _, s := range []string{"emoji 👩\u200d💻", "می\u200cخواهم", "Ünïcödé text"} {
		if _, ok := signInText(s); !ok {
			t.Errorf("%q refused", s)
		}
	}
	if _, ok := signInText(strings.Repeat("é", 501)); ok {
		t.Fatal("501 characters passed")
	}
	if _, ok := signInText(strings.Repeat("é", 500)); !ok {
		t.Fatal("500 characters refused")
	}
}

func pngOf(w, h int) []byte {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for x := 0; x < w; x++ {
		img.Set(x, 0, color.RGBA{0, 120, 140, 255})
	}
	var b bytes.Buffer
	_ = png.Encode(&b, img)
	return b.Bytes()
}

func TestCleanImage(t *testing.T) {
	out, err := cleanImage("logo", pngOf(200, 50))
	if err != nil {
		t.Fatal(err)
	}
	if _, format, err := image.DecodeConfig(bytes.NewReader(out)); err != nil || format != "png" {
		t.Fatalf("stored image is %q, %v", format, err)
	}
	// A PNG with a script appended: decoded and re-encoded, the tail is gone.
	poly := append(pngOf(64, 64), []byte("<script>alert(1)</script>")...)
	out, err = cleanImage("icon", poly)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(out, []byte("<script>")) {
		t.Fatal("the appended script survived")
	}
	for name, c := range map[string]struct {
		asset string
		raw   []byte
	}{
		"svg":           {"logo", []byte(`<svg xmlns="http://www.w3.org/2000/svg"><script>alert(1)</script></svg>`)},
		"html":          {"logo", []byte("<html><script>alert(1)</script></html>")},
		"gif":           {"logo", []byte("GIF89a\x01\x00\x01\x00\x00\x00\x00;")},
		"empty":         {"logo", nil},
		"too big":       {"logo", make([]byte, maxUpload+1)},
		"tiny":          {"logo", pngOf(8, 8)},
		"too wide":      {"logo", pngOf(900, 100)},
		"too large":     {"logo", pngOf(1100, 400)},
		"icon not sq":   {"icon", pngOf(64, 32)},
		"icon too big":  {"icon", pngOf(600, 600)},
		"truncated png": {"logo", pngOf(200, 50)[:60]},
	} {
		if _, err := cleanImage(c.asset, c.raw); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestNormalizeDomain(t *testing.T) {
	for in, want := range map[string]string{
		"Panel.Example.COM":  "panel.example.com",
		"panel.example.com.": "panel.example.com",
		" a.example.org ":    "a.example.org",
		"bücher.example":     "xn--bcher-kva.example",
	} {
		if got, err := NormalizeDomain(in); err != nil || got != want {
			t.Errorf("%q: %q, %v; want %q", in, got, err, want)
		}
	}
	for _, in := range []string{
		"", "localhost", "example", "*.example.com", "10.0.0.1", "[::1]", "::1",
		"https://example.com", "example.com:443", "example.com/path", "user@example.com",
		"a..example.com", "-a.example.com", "a-.example.com", "panel.localhost", "x.internal",
		"1.2.3.4.5", "a b.example.com", strings.Repeat("a", 64) + ".example.com",
		// Public and shared hosting suffixes are nobody's own name.
		"co.uk", "CO.UK.", "github.io", "herokuapp.com",
	} {
		if got, err := NormalizeDomain(in); err == nil {
			t.Errorf("%q accepted as %q", in, got)
		}
	}
	// A name under one is fine.
	for _, in := range []string{"panel.example.co.uk", "alpha.github.io"} {
		if _, err := NormalizeDomain(in); err != nil {
			t.Errorf("%q refused: %v", in, err)
		}
	}
}

// TestDomainInUse: Core's own names, the names under them and above them
// are never a tenant's, nor are names a status page or File Sharing has.
func TestDomainInUse(t *testing.T) {
	m := &Module{
		CoreNames: func() []string { return []string{"WMI.Example.com.", "*.preview.example.net", "localhost"} },
		HostTaken: func(_ context.Context, h string) bool { return h == "status.example.org" },
	}
	for _, d := range []string{"wmi.example.com", "x.wmi.example.com", "example.com", "preview.example.net", "a.preview.example.net", "status.example.org"} {
		if !m.domainInUse(context.Background(), d) {
			t.Errorf("%s may be claimed", d)
		}
	}
	for _, d := range []string{"panel.example.com", "notwmi.example.com", "other.example.net", "other.example.org"} {
		if m.domainInUse(context.Background(), d) {
			t.Errorf("%s refused", d)
		}
	}
}

func TestRequestHost(t *testing.T) {
	for in, want := range map[string]string{
		"Panel.Example.com:8443":          "panel.example.com",
		"panel.example.com.":              "panel.example.com",
		"127.0.0.1:8080":                  "",
		"[::1]:8080":                      "",
		"localhost:8080":                  "",
		"":                                "",
		"bücher.example":                  "xn--bcher-kva.example",
		strings.Repeat("a.", 127) + "com": "",
	} {
		if got := RequestHost(in); got != want {
			t.Errorf("%q: %q, want %q", in, got, want)
		}
	}
}

func TestDomainToken(t *testing.T) {
	a, b := domainToken(), domainToken()
	if len(a) != 32 || a == b || strings.Trim(a, "abcdefghijklmnopqrstuvwxyz234567") != "" {
		t.Fatalf("tokens %q %q", a, b)
	}
}

// TestDomainHosts checks what a tenant's domain serves: pages, the API
// behind sign-in and the short public list; everything else is 404, and
// other hosts are untouched.
func TestDomainHosts(t *testing.T) {
	m := &Module{}
	m.domains.hosts = map[string]tenant.ID{"panel.example.com": 2}
	m.domains.at = time.Now()
	mux := http.NewServeMux()
	// What it lets through on a tenant's domain carries OnDomain (so the
	// other modules' host routers leave it alone); other hosts do not.
	ok := func(w http.ResponseWriter, r *http.Request) {
		if OnDomain(r.Context()) != (RequestHost(r.Host) == "panel.example.com") {
			w.WriteHeader(500)
			return
		}
		w.WriteHeader(200)
	}
	for _, p := range []string{"/api/", "/", "GET /api/auth/status", "POST /api/auth/login", "POST /api/agents/register",
		"GET /api/tenancy/brand", "POST /api/scim/v2/Users", "GET /api/uptime/public/{slug}", "GET /s/{token}", "GET /api/sso/{id}/callback",
		"POST /api/tenancy/billing/signal"} {
		mux.HandleFunc(p, ok)
	}
	h := m.DomainHosts(mux, func(r *http.Request) string { _, p := mux.Handler(r); return p })
	for _, c := range []struct {
		host, method, path string
		want               int
	}{
		{"panel.example.com", "GET", "/", 200},
		{"panel.example.com", "GET", "/assets/app.js", 200},
		{"panel.example.com", "POST", "/", 404},
		{"panel.example.com", "GET", "/api/tenant/servers", 200},
		{"panel.example.com", "GET", "/api/auth/status", 200},
		{"PANEL.example.com:443", "POST", "/api/auth/login", 200},
		{"panel.example.com", "GET", "/api/tenancy/brand", 200},
		{"panel.example.com", "POST", "/api/agents/register", 404},
		{"panel.example.com", "POST", "/api/scim/v2/Users", 404},
		{"panel.example.com", "GET", "/api/uptime/public/x", 404},
		{"panel.example.com", "GET", "/s/abc", 404},
		{"panel.example.com", "GET", "/api/sso/1/callback", 404},
		// Billing signals (TN7) come to the platform's own address only.
		{"panel.example.com", "POST", "/api/tenancy/billing/signal", 404},
		{"core.example.com", "POST", "/api/tenancy/billing/signal", 200},
		{"core.example.com", "POST", "/api/agents/register", 200},
		{"core.example.com", "GET", "/s/abc", 200},
		{"127.0.0.1:8080", "POST", "/api/scim/v2/Users", 200},
	} {
		req := httptest.NewRequest(c.method, c.path, nil)
		req.Host = c.host
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != c.want {
			t.Errorf("%s %s %s: %d, want %d", c.host, c.method, c.path, rec.Code, c.want)
		}
	}
}

// TestDomainLimitCountsWorkOnly: on a tenant's domain, sign-in attempts
// count against the per-address limit; reads of the page and brand do not,
// and a session cookie does not exempt an attempt.
func TestDomainLimitCountsWorkOnly(t *testing.T) {
	s := perfcache.Defaults()
	s.DomainPerMinute = 2
	m := &Module{Limits: &perfcache.Limiter{Settings: func() perfcache.Settings { return s }}}
	m.domains.hosts = map[string]tenant.ID{"panel.example.com": 2}
	m.domains.at = time.Now()
	mux := http.NewServeMux()
	for _, p := range []string{"/", "GET /api/tenancy/brand", "POST /api/auth/login"} {
		mux.HandleFunc(p, func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(200) })
	}
	h := m.DomainHosts(mux, func(r *http.Request) string { _, p := mux.Handler(r); return p })
	send := func(method, path string, cookie bool) int {
		req := httptest.NewRequest(method, path, nil)
		req.Host = "panel.example.com"
		if cookie {
			req.AddCookie(&http.Cookie{Name: platform.SessionCookie, Value: "made-up"})
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec.Code
	}
	for range 5 {
		if code := send("GET", "/api/tenancy/brand", false); code != 200 {
			t.Fatalf("a read of the brand was limited: %d", code)
		}
	}
	send("POST", "/api/auth/login", false)
	send("POST", "/api/auth/login", true)
	if code := send("POST", "/api/auth/login", true); code != 429 {
		t.Fatalf("the third sign-in attempt a minute: %d", code)
	}
	if code := send("GET", "/", false); code != 200 {
		t.Fatalf("the page was limited with the attempts: %d", code)
	}
}
