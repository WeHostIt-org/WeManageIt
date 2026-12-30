package query

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"wemanageit/internal/telemetry/logql"
	"wemanageit/internal/telemetry/model"
	"wemanageit/internal/telemetry/pgstore"
	"wemanageit/internal/telemetry/promql"
	"wemanageit/internal/telemetry/sources"
)

// Family answers selectors for a reserved metric family from existing
// tables (§5.7), without copying data.
type Family interface {
	// Prefix is what the family's metric names start with (wmi_host_).
	Prefix() string
	// Names lists the family's metrics with help text.
	Names() map[string]string
	Select(ctx context.Context, mint, maxt int64, ms []*promql.Matcher) ([]model.Series, error)
}

// owns reports whether a family answers for a metric name. Other names with
// its prefix are stored series, such as the host collectors' wmi_host_*.
func owns(f Family, name string) bool {
	_, ok := f.Names()[name]
	return ok
}

// MetricsBackend is an optional external metrics engine (VictoriaMetrics):
// when set, queries pass through it after scoping.
type MetricsBackend interface {
	Query(ctx context.Context, expr string, start, end time.Time, step time.Duration, extraFilters []string) (*promql.Result, error)
	Select(ctx context.Context, mint, maxt int64, ms []*promql.Matcher) ([]model.Series, error)
}

// LogsBackend is an optional external log engine (VictoriaLogs).
type LogsBackend interface {
	logql.Store
}

// Engine runs WeManageIt's own queries.
type Engine struct {
	Store    *pgstore.Store
	Families []Family
	PromQL   promql.Engine
	LogQL    logql.Engine

	mu      sync.RWMutex
	metrics MetricsBackend
	logs    LogsBackend
	ret     pgstore.Retention

	hub *tailHub
}

// NewEngine makes an engine over the Postgres store.
func NewEngine(st *pgstore.Store) *Engine {
	e := &Engine{Store: st, ret: pgstore.DefaultRetention, hub: newTailHub()}
	if st != nil {
		prev := st.OnLogs
		st.OnLogs = func(lines []model.LogLine) {
			if prev != nil {
				prev(lines)
			}
			e.hub.publish(lines)
		}
	}
	return e
}

// SetBackends switches reads to optional engines (nil for Postgres).
func (e *Engine) SetBackends(m MetricsBackend, l LogsBackend) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.metrics, e.logs = m, l
}

// SetRetention tells reads where raw data ends.
func (e *Engine) SetRetention(r pgstore.Retention) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.ret = r
}

func (e *Engine) backends() (MetricsBackend, LogsBackend, pgstore.Retention) {
	e.mu.RLock()
	defer e.mu.RUnlock()
	return e.metrics, e.logs, e.ret
}

// Publish feeds lines to live tails (used when logs go to an optional
// engine instead of the Postgres store).
func (e *Engine) Publish(lines []model.LogLine) { e.hub.publish(lines) }

// querier merges stored series and virtual families.
type querier struct {
	e    *Engine
	step time.Duration
}

func (q querier) Select(ctx context.Context, mint, maxt int64, ms []*promql.Matcher) ([]model.Series, error) {
	return q.SelectAgg(ctx, mint, maxt, ms, "")
}

// SelectAgg implements promql.AggQuerier: the Postgres store reads the
// aggregate from rollups; families and an external engine hold raw data,
// which stands for itself (counted once for AggCount).
func (q querier) SelectAgg(ctx context.Context, mint, maxt int64, ms []*promql.Matcher, agg string) ([]model.Series, error) {
	raw := func(ss []model.Series) []model.Series {
		if agg == promql.AggCount {
			return promql.AsCounts(ss)
		}
		return ss
	}
	name := ""
	for _, m := range ms {
		if m.Name == model.MetricName && m.Type == promql.MatchEqual {
			name = m.Value
		}
	}
	var out []model.Series
	for _, f := range q.e.Families {
		if name == "" || owns(f, name) {
			ss, err := f.Select(ctx, mint, maxt, ms)
			if err != nil {
				return nil, err
			}
			out = append(out, raw(ss)...)
			if name != "" {
				return out, nil // the family owns this name
			}
		}
	}
	mb, _, ret := q.e.backends()
	if mb != nil {
		ss, err := mb.Select(ctx, mint, maxt, ms)
		if err != nil {
			return nil, err
		}
		return append(out, raw(ss)...), nil
	}
	if q.e.Store == nil {
		return out, nil
	}
	ss, err := q.e.Store.SelectAggWith(ctx, mint, maxt, ms, ret, q.step, agg)
	if err != nil {
		return nil, err
	}
	return append(out, ss...), nil
}

// Querier returns a promql.Querier over WeManageIt's metrics.
func (e *Engine) Querier(step time.Duration) promql.Querier { return querier{e, step} }

// MetricQuery is one PromQL query.
type MetricQuery struct {
	Expr    string
	Legend  string
	Instant bool
	Format  string // time_series, table, heatmap
	Start   time.Time
	End     time.Time
	Step    time.Duration
	Scope   promql.Scope
	AdHoc   []sources.AdHocFilter
}

// Metrics runs a PromQL query, scoped.
func (e *Engine) Metrics(ctx context.Context, refID string, q MetricQuery) ([]model.Frame, error) {
	expr, err := promql.Parse(q.Expr)
	if err != nil {
		return nil, err
	}
	if err := promql.Restrict(expr, q.Scope); err != nil {
		return nil, err
	}
	if err := applyAdHoc(expr, q.AdHoc); err != nil {
		return nil, err
	}
	if q.Scope.Owner != "" {
		// Inside a tenant: every selector must carry the tenant's owner
		// matcher, and only Core's own store, which keeps the label, may
		// answer (virtual families and external backends cannot be shown to
		// filter by it).
		if err := promql.Proven(expr, q.Scope); err != nil {
			return nil, err
		}
		if err := e.ownStoreOnly(); err != nil || len(e.familiesUsed(expr)) > 0 {
			return nil, ErrNotTenantScoped
		}
	}
	start, end := q.Start.UnixMilli(), q.End.UnixMilli()
	step := q.Step
	if q.Instant {
		start, step = end, 0
	}
	var res *promql.Result
	if mb, _, _ := e.backends(); mb != nil && len(e.familiesUsed(expr)) == 0 {
		var filters []string
		for _, m := range q.Scope.Matchers() {
			filters = append(filters, "{"+m.String()+"}")
		}
		res, err = mb.Query(ctx, expr.String(), time.UnixMilli(start), time.UnixMilli(end), step, filters)
	} else {
		res, err = e.PromQL.Range(ctx, e.Querier(step), expr, start, end, step)
	}
	if err != nil {
		return nil, err
	}
	return resultFrames(refID, res, q.Legend, q.Format, expr.String()), nil
}

func (e *Engine) familiesUsed(expr promql.Expr) []string {
	var used []string
	for _, name := range promql.MetricNames(expr) {
		for _, f := range e.Families {
			if owns(f, name) {
				used = append(used, name)
			}
		}
	}
	return used
}

func applyAdHoc(expr promql.Expr, adhoc []sources.AdHocFilter) error {
	if len(adhoc) == 0 {
		return nil
	}
	var ms []*promql.Matcher
	for _, f := range adhoc {
		if model.Reserved(f.Key) {
			continue // scope labels are not the viewer's to widen or narrow
		}
		op := promql.MatchType(f.Operator)
		switch op {
		case promql.MatchEqual, promql.MatchNotEqual, promql.MatchRegexp, promql.MatchNotRegexp:
		default:
			return fmt.Errorf("ad hoc filter operator %q is not supported for metrics", f.Operator)
		}
		m, err := promql.NewMatcher(op, f.Key, f.Value)
		if err != nil {
			return err
		}
		ms = append(ms, m)
	}
	for _, vs := range promql.Selectors(expr) {
		vs.Matchers = append(vs.Matchers, ms...)
	}
	return nil
}

func resultFrames(refID string, res *promql.Result, legend, format, executed string) []model.Frame {
	var frames []model.Frame
	switch res.Type {
	case promql.TypeScalar:
		s := model.Series{Labels: nil, Samples: res.Scalar}
		f := model.SeriesFrame(refID, s, "")
		frames = append(frames, f)
	case promql.TypeString:
		frames = append(frames, model.TableFrame(refID, []string{"Value"}, []model.FieldType{model.FieldString}, [][]any{{res.String}}))
	default:
		if format == "table" {
			frames = append(frames, tableFrame(refID, res))
			break
		}
		for _, s := range res.Series {
			f := model.SeriesFrame(refID, s, model.Legend(legend, s.Labels))
			frames = append(frames, f)
		}
		if format == "heatmap" {
			for i := range frames {
				frames[i].Meta.Type = "heatmap-rows"
			}
		}
	}
	stats := []model.Stat{{DisplayName: "Samples read", Value: float64(res.Samples)}, {DisplayName: "Series", Value: float64(len(res.Series))}}
	if len(frames) == 0 {
		frames = append(frames, model.Frame{RefID: refID, Meta: model.FrameMeta{Type: "timeseries-multi"}})
	}
	frames[0].Meta.ExecutedQuery = executed
	frames[0].Meta.Stats = stats
	return frames
}

// tableFrame is Prometheus' table format: Time, one column per label, Value.
func tableFrame(refID string, res *promql.Result) model.Frame {
	labelSet := map[string]bool{}
	for _, s := range res.Series {
		for _, l := range s.Labels {
			labelSet[l.Name] = true
		}
	}
	var names []string
	for n := range labelSet {
		names = append(names, n)
	}
	sort.Strings(names)
	cols := append([]string{"Time"}, names...)
	cols = append(cols, "Value")
	types := []model.FieldType{model.FieldTime}
	for range names {
		types = append(types, model.FieldString)
	}
	types = append(types, model.FieldNumber)
	var rows [][]any
	for _, s := range res.Series {
		for _, p := range s.Samples {
			row := []any{p.T}
			for _, n := range names {
				row = append(row, s.Labels.Get(n))
			}
			row = append(row, model.Num(p.V))
			rows = append(rows, row)
		}
	}
	return model.TableFrame(refID, cols, types, rows)
}

// LogQuery is what Search and Explore ask of the log store.
type LogQuery struct {
	Text    string            `json:"text"`
	Labels  map[string]string `json:"labels"`
	From    time.Time         `json:"from"`
	To      time.Time         `json:"to"`
	Limit   int               `json:"limit"`
	Cursor  string            `json:"cursor"`
	Forward bool              `json:"forward"`
	// Budget bounds the search (Search uses 2 s); 0 means 30 s.
	Budget time.Duration `json:"-"`
}

// LogPage is one page of lines.
type LogPage struct {
	Lines   []model.LogLine `json:"lines"`
	Partial bool            `json:"partial"`
	Cursor  string          `json:"cursor,omitempty"`
	Stats   LogStats        `json:"stats"`
}

// LogStats describe the scan; they cover the scoped set only.
type LogStats struct {
	Scanned int64 `json:"scanned"`
	Bytes   int64 `json:"bytes"`
	TookMs  int64 `json:"tookMs"`
}

// Logs answers Search's log provider: free text and labels, scoped inside
// the store's SQL, newest first, within a time budget.
func (e *Engine) Logs(ctx context.Context, scope promql.Scope, q LogQuery) (LogPage, error) {
	le, err := logql.FromText(q.Text, q.Labels)
	if err != nil {
		return LogPage{}, err
	}
	return e.SelectLogs(ctx, scope, le, q)
}

// SelectLogs runs a parsed log query with the scope added.
func (e *Engine) SelectLogs(ctx context.Context, scope promql.Scope, le *logql.LogExpr, q LogQuery) (LogPage, error) {
	if err := checkLogLabels(le); err != nil {
		return LogPage{}, err
	}
	le.Matchers = append(le.Matchers, scope.Matchers()...)
	if err := e.provenLogs(scope, le); err != nil {
		return LogPage{}, err
	}
	budget := q.Budget
	if budget <= 0 {
		budget = 30 * time.Second
	}
	ctx, cancel := context.WithTimeout(ctx, budget+time.Second)
	defer cancel()
	en := e.LogQL
	en.Budget = budget
	store := e.logStore()
	start := time.Now()
	limit := q.Limit
	if limit <= 0 {
		limit = 100
	}
	res, err := en.SelectLogs(ctx, store, le, q.From.UnixNano(), q.To.UnixNano(), limit, q.Forward, q.Cursor)
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			return LogPage{Partial: true, Cursor: q.Cursor}, nil
		}
		return LogPage{}, err
	}
	return LogPage{Lines: res.Lines, Partial: res.Partial, Cursor: res.Cursor,
		Stats: LogStats{Scanned: res.Scanned, Bytes: res.Bytes, TookMs: time.Since(start).Milliseconds()}}, nil
}

func checkLogLabels(le *logql.LogExpr) error {
	for _, s := range le.Pipeline {
		if lf, ok := s.(*logql.LabelFormat); ok {
			for _, it := range lf.Items {
				if model.Reserved(it.Dst) {
					return fmt.Errorf("label_format may not write the reserved label %s", it.Dst)
				}
			}
		}
	}
	return nil
}

func (e *Engine) logStore() logql.Store {
	if _, lb, _ := e.backends(); lb != nil {
		return lb
	}
	return e.Store
}

// LogQL runs a LogQL query (log or metric), scoped.
func (e *Engine) RunLogQL(ctx context.Context, refID string, scope promql.Scope, text string, legend string, start, end time.Time, step time.Duration, limit int, forward bool, cursor ...string) ([]model.Frame, error) {
	q, err := logql.Parse(text)
	if err != nil {
		return nil, err
	}
	logql.Restrict(q, scope.Matchers())
	if q.IsMetric() {
		for _, a := range q.Aggs {
			if err := checkLogLabels(a.Log); err != nil {
				return nil, err
			}
			if err := e.provenLogs(scope, a.Log); err != nil {
				return nil, err
			}
		}
		if scope.Owner != "" {
			// The metric tree may only name the range aggregations above.
			for _, name := range promql.MetricNames(q.Metric) {
				if !strings.HasPrefix(name, "__logql_") {
					return nil, ErrNotTenantScoped
				}
			}
		}
		res, err := e.LogQL.EvalMetric(ctx, e.logStore(), q, start.UnixMilli(), end.UnixMilli(), step)
		if err != nil {
			return nil, err
		}
		frames := resultFrames(refID, res.Result, legend, "time_series", text)
		frames[0].Meta.Stats = append(frames[0].Meta.Stats, model.Stat{DisplayName: "Lines read", Value: float64(res.Scanned)})
		return frames, nil
	}
	if err := checkLogLabels(q.Log); err != nil {
		return nil, err
	}
	if err := e.provenLogs(scope, q.Log); err != nil {
		return nil, err
	}
	cur := ""
	if len(cursor) > 0 {
		cur = cursor[0]
	}
	page, err := e.SelectLogs(ctx, promql.Scope{All: true}, q.Log, LogQuery{From: start, To: end, Limit: limit, Forward: forward, Cursor: cur})
	if err != nil {
		return nil, err
	}
	f := model.LogsFrame(refID, page.Lines)
	f.Meta.ExecutedQuery = text
	f.Meta.Stats = []model.Stat{{DisplayName: "Lines read", Value: float64(page.Stats.Scanned)}, {DisplayName: "Bytes read", Value: float64(page.Stats.Bytes), Unit: "bytes"}}
	if page.Partial {
		f.Meta.Notices = append(f.Meta.Notices, model.Notice{Severity: "warning", Text: "The time budget ran out; these are the newest lines found so far."})
	}
	if page.Cursor != "" {
		f.Meta.Custom = map[string]string{"cursor": page.Cursor}
	}
	return []model.Frame{f}, nil
}

// Tail follows new lines matching q within scope until ctx ends.
func (e *Engine) Tail(ctx context.Context, scope promql.Scope, q LogQuery) (<-chan model.LogLine, error) {
	le, err := logql.FromText(q.Text, q.Labels)
	if err != nil {
		return nil, err
	}
	return e.TailExpr(ctx, scope, le)
}

// TailExpr follows a parsed log query.
func (e *Engine) TailExpr(ctx context.Context, scope promql.Scope, le *logql.LogExpr) (<-chan model.LogLine, error) {
	if err := checkLogLabels(le); err != nil {
		return nil, err
	}
	le.Matchers = append(le.Matchers, scope.Matchers()...)
	if err := e.provenLogs(scope, le); err != nil {
		return nil, err
	}
	return e.hub.subscribe(ctx, le), nil
}

// ErrNotTenantScoped refuses a query inside a tenant that cannot be shown
// to read only the tenant's own data (TN5).
var ErrNotTenantScoped = errors.New("This query cannot be limited to your tenant's containers, so it was not run")

// ownStoreOnly refuses while an external metrics or logs backend answers
// queries: it cannot be shown to filter by the owner label.
// OwnStore reports whether Core's own store keeps logs and metrics.
func (e *Engine) OwnStore() bool { return e.Store != nil && e.ownStoreOnly() == nil }

func (e *Engine) ownStoreOnly() error {
	if mb, lb, _ := e.backends(); mb != nil || lb != nil {
		return ErrNotTenantScoped
	}
	return nil
}

// provenLogs checks, inside a tenant, that a log selector carries the
// tenant's owner matcher and that Core's own store answers it.
func (e *Engine) provenLogs(scope promql.Scope, le *logql.LogExpr) error {
	if scope.Owner == "" {
		return nil
	}
	if le == nil || !promql.HasOwner(le.Matchers, scope.Owner) {
		return ErrNotTenantScoped
	}
	return e.ownStoreOnly()
}

// tailHub fans written lines out to live tails on this Core.
type tailHub struct {
	mu   sync.Mutex
	subs map[*tailSub]bool
}

type tailSub struct {
	le *logql.LogExpr
	ch chan model.LogLine
}

func newTailHub() *tailHub { return &tailHub{subs: map[*tailSub]bool{}} }

func (h *tailHub) subscribe(ctx context.Context, le *logql.LogExpr) <-chan model.LogLine {
	s := &tailSub{le: le, ch: make(chan model.LogLine, 512)}
	h.mu.Lock()
	h.subs[s] = true
	h.mu.Unlock()
	go func() {
		<-ctx.Done()
		h.mu.Lock()
		delete(h.subs, s)
		h.mu.Unlock()
		close(s.ch)
	}()
	return s.ch
}

func (h *tailHub) publish(lines []model.LogLine) {
	h.mu.Lock()
	subs := make([]*tailSub, 0, len(h.subs))
	for s := range h.subs {
		subs = append(subs, s)
	}
	h.mu.Unlock()
	for _, s := range subs {
		for _, l := range lines {
			if !promql.MatchLabels(s.le.Matchers, l.Labels) {
				continue
			}
			ent := &logql.Entry{T: l.T, Line: l.Body, Labels: l.Labels.Map()}
			if !s.le.Process(ent) {
				continue
			}
			out := l
			out.Body = ent.Line
			out.Labels = model.FromMap(ent.Labels)
			select {
			case s.ch <- out:
			default: // a slow reader misses lines rather than blocking ingest
			}
		}
	}
}

// Subscribers is the number of live tails (for limits and stats).
func (h *tailHub) Subscribers() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.subs)
}

// TailCount reports the live tails on this Core.
func (e *Engine) TailCount() int { return e.hub.Subscribers() }

// MarshalScope renders a scope for audit and debugging.
func MarshalScope(s promql.Scope) string {
	b, _ := json.Marshal(s)
	return string(b)
}
