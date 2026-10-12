package auth

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	jose "github.com/go-jose/go-jose/v4"
)

func TestDecide(t *testing.T) {
	ops := RoleMapping{ProviderID: "p", Group: "g-ops", Role: "operator"}
	admin := RoleMapping{ProviderID: "p", Group: "g-admin", Role: "admin", AllowAdmin: true}
	unconfirmed := RoleMapping{ProviderID: "p", Group: "Administrators", Role: "admin"}
	other := RoleMapping{ProviderID: "q", Group: "g-ops", Role: "admin", AllowAdmin: true}
	rules := []RoleMapping{ops, admin, unconfirmed, other}
	for _, c := range []struct {
		name, role, source string
		groups             []string
		want, wantSource   string
	}{
		{"grants more", "viewer", "default", []string{"g-ops"}, "operator", "provider:p"},
		{"highest of several", "viewer", "default", []string{"g-ops", "g-admin"}, "admin", "provider:p"},
		{"exact identifiers only", "viewer", "default", []string{"G-OPS", "g-ops "}, "viewer", "default"},
		{"admin needs confirmation", "viewer", "default", []string{"Administrators"}, "viewer", "default"},
		{"other providers' rules ignored", "viewer", "default", []string{"g-ops"}, "operator", "provider:p"},
		{"manual role not lowered", "admin", "manual", []string{"g-ops"}, "admin", "manual"},
		{"manual role kept at equal rank", "operator", "manual", []string{"g-ops"}, "operator", "manual"},
		{"owned role follows the rules", "admin", "provider:p", []string{"g-ops"}, "operator", "provider:p"},
		{"owned role removed without a match", "operator", "provider:p", []string{}, "viewer", "default"},
		{"another provider's role untouched", "operator", "provider:q", []string{}, "operator", "provider:q"},
	} {
		d := Decide(c.role, c.source, "p", Evaluate(rules, "p", c.groups))
		if d.Role != c.want || d.Source != c.wantSource || d.Reason == "" || d.Changed != (c.want != c.role || c.wantSource != c.source) {
			t.Errorf("%s: %+v", c.name, d)
		}
	}
	if g := claimGroups(map[string]any{"groups": []any{"a", 2, "", "b"}, "single": "c"}, "groups"); strings.Join(g, ",") != "a,b" {
		t.Fatalf("claim groups %v", g)
	}
	if g := claimGroups(map[string]any{"single": "c"}, "single"); len(g) != 1 {
		t.Fatalf("single claim %v", g)
	}
	if !Allows("operator", "operator") || Allows("operator", "admin") || Allows("viewer", "operator") || !Allows("viewer", "user") || Allows("admin", "unknown") {
		t.Fatal("allows")
	}
}

func TestRoleMappingsOverOIDC(t *testing.T) {
	f := fixture(t)
	f.m.Operations = func() []Operation {
		return []Operation{{"GET", "/api/me", "Read yourself", "user"}, {"POST", "/api/alerts/{id}/resolve", "Resolve an alert", "operator"}, {"POST", "/api/users", "Create a user", "admin"}}
	}
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	signer, _ := jose.NewSigner(jose.SigningKey{Algorithm: jose.RS256, Key: key}, (&jose.SignerOptions{}).WithType("JWT").WithHeader("kid", "test"))
	var issuer, nonce, challenge string
	var mu sync.Mutex
	// The code names the subject and its groups: "alice:g-ops,eng".
	provider := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/.well-known/openid-configuration":
			json.NewEncoder(w).Encode(map[string]any{"issuer": issuer, "authorization_endpoint": issuer + "/authorize", "token_endpoint": issuer + "/token", "jwks_uri": issuer + "/keys", "response_types_supported": []string{"code"}, "subject_types_supported": []string{"public"}, "id_token_signing_alg_values_supported": []string{"RS256"}})
		case "/keys":
			json.NewEncoder(w).Encode(jose.JSONWebKeySet{Keys: []jose.JSONWebKey{{Key: &key.PublicKey, KeyID: "test", Algorithm: "RS256", Use: "sig"}}})
		case "/token":
			r.ParseForm()
			mu.Lock()
			defer mu.Unlock()
			hash := sha256.Sum256([]byte(r.Form.Get("code_verifier")))
			if base64.RawURLEncoding.EncodeToString(hash[:]) != challenge {
				http.Error(w, "PKCE mismatch", 400)
				return
			}
			subject, list, _ := strings.Cut(r.Form.Get("code"), ":")
			groups := []string{}
			if list != "" {
				groups = strings.Split(list, ",")
			}
			raw, _ := json.Marshal(map[string]any{"iss": issuer, "sub": subject, "aud": "test-client", "exp": time.Now().Add(time.Minute).Unix(), "iat": time.Now().Unix(), "nonce": nonce, "groups": groups})
			signed, _ := signer.Sign(raw)
			jwt, _ := signed.CompactSerialize()
			json.NewEncoder(w).Encode(map[string]any{"access_token": "x", "token_type": "Bearer", "id_token": jwt})
		default:
			http.NotFound(w, r)
		}
	}))
	defer provider.Close()
	issuer = provider.URL
	ca := string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: provider.Certificate().Raw}))
	f.call(t, "PUT", "/api/authentication/settings", AuthSettings{PublicURL: "https://manage.example.org", Registration: true, Approval: false}, f.admin, 200)
	p := decode[Provider](t, f.call(t, "POST", "/api/authentication/providers", providerInput{Provider: Provider{Name: "Corp", Kind: "oidc", Issuer: issuer, ClientID: "test-client", Enabled: true}, ClientSecret: "s", CA: ca}, f.admin, 200))
	// Rules need the provider to report groups.
	f.call(t, "POST", "/api/authentication/mappings", MappingInput{ProviderID: p.ID, Group: "g-ops", Role: "operator"}, f.admin, 409)
	p.Directory.Groups = "groups"
	p = decode[Provider](t, f.call(t, "PUT", "/api/authentication/providers/"+p.ID, providerInput{Provider: p}, f.admin, 200))
	if p.Directory.Groups != "groups" {
		t.Fatalf("groups claim not saved: %+v", p.Directory)
	}
	f.call(t, "POST", "/api/authentication/mappings", MappingInput{ProviderID: p.ID, Group: "g-admin", Role: "admin"}, f.admin, 400)
	opsRule := decode[map[string]string](t, f.call(t, "POST", "/api/authentication/mappings", MappingInput{ProviderID: p.ID, Group: "g-ops", Role: "operator"}, f.admin, 200))["id"]
	f.call(t, "POST", "/api/authentication/mappings", MappingInput{ProviderID: p.ID, Group: "g-ops", Role: "viewer"}, f.admin, 409)

	signIn := func(code string) *http.Cookie {
		t.Helper()
		w := f.call(t, "POST", "/api/auth/providers/"+p.ID+"/start", nil, nil, 200)
		u, _ := url.Parse(decode[map[string]string](t, w)["url"])
		mu.Lock()
		nonce, challenge = u.Query().Get("nonce"), u.Query().Get("code_challenge")
		mu.Unlock()
		w = f.call(t, "GET", "/auth/callback/"+p.ID+"?state="+url.QueryEscape(u.Query().Get("state"))+"&code="+url.QueryEscape(code), nil, findCookie(t, w, "wmi_oauth"), 303)
		return findCookie(t, w, "wmi_session")
	}
	me := func(c *http.Cookie) map[string]string {
		return decode[map[string]string](t, f.call(t, "GET", "/api/me", nil, c, 200))
	}
	alice := signIn("alice:g-ops,eng")
	if u := me(alice); u["role"] != "operator" {
		t.Fatalf("alice %v", u)
	}
	// A group named like a role confers nothing.
	bob := signIn("bob:Administrators")
	if u := me(bob); u["role"] != "viewer" {
		t.Fatalf("bob %v", u)
	}
	aliceID, bobID := me(alice)["id"], me(bob)["id"]

	// Simulation: a draft without the rule would demote alice; nothing changes yet.
	sim := decode[Simulation](t, f.call(t, "POST", "/api/authentication/mappings/simulate", SimulateInput{ProviderID: p.ID, Groups: []string{"g-ops"}, Rules: &[]MappingInput{}}, f.admin, 200))
	if sim.Subject.Role != "" || len(sim.Affected) != 1 || sim.Affected[0].Username == "" || sim.Affected[0].Decision.Role != "viewer" {
		t.Fatalf("simulation %+v", sim)
	}
	sim = decode[Simulation](t, f.call(t, "POST", "/api/authentication/mappings/simulate", SimulateInput{ProviderID: p.ID, Groups: []string{"g-ops"}}, f.admin, 200))
	if sim.Subject.Role != "operator" || len(sim.Affected) != 0 {
		t.Fatalf("saved simulation %+v", sim)
	}
	if u := me(alice); u["role"] != "operator" {
		t.Fatal("simulation changed a role")
	}

	// Access explains the grant and the operations the role may not call.
	access := decode[Access](t, f.call(t, "GET", "/api/authentication/users/"+aliceID+"/access", nil, f.admin, 200))
	if access.RoleSource != "provider:"+p.ID || len(access.Identities) != 1 || strings.Join(access.Identities[0].Groups, ",") != "g-ops,eng" ||
		len(access.Identities[0].Matched) != 1 || !strings.Contains(strings.Join(access.Explanation, " "), "Corp role mappings") ||
		access.Allowed != 2 || len(access.Denied) != 1 || access.Denied[0].Access != "admin" || len(access.Sessions) != 1 || access.Sessions[0].Method != "Single sign-on" {
		t.Fatalf("access %+v", access)
	}

	// Removing the rule and reconciling gives back only the owned role.
	f.call(t, "DELETE", "/api/authentication/mappings/"+opsRule, nil, f.admin, 200)
	changes := decode[[]Affected](t, f.call(t, "POST", "/api/authentication/providers/"+p.ID+"/reconcile", nil, f.admin, 200))
	if len(changes) != 1 || changes[0].UserID != aliceID || changes[0].Decision.Role != "viewer" {
		t.Fatalf("reconcile %+v", changes)
	}
	if u := me(alice); u["role"] != "viewer" {
		t.Fatalf("after reconcile %v", u)
	}

	// A manual role is never lowered by a mapping.
	f.call(t, "PUT", "/api/authentication/users/"+bobID+"/role", map[string]string{"role": "admin"}, f.admin, 200)
	f.call(t, "POST", "/api/authentication/mappings", MappingInput{ProviderID: p.ID, Group: "Administrators", Role: "operator"}, f.admin, 200)
	bob = signIn("bob:Administrators")
	if u := me(bob); u["role"] != "admin" {
		t.Fatalf("manual role lowered %v", u)
	}
	// The last administrator is kept.
	f.call(t, "PUT", "/api/authentication/users/"+bobID+"/role", map[string]string{"role": "viewer"}, f.admin, 200)
	f.call(t, "PUT", "/api/authentication/users/"+f.id+"/role", map[string]string{"role": "viewer"}, f.admin, 409)

	// Sessions: listed without tokens, revocable one by one or all at once.
	sessions := decode[[]SessionInfo](t, f.call(t, "GET", "/api/me/sessions", nil, alice, 200))
	if len(sessions) != 1 || !sessions[0].Current || sessions[0].Method != "Single sign-on" {
		t.Fatalf("sessions %+v", sessions)
	}
	f.call(t, "DELETE", "/api/me/sessions/"+sessions[0].ID, nil, bob, 404)
	f.call(t, "DELETE", "/api/authentication/users/"+bobID+"/sessions", nil, f.admin, 200)
	f.call(t, "GET", "/api/me", nil, bob, 401)
	f.call(t, "DELETE", "/api/me/sessions/"+sessions[0].ID, nil, alice, 200)
	f.call(t, "GET", "/api/me", nil, alice, 401)
}
