package promql

import (
	"context"
	"math"
	"math/rand"
	"strings"
	"testing"
	"time"

	"wemanageit/internal/telemetry/model"
)

// memory is an in-memory Querier.
type memory []model.Series

func (m memory) Select(_ context.Context, mint, maxt int64, ms []*Matcher) ([]model.Series, error) {
	var out []model.Series
	for _, s := range m {
		if !MatchLabels(ms, s.Labels) {
			continue
		}
		var pts []model.Sample
		for _, p := range s.Samples {
			if p.T >= mint && p.T <= maxt {
				pts = append(pts, p)
			}
		}
		if len(pts) > 0 {
			out = append(out, model.Series{Labels: s.Labels, Samples: pts})
		}
	}
	return out, nil
}

func series(labels string, start, step int64, vals ...float64) model.Series {
	m := map[string]string{}
	name, rest, _ := strings.Cut(labels, "{")
	m[model.MetricName] = name
	rest = strings.TrimSuffix(rest, "}")
	for _, kv := range strings.Split(rest, ",") {
		if k, v, ok := strings.Cut(kv, "="); ok {
			m[strings.TrimSpace(k)] = strings.Trim(strings.TrimSpace(v), `"`)
		}
	}
	s := model.Series{Labels: model.FromMap(m)}
	for i, v := range vals {
		s.Samples = append(s.Samples, model.Sample{T: start + int64(i)*step, V: v})
	}
	return s
}

// load has counters every 15 s from t=0 for 10 minutes.
func testData() memory {
	var ramp, ramp2, gauge []float64
	for i := 0; i <= 40; i++ {
		ramp = append(ramp, float64(i*10))  // 10 per 15 s
		ramp2 = append(ramp2, float64(i*2)) // 2 per 15 s
		gauge = append(gauge, float64(i%5))
	}
	reset := append([]float64(nil), ramp...)
	for i := 20; i <= 40; i++ {
		reset[i] = float64((i - 20) * 10) // reset at 5 minutes
	}
	return memory{
		series(`http_requests_total{job="api",instance="a",code="200"}`, 0, 15000, ramp...),
		series(`http_requests_total{job="api",instance="b",code="200"}`, 0, 15000, ramp2...),
		series(`http_requests_total{job="api",instance="a",code="500"}`, 0, 15000, reset...),
		series(`temp{room="kitchen"}`, 0, 15000, gauge...),
		series(`node_cpu{instance="a",mode="idle"}`, 0, 15000, ramp...),
		series(`node_cpu{instance="a",mode="user"}`, 0, 15000, ramp2...),
		series(`node_info{instance="a",os="linux"}`, 0, 15000, ones(41)...),
		series(`node_info{instance="b",os="bsd"}`, 0, 15000, ones(41)...),
		series(`lat_bucket{le="0.1"}`, 0, 15000, ones(41)...),
		series(`lat_bucket{le="0.5"}`, 0, 15000, fill(41, 3)...),
		series(`lat_bucket{le="1"}`, 0, 15000, fill(41, 4)...),
		series(`lat_bucket{le="+Inf"}`, 0, 15000, fill(41, 4)...),
	}
}

func ones(n int) []float64 { return fill(n, 1) }
func fill(n int, v float64) []float64 {
	out := make([]float64, n)
	for i := range out {
		out[i] = v
	}
	return out
}

func instant(t *testing.T, q string, at time.Duration) *Result {
	t.Helper()
	e, err := Parse(q)
	if err != nil {
		t.Fatalf("parse %q: %v", q, err)
	}
	res, err := (&Engine{}).Instant(context.Background(), testData(), e, at.Milliseconds())
	if err != nil {
		t.Fatalf("eval %q: %v", q, err)
	}
	return res
}

func values(r *Result) map[string]float64 {
	out := map[string]float64{}
	for _, s := range r.Series {
		out[s.Labels.String()] = s.Samples[len(s.Samples)-1].V
	}
	return out
}

func near(a, b float64) bool {
	if math.IsNaN(a) && math.IsNaN(b) {
		return true
	}
	return math.Abs(a-b) <= 1e-9*math.Max(1, math.Abs(b))
}

func TestEvalCases(t *testing.T) {
	cases := []struct {
		q    string
		at   time.Duration
		want map[string]float64
	}{
		{`temp`, 5 * time.Minute, map[string]float64{`temp{room="kitchen"}`: 0}},
		{`http_requests_total{instance="a", code="200"}`, 5 * time.Minute, map[string]float64{`http_requests_total{code="200", instance="a", job="api"}`: 200}},
		// 10 per 15 s is 2/3 per second, exactly, inside the data.
		{`rate(http_requests_total{code="200",instance="a"}[1m])`, 5 * time.Minute, map[string]float64{`{code="200", instance="a", job="api"}`: 10.0 / 15}},
		{`increase(http_requests_total{code="200",instance="a"}[1m])`, 5 * time.Minute, map[string]float64{`{code="200", instance="a", job="api"}`: 40}},
		// The reset at 5m is compensated.
		{`increase(http_requests_total{code="500"}[1m])`, 5*time.Minute + 30*time.Second, map[string]float64{`{code="500", instance="a", job="api"}`: 80.0 / 3}},
		{`irate(http_requests_total{code="200",instance="b"}[1m])`, 5 * time.Minute, map[string]float64{`{code="200", instance="b", job="api"}`: 2.0 / 15}},
		{`sum by (job) (rate(http_requests_total{code="200"}[1m]))`, 5 * time.Minute, map[string]float64{`{job="api"}`: 12.0 / 15}},
		{`sum without (instance, code) (http_requests_total)`, 5 * time.Minute, map[string]float64{`{job="api"}`: 200 + 40 + 0}},
		{`count(http_requests_total)`, 5 * time.Minute, map[string]float64{`{}`: 3}},
		{`max(http_requests_total) - min(http_requests_total)`, 5 * time.Minute, map[string]float64{`{}`: 200}},
		{`topk(1, http_requests_total)`, 5 * time.Minute, map[string]float64{`http_requests_total{code="200", instance="a", job="api"}`: 200}},
		{`bottomk(1, http_requests_total)`, 5 * time.Minute, map[string]float64{`http_requests_total{code="500", instance="a", job="api"}`: 0}},
		{`quantile(0.5, http_requests_total)`, 5 * time.Minute, map[string]float64{`{}`: 40}},
		{`http_requests_total > 100`, 5 * time.Minute, map[string]float64{`http_requests_total{code="200", instance="a", job="api"}`: 200}},
		{`http_requests_total > bool 100`, 5 * time.Minute, map[string]float64{`{code="200", instance="a", job="api"}`: 1, `{code="200", instance="b", job="api"}`: 0, `{code="500", instance="a", job="api"}`: 0}},
		{`2 * 3 + 1`, 0, nil},
		{`node_cpu * on(instance) group_left(os) node_info`, 5 * time.Minute, map[string]float64{`{instance="a", mode="idle", os="linux"}`: 200, `{instance="a", mode="user", os="linux"}`: 40}},
		{`sum by (instance) (node_cpu) / on(instance) node_info`, 5 * time.Minute, map[string]float64{`{instance="a"}`: 240}},
		{`node_info and on(instance) node_cpu`, 5 * time.Minute, map[string]float64{`node_info{instance="a", os="linux"}`: 1}},
		{`node_info unless on(instance) node_cpu`, 5 * time.Minute, map[string]float64{`node_info{instance="b", os="bsd"}`: 1}},
		{`temp or node_info`, 5 * time.Minute, map[string]float64{`temp{room="kitchen"}`: 0, `node_info{instance="a", os="linux"}`: 1, `node_info{instance="b", os="bsd"}`: 1}},
		{`histogram_quantile(0.5, lat_bucket)`, 5 * time.Minute, map[string]float64{`{}`: 0.1 + 0.4*(1.0/2)}},
		{`histogram_quantile(0.99, lat_bucket)`, 5 * time.Minute, map[string]float64{`{}`: 0.5 + 0.5*(0.96/1)}},
		{`avg_over_time(temp[1m])`, 5 * time.Minute, map[string]float64{`{room="kitchen"}`: (2 + 3 + 4 + 0) / 4.0}},
		{`max_over_time(temp[1m])`, 5 * time.Minute, map[string]float64{`{room="kitchen"}`: 4}},
		{`last_over_time(temp[1m])`, 5 * time.Minute, map[string]float64{`temp{room="kitchen"}`: 0}},
		{`count_over_time(temp[1m])`, 5 * time.Minute, map[string]float64{`{room="kitchen"}`: 4}},
		{`changes(temp[1m])`, 5 * time.Minute, map[string]float64{`{room="kitchen"}`: 3}},
		{`resets(http_requests_total{code="500"}[1m])`, 5*time.Minute + 30*time.Second, map[string]float64{`{code="500", instance="a", job="api"}`: 1}},
		{`deriv(http_requests_total{code="200",instance="a"}[2m])`, 5 * time.Minute, map[string]float64{`{code="200", instance="a", job="api"}`: 10.0 / 15}},
		{`predict_linear(http_requests_total{code="200",instance="a"}[2m], 60)`, 5 * time.Minute, map[string]float64{`{code="200", instance="a", job="api"}`: 240}},
		{`temp offset 15s`, 5 * time.Minute, map[string]float64{`temp{room="kitchen"}`: 4}},
		{`temp @ 30`, 5 * time.Minute, map[string]float64{`temp{room="kitchen"}`: 2}},
		{`label_replace(temp, "where", "in-$1", "room", "(.*)")`, 5 * time.Minute, map[string]float64{`temp{room="kitchen", where="in-kitchen"}`: 0}},
		{`label_join(node_info, "x", "-", "instance", "os")`, 5 * time.Minute, map[string]float64{`node_info{instance="a", os="linux", x="a-linux"}`: 1, `node_info{instance="b", os="bsd", x="b-bsd"}`: 1}},
		{`absent(nonexistent{job="x"})`, 5 * time.Minute, map[string]float64{`{job="x"}`: 1}},
		{`absent(temp)`, 5 * time.Minute, map[string]float64{}},
		{`clamp_max(http_requests_total{code="200"}, 50)`, 5 * time.Minute, map[string]float64{`{code="200", instance="a", job="api"}`: 50, `{code="200", instance="b", job="api"}`: 40}},
		{`vector(1) + 1`, 0, map[string]float64{`{}`: 2}},
		{`count_values("v", temp)`, 5 * time.Minute, map[string]float64{`{v="0"}`: 1}},
		{`max_over_time(rate(http_requests_total{code="200",instance="a"}[1m])[2m:30s])`, 5 * time.Minute, map[string]float64{`{code="200", instance="a", job="api"}`: 10.0 / 15}},
		{`-temp`, 5*time.Minute - 15*time.Second, map[string]float64{`{room="kitchen"}`: -4}},
		{`timestamp(temp)`, 5*time.Minute + 5*time.Second, map[string]float64{`{room="kitchen"}`: 300}},
		{`stddev(http_requests_total{code="200"})`, 5 * time.Minute, map[string]float64{`{}`: 80}},
		{`group by (job) (http_requests_total)`, 5 * time.Minute, map[string]float64{`{job="api"}`: 1}},
		{`2 ^ 3 ^ 2`, 0, nil},
	}
	for _, c := range cases {
		res := instant(t, c.q, c.at)
		if c.want == nil {
			continue
		}
		got := values(res)
		if len(got) != len(c.want) {
			t.Errorf("%s: got %v, want %v", c.q, got, c.want)
			continue
		}
		for k, w := range c.want {
			if g, ok := got[k]; !ok || !near(g, w) {
				t.Errorf("%s: %s = %v (present %v), want %v; all %v", c.q, k, g, ok, w, got)
			}
		}
	}
}

func TestScalars(t *testing.T) {
	for q, want := range map[string]float64{
		`2 * 3 + 1`: 7, `2 ^ 3 ^ 2`: 512, `-2 ^ 2`: -4, `10 % 3`: 1, `1 > bool 2`: 0, `scalar(temp)`: 0,
		`time()`: 300, `pi()`: math.Pi, `0x10`: 16, `1e3`: 1000, `(1 + 2) * 3`: 9, `5m`: 300,
	} {
		res := instant(t, q, 5*time.Minute)
		if res.Type != TypeScalar || !near(res.Scalar[0].V, want) {
			t.Errorf("%s: got %+v, want %v", q, res, want)
		}
	}
}

func TestRangeQuery(t *testing.T) {
	e, _ := Parse(`sum(rate(http_requests_total{code="200"}[1m]))`)
	res, err := (&Engine{}).Range(context.Background(), testData(), e, 120000, 300000, 30*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if res.Type != TypeMatrix || len(res.Series) != 1 || len(res.Series[0].Samples) != 7 {
		t.Fatalf("got %+v", res)
	}
	for _, p := range res.Series[0].Samples {
		if !near(p.V, 12.0/15) {
			t.Fatalf("step %d: %v", p.T, p.V)
		}
	}
}

func TestLookbackAndStaleness(t *testing.T) {
	m := memory{series(`x{a="1"}`, 0, 60000, 1, 2), {Labels: model.FromMap(map[string]string{"__name__": "y"}),
		Samples: []model.Sample{{T: 0, V: 1}, {T: 30000, V: model.StaleNaN}}}}
	e, _ := Parse(`x`)
	res, _ := (&Engine{}).Instant(context.Background(), m, e, 60000+5*60000-1)
	if len(res.Series) != 1 {
		t.Fatalf("within lookback: %+v", res)
	}
	res, _ = (&Engine{}).Instant(context.Background(), m, e, 60000+5*60000)
	if len(res.Series) != 0 {
		t.Fatalf("past lookback: %+v", res)
	}
	e, _ = Parse(`y`)
	res, _ = (&Engine{}).Instant(context.Background(), m, e, 40000)
	if len(res.Series) != 0 {
		t.Fatalf("stale: %+v", res)
	}
}

func TestParseErrors(t *testing.T) {
	for q, want := range map[string]string{
		`{}`:                            "at least one non-empty matcher",
		`{a=""}`:                        "at least one non-empty matcher",
		`rate(x)`:                       "expected type range vector",
		`sum(x[5m])`:                    "expected type instant vector",
		`holt_winters(x[5m], 0.1, 0.1)`: "not supported",
		`limitk(2, x)`:                  "not supported",
		`nope(x)`:                       "unknown function",
		`x +`:                           "unexpected end",
		`1 > 2`:                         "BOOL modifier",
		`x and 1`:                       "set operator",
		`x{a="1"`:                       "expected",
		`x[5x]`:                         "invalid",
		`x offset 5m offset 1m`:         "multiple",
		`(x)[5m]`:                       "ranges only allowed",
		`x{a=~"("}`:                     "invalid regular expression",
	} {
		_, err := Parse(q)
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: got %v, want error containing %q", q, err, want)
		}
	}
}

func TestStringRoundTrip(t *testing.T) {
	for _, q := range []string{
		`sum by (job) (rate(http_requests_total{code=~"5.."}[5m] offset 1m))`,
		`histogram_quantile(0.9, sum by (le) (rate(lat_bucket[5m])))`,
		`a * on (instance) group_left (os) b`,
		`max_over_time(x[1h:5m] @ end())`,
		`topk(5, x) > bool 2`,
		`-x`,
	} {
		e, err := Parse(q)
		if err != nil {
			t.Fatalf("%s: %v", q, err)
		}
		e2, err := Parse(e.String())
		if err != nil {
			t.Fatalf("re-parse %q (from %q): %v", e.String(), q, err)
		}
		if e.String() != e2.String() {
			t.Fatalf("not stable: %q -> %q", e.String(), e2.String())
		}
	}
}

func TestRestrictScope(t *testing.T) {
	m := memory{
		series(`up{wmi_environment="e1"}`, 0, 15000, ones(41)...),
		series(`up{wmi_environment="e2"}`, 0, 15000, ones(41)...),
		series(`up{}`, 0, 15000, ones(41)...),
		series(`up{wmi_environment="e2",x="1"}`, 0, 15000, ones(41)...),
	}
	cases := []struct {
		scope Scope
		want  int
	}{
		{Scope{All: true}, 4},
		{Scope{Environments: []string{"e1"}}, 1},
		{Scope{Environments: []string{"e1"}, Instance: true}, 2},
		{Scope{}, 0},
		{Scope{Environments: []string{"e2"}}, 2},
	}
	for _, c := range cases {
		for _, q := range []string{`up`, `sum by (wmi_environment, x) (up)`, `up or vector(0) * up`, `max_over_time(up[1m:15s])`, `absent(nothing) * 0 + up`} {
			e, _ := Parse(q)
			if err := Restrict(e, c.scope); err != nil {
				t.Fatal(err)
			}
			res, err := (&Engine{}).Instant(context.Background(), m, e, 300000)
			if err != nil {
				t.Fatalf("%s: %v", q, err)
			}
			for _, s := range res.Series {
				env := s.Labels.Get(model.Environment)
				ok := c.scope.All || (env == "" && c.scope.Instance) || contains(c.scope.Environments, env)
				if !ok && !(env == "" && strings.Contains(q, "absent")) {
					t.Errorf("%s with %+v leaked %s", q, c.scope, s.Labels)
				}
			}
			if q == `up` && len(res.Series) != c.want {
				t.Errorf("%s with %+v: %d series, want %d", q, c.scope, len(res.Series), c.want)
			}
		}
	}
	e, _ := Parse(`label_replace(up, "wmi_environment", "e1", "", "")`)
	if err := Restrict(e, Scope{}); err == nil {
		t.Fatal("label_replace into a reserved label was allowed")
	}
}

// TestRestrictProperty generates random queries and checks no series
// outside the scope comes back.
func TestRestrictProperty(t *testing.T) {
	var m memory
	envs := []string{"e1", "e2", "e3", ""}
	for i, env := range envs {
		for j := 0; j < 3; j++ {
			m = append(m, series(`m`+string(rune('a'+j))+`{wmi_environment="`+env+`",k="`+string(rune('0'+i))+`"}`, 0, 15000, ones(41)...))
		}
	}
	r := rand.New(rand.NewSource(7))
	atoms := []string{`ma`, `mb{k=~".+"}`, `mc{wmi_environment="e3"}`, `{__name__=~"m.*"}`, `rate(ma[1m])`, `max_over_time(mb[2m:30s])`}
	ops := []string{" or ", " and ", " unless ", " + on(k) ", " * ignoring(wmi_environment) "}
	for trial := 0; trial < 300; trial++ {
		q := atoms[r.Intn(len(atoms))]
		for k := 0; k < r.Intn(3); k++ {
			q = "(" + q + ")" + ops[r.Intn(len(ops))] + atoms[r.Intn(len(atoms))]
		}
		if r.Intn(2) == 0 {
			q = "sum by (wmi_environment, k) (" + q + ")"
		}
		e, err := Parse(q)
		if err != nil {
			t.Fatalf("%s: %v", q, err)
		}
		scope := Scope{Environments: []string{"e1"}}
		if err := Restrict(e, scope); err != nil {
			t.Fatal(err)
		}
		res, err := (&Engine{}).Instant(context.Background(), m, e, 300000)
		if err != nil {
			continue // matching errors are fine; leaks are not
		}
		for _, s := range res.Series {
			if env := s.Labels.Get(model.Environment); env != "" && env != "e1" {
				t.Fatalf("%s leaked %s", q, s.Labels)
			}
			if k := s.Labels.Get("k"); k != "" && k != "0" {
				t.Fatalf("%s leaked data of another environment: %s", q, s.Labels)
			}
		}
	}
}

func contains(ss []string, s string) bool {
	for _, x := range ss {
		if x == s {
			return true
		}
	}
	return false
}

func TestBudgets(t *testing.T) {
	e, _ := Parse(`http_requests_total`)
	if _, err := (&Engine{MaxSamples: 10}).Instant(context.Background(), testData(), e, 300000); err != ErrTooManySamples {
		t.Fatalf("got %v", err)
	}
	if _, err := (&Engine{MaxSeries: 1}).Instant(context.Background(), testData(), e, 300000); err != ErrTooManySeries {
		t.Fatalf("got %v", err)
	}
	if _, err := (&Engine{}).Range(context.Background(), testData(), e, 0, 1e9, time.Second); err == nil {
		t.Fatal("too many points allowed")
	}
}

func FuzzParse(f *testing.F) {
	for _, s := range []string{`sum(rate(x[5m]))`, `a{b="c"} offset 5m`, `x[1h:5m]`, `histogram_quantile(0.9, x)`} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		e, err := Parse(s)
		if err != nil {
			return
		}
		if _, err := Parse(e.String()); err != nil {
			t.Fatalf("%q parsed but its String() %q did not: %v", s, e.String(), err)
		}
	})
}
