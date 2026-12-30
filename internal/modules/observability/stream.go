package observability

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"strings"
	"sync"
	"time"

	"wemanageit/internal/platform"
	"wemanageit/internal/telemetry/promql"
	"wemanageit/internal/telemetry/query"
	"wemanageit/internal/telemetry/sources"
)

// Panel streams (POST /api/observe/stream, docs/OBSERVABILITY.md "Live
// data"). A refreshing dashboard or Explore opens one stream for all its
// panels instead of polling. Core runs the panels' queries on the refresh
// interval and sends server-sent events:
//
//   - replace: a panel's whole results, as POST /api/observe/query gives
//     them (the first time, and for queries that cannot be extended);
//   - append: only the newest points of a time series query from WeManageIt's
//     own metrics, read from a little before the last point sent, which the
//     browser merges into what it shows;
//   - end: the stream closed (its lifetime ran out, the session ended, or
//     access changed), with the reason; the browser falls back to polling or
//     opens a new stream.
//
// The viewer's rights are applied on every run: each run resolves the
// data sources and the scope again with the viewer's current access, every
// 15 seconds the session is checked (a sign-out closes the stream), and the
// stream is a live socket, so suspension or a role change closes it.

const (
	streamsPerUser  = 4
	streamsTotal    = 256
	streamLifetime  = 30 * time.Minute
	streamHeartbeat = 15 * time.Second
	// streamSettle is how far back an append reads again, so points whose
	// data arrived late (an agent posting every 10 s) are corrected.
	streamSettle = 30 * time.Second
)

// streamCheck is how often a stream checks its session and access (tests
// shorten it).
var streamCheck = 15 * time.Second

var errTooManyStreams = errors.New("too many live panel streams are open; close a tab or window")

type streamCounter struct {
	mu     sync.Mutex
	total  int
	byUser map[string]int
}

func (c *streamCounter) acquire(user string) (func(), bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.byUser == nil {
		c.byUser = map[string]int{}
	}
	if c.total >= streamsTotal || c.byUser[user] >= streamsPerUser {
		return nil, false
	}
	c.total++
	c.byUser[user]++
	return func() {
		c.mu.Lock()
		defer c.mu.Unlock()
		c.total--
		if c.byUser[user]--; c.byUser[user] <= 0 {
			delete(c.byUser, user)
		}
	}, true
}

func (c *streamCounter) count() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.total
}

// refState remembers what was sent for one query of a panel, to extend it.
type refState struct {
	// appendable queries are extended; others are read whole each run.
	appendable bool
	step       int64 // ms
	gridStart  int64 // ms: the first evaluation time; the grid is gridStart + k*step
	lastGrid   int64 // ms: the last evaluation time sent
	span       int64 // ms: the range's length when it was read whole
	raw        json.RawMessage
}

// StreamAppend is one append event.
type StreamAppend struct {
	Panel string `json:"panel"`
	RefID string `json:"refId"`
	// From is where the new points start: the browser drops what it holds
	// from here on before adding them.
	From   int64     `json:"from"`
	To     int64     `json:"to"`
	Result RefResult `json:"result"`
	// RangeFrom and RangeTo are the panel's whole range now: the browser
	// drops points before RangeFrom.
	RangeFrom int64 `json:"rangeFrom"`
	RangeTo   int64 `json:"rangeTo"`
}

// StreamReplace is one replace event.
type StreamReplace struct {
	Panel string `json:"panel"`
	PanelRes
}

func (m *Module) registerStream(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/observe/stream", m.stream)
}

// streamInterval is how often a stream runs its queries.
func (m *Module) streamInterval(refreshMs int64) time.Duration {
	every := time.Duration(refreshMs) * time.Millisecond
	if every <= 0 {
		every = defaultCollectSeconds * time.Second
	}
	if floor := time.Duration(m.Current().minRefresh()) * time.Second; every < floor {
		every = floor
	}
	return every
}

func (m *Module) stream(w http.ResponseWriter, r *http.Request) {
	if !m.Current().Live.Streaming {
		platform.Error(w, 409, "Live panel streams are turned off; refresh by polling")
		return
	}
	var req QueryRequest
	r.Body = http.MaxBytesReader(w, r.Body, 4<<20)
	if !platform.Decode(w, r, &req) {
		return
	}
	if len(req.Queries) > 0 || len(req.Panels) == 0 || len(req.Panels) > 200 {
		platform.Error(w, 400, "Send 1 to 200 panels")
		return
	}
	seen := map[string]bool{}
	for _, p := range req.Panels {
		if seen[p.ID] {
			platform.Error(w, 400, "Each panel needs its own id")
			return
		}
		seen[p.ID] = true
	}
	if strings.TrimSpace(req.To) != "now" {
		platform.Error(w, 400, "Live updates need a time range that ends now")
		return
	}
	now := time.Now()
	if _, err := ParseTime(req.From, now, false); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	u := user(r)
	release, ok := m.streams.acquire(u.ID)
	if !ok {
		platform.Error(w, 429, errTooManyStreams.Error())
		return
	}
	defer release()
	flusher, ok := w.(http.Flusher)
	if !ok {
		platform.Error(w, 500, "Streaming is not supported")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), streamLifetime)
	defer cancel()
	var mu sync.Mutex
	reason := "The stream reached its lifetime"
	closeWith := func(why string) {
		mu.Lock()
		reason = why
		mu.Unlock()
		cancel()
	}
	var session func(context.Context) error
	if m.SessionCheck != nil {
		session = m.SessionCheck(r)
	}
	sockets := m.Sockets
	if sockets == nil {
		sockets = platform.Live
	}
	grant := platform.LiveGrant(r)
	remove := sockets.Add(platform.LiveSocket{Kind: "observe-stream", UserID: u.ID, Grant: grant, Check: session, Close: closeWith})
	defer remove()

	rc := http.NewResponseController(w)
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(200)
	write := func(event string, v any) bool {
		_ = rc.SetWriteDeadline(time.Now().Add(time.Minute))
		var err error
		if event == "" {
			_, err = fmt.Fprint(w, ": keepalive\n\n")
		} else {
			b, _ := json.Marshal(v)
			_, err = fmt.Fprintf(w, "event: %s\ndata: %s\n\n", event, b)
		}
		if err != nil {
			return false
		}
		flusher.Flush()
		return true
	}
	every := m.streamInterval(req.RefreshMs)
	if !write("open", map[string]any{"intervalMs": every.Milliseconds(), "lifetimeMs": streamLifetime.Milliseconds()}) {
		return
	}
	state := map[string]map[string]*refState{}
	tick := time.NewTicker(every)
	defer tick.Stop()
	check := time.NewTicker(streamCheck)
	defer check.Stop()
	lastWrite := time.Now()
	run := func() bool {
		release, err := m.limiter.acquire(u.ID)
		if err != nil {
			return true // busy: skip this run rather than queue it
		}
		defer release()
		events := m.streamRun(ctx, r, req, state)
		for _, e := range events {
			if !write(e.name, e.data) {
				return false
			}
		}
		lastWrite = time.Now()
		return true
	}
	if !run() {
		return
	}
	for {
		select {
		case <-ctx.Done():
			mu.Lock()
			why := reason
			mu.Unlock()
			if r.Context().Err() == nil {
				write("end", map[string]string{"reason": why})
			}
			return
		case <-check.C:
			if session != nil {
				if err := session(ctx); err != nil {
					closeWith(err.Error())
					continue
				}
			}
			if sockets.Permits != nil && !sockets.Permits(ctx, u.ID, grant) {
				closeWith("Your access changed; open the page again if you still may")
				continue
			}
			if time.Since(lastWrite) >= streamHeartbeat && !write("", nil) {
				return
			}
		case <-tick.C:
			// A run slower than the interval makes the ticker drop ticks, so
			// runs never pile up.
			if !run() {
				return
			}
		}
	}
}

type streamEvent struct {
	name string
	data any
}

// streamRun runs every panel once: whole for new panels and queries that
// cannot be extended, the newest points for the others.
func (m *Module) streamRun(ctx context.Context, r *http.Request, req QueryRequest, state map[string]map[string]*refState) []streamEvent {
	timeout := time.Duration(m.Current().Budgets.TimeoutSeconds) * time.Second
	if timeout <= 0 {
		timeout = 30 * time.Second
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	r = r.WithContext(ctx)
	now := time.Now()
	from, err := ParseTime(req.From, now, false)
	if err != nil {
		return nil
	}
	to, _ := ParseTime(req.To, now, true)
	var out []streamEvent
	var mu sync.Mutex
	var wg sync.WaitGroup
	sem := make(chan struct{}, 4)
	for _, p := range req.Panels {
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
			evs := m.streamPanel(ctx, r, req, p, pf, pt, &mu, state)
			mu.Lock()
			out = append(out, evs...)
			mu.Unlock()
		}()
	}
	wg.Wait()
	return out
}

func (m *Module) streamPanel(ctx context.Context, r *http.Request, req QueryRequest, p PanelQuery, pf, pt time.Time, mu *sync.Mutex, all map[string]map[string]*refState) []streamEvent {
	mu.Lock()
	refs := all[p.ID]
	mu.Unlock()
	span := pt.Sub(pf).Milliseconds()
	// Expressions, comparisons and shifted queries are read whole each time.
	whole := refs == nil || p.needsWhole()
	if !whole {
		for _, s := range refs {
			// Every query extends, over a range of the same length.
			if !s.appendable || s.span != span {
				whole = true
			}
		}
	}
	if whole {
		res := m.runQueries(ctx, r, req, p.Queries, pf, pt, p.opts())
		next := map[string]*refState{}
		for _, raw := range p.Queries {
			st := streamable(raw, p, pf, pt)
			if st == nil {
				continue
			}
			if rr, ok := res[st.refID]; !ok || rr.Status != 200 {
				st.state.appendable = false
			}
			st.state.span = span
			next[st.refID] = st.state
		}
		if len(next) == 0 {
			next[""] = &refState{} // nothing to extend: read whole each run
		}
		mu.Lock()
		all[p.ID] = next
		mu.Unlock()
		return []streamEvent{{"replace", StreamReplace{Panel: p.ID, PanelRes: PanelRes{Results: res, From: pf.UnixMilli(), To: pt.UnixMilli()}}}}
	}
	var out []streamEvent
	for refID, s := range refs {
		// Read again from a little before the last point sent, on the same
		// evaluation grid, up to now.
		back := s.lastGrid - streamSettle.Milliseconds()
		start := s.gridStart + int64(math.Ceil(float64(back-s.gridStart)/float64(s.step)))*s.step
		start = max(start, s.gridStart, pf.UnixMilli())
		last := s.gridStart + (pt.UnixMilli()-s.gridStart)/s.step*s.step
		if last < start {
			continue
		}
		raw := withStep(s.raw, s.step)
		res := m.runQueries(ctx, r, req, []json.RawMessage{raw}, time.UnixMilli(start), time.UnixMilli(last), runOpts{maxPoints: 1_000_000, intervalMs: s.step})
		rr, ok := res[refID]
		if !ok {
			continue
		}
		if rr.Status == 200 {
			s.lastGrid = last
		}
		out = append(out, streamEvent{"append", StreamAppend{Panel: p.ID, RefID: refID, From: start, To: last, Result: rr,
			RangeFrom: pf.UnixMilli(), RangeTo: pt.UnixMilli()}})
	}
	return out
}

type streamTarget struct {
	refID string
	state *refState
}

// streamable reads a target and says whether it can be extended: a time
// series query (not instant, table or heatmap) from WeManageIt's own
// metrics whose text does not depend on the range ($__range, $__from,
// $__to, @ modifiers). It returns nil for a hidden target.
func streamable(raw json.RawMessage, p PanelQuery, pf, pt time.Time) *streamTarget {
	var t struct {
		RefID         string `json:"refId"`
		Hide          bool   `json:"hide"`
		Expr          string `json:"expr"`
		Instant       bool   `json:"instant"`
		Range         *bool  `json:"range"`
		Format        string `json:"format"`
		Exemplar      bool   `json:"exemplar"`
		Interval      string `json:"interval"`
		MaxDataPoints int    `json:"maxDataPoints"`
		IntervalMs    int64  `json:"intervalMs"`
		Datasource    struct {
			UID string `json:"uid"`
		} `json:"datasource"`
	}
	if json.Unmarshal(raw, &t) != nil || t.Hide {
		return nil
	}
	uid := t.Datasource.UID
	if uid == "" || uid == "default" {
		uid = query.UIDMetrics
	}
	instant := t.Instant && (t.Range == nil || !*t.Range)
	appendable := uid == query.UIDMetrics && !instant && !t.Exemplar && (t.Format == "" || t.Format == "time_series") &&
		strings.TrimSpace(t.Expr) != "" && !rangeDependent(t.Expr)
	// The step the whole read used (runQueries and the metrics source).
	q := sources.Query{MaxDataPoints: t.MaxDataPoints, IntervalMs: t.IntervalMs}
	if q.MaxDataPoints == 0 {
		q.MaxDataPoints = p.MaxDataPoints
	}
	if q.IntervalMs == 0 {
		q.IntervalMs = p.IntervalMs
	}
	req := sources.Request{From: pf, To: pt}
	step := req.Step(q)
	if t.Interval != "" {
		if d, err := promql.ParseDuration(strings.TrimPrefix(t.Interval, ">")); err == nil && d > step {
			step = d
		}
	}
	ms := step.Milliseconds()
	if ms <= 0 {
		appendable = false
		ms = 1000
	}
	start := req.AlignedStart(time.Duration(ms) * time.Millisecond).UnixMilli()
	return &streamTarget{refID: t.RefID, state: &refState{appendable: appendable, step: ms, gridStart: start,
		lastGrid: start + (pt.UnixMilli()-start)/ms*ms, raw: raw}}
}

// rangeDependent says whether a query's text changes with the range, so
// its older points would change too.
func rangeDependent(expr string) bool {
	for _, s := range []string{"$__range", "${__range", "$__from", "${__from", "$__to", "${__to", "@"} {
		if strings.Contains(expr, s) {
			return true
		}
	}
	return false
}

// withStep sets a target's step, so a short read keeps the whole read's
// evaluation grid.
func withStep(raw json.RawMessage, step int64) json.RawMessage {
	var t map[string]any
	if json.Unmarshal(raw, &t) != nil {
		return raw
	}
	t["intervalMs"] = step
	delete(t, "maxDataPoints")
	b, err := json.Marshal(t)
	if err != nil {
		return raw
	}
	return b
}
