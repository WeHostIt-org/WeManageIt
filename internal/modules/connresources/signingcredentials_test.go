package connresources

import (
	"context"
	"net/http/httptest"
	"strings"
	"testing"

	"wemanageit/internal/platform"
)

// JWT Key and TOTP Secret are Credentials the JWT and TOTP nodes use in
// Core: their secrets are secret fields, they have no allowed hosts, and
// they are never added to a request.
func TestSigningCredentialTypes(t *testing.T) {
	for _, name := range SigningCredentialTypes {
		typ, ok := builtin(name)
		if !ok || !typ.Credential || !IsCredentialType(name) {
			t.Fatalf("%s: %+v", name, typ)
		}
		if err := typ.Schema.Validate(); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if len(SecretFields(typ.Schema)) == 0 {
			t.Fatalf("%s has no secret field", name)
		}
		if _, ok := typ.Schema.Properties["allowedHosts"]; ok {
			t.Fatalf("%s has allowed hosts", name)
		}
		req := httptest.NewRequest("GET", "https://api.example.com/x", nil)
		_, err := (&Module{}).apply(context.Background(), req, stored{Resource: Resource{Name: "k", Type: name}}, map[string]any{"secret": "s"}, platform.User{}, "", "", false)
		if err == nil || !strings.Contains(err.Error(), "never sends it") || req.Header.Get("Authorization") != "" {
			t.Fatalf("%s was applied to a request: %v", name, err)
		}
	}
	jwt, _ := builtin("jwt_key")
	if !strings.Contains(strings.Join(SecretFields(jwt.Schema), ","), "privateKey") || strings.Contains(strings.Join(SecretFields(jwt.Schema), ","), "publicKey") {
		t.Fatalf("jwt_key secret fields = %v", SecretFields(jwt.Schema))
	}
	for _, c := range []struct {
		kind string
		v    map[string]any
		err  string
	}{
		{"jwt_key", map[string]any{"algorithm": "HS256", "secret": "short"}, "at least 32 bytes"},
		{"jwt_key", map[string]any{"algorithm": "RS256", "privateKey": "not a key"}, "PEM"},
		{"jwt_key", map[string]any{"algorithm": "RS256", "publicKey": "-----BEGIN PUBLIC KEY-----\nMFkw\n-----END PUBLIC KEY-----"}, ""},
		{"jwt_key", map[string]any{"algorithm": "HS256", "secret": strings.Repeat("k", 32)}, ""},
		{"jwt_key", map[string]any{"algorithm": "HS256", "secret": "$secret:jwt"}, ""},
		{"totp", map[string]any{"secret": "JBSW Y3DP-ehpk3pxp"}, ""},
		{"totp", map[string]any{"secret": "not base32!"}, "Base32"},
		{"totp", map[string]any{"secret": "JBSWY3DPEHPK3PXP", "period": 0.0}, "period"},
	} {
		err := checkCredential(c.kind, c.v, c.v, false)
		if (c.err == "") != (err == nil) || (err != nil && !strings.Contains(err.Error(), c.err)) {
			t.Errorf("%s %v: err = %v, want %q", c.kind, c.v, err, c.err)
		}
	}
}
