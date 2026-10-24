package observability

import (
	"encoding/json"
	"math"
	"strings"
	"testing"
	"time"

	"wemanageit/internal/telemetry/grafana"
	"wemanageit/internal/telemetry/model"
	"wemanageit/internal/telemetry/promql"
)

func ser(labels map[string]string, vals ...float64) evSeries {
	s := evSeries{Labels: labels}
	for i, v := range vals {
		s.T = append(s.T, int64(i+1)*1000)
		s.V = append(s.V, v)
	}
	return s
}

func mustExpr(t *testing.T, js string) *exprSpec {
	t.Helper()
	e, err := parseExpr(json.RawMessage(js))
	if err != nil {
		t.Fatalf("%s: %v", js, err)
	}
	return e
}

func TestMathExpressions(t *testing.T) {
	vars := map[string]evValue{
		"A": {Series: []evSeries{ser(map[string]string{"job": "a"}, 2, 4), ser(map[string]string{"job": "b"}, 10, 20)}},
		"B": {Series: []evSeries{ser(map[string]string{"job": "a"}, 4, 8), ser(map[string]string{"job": "b"}, 5, 5)}},
		"N": scalarValue(3),
	}
	e := mustExpr(t, `{"type":"math","expression":"$A / $B * 100"}`)
	v, err := e.eval(vars, exprContext{})
	if err != nil {
		t.Fatal(err)
	}
	if len(v.Series) != 2 {
		t.Fatalf("series: %+v", v)
	}
	for _, s := range v.Series {
		want := map[string][]float64{"a": {50, 50}, "b": {200, 400}}[s.Labels["job"]]
		if s.V[0] != want[0] || s.V[1] != want[1] {
			t.Fatalf("%v: %v want %v", s.Labels, s.V, want)
		}
	}
	cases := map[string]float64{
		"2 + 3 * 4": 14, "(2 + 3) * 4": 20, "2 ^ 3 ^ 2": 512, "-$N + 1": -2, "7 % 4": 3, "abs(-2.5)": 2.5, "round(2.5)": 3,
		"ceil(1.1)": 2, "floor(1.9)": 1, "log(1)": 0, "$N > 2 && $N < 4": 1, "$N == 3 || 0": 1, "!0": 1, "${N} >= 4": 0, "1e3 / 10": 100,
	}
	for expr, want := range cases {
		n, err := parseMath(expr)
		if err != nil {
			t.Fatalf("%s: %v", expr, err)
		}
		got, err := n.eval(vars)
		if err != nil || got.Scalar == nil || *got.Scalar != want {
			t.Fatalf("%s = %+v (%v), want %v", expr, got, err, want)
		}
	}
	// Scalar broadcast and subset matching.
	vars["C"] = evValue{Series: []evSeries{ser(map[string]string{}, 1)}}
	n, _ := parseMath("$A + $C")
	got, _ := n.eval(vars)
	if len(got.Series) != 2 || got.Series[0].V[1] != 5 {
		t.Fatalf("subset broadcast: %+v", got)
	}
	n, _ = parseMath("$A * $N")
	got, _ = n.eval(vars)
	if got.Series[1].V[1] != 60 {
		t.Fatalf("scalar broadcast: %+v", got)
	}
	for _, bad := range []string{"", "$", "1 +", "foo(1)", "(1", "1 # 2"} {
		if _, err := parseMath(bad); err == nil {
			t.Fatalf("%q parsed", bad)
		}
	}
}

func TestReduceResampleThreshold(t *testing.T) {
	nan := math.NaN()
	in := evValue{Series: []evSeries{ser(map[string]string{"x": "1"}, 1, nan, 5)}}
	at := time.UnixMilli(10000)
	r := func(fn, mode string, rep *float64) float64 { return reduceValue(in, fn, mode, rep, at).Series[0].V[0] }
	if !math.IsNaN(r("mean", "strict", nil)) {
		t.Fatal("strict mean should be NaN")
	}
	if r("mean", "dropNN", nil) != 3 || r("sum", "dropNN", nil) != 6 || r("count", "dropNN", nil) != 2 || r("count", "", nil) != 3 {
		t.Fatal("dropNN")
	}
	zero := 0.0
	if r("min", "replaceNN", &zero) != 0 || r("max", "dropNN", nil) != 5 || r("last", "dropNN", nil) != 5 {
		t.Fatal("replaceNN/min/max/last")
	}
	if reduceValue(in, "last", "", nil, at).Series[0].T[0] != 3000 {
		t.Fatal("reduce keeps the last timestamp")
	}

	rs := resampleValue(evValue{Series: []evSeries{{Labels: map[string]string{}, T: []int64{1000, 2000, 6000}, V: []float64{1, 3, 9}}}},
		2*time.Second, "mean", "pad", time.UnixMilli(0), time.UnixMilli(8000))
	got := rs.Series[0]
	// buckets end at 0,2,4,6,8 s: (−2,0] none, (0,2] 1,3, (2,4] none → pad, (4,6] 9, (6,8] none → pad
	want := []float64{nan, 2, 2, 9, 9}
	for i := range want {
		if !(got.V[i] == want[i] || (math.IsNaN(want[i]) && math.IsNaN(got.V[i]))) {
			t.Fatalf("resample: %v want %v", got.V, want)
		}
	}

	th := mustExpr(t, `{"type":"threshold","expression":"B","conditions":[{"evaluator":{"type":"gt","params":[10]},"unloadEvaluator":{"type":"lt","params":[8]}}]}`)
	vars := map[string]evValue{"B": {Series: []evSeries{ser(map[string]string{"h": "a"}, 9), ser(map[string]string{"h": "b"}, 12)}}}
	v, _ := th.eval(vars, exprContext{})
	if v.Series[0].V[0] != 0 || v.Series[1].V[0] != 1 {
		t.Fatalf("threshold: %+v", v)
	}
	// a is firing: 9 is above the recovery threshold 8, so it keeps firing.
	v, _ = th.eval(vars, exprContext{Loaded: map[string]bool{labelKey(map[string]string{"h": "a"}): true}})
	if v.Series[0].V[0] != 1 {
		t.Fatalf("recovery: %+v", v)
	}
	vars["B"] = evValue{Series: []evSeries{ser(map[string]string{"h": "a"}, 7)}}
	v, _ = th.eval(vars, exprContext{Loaded: map[string]bool{labelKey(map[string]string{"h": "a"}): true}})
	if v.Series[0].V[0] != 0 {
		t.Fatalf("recovered: %+v", v)
	}
	for typ, want := range map[string]float64{"within_range": 1, "outside_range": 0, "lt": 0} {
		e := evaluatorSpec{Type: typ, Params: []float64{5, 10}}
		if boolF(e.matches(7)) != want {
			t.Fatalf("%s(7)", typ)
		}
	}
}

func TestClassicConditions(t *testing.T) {
	e := mustExpr(t, `{"type":"classic_conditions","conditions":[
		{"evaluator":{"type":"gt","params":[5]},"operator":{"type":"and"},"query":{"params":["A"]},"reducer":{"type":"avg"}},
		{"evaluator":{"type":"lt","params":[1]},"operator":{"type":"or"},"query":{"params":["B"]},"reducer":{"type":"last"}}]}`)
	vars := map[string]evValue{
		"A": {Series: []evSeries{ser(nil, 1, 2), ser(nil, 6, 8)}}, // second averages 7 > 5
		"B": {Series: []evSeries{ser(nil, 3)}},
	}
	v, err := e.eval(vars, exprContext{})
	if err != nil || len(v.Series) != 1 || v.Series[0].V[0] != 1 {
		t.Fatalf("classic: %+v %v", v, err)
	}
	vars["A"] = evValue{Series: []evSeries{ser(nil, 1)}}
	v, _ = e.eval(vars, exprContext{})
	if v.Series[0].V[0] != 0 {
		t.Fatalf("classic false: %+v", v)
	}
	if got := classicReduce([]float64{10, 15}, "percent_diff"); got != 50 {
		t.Fatalf("percent_diff %v", got)
	}
}

func TestOrderExpressionsAndQueries(t *testing.T) {
	if _, err := orderExpressions(map[string][]string{"B": {"C"}, "C": {"B"}}, map[string]bool{"A": true}); err == nil || !strings.Contains(err.Error(), "cycle") {
		t.Fatalf("cycle: %v", err)
	}
	if _, err := orderExpressions(map[string][]string{"B": {"Z"}}, map[string]bool{"A": true}); err == nil {
		t.Fatal("unknown ref")
	}
	order, err := orderExpressions(map[string][]string{"C": {"B"}, "B": {"A"}}, map[string]bool{"A": true})
	if err != nil || strings.Join(order, "") != "BC" {
		t.Fatalf("order %v %v", order, err)
	}
	ok := []json.RawMessage{
		json.RawMessage(`{"refId":"A","datasource":{"uid":"wmi-metrics"},"expr":"rate(x[$__rate_interval])"}`),
		json.RawMessage(`{"refId":"B","datasourceUid":"__expr__","model":{"type":"reduce","expression":"A","reducer":"last"}}`),
	}
	qs, err := parseQueries(ok)
	if err != nil || qs[0].From != 600 || qs[1].Expr == nil {
		t.Fatalf("parse: %+v %v", qs, err)
	}
	for _, bad := range [][]json.RawMessage{
		{json.RawMessage(`{"refId":"A","datasource":{"uid":"wmi-metrics"},"expr":"sum("}`)},
		{json.RawMessage(`{"refId":"A","datasource":{"uid":"wmi-logs"},"expr":"{app=\"x\"}"}`)},
		{json.RawMessage(`{"refId":"A","datasource":{"uid":"__expr__"},"type":"math","expression":"$Q"}`)},
		{json.RawMessage(`{"refId":"A","datasource":{"uid":"wmi-metrics"},"expr":"x"}`), json.RawMessage(`{"refId":"A","datasource":{"uid":"wmi-metrics"},"expr":"y"}`)},
	} {
		if _, err := parseQueries(bad); err == nil {
			t.Fatalf("accepted %s", bad[0])
		}
	}
}

func TestFramesToValue(t *testing.T) {
	f := model.SeriesFrame("A", model.Series{Labels: model.FromMap(map[string]string{"__name__": "up", "job": "x"}),
		Samples: []model.Sample{{T: 1000, V: 1}, {T: 2000, V: 0}}}, "")
	tbl := model.TableFrame("B", []string{"host", "value"}, []model.FieldType{model.FieldString, model.FieldNumber}, [][]any{{"a", 1.5}, {"b", nil}})
	v := framesToValue([]model.Frame{f, tbl}, time.UnixMilli(5000))
	if len(v.Series) != 3 || v.Series[0].Labels["job"] != "x" || v.Series[0].V[1] != 0 {
		t.Fatalf("%+v", v)
	}
	if v.Series[1].Labels["host"] != "a" || v.Series[1].V[0] != 1.5 || v.Series[1].T[0] != 5000 || !math.IsNaN(v.Series[2].V[0]) {
		t.Fatalf("table: %+v", v.Series[1:])
	}
}

func TestStateMachine(t *testing.T) {
	t0 := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	p := stateParams{For: time.Minute, KeepFiring: 2 * time.Minute}
	s := instState{}
	steps := []struct {
		at      int // seconds
		outcome string
		want    string
	}{
		{0, "alerting", "pending"}, {30, "alerting", "pending"}, {60, "alerting", "firing"}, {90, "alerting", "firing"},
		{120, "normal", "recovering"}, {150, "alerting", "firing"}, {180, "normal", "recovering"}, {240, "normal", "recovering"},
		{300, "normal", "normal"}, {310, "alerting", "pending"}, {320, "normal", "normal"},
		{330, "nodata", "nodata"}, {340, "keep", "nodata"}, {350, "error", "error"}, {360, "normal", "normal"},
	}
	for _, st := range steps {
		s = nextState(s, st.outcome, p, t0.Add(time.Duration(st.at)*time.Second))
		if s.State != st.want {
			t.Fatalf("at %ds after %s: %s, want %s", st.at, st.outcome, s.State, st.want)
		}
	}
	// No pending period: straight to firing; no keep firing: straight to normal.
	s = nextState(instState{}, "alerting", stateParams{}, t0)
	if s.State != "firing" || s.FiringAt == nil {
		t.Fatalf("%+v", s)
	}
	s = nextState(s, "normal", stateParams{}, t0.Add(time.Second))
	if s.State != "normal" || s.FiringAt != nil {
		t.Fatalf("%+v", s)
	}
	for in, want := range map[string]string{"NoData": "nodata", "Alerting": "alerting", "OK": "normal", "KeepLast": "keep"} {
		if noDataOutcome(in) != want {
			t.Fatalf("noData %s", in)
		}
	}
	for in, want := range map[string]string{"Error": "error", "Alerting": "alerting", "OK": "normal", "KeepLast": "keep"} {
		if execErrOutcome(in) != want {
			t.Fatalf("execErr %s", in)
		}
	}
}

func TestTemplatesEventsSilences(t *testing.T) {
	labels := map[string]string{"job": "api", "severity": "critical", "alertname": "High"}
	if got := expandTemplate(`{{ $labels.job }} is at {{ $value }} ({{humanize $value}}, {{ index $labels "severity" }})`, labels, 12346); got != "api is at 12346 (12.35k, critical)" {
		t.Fatalf("template: %q", got)
	}
	rule := &storedRule{Rule: Rule{UID: "r1", RuleInput: RuleInput{Title: "High", Annotations: map[string]string{"summary": "{{ $labels.job }} high", "runbook": "x"}}}}
	e := alertEvent(rule, "fp", labels, 3)
	if e.Key != "obs:fp" || e.Type != "observability_rule" || e.Level != "critical" || e.Message != "High: api high" ||
		e.Details["label.job"] != "api" || e.Details["annotation.summary"] != "api high" || e.Details["rule_uid"] != "r1" ||
		e.Details["rule_title"] != "High" || e.Details["generator_url"] != "#observe/rules?uid=r1" || e.Details["value"] != "3" {
		t.Fatalf("%+v", e)
	}
	if levelOf("") != "warning" || levelOf("page") != "warning" {
		t.Fatal("default level")
	}
	if fingerprint(labels, "r1") == fingerprint(labels, "r2") || len(fingerprint(labels, "r1")) != 64 {
		t.Fatal("fingerprint")
	}

	ms, err := compileMatchers([]Matcher{{"job", "=~", "ap.*"}, {"severity", "!=", "info"}})
	if err != nil {
		t.Fatal(err)
	}
	s := silenceMatcher{ms: ms}
	if !s.matches(labels, "") || s.matches(map[string]string{"job": "web"}, "") {
		t.Fatal("matchers")
	}
	if (silenceMatcher{ms: ms, folderID: "f1"}).matches(labels, "f2") {
		t.Fatal("folder")
	}
	now := time.Now()
	bad := SilenceInput{Matchers: []Matcher{{"job", "=~", ".*"}}, EndsAt: now.Add(time.Hour)}
	if checkSilence(&bad, now) == nil {
		t.Fatal("a silence matching everything was accepted")
	}
	good := SilenceInput{Matchers: []Matcher{{"job", "=", "api"}}, EndsAt: now.Add(time.Hour)}
	if err := checkSilence(&good, now); err != nil || good.StartsAt.IsZero() {
		t.Fatal(err)
	}
	if silenceState(Silence{StartsAt: now.Add(time.Hour), EndsAt: now.Add(2 * time.Hour)}, now) != "pending" ||
		silenceState(Silence{StartsAt: now.Add(-time.Hour), EndsAt: now.Add(-time.Minute)}, now) != "expired" {
		t.Fatal("state")
	}
}

func TestSLOGeneration(t *testing.T) {
	in := SLOInput{Name: "API", SLI: SLI{Type: "ratio", Good: `http_requests_total{code!~"5.."}`, Total: `http_requests_total`},
		Target: 0.995, Alerting: SLOAlerting{FastBurn: true, SlowBurn: true}}
	if err := checkSLO(&in); err != nil {
		t.Fatal(err)
	}
	rules, err := sloRules("s1", in)
	if err != nil {
		t.Fatal(err)
	}
	if len(rules) != 7 {
		t.Fatalf("%d rules", len(rules))
	}
	metrics := map[string]bool{}
	for _, r := range rules[:5] {
		metrics[r.Record.Metric] = true
		if r.Labels["slo"] != "s1" || r.Group.Name != "SLO API" {
			t.Fatalf("%+v", r)
		}
		if _, err := checkRule(&r); err != nil {
			t.Fatal(err)
		}
	}
	for _, w := range []string{"5m", "30m", "1h", "6h", "3d"} {
		if !metrics["slo:sli_error:ratio_rate"+w] {
			t.Fatalf("missing %s", w)
		}
	}
	var q struct {
		Expr string `json:"expr"`
	}
	_ = json.Unmarshal(rules[5].Queries[0], &q)
	if !strings.Contains(q.Expr, "[1h]") || !strings.Contains(q.Expr, "[5m]") || !strings.Contains(q.Expr, "> 0.072") || rules[5].Labels["severity"] != "critical" {
		t.Fatalf("fast burn: %s %v", q.Expr, rules[5].Labels)
	}
	_ = json.Unmarshal(rules[6].Queries[0], &q)
	if !strings.Contains(q.Expr, "[6h]") || !strings.Contains(q.Expr, "[30m]") || !strings.Contains(q.Expr, "> 0.03") || rules[6].ConditionMode != "presence" {
		t.Fatalf("slow burn: %s", q.Expr)
	}
	th := SLI{Type: "threshold", Query: `latency_seconds`, Op: "lt", Threshold: 0.3}
	e, _ := sloErrorExpr(th, "1h")
	if _, err := promql.Parse(e); err != nil {
		t.Fatalf("%s: %v", e, err)
	}
	bad := in
	bad.SLI.Good = "sum(x)"
	if checkSLO(&bad) == nil {
		t.Fatal("a non-selector good query without $__window was accepted")
	}
	rep := sloReportFrom(SLO{SLOInput: SLOInput{Target: 0.99, WindowDays: 28}}, map[string]float64{"28d": 0.005, "1h": 0.02, "6h": math.NaN()})
	if *rep.Achieved != 0.995 || math.Abs(*rep.BudgetRemaining-0.5) > 1e-9 || math.Abs(*rep.BurnRates["1h"]-2) > 1e-9 || rep.BurnRates["6h"] != nil {
		t.Fatalf("%+v", rep)
	}
}

func TestConvertPrometheusAndThreshold(t *testing.T) {
	groups, err := grafana.ParseRuleFile([]byte(`groups:
- name: api
  interval: 30s
  labels: {team: core}
  rules:
  - alert: HighErrors
    expr: rate(errors_total[5m]) > 1
    for: 5m
    labels: {severity: critical}
    annotations: {summary: "errors on {{ $labels.instance }}"}
  - record: job:errors:rate5m
    expr: sum by (job) (rate(errors_total[5m]))
`))
	if err != nil {
		t.Fatal(err)
	}
	rules := convertPrometheus(groups, "")
	if len(rules) != 2 {
		t.Fatal(len(rules))
	}
	a := rules[0]
	if a.Kind != "alert" || a.ConditionMode != "presence" || a.For != 300 || a.Labels["team"] != "core" || a.Group.IntervalSeconds != 30 || a.NoDataState != "OK" {
		t.Fatalf("%+v", a)
	}
	if _, err := checkRule(&a); err != nil {
		t.Fatal(err)
	}
	if rules[1].Kind != "record" || rules[1].Record.Metric != "job:errors:rate5m" {
		t.Fatalf("%+v", rules[1])
	}
	in, err := thresholdInput(ThresholdRule{Title: "CPU", Query: json.RawMessage(`{"expr":"cpu"}`), Reducer: "avg", Op: "ge", Threshold: 90})
	if err != nil {
		t.Fatal(err)
	}
	qs, err := checkRule(&in)
	if err != nil || len(qs) != 3 || in.Condition != "C" || qs[1].Expr.Reducer != "mean" || qs[2].Expr.Conditions[0].Evaluator.Type != "ge" {
		t.Fatalf("%+v %v", in, err)
	}
	if _, err := thresholdInput(ThresholdRule{Query: json.RawMessage(`{}`), Op: "bad"}); err == nil {
		t.Fatal("bad op accepted")
	}
}
