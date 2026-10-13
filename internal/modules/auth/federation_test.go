package auth

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	jose "github.com/go-jose/go-jose/v4"
	"wemanageit/internal/platform"
)

// signer mints test tokens.
type signer struct {
	key *rsa.PrivateKey
	kid string
}

func newSigner(t *testing.T, kid string) signer {
	t.Helper()
	k, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	return signer{k, kid}
}

func (s signer) jwks() string {
	b, _ := json.Marshal(jose.JSONWebKeySet{Keys: []jose.JSONWebKey{{Key: &s.key.PublicKey, KeyID: s.kid, Algorithm: "RS256", Use: "sig"}}})
	return string(b)
}

func (s signer) token(t *testing.T, claims map[string]any) string {
	t.Helper()
	sig, err := jose.NewSigner(jose.SigningKey{Algorithm: jose.RS256, Key: s.key}, (&jose.SignerOptions{}).WithType("JWT").WithHeader("kid", s.kid))
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	base := map[string]any{"iat": now.Unix(), "exp": now.Add(10 * time.Minute).Unix(), "jti": platform.ID()}
	for k, v := range claims {
		if v == nil {
			delete(base, k)
		} else {
			base[k] = v
		}
	}
	raw, _ := json.Marshal(base)
	signed, err := sig.Sign(raw)
	if err != nil {
		t.Fatal(err)
	}
	out, _ := signed.CompactSerialize()
	return out
}

func (f authFixture) bearer(t *testing.T, token string, status int) map[string]string {
	t.Helper()
	w := f.send(t, "GET", "/api/probe", nil, nil, map[string]string{"Authorization": "Bearer " + token}, status)
	if status != 200 {
		return nil
	}
	return decode[map[string]string](t, w)
}

func TestServiceAccounts(t *testing.T) {
	f := fixture(t)
	f.call(t, "POST", "/api/iam/service-accounts", map[string]any{"name": "ci bot", "purpose": "Deploys", "role": "operator", "ownerId": f.id}, f.admin, 400)
	f.call(t, "POST", "/api/iam/service-accounts", map[string]any{"name": "ci-bot", "purpose": "x", "role": "operator", "ownerId": f.id}, f.admin, 400)
	svc := decode[ServiceAccount](t, f.call(t, "POST", "/api/iam/service-accounts", map[string]any{"name": "ci-bot", "purpose": "Deploys the website", "role": "operator", "ownerId": f.id}, f.admin, 200))
	if svc.Owner != "administrator" || svc.Status != "active" || svc.Role != "operator" {
		t.Fatalf("%+v", svc)
	}
	// A service account cannot own another, and never signs in.
	f.call(t, "POST", "/api/iam/service-accounts", map[string]any{"name": "ci-bot-2", "purpose": "Deploys more", "role": "viewer", "ownerId": svc.ID}, f.admin, 400)
	f.call(t, "POST", "/api/auth/login", map[string]string{"username": "ci-bot", "password": ""}, nil, 401)
	users := decode[[]AuthUser](t, f.call(t, "GET", "/api/authentication/users", nil, f.admin, 200))
	kinds := map[string]string{}
	for _, u := range users {
		kinds[u.Username] = u.Kind
	}
	if kinds["ci-bot"] != "service" || kinds["administrator"] != "person" {
		t.Fatal(kinds)
	}
	// Keys: no higher than the account, shown once, usable as bearer.
	f.call(t, "POST", "/api/iam/service-accounts/"+svc.ID+"/keys", map[string]any{"name": "too much", "role": "admin", "days": 30}, f.admin, 400)
	key := decode[NewServiceKey](t, f.call(t, "POST", "/api/iam/service-accounts/"+svc.ID+"/keys", map[string]any{"name": "deploy", "days": 30}, f.admin, 201))
	if got := f.bearer(t, key.Key, 200); got["username"] != "ci-bot" || got["role"] != "operator" {
		t.Fatal(got)
	}
	if strings.Contains(f.call(t, "GET", "/api/iam/service-accounts/"+svc.ID+"/keys", nil, f.admin, 200).Body.String(), key.Key) {
		t.Fatal("key listed")
	}
	// Rotation with an overlap keeps the old key for that long; without
	// one it ends now.
	rotated := decode[NewServiceKey](t, f.call(t, "POST", "/api/iam/service-accounts/"+svc.ID+"/keys/"+key.ID+"/rotate", map[string]int{"overlapHours": 2}, f.admin, 201))
	if rotated.OldExpiresAt == nil || time.Until(*rotated.OldExpiresAt) > 2*time.Hour+time.Minute || time.Until(*rotated.OldExpiresAt) < time.Hour {
		t.Fatalf("%+v", rotated)
	}
	f.bearer(t, key.Key, 200)
	f.bearer(t, rotated.Key, 200)
	again := decode[NewServiceKey](t, f.call(t, "POST", "/api/iam/service-accounts/"+svc.ID+"/keys/"+rotated.ID+"/rotate", map[string]int{"overlapHours": 0}, f.admin, 201))
	f.bearer(t, rotated.Key, 401)
	f.bearer(t, again.Key, 200)
	f.call(t, "POST", "/api/iam/service-accounts/"+svc.ID+"/keys/"+key.ID+"/rotate", map[string]int{"overlapHours": 500}, f.admin, 400)
	// Suspending stops every key at once, without removing them.
	f.call(t, "PUT", "/api/iam/service-accounts/"+svc.ID, map[string]any{"purpose": "Deploys the website", "role": "operator", "ownerId": f.id, "status": "suspended"}, f.admin, 200)
	f.bearer(t, again.Key, 401)
	f.call(t, "PUT", "/api/iam/service-accounts/"+svc.ID, map[string]any{"purpose": "Deploys the website", "role": "operator", "ownerId": f.id, "status": "active"}, f.admin, 200)
	f.bearer(t, again.Key, 200)
	// Lowering the role lowers its keys.
	f.call(t, "PUT", "/api/iam/service-accounts/"+svc.ID, map[string]any{"purpose": "Deploys the website", "role": "viewer", "ownerId": f.id}, f.admin, 200)
	if got := f.bearer(t, again.Key, 200); got["role"] != "viewer" {
		t.Fatal(got)
	}
	f.call(t, "DELETE", "/api/iam/service-accounts/"+svc.ID+"/keys/"+again.ID, nil, f.admin, 200)
	f.bearer(t, again.Key, 401)
	list := decode[[]ServiceAccount](t, f.call(t, "GET", "/api/iam/service-accounts", nil, f.admin, 200))
	if len(list) != 1 || list[0].LastUsed == nil {
		t.Fatalf("%+v", list)
	}
}

func TestTrustedJWTIssuers(t *testing.T) {
	f := fixture(t)
	svc := decode[ServiceAccount](t, f.call(t, "POST", "/api/iam/service-accounts", map[string]any{"name": "billing", "purpose": "Billing system calls", "role": "operator", "ownerId": f.id}, f.admin, 200))
	s := newSigner(t, "k1")
	issuer := map[string]any{"name": "Billing", "issuer": "https://billing.example.com", "audience": "wemanageit-api", "keys": s.jwks(), "algorithms": []string{"RS256"}, "maxMinutes": 30,
		"rules": []map[string]any{{"serviceAccountId": svc.ID, "subject": "billing-worker", "role": "viewer"}}, "enabled": true}
	saved := decode[JWTIssuer](t, f.call(t, "POST", "/api/iam/jwt-issuers", issuer, f.admin, 200))
	if saved.Rules[0].ServiceAccount != "billing" {
		t.Fatalf("%+v", saved)
	}
	good := map[string]any{"iss": "https://billing.example.com", "aud": "wemanageit-api", "sub": "billing-worker"}
	got := f.bearer(t, s.token(t, good), 200)
	if got["username"] != "billing" || got["role"] != "viewer" {
		t.Fatal(got)
	}
	with := func(change map[string]any) map[string]any {
		out := map[string]any{}
		for k, v := range good {
			out[k] = v
		}
		for k, v := range change {
			out[k] = v
		}
		return out
	}
	for name, claims := range map[string]map[string]any{
		"audience":   with(map[string]any{"aud": "someone-else"}),
		"issuer":     with(map[string]any{"iss": "https://evil.example.com"}),
		"subject":    with(map[string]any{"sub": "other"}),
		"expired":    with(map[string]any{"exp": time.Now().Add(-5 * time.Minute).Unix()}),
		"too long":   with(map[string]any{"exp": time.Now().Add(2 * time.Hour).Unix()}),
		"no exp":     with(map[string]any{"exp": nil}),
		"id token":   with(map[string]any{"nonce": "n"}),
		"future iat": with(map[string]any{"iat": time.Now().Add(-3 * time.Hour).Unix(), "exp": time.Now().Add(5 * time.Minute).Unix()}),
	} {
		if w := f.send(t, "GET", "/api/probe", nil, nil, map[string]string{"Authorization": "Bearer " + s.token(t, claims)}, 401); w.Code != 401 {
			t.Errorf("%s accepted", name)
		}
	}
	// Another key, or an algorithm the issuer does not allow, fails.
	other := newSigner(t, "k1")
	f.bearer(t, other.token(t, good), 401)
	ec, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	esSigner, _ := jose.NewSigner(jose.SigningKey{Algorithm: jose.ES256, Key: ec}, nil)
	raw, _ := json.Marshal(good)
	signed, _ := esSigner.Sign(raw)
	esToken, _ := signed.CompactSerialize()
	f.bearer(t, esToken, 401)
	// Tokens never reach account security.
	f.send(t, "GET", "/api/me/api-keys", nil, nil, map[string]string{"Authorization": "Bearer " + s.token(t, good)}, 403)
	// Revoking the subject refuses its tokens.
	f.call(t, "POST", "/api/iam/jwt-issuers/"+saved.ID+"/revocations", map[string]any{"subject": "billing-worker", "reason": "Rotating the worker"}, f.admin, 200)
	f.bearer(t, s.token(t, good), 401)
	if revs := decode[[]Revocation](t, f.call(t, "GET", "/api/iam/jwt-issuers/"+saved.ID+"/revocations", nil, f.admin, 200)); len(revs) != 1 {
		t.Fatal(revs)
	}
	// An audience a sign-in provider uses is refused, so its ID tokens can
	// never act as API credentials.
	idp := newIdP(t, f)
	p := idp.provider(t, "Corp", ProviderPolicy{}, "")
	issuer["name"], issuer["audience"] = "Corp tokens", p.ClientID
	f.call(t, "POST", "/api/iam/jwt-issuers", issuer, f.admin, 400)
	for _, bad := range []map[string]any{
		{"name": "x", "issuer": "http://plain.example.com", "audience": "a", "rules": []map[string]any{{"serviceAccountId": svc.ID, "subject": "s"}}},
		{"name": "x", "issuer": "https://a.example.com", "audience": "a", "rules": []map[string]any{}},
		{"name": "x", "issuer": "https://a.example.com", "audience": "a", "algorithms": []string{"none"}, "rules": []map[string]any{{"serviceAccountId": svc.ID, "subject": "s"}}},
		{"name": "x", "issuer": "https://a.example.com", "audience": "a", "maxMinutes": 5000, "rules": []map[string]any{{"serviceAccountId": svc.ID, "subject": "s"}}},
		{"name": "x", "issuer": "https://a.example.com", "audience": "a", "rules": []map[string]any{{"serviceAccountId": f.id, "subject": "s"}}},
		{"name": "x", "kind": "github", "audience": "a", "rules": []map[string]any{{"serviceAccountId": svc.ID}}},
	} {
		f.call(t, "POST", "/api/iam/jwt-issuers", bad, f.admin, 400)
	}
}

// A CI provider publishes its keys through discovery; pipelines exchange
// their tokens once for a short-lived key.
func TestCIWorkloadFederation(t *testing.T) {
	f := fixture(t)
	s := newSigner(t, "ci-1")
	var mu sync.Mutex
	current := s
	fetches := 0
	var ci *httptest.Server
	ci = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		switch r.URL.Path {
		case "/.well-known/openid-configuration":
			json.NewEncoder(w).Encode(map[string]string{"issuer": ci.URL, "jwks_uri": ci.URL + "/keys"})
		case "/keys":
			fetches++
			w.Write([]byte(current.jwks()))
		default:
			http.NotFound(w, r)
		}
	}))
	defer ci.Close()
	svc := decode[ServiceAccount](t, f.call(t, "POST", "/api/iam/service-accounts", map[string]any{"name": "deployer", "purpose": "Deploys from CI", "role": "operator", "ownerId": f.id}, f.admin, 200))
	issuer := decode[JWTIssuer](t, f.call(t, "POST", "/api/iam/jwt-issuers", map[string]any{"name": "GitHub", "kind": "github", "issuer": ci.URL, "audience": "https://wmi.example.com", "exchangeMinutes": 10,
		"rules": []map[string]any{{"serviceAccountId": svc.ID, "repository": "acme/site", "refs": []string{"refs/heads/main", "refs/tags/v*"}, "environments": []string{"production"}}}, "enabled": true}, f.admin, 200))
	claims := func(change map[string]any) map[string]any {
		out := map[string]any{"iss": ci.URL, "aud": "https://wmi.example.com", "sub": "repo:acme/site:environment:production", "repository": "acme/site", "repository_owner": "acme",
			"ref": "refs/heads/main", "environment": "production", "event_name": "push"}
		for k, v := range change {
			out[k] = v
		}
		return out
	}
	exchange := func(token string, status int) map[string]any {
		t.Helper()
		// Exchanges share the sign-in rate limit; this test makes many.
		f.m.mu.Lock()
		f.m.attempts = nil
		f.m.mu.Unlock()
		w := f.call(t, "POST", "/api/auth/federation/token", map[string]any{"token": token}, nil, status)
		if status != 200 {
			return nil
		}
		return decode[map[string]any](t, w)
	}
	token := s.token(t, claims(nil))
	if tt := decode[TokenTest](t, f.call(t, "POST", "/api/iam/jwt-issuers/"+issuer.ID+"/test", map[string]string{"token": token}, f.admin, 200)); !tt.OK {
		t.Fatalf("%+v", tt)
	}
	got := exchange(token, 200)
	key, _ := got["key"].(string)
	expires, _ := time.Parse(time.RFC3339Nano, got["expiresAt"].(string))
	if !strings.HasPrefix(key, "wmi_") || got["serviceAccount"] != "deployer" || time.Until(expires) > 10*time.Minute+time.Second {
		t.Fatal(got)
	}
	if me := f.bearer(t, key, 200); me["username"] != "deployer" {
		t.Fatal(me)
	}
	// Each token is exchanged once.
	exchange(token, 401)
	// Tags match the pattern; other branches, repositories, environments and
	// pull requests do not.
	exchange(s.token(t, claims(map[string]any{"ref": "refs/tags/v1.2.0"})), 200)
	for _, change := range []map[string]any{
		{"ref": "refs/heads/feature"},
		{"repository": "fork/site"},
		{"environment": "staging"},
		{"event_name": "pull_request"},
		{"event_name": "pull_request_target"},
	} {
		exchange(s.token(t, claims(change)), 401)
	}
	exchange(s.token(t, claims(map[string]any{"jti": nil})), 401)
	// The issuer rotates its key: an unknown key ID fetches the set again.
	mu.Lock()
	current = newSigner(t, "ci-2")
	mu.Unlock()
	// Unknown keys are fetched again at most once a minute; let it pass.
	f.m.jwks.mu.Lock()
	cached := f.m.jwks.sets[issuer.ID]
	cached.tried = time.Now().Add(-2 * time.Minute)
	f.m.jwks.sets[issuer.ID] = cached
	f.m.jwks.mu.Unlock()
	exchange(current.token(t, claims(nil)), 200)
	mu.Lock()
	if fetches < 2 {
		t.Fatalf("keys fetched %d times", fetches)
	}
	mu.Unlock()
	// Testing a token shows what it would map to without using it.
	test := decode[TokenTest](t, f.call(t, "POST", "/api/iam/jwt-issuers/"+issuer.ID+"/test", map[string]string{"token": current.token(t, claims(nil))}, f.admin, 200))
	if !test.OK || test.ServiceAccount != "deployer" || test.Rule != 1 {
		t.Fatalf("%+v", test)
	}
	test = decode[TokenTest](t, f.call(t, "POST", "/api/iam/jwt-issuers/"+issuer.ID+"/test", map[string]string{"token": current.token(t, claims(map[string]any{"event_name": "pull_request"}))}, f.admin, 200))
	if test.OK || !strings.Contains(test.Error, "no rule") {
		t.Fatalf("%+v", test)
	}
	// Revoking the subject removes the keys exchanged for it.
	f.call(t, "POST", "/api/iam/jwt-issuers/"+issuer.ID+"/revocations", map[string]any{"subject": "repo:acme/site:environment:production", "reason": "Compromised runner"}, f.admin, 200)
	f.bearer(t, key, 401)
	var keys int
	_ = f.m.DB.QueryRow(context.Background(), `SELECT count(*) FROM auth_api_keys WHERE source='federation:'||$1`, issuer.ID).Scan(&keys)
	if keys != 0 {
		t.Fatalf("%d federated keys left", keys)
	}
	// GitLab: protected refs and no merge-request pipelines.
	gl := decode[JWTIssuer](t, f.call(t, "POST", "/api/iam/jwt-issuers", map[string]any{"name": "GitLab", "kind": "gitlab", "issuer": ci.URL, "audience": "wmi-gitlab",
		"rules": []map[string]any{{"serviceAccountId": svc.ID, "repository": "acme/site", "refs": []string{"refs/heads/main"}, "requireProtectedRef": true}}, "enabled": true}, f.admin, 200))
	gitlab := func(change map[string]any) string {
		c := map[string]any{"iss": ci.URL, "aud": "wmi-gitlab", "sub": "project_path:acme/site:ref_type:branch:ref:main", "project_path": "acme/site", "ref": "main", "ref_type": "branch", "ref_protected": "true", "pipeline_source": "push"}
		for k, v := range change {
			c[k] = v
		}
		return current.token(t, c)
	}
	exchange(gitlab(nil), 200)
	exchange(gitlab(map[string]any{"ref_protected": "false"}), 401)
	exchange(gitlab(map[string]any{"pipeline_source": "merge_request_event"}), 401)
	_ = gl
}
