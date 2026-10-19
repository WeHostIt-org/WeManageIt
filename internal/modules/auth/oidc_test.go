package auth

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	jose "github.com/go-jose/go-jose/v4"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestOIDCVerificationLinkingAndState(t *testing.T) {
	f := fixture(t)
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := jose.NewSigner(jose.SigningKey{Algorithm: jose.RS256, Key: key}, (&jose.SignerOptions{}).WithType("JWT").WithHeader("kid", "test"))
	if err != nil {
		t.Fatal(err)
	}
	var issuer, nonce, challenge string
	var mu sync.Mutex
	exchanges := 0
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
			exchanges++
			hash := sha256.Sum256([]byte(r.Form.Get("code_verifier")))
			if base64.RawURLEncoding.EncodeToString(hash[:]) != challenge {
				http.Error(w, "PKCE mismatch", 400)
				return
			}
			claims := map[string]any{"iss": issuer, "sub": "subject-123", "aud": "test-client", "exp": time.Now().Add(time.Minute).Unix(), "iat": time.Now().Unix(), "nonce": nonce}
			switch r.Form.Get("code") {
			case "wrong-nonce":
				claims["nonce"] = "wrong"
			case "wrong-aud":
				claims["aud"] = "other-client"
			case "expired":
				claims["exp"] = time.Now().Add(-time.Hour).Unix()
			}
			raw, _ := json.Marshal(claims)
			signed, _ := signer.Sign(raw)
			jwt, _ := signed.CompactSerialize()
			json.NewEncoder(w).Encode(map[string]any{"access_token": "never-persist-this-token", "token_type": "Bearer", "id_token": jwt})
		default:
			http.NotFound(w, r)
		}
	}))
	defer provider.Close()
	issuer = provider.URL
	ca := string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: provider.Certificate().Raw}))
	f.call(t, "PUT", "/api/authentication/settings", AuthSettings{PublicURL: "https://manage.example.org", Registration: true, Approval: false}, f.admin, 200)
	p := decode[Provider](t, f.call(t, "POST", "/api/authentication/providers", providerInput{Provider: Provider{Name: "Test OIDC", Kind: "oidc", Issuer: issuer, ClientID: "test-client", Enabled: true}, ClientSecret: "private-client-secret", CA: ca}, f.admin, 200))
	start := func(link bool) (*http.Cookie, string) {
		t.Helper()
		path := "/api/auth/providers/" + p.ID + "/start"
		cookie := (*http.Cookie)(nil)
		if link {
			path = "/api/me/identities/" + p.ID + "/link"
			cookie = f.admin
		}
		w := f.call(t, "POST", path, nil, cookie, 200)
		out := decode[map[string]string](t, w)
		u, _ := url.Parse(out["url"])
		mu.Lock()
		nonce = u.Query().Get("nonce")
		challenge = u.Query().Get("code_challenge")
		mu.Unlock()
		if u.Query().Get("code_challenge_method") != "S256" || nonce == "" {
			t.Fatal("missing PKCE/nonce")
		}
		stateCookie := findCookie(t, w, "wmi_oauth")
		if stateCookie.SameSite != http.SameSiteLaxMode || !stateCookie.HttpOnly {
			t.Fatal("unsafe state cookie")
		}
		return stateCookie, u.Query().Get("state")
	}
	callback := func(cookie *http.Cookie, state, code string) *httptest.ResponseRecorder {
		return f.call(t, "GET", "/auth/callback/"+p.ID+"?state="+url.QueryEscape(state)+"&code="+code, nil, cookie, 303)
	}
	cookie, state := start(false)
	w := callback(nil, state, "good")
	if !strings.Contains(w.Header().Get("Location"), "failed") {
		t.Fatal("unbound state accepted")
	}
	mu.Lock()
	if exchanges != 0 {
		t.Fatal("exchanged without browser binding")
	}
	mu.Unlock()
	for _, code := range []string{"wrong-nonce", "wrong-aud", "expired"} {
		cookie, state = start(false)
		w = callback(cookie, state, code)
		if !strings.Contains(w.Header().Get("Location"), "failed") {
			t.Fatalf("accepted %s", code)
		}
	}
	cookie, state = start(true)
	w = callback(cookie, state, "good")
	if loc := w.Header().Get("Location"); !strings.HasPrefix(loc, "/?auth=linked&provider=") || !strings.HasSuffix(loc, "#Security") {
		t.Fatal(w.Header())
	}
	// The identical external subject signs in as the explicitly linked local account.
	cookie, state = start(false)
	w = callback(cookie, state, "good")
	session := findCookie(t, w, "wmi_session")
	me := decode[map[string]string](t, f.call(t, "GET", "/api/me", nil, session, 200))
	if me["id"] != f.id {
		t.Fatal("link created another account", me)
	}
	if callback(cookie, state, "good").Header().Get("Location") != "/?auth=failed" {
		t.Fatal("state replay accepted")
	}
	listing := f.call(t, "GET", "/api/authentication/providers", nil, f.admin, 200)
	if strings.Contains(listing.Body.String(), "private-client-secret") || strings.Contains(listing.Body.String(), "BEGIN CERTIFICATE") {
		t.Fatal("provider secret leaked")
	}
	p.Enabled = false
	f.call(t, "PUT", "/api/authentication/providers/"+p.ID, providerInput{Provider: p}, f.admin, 200)
	f.call(t, "POST", "/api/auth/providers/"+p.ID+"/start", nil, nil, 404)
}
