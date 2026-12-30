package observability

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"wemanageit/internal/platform"
	"wemanageit/internal/telemetry/model"
	"wemanageit/internal/telemetry/pgstore"
	"wemanageit/internal/telemetry/promql"
	"wemanageit/internal/telemetry/query"
)

// A tenant's own logs and metrics are limited, kept, exported and deleted
// apart from everyone else's (docs/TENANCY.md, "Logs and metrics per
// tenant"). Everything goes by the owner Core stamped on them.

// OwnerPolicy is what a tenant's telemetry is held to. Nil is no limit;
// zero days keep it as long as the platform keeps its own.
type OwnerPolicy struct {
	LogBytesPerDay, Series *int64
	LogDays, MetricDays    int
}

// OwnerUse is what one Core took in for a tenant since it last told.
type OwnerUse struct {
	Owner                string
	Day                  time.Time
	LogBytes, LogDropped int64
	SeriesRefused        int64
	// Series is how many are active now, -1 when they were not counted.
	Series int64
}

// Owners is where the tenants' policies are and their use is kept
// (internal/tenancy).
type Owners interface {
	TelemetryPolicies(ctx context.Context) (map[string]OwnerPolicy, error)
	// AddTelemetryUse adds to each tenant's day and returns the day's log
	// bytes so far, from every Core.
	AddTelemetryUse(ctx context.Context, use []OwnerUse) (map[string]int64, error)
}

type ownerIntake struct {
	mu       sync.Mutex
	policies map[string]OwnerPolicy
	day      time.Time
	// total is a tenant's log bytes today as last read, pending what this
	// Core has taken since.
	total, pending, dropped map[string]int64
}

func (o *ownerIntake) roll(day time.Time) {
	if !o.day.Equal(day) {
		o.day, o.total, o.pending, o.dropped = day, map[string]int64{}, map[string]int64{}, map[string]int64{}
	}
}

func lineBytes(l model.LogLine) int64 {
	n := len(l.Body)
	for k, v := range l.Attrs {
		n += len(k) + len(v)
	}
	return int64(n)
}

// admit keeps the lines of owner that fit its daily limit.
func (o *ownerIntake) admit(owner string, lines []model.LogLine, now time.Time) []model.LogLine {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.roll(now.UTC().Truncate(24 * time.Hour))
	most := o.policies[owner].LogBytesPerDay
	for i, l := range lines {
		if most != nil && o.total[owner]+o.pending[owner] >= *most {
			for _, x := range lines[i:] {
				o.dropped[owner] += lineBytes(x)
			}
			return lines[:i]
		}
		o.pending[owner] += lineBytes(l)
	}
	return lines
}

// SyncOwners tells the tenants' use and reads their policies; count also
// counts their active series.
func (m *Module) SyncOwners(ctx context.Context, count bool) error {
	policies, err := m.Owners.TelemetryPolicies(ctx)
	if err != nil {
		return err
	}
	var series map[string]int64
	if count {
		if series, err = m.Store.OwnerSeriesNow(ctx); err != nil {
			return err
		}
		most := map[string]int64{}
		for o, p := range policies {
			if p.Series != nil {
				most[o] = *p.Series
			}
		}
		defer m.Store.SetOwnerLimits(most, series)
	}
	refused := m.Store.TakeRefused()
	o := &m.owners
	o.mu.Lock()
	o.roll(time.Now().UTC().Truncate(24 * time.Hour))
	o.policies = policies
	use := []OwnerUse{}
	for owner := range policies {
		u := OwnerUse{Owner: owner, Day: o.day, LogBytes: o.pending[owner], LogDropped: o.dropped[owner], SeriesRefused: refused[owner], Series: -1}
		if n, ok := series[owner]; ok || count {
			u.Series = n
		}
		use = append(use, u)
	}
	o.mu.Unlock()
	totals, err := m.Owners.AddTelemetryUse(ctx, use)
	if err != nil {
		return err
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	for _, u := range use {
		if o.day.Equal(u.Day) {
			o.pending[u.Owner] -= u.LogBytes
			o.dropped[u.Owner] -= u.LogDropped
			o.total[u.Owner] = totals[u.Owner]
		}
	}
	return nil
}

// watchOwners keeps the tenants' limits and use current on every Core.
func (m *Module) watchOwners(ctx context.Context) {
	if m.Owners == nil {
		return
	}
	t := time.NewTicker(30 * time.Second)
	defer t.Stop()
	for i := 0; ; i++ {
		c, cancel := context.WithTimeout(ctx, 25*time.Second)
		if err := m.SyncOwners(c, i%10 == 0); err != nil && ctx.Err() == nil {
			slog.WarnContext(ctx, "Observe: tenants' telemetry limits were not read", "error", err)
		}
		cancel()
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// ExpireOwners deletes what tenants keep for less long than the platform.
func (m *Module) ExpireOwners(ctx context.Context) {
	if m.Owners == nil {
		return
	}
	policies, err := m.Owners.TelemetryPolicies(ctx)
	if err != nil {
		slog.WarnContext(ctx, "Observe: tenants' retention was not read", "error", err)
		return
	}
	ret, now := m.Current().StoreRetention(), time.Now()
	for owner, p := range policies {
		for _, x := range []struct {
			days int
			keep time.Duration
			what pgstore.Erase
		}{{p.LogDays, ret.Logs, pgstore.Erase{Logs: true}}, {p.MetricDays, ret.Hour, pgstore.Erase{Metrics: true}}} {
			d := time.Duration(x.days) * 24 * time.Hour
			if d <= 0 || d >= x.keep {
				continue
			}
			x.what.Before = now.Add(-d)
			if _, _, err := m.Store.DeleteOwner(ctx, owner, x.what); err != nil {
				slog.WarnContext(ctx, "Observe: a tenant's old telemetry was not deleted", "tenant", owner, "error", err)
			}
		}
	}
}

// OwnerStore is what a tenant's page says about the store.
type OwnerStore struct {
	// Here is false while Observe is off or keeps its data in an outside
	// engine, where a tenant's cannot be told apart.
	Here                bool
	LogDays, MetricDays int
	Top                 []pgstore.MetricCount
}

// OwnerStore describes the store for owner.
func (m *Module) OwnerStore(ctx context.Context, owner string) (OwnerStore, error) {
	ret := m.Current().Retention
	out := OwnerStore{Here: m.Current().Enabled && m.Engine != nil && m.Engine.OwnStore(), LogDays: ret.LogDays, MetricDays: ret.HourDays, Top: []pgstore.MetricCount{}}
	if !out.Here {
		return out, nil
	}
	var err error
	out.Top, err = m.Store.OwnerTopMetrics(ctx, owner, 5)
	return out, err
}

// DeleteOwner deletes a tenant's telemetry (pgstore.Store.DeleteOwner).
func (m *Module) DeleteOwner(ctx context.Context, owner string, e pgstore.Erase) (int64, int64, error) {
	return m.Store.DeleteOwner(ctx, owner, e)
}

const (
	exportMaxLines = 1_000_000
	exportMaxTime  = 10 * time.Minute
)

// TenantExport serves GET /api/tenant/telemetry/export: the tenant's own
// lines or samples of a time range as JSON lines; the tenancy module
// routes it. Its last line says whether it is complete, since a download
// that was cut off looks like a short one.
func (m *Module) TenantExport(w http.ResponseWriter, r *http.Request) {
	sc, ok := m.tenantScope(w, r)
	if !ok {
		return
	}
	q := r.URL.Query()
	signal := q.Get("signal")
	if signal != "logs" && signal != "metrics" {
		platform.Error(w, 400, "signal is logs or metrics")
		return
	}
	now := time.Now()
	from, err := ParseTime(q.Get("from"), now, false)
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	to, err := ParseTime(q.Get("to"), now, true)
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	if q.Get("from") == "" {
		from = to.Add(-time.Hour)
	}
	if !to.After(from) {
		platform.Error(w, 400, "The end of the range must be after its start")
		return
	}
	if !m.Current().Enabled || m.Engine == nil || !m.Engine.OwnStore() {
		platform.Error(w, 409, "Logs and metrics are not kept here")
		return
	}
	server, container := q.Get("server"), strings.TrimPrefix(q.Get("container"), "t"+sc.Owner+"-")
	if server != "" {
		if !slices.Contains(sc.Environments, server) {
			platform.Error(w, 404, "Server not found")
			return
		}
		sc.Environments = []string{server}
	}
	release, err := m.limiter.acquire(user(r).ID)
	if err != nil {
		platform.Error(w, 429, err.Error())
		return
	}
	defer release()
	ctx, cancel := context.WithTimeout(r.Context(), exportMaxTime)
	defer cancel()
	_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(exportMaxTime + time.Minute))
	w.Header().Set("Content-Type", "application/x-ndjson")
	w.Header().Set("Content-Disposition", `attachment; filename="`+signal+"-"+from.UTC().Format("20060102-1504")+"-"+to.UTC().Format("20060102-1504")+`.ndjson"`)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	var n int
	var complete bool
	if signal == "logs" {
		n, complete, err = m.exportLogs(ctx, enc, sc, container, from, to)
	} else {
		n, complete, err = m.exportMetrics(ctx, enc, sc, container, from, to)
	}
	if err != nil {
		slog.WarnContext(ctx, "A tenant's telemetry export failed", "error", clip(err.Error()))
	}
	_ = enc.Encode(map[string]any{"end": true, "complete": complete && err == nil, "records": n})
}

func (m *Module) exportLogs(ctx context.Context, enc *json.Encoder, sc promql.Scope, container string, from, to time.Time) (int, bool, error) {
	prefix, labels := "t"+sc.Owner+"-", map[string]string{}
	if container != "" {
		labels["container"] = prefix + container
	}
	n, cursor := 0, ""
	for {
		page, err := m.Engine.Logs(ctx, sc, query.LogQuery{Labels: labels, From: from, To: to, Limit: 1000, Cursor: cursor})
		if err != nil {
			return n, false, err
		}
		for _, l := range page.Lines {
			if l.Labels.Get(model.Owner) != sc.Owner {
				continue
			}
			if err := enc.Encode(map[string]any{"time": time.Unix(0, l.T).UTC(), "server": l.Labels.Get(model.Environment), "container": strings.TrimPrefix(l.Labels.Get("container"), prefix),
				"stream": l.Labels.Get("stream"), "severity": l.Severity, "body": l.Body}); err != nil {
				return n, false, err
			}
			n++
		}
		if page.Cursor == "" || page.Cursor == cursor || len(page.Lines) == 0 {
			return n, !page.Partial, nil
		}
		if n >= exportMaxLines {
			return n, false, nil
		}
		cursor = page.Cursor
	}
}

func (m *Module) exportMetrics(ctx context.Context, enc *json.Encoder, sc promql.Scope, container string, from, to time.Time) (int, bool, error) {
	names, err := m.Store.OwnerTopMetrics(ctx, sc.Owner, 100_000)
	if err != nil {
		return 0, false, err
	}
	ret, n := m.Current().StoreRetention(), 0
	for _, x := range names {
		ms := append(sc.Matchers(), promql.MustMatcher(promql.MatchEqual, model.MetricName, x.Metric))
		if container != "" {
			ms = append(ms, promql.MustMatcher(promql.MatchEqual, "name", "t"+sc.Owner+"-"+container))
		}
		series, err := m.Store.SelectWith(ctx, from.UnixMilli(), to.UnixMilli(), ms, ret, 0)
		if err != nil {
			return n, false, err
		}
		for _, s := range series {
			if s.Labels.Get(model.Owner) != sc.Owner || len(s.Samples) == 0 {
				continue
			}
			labels, points := map[string]string{}, make([][2]any, 0, len(s.Samples))
			for k, v := range s.Labels.Map() {
				if k != model.MetricName && (!model.Reserved(k) || k == model.Environment) {
					labels[k] = v
				}
			}
			for _, p := range s.Samples {
				// JSON has no NaN or infinity: those go as text.
				points = append(points, [2]any{p.T, json.RawMessage(sampleText(p.V))})
			}
			if err := enc.Encode(map[string]any{"metric": x.Metric, "labels": labels, "points": points}); err != nil {
				return n, false, err
			}
			n++
		}
	}
	return n, true, nil
}

func sampleText(v float64) string {
	s := strconv.FormatFloat(v, 'g', -1, 64)
	if v != v || strings.HasSuffix(s, "Inf") {
		return `"` + s + `"`
	}
	return s
}
