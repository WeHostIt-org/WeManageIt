package logql

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"wemanageit/internal/telemetry/model"
	"wemanageit/internal/telemetry/promql"
)

// Request asks a store for raw lines. Filters are hints the store may use
// to narrow its scan (the pipeline applies them again).
type Request struct {
	Matchers []*promql.Matcher
	From, To int64 // ns, inclusive
	Filters  []*LineFilter
	Limit    int
	Forward  bool
	// Cursor continues an earlier page (opaque to callers).
	Cursor string
}

// Page is a store's answer.
type Page struct {
	Lines []model.LogLine
	// Cursor is set when more lines exist beyond Limit.
	Cursor string
	// After[i] continues right after Lines[i], so a caller that stops
	// part-way through a page can resume exactly there.
	After []string
	// Scanned is the number of rows the store read.
	Scanned int64
	Bytes   int64
}

// Store reads log lines.
type Store interface {
	Logs(ctx context.Context, req Request) (Page, error)
}

// Engine evaluates LogQL with budgets.
type Engine struct {
	MaxLines   int   // lines returned by a log query; default 5000
	MaxScanned int64 // rows a metric query may read; default 5M
	Budget     time.Duration
}

// ErrBudget means the time budget ran out; the result is partial.
var ErrBudget = errors.New("time budget exhausted")

// LogResult is the answer to a log query.
type LogResult struct {
	Lines   []model.LogLine
	Partial bool
	Cursor  string
	Scanned int64
	Bytes   int64
}

// SelectLogs runs a log query between from and to (ns).
func (en *Engine) SelectLogs(ctx context.Context, st Store, le *LogExpr, from, to int64, limit int, forward bool, cursor string) (*LogResult, error) {
	max := en.MaxLines
	if max <= 0 {
		max = 5000
	}
	if limit <= 0 || limit > max {
		limit = max
	}
	var deadline time.Time
	if en.Budget > 0 {
		deadline = time.Now().Add(en.Budget)
	}
	res := &LogResult{}
	filters := le.AllLineFilters()
	for len(res.Lines) < limit {
		if !deadline.IsZero() && time.Now().After(deadline) {
			res.Partial = true
			res.Cursor = cursor
			return res, nil
		}
		batch := limit - len(res.Lines)
		if batch < 200 {
			batch = 200
		}
		page, err := st.Logs(ctx, Request{Matchers: le.Matchers, From: from, To: to, Filters: le.LineFilters(), Limit: batch, Forward: forward, Cursor: cursor})
		if err != nil {
			if errors.Is(err, context.DeadlineExceeded) && len(res.Lines) > 0 {
				res.Partial, res.Cursor = true, cursor
				return res, nil
			}
			return nil, err
		}
		res.Scanned += page.Scanned
		res.Bytes += page.Bytes
		next := page.Cursor
		for i, l := range page.Lines {
			e := &Entry{T: l.T, Line: l.Body, Labels: l.Labels.Map()}
			if !le.Process(e) {
				continue
			}
			out := l
			out.Body = e.Line
			out.Labels = model.FromMap(e.Labels)
			out.Matches = matchOffsets(filters, e.Line)
			res.Lines = append(res.Lines, out)
			if len(res.Lines) >= limit {
				// Stopped inside the page: resume after this line.
				if i < len(page.After) && i < len(page.Lines)-1 {
					next = page.After[i]
				}
				break
			}
		}
		cursor = next
		if cursor == "" {
			break
		}
	}
	if len(res.Lines) >= limit && cursor != "" {
		res.Cursor = cursor
	}
	return res, nil
}

// MetricResult is the answer to a metric query.
type MetricResult struct {
	*promql.Result
	Scanned int64
}

// EvalMetric runs a metric query from start to end (ms) every step.
func (en *Engine) EvalMetric(ctx context.Context, st Store, q *Query, start, end int64, step time.Duration) (*MetricResult, error) {
	if !q.IsMetric() {
		return nil, fmt.Errorf("not a metric query")
	}
	maxScan := en.MaxScanned
	if maxScan <= 0 {
		maxScan = 5_000_000
	}
	var steps []int64
	if step <= 0 || start == end {
		steps = []int64{start}
	} else {
		for t := start; t <= end; t += step.Milliseconds() {
			steps = append(steps, t)
		}
	}
	synthetic := map[string][]model.Series{}
	var scanned int64
	for i, ra := range q.Aggs {
		ss, n, err := en.rangeSeries(ctx, st, ra, steps, maxScan-scanned)
		scanned += n
		if err != nil {
			return nil, err
		}
		name := fmt.Sprintf("__logql_%d", i)
		for k := range ss {
			ss[k].Labels = ss[k].Labels.With(model.MetricName, name)
		}
		synthetic[name] = ss
	}
	querier := promql.QuerierFunc(func(_ context.Context, mint, maxt int64, ms []*promql.Matcher) ([]model.Series, error) {
		var out []model.Series
		for _, ss := range synthetic {
			for _, s := range ss {
				if promql.MatchLabels(ms, s.Labels) {
					out = append(out, s)
				}
			}
		}
		return out, nil
	})
	pe := &promql.Engine{Lookback: time.Millisecond}
	res, err := pe.Range(ctx, querier, q.Metric, start, end, step)
	if err != nil {
		return nil, err
	}
	for i := range res.Series {
		if strings.HasPrefix(res.Series[i].Labels.Get(model.MetricName), "__logql_") {
			res.Series[i].Labels = res.Series[i].Labels.Without(model.MetricName)
		}
	}
	return &MetricResult{Result: res, Scanned: scanned}, nil
}

func (en *Engine) rangeSeries(ctx context.Context, st Store, ra *RangeAgg, steps []int64, budget int64) ([]model.Series, int64, error) {
	rng := ra.Range.Nanoseconds()
	off := ra.Offset.Nanoseconds()
	from := steps[0]*int64(time.Millisecond) - off - rng + 1
	to := steps[len(steps)-1]*int64(time.Millisecond) - off
	type group struct {
		labels  model.Labels
		entries []windowEntry
	}
	groups := map[string]*group{}
	var scanned int64
	cursor := ""
	for {
		if err := ctx.Err(); err != nil {
			return nil, scanned, err
		}
		page, err := st.Logs(ctx, Request{Matchers: ra.Log.Matchers, From: from, To: to, Filters: ra.Log.LineFilters(), Limit: 10000, Forward: true, Cursor: cursor})
		if err != nil {
			return nil, scanned, err
		}
		scanned += page.Scanned
		if scanned > budget {
			return nil, scanned, fmt.Errorf("the metric query read more than %d log lines; narrow the selector or the range", budget)
		}
		for _, l := range page.Lines {
			e := &Entry{T: l.T, Line: l.Body, Labels: l.Labels.Map()}
			if !ra.Log.Process(e) {
				continue
			}
			delete(e.Labels, "__error__")
			ls := model.FromMap(e.Labels)
			if ra.HasGroup {
				if ra.Without {
					ls = ls.Without(ra.Grouping...)
				} else {
					ls = ls.Only(ra.Grouping...)
				}
			}
			k := ls.Key()
			g := groups[k]
			if g == nil {
				g = &group{labels: ls}
				groups[k] = g
			}
			g.entries = append(g.entries, windowEntry{t: l.T, value: e.Value, bytes: len(l.Body)})
		}
		cursor = page.Cursor
		if cursor == "" {
			break
		}
	}
	rangeSec := ra.Range.Seconds()
	var out []model.Series
	for _, g := range groups {
		sort.Slice(g.entries, func(i, j int) bool { return g.entries[i].t < g.entries[j].t })
		s := model.Series{Labels: g.labels}
		for _, t := range steps {
			end := t*int64(time.Millisecond) - off
			lo := sort.Search(len(g.entries), func(i int) bool { return g.entries[i].t > end-rng })
			hi := sort.Search(len(g.entries), func(i int) bool { return g.entries[i].t > end })
			if v, ok := rangeValue(ra.Op, ra.Param, rangeSec, g.entries[lo:hi]); ok {
				s.Samples = append(s.Samples, model.Sample{T: t, V: v})
			}
		}
		if len(s.Samples) > 0 {
			out = append(out, s)
		}
	}
	if ra.Op == "absent_over_time" {
		// One series with value 1 at steps where nothing was found.
		var ls model.Labels
		for _, m := range ra.Log.Matchers {
			if m.Type == promql.MatchEqual {
				ls = ls.With(m.Name, m.Value)
			}
		}
		present := map[int64]bool{}
		for _, s := range out {
			for _, p := range s.Samples {
				present[p.T] = true
			}
		}
		s := model.Series{Labels: ls}
		for _, t := range steps {
			if !present[t] {
				s.Samples = append(s.Samples, model.Sample{T: t, V: 1})
			}
		}
		out = nil
		if len(s.Samples) > 0 {
			out = append(out, s)
		}
	}
	return out, scanned, nil
}

// Restrict adds scope matchers to every stream selector of the query.
func Restrict(q *Query, ms []*promql.Matcher) {
	if len(ms) == 0 {
		return
	}
	if q.Log != nil {
		q.Log.Matchers = append(q.Log.Matchers, ms...)
	}
	for _, ra := range q.Aggs {
		ra.Log.Matchers = append(ra.Log.Matchers, ms...)
	}
}

// FromText builds the log query Search uses for free text and labels: each
// word of text becomes a case-sensitive |= filter, as Search's contract
// describes.
func FromText(text string, labels map[string]string) (*LogExpr, error) {
	le := &LogExpr{}
	keys := make([]string, 0, len(labels))
	for k := range labels {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		m, err := promql.NewMatcher(promql.MatchEqual, k, labels[k])
		if err != nil {
			return nil, err
		}
		le.Matchers = append(le.Matchers, m)
	}
	// No labels means every stream the caller may read (the scope matchers
	// are added by Restrict).
	if t := strings.TrimSpace(text); t != "" {
		le.Pipeline = append(le.Pipeline, &LineFilter{Op: "|=", Values: []string{t}})
	}
	return le, nil
}
