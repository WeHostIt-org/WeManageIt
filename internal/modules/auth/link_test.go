package auth

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

// TestLinkOutcomes links a provider from Account & security and checks
// every outcome says what happened, the move from an account created at
// an earlier sign-in, and that nothing links by name or email.
func TestLinkOutcomes(t *testing.T) {
	f := fixture(t)
	ctx := context.Background()
	idp := newIdP(t, f)
	p := idp.provider(t, "WeHostIt", ProviderPolicy{Provisioning: "jit"}, "")
	where := func(code string) string { return "/?auth=" + code + "&provider=" + p.ID + "#Security" }
	link := func(c *http.Cookie, claims map[string]any) string {
		t.Helper()
		f.m.mu.Lock()
		f.m.attempts = nil
		f.m.mu.Unlock()
		start := f.call(t, "POST", "/api/me/identities/"+p.ID+"/link", nil, c, 200)
		// The browser's way back from the provider carries the Lax state
		// cookie; the Strict session cookie is not needed for it.
		if oauth := findCookie(t, start, "wmi_oauth"); oauth.SameSite != http.SameSiteLaxMode {
			t.Fatalf("state cookie SameSite %v", oauth.SameSite)
		}
		w := idp.follow(t, p.ID, start, claims)
		for _, set := range w.Result().Cookies() {
			if set.Name == "wmi_session" {
				t.Fatal("linking changed the session cookie")
			}
		}
		return w.Header().Get("Location")
	}
	userOf := func(subject string) (id string) {
		t.Helper()
		_ = f.m.DB.QueryRow(ctx, `SELECT user_id::text FROM auth_identities WHERE provider_id::text=$1 AND subject=$2`, p.ID, subject).Scan(&id)
		return
	}

	// Kyle signed in through SSO once, which created an account, and later
	// got a local account.
	_, auto := idp.signIn(t, p.ID, map[string]any{"sub": "kyle-sub"})
	autoID := f.me(t, auto)["id"]
	autoName := f.me(t, auto)["username"]
	kyleID, kyle := f.addUser(t, "kyle", "operator")

	// Linking that sign-in to the local account says why it did not link,
	// in provider health and the audit trail too.
	// A login long before the link (a browser still signed in) cannot move.
	if to := link(kyle, map[string]any{"sub": "kyle-sub", "auth_time": float64(time.Now().Add(-time.Hour).Unix())}); to != where("link-other") {
		t.Fatalf("duplicate subject: %s", to)
	}
	if c := decode[LinkConflict](t, f.call(t, "GET", "/api/me/identities/conflict", nil, kyle, 200)); c.Movable || !strings.Contains(c.Reason, "did not confirm") {
		t.Fatalf("stale login offered for moving: %+v", c)
	}
	f.call(t, "POST", "/api/me/identities/conflict/move", MoveInput{}, kyle, 409)
	if to := link(kyle, map[string]any{"sub": "kyle-sub", "auth_time": float64(time.Now().Unix())}); to != where("link-other") {
		t.Fatalf("duplicate subject: %s", to)
	}
	if userOf("kyle-sub") != autoID {
		t.Fatal("the sign-in moved without being asked")
	}
	var health string
	_ = f.m.DB.QueryRow(ctx, `SELECT COALESCE(health->>'lastError','') FROM auth_providers WHERE id::text=$1`, p.ID).Scan(&health)
	if !strings.Contains(health, "linked to another account") {
		t.Fatalf("health %q", health)
	}
	if countRows(ctx, f.m.DB, `SELECT count(*) FROM audit WHERE action='auth.sso' AND outcome LIKE '%linked to another account%'`) == 0 {
		t.Fatal("refused link not audited")
	}
	c := decode[LinkConflict](t, f.call(t, "GET", "/api/me/identities/conflict", nil, kyle, 200))
	if c.Username != autoName || !c.Movable || c.Provider != "WeHostIt" {
		t.Fatalf("conflict %+v", c)
	}
	// An account with its own password is not empty: never moved.
	f.m.DB.Exec(ctx, `UPDATE users SET password_hash='x' WHERE id::text=$1`, autoID)
	if c = decode[LinkConflict](t, f.call(t, "GET", "/api/me/identities/conflict", nil, kyle, 200)); c.Movable || c.Reason == "" {
		t.Fatalf("account with a password offered for moving: %+v", c)
	}
	f.call(t, "POST", "/api/me/identities/conflict/move", MoveInput{Retire: true}, kyle, 409)
	f.m.DB.Exec(ctx, `UPDATE users SET password_hash='' WHERE id::text=$1`, autoID)
	// Another person cannot use Kyle's conflict.
	_, other := f.addUser(t, "other", "viewer")
	f.call(t, "POST", "/api/me/identities/conflict/move", MoveInput{}, other, 404)

	// The confirmed move: the sign-in now belongs to Kyle, the automatic
	// account's sessions end and it is retired.
	res := decode[MoveResult](t, f.call(t, "POST", "/api/me/identities/conflict/move", MoveInput{Retire: true}, kyle, 200))
	if !res.Moved || !res.Retired || res.From != autoName || res.To != "kyle" {
		t.Fatalf("move %+v", res)
	}
	if userOf("kyle-sub") != kyleID {
		t.Fatal("not moved")
	}
	f.call(t, "GET", "/api/me", nil, auto, 401)
	var status string
	_ = f.m.DB.QueryRow(ctx, `SELECT status FROM users WHERE id::text=$1`, autoID).Scan(&status)
	if status != "disabled" || countRows(ctx, f.m.DB, `SELECT count(*) FROM audit WHERE action='auth.identity.move' AND resource=$1`, kyleID) != 1 {
		t.Fatalf("retire %s", status)
	}
	f.call(t, "GET", "/api/me/identities/conflict", nil, kyle, 404)
	// SSO now signs in to Kyle's own account.
	if _, again := idp.signIn(t, p.ID, map[string]any{"sub": "kyle-sub"}); again == nil || f.me(t, again)["id"] != kyleID {
		t.Fatal("SSO does not sign in to the account it moved to")
	}

	// Already linked; a different sign-in at the same provider; a session
	// that ended while the person was at the provider.
	_, kyle = f.addUserSession(t, "kyle")
	if to := link(kyle, map[string]any{"sub": "kyle-sub"}); to != where("link-same") {
		t.Fatalf("already linked: %s", to)
	}
	if to := link(kyle, map[string]any{"sub": "someone-else"}); to != where("link-replace") || userOf("someone-else") != "" {
		t.Fatalf("second sign-in at the provider: %s", to)
	}
	_, dan := f.addUser(t, "dan", "viewer")
	start := f.call(t, "POST", "/api/me/identities/"+p.ID+"/link", nil, dan, 200)
	f.m.DB.Exec(ctx, `DELETE FROM sessions WHERE user_id=(SELECT id FROM users WHERE username='dan')`)
	if to := idp.follow(t, p.ID, start, map[string]any{"sub": "dan-sub"}).Header().Get("Location"); to != where("link-expired") || userOf("dan-sub") != "" {
		t.Fatalf("expired session: %s", to)
	}
	// Linking a new sign-in works and says so.
	_, dan = f.addUserSession(t, "dan")
	if to := link(dan, map[string]any{"sub": "dan-sub"}); to != where("linked") || userOf("dan-sub") == "" {
		t.Fatalf("link: %s", to)
	}

	// Administrators can move a sign-in out of an empty automatic account,
	// and never out of one with its own data.
	_, eve := idp.signIn(t, p.ID, map[string]any{"sub": "eve-sub"})
	eveAuto := f.me(t, eve)["id"]
	eveID, _ := f.addUser(t, "eve", "viewer")
	f.call(t, "POST", "/api/authentication/identities/move", AdminMoveInput{ProviderID: p.ID, FromUserID: kyleID, ToUserID: eveID}, f.admin, 409)
	if r := decode[MoveResult](t, f.call(t, "POST", "/api/authentication/identities/move", AdminMoveInput{ProviderID: p.ID, FromUserID: eveAuto, ToUserID: eveID}, f.admin, 200)); !r.Moved || r.Retired || userOf("eve-sub") != eveID {
		t.Fatalf("admin move %+v", r)
	}
	f.call(t, "POST", "/api/authentication/identities/move", AdminMoveInput{ProviderID: p.ID, FromUserID: eveAuto, ToUserID: eveID}, kyle, 403)

	// A new sign-in whose name and email match an existing account gets
	// its own account: nothing links by name or email.
	beaID, _ := f.addUser(t, "bea", "viewer")
	f.m.DB.Exec(ctx, `UPDATE users SET email='bea@example.org' WHERE id::text=$1`, beaID)
	_, bea := idp.signIn(t, p.ID, map[string]any{"sub": "bea-sub", "preferred_username": "bea", "email": "bea@example.org"})
	if me := f.me(t, bea); me["id"] == beaID || me["username"] != "bea-2" {
		t.Fatalf("linked by name or email: %v", me)
	}

	// Ordinary sign-in failures keep the sign-in page's outcome.
	w := f.call(t, "GET", "/auth/callback/"+p.ID+"?state=x&code=y", nil, nil, 303)
	if to := w.Header().Get("Location"); to != "/?auth=failed" {
		t.Fatalf("sign-in failure: %s", to)
	}
}

// addUserSession signs an existing local account in again.
func (f authFixture) addUserSession(t *testing.T, name string) (string, *http.Cookie) {
	t.Helper()
	c := findCookie(t, f.login(t, name, 200), "wmi_session")
	return f.me(t, c)["id"], c
}

func TestLinkRedirects(t *testing.T) {
	for _, c := range []struct{ outcome, want string }{
		{"linked", "/?auth=linked&provider=p1#Security"},
		{"link-other", "/?auth=link-other&provider=p1#Security"},
		{"failed", "/?auth=failed"},
		{"tenant", "/?auth=tenant"},
	} {
		if got := authRedirect(c.outcome, "p1"); got != c.want {
			t.Errorf("%s: %s", c.outcome, got)
		}
	}
	for in, want := range map[string]string{"": "link-failed", "failed": "link-failed", "tenant": "link-tenant", "no-access": "link-failed", "link-other": "link-other"} {
		if got := linkOutcome(in); got != want {
			t.Errorf("linkOutcome(%q) = %s, want %s", in, got, want)
		}
	}
}

// TestLinkFailurePaths covers the ways a link used to end silently: the
// provider still signed in as someone else, the session token rotating
// during the round trip, and the provider turned off or changed.
func TestLinkFailurePaths(t *testing.T) {
	f := fixture(t)
	ctx := context.Background()
	idp := newIdP(t, f)
	p := idp.provider(t, "WeHostIt", ProviderPolicy{Provisioning: "jit", TenantClaim: "tid", Tenants: []string{"ours"}}, "")
	where := func(code string) string { return "/?auth=" + code + "&provider=" + p.ID + "#Security" }
	start := func(c *http.Cookie) *httptest.ResponseRecorder {
		t.Helper()
		f.m.mu.Lock()
		f.m.attempts = nil
		f.m.mu.Unlock()
		return f.call(t, "POST", "/api/me/identities/"+p.ID+"/link", nil, c, 200)
	}
	health := func() string {
		var h string
		_ = f.m.DB.QueryRow(ctx, `SELECT COALESCE(health->>'lastError','') FROM auth_providers WHERE id::text=$1`, p.ID).Scan(&h)
		return h
	}
	_, ana := f.addUser(t, "ana", "viewer")

	// Linking always asks the provider to show its login, so a browser
	// still signed in as someone else cannot link their account; ordinary
	// sign-ins only offer an account choice.
	u, _ := url.Parse(decode[map[string]string](t, start(ana))["url"])
	if u.Query().Get("prompt") != "login" || u.Query().Get("max_age") != "0" {
		t.Fatalf("link URL %s", u)
	}
	plain, _ := url.Parse(decode[map[string]string](t, f.call(t, "POST", "/api/auth/providers/"+p.ID+"/start", nil, nil, 200))["url"])
	if plain.Query().Get("prompt") != "select_account" || plain.Query().Has("max_age") {
		t.Fatalf("sign-in URL %s", plain)
	}

	// The session token rotates (access changed) while the person is at
	// the provider: the link still completes.
	s := start(ana)
	if _, err := f.m.DB.Exec(ctx, `UPDATE sessions SET previous_hash=token_hash,token_hash='rotated-'||id::text,rotated_at=now() WHERE user_id=(SELECT id FROM users WHERE username='ana')`); err != nil {
		t.Fatal(err)
	}
	if to := idp.follow(t, p.ID, s, map[string]any{"sub": "ana-sub", "tid": "ours"}).Header().Get("Location"); to != where("linked") {
		t.Fatalf("rotated session: %s", to)
	}

	// A tenant the provider does not allow, a provider turned off and one
	// whose settings changed: each says so, in health and the audit log.
	_, bo := f.addUser(t, "bob", "viewer")
	if to := idp.follow(t, p.ID, start(bo), map[string]any{"sub": "bo-sub", "tid": "theirs"}).Header().Get("Location"); to != where("link-tenant") || !strings.Contains(health(), "Tenant") {
		t.Fatalf("tenant: %s (%s)", to, health())
	}
	s = start(bo)
	f.m.DB.Exec(ctx, `UPDATE auth_providers SET enabled=false WHERE id::text=$1`, p.ID)
	if to := idp.follow(t, p.ID, s, map[string]any{"sub": "bo-sub", "tid": "ours"}).Header().Get("Location"); to != where("link-disabled") || !strings.Contains(health(), "turned off") {
		t.Fatalf("disabled: %s (%s)", to, health())
	}
	f.m.DB.Exec(ctx, `UPDATE auth_providers SET enabled=true WHERE id::text=$1`, p.ID)
	s = start(bo)
	f.m.DB.Exec(ctx, `UPDATE auth_providers SET version=version+1 WHERE id::text=$1`, p.ID)
	if to := idp.follow(t, p.ID, s, map[string]any{"sub": "bo-sub", "tid": "ours"}).Header().Get("Location"); to != where("link-changed") || !strings.Contains(health(), "settings changed") {
		t.Fatalf("changed: %s (%s)", to, health())
	}
	for _, reason := range []string{"Tenant", "turned off", "settings changed"} {
		if countRows(ctx, f.m.DB, `SELECT count(*) FROM audit WHERE action='auth.sso' AND outcome LIKE '%'||$1||'%'`, reason) == 0 {
			t.Errorf("%s not audited", reason)
		}
	}
}
