package server

import (
	"fmt"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"wemanageit/internal/modules/alerts"
	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
	"wemanageit/internal/tenancy"
)

// TestTenancyQuotas covers phase TN4 (docs/TENANCY.md "Quotas, plans and
// metering"): every metered table carries its quota trigger, plans and a
// tenant's quota are platform-staff changes with a version check and an
// audit entry, a limit refuses new API keys and members with a clear 409
// whatever route creates them, lowering a limit removes nothing, the API
// rate answers 429, the meter records usage and tells owners and platform
// staff, and the TN3 review items: identity notices, API key audits and
// the application role's Health warning.
func TestTenancyQuotas(t *testing.T) {
	f := tenancyFixture{newInfraFixture(t, "tenancyquota", nil)}
	db := f.app.Auth.DB
	ctx := f.ctx

	// Every enforced kind's table has its trigger, enabled: no creation
	// path of any module can skip the check.
	for table, trigger := range tenancy.QuotaTriggers() {
		var state string
		if err := db.QueryRow(ctx, `SELECT t.tgenabled::text FROM pg_trigger t WHERE t.tgrelid=$1::regclass AND t.tgname=$2`, table, trigger).Scan(&state); err != nil || state != "O" {
			t.Fatalf("%s has no enabled %s (%q, %v)", table, trigger, state, err)
		}
	}

	var settings struct{ Version int }
	f.decode(f.expect(f.admin, "GET", "/api/tenancy/settings", nil, nil, 200, ""), &settings)
	f.expect(f.admin, "PUT", "/api/tenancy/settings", map[string]any{"enabled": true, "version": settings.Version}, nil, 200, "")
	alpha := f.createTenant("alpha")
	f.accept(alpha.Invitation.Token, "ann")
	ann := f.login("ann", "", 200)
	quotaPath := fmt.Sprintf("/api/tenants/%d/quota", alpha.Tenant.ID)

	// Plans: limits checked, names unique, versions checked, audited.
	f.expect(f.admin, "POST", "/api/tenancy/plans", map[string]any{"name": "Bad", "limits": map[string]any{"servers": map[string]any{"soft": 5, "hard": 2}}}, nil, 400, "Servers: the warning level cannot be above the limit")
	f.expect(f.admin, "POST", "/api/tenancy/plans", map[string]any{"name": "Bad", "limits": map[string]any{"widgets": map[string]any{"hard": 2}}}, nil, 400, "Unknown limit: widgets")
	var plan tenancy.Plan
	f.decode(f.expect(f.admin, "POST", "/api/tenancy/plans", map[string]any{"name": "Starter", "limits": map[string]any{
		"api_keys": map[string]any{"hard": 1}, "members": map[string]any{"soft": 1, "hard": 2}}}, nil, 201, ""), &plan)
	f.expect(f.admin, "POST", "/api/tenancy/plans", map[string]any{"name": "Starter"}, nil, 409, "")
	f.expect(f.admin, "PUT", fmt.Sprintf("/api/tenancy/plans/%d", plan.ID), map[string]any{"name": "Starter", "limits": plan.Limits, "version": plan.Version + 1}, nil, 409, "")
	var plans []tenancy.Plan
	f.decode(f.expect(f.admin, "GET", "/api/tenancy/plans", nil, nil, 200, ""), &plans)
	if len(plans) != 1 || plans[0].Name != "Starter" {
		t.Fatalf("plans %+v", plans)
	}

	// A tenant's quota: version 0 the first time, then its own.
	var q tenancy.QuotaSaved
	f.decode(f.expect(f.admin, "PUT", quotaPath, map[string]any{"planId": plan.ID, "version": 0}, nil, 200, ""), &q)
	f.expect(f.admin, "PUT", quotaPath, map[string]any{"planId": plan.ID, "version": 0}, nil, 409, "")
	if q.PlanName != "Starter" || q.Version != 1 || *q.Limits["api_keys"].Hard != 1 {
		t.Fatalf("quota %+v", q)
	}
	var trails int
	if err := db.QueryRow(ctx, `SELECT count(*) FROM audit WHERE action='tenancy.quota.update' AND tenant_id IN (1,$1)`, alpha.Tenant.ID).Scan(&trails); err != nil || trails != 2 {
		t.Fatalf("quota audit entries %d %v", trails, err)
	}

	// API keys (a confined route): the second is refused with the limit.
	f.expect(ann, "POST", "/api/me/api-keys", map[string]any{"name": "one", "role": "viewer", "days": 1}, nil, 201, "")
	body := f.expect(ann, "POST", "/api/me/api-keys", map[string]any{"name": "two", "role": "viewer", "days": 1}, nil, 409, "This tenant has reached its limit of 1 API keys. Remove one, or ask the platform for a higher limit. Nothing was removed or stopped.")
	if !strings.Contains(string(body), `"kind":"api_keys"`) || !strings.Contains(string(body), "Nothing was removed") {
		t.Fatalf("refusal %s", body)
	}
	// TN3 review (b): API key audits name the tenant.
	var keyTenant string
	if err := db.QueryRow(ctx, `SELECT details->>'tenant' FROM audit WHERE action='auth.api-key.create' AND tenant_id=1 ORDER BY id DESC LIMIT 1`).Scan(&keyTenant); err != nil || keyTenant != fmt.Sprint(alpha.Tenant.ID) {
		t.Fatalf("api key audit tenant %q %v", keyTenant, err)
	}

	// Members: the public invitation page is refused at the limit too.
	invite := func() string {
		var out struct{ Token string }
		f.decode(f.expect(ann, "POST", "/api/tenant/invitations", map[string]any{"role": "viewer"}, nil, 201, ""), &out)
		return out.Token
	}
	f.accept(invite(), "vic")
	f.expect(anonymous(), "POST", "/api/tenancy/invitations/accept", map[string]string{"token": invite(), "username": "wes", "password": "wes-long-password"}, nil, 409, "This tenant has reached its limit of 2 members. Remove one, or ask the platform for a higher limit. Nothing was removed or stopped.")
	f.expect(f.admin, "POST", fmt.Sprintf("/api/tenants/%d/members", alpha.Tenant.ID), map[string]any{"username": "infra-admin", "role": "viewer"}, nil, 409, "This tenant has reached its limit of 2 members. Remove one, or ask the platform for a higher limit. Nothing was removed or stopped.")

	// Lowering a limit below use removes nothing and says so.
	f.decode(f.expect(f.admin, "PUT", quotaPath, map[string]any{"planId": plan.ID, "overrides": map[string]any{"api_keys": map[string]any{"hard": 0}}, "version": q.Version}, nil, 200, ""), &q)
	if len(q.Below) != 1 || q.Below[0] != "api_keys" {
		t.Fatalf("below %v", q.Below)
	}
	var keys int
	if err := db.QueryRow(ctx, `SELECT count(*) FROM auth_api_keys WHERE tenant_id=$1`, alpha.Tenant.ID).Scan(&keys); err != nil || keys != 1 {
		t.Fatalf("keys after lowering: %d %v", keys, err)
	}

	// The meter records the day, tells the owner in the tenant's inbox and
	// platform staff with an alert, and tells each rise once.
	if err := f.app.Tenancy.MeterOnce(ctx, time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := f.app.Tenancy.MeterOnce(ctx, time.Now()); err != nil {
		t.Fatal(err)
	}
	var members int64
	if err := db.QueryRow(ctx, `SELECT value FROM tenant_usage_daily WHERE tenant_id=$1 AND kind='members' AND day=(now() AT TIME ZONE 'UTC')::date`, alpha.Tenant.ID).Scan(&members); err != nil || members != 2 {
		t.Fatalf("recorded members %d %v", members, err)
	}
	var owners, staff int
	if err := db.QueryRow(ctx, `SELECT count(*) FROM user_notifications n JOIN users u ON u.id=n.user_id WHERE u.username='ann' AND n.tenant_id=$1 AND n.title LIKE 'Limit Reached:%'`, alpha.Tenant.ID).Scan(&owners); err != nil || owners != 2 {
		t.Fatalf("owner notices %d %v", owners, err)
	}
	if err := db.QueryRow(ctx, `SELECT count(*) FROM alerts WHERE type='tenant_quota' AND tenant_id=1`).Scan(&staff); err != nil || staff != 2 {
		t.Fatalf("platform notices %d %v", staff, err)
	}
	// Two Cores metering at once (a leader handover) still tell each rise
	// once: the level is recorded only by the round that changes it.
	if _, err := db.Exec(ctx, `DELETE FROM tenant_quota_states WHERE tenant_id=$1`, alpha.Tenant.ID); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := f.app.Tenancy.MeterOnce(ctx, time.Now()); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	if err := db.QueryRow(ctx, `SELECT count(*) FROM user_notifications n JOIN users u ON u.id=n.user_id WHERE u.username='ann' AND n.tenant_id=$1 AND n.title LIKE 'Limit Reached:%'`, alpha.Tenant.ID).Scan(&owners); err != nil || owners != 4 {
		t.Fatalf("owner notices after concurrent rounds %d %v", owners, err)
	}
	var vicNotices int
	if err := db.QueryRow(ctx, `SELECT count(*) FROM user_notifications n JOIN users u ON u.id=n.user_id WHERE u.username='vic' AND n.title LIKE 'Limit%'`).Scan(&vicNotices); err != nil || vicNotices != 0 {
		t.Fatalf("a viewer was told: %d %v", vicNotices, err)
	}
	var daily []tenancy.UsageRow
	f.decode(f.expect(f.admin, "GET", fmt.Sprintf("/api/tenancy/usage/daily?tenant=%d", alpha.Tenant.ID), nil, nil, 200, ""), &daily)
	if len(daily) == 0 {
		t.Fatal("no daily usage")
	}
	f.expect(f.admin, "GET", "/api/tenancy/usage/daily?from=2020-01-01&to=2026-01-01", nil, nil, 400, "")
	var overview tenancy.Overview
	f.decode(f.expect(f.admin, "GET", "/api/tenancy/usage", nil, nil, 200, ""), &overview)
	found := false
	for _, c := range overview.Consumers {
		found = found || c.Slug == "alpha" && c.Kind == "api_keys" && c.State == "over"
	}
	if !found {
		t.Fatalf("overview %+v", overview.Consumers)
	}
	var own tenancy.TenantUsage
	f.decode(f.expect(ann, "GET", "/api/tenant/usage", nil, nil, 200, ""), &own)
	if own.Plan != "Starter" || len(own.History) == 0 {
		t.Fatalf("own usage %+v", own)
	}

	// TN3 review (a): an account-security notice raised inside a tenant is
	// the platform's record; the member's own item is in their tenant's
	// inbox, administrators' in the platform's.
	annID := f.memberID(alpha.Tenant.ID, "ann")
	if err := f.app.Alerts.Notify(tenant.Confine(tenant.With(ctx, tenant.ID(alpha.Tenant.ID))), alerts.Event{Key: "identity-test", Type: alerts.Identity, Level: "warning",
		Title: "New Second Factor", Message: "A second factor was added.", Details: map[string]string{"userId": annID}}); err != nil {
		t.Fatal(err)
	}
	var alertTenant int64
	if err := db.QueryRow(ctx, `SELECT tenant_id FROM alerts WHERE key='identity-test'`).Scan(&alertTenant); err != nil || alertTenant != 1 {
		t.Fatalf("identity alert tenant %d %v", alertTenant, err)
	}
	var annTenantRows, annPlatformRows, adminTenantRows int
	if err := db.QueryRow(ctx, `SELECT count(*) FILTER (WHERE n.tenant_id=$1 AND n.title='New Second Factor'),
 count(*) FILTER (WHERE n.tenant_id=1 AND n.alert_id=(SELECT id FROM alerts WHERE key='identity-test'))
 FROM user_notifications n WHERE n.user_id=$2::uuid`, alpha.Tenant.ID, annID).Scan(&annTenantRows, &annPlatformRows); err != nil || annTenantRows != 1 || annPlatformRows != 0 {
		t.Fatalf("ann's identity notices: tenant %d platform %d %v", annTenantRows, annPlatformRows, err)
	}
	if err := db.QueryRow(ctx, `SELECT count(*) FROM user_notifications n WHERE n.alert_id=(SELECT id FROM alerts WHERE key='identity-test') AND n.tenant_id<>1`).Scan(&adminTenantRows); err != nil || adminTenantRows != 0 {
		t.Fatalf("platform rows stamped with a tenant: %d %v", adminTenantRows, err)
	}
	var inbox struct{ Items []struct{ Title string } }
	f.decode(f.expect(ann, "GET", "/api/notifications", nil, nil, 200, ""), &inbox)
	seen := false
	for _, i := range inbox.Items {
		seen = seen || i.Title == "New Second Factor"
	}
	if !seen {
		t.Fatalf("ann's tenant inbox %+v", inbox.Items)
	}

	// TN3 review (c): Health warns while the application role is not ready.
	if _, _, ok := f.app.Tenancy.AppRoleWarning(ctx); ok {
		t.Fatal("warning with the role ready")
	}
	role := platform.AppRole()
	platform.SetAppRole("")
	conditions := f.app.Health.Conditions(ctx)
	platform.SetAppRole(role)
	warned := false
	for _, c := range conditions {
		warned = warned || c.Key == "health:tenancy-app-role" && strings.Contains(c.Action, "CREATE ROLE") && c.Level == "warning"
	}
	if !warned {
		t.Fatalf("health conditions %+v", conditions)
	}
	// Health also says when a limit is not enforced because its trigger
	// is missing or disabled, instead of Core going on silently.
	quotaWarned := func() bool {
		for _, c := range f.app.Health.Conditions(ctx) {
			if c.Key == "health:tenancy-quotas" && strings.Contains(c.Detail, "API Keys") {
				return true
			}
		}
		return false
	}
	if quotaWarned() {
		t.Fatal("quota warning with every trigger enabled")
	}
	if _, err := db.Exec(ctx, `ALTER TABLE auth_api_keys DISABLE TRIGGER wmi_quota_api_keys`); err != nil {
		t.Fatal(err)
	}
	warnedQuota := quotaWarned()
	if _, err := db.Exec(ctx, `ALTER TABLE auth_api_keys ENABLE TRIGGER wmi_quota_api_keys`); err != nil {
		t.Fatal(err)
	}
	if !warnedQuota {
		t.Fatal("no Health warning for a disabled quota trigger")
	}

	// Plans and quotas are platform staff's only.
	f.expect(ann, "GET", quotaPath, nil, nil, 404, "")

	// The API rate: past the limit a tenant gets 429 with Retry-After; the
	// person's own account stays reachable.
	f.decode(f.expect(f.admin, "GET", quotaPath, nil, nil, 200, ""), &q.Quota)
	f.expect(f.admin, "PUT", quotaPath, map[string]any{"planId": nil, "overrides": map[string]any{"api_requests": map[string]any{"hard": 3}}, "version": q.Version}, nil, 200, "")
	// Requests the gate refuses (here a route closed inside tenants) do not
	// spend the tenant's minute: nobody can lock the tenant out with them.
	for i := 0; i < 5; i++ {
		f.expect(ann, "GET", "/api/environments", nil, nil, 404, "")
	}
	// The limit is by the minute. When the six fall into two minutes, three
	// in each, none is refused, and the next ones then are.
	limited, sent := 0, 0
	for ; sent < 6 || limited == 0 && sent < 12; sent++ {
		req, _ := http.NewRequest("GET", f.srv.URL+"/api/tenant", nil)
		res, err := ann.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		if res.StatusCode == 429 {
			limited++
			if res.Header.Get("Retry-After") == "" {
				t.Fatal("no Retry-After")
			}
		}
	}
	if limited == 0 || limited > 3 {
		t.Fatalf("%d of %d requests limited", limited, sent)
	}
	f.expect(ann, "GET", "/api/tenancy/me", nil, nil, 200, "")
	// Platform staff's support access to the tenant is never limited (it
	// is how they look at a tenant that is over its rate).
	f.expect(f.admin, "POST", fmt.Sprintf("/api/tenants/%d/support", alpha.Tenant.ID), map[string]any{"reason": "Ticket 7: API rate", "minutes": 15}, nil, 201, "")
	f.expect(f.admin, "POST", "/api/tenancy/switch", map[string]string{"tenant": "alpha"}, nil, 200, "")
	for i := 0; i < 5; i++ {
		f.expect(f.admin, "GET", "/api/tenant", nil, nil, 200, "")
	}
}
