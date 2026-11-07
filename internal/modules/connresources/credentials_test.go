package connresources

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"wemanageit/internal/modules/flows/llm"

	"wemanageit/internal/platform"
)

func TestParseHosts(t *testing.T) {
	hosts, err := ParseHosts("API.example.com, *.svc.example.net\nhooks.example.org:8443 api.example.com")
	if err != nil || strings.Join(hosts, " ") != "api.example.com *.svc.example.net hooks.example.org:8443" {
		t.Fatalf("hosts %v %v", hosts, err)
	}
	for _, bad := range []string{"", " , ", "*", "*.com", "https://api.example.com", "a/b", "user@host", "-bad.example"} {
		if _, err := ParseHosts(bad); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
	if _, err := ParseHosts(strings.Repeat("a.example.com,", 1) + strings.Repeat("x.example.com ", 1)); err != nil {
		t.Fatal(err)
	}
	many := []string{}
	for i := 0; i < 21; i++ {
		many = append(many, string(rune('a'+i))+".example.com")
	}
	if _, err := ParseHosts(strings.Join(many, ",")); err == nil {
		t.Fatal("21 hosts accepted")
	}
}

func TestHostAllowed(t *testing.T) {
	hosts := []string{"api.example.com", "*.svc.example.net", "hooks.example.org:8443"}
	for raw, want := range map[string]bool{
		"https://api.example.com/v1":                  true,
		"https://API.EXAMPLE.COM:443/v1":              true,
		"http://api.example.com:8080/":                true,
		"https://evil.api.example.com/":               false,
		"https://api.example.com.evil.net/":           false,
		"https://a.svc.example.net/":                  true,
		"https://deep.a.svc.example.net/":             true,
		"https://svc.example.net/":                    false,
		"https://xsvc.example.net/":                   false,
		"https://hooks.example.org:8443/x":            true,
		"https://hooks.example.org/x":                 false,
		"https://attacker.example/?h=api.example.com": false,
	} {
		u, _ := url.Parse(raw)
		if got := HostAllowed(hosts, u); got != want {
			t.Errorf("%s: %v, want %v", raw, got, want)
		}
	}
}

func TestParseHeaders(t *testing.T) {
	h, err := ParseHeaders("x-api-key: abc\r\n\nX-Tenant:  t1 ")
	if err != nil || len(h) != 2 || h[0] != [2]string{"X-Api-Key", "abc"} || h[1] != [2]string{"X-Tenant", "t1"} {
		t.Fatalf("%v %v", h, err)
	}
	for _, bad := range []string{"", "no colon", ": empty", "Host: evil", "Cookie: a=b", "content-length: 1", "Bad Name: x", "X: a\x00b"} {
		if _, err := ParseHeaders(bad); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}

func TestCheckCredential(t *testing.T) {
	ok := map[string]any{"grant": "authorization_code", "authUrl": "https://id.example.com/auth", "tokenUrl": "https://id.example.com/token", "allowedHosts": "api.example.com"}
	if err := checkCredential("oauth2", ok, ok, false); err != nil {
		t.Fatal(err)
	}
	plain := map[string]any{"grant": "client_credentials", "tokenUrl": "http://10.0.0.5/token", "allowedHosts": "api.example.com"}
	if err := checkCredential("oauth2", plain, plain, false); err == nil {
		t.Fatal("members saved a plain http token URL")
	}
	if err := checkCredential("oauth2", plain, plain, true); err != nil {
		t.Fatalf("administrators may use http: %v", err)
	}
	noAuth := map[string]any{"grant": "authorization_code", "tokenUrl": "https://id.example.com/token", "allowedHosts": "api.example.com"}
	if err := checkCredential("oauth2", noAuth, noAuth, false); err == nil {
		t.Fatal("Authorization Code without an authorization URL")
	}
	userinfo := map[string]any{"grant": "client_credentials", "tokenUrl": "https://user:pw@id.example.com/token", "allowedHosts": "x.example.com"}
	if err := checkCredential("oauth2", userinfo, userinfo, true); err == nil {
		t.Fatal("credentials in the token URL")
	}
	if err := checkCredential("bearer_token", map[string]any{}, map[string]any{"allowedHosts": "*"}, false); err == nil {
		t.Fatal("any host allowed")
	}
	// References are checked when used.
	if err := checkCredential("bearer_token", map[string]any{}, map[string]any{"allowedHosts": "$var:HOSTS"}, false); err != nil {
		t.Fatal(err)
	}
	if err := checkCredential("header_auth", map[string]any{}, map[string]any{"headers": "Host: x", "allowedHosts": "a.example.com"}, false); err == nil {
		t.Fatal("Host header accepted")
	}
}

func TestCredentialTypesAreBuiltinAndSecret(t *testing.T) {
	for _, name := range append([]string{"api_key", "header_auth", "basic_auth", "bearer_token", "oauth2"}, llm.ProviderNames()...) {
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
		if !strings.Contains(strings.Join(typ.Schema.Required, ","), "allowedHosts") {
			t.Fatalf("%s does not require allowed hosts", name)
		}
	}
	if IsCredentialType("http") {
		t.Fatal("http is a resource type")
	}
}

func TestApplyCredentials(t *testing.T) {
	m := &Module{}
	ctx := context.Background()
	cases := []struct {
		kind  string
		v     map[string]any
		check func(*http.Request) bool
	}{
		{"api_key", map[string]any{"in": "header", "name": "X-API-Key", "key": "k-123456"}, func(r *http.Request) bool { return r.Header.Get("X-Api-Key") == "k-123456" }},
		{"api_key", map[string]any{"in": "query", "name": "api_key", "key": "k 1&2"}, func(r *http.Request) bool {
			return r.URL.Query().Get("api_key") == "k 1&2" && r.URL.Query().Get("q") == "1"
		}},
		{"header_auth", map[string]any{"headers": "X-One: 1\nX-Two: 2"}, func(r *http.Request) bool { return r.Header.Get("X-One") == "1" && r.Header.Get("X-Two") == "2" }},
		{"basic_auth", map[string]any{"user": "ann", "password": "pw:1"}, func(r *http.Request) bool { u, p, ok := r.BasicAuth(); return ok && u == "ann" && p == "pw:1" }},
		{"bearer_token", map[string]any{"token": "tok-123456"}, func(r *http.Request) bool { return r.Header.Get("Authorization") == "Bearer tok-123456" }},
		{"ai_anthropic", map[string]any{"apiKey": "sk-ant-1"}, func(r *http.Request) bool { return r.Header.Get("X-Api-Key") == "sk-ant-1" }},
		{"ai_gemini", map[string]any{"apiKey": "g-1"}, func(r *http.Request) bool { return r.Header.Get("X-Goog-Api-Key") == "g-1" }},
		{"ai_xai", map[string]any{"apiKey": "x-1"}, func(r *http.Request) bool { return r.Header.Get("Authorization") == "Bearer x-1" }},
		{"ai_voyage", map[string]any{"apiKey": "pa-1"}, func(r *http.Request) bool { return r.Header.Get("Authorization") == "Bearer pa-1" }},
		// A keyless Ollama adds no header of its own.
		{"ai_ollama", map[string]any{}, func(r *http.Request) bool { return r.Header.Get("Authorization") == "Bearer from-the-node" }},
	}
	for _, c := range cases {
		req := httptest.NewRequest("GET", "https://api.example.com/x?q=1", nil)
		req.Header.Set("Authorization", "Bearer from-the-node")
		s := stored{Resource: Resource{Name: "c", Type: c.kind}}
		if _, err := m.apply(ctx, req, s, c.v, platform.User{}, "", "", false); err != nil || !c.check(req) {
			t.Fatalf("%s: %v %v %v", c.kind, err, req.Header, req.URL)
		}
	}
}

func TestSameHostRedirect(t *testing.T) {
	first := httptest.NewRequest("GET", "https://api.example.com/a", nil)
	same := httptest.NewRequest("GET", "https://api.example.com/b", nil)
	other := httptest.NewRequest("GET", "https://evil.example/b", nil)
	down := httptest.NewRequest("GET", "http://api.example.com/b", nil)
	if sameHostRedirect(same, []*http.Request{first}) != nil {
		t.Fatal("same host redirect refused")
	}
	if !errors.Is(sameHostRedirect(other, []*http.Request{first}), http.ErrUseLastResponse) || !errors.Is(sameHostRedirect(down, []*http.Request{first}), http.ErrUseLastResponse) {
		t.Fatal("followed a redirect off the host")
	}
}

func TestExchange(t *testing.T) {
	var got url.Values
	var user, pass string
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.ParseForm()
		got, user, pass = r.PostForm, "", ""
		if u, p, ok := r.BasicAuth(); ok {
			user, pass = u, p
		}
		switch got.Get("grant_type") {
		case "client_credentials":
			json.NewEncoder(w).Encode(map[string]any{"access_token": "at-1", "token_type": "Bearer", "expires_in": 3600, "scope": "read"})
		case "refresh_token":
			w.WriteHeader(400)
			json.NewEncoder(w).Encode(map[string]any{"error": "invalid_grant", "error_description": "token " + got.Get("refresh_token") + " revoked"})
		default:
			w.Header().Set("Content-Type", "application/x-www-form-urlencoded")
			w.Write([]byte("access_token=at-form&expires_in=60&refresh_token=rt-form"))
		}
	}))
	defer provider.Close()
	m := &Module{EgressClient: func(bool) *http.Client { return provider.Client() }}
	ctx := context.Background()
	v := map[string]any{"tokenUrl": provider.URL + "/token", "clientId": "id:1", "clientSecret": "sec/ret"}
	tok, err := m.exchange(ctx, v, url.Values{"grant_type": {"client_credentials"}}, true)
	if err != nil || tok.Access != "at-1" || tok.ExpiresIn != 3600 || tok.Scope != "read" {
		t.Fatalf("%+v %v", tok, err)
	}
	if user != "id%3A1" || pass != "sec%2Fret" || got.Get("client_secret") != "" {
		t.Fatalf("client auth %q %q %v", user, pass, got)
	}
	v["clientAuth"] = "body"
	tok, err = m.exchange(ctx, v, url.Values{"grant_type": {"authorization_code"}}, true)
	if err != nil || tok.Access != "at-form" || tok.Refresh != "rt-form" || got.Get("client_secret") != "sec/ret" || user != "" {
		t.Fatalf("%+v %v %v", tok, err, got)
	}
	_, err = m.exchange(ctx, v, url.Values{"grant_type": {"refresh_token"}, "refresh_token": {"rt-secret-9"}}, true)
	err = scrubErr(err, "rt-secret-9")
	if !consentGone(err) || strings.Contains(err.Error(), "rt-secret-9") || !strings.Contains(err.Error(), "invalid_grant") {
		t.Fatalf("refresh error %v", err)
	}
	// Plain http only where private networks are allowed.
	if _, err = m.exchange(ctx, v, url.Values{"grant_type": {"client_credentials"}}, false); err == nil {
		t.Fatal("a member's credential used a plain http token URL")
	}
}

func TestScrub(t *testing.T) {
	err := scrubErr(errors.New(`Get "https://api.example.com/?api_key=k%2F1+2": refused k/1 2`), "k/1 2")
	if strings.Contains(err.Error(), "k/1") || strings.Contains(err.Error(), "k%2F1") {
		t.Fatal(err)
	}
	if scrubErr(nil, "x") != nil {
		t.Fatal("nil error")
	}
}

func TestConfigPrintIgnoresSecret(t *testing.T) {
	a := map[string]any{"tokenUrl": "https://x/token", "clientId": "a", "clientSecret": "one"}
	b := map[string]any{"tokenUrl": "https://x/token", "clientId": "a", "clientSecret": "two"}
	c := map[string]any{"tokenUrl": "https://x/token", "clientId": "b"}
	if configPrint(a) != configPrint(b) || configPrint(a) == configPrint(c) {
		t.Fatal("config print")
	}
	if !oauthChanged(a, c, map[string]any{}) || oauthChanged(a, b, map[string]any{}) || !oauthChanged(a, b, map[string]any{"clientSecret": "two"}) {
		t.Fatal("oauthChanged")
	}
}
