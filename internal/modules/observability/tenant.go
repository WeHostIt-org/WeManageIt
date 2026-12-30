package observability

import (
	"context"
	"errors"
	"log/slog"
	"math"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
	"wemanageit/internal/telemetry/model"
	"wemanageit/internal/telemetry/promql"
	"wemanageit/internal/telemetry/query"
)

// Logs and metrics inside a tenant (TN5, docs/TENANCY.md "Logs and
// metrics"). Two narrow routes, not the Observe workspace: the workspace
// reads every data source, dashboards, alerts and saved queries, which are
// the platform's. Both build the tenant's scope on the server
// (query.TenantScope: the servers offered to the tenant, and on them only
// lines and series whose owner Core stamped from the agent's record of the
// container), add it to every selector, and refuse a query that cannot be
// shown to carry it (query.ErrNotTenantScoped). Nothing the client sends
// names the owner.

// TenantLogLine is one line of a tenant's container.
type TenantLogLine struct {
	Time      int64  `json:"time"` // nanoseconds since the epoch
	Server    string `json:"server"`
	Container string `json:"container"`
	Stream    string `json:"stream"`
	Severity  string `json:"severity"`
	Body      string `json:"body"`
}

// TenantLogs is a page of a tenant's container lines, newest first.
type TenantLogs struct {
	Lines   []TenantLogLine `json:"lines"`
	Partial bool            `json:"partial"`
	Cursor  string          `json:"cursor,omitempty"`
}

// TenantSeries is one series of a tenant's container metrics.
type TenantSeries struct {
	Labels map[string]string `json:"labels"`
	Points [][2]float64      `json:"points"` // [unix ms, value]
}

// TenantMetrics is the result of a tenant's metrics query.
type TenantMetrics struct {
	Series []TenantSeries `json:"series"`
}

const (
	tenantMaxRange  = 7 * 24 * time.Hour
	tenantMaxPoints = 11000
	tenantMaxQuery  = 2000
)

// tenantScope is the request's tenant scope, or false (answered 404) when
// the request is not inside a tenant other than the platform.
func (m *Module) tenantScope(w http.ResponseWriter, r *http.Request) (promql.Scope, bool) {
	if t := tenant.Of(r.Context()); t == tenant.Platform || !t.Valid() {
		platform.Error(w, 404, "Not found")
		return promql.Scope{}, false
	}
	sc, err := query.ScopeFor(r, m.DB, true)
	if err != nil || sc.Owner == "" {
		platform.Error(w, 500, "Could not load your servers")
		return sc, false
	}
	return sc, true
}

// tenantRange reads from and to (default: the last hour), at most seven
// days apart.
func tenantRange(r *http.Request) (time.Time, time.Time, error) {
	now := time.Now()
	from, err := ParseTime(r.URL.Query().Get("from"), now, false)
	if err != nil {
		return from, from, err
	}
	to, err := ParseTime(r.URL.Query().Get("to"), now, true)
	if err != nil {
		return from, to, err
	}
	if r.URL.Query().Get("from") == "" {
		from = to.Add(-time.Hour)
	}
	if !to.After(from) {
		return from, to, errors.New("The end of the range must be after its start")
	}
	if to.Sub(from) > tenantMaxRange {
		return from, to, errors.New("The range may be at most seven days")
	}
	return from, to, nil
}

// TenantLogs serves GET /api/tenant/logs; the tenancy module routes it.
func (m *Module) TenantLogs(w http.ResponseWriter, r *http.Request) {
	sc, ok := m.tenantScope(w, r)
	if !ok {
		return
	}
	from, to, err := tenantRange(r)
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	q := r.URL.Query()
	text := q.Get("q")
	if len(text) > tenantMaxQuery {
		platform.Error(w, 400, "The search text is too long")
		return
	}
	limit, _ := strconv.Atoi(q.Get("limit"))
	if limit <= 0 || limit > 1000 {
		limit = 200
	}
	// Only these two labels can be chosen; the tenant's container names are
	// its own short names, prefixed here as on the server.
	labels := map[string]string{}
	if s := q.Get("server"); s != "" {
		if !slices.Contains(sc.Environments, s) {
			platform.JSON(w, 200, TenantLogs{Lines: []TenantLogLine{}})
			return
		}
		labels[model.Environment] = s
	}
	prefix := "t" + sc.Owner + "-"
	if c := q.Get("container"); c != "" {
		labels["container"] = prefix + strings.TrimPrefix(c, prefix)
	}
	out := TenantLogs{Lines: []TenantLogLine{}}
	if !m.Current().Enabled || m.Engine == nil {
		platform.JSON(w, 200, out)
		return
	}
	release, err := m.limiter.acquire(user(r).ID)
	if err != nil {
		platform.Error(w, 429, err.Error())
		return
	}
	defer release()
	page, err := m.Engine.Logs(r.Context(), sc, query.LogQuery{Text: text, Labels: labels, From: from, To: to, Limit: limit,
		Cursor: q.Get("cursor"), Budget: 10 * time.Second})
	if err != nil {
		tenantQueryError(w, err)
		return
	}
	for _, l := range page.Lines {
		// Defence in depth: the store answered only the tenant's lines.
		if l.Labels.Get(model.Owner) != sc.Owner {
			continue
		}
		out.Lines = append(out.Lines, TenantLogLine{Time: l.T, Server: l.Labels.Get(model.Environment),
			Container: strings.TrimPrefix(l.Labels.Get("container"), prefix), Stream: l.Labels.Get("stream"),
			Severity: l.Severity, Body: l.Body})
	}
	out.Partial, out.Cursor = page.Partial, page.Cursor
	platform.JSON(w, 200, out)
}

// TenantMetrics serves GET /api/tenant/metrics; the tenancy module routes
// it.
func (m *Module) TenantMetrics(w http.ResponseWriter, r *http.Request) {
	sc, ok := m.tenantScope(w, r)
	if !ok {
		return
	}
	from, to, err := tenantRange(r)
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	q := r.URL.Query()
	expr := strings.TrimSpace(q.Get("query"))
	if expr == "" || len(expr) > tenantMaxQuery {
		platform.Error(w, 400, "Enter a query of at most 2000 characters")
		return
	}
	step := to.Sub(from) / 250
	if s := q.Get("step"); s != "" {
		d, err := promql.ParseDuration(s)
		if err != nil {
			platform.Error(w, 400, "The step is not a duration")
			return
		}
		step = d
	}
	if least := to.Sub(from) / tenantMaxPoints; step < least {
		step = least
	}
	parsed, err := promql.Parse(expr)
	if err != nil {
		platform.Error(w, 400, clip(err.Error()))
		return
	}
	if err := promql.CheckReserved(parsed); err != nil {
		platform.Error(w, 400, clip(err.Error()))
		return
	}
	if step < time.Second {
		step = time.Second
	}
	if err := tenantWork(parsed, to.Sub(from), step); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	out := TenantMetrics{Series: []TenantSeries{}}
	if !m.Current().Enabled || m.Engine == nil {
		platform.JSON(w, 200, out)
		return
	}
	release, err := m.limiter.acquire(user(r).ID)
	if err != nil {
		platform.Error(w, 429, err.Error())
		return
	}
	defer release()
	ctx, cancel := context.WithTimeout(r.Context(), tenantTimeout(m.Current().Budgets.TimeoutSeconds))
	defer cancel()
	frames, err := m.Engine.Metrics(ctx, "A", query.MetricQuery{Expr: expr, Start: from, End: to, Step: step, Scope: sc})
	if err != nil {
		tenantQueryError(w, err)
		return
	}
	points := 0
	for _, f := range frames {
		var times []any
		for _, fd := range f.Fields {
			if fd.Type == model.FieldTime {
				times = fd.Values
			}
		}
		for _, fd := range f.Fields {
			if fd.Type != model.FieldNumber {
				continue
			}
			// Results of aggregations carry no owner; selectors did. Labels
			// that name other owners never appear, since none were read.
			if o, ok := fd.Labels[model.Owner]; ok && o != sc.Owner {
				continue
			}
			s := TenantSeries{Labels: map[string]string{}, Points: [][2]float64{}}
			for k, v := range fd.Labels {
				if !model.Reserved(k) || k == model.Environment {
					s.Labels[k] = v
				}
			}
			for i, v := range fd.Values {
				fv, ok := v.(float64)
				if p, isPtr := v.(*float64); isPtr && p != nil {
					fv, ok = *p, true
				}
				if !ok || math.IsInf(fv, 0) || i >= len(times) {
					continue
				}
				t, _ := times[i].(int64)
				s.Points = append(s.Points, [2]float64{float64(t), fv})
			}
			if points += len(s.Points); points > tenantMaxResult {
				platform.Error(w, 400, errTenantTooMuch.Error())
				return
			}
			out.Series = append(out.Series, s)
		}
	}
	platform.JSON(w, 200, out)
}

// tenantQueryError answers a refused or failed query. Refusals say why;
// nothing of the store's own errors is shown.
func tenantQueryError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, query.ErrNotTenantScoped):
		platform.Error(w, 400, err.Error())
	case strings.Contains(err.Error(), "reserved label"):
		platform.Error(w, 400, clip(err.Error()))
	default:
		// The reason stays with the platform: it can name the store.
		slog.Warn("A tenant's metrics query failed", "error", clip(err.Error()))
		platform.Error(w, 400, "Could not run this query")
	}
}

// Bounds on a tenant's metrics query, so one tenant's members cannot keep
// Core busy for everyone (the workspace's own budgets are the platform's to
// set, and its people are the platform's staff).
const (
	// tenantMaxWork bounds the evaluations a query's range functions and
	// subqueries make: for each, the steps it is evaluated at times the
	// points in its window. Raw samples are counted as if every ten
	// seconds, the finest the agent collects at.
	tenantMaxWork = 20_000_000
	// tenantMaxResult bounds the points a response carries.
	tenantMaxResult = 500_000
	// tenantMaxTimeout bounds how long a query runs.
	tenantMaxTimeout = 30 * time.Second
	tenantSampleGap  = 10 * time.Second
)

var errTenantTooMuch = errors.New("This query needs too much work; use a shorter range, a larger step, a shorter window or fewer series")

// tenantTimeout is the workspace's query timeout, at most tenantMaxTimeout.
func tenantTimeout(seconds int) time.Duration {
	if d := time.Duration(seconds) * time.Second; d > 0 && d < tenantMaxTimeout {
		return d
	}
	return tenantMaxTimeout
}

// tenantWork refuses a query whose range functions and subqueries would
// evaluate more than tenantMaxWork points over span at step, before it runs.
// Range functions walk their whole window at every step, so a long window
// (or a subquery with a fine step) at many steps costs Core time that the
// sample and series limits do not count.
func tenantWork(e promql.Expr, span, step time.Duration) error {
	if w := queryWork(e, span, step); w < 0 || w > tenantMaxWork {
		return errTenantTooMuch
	}
	return nil
}

// queryWork is the estimate of tenantWork for e evaluated over span every step
// (-1 when it overflows).
func queryWork(e promql.Expr, span, step time.Duration) int64 {
	if step <= 0 {
		step = time.Minute
	}
	steps := int64(span/step) + 1
	var total int64
	add := func(n int64) {
		if total < 0 || n < 0 || total+n < total {
			total = -1
			return
		}
		total += n
	}
	mul := func(a, b int64) int64 {
		if a < 0 || b < 0 || b != 0 && a > math.MaxInt64/b {
			return -1
		}
		return a * b
	}
	promql.Walk(e, func(n promql.Expr) bool {
		switch x := n.(type) {
		case *promql.MatrixSelector:
			add(mul(steps, int64(x.Range/tenantSampleGap)+1))
			return false
		case *promql.SubqueryExpr:
			sub := x.Step
			if sub <= 0 {
				sub = step
			}
			// Its function walks Range/sub points at every outer step; its
			// expression is evaluated at every inner step, over the outer
			// span widened by the window.
			add(mul(steps, int64(x.Range/sub)+1))
			add(int64((span+x.Range)/sub) + 1)
			add(queryWork(x.Expr, span+x.Range, sub))
			return false
		}
		return true
	})
	return total
}

func clip(s string) string {
	if len(s) > 300 {
		return s[:300]
	}
	return s
}
