package promql

import (
	"fmt"
	"math"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"wemanageit/internal/telemetry/model"
)

// Function is a PromQL function.
type Function struct {
	Name     string
	Args     []ValueType
	Optional int
	Variadic bool
	Return   ValueType
	call     func(ev *evaluator, args []Expr) (*value, error)
}

// unsupportedFunctions name what is outside the subset.
var unsupportedFunctions = map[string]string{
	"histogram_count":    "native histograms",
	"histogram_sum":      "native histograms",
	"histogram_avg":      "native histograms",
	"histogram_fraction": "native histograms",
	"histogram_stddev":   "native histograms",
	"histogram_stdvar":   "native histograms",
	"info":               "experimental",
}

var functions = map[string]*Function{}

func register(f *Function) { functions[f.Name] = f }

// Functions lists the supported function names, sorted.
func Functions() []string {
	out := make([]string, 0, len(functions))
	for k := range functions {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func init() {
	// Instant math functions.
	for name, fn := range map[string]func(float64) float64{
		"abs": math.Abs, "ceil": math.Ceil, "floor": math.Floor, "exp": math.Exp, "ln": math.Log,
		"log2": math.Log2, "log10": math.Log10, "sqrt": math.Sqrt,
		"sgn": func(v float64) float64 {
			switch {
			case v < 0:
				return -1
			case v > 0:
				return 1
			}
			return v
		},
		"deg": func(v float64) float64 { return v * 180 / math.Pi },
		"rad": func(v float64) float64 { return v * math.Pi / 180 },
		"sin": math.Sin, "cos": math.Cos, "tan": math.Tan, "asin": math.Asin, "acos": math.Acos, "atan": math.Atan,
		"sinh": math.Sinh, "cosh": math.Cosh, "tanh": math.Tanh, "asinh": math.Asinh, "acosh": math.Acosh, "atanh": math.Atanh,
	} {
		fn := fn
		register(&Function{Name: name, Args: []ValueType{TypeVector}, Return: TypeVector,
			call: func(ev *evaluator, args []Expr) (*value, error) {
				return mapVector(ev, args[0], true, func(v float64, _ int) float64 { return fn(v) })
			}})
	}
	register(&Function{Name: "pi", Return: TypeScalar, call: func(ev *evaluator, _ []Expr) (*value, error) {
		return scalarOf(ev, math.Pi), nil
	}})
	register(&Function{Name: "round", Args: []ValueType{TypeVector, TypeScalar}, Optional: 1, Return: TypeVector,
		call: func(ev *evaluator, args []Expr) (*value, error) {
			to := scalarOf(ev, 1)
			if len(args) > 1 {
				var err error
				if to, err = ev.eval(args[1]); err != nil {
					return nil, err
				}
			}
			return mapVector(ev, args[0], true, func(v float64, i int) float64 {
				inv := 1 / to.scalar[i]
				return math.Floor(v*inv+0.5) / inv
			})
		}})
	clampFn := func(name string) *Function {
		args := []ValueType{TypeVector, TypeScalar}
		if name == "clamp" {
			args = append(args, TypeScalar)
		}
		return &Function{Name: name, Args: args, Return: TypeVector, call: func(ev *evaluator, a []Expr) (*value, error) {
			var ps []*value
			for _, x := range a[1:] {
				p, err := ev.eval(x)
				if err != nil {
					return nil, err
				}
				ps = append(ps, p)
			}
			v, err := mapVector(ev, a[0], true, func(v float64, i int) float64 {
				switch name {
				case "clamp_min":
					return math.Max(v, ps[0].scalar[i])
				case "clamp_max":
					return math.Min(v, ps[0].scalar[i])
				}
				return math.Max(ps[0].scalar[i], math.Min(ps[1].scalar[i], v))
			})
			if err == nil && name == "clamp" {
				// clamp with min > max returns nothing.
				for _, x := range v.vecs {
					for i := range x.has {
						if ps[0].scalar[i] > ps[1].scalar[i] {
							x.has[i] = false
						}
					}
				}
			}
			return v, err
		}}
	}
	register(clampFn("clamp"))
	register(clampFn("clamp_min"))
	register(clampFn("clamp_max"))

	register(&Function{Name: "time", Return: TypeScalar, call: func(ev *evaluator, _ []Expr) (*value, error) {
		s := make([]float64, ev.n())
		for i, t := range ev.steps {
			s[i] = float64(t) / 1000
		}
		return &value{t: TypeScalar, scalar: s}, nil
	}})
	register(&Function{Name: "vector", Args: []ValueType{TypeScalar}, Return: TypeVector, call: func(ev *evaluator, a []Expr) (*value, error) {
		s, err := ev.eval(a[0])
		if err != nil {
			return nil, err
		}
		v := newVec(nil, ev.n())
		for i := range v.vals {
			v.vals[i], v.has[i] = s.scalar[i], true
		}
		return &value{t: TypeVector, vecs: []*vec{v}}, nil
	}})
	register(&Function{Name: "scalar", Args: []ValueType{TypeVector}, Return: TypeScalar, call: func(ev *evaluator, a []Expr) (*value, error) {
		v, err := ev.eval(a[0])
		if err != nil {
			return nil, err
		}
		out := make([]float64, ev.n())
		for i := range out {
			out[i] = math.NaN()
			count := 0
			for _, x := range v.vecs {
				if x.has[i] {
					count++
					out[i] = x.vals[i]
				}
			}
			if count != 1 {
				out[i] = math.NaN()
			}
		}
		return &value{t: TypeScalar, scalar: out}, nil
	}})
	register(&Function{Name: "timestamp", Args: []ValueType{TypeVector}, Return: TypeVector, call: func(ev *evaluator, a []Expr) (*value, error) {
		inner := a[0]
		for {
			p, ok := inner.(*ParenExpr)
			if !ok {
				break
			}
			inner = p.Expr
		}
		if vs, ok := inner.(*VectorSelector); ok {
			return ev.selectTimes(vs)
		}
		return mapVector(ev, a[0], true, func(_ float64, i int) float64 { return float64(ev.steps[i]) / 1000 })
	}})
	register(&Function{Name: "sort", Args: []ValueType{TypeVector}, Return: TypeVector, call: sortFn(false)})
	register(&Function{Name: "sort_desc", Args: []ValueType{TypeVector}, Return: TypeVector, call: sortFn(true)})
	register(&Function{Name: "absent", Args: []ValueType{TypeVector}, Return: TypeVector, call: func(ev *evaluator, a []Expr) (*value, error) {
		v, err := ev.eval(a[0])
		if err != nil {
			return nil, err
		}
		return absent(ev, a[0], func(i int) bool {
			for _, x := range v.vecs {
				if x.has[i] {
					return true
				}
			}
			return false
		}), nil
	}})
	register(&Function{Name: "absent_over_time", Args: []ValueType{TypeMatrix}, Return: TypeVector, call: func(ev *evaluator, a []Expr) (*value, error) {
		v, err := ev.eval(a[0])
		if err != nil {
			return nil, err
		}
		m := v.matrix
		return absent(ev, a[0], func(i int) bool {
			for _, s := range m.series {
				if len(window(s.Samples, m.ends[i], m.rng)) > 0 {
					return true
				}
			}
			return false
		}), nil
	}})
	register(&Function{Name: "label_replace", Args: []ValueType{TypeVector, TypeString, TypeString, TypeString, TypeString}, Return: TypeVector,
		call: func(ev *evaluator, a []Expr) (*value, error) {
			dst, repl, src, reStr := strArg(a[1]), strArg(a[2]), strArg(a[3]), strArg(a[4])
			re, err := regexp.Compile("^(?s:" + reStr + ")$")
			if err != nil {
				return nil, fmt.Errorf("invalid regular expression in label_replace(): %s", reStr)
			}
			if !validLabelName(dst) {
				return nil, fmt.Errorf("invalid destination label name in label_replace(): %s", dst)
			}
			v, err := ev.eval(a[0])
			if err != nil {
				return nil, err
			}
			for _, x := range v.vecs {
				val := x.labels.Get(src)
				if idx := re.FindStringSubmatchIndex(val); idx != nil {
					res := re.ExpandString(nil, repl, val, idx)
					x.labels = x.labels.With(dst, string(res))
				}
			}
			return v, nil
		}})
	register(&Function{Name: "label_join", Args: []ValueType{TypeVector, TypeString, TypeString, TypeString}, Variadic: true, Return: TypeVector,
		call: func(ev *evaluator, a []Expr) (*value, error) {
			dst, sep := strArg(a[1]), strArg(a[2])
			if !validLabelName(dst) {
				return nil, fmt.Errorf("invalid destination label name in label_join(): %s", dst)
			}
			var srcs []string
			for _, x := range a[3:] {
				srcs = append(srcs, strArg(x))
			}
			v, err := ev.eval(a[0])
			if err != nil {
				return nil, err
			}
			for _, x := range v.vecs {
				parts := make([]string, len(srcs))
				for i, s := range srcs {
					parts[i] = x.labels.Get(s)
				}
				x.labels = x.labels.With(dst, strings.Join(parts, sep))
			}
			return v, nil
		}})
	register(&Function{Name: "histogram_quantile", Args: []ValueType{TypeScalar, TypeVector}, Return: TypeVector, call: histogramQuantile})

	// Date functions take an optional vector (default vector(time())).
	for name, fn := range map[string]func(time.Time) float64{
		"day_of_month": func(t time.Time) float64 { return float64(t.Day()) },
		"day_of_week":  func(t time.Time) float64 { return float64(t.Weekday()) },
		"day_of_year":  func(t time.Time) float64 { return float64(t.YearDay()) },
		"days_in_month": func(t time.Time) float64 {
			return float64(32 - time.Date(t.Year(), t.Month(), 32, 0, 0, 0, 0, time.UTC).Day())
		},
		"hour":   func(t time.Time) float64 { return float64(t.Hour()) },
		"minute": func(t time.Time) float64 { return float64(t.Minute()) },
		"month":  func(t time.Time) float64 { return float64(t.Month()) },
		"year":   func(t time.Time) float64 { return float64(t.Year()) },
	} {
		fn := fn
		register(&Function{Name: name, Args: []ValueType{TypeVector}, Optional: 1, Return: TypeVector,
			call: func(ev *evaluator, a []Expr) (*value, error) {
				conv := func(v float64) float64 {
					return fn(time.Unix(0, int64(v*1e9)).UTC())
				}
				if len(a) == 0 {
					v := newVec(nil, ev.n())
					for i, t := range ev.steps {
						v.vals[i], v.has[i] = conv(float64(t)/1000), true
					}
					return &value{t: TypeVector, vecs: []*vec{v}}, nil
				}
				return mapVector(ev, a[0], true, func(v float64, _ int) float64 { return conv(v) })
			}})
	}

	// Range functions.
	rangeFn := func(name string, keepName bool, f func(s []model.Sample, start, end int64, args []float64) (float64, bool), scalars ...ValueType) {
		args := append(append([]ValueType{}, scalars...), TypeMatrix)
		switch name {
		case "predict_linear":
			args = []ValueType{TypeMatrix, TypeScalar}
		case "double_exponential_smoothing", "holt_winters":
			args = []ValueType{TypeMatrix, TypeScalar, TypeScalar}
		}
		agg := rangeAggs[name]
		register(&Function{Name: name, Args: args, Return: TypeVector, call: func(ev *evaluator, a []Expr) (*value, error) {
			var mExpr Expr
			var sExprs []Expr
			for _, x := range a {
				if x.Type() == TypeMatrix {
					mExpr = x
				} else {
					sExprs = append(sExprs, x)
				}
			}
			var ps []*value
			for _, x := range sExprs {
				p, err := ev.eval(x)
				if err != nil {
					return nil, err
				}
				ps = append(ps, p)
			}
			mv, counted, err := ev.evalMatrix(mExpr, agg)
			if err != nil {
				return nil, err
			}
			fn := f
			if counted {
				// Samples are counts of raw samples: count_over_time adds them.
				fn = func(s []model.Sample, _, _ int64, _ []float64) (float64, bool) { return sumSamples(s), true }
			}
			m := mv.matrix
			out := &value{t: TypeVector}
			argv := make([]float64, len(ps))
			for _, s := range m.series {
				ls := s.Labels
				if !keepName {
					ls = ls.Without(model.MetricName)
				}
				y := newVec(ls, ev.n())
				any := false
				for i, end := range m.ends {
					w := window(s.Samples, end, m.rng)
					if len(w) == 0 {
						continue
					}
					for k := range ps {
						argv[k] = ps[k].scalar[i]
					}
					r, ok := fn(w, end-m.rng, end, argv)
					if ok {
						y.vals[i], y.has[i] = r, true
						any = true
					}
				}
				if any {
					out.vecs = append(out.vecs, y)
				}
			}
			return out, nil
		}})
	}
	rangeFn("rate", false, func(s []model.Sample, start, end int64, _ []float64) (float64, bool) {
		return extrapolatedRate(s, start, end, true, true)
	})
	rangeFn("increase", false, func(s []model.Sample, start, end int64, _ []float64) (float64, bool) {
		return extrapolatedRate(s, start, end, true, false)
	})
	rangeFn("delta", false, func(s []model.Sample, start, end int64, _ []float64) (float64, bool) {
		return extrapolatedRate(s, start, end, false, false)
	})
	rangeFn("irate", false, func(s []model.Sample, _, _ int64, _ []float64) (float64, bool) { return instantDelta(s, true) })
	rangeFn("idelta", false, func(s []model.Sample, _, _ int64, _ []float64) (float64, bool) { return instantDelta(s, false) })
	rangeFn("deriv", false, func(s []model.Sample, _, _ int64, _ []float64) (float64, bool) {
		if len(s) < 2 {
			return 0, false
		}
		slope, _ := linearRegression(s, s[0].T)
		return slope, true
	})
	rangeFn("predict_linear", false, func(s []model.Sample, _, end int64, args []float64) (float64, bool) {
		if len(s) < 2 {
			return 0, false
		}
		slope, intercept := linearRegression(s, end)
		return slope*args[0] + intercept, true
	})
	rangeFn("resets", false, func(s []model.Sample, _, _ int64, _ []float64) (float64, bool) {
		n := 0
		for i := 1; i < len(s); i++ {
			if s[i].V < s[i-1].V {
				n++
			}
		}
		return float64(n), true
	})
	rangeFn("changes", false, func(s []model.Sample, _, _ int64, _ []float64) (float64, bool) {
		n := 0
		for i := 1; i < len(s); i++ {
			if s[i].V != s[i-1].V && !(math.IsNaN(s[i].V) && math.IsNaN(s[i-1].V)) {
				n++
			}
		}
		return float64(n), true
	})
	over := func(name string, f func([]float64) float64) {
		rangeFn(name, false, func(s []model.Sample, _, _ int64, _ []float64) (float64, bool) {
			vs := make([]float64, len(s))
			for i, p := range s {
				vs[i] = p.V
			}
			return f(vs), true
		})
	}
	// avg_over_time is the sum over the count, so it stays right over
	// rollups whose buckets hold different numbers of samples.
	register(&Function{Name: "avg_over_time", Args: []ValueType{TypeMatrix}, Return: TypeVector, call: func(ev *evaluator, a []Expr) (*value, error) {
		mv, _, err := ev.evalMatrix(a[0], AggSum)
		if err != nil {
			return nil, err
		}
		var counts map[string][]model.Sample
		if _, sel := a[0].(*MatrixSelector); sel {
			cv, _, err := ev.evalMatrix(a[0], AggCount)
			if err != nil {
				return nil, err
			}
			counts = map[string][]model.Sample{}
			for _, s := range cv.matrix.series {
				counts[s.Labels.Key()] = s.Samples
			}
		}
		m := mv.matrix
		out := &value{t: TypeVector}
		for _, s := range m.series {
			y := newVec(s.Labels.Without(model.MetricName), ev.n())
			any := false
			for i, end := range m.ends {
				w := window(s.Samples, end, m.rng)
				if len(w) == 0 {
					continue
				}
				n := float64(len(w))
				if counts != nil {
					n = sumSamples(window(counts[s.Labels.Key()], end, m.rng))
				}
				if n == 0 {
					continue
				}
				y.vals[i], y.has[i] = sumSamples(w)/n, true
				any = true
			}
			if any {
				out.vecs = append(out.vecs, y)
			}
		}
		return out, nil
	}})
	over("sum_over_time", kahanSum)
	over("count_over_time", func(v []float64) float64 { return float64(len(v)) })
	over("min_over_time", func(v []float64) float64 {
		r := v[0]
		for _, x := range v[1:] {
			if x < r || math.IsNaN(r) {
				r = x
			}
		}
		return r
	})
	over("max_over_time", func(v []float64) float64 {
		r := v[0]
		for _, x := range v[1:] {
			if x > r || math.IsNaN(r) {
				r = x
			}
		}
		return r
	})
	over("stddev_over_time", func(v []float64) float64 { return math.Sqrt(variance(v)) })
	over("stdvar_over_time", variance)
	over("present_over_time", func([]float64) float64 { return 1 })
	rangeFn("last_over_time", true, func(s []model.Sample, _, _ int64, _ []float64) (float64, bool) { return s[len(s)-1].V, true })
	rangeFn("first_over_time", true, func(s []model.Sample, _, _ int64, _ []float64) (float64, bool) { return s[0].V, true })
	rangeFn("quantile_over_time", false, func(s []model.Sample, _, _ int64, args []float64) (float64, bool) {
		vs := make([]float64, len(s))
		for i, p := range s {
			vs[i] = p.V
		}
		return quantile(args[0], vs), true
	}, TypeScalar)
	over("mad_over_time", func(v []float64) float64 {
		med := quantile(0.5, v)
		dev := make([]float64, len(v))
		for i, x := range v {
			dev[i] = math.Abs(x - med)
		}
		return quantile(0.5, dev)
	})
	// ts_of_*_over_time answer the time (in seconds) of the latest sample
	// with the largest or smallest value, or of the last sample.
	tsOf := func(name string, better func(a, b float64) bool) {
		rangeFn(name, false, func(s []model.Sample, _, _ int64, _ []float64) (float64, bool) {
			j := 0
			for i := 1; i < len(s); i++ {
				if better(s[i].V, s[j].V) || s[i].V == s[j].V || math.IsNaN(s[j].V) {
					j = i
				}
			}
			return float64(s[j].T) / 1000, true
		})
	}
	tsOf("ts_of_max_over_time", func(a, b float64) bool { return a > b })
	tsOf("ts_of_min_over_time", func(a, b float64) bool { return a < b })
	rangeFn("ts_of_last_over_time", false, func(s []model.Sample, _, _ int64, _ []float64) (float64, bool) {
		return float64(s[len(s)-1].T) / 1000, true
	})
	// double_exponential_smoothing (holt_winters before Prometheus 3)
	// smooths a gauge with a smoothing and a trend factor, each in (0, 1).
	for _, name := range []string{"double_exponential_smoothing", "holt_winters"} {
		rangeFn(name, false, func(s []model.Sample, _, _ int64, args []float64) (float64, bool) {
			if len(s) < 2 {
				return 0, false
			}
			sf, tf := args[0], args[1]
			var s0, s1, b float64
			s1, b = s[0].V, s[1].V-s[0].V
			for i := 1; i < len(s); i++ {
				x := sf * s[i].V
				if i > 1 {
					b = tf*(s1-s0) + (1-tf)*b
				}
				y := (1 - sf) * (s1 + b)
				s0, s1 = s1, x+y
			}
			return s1, true
		})
		inner := functions[name].call
		fname := name
		functions[name].call = func(ev *evaluator, a []Expr) (*value, error) {
			for k, what := range []string{"smoothing factor", "trend factor"} {
				v, err := ev.eval(a[k+1])
				if err != nil {
					return nil, err
				}
				for _, f := range v.scalar {
					if !(f > 0 && f < 1) {
						return nil, fmt.Errorf("invalid %s in %s(): it must be between 0 and 1, got %v", what, fname, f)
					}
				}
			}
			return inner(ev, a)
		}
	}
	for _, desc := range []bool{false, true} {
		name := "sort_by_label"
		if desc {
			name += "_desc"
		}
		register(&Function{Name: name, Args: []ValueType{TypeVector, TypeString}, Variadic: true, Return: TypeVector,
			call: func(ev *evaluator, a []Expr) (*value, error) {
				v, err := ev.eval(a[0])
				if err != nil {
					return nil, err
				}
				var names []string
				for _, x := range a[1:] {
					names = append(names, strArg(x))
				}
				sort.SliceStable(v.vecs, func(i, j int) bool {
					li, lj := v.vecs[i].labels, v.vecs[j].labels
					for _, n := range names {
						if c := naturalCompare(li.Get(n), lj.Get(n)); c != 0 {
							return (c < 0) != desc
						}
					}
					return (li.Key() < lj.Key()) != desc
				})
				v.ordered = true
				return v, nil
			}})
	}
}

// naturalCompare orders strings with their digit runs compared as numbers
// (a2 before a10).
func naturalCompare(a, b string) int {
	i, j := 0, 0
	for i < len(a) && j < len(b) {
		ca, cb := a[i], b[j]
		if isDigit(ca) && isDigit(cb) {
			si, sj := i, j
			for i < len(a) && isDigit(a[i]) {
				i++
			}
			for j < len(b) && isDigit(b[j]) {
				j++
			}
			na, nb := strings.TrimLeft(a[si:i], "0"), strings.TrimLeft(b[sj:j], "0")
			if len(na) != len(nb) {
				if len(na) < len(nb) {
					return -1
				}
				return 1
			}
			if na != nb {
				if na < nb {
					return -1
				}
				return 1
			}
			continue
		}
		if ca != cb {
			if ca < cb {
				return -1
			}
			return 1
		}
		i++
		j++
	}
	switch {
	case len(a)-i < len(b)-j:
		return -1
	case len(a)-i > len(b)-j:
		return 1
	}
	return 0
}

func strArg(e Expr) string {
	for {
		if p, ok := e.(*ParenExpr); ok {
			e = p.Expr
			continue
		}
		break
	}
	if s, ok := e.(*StringLiteral); ok {
		return s.Val
	}
	return ""
}

var labelNameRe = regexp.MustCompile(`^[a-zA-Z_][a-zA-Z0-9_]*$`)

func validLabelName(s string) bool { return labelNameRe.MatchString(s) }

func scalarOf(ev *evaluator, f float64) *value {
	s := make([]float64, ev.n())
	for i := range s {
		s[i] = f
	}
	return &value{t: TypeScalar, scalar: s}
}

func mapVector(ev *evaluator, e Expr, dropName bool, f func(v float64, step int) float64) (*value, error) {
	v, err := ev.eval(e)
	if err != nil {
		return nil, err
	}
	for _, x := range v.vecs {
		if dropName {
			x.labels = x.labels.Without(model.MetricName)
		}
		for i := range x.vals {
			if x.has[i] {
				x.vals[i] = f(x.vals[i], i)
			}
		}
	}
	return v, nil
}

func sortFn(desc bool) func(ev *evaluator, a []Expr) (*value, error) {
	return func(ev *evaluator, a []Expr) (*value, error) {
		v, err := ev.eval(a[0])
		if err != nil {
			return nil, err
		}
		// Sorting applies to instant queries; for ranges, the last step.
		last := ev.n() - 1
		sort.SliceStable(v.vecs, func(i, j int) bool {
			x, y := v.vecs[i].vals[last], v.vecs[j].vals[last]
			if math.IsNaN(x) {
				return false
			}
			if math.IsNaN(y) {
				return true
			}
			if desc {
				return x > y
			}
			return x < y
		})
		v.ordered = true
		return v, nil
	}
}

func absent(ev *evaluator, arg Expr, present func(int) bool) *value {
	var ls model.Labels
	inner := arg
	for {
		if p, ok := inner.(*ParenExpr); ok {
			inner = p.Expr
			continue
		}
		break
	}
	var ms []*Matcher
	switch n := inner.(type) {
	case *VectorSelector:
		ms = n.Matchers
	case *MatrixSelector:
		ms = n.Selector.Matchers
	}
	seen := map[string]int{}
	for _, m := range ms {
		seen[m.Name]++
	}
	for _, m := range ms {
		if m.Type == MatchEqual && m.Name != model.MetricName && seen[m.Name] == 1 {
			ls = ls.With(m.Name, m.Value)
		}
	}
	v := newVec(ls, ev.n())
	for i := range v.vals {
		if !present(i) {
			v.vals[i], v.has[i] = 1, true
		}
	}
	return &value{t: TypeVector, vecs: []*vec{v}}
}

// extrapolatedRate follows Prometheus' rate/increase/delta.
func extrapolatedRate(s []model.Sample, rangeStart, rangeEnd int64, counter, rate bool) (float64, bool) {
	if len(s) < 2 {
		return 0, false
	}
	first, last := s[0], s[len(s)-1]
	result := last.V - first.V
	if counter {
		prev := first.V
		for _, p := range s[1:] {
			if p.V < prev {
				result += prev
			}
			prev = p.V
		}
	}
	durationToStart := float64(first.T-rangeStart) / 1000
	durationToEnd := float64(rangeEnd-last.T) / 1000
	sampled := float64(last.T-first.T) / 1000
	avg := sampled / float64(len(s)-1)
	threshold := avg * 1.1
	if durationToStart >= threshold {
		durationToStart = avg / 2
	}
	if counter && result > 0 && first.V >= 0 {
		durationToZero := sampled * (first.V / result)
		if durationToZero < durationToStart {
			durationToStart = durationToZero
		}
	}
	if durationToEnd >= threshold {
		durationToEnd = avg / 2
	}
	factor := (sampled + durationToStart + durationToEnd) / sampled
	if rate {
		factor /= float64(rangeEnd-rangeStart) / 1000
	}
	return result * factor, true
}

func instantDelta(s []model.Sample, rate bool) (float64, bool) {
	if len(s) < 2 {
		return 0, false
	}
	last, prev := s[len(s)-1], s[len(s)-2]
	var r float64
	if rate && last.V < prev.V {
		r = last.V // counter reset
	} else {
		r = last.V - prev.V
	}
	dt := float64(last.T-prev.T) / 1000
	if rate {
		if dt == 0 {
			return 0, false
		}
		r /= dt
	}
	return r, true
}

// linearRegression returns the slope (per second) and the value at
// interceptTime (ms).
func linearRegression(s []model.Sample, interceptTime int64) (float64, float64) {
	var n, sumX, sumY, sumXY, sumX2 float64
	constY := true
	for i, p := range s {
		if i > 0 && p.V != s[0].V {
			constY = false
		}
		x := float64(p.T-interceptTime) / 1000
		n++
		sumX += x
		sumY += p.V
		sumXY += x * p.V
		sumX2 += x * x
	}
	if constY {
		if math.IsInf(s[0].V, 0) {
			return math.NaN(), math.NaN()
		}
		return 0, s[0].V
	}
	covXY := sumXY - sumX*sumY/n
	varX := sumX2 - sumX*sumX/n
	slope := covXY / varX
	intercept := sumY/n - slope*sumX/n
	return slope, intercept
}

type bucket struct {
	upper float64
	count float64
}

func histogramQuantile(ev *evaluator, a []Expr) (*value, error) {
	q, err := ev.eval(a[0])
	if err != nil {
		return nil, err
	}
	v, err := ev.eval(a[1])
	if err != nil {
		return nil, err
	}
	type group struct {
		labels  model.Labels
		buckets []*vec
		uppers  []float64
	}
	groups := map[string]*group{}
	var order []string
	for _, x := range v.vecs {
		le := x.labels.Get("le")
		upper, err := strconv.ParseFloat(le, 64)
		if err != nil {
			continue // not a bucket
		}
		ls := x.labels.Without(model.MetricName, "le")
		k := ls.Key()
		g := groups[k]
		if g == nil {
			g = &group{labels: ls}
			groups[k] = g
			order = append(order, k)
		}
		g.buckets = append(g.buckets, x)
		g.uppers = append(g.uppers, upper)
	}
	out := &value{t: TypeVector}
	for _, k := range order {
		g := groups[k]
		y := newVec(g.labels, ev.n())
		for i := 0; i < ev.n(); i++ {
			var bs []bucket
			for j, b := range g.buckets {
				if b.has[i] {
					bs = append(bs, bucket{g.uppers[j], b.vals[i]})
				}
			}
			if len(bs) == 0 {
				continue
			}
			y.vals[i], y.has[i] = bucketQuantile(q.scalar[i], bs), true
		}
		out.vecs = append(out.vecs, y)
	}
	return out, nil
}

func bucketQuantile(q float64, bs []bucket) float64 {
	if math.IsNaN(q) {
		return math.NaN()
	}
	if q < 0 {
		return math.Inf(-1)
	}
	if q > 1 {
		return math.Inf(1)
	}
	sort.Slice(bs, func(i, j int) bool { return bs[i].upper < bs[j].upper })
	if !math.IsInf(bs[len(bs)-1].upper, 1) {
		return math.NaN()
	}
	// Merge duplicate bounds and force monotonic counts.
	merged := bs[:0:0]
	for _, b := range bs {
		if n := len(merged); n > 0 && merged[n-1].upper == b.upper {
			merged[n-1].count += b.count
			continue
		}
		merged = append(merged, b)
	}
	bs = merged
	max := math.Inf(-1)
	for i := range bs {
		if bs[i].count > max {
			max = bs[i].count
		} else {
			bs[i].count = max
		}
	}
	if len(bs) < 2 {
		return math.NaN()
	}
	observations := bs[len(bs)-1].count
	if observations == 0 {
		return math.NaN()
	}
	rank := q * observations
	b := sort.Search(len(bs)-1, func(i int) bool { return bs[i].count >= rank })
	if b == len(bs)-1 {
		return bs[len(bs)-2].upper
	}
	if b == 0 && bs[0].upper <= 0 {
		return bs[0].upper
	}
	var start float64
	end := bs[b].upper
	count := bs[b].count
	if b > 0 {
		start = bs[b-1].upper
		count -= bs[b-1].count
		rank -= bs[b-1].count
	}
	return start + (end-start)*(rank/count)
}
