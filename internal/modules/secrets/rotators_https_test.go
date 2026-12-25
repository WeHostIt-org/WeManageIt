package secrets

import (
	"context"
	"crypto/x509"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// TestThroughAPI: the value goes to the address in the policy and nowhere
// else, and no error repeats it.
func TestThroughAPI(t *testing.T) {
	const old, next = "Old-Kq7vTz4mRk9wXc2p", `New"Kq7vTz4mRk9wXc2p`
	var method, body, header string
	status, elsewhere := 200, 0
	other := httptest.NewTLSServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { elsewhere++ }))
	defer other.Close()
	s := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		method, body, header = r.Method, string(b), r.Header.Get("Authorization")
		if status == 307 {
			w.Header().Set("Location", other.URL)
		}
		w.WriteHeader(status)
		_, _ = w.Write(b)
	}))
	defer s.Close()
	roots := x509.NewCertPool()
	roots.AddCert(s.Certificate())
	x := throughAPI{roots: roots}
	config := map[string]string{"url": s.URL + "/hooks/7", "field": "config.secret", "body": `{"active":true,"config":{"content_type":"json"}}`, "connection": "forge"}
	base, opens := s.URL, error(nil)
	target := Target{Config: config, Old: old, New: next, SignIn: func(context.Context, string) (string, string, error) { return base, "Bearer sign-in", opens }}
	ctx := context.Background()

	if err := errors.Join(x.Validate(config), x.Current(ctx, target)); err != nil || body != "" {
		t.Fatalf("before the change: %v, sent %q", err, body)
	}
	if err := x.Apply(ctx, target); err != nil {
		t.Fatal(err)
	}
	if want := `{"active":true,"config":{"content_type":"json","secret":"New\"Kq7vTz4mRk9wXc2p"}}`; body != want || method != "PATCH" || header != "Bearer sign-in" {
		t.Fatalf("%s %s with %q", method, body, header)
	}
	if err := x.Revert(ctx, target); err != nil || !strings.Contains(body, old) {
		t.Fatalf("the old value was not put back: %v", err)
	}
	refused := func(what string, err error) {
		t.Helper()
		if err == nil || strings.Contains(err.Error(), "Kq7vTz4mRk9wXc2p") || strings.Contains(err.Error(), "sign-in") {
			t.Errorf("%s: %v", what, err)
		}
	}
	status = 422
	refused("an answer that repeats the value", x.Apply(ctx, target))
	status = 307
	refused("a redirect", x.Apply(ctx, target))
	if elsewhere != 0 {
		t.Error("a redirect was followed")
	}
	status, body = 200, ""
	base = other.URL
	refused("a Credential for another host", x.Current(ctx, target))
	refused("a Credential for another host", x.Apply(ctx, target))
	base, opens = s.URL, errors.New("Bearer sign-in")
	refused("a Credential that does not open", x.Apply(ctx, target))
	opens = nil
	refused("a certificate nobody vouches for", throughAPI{}.Current(ctx, target))
	refused("a certificate nobody vouches for", throughAPI{}.Apply(ctx, target))
	if body != "" {
		t.Errorf("sent although refused: %q", body)
	}

	for name, v := range map[string]string{"url": "http://api.example.com/x", "method": "GET", "field": "a..b", "body": "[1]", "length": "4"} {
		bad := map[string]string{"url": "https://api.example.com/x", "field": "secret"}
		if x.Validate(bad) != nil {
			t.Fatal("the plain settings were refused")
		}
		bad[name] = v
		if x.Validate(bad) == nil {
			t.Errorf("%s %q was taken", name, v)
		}
	}
	if _, err := x.body(map[string]string{"field": "active.secret", "body": `{"active":true}`}, "x"); err == nil {
		t.Error("a field inside something that is no object was taken")
	}
	if x.Validate(map[string]string{"url": "https://ann:pw@api.example.com/x", "field": "secret"}) == nil {
		t.Error("a sign-in in the address was taken")
	}
}
