package pgstore

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/telemetry/model"
)

// WriteSpans stores spans and updates the trace summaries.
func (s *Store) WriteSpans(ctx context.Context, spans []model.Span) error {
	days := map[int64]bool{}
	rows := make([][]any, 0, len(spans))
	type summary struct {
		start, end        int64
		rootSvc, rootName string
		count, errors     int
		services          map[string]bool
		env, tenant       string
		day               int64
	}
	sums := map[string]*summary{}
	for _, sp := range spans {
		if sp.TraceID == "" || sp.SpanID == "" {
			continue
		}
		day := sp.Start / int64(24*time.Hour)
		days[day] = true
		js := func(v any) any {
			if v == nil {
				return nil
			}
			b, _ := json.Marshal(v)
			if string(b) == "null" || string(b) == "{}" || string(b) == "[]" {
				return nil
			}
			return b
		}
		env, tenant := sp.Labels.Get(model.Environment), sp.Labels.Get(model.Tenant)
		rows = append(rows, []any{sp.TraceID, sp.SpanID, sp.ParentSpanID, sp.Service, sp.Name, int16(sp.Kind), sp.Start, sp.Duration,
			int16(sp.Status), sp.StatusText, js(sp.Attrs), js(sp.Resource), js(sp.Events), js(sp.Links), env, tenant})
		k := sp.TraceID + fmt.Sprint(day)
		sm := sums[k]
		if sm == nil {
			sm = &summary{start: sp.Start, end: sp.Start + sp.Duration, services: map[string]bool{}, env: env, tenant: tenant, day: day}
			sums[k] = sm
		}
		if sp.Start < sm.start {
			sm.start = sp.Start
		}
		if e := sp.Start + sp.Duration; e > sm.end {
			sm.end = e
		}
		if sp.ParentSpanID == "" {
			sm.rootSvc, sm.rootName = sp.Service, sp.Name
		}
		sm.count++
		if sp.Status == 2 {
			sm.errors++
		}
		sm.services[sp.Service] = true
	}
	for d := range days {
		t := time.Unix(0, d*int64(24*time.Hour))
		if err := ensure(ctx, s.DB, spanParts, t, t); err != nil {
			return err
		}
		if err := ensure(ctx, s.DB, traceParts, t, t); err != nil {
			return err
		}
	}
	if _, err := s.DB.CopyFrom(ctx, pgx.Identifier{"obs_spans"}, []string{"trace_id", "span_id", "parent_span_id", "service", "name", "kind",
		"start_ns", "duration_ns", "status", "status_message", "attrs", "resource", "events", "links", "environment_id", "tenant"}, pgx.CopyFromRows(rows)); err != nil {
		return err
	}
	batch := &pgx.Batch{}
	for k, sm := range sums {
		traceID := k[:len(k)-len(fmt.Sprint(sm.day))]
		svcs := sortedKeys(sm.services)
		batch.Queue(`INSERT INTO obs_traces VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11)
			ON CONFLICT (trace_id, day) DO UPDATE SET start_ns=least(obs_traces.start_ns, excluded.start_ns), end_ns=greatest(obs_traces.end_ns, excluded.end_ns),
			root_service=CASE WHEN excluded.root_service<>'' THEN excluded.root_service ELSE obs_traces.root_service END,
			root_name=CASE WHEN excluded.root_service<>'' THEN excluded.root_name ELSE obs_traces.root_name END,
			spans=obs_traces.spans+excluded.spans, errors=obs_traces.errors+excluded.errors,
			services=ARRAY(SELECT DISTINCT unnest(obs_traces.services || excluded.services) ORDER BY 1)`,
			traceID, sm.day*86400000, sm.start, sm.end, sm.rootSvc, sm.rootName, sm.count, sm.errors, svcs, sm.env, sm.tenant)
	}
	if err := s.DB.SendBatch(ctx, batch).Close(); err != nil {
		return err
	}
	s.Stats.SpansWritten.Add(int64(len(rows)))
	return nil
}

// TraceScope limits trace reads (nil Environments with All false means
// instance-level only when Instance is set).
type TraceScope struct {
	All          bool
	Environments []string
	Instance     bool
}

func (sc TraceScope) clause(args *[]any, col string) string {
	if sc.All {
		return "true"
	}
	envs := append([]string(nil), sc.Environments...)
	if sc.Instance {
		envs = append(envs, "")
	}
	*args = append(*args, envs)
	return fmt.Sprintf("%s = ANY($%d)", col, len(*args))
}

// Trace returns the spans of one trace visible in scope.
func (s *Store) Trace(ctx context.Context, sc TraceScope, traceID string, from, to int64) ([]model.Span, error) {
	args := []any{strings.ToLower(traceID), from, to}
	q := `SELECT trace_id, span_id, parent_span_id, service, name, kind, start_ns, duration_ns, status, status_message, attrs, resource, events, links, environment_id
		FROM obs_spans WHERE trace_id=$1 AND start_ns BETWEEN $2 AND $3 AND ` + sc.clause(&args, "environment_id") + ` ORDER BY start_ns LIMIT 20000`
	rows, err := s.DB.Query(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []model.Span
	for rows.Next() {
		var sp model.Span
		var kind, status int16
		var attrs, res, events, links []byte
		var env string
		if err := rows.Scan(&sp.TraceID, &sp.SpanID, &sp.ParentSpanID, &sp.Service, &sp.Name, &kind, &sp.Start, &sp.Duration, &status, &sp.StatusText, &attrs, &res, &events, &links, &env); err != nil {
			return nil, err
		}
		if env != "" {
			sp.Labels = model.Labels{{Name: model.Environment, Value: env}}
		}
		sp.Kind, sp.Status = int(kind), int(status)
		_ = json.Unmarshal(attrs, &sp.Attrs)
		_ = json.Unmarshal(res, &sp.Resource)
		_ = json.Unmarshal(events, &sp.Events)
		_ = json.Unmarshal(links, &sp.Links)
		out = append(out, sp)
	}
	return out, rows.Err()
}

// TracesSpans returns the spans of several traces visible in scope, by trace
// ID, reading at most max spans in all.
func (s *Store) TracesSpans(ctx context.Context, sc TraceScope, traceIDs []string, from, to int64, max int) (map[string][]model.Span, error) {
	out := map[string][]model.Span{}
	if len(traceIDs) == 0 {
		return out, nil
	}
	args := []any{traceIDs, from, to}
	q := `SELECT trace_id, span_id, parent_span_id, service, name, kind, start_ns, duration_ns, status, status_message, attrs, resource, environment_id
		FROM obs_spans WHERE trace_id = ANY($1) AND start_ns BETWEEN $2 AND $3 AND ` + sc.clause(&args, "environment_id") + ` ORDER BY trace_id, start_ns LIMIT ` + fmt.Sprint(max)
	rows, err := s.DB.Query(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var sp model.Span
		var kind, status int16
		var attrs, res []byte
		var env string
		if err := rows.Scan(&sp.TraceID, &sp.SpanID, &sp.ParentSpanID, &sp.Service, &sp.Name, &kind, &sp.Start, &sp.Duration, &status, &sp.StatusText, &attrs, &res, &env); err != nil {
			return nil, err
		}
		if env != "" {
			sp.Labels = model.Labels{{Name: model.Environment, Value: env}}
		}
		sp.Kind, sp.Status = int(kind), int(status)
		_ = json.Unmarshal(attrs, &sp.Attrs)
		_ = json.Unmarshal(res, &sp.Resource)
		out[sp.TraceID] = append(out[sp.TraceID], sp)
	}
	return out, rows.Err()
}

// TraceSummary is one search result.
type TraceSummary struct {
	TraceID     string   `json:"traceId"`
	Start       int64    `json:"start"` // ns
	DurationNs  int64    `json:"durationNs"`
	RootService string   `json:"rootService"`
	RootName    string   `json:"rootName"`
	Spans       int      `json:"spans"`
	Errors      int      `json:"errors"`
	Services    []string `json:"services"`
}

// TraceSearch filters spans; attribute filters match span attributes,
// resource filters the resource's, and Environment the sending Server.
type TraceSearch struct {
	Service     string
	Name        string
	MinDuration time.Duration
	MaxDuration time.Duration
	ErrorsOnly  bool
	Attrs       map[string]string
	Resource    map[string]string
	Environment string
	From, To    int64 // ns
	Limit       int
}

// SearchTraces finds traces whose spans match the filters.
func (s *Store) SearchTraces(ctx context.Context, sc TraceScope, f TraceSearch) ([]TraceSummary, error) {
	if f.Limit <= 0 || f.Limit > 1000 {
		f.Limit = 100
	}
	// At most 24 hours per search on Postgres.
	if f.To-f.From > int64(24*time.Hour) {
		f.From = f.To - int64(24*time.Hour)
	}
	args := []any{f.From, f.To}
	where := []string{"start_ns BETWEEN $1 AND $2", sc.clause(&args, "environment_id")}
	add := func(cond string, v any) {
		args = append(args, v)
		where = append(where, fmt.Sprintf(cond, len(args)))
	}
	if f.Service != "" {
		add("service = $%d", f.Service)
	}
	if f.Name != "" {
		add("name = $%d", f.Name)
	}
	if f.MinDuration > 0 {
		add("duration_ns >= $%d", f.MinDuration.Nanoseconds())
	}
	if f.MaxDuration > 0 {
		add("duration_ns <= $%d", f.MaxDuration.Nanoseconds())
	}
	if f.ErrorsOnly {
		where = append(where, "status = 2")
	}
	if len(f.Attrs) > 0 {
		b, _ := json.Marshal(f.Attrs)
		add("attrs @> $%d", b)
	}
	if len(f.Resource) > 0 {
		b, _ := json.Marshal(f.Resource)
		add("resource @> $%d", b)
	}
	if f.Environment != "" {
		add("environment_id = $%d", f.Environment)
	}
	args = append(args, f.Limit)
	q := fmt.Sprintf(`SELECT t.trace_id, t.start_ns, t.end_ns - t.start_ns, t.root_service, t.root_name, t.spans, t.errors, t.services FROM obs_traces t
		WHERE t.day >= $1::bigint / 1000000 / 86400000 * 86400000 AND t.trace_id IN (SELECT DISTINCT trace_id FROM obs_spans WHERE %s LIMIT 10000)
		ORDER BY t.start_ns DESC LIMIT $%d`, strings.Join(where, " AND "), len(args))
	rows, err := s.DB.Query(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []TraceSummary
	seen := map[string]bool{}
	for rows.Next() {
		var t TraceSummary
		if err := rows.Scan(&t.TraceID, &t.Start, &t.DurationNs, &t.RootService, &t.RootName, &t.Spans, &t.Errors, &t.Services); err != nil {
			return nil, err
		}
		if seen[t.TraceID] {
			continue
		}
		seen[t.TraceID] = true
		out = append(out, t)
	}
	return out, rows.Err()
}

// Services lists services with spans in the range, for the Traces page.
func (s *Store) Services(ctx context.Context, sc TraceScope, from, to int64) ([]string, error) {
	args := []any{from, to}
	rows, err := s.DB.Query(ctx, `SELECT DISTINCT service FROM obs_spans WHERE start_ns BETWEEN $1 AND $2 AND `+sc.clause(&args, "environment_id")+` ORDER BY 1 LIMIT 1000`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var v string
		if err := rows.Scan(&v); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

// ServiceGraph computes client→server edges with request and error counts
// from parent/child spans in different services.
type Edge struct {
	Client   string  `json:"client"`
	Server   string  `json:"server"`
	Requests int64   `json:"requests"`
	Errors   int64   `json:"errors"`
	P95Ms    float64 `json:"p95Ms"`
}

// ServiceGraph returns the edges between services in the range.
func (s *Store) ServiceGraph(ctx context.Context, sc TraceScope, from, to int64) ([]Edge, error) {
	args := []any{from, to}
	scope := sc.clause(&args, "c.environment_id")
	rows, err := s.DB.Query(ctx, `SELECT p.service, c.service, count(*), count(*) FILTER (WHERE c.status=2),
		coalesce(percentile_cont(0.95) WITHIN GROUP (ORDER BY c.duration_ns) / 1e6, 0)
		FROM obs_spans c JOIN obs_spans p ON p.trace_id=c.trace_id AND p.span_id=c.parent_span_id
		WHERE c.start_ns BETWEEN $1 AND $2 AND p.start_ns BETWEEN $1 - 3600000000000 AND $2 AND p.service <> c.service AND `+scope+`
		GROUP BY 1, 2 ORDER BY 3 DESC LIMIT 500`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Edge
	for rows.Next() {
		var e Edge
		if err := rows.Scan(&e.Client, &e.Server, &e.Requests, &e.Errors, &e.P95Ms); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

func sortedKeys(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
