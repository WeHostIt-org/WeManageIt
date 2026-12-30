package tenancy

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"sort"
	"time"

	"github.com/jackc/pgx/v5"
	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
)

// A tenant's health (docs/TENANTS.md "Health"): a score out of 100 with
// what took points off, worked out every hour from what Core knows already.
// It is for platform staff, says nothing of what is inside the tenant
// beyond counts and names of servers, and changes nothing by itself.

const healthEvery = time.Hour

// HealthFinding is one thing that takes points off.
type HealthFinding struct {
	// Kind names the check: owners, second-factor, server, backup, limit,
	// flows, status-page, incident, domain or billing.
	Kind   string `json:"kind"`
	Points int    `json:"points"`
	Text   string `json:"text"`
}

// Health is a tenant's score.
type Health struct {
	Score     int             `json:"score"`
	Findings  []HealthFinding `json:"findings"`
	CheckedAt time.Time       `json:"checkedAt"`
}

func one(n int64, single, several string) string {
	if n == 1 {
		return single
	}
	return fmt.Sprintf(several, n)
}

// healthFacts are what the checks look at.
type healthFacts struct {
	Owners, Members, NoFactor int64
	Offline, NoBackup         []string
	Runs, Failed              int64
	Down, Incidents, Domains  int64
	Billing                   string
	Meters                    []Meter
}

// score turns facts into a score. Each check has a most it may cost, so
// one cause never empties the score.
func (f healthFacts) score() Health {
	h := Health{Score: 100, Findings: []HealthFinding{}}
	take := func(kind string, points int, text string) {
		h.Findings = append(h.Findings, HealthFinding{Kind: kind, Points: points, Text: text})
	}
	switch {
	case f.Owners == 0:
		take("owners", 15, "Nobody is an Owner")
	case f.Owners == 1 && f.Members > 1:
		take("owners", 5, "Only one member is an Owner")
	}
	if f.NoFactor > 0 {
		take("second-factor", int(min(5*f.NoFactor, 20)), fmt.Sprintf("%d of %s", f.NoFactor, one(f.Members, "1 member has", "%d members have"))+" no second factor")
	}
	named := func(kind string, each, most int, names []string, text string) {
		for i, n := range names {
			if (i+1)*each > most {
				take(kind, 0, fmt.Sprintf("and %d more: %s", len(names)-i, text))
				return
			}
			take(kind, each, n+" "+text)
		}
	}
	named("server", 10, 20, f.Offline, "is offline")
	named("backup", 5, 15, f.NoBackup, "has no backup in the last 7 days")
	left := 20
	for _, m := range f.Meters {
		p, text := 0, ""
		switch m.State {
		case "over":
			p, text = 10, m.Label+": over the limit"
		case "at":
			p, text = 10, m.Label+": at the limit"
		case "near":
			p, text = 3, m.Label+": close to the limit"
			if m.Hard != nil && *m.Hard > 0 {
				text = fmt.Sprintf("%s: at %d%% of the limit", m.Label, m.Used*100 / *m.Hard)
			}
		default:
			continue
		}
		p = min(p, left)
		left -= p
		take("limit", p, text)
	}
	if f.Runs >= 5 && f.Failed*5 >= f.Runs {
		take("flows", 5, fmt.Sprintf("%d of %d Flow runs failed in the last day", f.Failed, f.Runs))
	}
	if f.Down > 0 {
		take("status-page", 10, one(f.Down, "1 service on its status page is down", "%d services on its status page are down"))
	}
	if f.Incidents > 0 {
		take("incident", 5, one(f.Incidents, "1 incident is open", "%d incidents are open"))
	}
	if f.Domains > 0 {
		take("domain", 5, one(f.Domains, "1 domain no longer passes its check", "%d domains no longer pass their check"))
	}
	switch f.Billing {
	case "overdue":
		take("billing", 10, "Its bill is overdue")
	case "cancelled":
		take("billing", 10, "Its subscription is cancelled")
	}
	sort.SliceStable(h.Findings, func(i, j int) bool { return h.Findings[i].Points > h.Findings[j].Points })
	for _, x := range h.Findings {
		h.Score -= x.Points
	}
	h.Score = max(h.Score, 0)
	return h
}

func (m *Module) healthFacts(ctx context.Context, id tenant.ID) (healthFacts, error) {
	var f healthFacts
	err := m.DB.QueryRow(ctx, `SELECT count(*) FILTER (WHERE x.role='owner'),count(*),
 count(*) FILTER (WHERE NOT EXISTS(SELECT 1 FROM auth_totp a WHERE a.user_id=x.user_id) AND NOT EXISTS(SELECT 1 FROM auth_passkeys p WHERE p.user_id=x.user_id)
  AND NOT EXISTS(SELECT 1 FROM tenant_identities i WHERE i.tenant_id=x.tenant_id AND i.user_id=x.user_id))
 FROM tenant_members x WHERE x.tenant_id=$1 AND x.removed_at IS NULL`, int64(id)).Scan(&f.Owners, &f.Members, &f.NoFactor)
	if err != nil {
		return f, err
	}
	// Only servers that are the tenant's alone: shared ones are the
	// platform's to look after.
	rows, err := m.DB.Query(ctx, `SELECT e.name,a.last_seen>now()-CASE WHEN a.mode='async' THEN make_interval(secs => a.checkin_seconds*2+60) ELSE interval '2 minutes' END,
 EXISTS(SELECT 1 FROM backup_policies p JOIN backup_runs b ON b.policy_id=p.id WHERE p.environment_id=e.id AND b.status IN ('succeeded','partial') AND b.started_at>now()-interval '7 days')
 FROM tenant_nodes n JOIN environments e ON e.id=n.environment_id LEFT JOIN agents a ON a.id=e.id AND NOT a.revoked
 WHERE n.tenant_id=$1 AND n.mode='dedicated' ORDER BY lower(e.name) LIMIT 200`, int64(id))
	if err != nil {
		return f, err
	}
	for rows.Next() {
		var name string
		var up *bool
		var fresh bool
		if err = rows.Scan(&name, &up, &fresh); err != nil {
			rows.Close()
			return f, err
		}
		if up != nil && !*up {
			f.Offline = append(f.Offline, name)
		}
		if !fresh {
			f.NoBackup = append(f.NoBackup, name)
		}
	}
	rows.Close()
	if err = rows.Err(); err != nil {
		return f, err
	}
	err = m.DB.QueryRow(ctx, `SELECT (SELECT count(*) FROM flow_runs f JOIN jobs j ON j.id=f.job_id WHERE f.tenant_id=$1 AND NOT f.test AND j.created_at>now()-interval '1 day' AND j.state IN ('succeeded','failed')),
 (SELECT count(*) FROM flow_runs f JOIN jobs j ON j.id=f.job_id WHERE f.tenant_id=$1 AND NOT f.test AND j.created_at>now()-interval '1 day' AND j.state='failed'),
 (SELECT count(*) FROM uptime_state s JOIN uptime_monitors u ON u.id=s.monitor_id WHERE u.tenant_id=$1 AND u.active AND s.status='down'),
 (SELECT count(*) FROM incidents WHERE tenant_id=$1 AND merged_into IS NULL AND resolved_at IS NULL),
 (SELECT count(*) FROM tenant_domains WHERE tenant_id=$1 AND removed_at IS NULL AND recheck_failed_since IS NOT NULL),
 COALESCE((SELECT status FROM tenant_billing_links WHERE tenant_id=$1),'')`, int64(id)).Scan(&f.Runs, &f.Failed, &f.Down, &f.Incidents, &f.Domains, &f.Billing)
	if err != nil {
		return f, err
	}
	q, err := m.quota(ctx, id)
	if err != nil {
		return f, err
	}
	f.Meters = q.Usage
	return f, nil
}

// checkHealth works a tenant's health out now and keeps it.
func (m *Module) checkHealth(ctx context.Context, id tenant.ID) (Health, error) {
	f, err := m.healthFacts(ctx, id)
	if err != nil {
		return Health{}, err
	}
	h := f.score()
	b, err := json.Marshal(h.Findings)
	if err != nil {
		return h, err
	}
	err = m.DB.QueryRow(ctx, `INSERT INTO tenant_health(tenant_id,score,findings,checked_at) VALUES($1,$2,$3,now()) ON CONFLICT(tenant_id) DO UPDATE SET score=$2,findings=$3,checked_at=now() RETURNING checked_at`, int64(id), h.Score, b).Scan(&h.CheckedAt)
	return h, err
}

// HealthOnce works out the health of tenants whose last is an hour old.
func (m *Module) HealthOnce(ctx context.Context) error {
	rows, err := m.DB.Query(ctx, `SELECT t.id FROM tenants t LEFT JOIN tenant_health h ON h.tenant_id=t.id WHERE t.id<>1 AND t.status IN ('active','suspended') AND (h.checked_at IS NULL OR h.checked_at<=now()-make_interval(secs=>$1)) ORDER BY h.checked_at NULLS FIRST LIMIT 1000`, healthEvery.Seconds())
	if err != nil {
		return err
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[int64])
	if err != nil {
		return err
	}
	for _, id := range ids {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if _, err := m.checkHealth(ctx, tenant.ID(id)); err != nil {
			slog.WarnContext(ctx, "Tenancy: a tenant's health was not worked out", "tenant", id, "error", err)
		}
	}
	return nil
}

// TenantHealth answers the kept health, worked out now when there is none
// or when ?now=1 asks for it.
func (m *Module) TenantHealth(w http.ResponseWriter, r *http.Request) {
	id, ok := m.staffData(w, r)
	if !ok {
		return
	}
	ctx := tenant.AsPlatform(r.Context())
	var h Health
	var raw []byte
	var closed bool
	if err := m.DB.QueryRow(ctx, `SELECT status='archived' FROM tenants WHERE id=$1`, int64(id)).Scan(&closed); err != nil || closed {
		platform.Error(w, 409, "An archived tenant has no health")
		return
	}
	err := m.DB.QueryRow(ctx, `SELECT score,findings,checked_at FROM tenant_health WHERE tenant_id=$1`, int64(id)).Scan(&h.Score, &raw, &h.CheckedAt)
	if err == nil {
		err = json.Unmarshal(raw, &h.Findings)
	}
	if errors.Is(err, pgx.ErrNoRows) || err == nil && (time.Since(h.CheckedAt) > 2*healthEvery || r.URL.Query().Get("now") == "1") {
		h, err = m.checkHealth(ctx, id)
	}
	if err != nil {
		platform.Error(w, 500, "Could not work out the tenant's health")
		return
	}
	platform.JSON(w, 200, h)
}
