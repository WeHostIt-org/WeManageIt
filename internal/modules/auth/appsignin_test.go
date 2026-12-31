package auth

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"github.com/go-jose/go-jose/v4"
)

type signInAnswer struct {
	appTokens
	ID string `json:"id_token"`
}

// newSignInFixture is a fixture whose app only signs people in.
func newSignInFixture(t *testing.T) *appFixture {
	f := newAppFixture(t)
	f.exec(`UPDATE auth_settings SET public_url='https://wmi.example.org'`)
	in := ConnectedAppInput{Name: "Streams", RedirectURI: botReturn, Scopes: []string{"groups", "email"}, SignIn: true, Enabled: true}
	f.app = decode[ConnectedAppSecret](t, f.call(t, "POST", "/api/iam/connected-apps", in, f.admin, 201))
	if f.app.Issuer != "https://wmi.example.org/oauth/apps" {
		t.Fatalf("issuer %q", f.app.Issuer)
	}
	return f
}

func (f *appFixture) signInRequest() ConnectedAppRequest {
	in := f.request()
	in.Scope, in.Nonce = "openid profile email", "nonce-1"
	return in
}

func (f *appFixture) public(path, token string, status int) *httptest.ResponseRecorder {
	f.t.Helper()
	r := httptest.NewRequest("GET", path, nil)
	r.RemoteAddr = "127.0.0.1:50000"
	if token != "" {
		r.Header.Set("Authorization", "Bearer "+token)
	}
	w := httptest.NewRecorder()
	f.handler.ServeHTTP(w, r)
	if w.Code != status {
		f.t.Fatalf("GET %s: got %d want %d: %s", path, w.Code, status, w.Body.String())
	}
	return w
}

func TestAppSignIn(t *testing.T) {
	f := newSignInFixture(t)
	ctx := context.Background()
	f.exec(`UPDATE users SET display_name='Ada Admin',email='ada@example.org' WHERE id::text=$1`, f.id)
	f.exec(`INSERT INTO iam_groups(id,name) VALUES('00000000-0000-4000-8000-0000000000aa','Streaming Crew'),('00000000-0000-4000-8000-0000000000ab','Not Theirs')`)
	f.exec(`INSERT INTO iam_group_members(group_id,user_id) VALUES('00000000-0000-4000-8000-0000000000aa',$1)`, f.id)

	in := f.signInRequest()
	review := func() ConnectedAppReview {
		return decode[ConnectedAppReview](t, f.call(t, "POST", "/api/me/connected-apps/review", in, f.admin, 200))
	}
	if got := review(); !got.SignIn || got.Known || !slices.Equal(got.Scopes, []string{"openid", "profile", "email", "groups"}) {
		t.Fatalf("review %+v", got)
	}
	// An older sign-in is enough: the app gets no power over the account.
	f.exec(`UPDATE sessions SET authenticated_at=now()-interval '1 hour'`)
	answer := decode[signInAnswer](t, f.form("/oauth/apps/token", codeForm(f.approve(f.admin, in)), 200))
	if answer.Refresh != "" || answer.Expires != 300 || !review().Known {
		t.Fatalf("answer %+v", answer)
	}

	// As a client of OpenID Connect checks it, from what is published.
	var found struct {
		Issuer string `json:"issuer"`
	}
	if err := json.Unmarshal(f.public("/oauth/apps/.well-known/openid-configuration", "", 200).Body.Bytes(), &found); err != nil || found.Issuer != "https://wmi.example.org/oauth/apps" {
		t.Fatalf("%+v %v", found, err)
	}
	raw := f.public("/oauth/apps/jwks", "", 200).Body.Bytes()
	if strings.Contains(string(raw), `"d"`) {
		t.Fatal("the private key is published")
	}
	var set jose.JSONWebKeySet
	if err := json.Unmarshal(raw, &set); err != nil {
		t.Fatal(err)
	}
	keys := &oidc.StaticKeySet{}
	for _, k := range set.Keys {
		keys.PublicKeys = append(keys.PublicKeys, k.Key)
	}
	proof, err := oidc.NewVerifier(found.Issuer, keys, &oidc.Config{ClientID: f.app.ClientID}).Verify(ctx, answer.ID)
	if err != nil {
		t.Fatal(err)
	}
	var claims struct {
		Name, Email string
		Username    string `json:"preferred_username"`
		Verified    bool   `json:"email_verified"`
		Groups      []string
		AuthTime    int64 `json:"auth_time"`
	}
	if err = proof.Claims(&claims); err != nil {
		t.Fatal(err)
	}
	if proof.Subject != f.id || proof.Nonce != "nonce-1" || claims.Name != "Ada Admin" || claims.Username != "administrator" || claims.Email != "ada@example.org" ||
		!claims.Verified || !slices.Equal(claims.Groups, []string{"Streaming Crew"}) || time.Since(time.Unix(claims.AuthTime, 0)) < 59*time.Minute {
		t.Fatalf("%+v %+v", proof, claims)
	}

	// The token tells who signed in, and opens nothing of the API.
	if w := f.public("/oauth/apps/userinfo", answer.Access, 200); !strings.Contains(w.Body.String(), "Streaming Crew") {
		t.Fatal(w.Body)
	}
	f.bearer(answer.Access, "GET", "/api/probe", 401)
	f.public("/oauth/apps/userinfo", "", 401)
	f.public("/oauth/apps/userinfo", "wmiu_x", 401)

	// An address they typed themselves is not vouched for.
	f.exec(`UPDATE users SET email_self='Ada@example.org' WHERE id::text=$1`, f.id)
	if w := f.public("/oauth/apps/userinfo", answer.Access, 200); !strings.Contains(w.Body.String(), `"email_verified":false`) {
		t.Fatal(w.Body)
	}

	// It counts as one connection, stays while others come and go, and
	// ending it asks again.
	f.approve(f.admin, in)
	mine := decode[[]AppConnection](t, f.call(t, "GET", "/api/me/connected-apps", nil, f.admin, 200))
	if len(mine) != 1 || !mine[0].SignIn || mine[0].LastUsed == nil {
		t.Fatalf("mine %+v", mine)
	}
	f.call(t, "DELETE", "/api/me/connected-apps/"+mine[0].ID, nil, f.admin, 200)
	f.public("/oauth/apps/userinfo", answer.Access, 401)
	if review().Known {
		t.Fatal("still known")
	}
}

func TestAppSignInRefuses(t *testing.T) {
	f := newSignInFixture(t)
	in := f.signInRequest()
	in.Scope = "profile"
	f.call(t, "POST", "/api/me/connected-apps/approve", in, f.admin, 400)
	in = f.signInRequest()

	// A code works once, for its own verifier, and never for another app.
	code := f.approve(f.admin, in)
	wrong := codeForm(code)
	wrong.Set("code_verifier", desktopVerifier+"x")
	f.form("/oauth/apps/token", wrong, 400)
	code = f.approve(f.admin, in)
	got := decode[signInAnswer](t, f.form("/oauth/apps/token", codeForm(code), 200))
	f.form("/oauth/apps/token", codeForm(code), 400)
	f.public("/oauth/apps/userinfo", got.Access, 401)
	f.form("/oauth/apps/token", refreshForm(got.Access), 400)

	// Without a public address there is no name to sign with.
	code = f.approve(f.admin, in)
	f.exec(`UPDATE auth_settings SET public_url=''`)
	f.public("/oauth/apps/.well-known/openid-configuration", "", 404)
	f.form("/oauth/apps/token", codeForm(code), 500)
	f.call(t, "POST", "/api/iam/connected-apps", ConnectedAppInput{Name: "Wiki", RedirectURI: botReturn, SignIn: true, Enabled: true}, f.admin, 400)
	f.exec(`UPDATE auth_settings SET public_url='https://wmi.example.org'`)

	// Neither a desktop session, nor a guest, nor someone turned off since.
	code = f.approve(f.admin, in)
	f.exec(`UPDATE users SET kind='guest' WHERE id::text=$1`, f.id)
	f.form("/oauth/apps/token", codeForm(code), 400)
	f.call(t, "POST", "/api/me/connected-apps/approve", in, f.admin, 403)
	f.exec(`UPDATE users SET kind='person' WHERE id::text=$1`, f.id)
	f.exec(`UPDATE sessions SET client='desktop'`)
	f.call(t, "POST", "/api/me/connected-apps/approve", in, f.admin, 403)
	f.exec(`UPDATE sessions SET client=''`)

	// What an app is for stays, and it is told nothing beyond who signs in.
	path := "/api/iam/connected-apps/" + f.app.ID
	change := ConnectedAppInput{Name: "Streams", RedirectURI: botReturn, Scopes: []string{"probe:read"}, Enabled: true}
	f.call(t, "PUT", path, change, f.admin, 400)
	change.SignIn = true
	f.call(t, "PUT", path, change, f.admin, 400)
	change.Scopes = nil
	if app := decode[ConnectedApp](t, f.call(t, "PUT", path, change, f.admin, 200)); !slices.Equal(app.Scopes, []string{"openid", "profile"}) {
		t.Fatalf("%+v", app)
	}
	// What the administrator took away is not told, though it was allowed.
	got = decode[signInAnswer](t, f.form("/oauth/apps/token", codeForm(f.approve(f.admin, in)), 200))
	if w := f.public("/oauth/apps/userinfo", got.Access, 200); strings.Contains(w.Body.String(), "groups") || strings.Contains(w.Body.String(), "email") {
		t.Fatal(w.Body)
	}
	// Turned off, a sign-in on its way ends.
	code = f.approve(f.admin, in)
	change.Enabled = false
	f.call(t, "PUT", path, change, f.admin, 200)
	f.form("/oauth/apps/token", codeForm(code), 401)
	f.public("/oauth/apps/userinfo", got.Access, 401)
	f.form("/oauth/apps/token", url.Values{"grant_type": {"authorization_code"}}, 401)
}
