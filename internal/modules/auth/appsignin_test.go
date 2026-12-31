package auth

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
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
	f.exec(`UPDATE users SET display_name='Ada Admin',email='ada@example.org',email_vouched='Ada@example.org' WHERE id::text=$1`, f.id)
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

	// An address nobody vouched for is not verified.
	f.exec(`UPDATE users SET email_vouched='' WHERE id::text=$1`, f.id)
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

func (f *appFixture) claims(id string) map[string]any {
	f.t.Helper()
	raw, err := base64.RawURLEncoding.DecodeString(strings.Split(id, ".")[1])
	out := map[string]any{}
	if err == nil {
		err = json.Unmarshal(raw, &out)
	}
	if err != nil {
		f.t.Fatal(err)
	}
	return out
}

// Who only knows an administrator's password gets nothing of the API, and so
// must not become somebody in an app either.
func TestAppSignInNeedsTheFactorOfTheRole(t *testing.T) {
	f := newSignInFixture(t)
	in := f.signInRequest()
	f.approve(f.admin, in)
	f.exec(`UPDATE auth_settings SET policy=jsonb_build_object('mfaRoles',jsonb_build_array('admin'))`)
	f.m.policyAt = time.Time{}
	f.call(t, "GET", "/api/probe", nil, f.admin, 403)
	w := f.call(t, "POST", "/api/me/connected-apps/approve", in, f.admin, 403)
	if !strings.Contains(w.Body.String(), `"stepUp":true`) || !strings.Contains(w.Body.String(), `"assurance":"mfa"`) {
		t.Fatal(w.Body)
	}
	// Someone who is an administrator for an hour needs it as well.
	f.exec(`UPDATE users SET role='viewer' WHERE id::text=$1`, f.id)
	f.approve(f.admin, in)
	f.exec(`INSERT INTO auth_elevations(id,user_id,role,justification,minutes,state,expires_at) VALUES('00000000-0000-4000-8000-0000000000ac',$1,'admin','test',60,'active',now()+interval '1 hour')`, f.id)
	f.call(t, "POST", "/api/me/connected-apps/approve", in, f.admin, 403)
	f.exec(`UPDATE sessions SET amr='{pwd,otp}'`)
	got := decode[signInAnswer](t, f.form("/oauth/apps/token", codeForm(f.approve(f.admin, in)), 200))
	if amr := fmt.Sprint(f.claims(got.ID)["amr"]); amr != "[pwd otp mfa]" {
		t.Fatal(amr)
	}
}

func TestAppSignInAsksAgain(t *testing.T) {
	f := newSignInFixture(t)
	in := f.signInRequest()
	f.approve(f.admin, in)
	known := func(status int) bool {
		t.Helper()
		w := f.call(t, "POST", "/api/me/connected-apps/review", in, f.admin, status)
		return status == 200 && decode[ConnectedAppReview](t, w).Known
	}
	if !known(200) {
		t.Fatal("not known")
	}
	in.Prompt = "consent"
	if known(200) {
		t.Fatal("prompt=consent goes straight through")
	}
	for _, p := range []string{"none", "login", "consent login"} {
		in.Prompt = p
		known(400)
	}
	in.Prompt, in.MaxAge = "", "soon"
	known(400)
	f.exec(`UPDATE sessions SET authenticated_at=now()-interval '10 minutes'`)
	in.MaxAge = "60"
	f.call(t, "POST", "/api/me/connected-apps/approve", in, f.admin, 403)
	in.MaxAge = "3600"
	f.approve(f.admin, in)
	in.MaxAge = ""

	// Another return address is another place to be sent to.
	f.exec(`UPDATE sessions SET authenticated_at=now()`)
	change := ConnectedAppInput{Name: "Streaming", RedirectURI: botReturn, Scopes: []string{"groups", "email"}, SignIn: true, Enabled: true}
	path := "/api/iam/connected-apps/" + f.app.ID
	f.call(t, "PUT", path, change, f.admin, 200)
	if !known(200) {
		t.Fatal("another name ended the connections")
	}
	change.RedirectURI += "/new"
	f.call(t, "PUT", path, change, f.admin, 200)
	in.RedirectURI = change.RedirectURI
	if known(200) {
		t.Fatal("still known with another return address")
	}
}

func TestAppSigningKeyIsReplaced(t *testing.T) {
	f := newSignInFixture(t)
	published := func() (ids []string) {
		t.Helper()
		var set jose.JSONWebKeySet
		if err := json.Unmarshal(f.public("/oauth/apps/jwks", "", 200).Body.Bytes(), &set); err != nil {
			t.Fatal(err)
		}
		for _, k := range set.Keys {
			ids = append(ids, k.KeyID)
		}
		return ids
	}
	signer := func() string {
		t.Helper()
		got := decode[signInAnswer](t, f.form("/oauth/apps/token", codeForm(f.approve(f.admin, f.signInRequest())), 200))
		token, err := jose.ParseSigned(got.ID, []jose.SignatureAlgorithm{jose.RS256})
		if err != nil {
			t.Fatal(err)
		}
		return token.Signatures[0].Header.KeyID
	}
	first := published()
	if len(first) != 1 || signer() != first[0] {
		t.Fatalf("%v", first)
	}
	f.call(t, "POST", "/api/iam/connected-app-signing-key", nil, f.admin, 200)
	both := published()
	if len(both) != 2 || both[1] != first[0] || signer() != both[0] {
		t.Fatalf("%v then %v", first, both)
	}
	// The old one goes an hour after it was replaced, however old it was.
	f.exec(`UPDATE auth_app_keys SET created_at=created_at-interval '61 minutes'`)
	if now := published(); !slices.Equal(now, both[:1]) {
		t.Fatalf("%v", now)
	}
	f.call(t, "POST", "/api/iam/connected-app-signing-key", nil, f.admin, 200)
	var kept int
	if err := f.m.DB.QueryRow(context.Background(), `SELECT count(*) FROM auth_app_keys`).Scan(&kept); err != nil || kept != 2 {
		t.Fatal(kept, err)
	}
	// Reading the keys does not wait for one being made.
	tx, err := f.m.DB.Begin(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(context.Background())
	if _, err = tx.Exec(context.Background(), `SELECT pg_advisory_xact_lock(hashtext(current_schema() || ':wmi.auth.appkeys'))`); err != nil {
		t.Fatal(err)
	}
	published()
}

func TestAppAddressesAreLimitedApart(t *testing.T) {
	f := newSignInFixture(t)
	for range 300 {
		f.public("/oauth/apps/jwks", "", 200)
	}
	f.public("/oauth/apps/jwks", "", 429)
	got := decode[signInAnswer](t, f.form("/oauth/apps/token", codeForm(f.approve(f.admin, f.signInRequest())), 200))
	f.public("/oauth/apps/userinfo", got.Access, 200)
}

func TestVouchedEmail(t *testing.T) {
	f := newSignInFixture(t)
	got := decode[signInAnswer](t, f.form("/oauth/apps/token", codeForm(f.approve(f.admin, f.signInRequest())), 200))
	verified := func() bool {
		t.Helper()
		var out map[string]any
		if err := json.Unmarshal(f.public("/oauth/apps/userinfo", got.Access, 200).Body.Bytes(), &out); err != nil {
			t.Fatal(err)
		}
		return out["email_verified"] == true
	}
	// From SCIM or from before: nobody says who checked it.
	f.exec(`UPDATE users SET email='ada@example.org' WHERE id::text=$1`, f.id)
	if verified() {
		t.Fatal("an address of unknown origin is verified")
	}
	f.call(t, "PUT", "/api/users/"+f.id+"/email", map[string]string{"email": "ada@example.org"}, f.admin, 200)
	if !verified() {
		t.Fatal("an administrator's word does not count")
	}
	f.exec(`UPDATE users SET email='other@example.org' WHERE id::text=$1`, f.id)
	if verified() {
		t.Fatal("it stays verified with another address")
	}
}
