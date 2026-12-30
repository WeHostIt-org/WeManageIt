package server

import (
	"fmt"
	"net/http"
	"strings"
	"testing"

	"wemanageit/internal/platform"
)

// tenantSupport is the part of TestTenancyOpenModules for a tenant's own
// view of support access: neither its other members nor another tenant's
// managers can read, approve or end a visit.
func (f tenancyFixture) tenantSupport(cover func(...string), clean func(string, string, []byte), bravoID int64, ann, otto, vera, ben *http.Client) {
	t := f.t
	cover("GET /api/tenant/support", "POST /api/tenant/support/{id}/approve", "POST /api/tenant/support/{id}/end")
	var grant struct{ ID string }
	f.decode(f.expect(f.admin, "POST", fmt.Sprintf("/api/tenants/%d/support", bravoID), map[string]any{"reason": "bravo-secret ticket", "minutes": 15}, nil, 201, ""), &grant)
	body := f.expect(ann, "GET", "/api/tenant/support", nil, nil, 200, "")
	clean("ann", "GET /api/tenant/support", body)
	if strings.TrimSpace(string(body)) != "[]" {
		t.Fatalf("alpha lists support access %s", body)
	}
	for _, c := range []*http.Client{otto, vera} {
		f.expect(c, "GET", "/api/tenant/support", nil, nil, 403, "")
		f.expect(c, "POST", "/api/tenant/support/"+grant.ID+"/end", nil, nil, 403, "")
	}
	for _, a := range []string{"approve", "end"} {
		f.expect(ann, "POST", "/api/tenant/support/"+grant.ID+"/"+a, nil, nil, 404, "Support access not found")
		f.expect(ann, "POST", "/api/tenant/support/"+platform.ID()+"/"+a, nil, nil, 404, "Support access not found")
	}
	if got := f.expect(ben, "GET", "/api/tenant/support", nil, nil, 200, ""); !strings.Contains(string(got), grant.ID) {
		t.Fatalf("bravo does not see its visit: %s", got)
	}
	f.expect(ben, "POST", "/api/tenant/support/"+grant.ID+"/end", nil, nil, 200, "")
}

// TestTenantPolicyRules covers the rules a tenant adds to the platform's:
// a longer password, a shorter API key lifetime and support access that
// waits for its approval.
func TestTenantPolicyRules(t *testing.T) {
	f := tenancyFixture{newInfraFixture(t, "tenantpolicy", nil)}
	db := f.app.Auth.DB
	var settings struct{ Version int }
	f.decode(f.expect(f.admin, "GET", "/api/tenancy/settings", nil, nil, 200, ""), &settings)
	f.expect(f.admin, "PUT", "/api/tenancy/settings", map[string]any{"enabled": true, "version": settings.Version}, nil, 200, "")
	alpha := f.createTenant("alpha")
	f.accept(alpha.Invitation.Token, "ann")
	ann := f.login("ann", "", 200)
	// A tenant with no server yet reads no logs and no metrics, without an
	// error.
	f.expect(ann, "GET", "/api/tenant/logs", nil, nil, 200, "")
	f.expect(ann, "GET", "/api/tenant/metrics?query=up", nil, nil, 200, "")
	f.accept(f.invite(ann, "operator"), "otto")
	otto := f.login("otto", "", 200)
	var pw = "another-correct-password"

	// API keys: no longer than the rule, and an older one stops at once.
	var key struct{ Key string }
	f.decode(f.expect(otto, "POST", "/api/me/api-keys", map[string]any{"name": "old", "role": "viewer", "days": 300}, nil, 201, ""), &key)
	if _, err := db.Exec(f.ctx, `UPDATE auth_api_keys SET created_at=now()-interval '40 days'`); err != nil {
		t.Fatal(err)
	}
	bearer := map[string]string{"Authorization": "Bearer " + key.Key}
	f.expect(anonymous(), "GET", "/api/tenant", nil, bearer, 200, "")
	for _, bad := range []map[string]any{{"keyDays": 366}, {"passwordMin": 11}, {"passwordMin": 65}} {
		bad["version"] = 0
		f.expect(ann, "PUT", "/api/tenant/policy", bad, nil, 400, "")
	}
	f.expect(ann, "PUT", "/api/tenant/policy", map[string]any{"keyDays": 30, "version": 0}, nil, 200, "")
	f.expect(anonymous(), "GET", "/api/tenant", nil, bearer, 403, "This API key is older than this tenant's security policy allows (30 days). Create a new one.")
	f.expect(otto, "POST", "/api/me/api-keys", map[string]any{"name": "long", "role": "viewer", "days": 31}, nil, 400, "This tenant's security policy allows API keys of at most 30 days")
	f.decode(f.expect(otto, "POST", "/api/me/api-keys", map[string]any{"name": "new", "role": "viewer", "days": 30}, nil, 201, ""), &key)
	f.expect(anonymous(), "GET", "/api/tenant", nil, map[string]string{"Authorization": "Bearer " + key.Key}, 200, "")
	// The platform's own keys keep the platform's lifetime.
	f.expect(f.admin, "POST", "/api/me/api-keys", map[string]any{"name": "platform", "role": "viewer", "days": 300}, nil, 201, "")

	// Passwords: everyone signs in once more so theirs is checked; one that
	// is too short opens nothing until it is changed.
	f.expect(ann, "PUT", "/api/tenant/policy", map[string]any{"passwordMin": 64, "version": 1}, nil, 200, "")
	body := f.expect(otto, "GET", "/api/tenant", nil, nil, 403, "")
	if !strings.Contains(string(body), `"signInAgain":true`) {
		t.Fatalf("an unchecked password: %s", body)
	}
	otto = f.login("otto", "", 200)
	body = f.expect(otto, "GET", "/api/tenant", nil, nil, 403, "This tenant asks for a password of at least 64 characters. Change yours under Your Account, then sign in again.")
	if !strings.Contains(string(body), `"signInAgain":false`) {
		t.Fatalf("a short password: %s", body)
	}
	f.expect(otto, "GET", "/api/tenancy/me", nil, nil, 200, "")
	f.expect(otto, "POST", "/api/me/password", map[string]string{"current": "x", "password": pw}, nil, 400, "A tenant you belong to asks for a password of at least 64 characters")
	// The rule's own maker can still not get in without meeting it, but the
	// platform can: a lower rule set there lets them back.
	if _, err := db.Exec(f.ctx, `UPDATE tenant_policies SET password_min=12`); err != nil {
		t.Fatal(err)
	}
	ann = f.login("ann", "", 200)
	f.expect(ann, "GET", "/api/tenant", nil, nil, 200, "")
	var kept int
	if err := db.QueryRow(f.ctx, `SELECT meets FROM tenant_password_checks c JOIN users u ON u.id=c.user_id WHERE u.username='ann'`).Scan(&kept); err != nil || kept != 12 {
		t.Fatalf("kept %d (%v): only the rule met may be kept, never the length", kept, err)
	}
	// A new account made with an invitation meets the tenant's rule.
	f.expect(ann, "PUT", "/api/tenant/policy", map[string]any{"passwordMin": 40, "version": 2}, nil, 200, "")
	if _, err := db.Exec(f.ctx, `UPDATE tenant_password_checks SET meets=40`); err != nil {
		t.Fatal(err)
	}
	token := f.invite(ann, "viewer")
	f.expect(anonymous(), "POST", "/api/tenancy/invitations/accept", map[string]string{"token": token, "username": "nora", "password": pw}, nil, 400, "This tenant asks for a password of at least 40 characters")
	f.expect(anonymous(), "POST", "/api/tenancy/invitations/accept", map[string]string{"token": token, "username": "nora", "password": strings.Repeat("long ", 9)}, nil, 201, "")

	// Support access that waits for the tenant.
	f.expect(ann, "PUT", "/api/tenant/policy", map[string]any{"supportApproval": true, "version": 3}, nil, 200, "")
	ask := func() string {
		var g struct {
			ID      string
			Waiting bool
		}
		f.decode(f.expect(f.admin, "POST", fmt.Sprintf("/api/tenants/%d/support", alpha.Tenant.ID), map[string]any{"reason": "Ticket 4821", "minutes": 30}, nil, 201, ""), &g)
		if !g.Waiting {
			t.Fatal("the grant did not wait")
		}
		return g.ID
	}
	id := ask()
	f.expect(f.admin, "POST", "/api/tenancy/switch", map[string]string{"tenant": "alpha"}, nil, 403, "")
	f.expect(f.admin, "GET", "/api/tenant", nil, map[string]string{"X-WMI-Tenant": "alpha"}, 403, "")
	var visits []struct {
		ID, Reason, ApprovedBy string
		Minutes                int
		Waiting                bool
	}
	f.decode(f.expect(ann, "GET", "/api/tenant/support", nil, nil, 200, ""), &visits)
	if len(visits) != 1 || visits[0].ID != id || !visits[0].Waiting || visits[0].Minutes != 30 || visits[0].Reason != "Ticket 4821" {
		t.Fatalf("requests %+v", visits)
	}
	// Declined: nothing opens, and it cannot be approved afterwards.
	f.expect(ann, "POST", "/api/tenant/support/"+id+"/end", nil, nil, 200, "")
	f.expect(ann, "POST", "/api/tenant/support/"+id+"/approve", nil, nil, 404, "")
	f.expect(f.admin, "POST", "/api/tenancy/switch", map[string]string{"tenant": "alpha"}, nil, 403, "")
	// Approved, also while the tenant is suspended; ended by the tenant.
	id = ask()
	f.expect(f.admin, "POST", fmt.Sprintf("/api/tenants/%d/suspend", alpha.Tenant.ID), map[string]string{"reason": "Invoice overdue"}, nil, 200, "")
	f.expect(ann, "POST", "/api/tenant/support/"+id+"/approve", nil, nil, 200, "")
	f.expect(ann, "POST", "/api/tenant/support/"+id+"/approve", nil, nil, 404, "")
	f.expect(f.admin, "POST", "/api/tenancy/switch", map[string]string{"tenant": "alpha"}, nil, 200, "")
	f.expect(f.admin, "GET", "/api/tenant", nil, nil, 200, "")
	f.expect(f.admin, "GET", "/api/tenant/support", nil, nil, 403, "")
	f.decode(f.expect(ann, "GET", "/api/tenant/support", nil, nil, 200, ""), &visits)
	if len(visits) != 1 || visits[0].Waiting || visits[0].ApprovedBy != "ann" {
		t.Fatalf("visits %+v", visits)
	}
	f.expect(ann, "POST", "/api/tenant/support/"+id+"/end", nil, nil, 200, "")
	// Back on the platform, which has no such page.
	f.expect(f.admin, "GET", "/api/tenant", nil, nil, 404, "")
	if me := f.me(f.admin); me.Current != nil && me.Current.Slug == "alpha" {
		t.Fatalf("support stayed inside: %+v", me.Current)
	}
	var logged int
	if err := db.QueryRow(f.ctx, `SELECT count(DISTINCT action) FROM audit WHERE tenant_id=$1 AND action IN ('tenancy.support.ask','tenancy.support.approve','tenancy.support.refuse')`, alpha.Tenant.ID).Scan(&logged); err != nil || logged != 3 {
		t.Fatalf("recorded %d of 3 kinds (%v)", logged, err)
	}
}

func (f tenancyFixture) invite(c *http.Client, role string) string {
	var out struct{ Token string }
	f.decode(f.expect(c, "POST", "/api/tenant/invitations", map[string]any{"role": role}, nil, 201, ""), &out)
	return out.Token
}
