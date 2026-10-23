package observability

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"wemanageit/internal/platform"
	"wemanageit/internal/telemetry/ingest"
	"wemanageit/internal/telemetry/model"
	"wemanageit/internal/telemetry/promql"
	"wemanageit/internal/telemetry/query"
)

var operatorUser = platform.User{ID: "00000000-0000-0000-0000-0000000000c1", Username: "operator", Role: "operator"}

// alertLog captures Raise and Resolve.
type alertLog struct {
	mu       sync.Mutex
	raised   []Event
	resolved []string
}

func (l *alertLog) hook(m *Module) {
	m.Raise = func(_ context.Context, e Event) error {
		l.mu.Lock()
		defer l.mu.Unlock()
		l.raised = append(l.raised, e)
		return nil
	}
	m.Resolve = func(_ context.Context, key, _ string) error {
		l.mu.Lock()
		defer l.mu.Unlock()
		l.resolved = append(l.resolved, key)
		return nil
	}
}

func (l *alertLog) counts() (int, int) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.raised), len(l.resolved)
}

func writeSample(t *testing.T, m *Module, name string, labels map[string]string, at time.Time, v float64) {
	t.Helper()
	ls := map[string]string{"__name__": name}
	for k, x := range labels {
		ls[k] = x
	}
	s := model.Series{Labels: model.FromMap(ls), Samples: []model.Sample{{T: at.UnixMilli(), V: v}}}
	ctx := context.Background()
	if err := m.write(ctx, ingest.Sender{Environment: envA, Source: "test"}, ingest.Batch{Series: []model.Series{s}}); err != nil {
		t.Fatal(err)
	}
	if err := m.Store.Flush(ctx); err != nil {
		t.Fatal(err)
	}
}

func q(js string) json.RawMessage { return json.RawMessage(js) }

func thresholdRule(title, metric string, forS, keepS int) RuleInput {
	return RuleInput{Title: title, Kind: "alert", Group: RuleGroupRef{Name: "g-" + title, IntervalSeconds: 30},
		Queries: []json.RawMessage{
			q(`{"refId":"A","datasource":{"uid":"wmi-metrics"},"expr":"` + metric + `","instant":true}`),
			q(`{"refId":"B","datasource":{"uid":"__expr__"},"type":"reduce","expression":"A","reducer":"last"}`),
			q(`{"refId":"C","datasource":{"uid":"__expr__"},"type":"threshold","expression":"B","conditions":[{"evaluator":{"type":"gt","params":[3]}}]}`),
		},
		Condition: "C", For: Duration(forS), KeepFiringFor: Duration(keepS),
		Labels: map[string]string{"severity": "critical"}, Annotations: map[string]string{"summary": "load {{ $value }} on {{ $labels.job }}"}}
}

func createRule(t *testing.T, h http.Handler, in RuleInput) Rule {
	t.Helper()
	w := call(t, h, "POST", "/api/observe/rules", in, operatorUser, nil)
	if w.Code != 201 {
		t.Fatalf("create rule: %d %s", w.Code, w.Body)
	}
	var r Rule
	_ = json.Unmarshal(w.Body.Bytes(), &r)
	return r
}

func states(t *testing.T, h http.Handler, uid string) []InstanceState {
	t.Helper()
	w := call(t, h, "GET", "/api/observe/rules/"+uid+"/state", nil, viewerUser, nil)
	var out []InstanceState
	_ = json.Unmarshal(w.Body.Bytes(), &out)
	return out
}

func TestRuleLifecycle(t *testing.T) {
	m, _ := testModule(t)
	var log alertLog
	log.hook(m)
	h, _ := mux(m)
	ctx := context.Background()
	rule := createRule(t, h, thresholdRule("HighLoad", "test_load", 60, 60))
	if rule.UID == "" || rule.Group.ID == "" || !rule.Covers.All {
		t.Fatalf("%+v", rule)
	}
	base := time.Now().Add(-20 * time.Minute).Truncate(time.Second)
	job := map[string]string{"job": "api"}
	step := func(sec int, v float64, want string) {
		t.Helper()
		at := base.Add(time.Duration(sec) * time.Second)
		writeSample(t, m, "test_load", job, at, v)
		if err := m.evalGroup(ctx, rule.Group.ID, at); err != nil {
			t.Fatal(err)
		}
		st := states(t, h, rule.UID)
		if len(st) != 1 || st[0].State != want {
			t.Fatalf("at %ds: %+v, want %s", sec, st, want)
		}
	}
	step(0, 5, "pending")
	step(30, 5, "pending")
	if r, _ := log.counts(); r != 0 {
		t.Fatal("raised while pending")
	}
	step(60, 5, "firing")
	if r, _ := log.counts(); r != 1 {
		t.Fatalf("raised %d", r)
	}
	e := log.raised[0]
	if !strings.HasPrefix(e.Key, "obs:") || e.Type != "observability_rule" || e.Level != "critical" || e.Details["label.job"] != "api" ||
		e.Details["annotation.summary"] != "load 5 on api" || e.Details["rule_uid"] != rule.UID || e.Details["value"] != "5" ||
		e.Details["label.alertname"] != "HighLoad" || e.EnvironmentID != envA || e.Message != "HighLoad: load 5 on api" {
		t.Fatalf("event %+v", e)
	}
	step(90, 1, "recovering")
	if _, res := log.counts(); res != 0 {
		t.Fatal("resolved while recovering")
	}
	step(150, 1, "normal")
	if _, res := log.counts(); res != 1 || log.resolved[0] != e.Key {
		t.Fatalf("resolved %v", log.resolved)
	}
	w := call(t, h, "GET", "/api/observe/rules/"+rule.UID+"/history", nil, viewerUser, nil)
	var hist []HistoryItem
	_ = json.Unmarshal(w.Body.Bytes(), &hist)
	var path []string
	for i := len(hist) - 1; i >= 0; i-- {
		path = append(path, hist[i].From+">"+hist[i].To)
	}
	if strings.Join(path, ",") != "normal>pending,pending>firing,firing>recovering,recovering>normal" {
		t.Fatalf("history %v", path)
	}
	got, _ := m.loadRule(ctx, rule.UID)
	if got.LastEval == nil || got.LastError != "" || got.Health != "ok" {
		t.Fatalf("%+v", got)
	}
}

func TestSilenceSuppressesRaise(t *testing.T) {
	m, _ := testModule(t)
	var log alertLog
	log.hook(m)
	h, _ := mux(m)
	ctx := context.Background()
	rule := createRule(t, h, thresholdRule("Silenced", "silenced_load", 0, 0))
	w := call(t, h, "POST", "/api/observe/silences", SilenceInput{Matchers: []Matcher{{"job", "=", "api"}}, EndsAt: time.Now().Add(time.Hour), Comment: "deploy"}, operatorUser, nil)
	if w.Code != 201 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	var sil Silence
	_ = json.Unmarshal(w.Body.Bytes(), &sil)
	if sil.State != "active" {
		t.Fatalf("%+v", sil)
	}
	now := time.Now()
	writeSample(t, m, "silenced_load", map[string]string{"job": "api"}, now, 9)
	_ = m.evalGroup(ctx, rule.Group.ID, now)
	st := states(t, h, rule.UID)
	if len(st) != 1 || st[0].State != "firing" || !st[0].Silenced || st[0].Raised {
		t.Fatalf("%+v", st)
	}
	if r, _ := log.counts(); r != 0 {
		t.Fatal("raised a silenced instance")
	}
	if w := call(t, h, "DELETE", "/api/observe/silences/"+sil.ID, nil, operatorUser, nil); w.Code != 200 {
		t.Fatalf("%d", w.Code)
	}
	_ = m.evalGroup(ctx, rule.Group.ID, now.Add(30*time.Second))
	if r, _ := log.counts(); r != 1 {
		t.Fatal("not raised once the silence expired")
	}
	w = call(t, h, "GET", "/api/observe/silences", nil, viewerUser, nil)
	var list []Silence
	_ = json.Unmarshal(w.Body.Bytes(), &list)
	if len(list) != 1 || list[0].State != "expired" {
		t.Fatalf("%+v", list)
	}
}

func TestNoDataAndErrorModes(t *testing.T) {
	m, db := testModule(t)
	var log alertLog
	log.hook(m)
	h, _ := mux(m)
	ctx := context.Background()
	rule := createRule(t, h, thresholdRule("Missing", "missing_metric", 0, 0))
	now := time.Now()
	_ = m.evalGroup(ctx, rule.Group.ID, now)
	st := states(t, h, rule.UID)
	if len(st) != 1 || st[0].State != "nodata" || st[0].Labels["alertname"] != "Missing" {
		t.Fatalf("%+v", st)
	}
	in := thresholdRule("Missing", "missing_metric", 0, 0)
	in.NoDataState = "Alerting"
	if w := call(t, h, "PUT", "/api/observe/rules/"+rule.UID, in, operatorUser, nil); w.Code != 200 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	_ = m.evalGroup(ctx, rule.Group.ID, now.Add(30*time.Second))
	if st := states(t, h, rule.UID); st[0].State != "firing" {
		t.Fatalf("%+v", st)
	}
	if r, _ := log.counts(); r != 1 || log.raised[0].Details["label.alertname"] != "Missing" || log.raised[0].Level != "critical" {
		t.Fatalf("%+v", log.raised)
	}

	// An external source the editor was never checked for fails at
	// evaluation: execErrState decides.
	bad := `[{"refId":"A","datasource":{"uid":"ds-gone"},"relativeTimeRange":{"from":600,"to":0}}]`
	if _, err := db.Exec(ctx, `UPDATE obs_rules SET queries=$2, condition='A', exec_err='Error' WHERE uid=$1`, rule.UID, bad); err != nil {
		t.Fatal(err)
	}
	_ = m.evalGroup(ctx, rule.Group.ID, now.Add(60*time.Second))
	if st := states(t, h, rule.UID); st[0].State != "error" {
		t.Fatalf("%+v", st)
	}
	if _, res := log.counts(); res != 1 {
		t.Fatal("leaving firing for error must resolve")
	}
	got, _ := m.loadRule(ctx, rule.UID)
	if got.LastError == "" || got.Health != "error" {
		t.Fatalf("%+v", got)
	}
	_, _ = db.Exec(ctx, `UPDATE obs_rules SET exec_err='KeepLast' WHERE uid=$1`, rule.UID)
	_ = m.evalGroup(ctx, rule.Group.ID, now.Add(90*time.Second))
	if st := states(t, h, rule.UID); st[0].State != "error" {
		t.Fatalf("KeepLast: %+v", st)
	}
}

func TestRecordingRuleAndPresence(t *testing.T) {
	m, _ := testModule(t)
	var log alertLog
	log.hook(m)
	h, _ := mux(m)
	ctx := context.Background()
	now := time.Now().Add(-time.Minute).Truncate(time.Second)
	writeSample(t, m, "rec_load", map[string]string{"job": "a"}, now, 2)
	writeSample(t, m, "rec_load", map[string]string{"job": "b"}, now, 3)
	rec := createRule(t, h, RuleInput{Title: "sum", Kind: "record", Group: RuleGroupRef{Name: "rec", IntervalSeconds: 60},
		Queries: []json.RawMessage{q(`{"refId":"A","datasource":{"uid":"wmi-metrics"},"expr":"sum(rec_load)","instant":true}`)},
		Record:  &RecordSpec{Metric: "job:rec_load:sum"}, Labels: map[string]string{"team": "core"}})
	if err := m.evalGroup(ctx, rec.Group.ID, now); err != nil {
		t.Fatal(err)
	}
	if err := m.Store.Flush(ctx); err != nil {
		t.Fatal(err)
	}
	frames, err := m.Engine.Metrics(ctx, "A", query.MetricQuery{Expr: `job:rec_load:sum{team="core"}`, Instant: true, Start: now, End: now.Add(time.Second), Scope: promql.Scope{All: true, Instance: true}})
	if err != nil {
		t.Fatal(err)
	}
	v := framesToValue(frames, now)
	if len(v.Series) != 1 || v.Series[0].V[0] != 5 {
		t.Fatalf("recorded: %+v", v)
	}

	content := "groups:\n- name: prom\n  rules:\n  - alert: LoadHigh\n    expr: rec_load > 2.5\n    labels: {severity: warning}\n  - record: job:rec:max\n    expr: max(rec_load)\n"
	w := call(t, h, "POST", "/api/observe/rules/import", ImportInput{Format: "prometheus", Content: content, DryRun: true}, operatorUser, nil)
	var res struct {
		Rules   []ImportedRule `json:"rules"`
		Errors  []string       `json:"errors"`
		Created int            `json:"created"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &res)
	if w.Code != 200 || len(res.Rules) != 2 || len(res.Errors) != 0 || res.Created != 0 {
		t.Fatalf("dry run: %d %s", w.Code, w.Body)
	}
	w = call(t, h, "POST", "/api/observe/rules/import", ImportInput{Format: "prometheus", Content: content}, operatorUser, nil)
	_ = json.Unmarshal(w.Body.Bytes(), &res)
	if res.Created != 2 {
		t.Fatalf("import: %s", w.Body)
	}
	alert, _ := m.loadRule(ctx, res.Rules[0].UID)
	if alert.ConditionMode != "presence" || alert.Kind != "alert" {
		t.Fatalf("%+v", alert)
	}
	if err := m.evalGroup(ctx, alert.Group.ID, now); err != nil {
		t.Fatal(err)
	}
	st := states(t, h, alert.UID)
	if len(st) != 1 || st[0].State != "firing" || st[0].Labels["job"] != "b" {
		t.Fatalf("presence: %+v", st)
	}
	if r, _ := log.counts(); r != 1 || log.raised[0].Level != "warning" {
		t.Fatalf("%+v", log.raised)
	}

	w = call(t, h, "POST", "/api/observe/rules/preview", map[string]any{"rule": thresholdRule("p", "rec_load", 0, 0)}, operatorUser, nil)
	var prev struct {
		Instances []struct {
			Labels map[string]string `json:"labels"`
			State  string            `json:"state"`
		} `json:"instances"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &prev)
	if w.Code != 200 || len(prev.Instances) != 2 {
		t.Fatalf("preview %d %s", w.Code, w.Body)
	}
}

func TestSLORules(t *testing.T) {
	m, _ := testModule(t)
	h, _ := mux(m)
	in := SLOInput{Name: "Checkout", SLI: SLI{Type: "ratio", Good: `http_requests_total{code!~"5.."}`, Total: `http_requests_total`},
		Target: 0.995, WindowDays: 28, Alerting: SLOAlerting{FastBurn: true, SlowBurn: true}}
	w := call(t, h, "POST", "/api/observe/slos", in, operatorUser, nil)
	if w.Code != 201 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	var slo SLO
	_ = json.Unmarshal(w.Body.Bytes(), &slo)
	if len(slo.Rules) != 7 {
		t.Fatalf("%+v", slo)
	}
	list := func() []Rule {
		w := call(t, h, "GET", "/api/observe/rules?sloId="+slo.ID, nil, viewerUser, nil)
		var out []Rule
		_ = json.Unmarshal(w.Body.Bytes(), &out)
		return out
	}
	rules := list()
	if len(rules) != 7 || rules[0].Group.Name != "SLO Checkout" || rules[0].SLOID != slo.ID {
		t.Fatalf("%+v", rules)
	}
	if w := call(t, h, "DELETE", "/api/observe/rules/"+rules[0].UID, nil, operatorUser, nil); w.Code != 409 {
		t.Fatalf("deleting an SLO rule: %d", w.Code)
	}
	in.Alerting.SlowBurn = false
	in.Version = slo.Version
	if w := call(t, h, "PUT", "/api/observe/slos/"+slo.ID, in, operatorUser, nil); w.Code != 200 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	if n := len(list()); n != 6 {
		t.Fatalf("%d rules after update", n)
	}
	w = call(t, h, "GET", "/api/observe/slos/"+slo.ID+"/report", nil, viewerUser, nil)
	var rep SLOReport
	_ = json.Unmarshal(w.Body.Bytes(), &rep)
	if w.Code != 200 || rep.Window != "28d" || len(rep.BurnRates) != 4 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	if w := call(t, h, "DELETE", "/api/observe/slos/"+slo.ID, nil, operatorUser, nil); w.Code != 200 {
		t.Fatalf("%d", w.Code)
	}
	if n := len(list()); n != 0 {
		t.Fatalf("%d rules after delete", n)
	}
}

func TestRulePermissionsAndExtras(t *testing.T) {
	m, db := testModule(t)
	seed(t, m, db)
	h, _ := mux(m)
	ctx := context.Background()
	in := thresholdRule("Perm", "node_load1", 0, 0)
	if w := call(t, h, "POST", "/api/observe/rules", in, viewerUser, nil); w.Code != 403 {
		t.Fatalf("viewer create: %d", w.Code)
	}
	if w := call(t, h, "GET", "/api/observe/rules", nil, platform.User{}, nil); w.Code != 401 {
		t.Fatalf("anonymous list: %d", w.Code)
	}
	bad := in
	bad.Group.IntervalSeconds = 5
	if w := call(t, h, "POST", "/api/observe/rules", bad, operatorUser, nil); w.Code != 400 {
		t.Fatalf("interval 5s: %d", w.Code)
	}
	// The editor's reach is stored: a rule saved by someone who reaches
	// only server A covers only A.
	w := call(t, h, "POST", "/api/observe/rules", in, operatorUser, onlyA)
	var rule Rule
	_ = json.Unmarshal(w.Body.Bytes(), &rule)
	if w.Code != 201 || rule.Covers.All || len(rule.Covers.Environments) != 1 || rule.Covers.Environments[0] != envA {
		t.Fatalf("%d %+v", w.Code, rule.Covers)
	}
	var log alertLog
	log.hook(m)
	_ = m.evalGroup(ctx, rule.Group.ID, time.Now())
	for _, s := range states(t, h, rule.UID) {
		if s.Labels[model.Environment] != envA {
			t.Fatalf("evaluated outside the editor's reach: %+v", s)
		}
	}
	if w := call(t, h, "GET", "/api/observe/rules", nil, viewerUser, nil); w.Code != 200 {
		t.Fatalf("viewer list: %d", w.Code)
	}
	if w := call(t, h, "POST", "/api/observe/rules/"+rule.UID+"/pause", nil, operatorUser, nil); w.Code != 200 || !strings.Contains(w.Body.String(), `"paused":true`) {
		t.Fatalf("pause: %d %s", w.Code, w.Body)
	}

	thr := ThresholdRule{Title: "Zabbix CPU", Query: q(`{"expr":"node_load1"}`), Reducer: "avg", Op: "ge", Threshold: 10, For: 120}
	if w := call(t, h, "POST", "/api/observe/rules/from-threshold", thr, operatorUser, nil); w.Code != 201 || !strings.Contains(w.Body.String(), `"condition":"C"`) {
		t.Fatalf("from-threshold: %d %s", w.Code, w.Body)
	}
	thr.Title = "Zabbix CPU 2"
	uid, err := m.RuleFromThreshold(platform.WithUser(ctx, adminUser), thr)
	if err != nil || uid == "" {
		t.Fatal(err)
	}

	corr := CorrelationInput{SourceUID: "wmi-logs", Label: "Trace", Field: "traceId", Target: CorrelationTarget{DatasourceUID: "wmi-traces", Query: map[string]any{"query": "${__value.raw}"}},
		Transform: []CorrelationTransform{{Type: "regex", Expression: `trace=(\w+)`}}}
	if w := call(t, h, "POST", "/api/observe/correlations", corr, operatorUser, nil); w.Code != 403 {
		t.Fatalf("operator correlation: %d", w.Code)
	}
	w = call(t, h, "POST", "/api/observe/correlations", corr, adminUser, nil)
	if w.Code != 201 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	var c Correlation
	_ = json.Unmarshal(w.Body.Bytes(), &c)
	corr.Label, corr.Version = "Open trace", 1
	if w := call(t, h, "PUT", "/api/observe/correlations/"+c.ID, corr, adminUser, nil); w.Code != 200 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	if w := call(t, h, "GET", "/api/observe/correlations", nil, viewerUser, nil); !strings.Contains(w.Body.String(), "Open trace") {
		t.Fatal(w.Body.String())
	}

	nowMs := time.Now().UnixMilli()
	if w := call(t, h, "POST", "/api/observe/annotations", AnnotationInput{Time: nowMs, Text: "untagged"}, operatorUser, nil); w.Code != 400 {
		t.Fatalf("untagged org annotation: %d", w.Code)
	}
	w = call(t, h, "POST", "/api/observe/annotations", AnnotationInput{Time: nowMs, Text: "deploy", Tags: []string{"deploy"}}, operatorUser, nil)
	if w.Code != 201 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	var a Annotation
	_ = json.Unmarshal(w.Body.Bytes(), &a)
	if w := call(t, h, "POST", "/api/observe/annotations", AnnotationInput{Time: nowMs, Text: "db b", Tags: []string{"deploy"}, EnvironmentID: envB}, operatorUser, nil); w.Code != 201 {
		t.Fatalf("%d", w.Code)
	}
	w = call(t, h, "GET", "/api/observe/annotations?from=now-1h&to=now&tags=deploy", nil, viewerUser, onlyA)
	var anns []Annotation
	_ = json.Unmarshal(w.Body.Bytes(), &anns)
	if len(anns) != 1 || anns[0].Text != "deploy" {
		t.Fatalf("scoped annotations: %s", w.Body)
	}
	if w := call(t, h, "DELETE", "/api/observe/annotations/"+jsonID(a.ID), nil, viewerUser, nil); w.Code != 403 {
		t.Fatalf("viewer delete: %d", w.Code)
	}
	if w := call(t, h, "DELETE", "/api/observe/annotations/"+jsonID(a.ID), nil, operatorUser, nil); w.Code != 200 {
		t.Fatalf("author delete: %d", w.Code)
	}
}

func jsonID(id int64) string { b, _ := json.Marshal(id); return string(b) }
