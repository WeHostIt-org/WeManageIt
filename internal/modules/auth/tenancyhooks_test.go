package auth

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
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

// TestTenantGateSeesEverySignIn: every way to be signed in reaches the
// tenant gate (docs/TENANCY.md, "The request's tenant"), so a tenant's
// member confined by it stays confined whether the session came from a
// password, a second factor, a recovery code or single sign-on, and an API
// key of theirs is judged the same way. Sign-ins that never reach the gate
// (File Sharing's WebDAV, SFTP and FTP) refuse the member outright.
func TestTenantGateSeesEverySignIn(t *testing.T) {
	f := fixture(t)
	ctx := context.Background()
	memberID, _ := f.addUser(t, "tenant-member", "viewer")
	// A stand-in for the tenancy gate: the member reaches only their own
	// account (/api/me…), as inside a tenant.
	var mu sync.Mutex
	gated := map[string]int{}
	f.m.SetTenantGate(func(w http.ResponseWriter, r *http.Request) (*http.Request, bool) {
		u := platform.CurrentUser(r)
		mu.Lock()
		gated[u.ID]++
		mu.Unlock()
		if u.ID == memberID && r.URL.Path != "/api/me" && !strings.HasPrefix(r.URL.Path, "/api/me/") {
			platform.Error(w, 404, "Not found")
			return r, false
		}
		return r, true
	})
	f.m.SetTenantStaff(func(_ context.Context, id string) bool { return id != memberID })
	confined := func(how string, c *http.Cookie) {
		t.Helper()
		mu.Lock()
		before := gated[memberID]
		mu.Unlock()
		f.call(t, "GET", "/api/probe", nil, c, 404)
		if f.me(t, c)["id"] != memberID {
			t.Fatalf("%s: the session is not the member's", how)
		}
		mu.Lock()
		after := gated[memberID]
		mu.Unlock()
		if after-before != 2 {
			t.Fatalf("%s: the gate saw %d of 2 requests", how, after-before)
		}
	}

	// Password.
	_, session := f.addUserSession(t, "tenant-member")
	confined("password", session)

	// Single sign-on (OpenID Connect), with the member's linked identity.
	key, err := testKey(t)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := jose.NewSigner(jose.SigningKey{Algorithm: jose.RS256, Key: key}, (&jose.SignerOptions{}).WithType("JWT").WithHeader("kid", "test"))
	if err != nil {
		t.Fatal(err)
	}
	var issuer, nonce, challenge string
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
			raw, _ := json.Marshal(map[string]any{"iss": issuer, "sub": "tenant-member-subject", "aud": "test-client", "exp": time.Now().Add(time.Minute).Unix(), "iat": time.Now().Unix(), "nonce": nonce})
			signed, _ := signer.Sign(raw)
			jwt, _ := signed.CompactSerialize()
			json.NewEncoder(w).Encode(map[string]any{"access_token": "unused", "token_type": "Bearer", "id_token": jwt})
		default:
			http.NotFound(w, r)
		}
	}))
	defer provider.Close()
	issuer = provider.URL
	ca := string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: provider.Certificate().Raw}))
	f.call(t, "PUT", "/api/authentication/settings", AuthSettings{PublicURL: "https://manage.example.org"}, f.admin, 200)
	p := decode[Provider](t, f.call(t, "POST", "/api/authentication/providers", providerInput{Provider: Provider{Name: "Tenant OIDC", Kind: "oidc", Issuer: issuer, ClientID: "test-client", Enabled: true}, ClientSecret: "client-secret", CA: ca}, f.admin, 200))
	sso := func(path string, c *http.Cookie) *httptest.ResponseRecorder {
		t.Helper()
		w := f.call(t, "POST", path, nil, c, 200)
		out := decode[map[string]string](t, w)
		u, _ := url.Parse(out["url"])
		mu.Lock()
		nonce, challenge = u.Query().Get("nonce"), u.Query().Get("code_challenge")
		mu.Unlock()
		state := findCookie(t, w, "wmi_oauth")
		return f.call(t, "GET", "/auth/callback/"+p.ID+"?state="+url.QueryEscape(u.Query().Get("state"))+"&code=good", nil, state, 303)
	}
	if loc := sso("/api/me/identities/"+p.ID+"/link", session).Header().Get("Location"); !strings.Contains(loc, "auth=linked") {
		t.Fatalf("link: %s", loc)
	}
	confined("single sign-on", findCookie(t, sso("/api/auth/providers/"+p.ID+"/start", nil), "wmi_session"))

	// A second factor, then a recovery code.
	setup := decode[map[string]string](t, f.call(t, "POST", "/api/me/totp/begin", nil, session, 200))
	step := time.Now().Unix() / 30
	codes := decode[struct {
		RecoveryCodes []string `json:"recoveryCodes"`
	}](t, f.call(t, "POST", "/api/me/totp/finish", map[string]string{"challenge": setup["challenge"], "code": totpCode(setup["secret"], step)}, session, 200))
	second := findCookie(t, f.login(t, "tenant-member", 202), "wmi_challenge")
	confined("second factor", findCookie(t, f.call(t, "POST", "/api/auth/factor/totp", map[string]string{"code": totpCode(setup["secret"], step+1)}, second, 200), "wmi_session"))
	second = findCookie(t, f.login(t, "tenant-member", 202), "wmi_challenge")
	recovered := findCookie(t, f.call(t, "POST", "/api/auth/factor/totp", map[string]string{"code": codes.RecoveryCodes[0]}, second, 200), "wmi_session")
	confined("recovery code", recovered)

	// The member's own API key is judged by the gate too.
	f.withKey(t, f.apiKey(t, recovered, "viewer"), 404)

	// File protocol sign-ins never pass the gate: they refuse the member,
	// by SSH key and by password, and still admit platform staff.
	if _, err := f.m.ProtocolKey(ctx, memberID, "127.0.0.1", "sftp"); !errors.Is(err, ErrProtocolFailed) {
		t.Fatalf("SSH key sign-in for a tenant member: %v", err)
	}
	if _, err := f.m.ProtocolKey(ctx, f.id, "127.0.0.1", "sftp"); err != nil {
		t.Fatalf("SSH key sign-in for staff: %v", err)
	}
	shareID, _ := f.addUser(t, "tenant-share", "viewer")
	if _, err := f.m.DB.Exec(ctx, `UPDATE users SET kind='share' WHERE id=$1`, shareID); err != nil {
		t.Fatal(err)
	}
	if _, err := f.m.ProtocolPassword(ctx, "tenant-share", testPassword, "127.0.0.1", "webdav", nil); err != nil {
		t.Fatalf("password sign-in for staff: %v", err)
	}
	f.m.SetTenantStaff(func(_ context.Context, id string) bool { return id != memberID && id != shareID })
	if _, err := f.m.ProtocolPassword(ctx, "tenant-share", testPassword, "127.0.0.1", "webdav", nil); !errors.Is(err, ErrProtocolFailed) {
		t.Fatalf("password sign-in for a tenant member: %v", err)
	}
}
