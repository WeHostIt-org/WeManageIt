package ai

import (
	"crypto/sha256"
	"encoding/base64"
	"strings"
	"testing"
	"time"
)

func TestRedirectsAndResources(t *testing.T) {
	for raw, want := range map[string]bool{
		"https://client.example.com/cb":       true,
		"http://127.0.0.1:33418/callback":     true,
		"http://localhost/cb":                 true,
		"http://[::1]:9/cb":                   true,
		"com.example.app:/oauth":              true,
		"http://client.example.com/cb":        false,
		"https://client.example.com/cb#frag":  false,
		"https://user:pw@client.example.com/": false,
		"javascript:alert(1)":                 false,
		"data:text/html,x":                    false,
		"myapp:/cb":                           false,
		"https:///nohost":                     false,
	} {
		if validRedirect(raw) != want {
			t.Errorf("%s: want %v", raw, want)
		}
	}
	if !sameResource("HTTPS://WMI.example.com/api/mcp/", "https://wmi.example.com/api/mcp") {
		t.Error("case and a trailing slash differ")
	}
	if sameResource("https://other.example.com/api/mcp", "https://wmi.example.com/api/mcp") || sameResource("", "") {
		t.Error("different resources matched")
	}
}

func TestPKCEAndScopes(t *testing.T) {
	verifier := strings.Repeat("a", 43)
	sum := sha256.Sum256([]byte(verifier))
	challenge := base64.RawURLEncoding.EncodeToString(sum[:])
	if !pkceOK(verifier, challenge) || pkceOK(strings.Repeat("b", 43), challenge) || pkceOK("short", challenge) || pkceOK(verifier+"!", challenge) {
		t.Fatal("PKCE")
	}
	if tierOfScope("") != "read" || tierOfScope("mcp:read mcp:act") != "act" || tierOfScope("mcp:propose offline_access") != "propose" {
		t.Fatal("scopes")
	}
	if TierRank("act") <= TierRank("propose") || TierRank("admin") != 0 {
		t.Fatal("tiers")
	}
}

func TestAllowListAndLimiter(t *testing.T) {
	if !ipAllowed("10.1.2.3", []string{"10.0.0.0/8"}) || !ipAllowed("::ffff:203.0.113.7", []string{"203.0.113.7"}) || ipAllowed("192.0.2.1", []string{"10.0.0.0/8"}) {
		t.Fatal("allow-list")
	}
	if _, ok := cleanIPs([]string{"not an address"}); ok {
		t.Fatal("a bad address was accepted")
	}
	var l limiter
	now := time.Now()
	for i := range 3 {
		if !l.allow("k", 3, now) {
			t.Fatalf("call %d refused", i)
		}
	}
	if l.allow("k", 3, now) {
		t.Fatal("over the rate")
	}
	if !l.allow("other", 3, now) {
		t.Fatal("buckets are shared")
	}
	if !l.allow("k", 3, now.Add(30*time.Second)) {
		t.Fatal("the bucket does not refill")
	}
	// Tokens are random and stored as digests.
	a, b := secretToken("wmik_"), secretToken("wmik_")
	if a == b || !strings.HasPrefix(a, "wmik_") || len(digestOf(a)) != 64 || digestOf(a) == a {
		t.Fatal("tokens")
	}
}
