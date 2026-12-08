package auth

import (
	"context"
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
	"wemanageit/internal/platform"
)

// fakeIdP is an OIDC provider whose sign-ins return whatever claims the
// test registers for an authorization code.
type fakeIdP struct {
	f      authFixture
	server *httptest.Server
	key    *rsa.PrivateKey
	signer jose.Signer
	ca     string
	mu     sync.Mutex
	nonce  string
	verify string
	codes  map[string]map[string]any
	n      int
}

func newIdP(t *testing.T, f authFixture) *fakeIdP {
	t.Helper()
	key, err := testKey(t)
	if err != nil {
		t.Fatal(err)
	}
	signer, _ := jose.NewSigner(jose.SigningKey{Algorithm: jose.RS256, Key: key}, (&jose.SignerOptions{}).WithType("JWT").WithHeader("kid", "test"))
	idp := &fakeIdP{f: f, key: key, signer: signer, codes: map[string]map[string]any{}}
	idp.server = httptest.NewTLSServer(http.HandlerFunc(idp.serve))
	t.Cleanup(idp.server.Close)
	idp.ca = string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: idp.server.Certificate().Raw}))
	f.call(t, "PUT", "/api/authentication/settings", AuthSettings{PublicURL: "https://manage.example.org", Registration: true, Approval: false}, f.admin, 200)
	return idp
}

func (idp *fakeIdP) serve(w http.ResponseWriter, r *http.Request) {
	issuer := idp.server.URL
	w.Header().Set("Content-Type", "application/json")
	switch r.URL.Path {
	case "/.well-known/openid-configuration":
		json.NewEncoder(w).Encode(map[string]any{"issuer": issuer, "authorization_endpoint": issuer + "/authorize", "token_endpoint": issuer + "/token", "jwks_uri": issuer + "/keys", "response_types_supported": []string{"code"}, "subject_types_supported": []string{"public"}, "id_token_signing_alg_values_supported": []string{"RS256"}})
	case "/keys":
		json.NewEncoder(w).Encode(jose.JSONWebKeySet{Keys: []jose.JSONWebKey{{Key: &idp.key.PublicKey, KeyID: "test", Algorithm: "RS256", Use: "sig"}}})
	case "/token":
		r.ParseForm()
		idp.mu.Lock()
		defer idp.mu.Unlock()
		client, secret, basic := r.BasicAuth()
		if !basic {
			client, secret = r.Form.Get("client_id"), r.Form.Get("client_secret")
		}
		if secret == "wrong" {
			http.Error(w, `{"error":"invalid_client"}`, 401)
			return
		}
		hash := sha256.Sum256([]byte(r.Form.Get("code_verifier")))
		if base64.RawURLEncoding.EncodeToString(hash[:]) != idp.verify {
			http.Error(w, "PKCE mismatch", 400)
			return
		}
		claims := map[string]any{}
		for k, v := range idp.codes[r.Form.Get("code")] {
			claims[k] = v
		}
		claims["iss"], claims["aud"], claims["nonce"] = issuer, client, idp.nonce
		claims["exp"], claims["iat"] = time.Now().Add(time.Minute).Unix(), time.Now().Unix()
		raw, _ := json.Marshal(claims)
		signed, _ := idp.signer.Sign(raw)
		jwt, _ := signed.CompactSerialize()
		json.NewEncoder(w).Encode(map[string]any{"access_token": "x", "token_type": "Bearer", "id_token": jwt})
	default:
		http.NotFound(w, r)
	}
}

// provider registers an OIDC provider for this IdP.
func (idp *fakeIdP) provider(t *testing.T, name string, policy ProviderPolicy, groups string) Provider {
	t.Helper()
	in := providerInput{Provider: Provider{Name: name, Kind: "oidc", Issuer: idp.server.URL, ClientID: "client-" + name, Enabled: true, Policy: policy, Directory: DirectoryConfig{Groups: groups}}, ClientSecret: "secret", CA: idp.ca}
	return decode[Provider](t, idp.f.call(t, "POST", "/api/authentication/providers", in, idp.f.admin, 200))
}

// begin follows a start response to the callback with these claims, and
// returns the callback response.
func (idp *fakeIdP) follow(t *testing.T, providerID string, start *httptest.ResponseRecorder, claims map[string]any) *httptest.ResponseRecorder {
	t.Helper()
	u, _ := url.Parse(decode[map[string]string](t, start)["url"])
	idp.mu.Lock()
	idp.n++
	code := "code-" + strings.Repeat("x", idp.n)
	idp.codes[code] = claims
	idp.nonce, idp.verify = u.Query().Get("nonce"), u.Query().Get("code_challenge")
	idp.mu.Unlock()
	return idp.f.call(t, "GET", "/auth/callback/"+providerID+"?state="+url.QueryEscape(u.Query().Get("state"))+"&code="+code, nil, findCookie(t, start, "wmi_oauth"), 303)
}

// signIn signs in through a provider and returns the redirect target and
// the session cookie, if one was issued.
func (idp *fakeIdP) signIn(t *testing.T, providerID string, claims map[string]any) (string, *http.Cookie) {
	t.Helper()
	idp.f.m.limits.reset()
	w := idp.follow(t, providerID, idp.f.call(t, "POST", "/api/auth/providers/"+providerID+"/start", nil, nil, 200), claims)
	for _, c := range w.Result().Cookies() {
		if c.Name == "wmi_session" && c.MaxAge > 0 {
			return w.Header().Get("Location"), c
		}
	}
	return w.Header().Get("Location"), nil
}

// addUser creates a local account with a role and signs it in.
func (f authFixture) addUser(t *testing.T, name, role string) (string, *http.Cookie) {
	t.Helper()
	u := decode[map[string]string](t, f.call(t, "POST", "/api/users", map[string]string{"username": name, "password": testPassword, "role": role}, f.admin, 201))
	return u["id"], findCookie(t, f.login(t, name, 200), "wmi_session")
}

// workspaces creates the automation workspace tables auth reads, as the
// workspaces module would, and returns a new workspace's ID.
func (f authFixture) workspace(t *testing.T, name string) string {
	t.Helper()
	ctx := context.Background()
	_, err := f.m.DB.Exec(ctx, `CREATE TABLE IF NOT EXISTS workspaces(id uuid PRIMARY KEY,name text NOT NULL);
CREATE TABLE IF NOT EXISTS workspace_members(workspace_id uuid NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,user_id uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
 role text NOT NULL CHECK(role IN ('admin','viewer')),added_by text NOT NULL,added_at timestamptz NOT NULL DEFAULT now(),PRIMARY KEY(workspace_id,user_id));
CREATE TABLE IF NOT EXISTS workspace_groups(id uuid PRIMARY KEY,workspace_id uuid NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,name text NOT NULL,members uuid[] NOT NULL DEFAULT '{}');`)
	if err != nil {
		t.Fatal(err)
	}
	id := platform.ID()
	if _, err = f.m.DB.Exec(ctx, `INSERT INTO workspaces VALUES($1,$2)`, id, name); err != nil {
		t.Fatal(err)
	}
	return id
}

func (f authFixture) membership(t *testing.T, workspace, user string) string {
	t.Helper()
	var role string
	_ = f.m.DB.QueryRow(context.Background(), `SELECT role FROM workspace_members WHERE workspace_id::text=$1 AND user_id::text=$2`, workspace, user).Scan(&role)
	return role
}

func (f authFixture) me(t *testing.T, c *http.Cookie) map[string]string {
	t.Helper()
	// Only the text fields: sections is an object.
	out := map[string]string{}
	for k, v := range decode[map[string]any](t, f.call(t, "GET", "/api/me", nil, c, 200)) {
		if s, ok := v.(string); ok {
			out[k] = s
		}
	}
	return out
}

func (f authFixture) getProvider(t *testing.T, id string) Provider {
	t.Helper()
	for _, p := range decode[[]Provider](t, f.call(t, "GET", "/api/authentication/providers", nil, f.admin, 200)) {
		if p.ID == id {
			return p
		}
	}
	t.Fatalf("no provider %s", id)
	return Provider{}
}
