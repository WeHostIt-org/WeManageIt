package registries

import (
	"context"
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// TestRegistryGuard (Security 18, L-11): an image host nobody configured,
// which an agent's container list can name, is reached only through the
// probe guard, with errors that reveal nothing about what answered; a
// configured registry is reached as before, and redirects never leave the
// first host.
func TestRegistryGuard(t *testing.T) {
	var redirected bool
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/elsewhere" {
			redirected = true
			return
		}
		http.Redirect(w, r, "http://169.254.169.254/elsewhere", http.StatusFound)
	}))
	defer srv.Close()
	host := strings.TrimPrefix(srv.URL, "https://")
	ca := string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: srv.Certificate().Raw}))
	m := &Module{}
	ctx := context.Background()

	// Not configured: the loopback address is refused, and the error does
	// not say why.
	anon := &credential{Registry: Registry{Address: host, Name: host}, ca: ca}
	_, err := m.session(anon).request(ctx, "HEAD", "/v2/x/manifests/latest", "", manifestTypes)
	if err == nil || err.Error() != "Cannot reach "+host {
		t.Fatalf("unconfigured loopback registry: %v", err)
	}

	// Configured by an administrator: reached, but the redirect to another
	// host and scheme is not followed.
	saved := &credential{Registry: Registry{ID: "r1", Address: host, Name: "lab"}, ca: ca}
	res, err := m.session(saved).request(ctx, "HEAD", "/v2/x/manifests/latest", "", manifestTypes)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusFound || redirected {
		t.Fatalf("redirect followed: %d", res.StatusCode)
	}
}
