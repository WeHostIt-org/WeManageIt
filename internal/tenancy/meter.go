package tenancy

import (
	"context"
	"fmt"
	"log/slog"
	"strconv"
	"time"

	"wemanageit/internal/platform/tenant"
)

// The usage meter (phase TN4) runs on the active Core every 15 minutes:
// it records each tenant's usage of the day (tenant_usage_daily), tells
// tenant owners and platform staff when a tenant reaches a warning level or
// a limit, and keeps 400 days of history. It stores counts only, never
// names or contents. Each count is one grouped scan per kind with a time
// limit, so no tenant's size makes the round longer for the others than
// the scan of the table itself; an installation without tenants does
// nothing.

// MeterEvery is how often the meter runs.
const MeterEvery = 15 * time.Minute

// usageRetention is how long daily usage is kept.
const usageRetention = 400

// RunUsage meters usage until ctx ends.
func (m *Module) RunUsage(ctx context.Context) {
	t := time.NewTimer(time.Minute)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		if err := m.MeterOnce(ctx, time.Now()); err != nil && ctx.Err() == nil {
			slog.WarnContext(ctx, "Tenancy: usage was not recorded this round", "error", err)
		}
		// Automatic suspension for billing (TN7), off by default.
		if err := m.BillingOnce(ctx, time.Now()); err != nil && ctx.Err() == nil {
			slog.WarnContext(ctx, "Tenancy: billing was not checked this round", "error", err)
		}
		// Outbound billing webhooks (webhooks.go): a closed month's usage,
		// and events still waiting.
		if err := m.QueuePeriods(ctx, time.Now()); err != nil && ctx.Err() == nil {
			slog.WarnContext(ctx, "Tenancy: the usage period was not queued for the billing webhook this round", "error", err)
		}
		if err := m.DeliverEvents(ctx, time.Now()); err != nil && ctx.Err() == nil {
			slog.WarnContext(ctx, "Tenancy: billing webhook events were not sent this round", "error", err)
		}
		// Verified tenant domains are checked again once a day
		// (domaincheck.go).
		if err := m.RecheckDomains(ctx, time.Now()); err != nil && ctx.Err() == nil {
			slog.WarnContext(ctx, "Tenancy: tenant domains were not checked again this round", "error", err)
		}
		// The email domains that lead to tenants' own providers
		// (emaildomains.go).
		if err := m.RecheckEmailDomains(ctx, time.Now()); err != nil && ctx.Err() == nil {
			slog.WarnContext(ctx, "Tenancy: tenant email domains were not checked again this round", "error", err)
		}
		// Each tenant's health (health.go), copies of tenants' data that
		// expired (exports.go) and erasures whose Core stopped (erase.go).
		if err := m.HealthOnce(ctx); err != nil && ctx.Err() == nil {
			slog.WarnContext(ctx, "Tenancy: tenants' health was not worked out this round", "error", err)
		}
		if err := sweepExports(ctx, m.DB); err != nil && ctx.Err() == nil {
			slog.WarnContext(ctx, "Tenancy: expired copies were not deleted this round", "error", err)
		}
		if err := m.resumeErasures(ctx); err != nil && ctx.Err() == nil {
			slog.WarnContext(ctx, "Tenancy: unfinished erasures were not taken up this round", "error", err)
		}
		// Archived tenants' containers stay stopped (archive.go).
		if _, err := m.StopArchivedWork(ctx, 0); err != nil && ctx.Err() == nil {
			slog.WarnContext(ctx, "Tenancy: archived tenants' work was not checked this round", "error", err)
		}
		t.Reset(MeterEvery)
	}
}

// MeterOnce records one round of usage at now.
func (m *Module) MeterOnce(ctx context.Context, now time.Time) error {
	var any bool
	if err := m.DB.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM tenants WHERE id<>1 AND status<>'archived')`).Scan(&any); err != nil {
		return err
	}
	if !any {
		return nil
	}
	used, failed, err := m.groupUsage(ctx)
	if err != nil {
		return err
	}
	if len(failed) > 0 {
		slog.WarnContext(ctx, "Tenancy: some usage could not be counted this round", "kinds", failed)
	}
	day := now.UTC().Truncate(24 * time.Hour)
	if err := m.recordDay(ctx, day, used, failed); err != nil {
		return err
	}
	if err := m.recordFlowRuns(ctx, day); err != nil {
		slog.WarnContext(ctx, "Tenancy: Flow runs were not recorded this round", "error", err)
	}
	if err := m.notices(ctx, used, failed); err != nil {
		slog.WarnContext(ctx, "Tenancy: quota notices were not sent this round", "error", err)
	}
	return m.prune(ctx, day)
}

// recordDay keeps each tenant's highest use of the day for every kind but
// Flow runs (recorded per day by recordFlowRuns) and the API rate.
func (m *Module) recordDay(ctx context.Context, day time.Time, used map[tenant.ID]map[string]int64, failed []string) error {
	var ids []int64
	var kinds []string
	var values []int64
	skip := map[string]bool{"flow_runs": true, "api_requests": true}
	for _, k := range failed {
		skip[k] = true
	}
	open, err := m.openTenants(ctx)
	if err != nil {
		return err
	}
	for _, id := range open {
		for _, k := range Kinds {
			if skip[k.Key] || k.Group == "" || !m.has(k.Key) {
				continue
			}
			ids = append(ids, int64(id))
			kinds = append(kinds, k.Key)
			values = append(values, used[id][k.Key])
		}
	}
	if len(ids) == 0 {
		return nil
	}
	_, err = m.DB.Exec(ctx, `INSERT INTO tenant_usage_daily(tenant_id,day,kind,value)
 SELECT u.t,$1,u.k,u.v FROM unnest($2::bigint[],$3::text[],$4::bigint[]) AS u(t,k,v) JOIN tenants x ON x.id=u.t
 ON CONFLICT(tenant_id,day,kind) DO UPDATE SET value=GREATEST(tenant_usage_daily.value,EXCLUDED.value),updated_at=now()`, day, ids, kinds, values)
	return err
}

// recordFlowRuns records the Flow runs started on each of the last two
// days, keeping the higher figure, so runs execution retention removes
// later still count towards their month.
func (m *Module) recordFlowRuns(ctx context.Context, day time.Time) error {
	if !m.has("flow_runs") {
		return nil
	}
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `SET LOCAL statement_timeout='15s'`); err != nil {
		return err
	}
	if _, err = tx.Exec(ctx, `INSERT INTO tenant_usage_daily(tenant_id,day,kind,value)
 SELECT r.tenant_id,(r.created_at AT TIME ZONE 'UTC')::date,'flow_runs',count(*) FROM jobs r
 WHERE r.kind='flow.run' AND r.tenant_id<>1 AND r.created_at>=($1::date - 1)::timestamp AT TIME ZONE 'UTC' GROUP BY 1,2
 ON CONFLICT(tenant_id,day,kind) DO UPDATE SET value=GREATEST(tenant_usage_daily.value,EXCLUDED.value),updated_at=now()`, day); err != nil {
		return err
	}
	// The bytes of logs taken in on each of the last two days, so a day's
	// last minutes count too.
	if m.has("log_ingest") {
		if _, err = tx.Exec(ctx, `INSERT INTO tenant_usage_daily(tenant_id,day,kind,value) SELECT tenant_id,day,'log_ingest',log_bytes FROM tenant_telemetry_usage WHERE day>=$1::date-1
 ON CONFLICT(tenant_id,day,kind) DO UPDATE SET value=GREATEST(tenant_usage_daily.value,EXCLUDED.value),updated_at=now()`, day); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}

func (m *Module) openTenants(ctx context.Context) ([]tenant.ID, error) {
	rows, err := m.DB.Query(ctx, `SELECT id FROM tenants WHERE id<>1 AND status<>'archived' ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []tenant.ID
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, tenant.ID(id))
	}
	return out, rows.Err()
}

// level is near at a warning level, at at a limit, ok otherwise.
func level(used int64, l Limit) string {
	switch {
	case l.Hard != nil && used >= *l.Hard:
		return "at"
	case l.Soft != nil && used >= *l.Soft:
		return "near"
	}
	return "ok"
}

var levelRank = map[string]int{"ok": 0, "near": 1, "at": 2}

// notices tells a tenant's Owners (in their tenant inbox) and platform
// staff (an alert of type tenant_quota) when the tenant's use of a kind
// rises to a warning level or a limit. Each rise is told once; a kind
// that falls back is told again when it next rises.
func (m *Module) notices(ctx context.Context, used map[tenant.ID]map[string]int64, failed []string) error {
	all, err := m.allLimits(ctx)
	if err != nil {
		return err
	}
	if used, err = m.withCustomers(ctx, used); err != nil {
		return err
	}
	states := map[string]string{}
	rows, err := m.DB.Query(ctx, `SELECT tenant_id,kind,level FROM tenant_quota_states`)
	if err != nil {
		return err
	}
	for rows.Next() {
		var id int64
		var kind, lv string
		if rows.Scan(&id, &kind, &lv) == nil {
			states[strconv.FormatInt(id, 10)+"/"+kind] = lv
		}
	}
	rows.Close()
	skip := map[string]bool{"api_requests": true}
	for _, k := range failed {
		skip[k] = true
	}
	for _, t := range all {
		for _, k := range Kinds {
			if skip[k.Key] || !m.has(k.Key) || k.unmetered() || k.Period == "now" {
				continue
			}
			key := t.id.String() + "/" + k.Key
			before, known := states[key]
			now := level(used[t.id][k.Key], t.limits[k.Key])
			if (!known && now == "ok") || before == now {
				continue
			}
			// Only the round that changes the level tells: another Core
			// metering at the same moment (a leader handover) finds it
			// recorded and stays silent.
			tag, err := m.DB.Exec(ctx, `INSERT INTO tenant_quota_states(tenant_id,kind,level) SELECT $1,$2,$3 WHERE EXISTS(SELECT 1 FROM tenants WHERE id=$1)
 ON CONFLICT(tenant_id,kind) DO UPDATE SET level=EXCLUDED.level,changed_at=now() WHERE tenant_quota_states.level<>EXCLUDED.level`, int64(t.id), k.Key, now)
			if err != nil {
				return err
			}
			if tag.RowsAffected() == 1 && levelRank[now] > levelRank[before] {
				m.tell(ctx, t, k, now, used[t.id][k.Key])
			}
		}
	}
	return nil
}

// tell sends one rise: to the tenant's active Owners, in the tenant's own
// inbox, and to platform staff as an alert.
func (m *Module) tell(ctx context.Context, t tenantLimits, k Kind, lv string, used int64) {
	l := t.limits[k.Key]
	title := "Usage Near Limit: " + k.Label
	body := fmt.Sprintf("%s is at %s. The warning level is %s.", k.Label, amount(k, used), amount(k, val(l.Soft)))
	severity := "warning"
	if lv == "at" {
		title = "Limit Reached: " + k.Label
		body = fmt.Sprintf("%s is at %s; the limit is %s. ", k.Label, amount(k, used), amount(k, val(l.Hard)))
		if k.Enforced {
			body += "New ones are refused until some are removed or the limit is raised. Nothing was removed or stopped."
		} else if k.Refuses != "" {
			body += k.Refuses + " Nothing else was removed or stopped."
		} else {
			body += "Nothing was removed or stopped."
		}
		severity = "critical"
	}
	_, err := m.DB.Exec(ctx, `INSERT INTO user_notifications(user_id,event_id,event,title,body,link,severity,context,tenant_id)
 SELECT x.user_id,0,'event',$2,$3,'/tenant/usage',$4,'Usage',$1 FROM tenant_members x JOIN users u ON u.id=x.user_id
 WHERE x.tenant_id=$1 AND x.removed_at IS NULL AND x.role='owner' AND u.status='active'`, int64(t.id), title, body, severity)
	if err != nil {
		slog.WarnContext(ctx, "Tenancy: tenant owners were not told about their usage", "tenant", int64(t.id), "error", err)
	}
	if m.Notify != nil {
		msg := fmt.Sprintf("Tenant %s (%s): %s", t.name, t.slug, body)
		if err := m.Notify(ctx, "tenant-quota:"+t.id.String()+":"+k.Key, severity, title, msg, map[string]string{
			"tenantId": t.id.String(), "tenant": t.slug, "kind": k.Key, "used": strconv.FormatInt(used, 10), "level": lv}); err != nil {
			slog.WarnContext(ctx, "Tenancy: platform staff were not told about a tenant's usage", "tenant", int64(t.id), "error", err)
		}
	}
}

func val(p *int64) int64 {
	if p == nil {
		return 0
	}
	return *p
}

// amount writes a figure with its unit.
func amount(k Kind, v int64) string {
	switch k.Unit {
	case "bytes":
		const unit = 1024
		if v < unit {
			return strconv.FormatInt(v, 10) + " B"
		}
		div, exp := int64(unit), 0
		for n := v / unit; n >= unit && exp < 4; n /= unit {
			div *= unit
			exp++
		}
		return fmt.Sprintf("%.1f %ciB", float64(v)/float64(div), "KMGTP"[exp])
	case "tokens":
		return strconv.FormatInt(v, 10) + " tokens"
	case "days":
		return strconv.FormatInt(v, 10) + " days"
	}
	return strconv.FormatInt(v, 10)
}

// prune removes daily usage older than usageRetention days, in batches.
func (m *Module) prune(ctx context.Context, day time.Time) error {
	cutoff := day.AddDate(0, 0, -usageRetention)
	if _, err := m.DB.Exec(ctx, `DELETE FROM tenant_telemetry_usage WHERE day<$1`, cutoff); err != nil {
		return err
	}
	for i := 0; i < 20; i++ {
		tag, err := m.DB.Exec(ctx, `DELETE FROM tenant_usage_daily WHERE ctid IN (SELECT ctid FROM tenant_usage_daily WHERE day<$1 LIMIT 5000)`, cutoff)
		if err != nil {
			return err
		}
		if tag.RowsAffected() < 5000 {
			return nil
		}
	}
	return nil
}
