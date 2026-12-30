package incidents

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"sync"
	"time"

	"wemanageit/internal/netguard"
	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
)

// Inside a tenant (docs/INCIDENTS.md, "Inside a tenant") Incidents works
// for the tenant's own members: its queries do not name a tenant, so
// requests there are confined, and the platform's requests and the
// background work are scoped (tenant.Scope), each to one tenant's rows.
// What reads the platform's modules does not exist there: alerts, Actions
// and findings as signals, inventory assets, Alerters, teams, maintenance
// windows, Runbook suggestions and approvals.

// inTenant reports work inside a tenant.
func inTenant(ctx context.Context) bool { return tenant.Of(ctx) != tenant.Platform }

// own is ctx seeing the rows of its tenant only, for methods other modules
// call on the platform.
func own(ctx context.Context) context.Context {
	if tenant.Confined(ctx) {
		return ctx
	}
	return tenant.Scope(ctx)
}

type homeKey struct{}

// personal serves a person's contact methods and rules, which are theirs in
// every tenant they belong to, as the platform's work. What it sends goes
// out as the tenant they are in (home).
func personal(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if ctx := r.Context(); inTenant(ctx) {
			r = r.WithContext(context.WithValue(tenant.AsPlatform(ctx), homeKey{}, tenant.Of(ctx)))
		}
		h(w, r)
	}
}

// home is ctx in the tenant personal was entered from.
func home(ctx context.Context) context.Context {
	if id, ok := ctx.Value(homeKey{}).(tenant.ID); ok {
		return tenant.Scope(tenant.With(ctx, id))
	}
	return ctx
}

// member limits people (a column holding user IDs) to the tenant's
// members; the platform's people need no such check.
func member(ctx context.Context, col string) string {
	if !inTenant(ctx) {
		return ""
	}
	return ` AND EXISTS(SELECT 1 FROM tenant_members tm WHERE tm.tenant_id=` + tenant.Of(ctx).String() + ` AND tm.user_id=` + col + ` AND tm.removed_at IS NULL)`
}

// manage admits those who set incidents up: administrators, or a tenant's
// Owners and Admins.
func manage(w http.ResponseWriter, r *http.Request) bool {
	if !inTenant(r.Context()) {
		return platform.RequireRole(w, r, "admin")
	}
	if tenant.Manages(r.Context(), platform.CurrentUser(r).Role) {
		return true
	}
	platform.Error(w, 403, "Only the tenant's Owners and Admins do this")
	return false
}

// audit records what was done, in the tenant's own trail inside one.
func (m *Module) audit(r *http.Request, action, resource, outcome string) {
	ctx := r.Context()
	if !inTenant(ctx) {
		platform.Audit(m.DB, r, action, resource, outcome)
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	if err := platform.WriteAudit(ctx, m.DB, platform.Entry(r, action, resource, outcome, nil)); err != nil {
		slog.ErrorContext(ctx, "Incidents: audit", "action", action, "error", err)
	}
}

// keys seal a paging provider's secrets, a tenant's with its own key.
func (m *Module) keys() platform.TenantKeys { return platform.TenantKeys{DB: m.DB, Vault: m.Vault} }

// allowed holds what a tenant sends to the hosts the platform allows it.
func (m *Module) allowed(ctx context.Context, host string) error {
	if m.Egress == nil || !inTenant(ctx) {
		return nil
	}
	list, err := m.Egress(tenant.AsPlatform(ctx), tenant.Of(ctx))
	if err != nil {
		return errors.New("could not check the outgoing addresses your provider allows")
	}
	if !netguard.HostAllowed(list, host) {
		return errors.New("this address is not among the outgoing addresses your provider allows")
	}
	return nil
}

// tellManagers tells a tenant's Owners and Admins that nobody could be
// paged, as administrators are alerted on the platform.
func (m *Module) tellManagers(ctx context.Context, n Note) {
	rows, err := m.DB.Query(tenant.AsPlatform(ctx), `SELECT x.user_id::text FROM tenant_members x JOIN users u ON u.id=x.user_id AND u.status='active'
 WHERE x.tenant_id=$1 AND x.role IN ('owner','admin') AND x.removed_at IS NULL ORDER BY 1 LIMIT 50`, int64(tenant.Of(ctx)))
	if err != nil {
		slog.WarnContext(ctx, "Incidents: Owners and Admins were not told", "error", err)
		return
	}
	ids := []string{}
	for rows.Next() {
		var id string
		if rows.Scan(&id) == nil {
			ids = append(ids, id)
		}
	}
	rows.Close()
	for _, id := range ids {
		m.tell(ctx, id, n)
	}
}

// busy reads the tenants with work due at a time. Shifts, which start
// without a row saying so, are looked at once a minute.
func busy(now time.Time, shifts bool) string {
	at := `'` + now.UTC().Format(time.RFC3339Nano) + `'::timestamptz`
	sql := `SELECT tenant_id FROM (SELECT tenant_id FROM incident_signal_queue WHERE next_attempt<=now()
 UNION SELECT tenant_id FROM incidents WHERE next_escalation_at<=` + at + ` AND state='triggered'
 UNION SELECT tenant_id FROM incidents WHERE state='acknowledged' AND ack_timeout_at<=` + at + `
 UNION SELECT tenant_id FROM incident_pages WHERE confirm_by<=` + at + `
 UNION SELECT tenant_id FROM incident_pages WHERE state IN ('scheduled','pending','failed') AND next_attempt<=` + at
	if shifts {
		sql += ` UNION SELECT tenant_id FROM oncall_schedules`
	}
	return sql + `) x WHERE tenant_id<>1 ORDER BY 1`
}

// tenantWorkers is how many tenants' paging runs at a time.
const tenantWorkers = 8

// tenantRuns are the tenants whose work is running. A tenant whose
// destinations answer slowly holds up its own pages only: neither the
// platform's nor another tenant's.
type tenantRuns struct {
	mu     sync.Mutex
	on     map[tenant.ID]bool
	shifts time.Time
}

// startTenants starts the work due inside tenants and does not wait for it.
func (m *Module) startTenants(ctx context.Context) {
	if platform.ScopedRole() == "" {
		return // tenants cannot write yet either (docs/TENANCY.md)
	}
	now := m.now()
	shifts := now.Sub(m.runs.shifts) >= time.Minute || now.Before(m.runs.shifts)
	if shifts {
		m.runs.shifts = now
	}
	ids, err := platform.ActiveTenants(ctx, m.DB, busy(now, shifts))
	if err != nil {
		if ctx.Err() == nil {
			slog.ErrorContext(ctx, "Incidents: could not read which tenants have work", "error", err)
		}
		return
	}
	for _, id := range ids {
		m.runs.mu.Lock()
		if m.runs.on == nil {
			m.runs.on = map[tenant.ID]bool{}
		}
		if m.runs.on[id] || len(m.runs.on) >= tenantWorkers {
			m.runs.mu.Unlock()
			continue // its work is still due at the next pass
		}
		m.runs.on[id] = true
		m.runs.mu.Unlock()
		go func() {
			defer func() {
				m.runs.mu.Lock()
				delete(m.runs.on, id)
				m.runs.mu.Unlock()
			}()
			m.TenantPass(ctx, id, shifts)
		}()
	}
}

// Idle reports that no tenant's work is running.
func (m *Module) Idle() bool {
	m.runs.mu.Lock()
	defer m.runs.mu.Unlock()
	return len(m.runs.on) == 0
}

// TenantPass does one tenant's work: its queued events, escalations, pages
// and, when shifts is set, the shifts that started.
func (m *Module) TenantPass(ctx context.Context, id tenant.ID, shifts bool) {
	ctx = tenant.Scope(tenant.With(ctx, id))
	if err := m.ProcessSignals(ctx); err != nil && ctx.Err() == nil {
		slog.ErrorContext(ctx, "Incidents: processing a tenant's signals failed", "tenant", id, "error", err)
	}
	m.escalations(ctx)
	if shifts {
		m.shiftsStarted(ctx, m.now())
	}
}

// ofHook is ctx acting for the tenant a public address (an acknowledge
// link, an integration, a calendar) belongs to; false when the tenant is
// archived.
func (m *Module) ofHook(ctx context.Context, id int64) (context.Context, bool) {
	if tenant.ID(id) == tenant.Platform {
		return own(tenant.With(ctx, tenant.Platform)), true
	}
	ids, err := platform.ActiveTenants(ctx, m.DB, `SELECT `+tenant.ID(id).String()+`::bigint`)
	if err != nil || len(ids) == 0 {
		return ctx, false
	}
	return tenant.Scope(tenant.With(ctx, ids[0])), true
}

// refused is what an escalation policy may not name inside a tenant.
func (p Policy) refused() string {
	switch {
	case p.TeamID != "":
		return "A tenant's policies belong to the tenant, not to a team"
	case len(p.alerters()) > 0:
		return "A tenant has no Alerters to post to"
	}
	for _, s := range p.Steps {
		for _, t := range s.Targets {
			if t.Kind == "managers" {
				return "A tenant's groups have no managers"
			}
		}
	}
	return ""
}

// policyKnown reports whether a policy exists where ctx works. A foreign key
// alone would take another tenant's.
func (m *Module) policyKnown(ctx context.Context, q querier, id string) bool {
	var ok bool
	return q.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM escalation_policies WHERE id::text=$1)`, id).Scan(&ok) == nil && ok
}

// memberKnown reports whether an owner may be named: anyone on the
// platform, where the database knows its people, a member inside a tenant.
func (m *Module) memberKnown(ctx context.Context, id string) bool {
	if id == "" || !inTenant(ctx) {
		return true
	}
	var ok bool
	return m.DB.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM users WHERE id::text=$1`+member(ctx, "users.id")+`)`, id).Scan(&ok) == nil && ok
}
