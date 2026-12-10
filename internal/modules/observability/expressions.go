package observability

// Server-side expressions for alert and recording rules, following
// Grafana's (§6.6): math, reduce, resample, threshold and classic
// conditions. Everything here is pure: it works on values already read
// from data sources, so it is unit-tested without a database.

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
	"time"

	"wemanageit/internal/telemetry/model"
	"wemanageit/internal/telemetry/promql"
)

// exprDatasource is the data source UID of an expression query.
const exprDatasource = "__expr__"

// evSeries is one series: labels and points (a "number" has one point).
type evSeries struct {
	Labels map[string]string
	T      []int64
	V      []float64
}

// evValue is a query's or an expression's result: a scalar, or series.
type evValue struct {
	Scalar *float64
	Series []evSeries
}

func scalarValue(v float64) evValue { return evValue{Scalar: &v} }

// empty reports whether the value holds no data.
func (v evValue) empty() bool { return v.Scalar == nil && len(v.Series) == 0 }

// exprSpec is an expression query's model (Grafana's shape).
type exprSpec struct {
	Type       string `json:"type"`
	Expression string `json:"expression"`
	Reducer    string `json:"reducer"`
	Settings   struct {
		Mode             string   `json:"mode"`
		ReplaceWithValue *float64 `json:"replaceWithValue"`
	} `json:"settings"`
	Window      string          `json:"window"`
	Downsampler string          `json:"downsampler"`
	Upsampler   string          `json:"upsampler"`
	Conditions  []exprCondition `json:"conditions"`

	math exprNode
	// hidden is set for a panel expression that is not shown.
	hidden bool
}

// exprCondition is a threshold condition or a classic condition.
type exprCondition struct {
	Evaluator       evaluatorSpec  `json:"evaluator"`
	UnloadEvaluator *evaluatorSpec `json:"unloadEvaluator,omitempty"`
	Operator        struct {
		Type string `json:"type"`
	} `json:"operator"`
	Query struct {
		Params []string `json:"params"`
	} `json:"query"`
	Reducer struct {
		Type string `json:"type"`
	} `json:"reducer"`
}

// evaluatorSpec compares a value with parameters.
type evaluatorSpec struct {
	Type   string    `json:"type"`
	Params []float64 `json:"params"`
}

// refName strips $ and braces: "$A", "${A}" and "A" all name A.
func refName(s string) string {
	s = strings.TrimSpace(s)
	s = strings.TrimPrefix(s, "$")
	s = strings.TrimPrefix(s, "{")
	s = strings.TrimSuffix(s, "}")
	return strings.TrimSpace(s)
}

// parseExpr reads and checks an expression model.
func parseExpr(raw json.RawMessage) (*exprSpec, error) {
	var e exprSpec
	if err := json.Unmarshal(raw, &e); err != nil {
		return nil, errors.New("the expression cannot be read")
	}
	e.Type = strings.ToLower(e.Type)
	switch e.Type {
	case "math":
		n, err := parseMath(e.Expression)
		if err != nil {
			return nil, err
		}
		e.math = n
	case "reduce":
		if refName(e.Expression) == "" {
			return nil, errors.New("reduce: choose the input")
		}
		if !reducers[strings.ToLower(e.Reducer)] {
			return nil, fmt.Errorf("reduce: unknown function %q (last, mean, min, max, sum, count)", e.Reducer)
		}
		switch e.Settings.Mode {
		case "", "strict", "dropNN", "replaceNN":
		default:
			return nil, fmt.Errorf("reduce: unknown mode %q (strict, dropNN, replaceNN)", e.Settings.Mode)
		}
		if e.Settings.Mode == "replaceNN" && e.Settings.ReplaceWithValue == nil {
			return nil, errors.New("reduce: replaceNN needs replaceWithValue")
		}
	case "resample":
		if refName(e.Expression) == "" {
			return nil, errors.New("resample: choose the input")
		}
		d, err := promql.ParseDuration(e.Window)
		if err != nil || d < time.Second {
			return nil, fmt.Errorf("resample: window %q is not a duration of at least 1s", e.Window)
		}
		if !downsamplers[e.Downsampler] {
			return nil, fmt.Errorf("resample: unknown downsampler %q", e.Downsampler)
		}
		if !upsamplers[e.Upsampler] {
			return nil, fmt.Errorf("resample: unknown upsampler %q", e.Upsampler)
		}
	case "threshold":
		if refName(e.Expression) == "" {
			return nil, errors.New("threshold: choose the input")
		}
		if len(e.Conditions) == 0 {
			return nil, errors.New("threshold: add a condition")
		}
		c := e.Conditions[0]
		if err := checkEvaluator(c.Evaluator, false); err != nil {
			return nil, fmt.Errorf("threshold: %w", err)
		}
		if c.UnloadEvaluator != nil {
			if err := checkEvaluator(*c.UnloadEvaluator, false); err != nil {
				return nil, fmt.Errorf("threshold recovery: %w", err)
			}
		}
	case "classic_conditions":
		if len(e.Conditions) == 0 {
			return nil, errors.New("classic condition: add a condition")
		}
		for i, c := range e.Conditions {
			if len(c.Query.Params) == 0 || refName(c.Query.Params[0]) == "" {
				return nil, fmt.Errorf("classic condition %d: choose a query", i+1)
			}
			if err := checkEvaluator(c.Evaluator, true); err != nil {
				return nil, fmt.Errorf("classic condition %d: %w", i+1, err)
			}
			if c.Reducer.Type != "" && !classicReducers[c.Reducer.Type] {
				return nil, fmt.Errorf("classic condition %d: unknown reducer %q", i+1, c.Reducer.Type)
			}
			switch strings.ToLower(c.Operator.Type) {
			case "", "and", "or":
			default:
				return nil, fmt.Errorf("classic condition %d: operator must be and or or", i+1)
			}
		}
	case "sql":
		return nil, errors.New("SQL expressions are not supported yet")
	default:
		return nil, fmt.Errorf("unknown expression type %q", e.Type)
	}
	return &e, nil
}

// refs lists the refIds an expression reads.
func (e *exprSpec) refs() []string {
	switch e.Type {
	case "math":
		var out []string
		e.math.vars(&out)
		return out
	case "classic_conditions":
		var out []string
		for _, c := range e.Conditions {
			if len(c.Query.Params) > 0 {
				out = append(out, refName(c.Query.Params[0]))
			}
		}
		return out
	}
	return []string{refName(e.Expression)}
}

// exprContext is what an expression needs besides its inputs.
type exprContext struct {
	From, To time.Time
	// Loaded holds the label keys (labelKey) of series whose instance is
	// firing, for threshold recovery (hysteresis).
	Loaded map[string]bool
}

// eval runs the expression over the results computed so far.
func (e *exprSpec) eval(vars map[string]evValue, c exprContext) (evValue, error) {
	in := func() (evValue, error) {
		name := refName(e.Expression)
		v, ok := vars[name]
		if !ok {
			return evValue{}, fmt.Errorf("%s has no result", name)
		}
		return v, nil
	}
	switch e.Type {
	case "math":
		return e.math.eval(vars)
	case "reduce":
		v, err := in()
		if err != nil {
			return v, err
		}
		return reduceValue(v, strings.ToLower(e.Reducer), e.Settings.Mode, e.Settings.ReplaceWithValue, c.To), nil
	case "resample":
		v, err := in()
		if err != nil {
			return v, err
		}
		w, _ := promql.ParseDuration(e.Window)
		return resampleValue(v, w, e.Downsampler, e.Upsampler, c.From, c.To), nil
	case "threshold":
		v, err := in()
		if err != nil {
			return v, err
		}
		cond := e.Conditions[0]
		return thresholdValue(v, cond.Evaluator, cond.UnloadEvaluator, c.Loaded), nil
	case "classic_conditions":
		return classicValue(e.Conditions, vars)
	}
	return evValue{}, fmt.Errorf("unknown expression type %q", e.Type)
}

// ---- frames to values ----

func toFloat(v any) (float64, bool) {
	switch x := v.(type) {
	case nil:
		return math.NaN(), true
	case float64:
		return x, true
	case *float64:
		if x == nil {
			return math.NaN(), true
		}
		return *x, true
	case float32:
		return float64(x), true
	case int:
		return float64(x), true
	case int64:
		return float64(x), true
	case int32:
		return float64(x), true
	case uint64:
		return float64(x), true
	case json.Number:
		f, err := x.Float64()
		return f, err == nil
	case bool:
		if x {
			return 1, true
		}
		return 0, true
	case string:
		f, err := strconv.ParseFloat(x, 64)
		return f, err == nil
	}
	return 0, false
}

func toMillis(v any) (int64, bool) {
	switch x := v.(type) {
	case int64:
		return x, true
	case int:
		return int64(x), true
	case float64:
		return int64(x), true
	case json.Number:
		n, err := x.Int64()
		return n, err == nil
	case time.Time:
		return x.UnixMilli(), true
	case string:
		if t, err := time.Parse(time.RFC3339Nano, x); err == nil {
			return t.UnixMilli(), true
		}
	}
	return 0, false
}

// framesToValue turns data frames into series: each number field of a
// time series frame is a series; a table without a time column gives one
// number per row and number column, labelled by its string columns.
func framesToValue(frames []model.Frame, at time.Time) evValue {
	var out evValue
	for _, f := range frames {
		if f.Meta.Type == "logs" || f.Meta.Type == "trace" {
			continue
		}
		timeIdx := -1
		var nums, strs []int
		for i, fl := range f.Fields {
			switch fl.Type {
			case model.FieldTime:
				if timeIdx < 0 {
					timeIdx = i
				}
			case model.FieldNumber:
				nums = append(nums, i)
			case model.FieldString:
				strs = append(strs, i)
			}
		}
		if len(nums) == 0 {
			continue
		}
		if timeIdx >= 0 && len(strs) == 0 {
			for _, ni := range nums {
				fl := f.Fields[ni]
				s := evSeries{Labels: map[string]string{}}
				for k, v := range fl.Labels {
					s.Labels[k] = v
				}
				if len(fl.Labels) == 0 && len(nums) > 1 {
					s.Labels["name"] = fl.Name
				}
				for row, v := range fl.Values {
					t, ok := toMillis(f.Fields[timeIdx].Values[row])
					if !ok {
						continue
					}
					x, ok := toFloat(v)
					if !ok {
						x = math.NaN()
					}
					s.T = append(s.T, t)
					s.V = append(s.V, x)
				}
				out.Series = append(out.Series, s)
			}
			continue
		}
		// A table: one number per row and number column.
		n := f.Len()
		for row := 0; row < n; row++ {
			ls := map[string]string{}
			for _, si := range strs {
				if v, ok := f.Fields[si].Values[row].(string); ok {
					ls[f.Fields[si].Name] = v
				}
			}
			t := at.UnixMilli()
			if timeIdx >= 0 {
				if tt, ok := toMillis(f.Fields[timeIdx].Values[row]); ok {
					t = tt
				}
			}
			for _, ni := range nums {
				s := evSeries{Labels: copyLabels(ls), T: []int64{t}}
				if len(nums) > 1 {
					s.Labels["name"] = f.Fields[ni].Name
				}
				x, ok := toFloat(f.Fields[ni].Values[row])
				if !ok {
					x = math.NaN()
				}
				s.V = []float64{x}
				out.Series = append(out.Series, s)
			}
		}
	}
	return out
}

func copyLabels(m map[string]string) map[string]string {
	out := make(map[string]string, len(m))
	for k, v := range m {
		out[k] = v
	}
	return out
}

// labelKey is a canonical string for a label set.
func labelKey(m map[string]string) string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var b strings.Builder
	for _, k := range keys {
		b.WriteString(k)
		b.WriteByte('=')
		b.WriteString(m[k])
		b.WriteByte(0)
	}
	return b.String()
}

// ---- reduce ----

var reducers = map[string]bool{"last": true, "mean": true, "min": true, "max": true, "sum": true, "count": true}

func reduceValue(v evValue, fn, mode string, replace *float64, at time.Time) evValue {
	if v.Scalar != nil {
		return v
	}
	out := evValue{Series: []evSeries{}}
	for _, s := range v.Series {
		vals := make([]float64, 0, len(s.V))
		for _, x := range s.V {
			bad := math.IsNaN(x) || math.IsInf(x, 0)
			switch {
			case bad && mode == "dropNN":
				continue
			case bad && mode == "replaceNN" && replace != nil:
				x = *replace
			}
			vals = append(vals, x)
		}
		t := at.UnixMilli()
		if len(s.T) > 0 {
			t = s.T[len(s.T)-1]
		}
		out.Series = append(out.Series, evSeries{Labels: copyLabels(s.Labels), T: []int64{t}, V: []float64{reduceFloats(vals, fn)}})
	}
	return out
}

// reduceFloats applies a reducer; NaN propagates (strict mode).
func reduceFloats(vals []float64, fn string) float64 {
	switch fn {
	case "count":
		return float64(len(vals))
	case "sum":
		s := 0.0
		for _, x := range vals {
			s += x
		}
		return s
	}
	if len(vals) == 0 {
		return math.NaN()
	}
	switch fn {
	case "last":
		return vals[len(vals)-1]
	case "mean", "avg":
		s := 0.0
		for _, x := range vals {
			s += x
		}
		return s / float64(len(vals))
	case "min", "max":
		r := vals[0]
		for _, x := range vals[1:] {
			if math.IsNaN(x) {
				return x
			}
			if (fn == "min" && x < r) || (fn == "max" && x > r) {
				r = x
			}
		}
		return r
	case "median":
		c := append([]float64(nil), vals...)
		sort.Float64s(c)
		if len(c)%2 == 1 {
			return c[len(c)/2]
		}
		return (c[len(c)/2-1] + c[len(c)/2]) / 2
	}
	return math.NaN()
}

// ---- resample ----

var downsamplers = map[string]bool{"mean": true, "min": true, "max": true, "sum": true, "last": true}
var upsamplers = map[string]bool{"pad": true, "backfilling": true, "fillna": true}

func resampleValue(v evValue, window time.Duration, down, up string, from, to time.Time) evValue {
	if v.Scalar != nil || window <= 0 {
		return v
	}
	w := window.Milliseconds()
	end := to.UnixMilli()
	start := from.UnixMilli()
	var stamps []int64
	for t := end; t >= start && len(stamps) < 11000; t -= w {
		stamps = append(stamps, t)
	}
	for i, j := 0, len(stamps)-1; i < j; i, j = i+1, j-1 {
		stamps[i], stamps[j] = stamps[j], stamps[i]
	}
	out := evValue{Series: []evSeries{}}
	for _, s := range v.Series {
		ns := evSeries{Labels: copyLabels(s.Labels), T: stamps, V: make([]float64, len(stamps))}
		filled := make([]bool, len(stamps))
		for i, t := range stamps {
			var bucket []float64
			for k, pt := range s.T {
				if pt > t-w && pt <= t {
					bucket = append(bucket, s.V[k])
				}
			}
			if len(bucket) > 0 {
				ns.V[i] = reduceFloats(bucket, down)
				filled[i] = true
			} else {
				ns.V[i] = math.NaN()
			}
		}
		switch up {
		case "pad":
			for i := 1; i < len(ns.V); i++ {
				if !filled[i] && (filled[i-1] || !math.IsNaN(ns.V[i-1])) {
					ns.V[i] = ns.V[i-1]
				}
			}
		case "backfilling":
			for i := len(ns.V) - 2; i >= 0; i-- {
				if !filled[i] && (filled[i+1] || !math.IsNaN(ns.V[i+1])) {
					ns.V[i] = ns.V[i+1]
				}
			}
		}
		out.Series = append(out.Series, ns)
	}
	return out
}

// ---- threshold ----

func checkEvaluator(e evaluatorSpec, classic bool) error {
	need := 1
	switch e.Type {
	case "gt", "lt", "ge", "le", "eq", "ne":
	case "within_range", "outside_range", "within_range_included", "outside_range_included":
		need = 2
	case "no_value":
		if !classic {
			return errors.New("no_value is only for classic conditions")
		}
		need = 0
	default:
		return fmt.Errorf("unknown evaluator %q", e.Type)
	}
	if len(e.Params) < need {
		return fmt.Errorf("%s needs %d parameter(s)", e.Type, need)
	}
	return nil
}

// matches applies an evaluator to a value (NaN never matches).
func (e evaluatorSpec) matches(v float64) bool {
	if math.IsNaN(v) {
		return false
	}
	p := func(i int) float64 {
		if i < len(e.Params) {
			return e.Params[i]
		}
		return 0
	}
	lo, hi := p(0), p(1)
	if lo > hi && strings.Contains(e.Type, "range") {
		lo, hi = hi, lo
	}
	switch e.Type {
	case "gt":
		return v > p(0)
	case "lt":
		return v < p(0)
	case "ge":
		return v >= p(0)
	case "le":
		return v <= p(0)
	case "eq":
		return v == p(0)
	case "ne":
		return v != p(0)
	case "within_range":
		return v > lo && v < hi
	case "within_range_included":
		return v >= lo && v <= hi
	case "outside_range":
		return v < lo || v > hi
	case "outside_range_included":
		return v <= lo || v >= hi
	}
	return false
}

// thresholdValue maps each point to 1 (condition met) or 0. A series
// whose instance is firing (in loaded) and that has a recovery condition
// stays at 1 until the recovery condition is met.
func thresholdValue(v evValue, ev evaluatorSpec, unload *evaluatorSpec, loaded map[string]bool) evValue {
	f := func(x float64, firing bool) float64 {
		if math.IsNaN(x) {
			return math.NaN()
		}
		if firing && unload != nil {
			if unload.matches(x) {
				return 0
			}
			return 1
		}
		if ev.matches(x) {
			return 1
		}
		return 0
	}
	if v.Scalar != nil {
		return scalarValue(f(*v.Scalar, loaded[labelKey(nil)]))
	}
	out := evValue{Series: []evSeries{}}
	for _, s := range v.Series {
		firing := loaded[labelKey(s.Labels)]
		ns := evSeries{Labels: copyLabels(s.Labels), T: append([]int64(nil), s.T...), V: make([]float64, len(s.V))}
		for i, x := range s.V {
			ns.V[i] = f(x, firing)
		}
		out.Series = append(out.Series, ns)
	}
	return out
}

// ---- classic conditions ----

var classicReducers = map[string]bool{"avg": true, "min": true, "max": true, "sum": true, "count": true, "last": true, "median": true,
	"diff": true, "diff_abs": true, "percent_diff": true, "percent_diff_abs": true, "count_non_null": true}

func classicReduce(vals []float64, fn string) float64 {
	var nn []float64
	for _, x := range vals {
		if !math.IsNaN(x) {
			nn = append(nn, x)
		}
	}
	switch fn {
	case "", "avg":
		return reduceFloats(nn, "mean")
	case "count":
		return float64(len(vals))
	case "count_non_null":
		return float64(len(nn))
	case "diff", "diff_abs", "percent_diff", "percent_diff_abs":
		if len(nn) == 0 {
			return math.NaN()
		}
		first, last := nn[0], nn[len(nn)-1]
		d := last - first
		if strings.HasPrefix(fn, "percent") {
			if first == 0 {
				return math.NaN()
			}
			d = d / math.Abs(first) * 100
		}
		if strings.HasSuffix(fn, "_abs") {
			d = math.Abs(d)
		}
		return d
	}
	return reduceFloats(nn, fn)
}

// classicValue is Grafana's legacy condition: each condition is true when
// any series of its query, reduced, meets the evaluator; conditions are
// combined left to right with and/or. The result is one number, 1 or 0.
func classicValue(conds []exprCondition, vars map[string]evValue) (evValue, error) {
	result := false
	anyData := false
	for i, c := range conds {
		name := refName(c.Query.Params[0])
		v, ok := vars[name]
		if !ok {
			return evValue{}, fmt.Errorf("%s has no result", name)
		}
		met := false
		series := v.Series
		if v.Scalar != nil {
			series = []evSeries{{T: []int64{0}, V: []float64{*v.Scalar}}}
		}
		if len(series) > 0 {
			anyData = true
		}
		if c.Evaluator.Type == "no_value" {
			met = len(series) == 0
			for _, s := range series {
				if math.IsNaN(classicReduce(s.V, c.Reducer.Type)) {
					met = true
				}
			}
		} else {
			for _, s := range series {
				if c.Evaluator.matches(classicReduce(s.V, c.Reducer.Type)) {
					met = true
					break
				}
			}
		}
		if i == 0 {
			result = met
		} else if strings.ToLower(c.Operator.Type) == "or" {
			result = result || met
		} else {
			result = result && met
		}
	}
	if !anyData && !result {
		return evValue{Series: []evSeries{}}, nil // no data
	}
	x := 0.0
	if result {
		x = 1
	}
	return evValue{Series: []evSeries{{Labels: map[string]string{}, T: []int64{0}, V: []float64{x}}}}, nil
}

// ---- math ----

type exprNode interface {
	eval(vars map[string]evValue) (evValue, error)
	vars(out *[]string)
}

type numNode struct{ v float64 }
type varNode struct{ name string }
type unaryNode struct {
	op string
	x  exprNode
}
type binNode struct {
	op   string
	l, r exprNode
}
type callNode struct {
	fn string
	x  exprNode
}

func (n numNode) vars(*[]string)                           {}
func (n varNode) vars(out *[]string)                       { *out = append(*out, n.name) }
func (n unaryNode) vars(out *[]string)                     { n.x.vars(out) }
func (n binNode) vars(out *[]string)                       { n.l.vars(out); n.r.vars(out) }
func (n callNode) vars(out *[]string)                      { n.x.vars(out) }
func (n numNode) eval(map[string]evValue) (evValue, error) { return scalarValue(n.v), nil }

func (n varNode) eval(vars map[string]evValue) (evValue, error) {
	v, ok := vars[n.name]
	if !ok {
		return evValue{}, fmt.Errorf("$%s has no result", n.name)
	}
	return v, nil
}

func (n unaryNode) eval(vars map[string]evValue) (evValue, error) {
	v, err := n.x.eval(vars)
	if err != nil {
		return v, err
	}
	return mapValue(v, func(x float64) float64 {
		if n.op == "-" {
			return -x
		}
		if math.IsNaN(x) {
			return x
		}
		return boolF(x == 0)
	}), nil
}

var mathFuncs = map[string]func(float64) float64{
	"abs": math.Abs, "ceil": math.Ceil, "floor": math.Floor, "log": math.Log, "round": math.Round,
	"is_nan":    func(x float64) float64 { return boolF(math.IsNaN(x)) },
	"is_inf":    func(x float64) float64 { return boolF(math.IsInf(x, 0)) },
	"is_null":   func(x float64) float64 { return boolF(math.IsNaN(x)) },
	"is_number": func(x float64) float64 { return boolF(!math.IsNaN(x) && !math.IsInf(x, 0)) },
}

func (n callNode) eval(vars map[string]evValue) (evValue, error) {
	v, err := n.x.eval(vars)
	if err != nil {
		return v, err
	}
	return mapValue(v, mathFuncs[n.fn]), nil
}

func (n binNode) eval(vars map[string]evValue) (evValue, error) {
	l, err := n.l.eval(vars)
	if err != nil {
		return l, err
	}
	r, err := n.r.eval(vars)
	if err != nil {
		return r, err
	}
	return binaryValues(n.op, l, r), nil
}

func boolF(b bool) float64 {
	if b {
		return 1
	}
	return 0
}

func mapValue(v evValue, f func(float64) float64) evValue {
	if v.Scalar != nil {
		return scalarValue(f(*v.Scalar))
	}
	out := evValue{Series: make([]evSeries, 0, len(v.Series))}
	for _, s := range v.Series {
		ns := evSeries{Labels: copyLabels(s.Labels), T: append([]int64(nil), s.T...), V: make([]float64, len(s.V))}
		for i, x := range s.V {
			ns.V[i] = f(x)
		}
		out.Series = append(out.Series, ns)
	}
	return out
}

func applyOp(op string, a, b float64) float64 {
	switch op {
	case "+":
		return a + b
	case "-":
		return a - b
	case "*":
		return a * b
	case "/":
		if b == 0 {
			if a == 0 {
				return math.NaN()
			}
			return math.Inf(int(math.Copysign(1, a)))
		}
		return a / b
	case "%":
		return math.Mod(a, b)
	case "^":
		return math.Pow(a, b)
	}
	if math.IsNaN(a) || math.IsNaN(b) {
		return math.NaN()
	}
	switch op {
	case "==":
		return boolF(a == b)
	case "!=":
		return boolF(a != b)
	case ">":
		return boolF(a > b)
	case "<":
		return boolF(a < b)
	case ">=":
		return boolF(a >= b)
	case "<=":
		return boolF(a <= b)
	case "&&":
		return boolF(a != 0 && b != 0)
	case "||":
		return boolF(a != 0 || b != 0)
	}
	return math.NaN()
}

// subset reports whether every label of a is in b with the same value.
func subset(a, b map[string]string) bool {
	for k, v := range a {
		if bv, ok := b[k]; !ok || bv != v {
			return false
		}
	}
	return true
}

// binaryValues combines two values: scalars broadcast; series pair up
// when their label sets are equal or one is a subset of the other (the
// result keeps the larger set), as Grafana's math does.
func binaryValues(op string, l, r evValue) evValue {
	switch {
	case l.Scalar != nil && r.Scalar != nil:
		return scalarValue(applyOp(op, *l.Scalar, *r.Scalar))
	case l.Scalar != nil:
		a := *l.Scalar
		return mapValue(r, func(x float64) float64 { return applyOp(op, a, x) })
	case r.Scalar != nil:
		b := *r.Scalar
		return mapValue(l, func(x float64) float64 { return applyOp(op, x, b) })
	}
	out := evValue{Series: []evSeries{}}
	matched := false
	for _, a := range l.Series {
		for _, b := range r.Series {
			if !subset(a.Labels, b.Labels) && !subset(b.Labels, a.Labels) {
				continue
			}
			matched = true
			out.Series = append(out.Series, combineSeries(op, a, b))
		}
	}
	if !matched && len(l.Series) == 1 && len(r.Series) == 1 {
		out.Series = append(out.Series, combineSeries(op, l.Series[0], r.Series[0]))
	}
	return out
}

func combineSeries(op string, a, b evSeries) evSeries {
	labels := a.Labels
	if len(b.Labels) > len(a.Labels) {
		labels = b.Labels
	}
	ns := evSeries{Labels: copyLabels(labels)}
	switch {
	case len(b.V) == 1:
		for i := range a.V {
			ns.T = append(ns.T, a.T[i])
			ns.V = append(ns.V, applyOp(op, a.V[i], b.V[0]))
		}
	case len(a.V) == 1:
		for i := range b.V {
			ns.T = append(ns.T, b.T[i])
			ns.V = append(ns.V, applyOp(op, a.V[0], b.V[i]))
		}
	default:
		idx := make(map[int64]int, len(b.T))
		for i, t := range b.T {
			idx[t] = i
		}
		for i, t := range a.T {
			if j, ok := idx[t]; ok {
				ns.T = append(ns.T, t)
				ns.V = append(ns.V, applyOp(op, a.V[i], b.V[j]))
			}
		}
	}
	return ns
}

// parseMath parses a math expression such as $A / $B * 100.
func parseMath(s string) (exprNode, error) {
	toks, err := mathTokens(s)
	if err != nil {
		return nil, err
	}
	if len(toks) == 0 {
		return nil, errors.New("math: the expression is empty")
	}
	p := &mathParser{toks: toks}
	n, err := p.expr(1)
	if err != nil {
		return nil, err
	}
	if p.i < len(p.toks) {
		return nil, fmt.Errorf("math: unexpected %q", p.toks[p.i].s)
	}
	return n, nil
}

type mathTok struct {
	kind byte // n number, v variable, i identifier, o operator, ( )
	s    string
}

func mathTokens(s string) ([]mathTok, error) {
	var out []mathTok
	for i := 0; i < len(s); {
		c := s[i]
		switch {
		case c == ' ' || c == '\t' || c == '\n' || c == '\r':
			i++
		case c == '$':
			j := i + 1
			if j < len(s) && s[j] == '{' {
				k := strings.IndexByte(s[j:], '}')
				if k < 0 {
					return nil, errors.New("math: unclosed ${")
				}
				name := strings.TrimSpace(s[j+1 : j+k])
				if name == "" {
					return nil, errors.New("math: empty ${}")
				}
				out = append(out, mathTok{'v', name})
				i = j + k + 1
				continue
			}
			for j < len(s) && (isAlnum(s[j]) || s[j] == '_') {
				j++
			}
			if j == i+1 {
				return nil, errors.New("math: $ must be followed by a query name")
			}
			out = append(out, mathTok{'v', s[i+1 : j]})
			i = j
		case (c >= '0' && c <= '9') || c == '.':
			j := i
			for j < len(s) && ((s[j] >= '0' && s[j] <= '9') || s[j] == '.' || s[j] == 'e' || s[j] == 'E' ||
				((s[j] == '-' || s[j] == '+') && j > i && (s[j-1] == 'e' || s[j-1] == 'E'))) {
				j++
			}
			if _, err := strconv.ParseFloat(s[i:j], 64); err != nil {
				return nil, fmt.Errorf("math: %q is not a number", s[i:j])
			}
			out = append(out, mathTok{'n', s[i:j]})
			i = j
		case isAlnum(c) || c == '_':
			j := i
			for j < len(s) && (isAlnum(s[j]) || s[j] == '_') {
				j++
			}
			out = append(out, mathTok{'i', s[i:j]})
			i = j
		case c == '(' || c == ')':
			out = append(out, mathTok{c, string(c)})
			i++
		default:
			if i+1 < len(s) {
				two := s[i : i+2]
				switch two {
				case "==", "!=", ">=", "<=", "&&", "||":
					out = append(out, mathTok{'o', two})
					i += 2
					continue
				}
			}
			if strings.IndexByte("+-*/%^<>!", c) >= 0 {
				out = append(out, mathTok{'o', string(c)})
				i++
				continue
			}
			return nil, fmt.Errorf("math: unexpected character %q", string(c))
		}
	}
	return out, nil
}

func isAlnum(c byte) bool {
	return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9')
}

type mathParser struct {
	toks []mathTok
	i    int
}

var mathPrec = map[string]int{"||": 1, "&&": 2, "==": 3, "!=": 3, ">": 3, "<": 3, ">=": 3, "<=": 3, "+": 4, "-": 4, "*": 5, "/": 5, "%": 5, "^": 6}

func (p *mathParser) expr(min int) (exprNode, error) {
	l, err := p.unary()
	if err != nil {
		return nil, err
	}
	for p.i < len(p.toks) && p.toks[p.i].kind == 'o' {
		op := p.toks[p.i].s
		prec, ok := mathPrec[op]
		if !ok || prec < min {
			break
		}
		p.i++
		next := prec + 1
		if op == "^" {
			next = prec // right-associative
		}
		r, err := p.expr(next)
		if err != nil {
			return nil, err
		}
		l = binNode{op: op, l: l, r: r}
	}
	return l, nil
}

func (p *mathParser) unary() (exprNode, error) {
	if p.i >= len(p.toks) {
		return nil, errors.New("math: the expression ends early")
	}
	t := p.toks[p.i]
	if t.kind == 'o' && (t.s == "-" || t.s == "!" || t.s == "+") {
		p.i++
		x, err := p.unary()
		if err != nil {
			return nil, err
		}
		if t.s == "+" {
			return x, nil
		}
		return unaryNode{op: t.s, x: x}, nil
	}
	return p.primary()
}

func (p *mathParser) primary() (exprNode, error) {
	if p.i >= len(p.toks) {
		return nil, errors.New("math: the expression ends early")
	}
	t := p.toks[p.i]
	p.i++
	switch t.kind {
	case 'n':
		v, _ := strconv.ParseFloat(t.s, 64)
		return numNode{v}, nil
	case 'v':
		return varNode{t.s}, nil
	case '(':
		n, err := p.expr(1)
		if err != nil {
			return nil, err
		}
		if p.i >= len(p.toks) || p.toks[p.i].kind != ')' {
			return nil, errors.New("math: missing )")
		}
		p.i++
		return n, nil
	case 'i':
		name := strings.ToLower(t.s)
		if name == "nan" {
			return numNode{math.NaN()}, nil
		}
		if name == "inf" || name == "infinity" {
			return numNode{math.Inf(1)}, nil
		}
		if _, ok := mathFuncs[name]; !ok {
			return nil, fmt.Errorf("math: unknown function %q (abs, round, ceil, floor, log, is_nan, is_inf, is_null, is_number)", t.s)
		}
		if p.i >= len(p.toks) || p.toks[p.i].kind != '(' {
			return nil, fmt.Errorf("math: %s needs (", t.s)
		}
		p.i++
		x, err := p.expr(1)
		if err != nil {
			return nil, err
		}
		if p.i >= len(p.toks) || p.toks[p.i].kind != ')' {
			return nil, errors.New("math: missing )")
		}
		p.i++
		return callNode{fn: name, x: x}, nil
	}
	return nil, fmt.Errorf("math: unexpected %q", t.s)
}

// ---- conditions to instances ----

// condInstance is one series of the condition's result.
type condInstance struct {
	Labels map[string]string
	Value  float64
	Firing bool
}

// conditionInstances reads the condition's result: each series' last
// value decides (non-zero fires). In presence mode (Prometheus rules)
// every returned series fires.
func conditionInstances(v evValue, presence bool) []condInstance {
	if v.Scalar != nil {
		x := *v.Scalar
		return []condInstance{{Labels: map[string]string{}, Value: x, Firing: presence || (!math.IsNaN(x) && x != 0)}}
	}
	out := make([]condInstance, 0, len(v.Series))
	for _, s := range v.Series {
		x := math.NaN()
		if len(s.V) > 0 {
			x = s.V[len(s.V)-1]
		}
		if presence && len(s.V) == 0 {
			continue
		}
		out = append(out, condInstance{Labels: copyLabels(s.Labels), Value: x, Firing: presence || (!math.IsNaN(x) && x != 0)})
	}
	return out
}

// orderExpressions sorts the queries so each expression runs after what it
// reads; it reports unknown references and cycles.
func orderExpressions(refs map[string][]string, data map[string]bool) ([]string, error) {
	var order []string
	state := map[string]int{} // 1 visiting, 2 done
	var visit func(string, []string) error
	visit = func(n string, path []string) error {
		if data[n] {
			return nil
		}
		deps, ok := refs[n]
		if !ok {
			return fmt.Errorf("%s reads %s, which is not a query of this rule", path[len(path)-1], n)
		}
		switch state[n] {
		case 1:
			return fmt.Errorf("expressions form a cycle: %s", strings.Join(append(path, n), " → "))
		case 2:
			return nil
		}
		state[n] = 1
		for _, d := range deps {
			if err := visit(d, append(path, n)); err != nil {
				return err
			}
		}
		state[n] = 2
		order = append(order, n)
		return nil
	}
	names := make([]string, 0, len(refs))
	for n := range refs {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, n := range names {
		if err := visit(n, nil); err != nil {
			return nil, err
		}
	}
	return order, nil
}
