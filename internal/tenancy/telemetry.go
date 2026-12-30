package tenancy

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
)

// A tenant's logs and metrics (docs/TENANTS.md, "Logs and Metrics You
// Keep"): how much it may send, how long they are kept, and exporting or
// deleting them. Observe holds the data and calls TelemetryPolicies and
// AddTelemetryUse; this file holds what each tenant chose and its use.

const telemetryTables = `
CREATE TABLE IF NOT EXISTS tenant_telemetry(
 tenant_id bigint PRIMARY KEY REFERENCES tenants(id) ON DELETE CASCADE CHECK(tenant_id<>1),
 log_days integer CHECK(log_days BETWEEN 1 AND 3650),
 metric_days integer CHECK(metric_days BETWEEN 1 AND 3650),
 version integer NOT NULL DEFAULT 1,
 updated_by text NOT NULL DEFAULT '',
 updated_at timestamptz NOT NULL DEFAULT now()
);
CREATE TABLE IF NOT EXISTS tenant_telemetry_usage(
 tenant_id bigint NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
 day date NOT NULL,
 log_bytes bigint NOT NULL DEFAULT 0,
 log_dropped bigint NOT NULL DEFAULT 0,
 series bigint NOT NULL DEFAULT 0,
 series_refused bigint NOT NULL DEFAULT 0,
 PRIMARY KEY(tenant_id,day)
);
CREATE INDEX IF NOT EXISTS tenant_telemetry_usage_day ON tenant_telemetry_usage(day);`

// today is the current day in UTC.
const today = `(now() AT TIME ZONE 'UTC')::date`

// TelemetryPolicy is what one tenant's telemetry is held to.
type TelemetryPolicy struct {
	LogBytesPerDay, Series *int64
	// LogDays and MetricDays are the shorter of what the tenant chose and
	// what its plan allows, 0 for as long as the platform keeps its own.
	LogDays, MetricDays int
}

func shorter(own *int, most *int64) int {
	switch {
	case own == nil && most == nil:
		return 0
	case own == nil || most != nil && *most < int64(*own):
		return int(min(*most, 3650))
	}
	return *own
}

// TelemetryPolicies are the policies of every tenant that is not archived.
func (m *Module) TelemetryPolicies(ctx context.Context) (map[tenant.ID]TelemetryPolicy, error) {
	ctx = tenant.AsPlatform(ctx)
	rows, err := m.DB.Query(ctx, `SELECT t.id,wmi_quota_limit(t.id,'log_ingest','hard'),wmi_quota_limit(t.id,'metric_series','hard'),
 wmi_quota_limit(t.id,'log_retention','hard'),wmi_quota_limit(t.id,'metric_retention','hard'),x.log_days,x.metric_days
 FROM tenants t LEFT JOIN tenant_telemetry x ON x.tenant_id=t.id WHERE t.id<>1 AND t.status<>'archived'`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[tenant.ID]TelemetryPolicy{}
	for rows.Next() {
		var id int64
		var p TelemetryPolicy
		var logMost, metricMost *int64
		var logOwn, metricOwn *int
		if err := rows.Scan(&id, &p.LogBytesPerDay, &p.Series, &logMost, &metricMost, &logOwn, &metricOwn); err != nil {
			return nil, err
		}
		p.LogDays, p.MetricDays = shorter(logOwn, logMost), shorter(metricOwn, metricMost)
		out[tenant.ID(id)] = p
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	// A reseller and its customers share its limits.
	shared, err := m.sharing(ctx)
	if err != nil {
		return nil, err
	}
	for _, id := range shared {
		p, ok := out[id]
		if !ok {
			continue
		}
		if p.LogBytesPerDay, err = hardLimit(ctx, m.DB, id, "log_ingest"); err != nil {
			return nil, err
		}
		if p.Series, err = hardLimit(ctx, m.DB, id, "metric_series"); err != nil {
			return nil, err
		}
		out[id] = p
	}
	return out, nil
}

// TelemetryUse is what one Core took in for a tenant since it last told;
// Series is -1 when it did not count them.
type TelemetryUse struct {
	Tenant                tenant.ID
	Day                   time.Time
	LogBytes, LogDropped  int64
	Series, SeriesRefused int64
}

// AddTelemetryUse adds use to each tenant's day and returns the day's log
// bytes, from every Core.
func (m *Module) AddTelemetryUse(ctx context.Context, use []TelemetryUse) (map[tenant.ID]int64, error) {
	ctx = tenant.AsPlatform(ctx)
	out := map[tenant.ID]int64{}
	batch := &pgx.Batch{}
	for _, u := range use {
		batch.Queue(`INSERT INTO tenant_telemetry_usage AS x(tenant_id,day,log_bytes,log_dropped,series,series_refused) SELECT id,$2,$3,$4,GREATEST($5,0),$6 FROM tenants WHERE id=$1
 ON CONFLICT(tenant_id,day) DO UPDATE SET log_bytes=x.log_bytes+$3,log_dropped=x.log_dropped+$4,series=CASE WHEN $5<0 THEN x.series ELSE $5 END,series_refused=x.series_refused+$6
 RETURNING log_bytes`, int64(u.Tenant), u.Day, u.LogBytes, u.LogDropped, u.Series, u.SeriesRefused).QueryRow(func(row pgx.Row) error {
			var n int64
			err := row.Scan(&n)
			if errors.Is(err, pgx.ErrNoRows) {
				return nil
			}
			out[u.Tenant] = n
			return err
		})
	}
	return out, m.DB.SendBatch(ctx, batch).Close()
}

// TelemetryStore is Observe's store.
type TelemetryStore interface {
	// Describe says whether the store is Core's own (only there can a
	// tenant's data be told apart), how long the platform keeps logs and
	// metrics, and the tenant's metrics with most series.
	Describe(ctx context.Context, t tenant.ID) (own bool, logDays, metricDays int, top []MetricSeries, err error)
	Delete(ctx context.Context, t tenant.ID, d TelemetryDelete) (lines int64, err error)
}

// MetricSeries is a metric's name with its number of series.
type MetricSeries struct {
	Metric string `json:"metric"`
	Series int64  `json:"series"`
}

// TelemetryDelete chooses what to delete.
type TelemetryDelete struct {
	Logs, Metrics     bool
	Server, Container string
	Before            time.Time
	// Forget also removes the names of what was measured, for erasure.
	Forget bool
}

// TelemetryDays is one signal's retention.
type TelemetryDays struct {
	// Own is what the tenant chose, null for as long as it may.
	Own *int `json:"own"`
	// Most is the longest the plan and the platform allow, Kept what holds.
	Most int `json:"most"`
	Kept int `json:"kept"`
}

// TenantTelemetry is the Logs and Metrics panel of the Usage page.
type TenantTelemetry struct {
	// Available is false while the platform keeps no logs and metrics where
	// a tenant's can be told apart.
	Available bool          `json:"available"`
	Logs      TelemetryDays `json:"logs"`
	Metrics   TelemetryDays `json:"metrics"`
	// Today's intake, and what a limit kept out.
	LogBytes      int64          `json:"logBytes"`
	LogLimit      *int64         `json:"logLimit"`
	LogDropped    int64          `json:"logDropped"`
	Series        int64          `json:"series"`
	SeriesLimit   *int64         `json:"seriesLimit"`
	SeriesRefused int64          `json:"seriesRefused"`
	Top           []MetricSeries `json:"top"`
	Version       int            `json:"version"`
}

func (m *Module) telemetry(ctx context.Context, t tenant.ID) (TenantTelemetry, error) {
	out := TenantTelemetry{Top: []MetricSeries{}}
	if m.Telemetry == nil {
		return out, nil
	}
	own, logDays, metricDays, top, err := m.Telemetry.Describe(tenant.AsPlatform(ctx), t)
	if err != nil {
		return out, err
	}
	out.Available, out.Top = own, top
	var logMost, metricMost *int64
	err = m.DB.QueryRow(ctx, `SELECT wmi_quota_limit(t.id,'log_ingest','hard'),wmi_quota_limit(t.id,'metric_series','hard'),wmi_quota_limit(t.id,'log_retention','hard'),wmi_quota_limit(t.id,'metric_retention','hard'),
 x.log_days,x.metric_days,COALESCE(x.version,0),COALESCE(u.log_bytes,0),COALESCE(u.log_dropped,0),COALESCE(u.series,0),COALESCE(u.series_refused,0)
 FROM tenants t LEFT JOIN tenant_telemetry x ON x.tenant_id=t.id LEFT JOIN tenant_telemetry_usage u ON u.tenant_id=t.id AND u.day=`+today+` WHERE t.id=$1`, int64(t)).
		Scan(&out.LogLimit, &out.SeriesLimit, &logMost, &metricMost, &out.Logs.Own, &out.Metrics.Own, &out.Version, &out.LogBytes, &out.LogDropped, &out.Series, &out.SeriesRefused)
	if err != nil {
		return out, err
	}
	for _, x := range []struct {
		d    *TelemetryDays
		keep int
		most *int64
	}{{&out.Logs, logDays, logMost}, {&out.Metrics, metricDays, metricMost}} {
		x.d.Most = x.keep
		if x.most != nil && int(*x.most) < x.keep {
			x.d.Most = int(*x.most)
		}
		x.d.Kept = x.d.Most
		if x.d.Own != nil && *x.d.Own < x.d.Kept {
			x.d.Kept = *x.d.Own
		}
	}
	return out, nil
}

// GetTelemetry shows it to who may read the usage.
func (m *Module) GetTelemetry(w http.ResponseWriter, r *http.Request) {
	a, ok := inTenant(w, r)
	if !ok {
		return
	}
	m.showTelemetry(w, r, a.Tenant)
}

func (m *Module) showTelemetry(w http.ResponseWriter, r *http.Request, t tenant.ID) {
	out, err := m.telemetry(r.Context(), t)
	if err != nil {
		platform.Error(w, 500, "Could not load your logs' and metrics' settings")
		return
	}
	platform.JSON(w, 200, out)
}

// TelemetryInput is what an Owner or Admin chooses: days, or null for as
// long as the plan allows.
type TelemetryInput struct {
	LogDays    *int `json:"logDays"`
	MetricDays *int `json:"metricDays"`
	Version    int  `json:"version"`
}

// TelemetryDeleteInput says what to delete.
type TelemetryDeleteInput struct {
	Logs      bool   `json:"logs"`
	Metrics   bool   `json:"metrics"`
	Server    string `json:"server"`
	Container string `json:"container"`
	// OlderThanDays keeps the newest days; 0 deletes everything.
	OlderThanDays int    `json:"olderThanDays"`
	Confirm       string `json:"confirm"`
}

// PutTelemetry saves how long the tenant keeps its logs and metrics.
func (m *Module) PutTelemetry(w http.ResponseWriter, r *http.Request) {
	a, ok := managing(w, r)
	if !ok || !m.stepUp(w, r, true) {
		return
	}
	var in TelemetryInput
	if !platform.Decode(w, r, &in) {
		return
	}
	for _, d := range []*int{in.LogDays, in.MetricDays} {
		if d != nil && (*d < 1 || *d > 3650) {
			platform.Error(w, 400, "Keep logs and metrics for 1 to 3650 days")
			return
		}
	}
	ctx := r.Context()
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		platform.Error(w, 503, "Database unavailable")
		return
	}
	defer tx.Rollback(ctx)
	by := platform.CurrentUser(r).Username
	sql := `UPDATE tenant_telemetry SET log_days=$2,metric_days=$3,updated_by=$4,updated_at=now(),version=version+1 WHERE tenant_id=$1 AND version=$5`
	if in.Version == 0 {
		sql = `INSERT INTO tenant_telemetry(tenant_id,log_days,metric_days,updated_by) SELECT $1,$2,$3,$4 WHERE $5=0 ON CONFLICT DO NOTHING`
	}
	tag, err := tx.Exec(ctx, sql, int64(a.Tenant), in.LogDays, in.MetricDays, by, in.Version)
	if err == nil && tag.RowsAffected() == 0 {
		platform.Error(w, 409, "Someone else changed this; reload and try again")
		return
	}
	if err == nil {
		err = entry(ctx, tx, a.Tenant, platform.Entry(r, "tenancy.telemetry.retention", a.Slug, "success", map[string]any{"logDays": in.LogDays, "metricDays": in.MetricDays}))
	}
	if err == nil {
		err = tx.Commit(ctx)
	}
	if err != nil {
		platform.Error(w, 500, "Could not save")
		return
	}
	m.showTelemetry(w, r, a.Tenant)
}

// DeleteTelemetry deletes the tenant's own logs or metrics for good.
func (m *Module) DeleteTelemetry(w http.ResponseWriter, r *http.Request) {
	a, ok := managing(w, r)
	if !ok || !m.stepUp(w, r, true) {
		return
	}
	var in TelemetryDeleteInput
	if !platform.Decode(w, r, &in) {
		return
	}
	if !in.Logs && !in.Metrics || in.OlderThanDays < 0 || in.OlderThanDays > 3650 || len(in.Container) > 255 || len(in.Server) > 36 {
		platform.Error(w, 400, "Choose logs, metrics or both, and 0 to 3650 days")
		return
	}
	if in.Confirm != a.Slug {
		platform.Error(w, 400, "Type "+a.Slug+" to confirm")
		return
	}
	if m.Telemetry == nil {
		platform.Error(w, 409, "Logs and metrics are not kept here")
		return
	}
	prefix := "t" + a.Tenant.String() + "-"
	d := TelemetryDelete{Logs: in.Logs, Metrics: in.Metrics, Server: in.Server}
	if c := strings.TrimPrefix(strings.TrimSpace(in.Container), prefix); c != "" {
		d.Container = prefix + c
	}
	if in.OlderThanDays > 0 {
		d.Before = time.Now().Add(-time.Duration(in.OlderThanDays) * 24 * time.Hour)
	}
	// A deletion that started is finished though the page is closed.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(tenant.AsPlatform(r.Context())), 10*time.Minute)
	defer cancel()
	lines, err := m.Telemetry.Delete(ctx, a.Tenant, d)
	m.audit(r, a.Tenant, "tenancy.telemetry.delete", a.Slug, err, map[string]any{"logs": in.Logs, "metrics": in.Metrics, "server": in.Server, "container": in.Container, "olderThanDays": in.OlderThanDays, "lines": strconv.FormatInt(lines, 10)})
	if err != nil {
		platform.Error(w, 500, "Not everything was deleted; try again")
		return
	}
	platform.JSON(w, 200, map[string]any{"lines": lines})
}

// ExportTelemetry downloads the tenant's own logs or metrics.
func (m *Module) ExportTelemetry(w http.ResponseWriter, r *http.Request) {
	if _, ok := inTenant(w, r); !ok {
		return
	}
	if m.TelemetryExport == nil {
		platform.Error(w, 409, "Logs and metrics are not kept here")
		return
	}
	m.TelemetryExport(w, r)
}

// FlowRunLimits are the most Flow runs a tenant may have running at once,
// for the tenants with such a limit (jobs.Module.TenantFlowRuns).
func (m *Module) FlowRunLimits(ctx context.Context) map[int64]int64 {
	out := map[int64]int64{}
	rows, err := m.DB.Query(tenant.AsPlatform(ctx), `SELECT id,most FROM (SELECT id,wmi_quota_limit(id,'flow_runs_at_once','hard') AS most FROM tenants WHERE id<>1 AND status<>'archived') q WHERE most IS NOT NULL`)
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var id, most int64
		if rows.Scan(&id, &most) == nil {
			out[id] = most
		}
	}
	rows.Close()
	shared, _ := m.sharing(ctx)
	for _, id := range shared {
		if most := HardLimit(ctx, m.DB, id, "flow_runs_at_once"); most != nil {
			out[int64(id)] = *most
		}
	}
	return out
}
