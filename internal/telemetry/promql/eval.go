package promql

import (
	"context"
	"errors"
	"fmt"
	"math"
	"sort"
	"strconv"
	"time"

	"wemanageit/internal/telemetry/model"
)

// Querier reads raw series. Series must be returned with samples in time
// order covering at least [mint, maxt].
type Querier interface {
	Select(ctx context.Context, mint, maxt int64, matchers []*Matcher) ([]model.Series, error)
}

// QuerierFunc adapts a function to Querier.
type QuerierFunc func(ctx context.Context, mint, maxt int64, matchers []*Matcher) ([]model.Series, error)

func (f QuerierFunc) Select(ctx context.Context, mint, maxt int64, ms []*Matcher) ([]model.Series, error) {
	return f(ctx, mint, maxt, ms)
}

// Aggregates a range function can read from pre-aggregated data (rollups).
// Each returned sample stands for the raw samples of one bucket: its
// minimum, maximum, sum, or count. Raw samples stand for themselves (a
// count of 1).
const (
	AggMin   = "min"
	AggMax   = "max"
	AggSum   = "sum"
	AggCount = "count"
)

// AggQuerier is a Querier that can serve a bucket aggregate instead of the
// last value of each bucket when it reads rollups, so max_over_time,
// min_over_time, sum_over_time, count_over_time and avg_over_time stay
// right over downsampled data.
type AggQuerier interface {
	Querier
	SelectAgg(ctx context.Context, mint, maxt int64, matchers []*Matcher, agg string) ([]model.Series, error)
}

// AsCounts turns raw series into the count aggregate: stale markers go,
// and every other sample counts once.
func AsCounts(ss []model.Series) []model.Series {
	for i := range ss {
		kept := ss[i].Samples[:0:0]
		for _, p := range ss[i].Samples {
			if !model.IsStale(p.V) {
				kept = append(kept, model.Sample{T: p.T, V: 1})
			}
		}
		ss[i].Samples = kept
	}
	return ss
}

// Engine evaluates expressions with limits.
type Engine struct {
	Lookback   time.Duration // default 5m
	MaxSamples int64         // samples loaded per query; default 50M
	MaxSeries  int           // series in the result; default 10 000
	MaxPoints  int           // steps per series; default 11 000
}

// ErrTooManySamples and the like are budget errors.
var (
	ErrTooManySamples = errors.New("query loaded too many samples; narrow the range, the selectors or raise the step")
	ErrTooManySeries  = errors.New("query returned too many series; add label filters or aggregate")
)

// Result is an evaluated query.
type Result struct {
	Type   ValueType      `json:"resultType"`
	Series []model.Series `json:"series,omitempty"` // vector (one sample each) or matrix
	Scalar []model.Sample `json:"scalar,omitempty"`
	String string         `json:"string,omitempty"`
	// Samples is the number of raw samples read.
	Samples int64 `json:"samples"`
}

// Instant evaluates e at t (ms).
func (en *Engine) Instant(ctx context.Context, q Querier, e Expr, t int64) (*Result, error) {
	return en.Range(ctx, q, e, t, t, 0)
}

// Range evaluates e from start to end (ms) every step.
func (en *Engine) Range(ctx context.Context, q Querier, e Expr, start, end int64, step time.Duration) (*Result, error) {
	lookback := en.Lookback
	if lookback <= 0 {
		lookback = 5 * time.Minute
	}
	maxSamples := en.MaxSamples
	if maxSamples <= 0 {
		maxSamples = 50_000_000
	}
	maxPoints := en.MaxPoints
	if maxPoints <= 0 {
		maxPoints = 11000
	}
	var steps []int64
	if step <= 0 || start == end {
		steps = []int64{start}
	} else {
		if end < start {
			return nil, fmt.Errorf("end is before start")
		}
		n := (end-start)/step.Milliseconds() + 1
		if n > int64(maxPoints) {
			return nil, fmt.Errorf("exceeded maximum resolution of %d points per timeseries; raise the step", maxPoints)
		}
		for t := start; t <= end; t += step.Milliseconds() {
			steps = append(steps, t)
		}
	}
	ev := &evaluator{ctx: ctx, q: q, steps: steps, start: start, end: end, lookback: lookback.Milliseconds(),
		maxSamples: maxSamples, step: step}
	v, err := ev.eval(e)
	if err != nil {
		return nil, err
	}
	res := &Result{Type: v.t, Samples: ev.samples}
	instant := len(steps) == 1 && (step <= 0 || start == end)
	switch v.t {
	case TypeScalar:
		for i, t := range steps {
			res.Scalar = append(res.Scalar, model.Sample{T: t, V: v.scalar[i]})
		}
	case TypeString:
		res.String = v.str
	case TypeVector:
		if !instant {
			res.Type = TypeMatrix
		}
		seen := map[string]int{}
		for _, s := range v.vecs {
			var pts []model.Sample
			for i, t := range steps {
				if s.has[i] {
					pts = append(pts, model.Sample{T: t, V: s.vals[i]})
				}
			}
			if len(pts) == 0 {
				continue
			}
			k := s.labels.Key()
			if j, dup := seen[k]; dup {
				// Same label set twice is an error only if both have a
				// value at the same step.
				if overlaps(res.Series[j].Samples, pts) {
					return nil, fmt.Errorf("vector cannot contain metrics with the same labelset %s", s.labels)
				}
				res.Series[j].Samples = mergeSamples(res.Series[j].Samples, pts)
				continue
			}
			seen[k] = len(res.Series)
			res.Series = append(res.Series, model.Series{Labels: s.labels, Samples: pts})
		}
		max := en.MaxSeries
		if max <= 0 {
			max = 10000
		}
		if len(res.Series) > max {
			return nil, ErrTooManySeries
		}
		if !v.ordered {
			model.SortSeries(res.Series)
		}
	case TypeMatrix:
		return nil, fmt.Errorf("a range vector cannot be shown; wrap it in a function such as rate() or *_over_time()")
	}
	return res, nil
}

func overlaps(a, b []model.Sample) bool {
	m := map[int64]bool{}
	for _, s := range a {
		m[s.T] = true
	}
	for _, s := range b {
		if m[s.T] {
			return true
		}
	}
	return false
}

func mergeSamples(a, b []model.Sample) []model.Sample {
	out := append(append([]model.Sample(nil), a...), b...)
	sort.Slice(out, func(i, j int) bool { return out[i].T < out[j].T })
	return out
}

// vec is one series' values at each step.
type vec struct {
	labels model.Labels
	vals   []float64
	has    []bool
}

func newVec(ls model.Labels, n int) *vec {
	return &vec{labels: ls, vals: make([]float64, n), has: make([]bool, n)}
}

type value struct {
	t       ValueType
	scalar  []float64
	vecs    []*vec
	str     string
	ordered bool // sort() and sort_desc() set an order to keep
	// matrix: raw samples per series, with per-step windows
	matrix *matrix
}

type matrix struct {
	series []model.Series
	rng    int64   // ms
	ends   []int64 // the window end (eval time) for each step
}

type evaluator struct {
	ctx        context.Context
	q          Querier
	steps      []int64
	start, end int64
	step       time.Duration
	lookback   int64
	samples    int64
	maxSamples int64
	// agg is the bucket aggregate the range function being evaluated wants
	// from its matrix selector ("" for the last value).
	agg string
}

func (ev *evaluator) n() int { return len(ev.steps) }

func (ev *evaluator) eval(e Expr) (*value, error) {
	if err := ev.ctx.Err(); err != nil {
		return nil, err
	}
	switch n := e.(type) {
	case *NumberLiteral:
		s := make([]float64, ev.n())
		for i := range s {
			s[i] = n.Val
		}
		return &value{t: TypeScalar, scalar: s}, nil
	case *StringLiteral:
		return &value{t: TypeString, str: n.Val}, nil
	case *ParenExpr:
		return ev.eval(n.Expr)
	case *UnaryExpr:
		v, err := ev.eval(n.Expr)
		if err != nil {
			return nil, err
		}
		if v.t == TypeScalar {
			for i := range v.scalar {
				v.scalar[i] = -v.scalar[i]
			}
			return v, nil
		}
		for _, s := range v.vecs {
			s.labels = s.labels.Without(model.MetricName)
			for i := range s.vals {
				s.vals[i] = -s.vals[i]
			}
		}
		return v, nil
	case *VectorSelector:
		return ev.selectVector(n)
	case *MatrixSelector:
		return ev.selectMatrix(n)
	case *SubqueryExpr:
		return ev.subquery(n)
	case *BinaryExpr:
		return ev.binary(n)
	case *AggregateExpr:
		return ev.aggregate(n)
	case *Call:
		return n.Func.call(ev, n.Args)
	}
	return nil, fmt.Errorf("unsupported expression %T", e)
}

// times returns each step's evaluation time for a selector with offset and
// @ applied.
func (ev *evaluator) times(off time.Duration, at At) []int64 {
	ts := make([]int64, ev.n())
	for i, t := range ev.steps {
		switch at.Kind {
		case "time":
			t = at.T
		case "start":
			t = ev.start
		case "end":
			t = ev.end
		}
		ts[i] = t - off.Milliseconds()
	}
	return ts
}

func minMax(ts []int64) (int64, int64) {
	lo, hi := ts[0], ts[0]
	for _, t := range ts {
		if t < lo {
			lo = t
		}
		if t > hi {
			hi = t
		}
	}
	return lo, hi
}

func (ev *evaluator) load(mint, maxt int64, ms []*Matcher) ([]model.Series, error) {
	return ev.loadAgg(mint, maxt, ms, "")
}

// loadAgg reads series, as a bucket aggregate when agg is set.
func (ev *evaluator) loadAgg(mint, maxt int64, ms []*Matcher, agg string) ([]model.Series, error) {
	var ss []model.Series
	var err error
	if aq, ok := ev.q.(AggQuerier); ok && agg != "" {
		ss, err = aq.SelectAgg(ev.ctx, mint, maxt, ms, agg)
	} else {
		ss, err = ev.q.Select(ev.ctx, mint, maxt, ms)
		if err == nil && agg == AggCount {
			ss = AsCounts(ss)
		}
	}
	if err != nil {
		return nil, err
	}
	for _, s := range ss {
		ev.samples += int64(len(s.Samples))
	}
	if ev.samples > ev.maxSamples {
		return nil, ErrTooManySamples
	}
	return ss, nil
}

func (ev *evaluator) selectVector(vs *VectorSelector) (*value, error) {
	ts := ev.times(vs.Offset, vs.At)
	lo, hi := minMax(ts)
	ss, err := ev.load(lo-ev.lookback+1, hi, vs.Matchers)
	if err != nil {
		return nil, err
	}
	out := &value{t: TypeVector}
	for _, s := range ss {
		v := newVec(s.Labels, ev.n())
		any := false
		for i, t := range ts {
			// Latest sample in (t-lookback, t].
			j := sort.Search(len(s.Samples), func(k int) bool { return s.Samples[k].T > t }) - 1
			if j < 0 || s.Samples[j].T <= t-ev.lookback {
				continue
			}
			if model.IsStale(s.Samples[j].V) {
				continue
			}
			v.vals[i], v.has[i] = s.Samples[j].V, true
			any = true
		}
		if any {
			out.vecs = append(out.vecs, v)
		}
	}
	return out, nil
}

// selectWithTimes returns the selected sample's timestamp at each step,
// for timestamp().
func (ev *evaluator) selectTimes(vs *VectorSelector) (*value, error) {
	ts := ev.times(vs.Offset, vs.At)
	lo, hi := minMax(ts)
	ss, err := ev.load(lo-ev.lookback+1, hi, vs.Matchers)
	if err != nil {
		return nil, err
	}
	out := &value{t: TypeVector}
	for _, s := range ss {
		v := newVec(s.Labels.Without(model.MetricName), ev.n())
		any := false
		for i, t := range ts {
			j := sort.Search(len(s.Samples), func(k int) bool { return s.Samples[k].T > t }) - 1
			if j < 0 || s.Samples[j].T <= t-ev.lookback || model.IsStale(s.Samples[j].V) {
				continue
			}
			v.vals[i], v.has[i] = float64(s.Samples[j].T)/1000, true
			any = true
		}
		if any {
			out.vecs = append(out.vecs, v)
		}
	}
	return out, nil
}

func (ev *evaluator) selectMatrix(ms *MatrixSelector) (*value, error) {
	ts := ev.times(ms.Selector.Offset, ms.Selector.At)
	lo, hi := minMax(ts)
	rng := ms.Range.Milliseconds()
	ss, err := ev.loadAgg(lo-rng+1, hi, ms.Selector.Matchers, ev.agg)
	if err != nil {
		return nil, err
	}
	// Stale markers are not part of windows.
	for i := range ss {
		kept := ss[i].Samples[:0:0]
		for _, p := range ss[i].Samples {
			if !model.IsStale(p.V) {
				kept = append(kept, p)
			}
		}
		ss[i].Samples = kept
	}
	return &value{t: TypeMatrix, matrix: &matrix{series: ss, rng: rng, ends: ts}}, nil
}

func (ev *evaluator) subquery(sq *SubqueryExpr) (*value, error) {
	step := sq.Step
	if step <= 0 {
		step = ev.step
		if step <= 0 {
			step = time.Minute
		}
	}
	ends := ev.times(sq.Offset, sq.At)
	lo, hi := minMax(ends)
	rng := sq.Range.Milliseconds()
	sm := step.Milliseconds()
	// Inner steps aligned to multiples of the step, inside (lo-range, hi].
	first := (lo - rng) / sm * sm
	if first <= lo-rng {
		first += sm
	}
	var inner []int64
	for t := first; t <= hi; t += sm {
		inner = append(inner, t)
	}
	if len(inner) > 1_000_000 {
		return nil, fmt.Errorf("subquery needs too many steps; use a larger step")
	}
	if len(inner) == 0 {
		return &value{t: TypeMatrix, matrix: &matrix{rng: rng, ends: ends}}, nil
	}
	sub := &evaluator{ctx: ev.ctx, q: ev.q, steps: inner, start: inner[0], end: inner[len(inner)-1],
		step: step, lookback: ev.lookback, maxSamples: ev.maxSamples - ev.samples}
	v, err := sub.eval(sq.Expr)
	ev.samples += sub.samples
	if err != nil {
		return nil, err
	}
	var ss []model.Series
	for _, s := range v.vecs {
		var pts []model.Sample
		for i, t := range inner {
			if s.has[i] {
				pts = append(pts, model.Sample{T: t, V: s.vals[i]})
			}
		}
		if len(pts) > 0 {
			ss = append(ss, model.Series{Labels: s.labels, Samples: pts})
		}
	}
	return &value{t: TypeMatrix, matrix: &matrix{series: ss, rng: rng, ends: ends}}, nil
}

// window returns the samples of s in (end-rng, end].
func window(s []model.Sample, end, rng int64) []model.Sample {
	lo := sort.Search(len(s), func(k int) bool { return s[k].T > end-rng })
	hi := sort.Search(len(s), func(k int) bool { return s[k].T > end })
	return s[lo:hi]
}

// signature is the identity used to match series in binary operations.
func signature(ls model.Labels, on bool, names []string) string {
	if on {
		return ls.Only(names...).Key()
	}
	return ls.Without(append([]string{model.MetricName}, names...)...).Key()
}

func dropsName(op string, returnBool bool) bool {
	switch op {
	case "+", "-", "*", "/", "%", "^", "atan2":
		return true
	}
	return isComparison(op) && returnBool
}

func arith(op string, l, r float64) (float64, bool) {
	switch op {
	case "+":
		return l + r, true
	case "-":
		return l - r, true
	case "*":
		return l * r, true
	case "/":
		return l / r, true
	case "%":
		return math.Mod(l, r), true
	case "^":
		return math.Pow(l, r), true
	case "atan2":
		return math.Atan2(l, r), true
	case "==":
		return b2f(l == r), l == r
	case "!=":
		return b2f(l != r), l != r
	case ">":
		return b2f(l > r), l > r
	case "<":
		return b2f(l < r), l < r
	case ">=":
		return b2f(l >= r), l >= r
	case "<=":
		return b2f(l <= r), l <= r
	}
	return 0, false
}

func b2f(b bool) float64 {
	if b {
		return 1
	}
	return 0
}

func (ev *evaluator) binary(b *BinaryExpr) (*value, error) {
	l, err := ev.eval(b.LHS)
	if err != nil {
		return nil, err
	}
	r, err := ev.eval(b.RHS)
	if err != nil {
		return nil, err
	}
	switch {
	case l.t == TypeScalar && r.t == TypeScalar:
		out := make([]float64, ev.n())
		for i := range out {
			out[i], _ = arith(b.Op, l.scalar[i], r.scalar[i])
		}
		return &value{t: TypeScalar, scalar: out}, nil
	case l.t == TypeVector && r.t == TypeScalar:
		return ev.vectorScalar(b, l, r.scalar, false), nil
	case l.t == TypeScalar && r.t == TypeVector:
		return ev.vectorScalar(b, r, l.scalar, true), nil
	}
	if isSetOp(b.Op) {
		return ev.setOp(b, l, r), nil
	}
	return ev.vectorVector(b, l, r)
}

func (ev *evaluator) vectorScalar(b *BinaryExpr, v *value, s []float64, scalarLeft bool) *value {
	cmp := isComparison(b.Op)
	drop := dropsName(b.Op, b.ReturnBool)
	for _, x := range v.vecs {
		if drop {
			x.labels = x.labels.Without(model.MetricName)
		}
		for i := range x.vals {
			if !x.has[i] {
				continue
			}
			lv, rv := x.vals[i], s[i]
			if scalarLeft {
				lv, rv = rv, lv
			}
			res, keep := arith(b.Op, lv, rv)
			switch {
			case cmp && b.ReturnBool:
				x.vals[i] = res
			case cmp:
				if !keep {
					x.has[i] = false
				}
			default:
				x.vals[i] = res
			}
		}
	}
	return v
}

func (ev *evaluator) matchOpts(b *BinaryExpr) (bool, []string) {
	if b.Matching == nil {
		return false, nil
	}
	return b.Matching.On, b.Matching.Labels
}

func (ev *evaluator) setOp(b *BinaryExpr, l, r *value) *value {
	on, names := ev.matchOpts(b)
	// Signatures present on the right at each step.
	rightAt := make([]map[string]bool, ev.n())
	for i := range rightAt {
		rightAt[i] = map[string]bool{}
	}
	for _, x := range r.vecs {
		sig := signature(x.labels, on, names)
		for i, h := range x.has {
			if h {
				rightAt[i][sig] = true
			}
		}
	}
	switch b.Op {
	case "and", "unless":
		want := b.Op == "and"
		for _, x := range l.vecs {
			sig := signature(x.labels, on, names)
			for i := range x.has {
				if x.has[i] && rightAt[i][sig] != want {
					x.has[i] = false
				}
			}
		}
		return l
	default: // or
		leftAt := make([]map[string]bool, ev.n())
		for i := range leftAt {
			leftAt[i] = map[string]bool{}
		}
		for _, x := range l.vecs {
			sig := signature(x.labels, on, names)
			for i, h := range x.has {
				if h {
					leftAt[i][sig] = true
				}
			}
		}
		out := &value{t: TypeVector, vecs: l.vecs}
		for _, x := range r.vecs {
			sig := signature(x.labels, on, names)
			for i := range x.has {
				if x.has[i] && leftAt[i][sig] {
					x.has[i] = false
				}
			}
			out.vecs = append(out.vecs, x)
		}
		return out
	}
}

func (ev *evaluator) vectorVector(b *BinaryExpr, l, r *value) (*value, error) {
	m := b.Matching
	if m == nil {
		m = &VectorMatching{Card: "one-to-one"}
	}
	lhs, rhs := l.vecs, r.vecs
	if m.Card == "one-to-many" {
		lhs, rhs = rhs, lhs
	}
	on, names := m.On, m.Labels
	// The "one" side by signature.
	type entry struct{ v *vec }
	rightBySig := map[string][]*vec{}
	for _, x := range rhs {
		sig := signature(x.labels, on, names)
		rightBySig[sig] = append(rightBySig[sig], x)
	}
	drop := dropsName(b.Op, b.ReturnBool)
	cmp := isComparison(b.Op)
	results := map[string]*vec{}
	var order []string
	// Each output label set may only receive one value per step.
	for _, x := range lhs {
		sig := signature(x.labels, on, names)
		cands := rightBySig[sig]
		if len(cands) == 0 {
			continue
		}
		for i := range x.has {
			if !x.has[i] {
				continue
			}
			var match *vec
			for _, c := range cands {
				if c.has[i] {
					if match != nil {
						return nil, fmt.Errorf("found duplicate series for the match group %s on the %s hand-side of the operation; many-to-many matching not allowed: matching labels must be unique on one side",
							labelsForSig(c.labels, on, names), side(m.Card != "one-to-many"))
					}
					match = c
				}
			}
			if match == nil {
				continue
			}
			lv, rv := x.vals[i], match.vals[i]
			if m.Card == "one-to-many" {
				lv, rv = rv, lv
			}
			res, keep := arith(b.Op, lv, rv)
			if cmp && !b.ReturnBool {
				if !keep {
					continue
				}
				res = lv // the left operand's value, as Prometheus does
			}
			ls := resultLabels(x.labels, match.labels, m, drop)
			k := ls.Key()
			out, ok := results[k]
			if !ok {
				out = newVec(ls, ev.n())
				results[k] = out
				order = append(order, k)
			} else if out.has[i] {
				if m.Card == "one-to-one" {
					return nil, fmt.Errorf("multiple matches for labels: many-to-one matching must be explicit (group_left/group_right)")
				}
				return nil, fmt.Errorf("multiple matches for labels: grouping labels must ensure unique matches")
			}
			out.vals[i], out.has[i] = res, true
		}
	}
	v := &value{t: TypeVector}
	for _, k := range order {
		v.vecs = append(v.vecs, results[k])
	}
	return v, nil
}

func side(left bool) string {
	if left {
		return "right"
	}
	return "left"
}

func labelsForSig(ls model.Labels, on bool, names []string) model.Labels {
	if on {
		return ls.Only(names...)
	}
	return ls.Without(append([]string{model.MetricName}, names...)...)
}

func resultLabels(l, r model.Labels, m *VectorMatching, drop bool) model.Labels {
	out := l.Copy()
	if drop {
		out = out.Without(model.MetricName)
	}
	if m.Card == "one-to-one" {
		if m.On {
			out = out.Only(m.Labels...)
		} else if len(m.Labels) > 0 {
			out = out.Without(m.Labels...)
		}
	}
	for _, name := range m.Include {
		out = out.With(name, r.Get(name))
	}
	return out
}

// groupLabels is the output label set of an aggregation.
func groupLabels(ls model.Labels, by []string, without bool) model.Labels {
	if without {
		return ls.Without(append([]string{model.MetricName}, by...)...)
	}
	return ls.Only(by...)
}

func (ev *evaluator) aggregate(a *AggregateExpr) (*value, error) {
	v, err := ev.eval(a.Expr)
	if err != nil {
		return nil, err
	}
	var param *value
	if a.Param != nil {
		if param, err = ev.eval(a.Param); err != nil {
			return nil, err
		}
	}
	n := ev.n()
	type group struct {
		labels  model.Labels
		members []*vec
	}
	groups := map[string]*group{}
	var order []string
	for _, x := range v.vecs {
		ls := groupLabels(x.labels, a.Grouping, a.Without)
		k := ls.Key()
		g := groups[k]
		if g == nil {
			g = &group{labels: ls}
			groups[k] = g
			order = append(order, k)
		}
		g.members = append(g.members, x)
	}
	out := &value{t: TypeVector}
	switch a.Op {
	case "topk", "bottomk":
		keep := map[*vec][]bool{}
		for _, k := range order {
			g := groups[k]
			for i := 0; i < n; i++ {
				kf := param.scalar[i]
				if math.IsNaN(kf) || kf < 1 {
					continue
				}
				var present []*vec
				for _, x := range g.members {
					if x.has[i] {
						present = append(present, x)
					}
				}
				sort.SliceStable(present, func(p, q int) bool {
					vp, vq := present[p].vals[i], present[q].vals[i]
					if a.Op == "topk" {
						return vp > vq || !math.IsNaN(vp) && math.IsNaN(vq)
					}
					return vp < vq || !math.IsNaN(vp) && math.IsNaN(vq)
				})
				kk := int(math.Min(kf, float64(len(present))))
				for _, x := range present[:kk] {
					if keep[x] == nil {
						keep[x] = make([]bool, n)
					}
					keep[x][i] = true
				}
			}
		}
		for _, k := range order {
			var kept []*vec
			for _, x := range groups[k].members {
				if mask, ok := keep[x]; ok {
					y := newVec(x.labels, n)
					for i := range mask {
						if mask[i] {
							y.vals[i], y.has[i] = x.vals[i], true
						}
					}
					kept = append(kept, y)
				}
			}
			// An instant query keeps each group's order, largest first for
			// topk and smallest first for bottomk, as Prometheus does.
			if n == 1 {
				sort.SliceStable(kept, func(p, q int) bool {
					vp, vq := kept[p].vals[0], kept[q].vals[0]
					if a.Op == "topk" {
						return vp > vq || !math.IsNaN(vp) && math.IsNaN(vq)
					}
					return vp < vq || !math.IsNaN(vp) && math.IsNaN(vq)
				})
			}
			out.vecs = append(out.vecs, kept...)
		}
		out.ordered = n == 1
		return out, nil
	case "limitk", "limit_ratio":
		// Series keep their labels and values; limitk keeps the first k
		// series of each group at each step (in label order), limit_ratio a
		// share of series chosen by a hash of their labels, so the same
		// series are kept at every step and limit_ratio(r) with
		// limit_ratio(r-1) together keep every series.
		for _, k := range order {
			g := groups[k]
			members := append([]*vec(nil), g.members...)
			sort.SliceStable(members, func(p, q int) bool { return members[p].labels.Key() < members[q].labels.Key() })
			ys := make([]*vec, len(members))
			offs := make([]float64, len(members))
			for j, x := range members {
				ys[j] = newVec(x.labels, n)
				if a.Op == "limit_ratio" {
					offs[j] = hashOffset(x.labels)
				}
			}
			for i := 0; i < n; i++ {
				taken := 0
				for j, x := range members {
					if !x.has[i] {
						continue
					}
					var keep bool
					if a.Op == "limit_ratio" {
						r := math.Max(-1, math.Min(1, param.scalar[i]))
						keep = r >= 0 && offs[j] < r || r < 0 && offs[j] >= 1+r
					} else {
						kf := param.scalar[i]
						keep = !math.IsNaN(kf) && float64(taken) < math.Floor(kf)
						taken++
					}
					if keep {
						ys[j].vals[i], ys[j].has[i] = x.vals[i], true
					}
				}
			}
			for _, y := range ys {
				for _, h := range y.has {
					if h {
						out.vecs = append(out.vecs, y)
						break
					}
				}
			}
		}
		return out, nil
	case "count_values":
		label := param.str
		if !validLabelName(label) {
			return nil, fmt.Errorf("invalid label name %q in count_values()", label)
		}
		res := map[string]*vec{}
		var keys []string
		for _, k := range order {
			g := groups[k]
			for i := 0; i < n; i++ {
				for _, x := range g.members {
					if !x.has[i] {
						continue
					}
					ls := g.labels.With(label, strconv.FormatFloat(x.vals[i], 'f', -1, 64))
					key := ls.Key()
					y := res[key]
					if y == nil {
						y = newVec(ls, n)
						res[key] = y
						keys = append(keys, key)
					}
					y.vals[i]++
					y.has[i] = true
				}
			}
		}
		for _, k := range keys {
			out.vecs = append(out.vecs, res[k])
		}
		return out, nil
	}
	for _, k := range order {
		g := groups[k]
		y := newVec(g.labels, n)
		for i := 0; i < n; i++ {
			var vals []float64
			for _, x := range g.members {
				if x.has[i] {
					vals = append(vals, x.vals[i])
				}
			}
			if len(vals) == 0 {
				continue
			}
			var r float64
			switch a.Op {
			case "sum":
				r = kahanSum(vals)
			case "avg":
				r = kahanSum(vals) / float64(len(vals))
			case "count":
				r = float64(len(vals))
			case "group":
				r = 1
			case "min":
				r = vals[0]
				for _, x := range vals[1:] {
					if x < r || math.IsNaN(r) {
						r = x
					}
				}
			case "max":
				r = vals[0]
				for _, x := range vals[1:] {
					if x > r || math.IsNaN(r) {
						r = x
					}
				}
			case "stddev", "stdvar":
				r = variance(vals)
				if a.Op == "stddev" {
					r = math.Sqrt(r)
				}
			case "quantile":
				r = quantile(param.scalar[i], vals)
			}
			y.vals[i], y.has[i] = r, true
		}
		out.vecs = append(out.vecs, y)
	}
	return out, nil
}

// hashOffset places a label set in [0, 1), for limit_ratio.
func hashOffset(ls model.Labels) float64 {
	h := ls.Hash()
	var u uint64
	for _, b := range h[:8] {
		u = u<<8 | uint64(b)
	}
	return float64(u>>11) / float64(1<<53)
}

func kahanSum(vs []float64) float64 {
	var sum, c float64
	for _, v := range vs {
		t := sum + v
		if math.IsInf(t, 0) {
			c = 0
		} else if math.Abs(sum) >= math.Abs(v) {
			c += (sum - t) + v
		} else {
			c += (v - t) + sum
		}
		sum = t
	}
	if math.IsInf(sum, 0) {
		return sum
	}
	return sum + c
}

func variance(vs []float64) float64 {
	var mean, m2 float64
	for i, v := range vs {
		d := v - mean
		mean += d / float64(i+1)
		m2 += d * (v - mean)
	}
	return m2 / float64(len(vs))
}

// quantile is Prometheus' linear interpolation between closest ranks.
func quantile(q float64, vs []float64) float64 {
	if len(vs) == 0 || math.IsNaN(q) {
		return math.NaN()
	}
	if q < 0 {
		return math.Inf(-1)
	}
	if q > 1 {
		return math.Inf(1)
	}
	s := append([]float64(nil), vs...)
	sort.Float64s(s)
	n := float64(len(s))
	rank := q * (n - 1)
	lo := math.Max(0, math.Floor(rank))
	hi := math.Min(n-1, lo+1)
	w := rank - math.Floor(rank)
	return s[int(lo)]*(1-w) + s[int(hi)]*w
}

// rangeAggs are the range functions that read a bucket aggregate when
// their argument is a plain selector over stored data.
var rangeAggs = map[string]string{
	"max_over_time":   AggMax,
	"min_over_time":   AggMin,
	"sum_over_time":   AggSum,
	"count_over_time": AggCount,
}

// evalMatrix evaluates a range function's matrix argument, asking for the
// bucket aggregate agg when it is a plain selector (a subquery's samples
// are computed, not stored). counted reports that samples are counts.
func (ev *evaluator) evalMatrix(e Expr, agg string) (*value, bool, error) {
	ms, ok := e.(*MatrixSelector)
	if !ok || agg == "" {
		v, err := ev.eval(e)
		return v, false, err
	}
	prev := ev.agg
	ev.agg = agg
	defer func() { ev.agg = prev }()
	v, err := ev.selectMatrix(ms)
	return v, agg == AggCount, err
}

// sumSamples adds sample values with compensated summation.
func sumSamples(s []model.Sample) float64 {
	vs := make([]float64, len(s))
	for i, p := range s {
		vs[i] = p.V
	}
	return kahanSum(vs)
}
