package tenancy

import (
	"context"
	"net/http"
	"slices"
	"sort"

	"github.com/jackc/pgx/v5"
	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
)

// Sections inside a tenant (phase TN3, docs/TENANTS.md "Sections"). The
// tenant view has its own sections, one per page. Two people decide them:
//
//   - The platform's staff (tenants.manage) withhold sections from a
//     tenant: its members never see them and their routes answer 404
//     there, as a closed module's do. This is the maximum set the plan
//     asks for; a section the platform has not withheld is available.
//   - The tenant's Owners and Admins hide available sections from the
//     tenant's Operators, Billing members and Viewers. That is a view
//     preference, as Sections are on the platform: the API does not change.
//
// What the platform withheld always wins. Fixed sections cannot be hidden
// by anyone, and Managers sections show only to Owners and Admins.

// Section is one page of the tenant view.
type Section struct {
	Key   string `json:"key"`
	Label string `json:"label"`
	// Managers sections show only to Tenant Owners and Tenant Admins.
	Managers bool `json:"managers"`
	// Fixed sections are never withheld or hidden.
	Fixed bool `json:"fixed"`
	// Billing shows a Managers section to Billing members as well.
	Billing bool `json:"billing"`
}

// SectionCatalog lists the tenant view's sections in the order its tabs
// show them. The web app's tenant view (web/src/modules/tenancy/types.ts)
// names the same keys; TestSectionCatalog checks both.
var SectionCatalog = []Section{
	{Key: "tenant/overview", Label: "Overview", Fixed: true},
	{Key: "tenant/servers", Label: "Servers"},
	{Key: "tenant/stacks", Label: "Stacks"},
	{Key: "tenant/secrets", Label: "Secrets"},
	{Key: "tenant/flows", Label: "Flows"},
	{Key: "tenant/plugins", Label: "Plugins"},
	{Key: "tenant/logs", Label: "Logs"},
	{Key: "tenant/web-analytics", Label: "Web Analytics"},
	{Key: "tenant/advertising", Label: "Advertising"},
	{Key: "tenant/errors", Label: "Errors"},
	{Key: "tenant/network", Label: "Network"},
	{Key: "tenant/docs", Label: "Docs"},
	{Key: "tenant/oncall", Label: "On-Call"},
	{Key: "tenant/status-page", Label: "Status Page"},
	{Key: "tenant/knowledge", Label: "AI Knowledge"},
	{Key: "tenant/runbooks", Label: "Runbooks"},
	{Key: "tenant/notifications", Label: "Notifications"},
	{Key: "tenant/members", Label: "Members"},
	{Key: "tenant/invitations", Label: "Invitations", Managers: true},
	{Key: "tenant/roles", Label: "Roles", Managers: true},
	{Key: "tenant/groups", Label: "Groups", Managers: true},
	{Key: "tenant/activity", Label: "Activity", Managers: true},
	{Key: "tenant/policy", Label: "Security Policy", Managers: true},
	{Key: "tenant/sections", Label: "Sections", Managers: true, Fixed: true},
	{Key: "tenant/usage", Label: "Usage", Managers: true, Billing: true},
	// TN7: the tenant's billing status as the platform's billing sees it,
	// read-only.
	{Key: "tenant/billing", Label: "Billing", Managers: true, Billing: true},
	// Only a reseller has it (resellers.go).
	{Key: resellerSection, Label: "Customers", Managers: true},
	// TN6: the tenant's branding and its own domains. Withholding Branding
	// takes the branding down everywhere; withholding Domains disconnects
	// every domain of the tenant at once.
	{Key: "tenant/branding", Label: "Branding", Managers: true},
	{Key: "tenant/sign-in", Label: "Sign-In", Managers: true},
	{Key: "tenant/domains", Label: "Domains", Managers: true},
	{Key: "tenant/email", Label: "Email", Managers: true},
	{Key: "tenant/chatops", Label: "ChatOps"},
	{Key: "tenant/api-keys", Label: "API Keys"},
	{Key: "tenant/account", Label: "Your Account", Fixed: true},
}

// hideableRoles are the tenant roles Owners and Admins may hide sections
// from.
var hideableRoles = []string{"operator", "billing", "viewer"}

func sectionOf(key string) (Section, bool) {
	for _, s := range SectionCatalog {
		if s.Key == key {
			return s, true
		}
	}
	return Section{}, false
}

// visibleSections are the sections a person with role sees, given what the
// platform withheld and what Owners and Admins hid from the role.
func visibleSections(a Access, hidden []string) []string {
	role, withheld, out := a.Role, a.withheld, []string{}
	_, _, billing := a.decide("", "billing")
	manager := manages(role)
	for _, s := range SectionCatalog {
		switch {
		case s.Key == resellerSection && !a.Reseller:
		case s.Managers && !manager && !(s.Billing && billing):
		case s.Fixed:
			out = append(out, s.Key)
		case slices.Contains(withheld, s.Key), !a.sees(s.Key):
		case !manager && slices.Contains(hidden, s.Key):
		default:
			out = append(out, s.Key)
		}
	}
	return out
}

// roleHidden reads what Owners and Admins hid from each role.
func roleHidden(ctx context.Context, q querier, id tenant.ID) (map[string][]string, error) {
	out := map[string][]string{}
	for _, r := range hideableRoles {
		out[r] = []string{}
	}
	rows, err := q.Query(ctx, `SELECT audience,section FROM tenant_sections WHERE tenant_id=$1 AND audience<>'tenant' AND hidden ORDER BY section`, int64(id))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var audience, section string
		if err := rows.Scan(&audience, &section); err != nil {
			return nil, err
		}
		out[audience] = append(out[audience], section)
	}
	return out, rows.Err()
}

// ownWithheld reads what the platform withheld from a tenant itself.
func ownWithheld(ctx context.Context, q querier, id tenant.ID) ([]string, error) {
	return readWithheld(ctx, q, `SELECT section FROM tenant_sections WHERE tenant_id=$1 AND audience='tenant' AND hidden ORDER BY section`, id)
}

// withheldSections reads what a tenant does not get: what the platform
// withheld from it, or from the reseller whose customer it is.
func withheldSections(ctx context.Context, q querier, id tenant.ID) ([]string, error) {
	return readWithheld(ctx, q, `SELECT DISTINCT s.section FROM tenants t JOIN tenant_sections s ON s.tenant_id IN (t.id,t.parent_tenant_id) WHERE t.id=$1 AND s.audience='tenant' AND s.hidden ORDER BY 1`, id)
}

func readWithheld(ctx context.Context, q querier, sql string, id tenant.ID) ([]string, error) {
	rows, err := q.Query(ctx, sql, int64(id))
	if err != nil {
		return nil, err
	}
	list, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if list == nil {
		list = []string{}
	}
	return list, err
}

// TenantSections is the Sections tab of a tenant's own view.
type TenantSections struct {
	// Catalog is every section the platform has not withheld.
	Catalog []Section `json:"catalog"`
	// Visible are the sections the person sees.
	Visible []string `json:"visible"`
	// Roles are what Owners and Admins hid from each role; empty for
	// everyone else.
	Roles map[string][]string `json:"roles"`
}

func (m *Module) OwnSections(w http.ResponseWriter, r *http.Request) {
	a, ok := inTenant(w, r)
	if !ok {
		return
	}
	hidden, err := roleHidden(r.Context(), m.DB, a.Tenant)
	if err != nil {
		platform.Error(w, 500, "Could not load the sections")
		return
	}
	out := TenantSections{Catalog: []Section{}, Visible: visibleSections(a, hidden[a.Role]), Roles: map[string][]string{}}
	for _, s := range SectionCatalog {
		if !slices.Contains(a.withheld, s.Key) || s.Fixed {
			out.Catalog = append(out.Catalog, s)
		}
	}
	if manages(a.Role) {
		out.Roles = hidden
	}
	platform.JSON(w, 200, out)
}

// SectionsInput is what Owners and Admins hide from each role.
type SectionsInput struct {
	Roles map[string][]string `json:"roles"`
}

func (m *Module) PutOwnSections(w http.ResponseWriter, r *http.Request) {
	a, ok := managing(w, r)
	if !ok {
		return
	}
	var in SectionsInput
	if !platform.Decode(w, r, &in) {
		return
	}
	for role, keys := range in.Roles {
		if !slices.Contains(hideableRoles, role) {
			platform.Error(w, 400, "Sections can be hidden from operators, billing members and viewers")
			return
		}
		for _, k := range keys {
			s, known := sectionOf(k)
			if !known || s.Fixed || s.Managers {
				platform.Error(w, 400, "Unknown section, or one that cannot be hidden: "+k)
				return
			}
		}
	}
	ctx := r.Context()
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		platform.Error(w, 503, "Database unavailable")
		return
	}
	defer tx.Rollback(ctx)
	before, err := roleHidden(ctx, tx, a.Tenant)
	if err != nil {
		platform.Error(w, 500, "Could not save the sections")
		return
	}
	after := map[string][]string{}
	for _, role := range hideableRoles {
		keys := cleanKeys(in.Roles[role])
		after[role] = keys
		if err == nil {
			err = setHidden(ctx, tx, a.Tenant, role, keys, platform.CurrentUser(r).Username)
		}
	}
	if err == nil {
		err = entry(ctx, tx, a.Tenant, platform.Entry(r, "tenancy.sections.update", "roles", "success", map[string]any{"before": before, "after": after}))
	}
	if err != nil || tx.Commit(ctx) != nil {
		platform.Error(w, 500, "Could not save the sections")
		return
	}
	m.OwnSections(w, r)
}

func cleanKeys(keys []string) []string {
	out := []string{}
	for _, k := range keys {
		if !slices.Contains(out, k) {
			out = append(out, k)
		}
	}
	sort.Strings(out)
	return out
}

// setHidden makes exactly keys hidden for one audience of a tenant. Rows
// are kept and switched, never deleted.
func setHidden(ctx context.Context, tx pgx.Tx, id tenant.ID, audience string, keys []string, by string) error {
	if _, err := tx.Exec(ctx, `UPDATE tenant_sections SET hidden=false,updated_by=$3,updated_at=now() WHERE tenant_id=$1 AND audience=$2 AND hidden AND NOT section=ANY($4)`,
		int64(id), audience, by, keys); err != nil {
		return err
	}
	_, err := tx.Exec(ctx, `INSERT INTO tenant_sections(tenant_id,audience,section,hidden,updated_by) SELECT $1,$2,k,true,$3 FROM unnest($4::text[]) k
 ON CONFLICT(tenant_id,audience,section) DO UPDATE SET hidden=true,updated_by=EXCLUDED.updated_by,updated_at=now() WHERE NOT tenant_sections.hidden`,
		int64(id), audience, by, keys)
	return err
}

// PlatformSections is a tenant's sections as the platform's staff manage
// them.
type PlatformSections struct {
	Catalog  []Section `json:"catalog"`
	Withheld []string  `json:"withheld"`
}

func (m *Module) GetTenantSections(w http.ResponseWriter, r *http.Request) {
	if !m.platformStaff(w, r, "tenants.manage") {
		return
	}
	id, ok := pathTenant(w, r)
	if !ok || !m.exists(w, r, id) {
		return
	}
	withheld, err := ownWithheld(r.Context(), m.DB, id)
	if err != nil {
		platform.Error(w, 500, "Could not load the sections")
		return
	}
	platform.JSON(w, 200, PlatformSections{Catalog: SectionCatalog, Withheld: withheld})
}

// WithholdInput lists the sections a tenant does not get.
type WithholdInput struct {
	Withheld []string `json:"withheld"`
}

func (m *Module) PutTenantSections(w http.ResponseWriter, r *http.Request) {
	if !m.platformStaff(w, r, "tenants.manage") || !m.stepUp(w, r, false) {
		return
	}
	id, ok := pathTenant(w, r)
	if !ok || !m.exists(w, r, id) {
		return
	}
	var in WithholdInput
	if !platform.Decode(w, r, &in) {
		return
	}
	for _, k := range in.Withheld {
		if s, known := sectionOf(k); !known || s.Fixed {
			platform.Error(w, 400, "Unknown section, or one that cannot be withheld: "+k)
			return
		}
	}
	keys := cleanKeys(in.Withheld)
	ctx := r.Context()
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		platform.Error(w, 503, "Database unavailable")
		return
	}
	defer tx.Rollback(ctx)
	before, err := ownWithheld(ctx, tx, id)
	if err == nil {
		err = setHidden(ctx, tx, id, "tenant", keys, platform.CurrentUser(r).Username)
	}
	if err == nil {
		err = both(ctx, tx, id, platform.Entry(r, "tenancy.sections.withhold", id.String(), "success", map[string]any{"before": before, "after": keys}))
	}
	if err != nil || tx.Commit(ctx) != nil {
		platform.Error(w, 500, "Could not save the sections")
		return
	}
	// Withholding Domains disconnects the tenant's domains (domains.go).
	m.refreshDomains(ctx)
	platform.JSON(w, 200, PlatformSections{Catalog: SectionCatalog, Withheld: keys})
}

// schemaV3 is phase TN3: the tenant view's sections. Platform-global like
// the other tenancy tables: only the tenancy module reads it, always for
// one named tenant.
const schemaV3 = `
CREATE TABLE tenant_sections(
 tenant_id bigint NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
 audience text NOT NULL CHECK(audience IN ('tenant','operator','billing','viewer')),
 section text NOT NULL CHECK(section ~ '^tenant/[a-z0-9-]{1,40}$'),
 hidden boolean NOT NULL,
 updated_by text NOT NULL DEFAULT '',
 updated_at timestamptz NOT NULL DEFAULT now(),
 PRIMARY KEY(tenant_id,audience,section));
INSERT INTO module_migrations VALUES('tenancy',3);`
