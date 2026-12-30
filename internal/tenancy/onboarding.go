package tenancy

import (
	"context"
	"net/http"

	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
)

// Getting started (phase TN6, docs/TENANTS.md "Getting Started"). A new
// tenant's Owners and Admins see a short list on its Overview until every
// step is done or they dismiss it: see the servers the provider offers (or
// connect one, where it allows that),
// run a first Stack, invite people, require a second factor, and brand the
// tenant and connect its domain where the platform offers those. Each step
// is read from what the tenant has, never stored, so the list stays right
// whoever does the step and however; only the dismissal is stored.

// Step is one step of the list, and whether it is done.
type Step struct {
	Key     string `json:"key"`
	Label   string `json:"label"`
	Section string `json:"section"`
	Done    bool   `json:"done"`
}

// Onboarding is the list for one tenant.
type Onboarding struct {
	Steps     []Step `json:"steps"`
	Dismissed bool   `json:"dismissed"`
	// Done is true when every step is.
	Done bool `json:"done"`
}

// OnboardingInput dismisses the list, or brings it back.
type OnboardingInput struct {
	Dismissed bool `json:"dismissed"`
}

// onboarding reads the list. Steps whose section the platform withheld are
// left out, so a tenant is never asked to do what it cannot.
func (m *Module) onboarding(ctx context.Context, a Access) (Onboarding, error) {
	ctx = tenant.AsPlatform(ctx)
	// Editions without Stacks have no stacks table.
	stacks := "0"
	if m.kinds["stacks"] {
		stacks = "(SELECT count(*) FROM stacks WHERE tenant_id=$1)"
	}
	var ownServers bool
	var servers, stackCount, members, invitations, domains int
	var mfa, brand, dismissed bool
	err := m.DB.QueryRow(ctx, `SELECT
 (SELECT count(*) FROM tenant_nodes WHERE mode='shared' OR (mode='dedicated' AND tenant_id=$1)),
 `+stacks+`,
 (SELECT count(*) FROM tenant_members WHERE tenant_id=$1 AND removed_at IS NULL),
 (SELECT count(*) FROM tenant_invitations WHERE tenant_id=$1),
 (SELECT count(*) FROM tenant_domains WHERE tenant_id=$1 AND status='verified'),
 COALESCE((SELECT mfa_required FROM tenant_policies WHERE tenant_id=$1),false),
 COALESCE((SELECT logo IS NOT NULL OR icon IS NOT NULL OR accent_light<>'' OR accent_dark<>'' OR sign_in_text<>'' FROM tenant_branding WHERE tenant_id=$1),false),
 COALESCE((SELECT dismissed FROM tenant_onboarding WHERE tenant_id=$1),false),
 COALESCE((SELECT x.own_servers AND COALESCE(p.own_servers,true) FROM tenants x LEFT JOIN tenants p ON p.id=x.parent_tenant_id WHERE x.id=$1),false)`, int64(a.Tenant)).
		Scan(&servers, &stackCount, &members, &invitations, &domains, &mfa, &brand, &dismissed, &ownServers)
	if err != nil {
		return Onboarding{}, err
	}
	first := "See Your Servers"
	if ownServers && servers == 0 {
		first = "Connect Your First Server"
	}
	all := []Step{
		{Key: "servers", Label: first, Section: "tenant/servers", Done: servers > 0},
		{Key: "stack", Label: "Run Your First Stack", Section: "tenant/stacks", Done: stackCount > 0},
		{Key: "invite", Label: "Invite Your Team", Section: "tenant/invitations", Done: members > 1 || invitations > 1},
		{Key: "mfa", Label: "Require a Second Factor", Section: "tenant/policy", Done: mfa},
		{Key: "branding", Label: "Add Your Branding", Section: "tenant/branding", Done: brand},
		{Key: "domain", Label: "Connect Your Domain", Section: "tenant/domains", Done: domains > 0},
	}
	out := Onboarding{Steps: []Step{}, Dismissed: dismissed, Done: true}
	for _, s := range all {
		if containsString(a.withheld, s.Section) {
			continue
		}
		out.Steps = append(out.Steps, s)
		out.Done = out.Done && s.Done
	}
	return out, nil
}

// GetOnboarding is the list, for the tenant's Owners and Admins.
func (m *Module) GetOnboarding(w http.ResponseWriter, r *http.Request) {
	a, ok := managing(w, r)
	if !ok {
		return
	}
	o, err := m.onboarding(r.Context(), a)
	if err != nil {
		platform.Error(w, 500, "Could not load the list")
		return
	}
	platform.JSON(w, 200, o)
}

// PutOnboarding dismisses the list for every Owner and Admin of the tenant,
// or brings it back.
func (m *Module) PutOnboarding(w http.ResponseWriter, r *http.Request) {
	a, ok := managing(w, r)
	if !ok {
		return
	}
	if a.Support != nil {
		platform.Error(w, 403, "Support access is read-only")
		return
	}
	if a.Status == "suspended" {
		platform.JSON(w, 403, map[string]any{"error": suspendedNotice, "suspended": true})
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 4<<10)
	var in OnboardingInput
	if !platform.Decode(w, r, &in) {
		return
	}
	ctx := r.Context()
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		platform.Error(w, 503, "Database unavailable")
		return
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `INSERT INTO tenant_onboarding(tenant_id,dismissed,updated_by) VALUES($1,$2,$3)
 ON CONFLICT(tenant_id) DO UPDATE SET dismissed=EXCLUDED.dismissed,updated_by=EXCLUDED.updated_by,updated_at=now()`, int64(a.Tenant), in.Dismissed, platform.CurrentUser(r).Username); err == nil {
		err = entry(ctx, tx, a.Tenant, platform.Entry(r, "tenancy.onboarding.update", a.Slug, "success", map[string]any{"dismissed": in.Dismissed}))
	}
	if err != nil || tx.Commit(ctx) != nil {
		platform.Error(w, 500, "Could not save the list")
		return
	}
	m.GetOnboarding(w, r)
}
