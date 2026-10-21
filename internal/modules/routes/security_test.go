package routes

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"
)

// TestRawHeaders keeps the headers a raw response may set to an allow-list.
func TestRawHeaders(t *testing.T) {
	for _, h := range []string{"Content-Type", "cache-control", "Content-Disposition", "Location", "ETag", "Last-Modified", "X-Made", "x-request-id"} {
		if !rawHeader(h) {
			t.Errorf("%s refused", h)
		}
	}
	for _, h := range []string{"Service-Worker-Allowed", "Clear-Site-Data", "Refresh", "Link", "X-Frame-Options", "Set-Cookie", "Content-Security-Policy",
		"Content-Security-Policy-Report-Only", "Access-Control-Allow-Origin", "X-Content-Type-Options", "X-Accel-Redirect", "X-Sendfile", "X-WMI-Request",
		"Strict-Transport-Security", "Cross-Origin-Opener-Policy", "Permissions-Policy", "Origin-Agent-Cluster", "Feature-Policy"} {
		if rawHeader(h) {
			t.Errorf("%s allowed", h)
		}
	}
}

// TestRawResponseSandboxed serves a raw response that tries to escape its
// sandbox: the policy, nosniff and frame options stay, and refused headers
// are dropped.
func TestRawResponseSandboxed(t *testing.T) {
	result, _ := json.Marshal(map[string]any{"status": 200, "body": "<script>navigator.serviceWorker.register('/r/sw.js')</script>", "headers": map[string]string{
		"Content-Type": "text/html", "Content-Security-Policy": "default-src *", "Service-Worker-Allowed": "/", "Clear-Site-Data": `"*"`,
		"X-Frame-Options": "ALLOWALL", "X-Content-Type-Options": "sniff", "Refresh": "0;url=/api", "Link": "</x>; rel=preload", "X-Made": "yes",
		"X-Bad": "a\r\nSet-Cookie: x=1"}})
	m := &Module{Outcome: func(_ context.Context, ref string) (string, string, json.RawMessage) { return "succeeded", "", result }}
	w := httptest.NewRecorder()
	m.respond(w, httptest.NewRequest("GET", "/r/x", nil), Route{RawResponse: true, TimeoutSeconds: 1}, "job", "job:1")
	h := w.Header()
	if h.Get("Content-Security-Policy") != rawPolicy || !strings.Contains(rawPolicy, "form-action 'none'") || strings.Contains(rawPolicy, "allow-same-origin") ||
		!strings.HasPrefix(rawPolicy, "sandbox ") {
		t.Fatalf("policy %q", h.Get("Content-Security-Policy"))
	}
	if h.Get("X-Content-Type-Options") != "nosniff" || h.Get("X-Frame-Options") != "SAMEORIGIN" {
		t.Fatalf("headers %v", h)
	}
	for _, k := range []string{"Service-Worker-Allowed", "Clear-Site-Data", "Refresh", "Link", "X-Bad", "Set-Cookie"} {
		if h.Get(k) != "" {
			t.Errorf("%s kept: %v", k, h)
		}
	}
	if h.Get("Content-Type") != "text/html" || h.Get("X-Made") != "yes" || w.Code != 200 {
		t.Fatalf("%d %v", w.Code, h)
	}
	if !strings.Contains(staticPolicy, "form-action 'self'") || strings.Contains(staticPolicy, "allow-same-origin") {
		t.Fatal(staticPolicy)
	}
}

func signedRequest(key, method, target, body string, ts time.Time, delivery string) *http.Request {
	r := httptest.NewRequest(method, target, strings.NewReader(body))
	stamp := strconv.FormatInt(ts.Unix(), 10)
	r.Header.Set("X-WMI-Timestamp", stamp)
	r.Header.Set("X-WMI-Delivery", delivery)
	r.Header.Set("X-WMI-Signature", "sha256="+sign(key, signatureBase(stamp, delivery, method, r.URL.RequestURI(), []byte(body))))
	return r
}

// TestSignatures checks timestamped signatures: the method, path, query,
// body, timestamp and delivery are all signed, and old or future
// timestamps are refused; legacy routes still take a body signature.
func TestSignatures(t *testing.T) {
	key, now, body := "whsec_test", time.Unix(1_800_000_000, 0), `{"name":"Ada"}`
	good := signedRequest(key, "POST", "/r/orders/7?page=2", body, now, "d-1")
	if d, err := verify(key, good, []byte(body), false, now); err != nil || d != "d-1" {
		t.Fatalf("good: %q %v", d, err)
	}
	// Within the window either way, and not beyond it.
	if _, err := verify(key, good, []byte(body), false, now.Add(4*time.Minute)); err != nil {
		t.Fatal(err)
	}
	if _, err := verify(key, good, []byte(body), false, now.Add(-4*time.Minute)); err != nil {
		t.Fatal(err)
	}
	if _, err := verify(key, good, []byte(body), false, now.Add(6*time.Minute)); err != errTimestamp {
		t.Fatalf("stale: %v", err)
	}
	if _, err := verify(key, good, []byte(body), false, now.Add(-6*time.Minute)); err != errTimestamp {
		t.Fatalf("future: %v", err)
	}
	// Each signed part matters.
	tamper := func(name string, change func(r *http.Request) []byte, want error) {
		t.Helper()
		r := signedRequest(key, "POST", "/r/orders/7?page=2", body, now, "d-1")
		b := change(r)
		if _, err := verify(key, r, b, false, now); err != want {
			t.Errorf("%s: %v", name, err)
		}
	}
	tamper("body", func(r *http.Request) []byte { return []byte(`{"name":"Eve"}`) }, errSignature)
	tamper("query", func(r *http.Request) []byte { r.URL.RawQuery = "page=2&admin=1"; return []byte(body) }, errSignature)
	tamper("path", func(r *http.Request) []byte { r.URL.Path = "/r/orders/8"; return []byte(body) }, errSignature)
	tamper("method", func(r *http.Request) []byte { r.Method = "PUT"; return []byte(body) }, errSignature)
	tamper("delivery", func(r *http.Request) []byte { r.Header.Set("X-WMI-Delivery", "d-2"); return []byte(body) }, errSignature)
	tamper("timestamp", func(r *http.Request) []byte {
		r.Header.Set("X-WMI-Timestamp", strconv.FormatInt(now.Unix()+1, 10))
		return []byte(body)
	}, errSignature)
	tamper("no delivery", func(r *http.Request) []byte { r.Header.Del("X-WMI-Delivery"); return []byte(body) }, errDelivery)
	tamper("bad delivery", func(r *http.Request) []byte { r.Header.Set("X-WMI-Delivery", "a b"); return []byte(body) }, errDelivery)
	tamper("no timestamp", func(r *http.Request) []byte { r.Header.Del("X-WMI-Timestamp"); return []byte(body) }, errTimestamp)
	tamper("other key", func(r *http.Request) []byte {
		r.Header.Set("X-WMI-Signature", sign("other", signatureBase(r.Header.Get("X-WMI-Timestamp"), "d-1", "POST", r.URL.RequestURI(), []byte(body))))
		return []byte(body)
	}, errSignature)

	// A body signature is refused unless the route is legacy.
	legacy := httptest.NewRequest("POST", "/r/signed?extra=1", strings.NewReader(body))
	legacy.Header.Set("X-Hub-Signature-256", "sha256="+sign(key, []byte(body)))
	if _, err := verify(key, legacy, []byte(body), false, now); err == nil {
		t.Fatal("body signature accepted on a strict route")
	}
	if d, err := verify(key, legacy, []byte(body), true, now); err != nil || d != "" {
		t.Fatalf("legacy: %q %v", d, err)
	}
	if _, err := verify(key, legacy, []byte(`{}`), true, now); err != errSignature {
		t.Fatalf("legacy tampered: %v", err)
	}
	// Legacy routes take timestamped signatures too, checked in full.
	if _, err := verify(key, good, []byte(body), true, now.Add(time.Hour)); err != errTimestamp {
		t.Fatalf("legacy timestamped: %v", err)
	}
}

// TestLimiter limits a route's rate and its requests at once.
func TestLimiter(t *testing.T) {
	var l limiter
	now := time.Unix(0, 0)
	for i := 0; i < 3; i++ {
		release, _, ok := l.acquire("a", 3, 0, now)
		if !ok {
			t.Fatalf("request %d refused", i)
		}
		release()
	}
	if _, wait, ok := l.acquire("a", 3, 0, now); ok || wait <= 0 {
		t.Fatal("fourth request admitted")
	}
	// A token returns every 20 seconds at 3 a minute.
	if _, _, ok := l.acquire("a", 3, 0, now.Add(21*time.Second)); !ok {
		t.Fatal("refilled request refused")
	}
	// Other routes have their own.
	if _, _, ok := l.acquire("b", 3, 0, now); !ok {
		t.Fatal("other route refused")
	}
	// Concurrency.
	r1, _, ok1 := l.acquire("c", 0, 2, now)
	_, _, ok2 := l.acquire("c", 0, 2, now)
	if _, _, ok := l.acquire("c", 0, 2, now); !ok1 || !ok2 || ok {
		t.Fatal("concurrency")
	}
	r1()
	r1()
	if _, _, ok := l.acquire("c", 0, 2, now); !ok {
		t.Fatal("released slot refused")
	}
	if _, _, ok := l.acquire("c", 0, 2, now); ok {
		t.Fatal("double release freed two slots")
	}
	// No limits.
	for i := 0; i < 1000; i++ {
		if _, _, ok := l.acquire("d", 0, 0, now); !ok {
			t.Fatal("unlimited route refused")
		}
	}
}

// TestUserRoutesNeedSignIn refuses a signed-in-user route's run without
// a user, before touching the database.
func TestUserRoutesNeedSignIn(t *testing.T) {
	m := &Module{}
	_, _, status, err := m.runner(httptest.NewRequest("POST", "/r/x", nil).Context(), httptest.NewRequest("POST", "/r/x", nil), Route{Auth: "user"}, "action", "a")
	if err == nil || status != 401 {
		t.Fatalf("%d %v", status, err)
	}
}
