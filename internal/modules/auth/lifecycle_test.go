package auth

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// apiKey creates an API key for a signed-in session.
func (f authFixture) apiKey(t *testing.T, c *http.Cookie, role string) string {
	t.Helper()
	return decode[map[string]string](t, f.call(t, "POST", "/api/me/api-keys", map[string]any{"name": "k-" + role, "days": 1, "role": role}, c, 201))["key"]
}

func (f authFixture) withKey(t *testing.T, key string, status int) {
	t.Helper()
	r := httptest.NewRequest("GET", "/api/probe", nil)
	r.Header.Set("Authorization", "Bearer "+key)
	r.RemoteAddr = "127.0.0.1:50000"
	w := httptest.NewRecorder()
	f.handler.ServeHTTP(w, r)
	if w.Code != status {
		t.Fatalf("API key: got %d want %d: %s", w.Code, status, w.Body.String())
	}
}

func (f authFixture) status(t *testing.T, id string) (status, reason string) {
	t.Helper()
	f.m.DB.QueryRow(context.Background(), `SELECT status,status_reason FROM users WHERE id=$1`, id).Scan(&status, &reason)
	return
}

func TestAccountStatesOwnersAndReports(t *testing.T) {
	f := fixture(t)
	ownerID, owner := f.addUser(t, "olivia", "operator")
	viewerID, viewer := f.addUser(t, "victor", "viewer")
	otherID, _ := f.addUser(t, "wanda", "viewer")
	key := f.apiKey(t, viewer, "viewer")
	f.withKey(t, key, 200)

	// Suspension holds the account: no sign-in, no API, but keys survive.
	f.call(t, "PUT", "/api/authentication/users/"+viewerID, map[string]string{"status": "suspended", "reason": "Leave of absence"}, f.admin, 200)
	f.call(t, "GET", "/api/me", nil, viewer, 401)
	f.login(t, "victor", 401)
	f.withKey(t, key, 401)
	if s, reason := f.status(t, viewerID); s != "suspended" || reason != "Leave of absence" {
		t.Fatalf("status %s %s", s, reason)
	}
	f.call(t, "PUT", "/api/authentication/users/"+viewerID, map[string]string{"status": "active"}, f.admin, 200)
	f.withKey(t, key, 200)
	viewer = findCookie(t, f.login(t, "victor", 200), "wmi_session")

	// Owners see the accounts they are accountable for, and nothing else.
	f.call(t, "PUT", "/api/authentication/users/"+viewerID+"/owner", map[string]string{"ownerId": ownerID}, f.admin, 200)
	f.call(t, "PUT", "/api/authentication/users/"+viewerID+"/owner", map[string]string{"ownerId": viewerID}, f.admin, 400)
	a := decode[Access](t, f.call(t, "GET", "/api/authentication/users/"+viewerID+"/access", nil, owner, 200))
	if a.Scope != "owner" || a.Owner != "olivia" || len(a.History) == 0 || a.LastSeen == nil {
		t.Fatalf("owner view %+v", a)
	}
	f.call(t, "GET", "/api/authentication/users/"+otherID+"/access", nil, owner, 403)
	f.call(t, "GET", "/api/authentication/users/"+viewerID+"/access", nil, viewer, 403)
	f.call(t, "PUT", "/api/authentication/users/"+viewerID+"/role", map[string]string{"role": "operator"}, owner, 403)
	if a = decode[Access](t, f.call(t, "GET", "/api/authentication/users/"+viewerID+"/access", nil, f.admin, 200)); a.Scope != "admin" {
		t.Fatal("admin scope")
	}

	// Reports: dormant, ownerless and soon-expiring accounts.
	f.m.DB.Exec(context.Background(), `UPDATE users SET last_seen_at=now()-interval '200 days',created_at=now()-interval '300 days' WHERE id=$1`, otherID)
	f.m.DB.Exec(context.Background(), `UPDATE users SET expires_at=now()+interval '3 days' WHERE id=$1`, ownerID)
	report := decode[Lifecycle](t, f.call(t, "GET", "/api/authentication/lifecycle?dormantDays=90", nil, f.admin, 200))
	names := func(list []AccountLine) string {
		out := []string{}
		for _, a := range list {
			out = append(out, a.Username)
		}
		return strings.Join(out, ",")
	}
	if names(report.Dormant) != "wanda" || names(report.Expiring) != "olivia" || names(report.Unowned) != "olivia,wanda" {
		t.Fatalf("report dormant=%s expiring=%s unowned=%s", names(report.Dormant), names(report.Expiring), names(report.Unowned))
	}
	f.call(t, "GET", "/api/authentication/lifecycle", nil, owner, 403)
}

func TestAccessReviews(t *testing.T) {
	f := fixture(t)
	ownerID, owner := f.addUser(t, "olivia", "operator")
	viewerID, viewer := f.addUser(t, "victor", "viewer")
	otherID, _ := f.addUser(t, "wanda", "viewer")
	f.call(t, "PUT", "/api/authentication/users/"+viewerID+"/owner", map[string]string{"ownerId": ownerID}, f.admin, 200)
	f.call(t, "POST", "/api/authentication/reviews", ReviewInput{Name: "Nobody", Role: "admin", ProviderID: "00000000-0000-4000-8000-000000000000", DueDays: 7}, f.admin, 400)
	created := decode[map[string]any](t, f.call(t, "POST", "/api/authentication/reviews", ReviewInput{Name: "Q4 viewers", Role: "viewer", DueDays: 14, RepeatDays: 90}, f.admin, 201))
	id := created["id"].(string)
	if created["accounts"].(float64) != 2 {
		t.Fatalf("review %v", created)
	}
	// Victor's owner reviews Victor; Wanda, without an owner, goes to the administrator.
	mine := decode[map[string][]ReviewItem](t, f.call(t, "GET", "/api/me/reviews", nil, owner, 200))
	if len(mine["items"]) != 1 || mine["items"][0].UserID != viewerID {
		t.Fatalf("owner items %+v", mine)
	}
	f.call(t, "PUT", "/api/authentication/reviews/"+id+"/items/"+otherID, map[string]string{"decision": "retain"}, owner, 404)
	f.call(t, "PUT", "/api/authentication/reviews/"+id+"/items/"+viewerID, map[string]string{"decision": "revoke"}, viewer, 403)
	f.call(t, "PUT", "/api/authentication/reviews/"+id+"/items/"+viewerID, map[string]string{"decision": "maybe"}, owner, 400)
	f.call(t, "PUT", "/api/authentication/reviews/"+id+"/items/"+viewerID, map[string]string{"decision": "revoke", "note": "Left the team"}, owner, 200)
	f.call(t, "PUT", "/api/authentication/reviews/"+id+"/items/"+otherID, map[string]string{"decision": "retain"}, f.admin, 200)
	review := decode[Review](t, f.call(t, "GET", "/api/authentication/reviews/"+id, nil, f.admin, 200))
	if review.Decided != 2 || review.Revoked != 1 {
		t.Fatalf("progress %+v", review)
	}
	// Decisions take effect only when the review closes.
	f.call(t, "GET", "/api/me", nil, viewer, 200)
	closed := decode[map[string]any](t, f.call(t, "POST", "/api/authentication/reviews/"+id+"/close", nil, f.admin, 200))
	if closed["next"] == "" || !strings.Contains(strings.Join(toStrings(closed["suspended"]), ","), "victor") {
		t.Fatalf("close %v", closed)
	}
	f.call(t, "GET", "/api/me", nil, viewer, 401)
	if s, reason := f.status(t, viewerID); s != "suspended" || !strings.Contains(reason, "Q4 viewers") {
		t.Fatalf("revoked %s %s", s, reason)
	}
	f.call(t, "POST", "/api/authentication/reviews/"+id+"/close", nil, f.admin, 409)
	f.call(t, "PUT", "/api/authentication/reviews/"+id+"/items/"+otherID, map[string]string{"decision": "revoke"}, f.admin, 404)
	list := decode[[]Review](t, f.call(t, "GET", "/api/authentication/reviews", nil, f.admin, 200))
	if len(list) != 2 || list[0].ClosedAt != nil || list[0].Total != 2 {
		t.Fatalf("recurring %+v", list)
	}
}

func toStrings(v any) []string {
	out := []string{}
	for _, x := range v.([]any) {
		out = append(out, x.(string))
	}
	return out
}

func TestBulkOffboarding(t *testing.T) {
	f := fixture(t)
	ctx := context.Background()
	ws := f.workspace(t, "Ops")
	f.m.DB.Exec(ctx, `CREATE TABLE schedules(id uuid PRIMARY KEY,owner_id uuid NOT NULL REFERENCES users(id));
CREATE TABLE jobs(id uuid PRIMARY KEY,actor_id uuid NOT NULL,state text NOT NULL,cancel_requested boolean NOT NULL DEFAULT false,finished_at timestamptz)`)
	closed := map[string]bool{}
	f.m.Terminals = func(name string, close bool) int {
		if close {
			closed[name] = true
		}
		return 1
	}
	annaID, anna := f.addUser(t, "anna", "operator")
	bobID, _ := f.addUser(t, "bob", "viewer")
	heirID, _ := f.addUser(t, "heir", "operator")
	f.apiKey(t, anna, "viewer")
	f.m.DB.Exec(ctx, `INSERT INTO schedules VALUES(gen_random_uuid(),$1),(gen_random_uuid(),$1)`, annaID)
	f.m.DB.Exec(ctx, `INSERT INTO jobs VALUES(gen_random_uuid(),$1,'pending'),(gen_random_uuid(),$1,'running')`, annaID)
	f.m.DB.Exec(ctx, `INSERT INTO workspace_members VALUES($1,$2,'admin','administrator')`, ws, annaID)
	f.call(t, "POST", "/api/authentication/invitations", InvitationInput{Role: "viewer", Days: 3}, anna, 403)

	in := OffboardInput{UserIDs: []string{annaID, bobID}, Jobs: "cancel"}
	preview := decode[[]Impact](t, f.call(t, "POST", "/api/authentication/offboarding/preview", in, f.admin, 200))
	if preview[0].Username != "anna" || preview[0].Sessions != 1 || preview[0].APIKeys != 1 || preview[0].Jobs != 2 || preview[0].Workspaces != 1 || preview[0].Terminals != 1 ||
		len(preview[0].Owned) != 1 || preview[0].Owned[0].Count != 2 || !strings.Contains(preview[0].Blocked, "takes it over") {
		t.Fatalf("preview %+v", preview[0])
	}
	// All or nothing: one blocked account stops the whole batch.
	in.Reason = "Contract ended"
	f.call(t, "POST", "/api/authentication/offboarding", in, f.admin, 409)
	if s, _ := f.status(t, bobID); s != "active" {
		t.Fatal("partial offboarding")
	}
	f.call(t, "POST", "/api/authentication/offboarding", OffboardInput{UserIDs: []string{f.id}, Reason: "x"}, f.admin, 409)
	in.TransferTo = heirID
	res := decode[map[string]any](t, f.call(t, "POST", "/api/authentication/offboarding", in, f.admin, 200))
	if res["id"] == "" {
		t.Fatal(res)
	}
	f.call(t, "GET", "/api/me", nil, anna, 401)
	var owned, cancelled, members int
	f.m.DB.QueryRow(ctx, `SELECT count(*) FROM schedules WHERE owner_id=$1`, heirID).Scan(&owned)
	f.m.DB.QueryRow(ctx, `SELECT count(*) FROM jobs WHERE cancel_requested`).Scan(&cancelled)
	f.m.DB.QueryRow(ctx, `SELECT count(*) FROM workspace_members WHERE user_id=$1`, annaID).Scan(&members)
	if owned != 2 || cancelled != 2 || members != 0 || !closed["anna"] || !closed["bob"] {
		t.Fatalf("offboarded: owned %d cancelled %d members %d closed %v", owned, cancelled, members, closed)
	}
	if s, reason := f.status(t, annaID); s != "disabled" || reason != "Contract ended" {
		t.Fatalf("status %s %s", s, reason)
	}
	// Reactivation is deliberate.
	f.call(t, "PUT", "/api/authentication/users/"+annaID, map[string]string{"status": "active"}, f.admin, 409)
	f.call(t, "PUT", "/api/authentication/users/"+annaID, map[string]any{"status": "active", "reactivate": true}, f.admin, 200)
	f.login(t, "anna", 200)
}

// Offboarding one linked sign-in, and deleting an account, never let the
// provider bring the access back.
func TestIdentityOffboardingAndTombstones(t *testing.T) {
	f := fixture(t)
	idp := newIdP(t, f)
	p := idp.provider(t, "Corp", ProviderPolicy{Provisioning: "jit"}, "groups")
	f.call(t, "POST", "/api/authentication/mappings", MappingInput{ProviderID: p.ID, Group: "ops", Role: "operator"}, f.admin, 200)
	_, ana := idp.signIn(t, p.ID, map[string]any{"sub": "ana", "groups": []any{"ops"}})
	anaID := f.me(t, ana)["id"]
	f.m.DB.Exec(context.Background(), `UPDATE users SET password_hash='$2a$12$9klj1r1hQnKPXGLRUBQNweJZnIwwlc6fJSJKGiGlGEPmqlhbwfVj2' WHERE id=$1`, anaID)
	f.call(t, "POST", "/api/authentication/offboarding", OffboardInput{UserIDs: []string{anaID}, ProviderID: p.ID, Reason: "Moved to the new tenant"}, f.admin, 200)
	f.call(t, "GET", "/api/me", nil, ana, 401)
	var role, status string
	f.m.DB.QueryRow(context.Background(), `SELECT role,status FROM users WHERE id=$1`, anaID).Scan(&role, &status)
	if role != "viewer" || status != "active" {
		t.Fatalf("identity offboarding %s %s", role, status)
	}
	// Signing in again creates a fresh, separate account: the old one is not revived through the provider.
	_, again := idp.signIn(t, p.ID, map[string]any{"sub": "ana", "groups": []any{"ops"}})
	if f.me(t, again)["id"] == anaID {
		t.Fatal("identity re-linked silently")
	}
	newID := f.me(t, again)["id"]
	f.call(t, "DELETE", "/api/authentication/users/"+newID, nil, f.admin, 200)
	if to, c := idp.signIn(t, p.ID, map[string]any{"sub": "ana", "groups": []any{"ops"}}); c != nil || to != "/?auth=pending" {
		t.Fatalf("tombstone sign-in %s", to)
	}
	a := decode[Access](t, f.call(t, "GET", "/api/authentication/users/"+newID+"/access", nil, f.admin, 200))
	if a.Status != "deleted" || len(a.Identities) != 1 || !strings.Contains(strings.Join(a.Explanation, " "), "deleted") {
		t.Fatalf("tombstone %+v", a)
	}
	f.call(t, "PUT", "/api/authentication/users/"+newID, map[string]string{"status": "active"}, f.admin, 409)
	f.call(t, "DELETE", "/api/authentication/users/"+f.id, nil, f.admin, 409)
}
