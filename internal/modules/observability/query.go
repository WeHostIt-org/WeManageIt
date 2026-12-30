package observability

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"wemanageit/internal/platform"
	"wemanageit/internal/telemetry/logql"
	"wemanageit/internal/telemetry/model"
	"wemanageit/internal/telemetry/profiles"
	"wemanageit/internal/telemetry/promql"
	"wemanageit/internal/telemetry/query"
	"wemanageit/internal/telemetry/sources"
)

// QueryRequest is Grafana's /api/ds/query shape, plus variables and a
// batch of panels.
type QueryRequest struct {
	From    string                `json:"from"` // ms, RFC 3339 or now-6h
	To      string                `json:"to"`
	Queries []json.RawMessage     `json:"queries"`
	Panels  []PanelQuery          `json:"panels"`
	Vars    query.Vars            `json:"vars"`
	AdHoc   []sources.AdHocFilter `json:"adhoc"`
	// Dashboard names the dashboard for $__dashboard and audit.
	Dashboard string `json:"dashboard"`
	TimeZone  string `json:"timezone"`
	// RefreshMs is the viewer's refresh interval (0: not refreshing); a
	// result is reused for at most a fifth of it (querycache.go).
	RefreshMs int64 `json:"refreshMs"`
	// NoCache reads afresh (the Query inspector's Refresh).
	NoCache bool `json:"noCache"`
}

// PanelQuery is one panel's queries in a batch.
type PanelQuery struct {
	ID            string            `json:"id"`
	Queries       []json.RawMessage `json:"queries"`
	MaxDataPoints int               `json:"maxDataPoints"`
	IntervalMs    int64             `json:"intervalMs"`
	TimeFrom      string            `json:"timeFrom"`  // relative override (1h)
	TimeShift     string            `json:"timeShift"` // shift back (1d)
	// CacheTimeout lets the panel's results be reused for longer (5m), up
	// to an hour and never longer than the viewer's refresh interval.
	CacheTimeout string `json:"cacheTimeout,omitempty"`
	// CompareTo also runs the panel's queries this far back (1d, 1w) and
	// draws them over the current range, as refId + "-compare".
	CompareTo string `json:"compareTo,omitempty"`
}

// QueryResult holds each query's frames or error, by refId.
type QueryResult struct {
	Results map[string]RefResult `json:"results,omitempty"`
	Panels  map[string]PanelRes  `json:"panels,omitempty"`
}

// PanelRes is one panel's results.
type PanelRes struct {
	Results map[string]RefResult `json:"results"`
	From    int64                `json:"from"`
	To      int64                `json:"to"`
}

// RefResult is one query's answer.
type RefResult struct {
	Frames []model.Frame `json:"frames"`
	Error  string        `json:"error,omitempty"`
	Status int           `json:"status"`
}

type target struct {
	RefID         string `json:"refId"`
	Hide          bool   `json:"hide"`
	MaxDataPoints int    `json:"maxDataPoints"`
	IntervalMs    int64  `json:"intervalMs"`
	// TimeShift runs this query over an earlier range (1d) and draws it
	// over the current one.
	TimeShift  string `json:"timeShift"`
	Datasource struct {
		UID  string `json:"uid"`
		Type string `json:"type"`
	} `json:"datasource"`
}

func (m *Module) registerQuery(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/observe/query", m.query)
	mux.HandleFunc("GET /api/observe/tail", m.tail)
	m.registerStream(mux)
	mux.HandleFunc("GET /api/observe/traces/{traceId}", m.trace)
	mux.HandleFunc("GET /api/observe/history", m.history)
	mux.HandleFunc("POST /api/observe/history", m.addHistory)
	mux.HandleFunc("PUT /api/observe/history/{id}", m.updateHistory)
	mux.HandleFunc("DELETE /api/observe/history/{id}", m.deleteHistory)
}

var relTime = regexp.MustCompile(`^now(?:([+-])(\d+)([smhdwMy]))?(?:/([smhdwMy]))?$`)

// ParseTime reads ms since the epoch, RFC 3339 or Grafana's relative
// times (now, now-6h, now/d, now-1d/d).
func ParseTime(s string, now time.Time, roundUp bool) (time.Time, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return now, nil
	}
	if ms, err := strconv.ParseInt(s, 10, 64); err == nil {
		return time.UnixMilli(ms), nil
	}
	if t, err := time.Parse(time.RFC3339Nano, s); err == nil {
		return t, nil
	}
	mm := relTime.FindStringSubmatch(s)
	if mm == nil {
		return time.Time{}, fmt.Errorf("cannot read time %q", s)
	}
	t := now.UTC()
	if mm[1] != "" {
		n, _ := strconv.Atoi(mm[2])
		if mm[1] == "-" {
			n = -n
		}
		t = addUnit(t, n, mm[3])
	}
	if mm[4] != "" {
		t = truncUnit(t, mm[4])
		if roundUp {
			t = addUnit(t, 1, mm[4]).Add(-time.Millisecond)
		}
	}
	return t, nil
}

func addUnit(t time.Time, n int, u string) time.Time {
	switch u {
	case "s":
		return t.Add(time.Duration(n) * time.Second)
	case "m":
		return t.Add(time.Duration(n) * time.Minute)
	case "h":
		return t.Add(time.Duration(n) * time.Hour)
	case "d":
		return t.AddDate(0, 0, n)
	case "w":
		return t.AddDate(0, 0, 7*n)
	case "M":
		return t.AddDate(0, n, 0)
	case "y":
		return t.AddDate(n, 0, 0)
	}
	return t
}

func truncUnit(t time.Time, u string) time.Time {
	switch u {
	case "s":
		return t.Truncate(time.Second)
	case "m":
		return t.Truncate(time.Minute)
	case "h":
		return t.Truncate(time.Hour)
	case "d":
		return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC)
	case "w":
		d := time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC)
		return d.AddDate(0, 0, -int((d.Weekday()+6)%7)) // Monday
	case "M":
		return time.Date(t.Year(), t.Month(), 1, 0, 0, 0, 0, time.UTC)
	case "y":
		return time.Date(t.Year(), 1, 1, 0, 0, 0, 0, time.UTC)
	}
	return t
}

// resolve finds the source for uid and the caller's scope.
func (m *Module) resolve(r *http.Request, uid string, logs bool) (sources.Source, promql.Scope, error) {
	if uid == "" || uid == "default" {
		uid = query.UIDMetrics
	}
	needLogs := logs || uid == query.UIDLogs
	if fs, ok := fixedOf(r); ok {
		return m.resolveFixed(r.Context(), fs, uid, needLogs)
	}
	scope, err := query.ScopeFor(r, m.DB, needLogs)
	if err != nil {
		return nil, scope, err
	}
	// Inside a tenant only Core's own metrics and logs can be limited to
	// the tenant's containers; every other source is refused there.
	if scope.Owner != "" && uid != query.UIDMetrics && uid != query.UIDLogs {
		return nil, scope, errForbidden
	}
	if src, ok := m.Engine.BuiltinSource(uid); ok {
		return src, scope, nil
	}
	if uid == query.UIDInventory {
		return inventorySource{m: m, r: r}, scope, nil
	}
	if uid == query.UIDAnnotations {
		return eventsSource{m: m, r: r}, scope, nil
	}
	if uid == query.UIDProfiles {
		src, err := m.profilesFor(r.Context(), profiles.Scope{Scope: scope, Admin: isAdmin(r)})
		if err != nil {
			return nil, scope, err
		}
		return src, scope, nil
	}
	s, err := m.source(r.Context(), uid)
	if err != nil {
		return nil, scope, err
	}
	if !m.canQuery(r.Context(), user(r), s) {
		return nil, scope, errForbidden
	}
	src, err := m.open(r.Context(), s)
	return src, scope, err
}

func (m *Module) query(w http.ResponseWriter, r *http.Request) {
	var req QueryRequest
	r.Body = http.MaxBytesReader(w, r.Body, 4<<20)
	if !platform.Decode(w, r, &req) {
		return
	}
	if len(req.Queries) > 26 || len(req.Panels) > 200 {
		platform.Error(w, 400, "At most 26 queries, or 200 panels, per request")
		return
	}
	release, err := m.limiter.acquire(user(r).ID)
	if err != nil {
		platform.Error(w, 429, err.Error())
		return
	}
	defer release()
	timeout := time.Duration(m.Current().Budgets.TimeoutSeconds) * time.Second
	if timeout <= 0 {
		timeout = 30 * time.Second
	}
	ctx, cancel := context.WithTimeout(r.Context(), timeout)
	defer cancel()
	now := time.Now()
	from, err := ParseTime(req.From, now, false)
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	to, err := ParseTime(req.To, now, true)
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	if req.From == "" {
		from = to.Add(-time.Hour)
	}
	if !to.After(from) {
		platform.Error(w, 400, "The end of the range must be after its start")
		return
	}
	var out QueryResult
	if len(req.Queries) > 0 {
		out.Results = m.runQueries(ctx, r.WithContext(ctx), req, req.Queries, from, to, runOpts{})
	}
	if len(req.Panels) > 0 {
		out.Panels = map[string]PanelRes{}
		var mu sync.Mutex
		var wg sync.WaitGroup
		sem := make(chan struct{}, 4)
		for _, p := range req.Panels {
			p := p
			wg.Add(1)
			sem <- struct{}{}
			go func() {
				defer wg.Done()
				defer func() { <-sem }()
				pf, pt := from, to
				if d, err := promql.ParseDuration(strings.TrimPrefix(p.TimeFrom, "now-")); err == nil && p.TimeFrom != "" {
					pf = pt.Add(-d)
				}
				if d, err := promql.ParseDuration(p.TimeShift); err == nil && p.TimeShift != "" {
					pf, pt = pf.Add(-d), pt.Add(-d)
				}
				res := m.runQueries(ctx, r.WithContext(ctx), req, p.Queries, pf, pt, p.opts())
				mu.Lock()
				out.Panels[p.ID] = PanelRes{Results: res, From: pf.UnixMilli(), To: pt.UnixMilli()}
				mu.Unlock()
			}()
		}
		wg.Wait()
	}
	if wantsArrow(r) {
		m.writeArrow(w, out)
		return
	}
	platform.JSON(w, 200, out)
}

// runOpts are a panel's query options.
type runOpts struct {
	maxPoints    int
	intervalMs   int64
	cacheTimeout time.Duration
	compare      time.Duration
	compareText  string
}

// runQueries runs targets grouped by data source and time shift,
// concurrently, then the server-side expressions (data source __expr__)
// over their results. Hidden queries run only when an expression reads
// them, and their results are not returned.
func (m *Module) runQueries(ctx context.Context, r *http.Request, req QueryRequest, raw []json.RawMessage, from, to time.Time, o runOpts) map[string]RefResult {
	type group struct {
		uid     string
		shift   time.Duration
		label   string
		queries []sources.Query
	}
	groups := map[string]*group{}
	var order []string
	results := map[string]RefResult{}
	add := func(uid string, shift time.Duration, label string, q sources.Query) {
		k := uid + "\x00" + shift.String()
		g := groups[k]
		if g == nil {
			g = &group{uid: uid, shift: shift, label: label}
			groups[k] = g
			order = append(order, k)
		}
		g.queries = append(g.queries, q)
	}
	var targets []target
	var raws []json.RawMessage
	exprs := map[string]*exprSpec{}
	var exprOrder []string
	for i, q := range raw {
		var t target
		if err := json.Unmarshal(q, &t); err != nil {
			results[fmt.Sprintf("#%d", i)] = RefResult{Error: "invalid query", Status: 400}
			continue
		}
		if t.RefID == "" {
			t.RefID = string(rune('A' + i%26))
		}
		if isExprTarget(t) {
			spec, err := parseExpr(q)
			if err != nil {
				if !t.Hide {
					results[t.RefID] = RefResult{Error: err.Error(), Status: 400, Frames: []model.Frame{}}
				}
				continue
			}
			exprs[t.RefID] = spec
			exprOrder = append(exprOrder, t.RefID)
			if t.Hide {
				// A hidden expression is neither returned nor evaluated
				// unless another expression reads it.
				spec.hidden = true
			}
			continue
		}
		targets = append(targets, t)
		raws = append(raws, q)
	}
	needed := neededInputs(exprs)
	for i, t := range targets {
		if t.Hide && !needed[t.RefID] {
			continue
		}
		uid := t.Datasource.UID
		if uid == "" || uid == "default" {
			uid = query.UIDMetrics
		}
		if t.MaxDataPoints == 0 {
			t.MaxDataPoints = o.maxPoints
		}
		if t.IntervalMs == 0 {
			t.IntervalMs = o.intervalMs
		}
		var shift time.Duration
		label := ""
		if t.TimeShift != "" {
			d, err := promql.ParseDuration(strings.TrimPrefix(t.TimeShift, "-"))
			if err != nil || d <= 0 {
				results[t.RefID] = RefResult{Error: fmt.Sprintf("time shift %q is not a duration such as 1d", t.TimeShift), Status: 400, Frames: []model.Frame{}}
				continue
			}
			shift, label = d, t.TimeShift
		}
		sq := sources.Query{RefID: t.RefID, Raw: raws[i], MaxDataPoints: t.MaxDataPoints, IntervalMs: t.IntervalMs}
		add(uid, shift, label, sq)
		if o.compare > 0 && !t.Hide {
			cq := sq
			cq.RefID = t.RefID + compareSuffix
			lbl := o.compareText
			if label != "" {
				lbl = fmtShift(shift + o.compare)
			}
			add(uid, shift+o.compare, lbl, cq)
		}
	}
	var mu sync.Mutex
	var wg sync.WaitGroup
	for _, k := range order {
		g := groups[k]
		wg.Add(1)
		go func() {
			defer wg.Done()
			res := m.runGroup(ctx, r, req, g.uid, g.queries, from.Add(-g.shift), to.Add(-g.shift), o.cacheTimeout)
			mu.Lock()
			for ref, v := range res {
				results[ref] = shiftResult(v, ref, g.shift, g.label)
			}
			mu.Unlock()
		}()
	}
	wg.Wait()
	if len(exprs) > 0 {
		m.runExpressions(exprs, exprOrder, results, from, to)
	}
	for _, t := range targets {
		if t.Hide {
			delete(results, t.RefID)
		}
	}
	return results
}

func (m *Module) runGroup(ctx context.Context, r *http.Request, req QueryRequest, uid string, qs []sources.Query, from, to time.Time, cacheTimeout time.Duration) map[string]RefResult {
	out := map[string]RefResult{}
	fail := func(err error, status int) map[string]RefResult {
		for _, q := range qs {
			out[q.RefID] = RefResult{Error: err.Error(), Status: status, Frames: []model.Frame{}}
		}
		return out
	}
	src, scope, err := m.resolve(r, uid, false)
	if err != nil {
		switch {
		case errors.Is(err, errForbidden):
			return fail(errForbidden, 403)
		case notFound(err):
			return fail(errors.New("data source not found"), 404)
		}
		return fail(sources.Error(err), 400)
	}
	logScope := scope
	if fs, ok := fixedOf(r); ok {
		logScope = fs.logs
	} else if uid == query.UIDLogs {
		// resolve already used the logs permission for wmi-logs.
		logScope = scope
	} else if ls, err := query.ScopeFor(r, m.DB, true); err == nil {
		logScope = ls
	}
	dialect := query.DialectPromQL
	if k, ok := m.kindOf(ctx, uid); ok {
		dialect = dialectOf(k.QueryLanguage)
	}
	// $__rate_interval follows the collection interval: the instance default
	// for WeManageIt's own metrics, a Prometheus data source's own setting,
	// 15 s (Prometheus' default) elsewhere.
	scrape := 15 * time.Second
	if s, ok := src.(interface{ ScrapeInterval() time.Duration }); ok {
		scrape = s.ScrapeInterval()
	}
	if uid == query.UIDMetrics {
		scrape = time.Duration(m.Current().interval()) * time.Second
	}
	// Interpolate variables in every string field of each target.
	for i := range qs {
		step, base := (sources.Request{From: from, To: to}).Step(qs[i]), scrape
		if dialect == query.DialectPromQL {
			// A query's own smallest step is also what $__rate_interval
			// builds on, as in Grafana.
			if d := minStep(qs[i].Raw); d > 0 {
				step, base = max(step, d), d
			}
		}
		vars := query.Merge(query.Globals(from, to, step, base, req.Dashboard, user(r).Username), req.Vars)
		raw, err := interpolateJSON(qs[i].Raw, vars, dialect, from, to)
		if err != nil {
			out[qs[i].RefID] = RefResult{Error: err.Error(), Status: 400}
			continue
		}
		qs[i].Raw = raw
	}
	// Each query runs on its own, so one failing query does not hide the
	// others' results. Identical queries share a read (querycache.go).
	refresh := time.Duration(req.RefreshMs) * time.Millisecond
	if floor := time.Duration(m.Current().minRefresh()) * time.Second; refresh > 0 && refresh < floor {
		refresh = floor
	}
	viewer := ""
	switch uid {
	case query.UIDInventory, query.UIDAnnotations, query.UIDProfiles:
		viewer = user(r).ID + "/" + user(r).Role
	}
	for _, q := range qs {
		if _, failed := out[q.RefID]; failed {
			continue
		}
		sreq := sources.Request{Queries: []sources.Query{q}, From: from, To: to, Align: true, Scope: scope, LogScope: logScope, AdHoc: req.AdHoc, UserID: user(r).ID, Dashboard: req.Dashboard}
		run := func() RefResult {
			frames, err := src.Query(ctx, sreq)
			if err != nil {
				status := 400
				if errors.Is(err, context.DeadlineExceeded) {
					err, status = errors.New("the query took longer than the time limit"), 504
				}
				return RefResult{Error: sources.Error(err).Error(), Status: status, Frames: []model.Frame{}}
			}
			res := RefResult{Frames: []model.Frame{}, Status: 200}
			for _, f := range frames {
				if f.RefID == "" {
					f.RefID = q.RefID
				}
				res.Frames = append(res.Frames, f)
			}
			return res
		}
		if m.cache == nil {
			out[q.RefID] = run()
			continue
		}
		window := cacheWindow(sreq.Step(q), refresh)
		if cacheTimeout > window {
			window = panelCacheWindow(cacheTimeout, refresh)
		}
		key := cacheKeyInput{UID: uid, Raw: q.Raw, Points: q.MaxDataPoints, Interval: q.IntervalMs, From: from.UnixMilli(), To: to.UnixMilli(),
			Scope: scope, LogScope: logScope, AdHoc: req.AdHoc, Dashboard: req.Dashboard, Viewer: viewer}.key(window)
		// The key holds the target with its refId, so a shared result's
		// frames already carry this query's refId.
		out[q.RefID] = m.cache.do(key, window, req.NoCache, run)
	}
	for _, q := range qs {
		if _, ok := out[q.RefID]; !ok {
			out[q.RefID] = RefResult{Frames: []model.Frame{}, Status: 200}
		}
	}
	return out
}

// minStep is the smallest step a PromQL target asks for (its Min Step), or
// 0. One that is a variable, such as $__interval, has none of its own.
func minStep(raw json.RawMessage) time.Duration {
	var t struct {
		Interval string `json:"interval"`
	}
	if json.Unmarshal(raw, &t) != nil || t.Interval == "" {
		return 0
	}
	d, err := promql.ParseDuration(strings.TrimPrefix(strings.TrimSpace(t.Interval), ">"))
	if err != nil {
		return 0
	}
	return d
}

func (m *Module) kindOf(ctx context.Context, uid string) (sources.Kind, bool) {
	if k, ok := sources.Lookup(uid); ok {
		return k, true
	}
	s, err := m.source(ctx, uid)
	if err != nil {
		return sources.Kind{}, false
	}
	return sources.Lookup(s.Kind)
}

// interpolateJSON interpolates variables in the string values of a target
// (not in refId or datasource).
func interpolateJSON(raw json.RawMessage, vars query.Vars, d query.Dialect, from, to time.Time) (json.RawMessage, error) {
	var v any
	if err := json.Unmarshal(raw, &v); err != nil {
		return nil, err
	}
	var walk func(any, string) (any, error)
	walk = func(x any, key string) (any, error) {
		switch t := x.(type) {
		case string:
			if key == "refId" || !strings.ContainsAny(t, "$[") {
				return t, nil
			}
			return query.Interpolate(t, vars, d, from, to)
		case map[string]any:
			for k, val := range t {
				if k == "datasource" {
					continue
				}
				nv, err := walk(val, k)
				if err != nil {
					return nil, err
				}
				t[k] = nv
			}
			return t, nil
		case []any:
			for i := range t {
				nv, err := walk(t[i], key)
				if err != nil {
					return nil, err
				}
				t[i] = nv
			}
			return t, nil
		}
		return x, nil
	}
	nv, err := walk(v, "")
	if err != nil {
		return nil, err
	}
	return json.Marshal(nv)
}

// tail streams new log lines as server-sent events (wmi-logs only).
func (m *Module) tail(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query().Get("query")
	parsed, err := logql.Parse(q)
	if err != nil || parsed.IsMetric() {
		platform.Error(w, 400, "Live tail needs a log query such as {app=\"web\"} |= \"error\"")
		return
	}
	if m.Engine.TailCount() >= 200 {
		platform.Error(w, 429, "Too many live tails are open")
		return
	}
	release, err := m.limiter.acquire("tail:" + user(r).ID)
	if err != nil {
		platform.Error(w, 429, "You already have live tails open; close one first")
		return
	}
	defer release()
	scope, err := query.ScopeFor(r, m.DB, true)
	if err != nil {
		platform.Error(w, 500, "Scope could not be determined")
		return
	}
	fl, ok := w.(http.Flusher)
	if !ok {
		platform.Error(w, 500, "Streaming is not supported")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Minute)
	defer cancel()
	// Like panel streams, a tail closes when its session ends or its
	// person's access goes.
	var session func(context.Context) error
	if m.SessionCheck != nil {
		session = m.SessionCheck(r)
	}
	sockets := m.Sockets
	if sockets == nil {
		sockets = platform.Live
	}
	defer sockets.Add(platform.LiveSocket{Kind: "observe-tail", UserID: user(r).ID, Grant: platform.LiveGrant(r), Check: session, Close: func(string) { cancel() }})()
	ch, err := m.Engine.TailExpr(ctx, scope, parsed.Log)
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(200)
	fl.Flush()
	beat := time.NewTicker(25 * time.Second)
	defer beat.Stop()
	for {
		select {
		case <-ctx.Done():
			fmt.Fprint(w, "event: end\ndata: {}\n\n")
			fl.Flush()
			return
		case <-beat.C:
			if session != nil && session(ctx) != nil {
				fmt.Fprint(w, "event: end\ndata: {}\n\n")
				fl.Flush()
				return
			}
			fmt.Fprint(w, ": heartbeat\n\n")
			fl.Flush()
		case l, ok := <-ch:
			if !ok {
				return
			}
			b, _ := json.Marshal(l)
			fmt.Fprintf(w, "event: line\ndata: %s\n\n", b)
			fl.Flush()
		}
	}
}

func (m *Module) trace(w http.ResponseWriter, r *http.Request) {
	src, _, err := m.resolve(r, query.UIDTraces, false)
	if err != nil {
		writeErr(w, err)
		return
	}
	raw, _ := json.Marshal(map[string]string{"refId": "A", "query": r.PathValue("traceId")})
	now := time.Now()
	scope, _ := query.ScopeFor(r, m.DB, false)
	frames, err := src.Query(r.Context(), sources.Request{Queries: []sources.Query{{RefID: "A", Raw: raw}}, From: now.Add(-7 * 24 * time.Hour), To: now, Scope: scope})
	if err != nil {
		writeErr(w, err)
		return
	}
	platform.JSON(w, 200, frames)
}

// HistoryEntry is a query a person ran in Explore.
type HistoryEntry struct {
	ID         int64           `json:"id"`
	Datasource string          `json:"datasource"`
	Queries    json.RawMessage `json:"queries"`
	Starred    bool            `json:"starred"`
	Comment    string          `json:"comment"`
	At         time.Time       `json:"at"`
}

func (m *Module) history(w http.ResponseWriter, r *http.Request) {
	rows, err := m.DB.Query(r.Context(), `SELECT id, datasource_uid, queries, starred, comment, at FROM obs_query_history WHERE user_id=$1
		AND ($2 = '' OR queries::text ILIKE '%' || $2 || '%') ORDER BY starred DESC, at DESC LIMIT 200`, user(r).ID, r.URL.Query().Get("q"))
	if err != nil {
		platform.Error(w, 500, "History could not be read")
		return
	}
	defer rows.Close()
	out := []HistoryEntry{}
	for rows.Next() {
		var h HistoryEntry
		if err := rows.Scan(&h.ID, &h.Datasource, &h.Queries, &h.Starred, &h.Comment, &h.At); err == nil {
			out = append(out, h)
		}
	}
	platform.JSON(w, 200, out)
}

func (m *Module) addHistory(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Datasource string          `json:"datasource"`
		Queries    json.RawMessage `json:"queries"`
	}
	r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
	if !platform.Decode(w, r, &in) {
		return
	}
	var id int64
	if err := m.DB.QueryRow(r.Context(), `INSERT INTO obs_query_history(user_id, datasource_uid, queries) VALUES($1,$2,$3) RETURNING id`,
		user(r).ID, in.Datasource, in.Queries).Scan(&id); err != nil {
		platform.Error(w, 400, "History could not be saved")
		return
	}
	_, _ = m.DB.Exec(r.Context(), `DELETE FROM obs_query_history WHERE user_id=$1 AND NOT starred AND id NOT IN
		(SELECT id FROM obs_query_history WHERE user_id=$1 ORDER BY at DESC LIMIT 1000)`, user(r).ID)
	platform.JSON(w, 201, map[string]int64{"id": id})
}

func (m *Module) updateHistory(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Starred bool   `json:"starred"`
		Comment string `json:"comment"`
	}
	if !platform.Decode(w, r, &in) {
		return
	}
	if len(in.Comment) > 500 {
		platform.Error(w, 400, "comment: at most 500 characters")
		return
	}
	ct, err := m.DB.Exec(r.Context(), `UPDATE obs_query_history SET starred=$3, comment=$4 WHERE id::text=$1 AND user_id=$2`, r.PathValue("id"), user(r).ID, in.Starred, in.Comment)
	if err != nil || ct.RowsAffected() == 0 {
		platform.Error(w, 404, "Not found")
		return
	}
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

func (m *Module) deleteHistory(w http.ResponseWriter, r *http.Request) {
	_, _ = m.DB.Exec(r.Context(), `DELETE FROM obs_query_history WHERE id::text=$1 AND user_id=$2`, r.PathValue("id"), user(r).ID)
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

func wantsArrow(r *http.Request) bool {
	return strings.Contains(r.Header.Get("Accept"), "application/vnd.apache.arrow.stream")
}

// dialectOf is how a data source kind's query language formats multi-value
// variables: SQL lists, Lucene and LogQL alternations, Graphite globs, and
// raw text for JSON targets; anything else is PromQL.
func dialectOf(lang string) query.Dialect {
	switch lang {
	case "sql", "influxql":
		return query.DialectSQL
	case "lucene":
		return query.DialectLucene
	case "logql":
		return query.DialectLogQL
	case "graphite":
		return query.DialectGlob
	case "json", "cloudwatch", "zabbix", "traceql", "inventory", "annotations", "cloudmonitoring", "azuremonitor", "googlesheets", "csv":
		return query.DialectRaw
	}
	return query.DialectPromQL
}
