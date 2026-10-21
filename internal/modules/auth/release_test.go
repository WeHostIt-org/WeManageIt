package auth

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"
)

// TestReleaseDeletedIdentity is the dead end it fixes: a first SSO sign-in
// created a duplicate account, an administrator deleted it, and its
// tombstone kept the sign-in, so it could never be linked to the person's
// real account. An administrator releases it; the person then links it.
func TestReleaseDeletedIdentity(t *testing.T) {
	f := fixture(t)
	ctx := context.Background()
	seen := &alertsSeen{}
	f.m.Notify = seen.record
	idp := newIdP(t, f)
	p := idp.provider(t, "WeHostIt", ProviderPolicy{Provisioning: "jit"}, "")
	where := func(code string) string { return "/?auth=" + code + "&provider=" + p.ID + "#Security" }
	stale := func(sub string) map[string]any {
		return map[string]any{"sub": sub, "auth_time": float64(time.Now().Add(-time.Hour).Unix())}
	}
	link := func(c *http.Cookie, claims map[string]any) string {
		t.Helper()
		f.m.mu.Lock()
		f.m.attempts = nil
		f.m.mu.Unlock()
		return idp.follow(t, p.ID, f.call(t, "POST", "/api/me/identities/"+p.ID+"/link", nil, c, 200), claims).Header().Get("Location")
	}
	userOf := func(subject string) (id string) {
		_ = f.m.DB.QueryRow(ctx, `SELECT user_id::text FROM auth_identities WHERE provider_id::text=$1 AND subject=$2`, p.ID, subject).Scan(&id)
		return
	}
	release := func(user string, in ReleaseInput, c *http.Cookie, status int) string {
		t.Helper()
		return f.call(t, "POST", "/api/authentication/users/"+user+"/identities/"+p.ID+"/release", in, c, status).Body.String()
	}
	confirmed := ReleaseInput{Reason: "Duplicate created at first sign-in", ConfirmProvider: "wehostit", ConfirmSubject: "kyle-sub"}

	// The first sign-in created oidc-…; Kyle uses a local account.
	_, auto := idp.signIn(t, p.ID, map[string]any{"sub": "kyle-sub"})
	autoID := f.me(t, auto)["id"]
	kyleID, kyle := f.addUser(t, "kyle", "operator")

	// While the duplicate is active, nothing releases its sign-in this way
	// (offboarding that one sign-in covers active accounts).
	if !strings.Contains(release(autoID, confirmed, f.admin, 409), "offboard that sign-in") {
		t.Fatal("released from an active account")
	}
	// Suspended is a temporary hold, not an offboarding.
	f.m.DB.Exec(ctx, `UPDATE users SET status='suspended' WHERE id::text=$1`, autoID)
	release(autoID, confirmed, f.admin, 409)
	f.m.DB.Exec(ctx, `UPDATE users SET status='active' WHERE id::text=$1`, autoID)

	// The administrator deletes the duplicate; its tombstone keeps the
	// sign-in, so linking it says who holds it and that it can be released.
	f.call(t, "DELETE", "/api/authentication/users/"+autoID, nil, f.admin, 200)
	if to := link(kyle, stale("kyle-sub")); to != where("link-held") {
		t.Fatalf("held link: %s", to)
	}
	c := decode[LinkConflict](t, f.call(t, "GET", "/api/me/identities/conflict", nil, kyle, 200))
	if c.State != "deleted" || !c.Releasable || !c.AutoCreated || c.Movable || c.OwnerID != "" {
		t.Fatalf("conflict %+v", c)
	}
	if countRows(ctx, f.m.DB, `SELECT count(*) FROM audit WHERE action='auth.sso' AND outcome LIKE '%held by a deleted%'`) == 0 {
		t.Fatal("held link not audited")
	}

	// Only an administrator, after a recent sign-in, with a reason and the
	// provider and subject typed exactly.
	release(autoID, confirmed, kyle, 403)
	f.stale(t, f.admin)
	if !strings.Contains(release(autoID, confirmed, f.admin, 403), `"stepUp":true`) {
		t.Fatal("released without a recent sign-in")
	}
	f.m.DB.Exec(ctx, `UPDATE sessions SET authenticated_at=now() WHERE token_hash=$1`, digest(f.admin.Value))
	release(autoID, ReleaseInput{ConfirmProvider: "WeHostIt", ConfirmSubject: "kyle-sub"}, f.admin, 400)
	release(autoID, ReleaseInput{Reason: "x", ConfirmProvider: "WeHostIt", ConfirmSubject: "kyle"}, f.admin, 409)
	release(autoID, ReleaseInput{Reason: "x", ConfirmProvider: "Other", ConfirmSubject: "kyle-sub"}, f.admin, 409)
	if userOf("kyle-sub") != autoID {
		t.Fatal("released without confirmation")
	}

	// The release: audited, alerted, and the sign-in is free.
	if r := decode[ReleaseResult](t, f.call(t, "POST", "/api/authentication/users/"+autoID+"/identities/"+p.ID+"/release", confirmed, f.admin, 200)); !r.Released || r.Provider != "WeHostIt" {
		t.Fatalf("release %+v", r)
	}
	if userOf("kyle-sub") != "" {
		t.Fatal("still linked")
	}
	if countRows(ctx, f.m.DB, `SELECT count(*) FROM audit WHERE action='auth.identity.release' AND resource=$1 AND outcome LIKE '%Duplicate created%'`, autoID) != 1 {
		t.Fatal("release not audited")
	}
	if !seen.has("Sign-in released from") {
		t.Fatalf("release not alerted: %v", seen.list)
	}
	release(autoID, confirmed, f.admin, 404)

	// A released sign-in never creates an account by itself, even with
	// sign-up open: it is linked only where someone chooses.
	users := countRows(ctx, f.m.DB, `SELECT count(*) FROM users`)
	if to, s := idp.signIn(t, p.ID, map[string]any{"sub": "kyle-sub"}); s != nil || to != "/?auth=released" {
		t.Fatalf("released sign-in: %s", to)
	}
	if countRows(ctx, f.m.DB, `SELECT count(*) FROM users`) != users {
		t.Fatal("a released sign-in created an account")
	}

	// Kyle links it now; the release is spent and SSO signs in to Kyle.
	if to := link(kyle, stale("kyle-sub")); to != where("linked") || userOf("kyle-sub") != kyleID {
		t.Fatalf("link after release: %s", to)
	}
	if countRows(ctx, f.m.DB, `SELECT count(*) FROM auth_released_identities`) != 0 {
		t.Fatal("release kept after linking")
	}
	if _, s := idp.signIn(t, p.ID, map[string]any{"sub": "kyle-sub"}); s == nil || f.me(t, s)["id"] != kyleID {
		t.Fatal("SSO does not sign in to the account it was linked to")
	}

	// Administrators see the subject, and which sign-ins they can release.
	a := decode[Access](t, f.call(t, "GET", "/api/authentication/users/"+kyleID+"/access", nil, f.admin, 200))
	if len(a.Identities) != 1 || a.Identities[0].Subject != "kyle-sub" || a.Identities[0].Releasable {
		t.Fatalf("access %+v", a.Identities)
	}
}

// TestMoveFromDeletedAccount moves a sign-in out of a deleted account in
// one step, only when a sign-in created that account and the person just
// proved the sign-in again.
func TestMoveFromDeletedAccount(t *testing.T) {
	f := fixture(t)
	ctx := context.Background()
	idp := newIdP(t, f)
	p := idp.provider(t, "WeHostIt", ProviderPolicy{Provisioning: "jit"}, "")
	where := func(code string) string { return "/?auth=" + code + "&provider=" + p.ID + "#Security" }
	link := func(c *http.Cookie, sub string, fresh bool) string {
		t.Helper()
		f.m.mu.Lock()
		f.m.attempts = nil
		f.m.mu.Unlock()
		at := time.Now()
		if !fresh {
			at = at.Add(-time.Hour)
		}
		return idp.follow(t, p.ID, f.call(t, "POST", "/api/me/identities/"+p.ID+"/link", nil, c, 200), map[string]any{"sub": sub, "auth_time": float64(at.Unix())}).Header().Get("Location")
	}
	userOf := func(subject string) (id string) {
		_ = f.m.DB.QueryRow(ctx, `SELECT user_id::text FROM auth_identities WHERE provider_id::text=$1 AND subject=$2`, p.ID, subject).Scan(&id)
		return
	}

	_, auto := idp.signIn(t, p.ID, map[string]any{"sub": "ana-sub"})
	autoID := f.me(t, auto)["id"]
	anaID, ana := f.addUser(t, "ana", "viewer")
	f.call(t, "DELETE", "/api/authentication/users/"+autoID, nil, f.admin, 200)

	// A browser still signed in to the provider is not proof.
	if to := link(ana, "ana-sub", false); to != where("link-held") {
		t.Fatalf("held link: %s", to)
	}
	if c := decode[LinkConflict](t, f.call(t, "GET", "/api/me/identities/conflict", nil, ana, 200)); c.Movable || !c.Releasable {
		t.Fatalf("stale conflict %+v", c)
	}
	f.call(t, "POST", "/api/me/identities/conflict/move", MoveInput{}, ana, 409)

	// A fresh login: the move is offered, needs a recent sign-in, and moves.
	if to := link(ana, "ana-sub", true); to != where("link-held") {
		t.Fatalf("held link: %s", to)
	}
	if c := decode[LinkConflict](t, f.call(t, "GET", "/api/me/identities/conflict", nil, ana, 200)); !c.Movable || c.State != "deleted" {
		t.Fatalf("conflict %+v", c)
	}
	f.stale(t, ana)
	f.call(t, "POST", "/api/me/identities/conflict/move", MoveInput{Retire: true}, ana, 403)
	f.m.DB.Exec(ctx, `UPDATE sessions SET authenticated_at=now() WHERE user_id::text=$1`, anaID)
	res := decode[MoveResult](t, f.call(t, "POST", "/api/me/identities/conflict/move", MoveInput{Retire: true}, ana, 200))
	if !res.Moved || res.Retired || userOf("ana-sub") != anaID {
		t.Fatalf("move %+v", res)
	}
	var status string
	_ = f.m.DB.QueryRow(ctx, `SELECT status FROM users WHERE id::text=$1`, autoID).Scan(&status)
	if status != "deleted" || countRows(ctx, f.m.DB, `SELECT count(*) FROM audit WHERE action='auth.identity.move' AND resource=$1 AND details->>'fromStatus'='deleted'`, anaID) != 1 {
		t.Fatalf("deleted account %s, or move not audited", status)
	}

	// A deleted account a sign-in did not create (it had its own password)
	// is never emptied this way: an administrator releases it instead.
	bobID, bob := f.addUser(t, "bob", "viewer")
	if to := link(bob, "bob-sub", true); to != where("linked") {
		t.Fatalf("link: %s", to)
	}
	f.call(t, "DELETE", "/api/authentication/users/"+bobID, nil, f.admin, 200)
	_, bob2 := f.addUser(t, "bob2", "viewer")
	if to := link(bob2, "bob-sub", true); to != where("link-held") {
		t.Fatalf("held link: %s", to)
	}
	if c := decode[LinkConflict](t, f.call(t, "GET", "/api/me/identities/conflict", nil, bob2, 200)); c.Movable || c.AutoCreated || !strings.Contains(c.Reason, "not created at a sign-in") {
		t.Fatalf("conflict %+v", c)
	}
	f.call(t, "POST", "/api/me/identities/conflict/move", MoveInput{}, bob2, 409)
	if userOf("bob-sub") != bobID {
		t.Fatal("moved out of an account a sign-in did not create")
	}
}
