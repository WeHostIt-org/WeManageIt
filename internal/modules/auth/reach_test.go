package auth

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"wemanageit/internal/platform"
)

// reachAs is the Reach of a request by userID with role, optionally raised.
func (p permFixture) reachAs(userID, role, level string, d *platform.Delegation) platform.Reach {
	r := httptest.NewRequest("GET", "/api/environments", nil)
	ctx := platform.WithUser(r.Context(), platform.User{ID: userID, Role: role})
	if d != nil {
		ctx = platform.WithDelegation(ctx, *d)
	}
	return p.m.Reach(r.WithContext(ctx), level)
}

func TestReachFiltersAggregatesInResourceMode(t *testing.T) {
	p := newPermFixture(t)
	id, _ := p.addUser(t, "rhea", "operator")
	prod, dev := p.servers["prod-1"], p.servers["dev-1"]
	p.grant(t, "user:"+id, "server", prod, "read")
	// Roles mode: the role reaches everything, as before.
	if !platform.Everything(p.reachAs(id, "operator", "read", nil)) {
		t.Fatal("roles mode narrowed")
	}
	p.settings(t, func(s *AccessSettings) { s.Mode = "resources" })
	reach := p.reachAs(id, "operator", "read", nil)
	if platform.Everything(reach) || !reach("server", prod) || reach("server", dev) {
		t.Fatal("resource mode did not narrow to the permission")
	}
	// Read is not execute, and a specific permission must be held.
	if p.reachAs(id, "operator", "execute", nil)("server", prod) || p.reachAs(id, "operator", "read:logs", nil)("server", prod) {
		t.Fatal("level or specific ignored")
	}
	// A request raised by a list permission is still narrowed to the
	// person's own; one a right allowed is not; administrators see all.
	if p.reachAs(id, "admin", "read", &platform.Delegation{Grant: "list:server", Role: "operator"})("server", dev) {
		t.Fatal("raised list reached everything")
	}
	if !platform.Everything(p.reachAs(id, "admin", "read", &platform.Delegation{Grant: "right:monitoring", Role: "operator"})) {
		t.Fatal("right narrowed")
	}
	if !platform.Everything(p.reachAs(p.id, "admin", "read", nil)) {
		t.Fatal("administrator narrowed")
	}
	// Handlers behind Protect get the Reach on their request.
	var got bool
	h := p.m.Authorized(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = platform.Reaching(r, "read")("server", prod) && !platform.Reaching(r, "read")("server", dev)
	}))
	r := httptest.NewRequest("GET", "/api/environments", nil)
	h.ServeHTTP(httptest.NewRecorder(), r.WithContext(platform.WithUser(r.Context(), platform.User{ID: id, Role: "operator"})))
	if !got {
		t.Fatal("handler did not get the person's Reach")
	}
}

func TestLiveSocketsCloseWhenAccessGoes(t *testing.T) {
	p := newPermFixture(t)
	ctx := context.Background()
	id, _ := p.addUser(t, "tess", "viewer")
	opID, _ := p.addUser(t, "olly", "admin")
	prod := p.servers["prod-1"]
	perm := p.grant(t, "user:"+id, "server", prod, "execute", "terminal")
	live := platform.NewRegistry()
	live.Permits = p.m.LivePermits
	closed := map[string]bool{}
	live.Add(platform.LiveSocket{UserID: id, Grant: "server:" + prod + ":execute:terminal", Close: func(string) { closed["terminal"] = true }})
	live.Add(platform.LiveSocket{UserID: opID, Grant: "role:admin", Close: func(string) { closed["admin"] = true }})
	live.Revalidate(ctx)
	if len(closed) != 0 {
		t.Fatal(closed)
	}
	// Revoking the permission closes the terminal at the next check.
	p.call(t, "DELETE", "/api/iam/permissions/"+perm.ID, nil, p.admin, 200)
	live.Revalidate(ctx)
	if !closed["terminal"] || closed["admin"] {
		t.Fatal(closed)
	}
	// Demotion closes what the administrator role opened; an active
	// elevation keeps it open.
	if _, err := p.m.DB.Exec(ctx, `UPDATE users SET role='operator' WHERE id::text=$1`, opID); err != nil {
		t.Fatal(err)
	}
	if _, err := p.m.DB.Exec(ctx, `INSERT INTO auth_elevations(id,user_id,role,justification,minutes,required_approvals,state,activated_at,expires_at)
 VALUES($1,$2,'admin','test',30,1,'active',now(),now()+interval '30 minutes')`, platform.ID(), opID); err != nil {
		t.Fatal(err)
	}
	live.Revalidate(ctx)
	if closed["admin"] {
		t.Fatal("elevated administrator's socket closed")
	}
	if _, err := p.m.DB.Exec(ctx, `UPDATE auth_elevations SET state='expired' WHERE user_id::text=$1`, opID); err != nil {
		t.Fatal(err)
	}
	live.Revalidate(ctx)
	if !closed["admin"] {
		t.Fatal("demoted administrator's socket stayed open")
	}
	// Suspended people hold nothing.
	if p.m.LivePermits(ctx, id, "role:viewer") != true {
		t.Fatal("active viewer lost their role")
	}
	if _, err := p.m.DB.Exec(ctx, `UPDATE users SET status='suspended' WHERE id::text=$1`, id); err != nil {
		t.Fatal(err)
	}
	if p.m.LivePermits(ctx, id, "role:viewer") {
		t.Fatal("suspended person still permitted")
	}
}
