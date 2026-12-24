package observability

import (
	"context"
	"encoding/json"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"wemanageit/internal/datetime"
	"wemanageit/internal/platform"
	"wemanageit/internal/telemetry/model"
	"wemanageit/internal/telemetry/promql"
	"wemanageit/internal/telemetry/query"
)

func near(t *testing.T, what string, got *float64, want float64) {
	t.Helper()
	if got == nil || math.Abs(*got-want) > 1e-6 {
		t.Fatalf("%s: %v, want %v", what, got, want)
	}
}

// Rolling windows are plain time; calendar months follow the wall clock
// of their zone, also over a clock change.
func TestSLOWindows(t *testing.T) {
	berlin, err := time.LoadLocation("Europe/Berlin")
	if err != nil {
		t.Fatal(err)
	}
	month := func(zone string) SLOInput { return SLOInput{SLOSpec: SLOSpec{Window: windowMonth, TimeZone: zone}} }
	hours := func(d time.Duration) float64 { return d.Hours() }
	// March 2026 in Berlin loses an hour, October gains one.
	w := month("Europe/Berlin").windowAt(time.Date(2026, 3, 30, 12, 0, 0, 0, berlin))
	if hours(w.length()) != 31*24-1 || !w.From.Equal(time.Date(2026, 2, 28, 23, 0, 0, 0, time.UTC)) || !w.End.Equal(time.Date(2026, 3, 31, 22, 0, 0, 0, time.UTC)) {
		t.Fatalf("March: %v", w)
	}
	if w = month("Europe/Berlin").windowAt(time.Date(2026, 10, 2, 0, 0, 0, 0, time.UTC)); hours(w.length()) != 31*24+1 {
		t.Fatalf("October: %v", w)
	}
	// The same moment is another month elsewhere.
	at := time.Date(2026, 10, 31, 23, 30, 0, 0, time.UTC)
	if w = month("Europe/Berlin").windowAt(at); w.From.In(berlin).Month() != time.November {
		t.Fatalf("Berlin: %v", w.From)
	}
	if w = month("America/New_York").windowAt(at); w.From.In(sloZone("America/New_York")).Month() != time.October || hours(w.length()) != 31*24 {
		t.Fatalf("New York: %v", w)
	}
	// December ends in the next year.
	if w = month("UTC").windowAt(time.Date(2026, 12, 5, 0, 0, 0, 0, time.UTC)); !w.End.Equal(time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)) {
		t.Fatalf("December: %v", w)
	}
	// A rolling window does not care.
	now := time.Date(2026, 3, 30, 12, 0, 0, 0, berlin)
	for _, d := range []int{7, 28, 30, 90} {
		if w = (SLOInput{WindowDays: d}).windowAt(now); hours(w.length()) != float64(d*24) || !w.End.Equal(now) {
			t.Fatalf("%d days: %v", d, w)
		}
	}
	// Reports take whole months and inclusive dates.
	a, b, err := reportPeriod("2026-03", "", "", berlin)
	if err != nil || hours(b.Sub(a)) != 743 {
		t.Fatalf("%v %v %v", a, b, err)
	}
	if a, b, err = reportPeriod("", "2026-11-01", "2026-11-02", time.UTC); err != nil || hours(b.Sub(a)) != 48 {
		t.Fatalf("%v %v %v", a, b, err)
	}
	for _, bad := range [][3]string{{"2026-13"}, {"", "2026-11-02", "2026-11-01"}, {"", "2026-11-02", ""}, {"", "2024-01-01", "2026-01-01"}} {
		if _, _, err := reportPeriod(bad[0], bad[1], bad[2], time.UTC); err == nil {
			t.Fatalf("%v was accepted", bad)
		}
	}
}

func TestSLOStanding(t *testing.T) {
	now := time.Date(2026, 11, 11, 0, 0, 0, 0, time.UTC)
	in := SLOInput{Target: 0.99, WindowDays: 28, SLI: SLI{Type: "uptime"}, SLOSpec: SLOSpec{Window: windowRolling}}
	w := in.windowAt(now)
	// 10,000 checks, 25 failed, 100 in maintenance.
	st := standingOf(in, w, []SLOBucket{{At: now.Add(-48 * time.Hour), Good: 4975, Total: 5000, XTotal: 100}, {At: now.Add(-20 * 24 * time.Hour), Good: 5000, Total: 5000}},
		map[string]float64{"1h": 0.02, "1d": 0.03})
	near(t, "achieved", st.Achieved, 0.9975)
	near(t, "remaining", st.BudgetRemaining, 0.75)
	near(t, "minutes", st.RemainingMinutes, 0.75*0.01*28*1440)
	near(t, "events", st.RemainingEvents, 75)
	near(t, "burn 1h", st.BurnRates["1h"], 2)
	if st.BurnRates["6h"] != nil || st.State != "healthy" || st.Excluded != 100 || st.End != nil {
		t.Fatalf("%+v", st)
	}
	// Burning three times too fast, three quarters last a quarter window.
	if want := now.Add(7 * 24 * time.Hour); st.ExhaustsAt == nil || !st.ExhaustsAt.Equal(want) {
		t.Fatalf("exhausts %v, want %v", st.ExhaustsAt, want)
	}
	if len(st.History) != sloHistoryPoints || st.History[0].Remaining != 1 || st.History[len(st.History)-1].Remaining != 0.75 {
		t.Fatalf("history %+v", st.History)
	}
	// Burning exactly the budget never spends it in a rolling window.
	if st = standingOf(in, w, []SLOBucket{{At: now.Add(-time.Hour), Good: 999, Total: 1000}}, map[string]float64{"1d": 0.01}); st.ExhaustsAt != nil {
		t.Fatalf("%v", st.ExhaustsAt)
	}
	// Overspent.
	st = standingOf(in, w, []SLOBucket{{At: now.Add(-time.Hour), Good: 970, Total: 1000}}, nil)
	near(t, "overspent", st.BudgetRemaining, -2)
	if st.State != "exhausted" || st.ExhaustsAt != nil {
		t.Fatalf("%+v", st)
	}
	// Nothing measured is not perfect.
	if st = standingOf(in, w, []SLOBucket{{At: now, XTotal: 10}}, nil); st.State != "unknown" || st.Achieved != nil || st.BudgetRemaining != nil {
		t.Fatalf("%+v", st)
	}

	// Ten days into a 30-day month the budget is that of the whole month:
	// ten bad checks of 1,000 spend a third of it.
	in.Window, in.TimeZone = windowMonth, "UTC"
	w = in.windowAt(now)
	st = standingOf(in, w, []SLOBucket{{At: now.Add(-72 * time.Hour), Good: 990, Total: 1000}}, map[string]float64{"1d": 0.01})
	near(t, "month remaining", st.BudgetRemaining, 2.0/3)
	if st.End == nil || !st.End.Equal(time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)) {
		t.Fatalf("%v", st.End)
	}
	// At the budget's own rate it lasts exactly to the end of the month.
	if st.ExhaustsAt != nil {
		t.Fatalf("%v", st.ExhaustsAt)
	}
	if st = standingOf(in, w, []SLOBucket{{At: now.Add(-72 * time.Hour), Good: 990, Total: 1000}}, map[string]float64{"1d": 0.04}); st.ExhaustsAt == nil || !st.ExhaustsAt.Equal(now.Add(5*24*time.Hour)) {
		t.Fatalf("%v", st.ExhaustsAt)
	}
}

func TestSLOExcludeSpans(t *testing.T) {
	at := time.Date(2026, 11, 1, 10, 0, 0, 0, time.UTC)
	mk := func() []SLOBucket {
		out := []SLOBucket{}
		for i := range 4 {
			out = append(out, SLOBucket{At: at.Add(time.Duration(i) * sloStep), Good: 4, Total: 5})
		}
		return out
	}
	left := func(b []SLOBucket) (s string) {
		for _, x := range b {
			if x.Total > 0 {
				s += "1"
			} else {
				s += "0"
			}
			if x.Total+x.XTotal != 5 || x.Good+x.XGood != 4 {
				s += "!"
			}
		}
		return s
	}
	end := at.Add(10 * time.Minute)
	b := mk()
	excludeSpans(b, []SLOSpan{{From: at.Add(6 * time.Minute), To: &end}, {From: at.Add(-time.Hour), To: &at}})
	if left(b) != "1011" {
		t.Fatal(left(b))
	}
	b = mk()
	excludeSpans(b, []SLOSpan{{From: at.Add(14 * time.Minute)}, {From: at.Add(14 * time.Minute)}})
	if left(b) != "1100" {
		t.Fatal(left(b))
	}
}

func TestSLOChecks(t *testing.T) {
	ref := "00000000-0000-0000-0000-00000000000a"
	ok := func(change func(*SLOInput)) error {
		in := SLOInput{Name: "Site", SLI: SLI{Type: "uptime", Ref: ref}, Target: 0.999}
		change(&in)
		return checkSLO(&in)
	}
	if err := ok(func(*SLOInput) {}); err != nil {
		t.Fatal(err)
	}
	for name, change := range map[string]func(*SLOInput){
		"no monitor":        func(in *SLOInput) { in.SLI.Ref = "x" },
		"latency threshold": func(in *SLOInput) { in.SLI.Type = "latency" },
		"window":            func(in *SLOInput) { in.WindowDays = 45 },
		"window kind":       func(in *SLOInput) { in.Window = "weekly" },
		"zone":              func(in *SLOInput) { in.Window, in.TimeZone = windowMonth, "Mars/Base" },
		"tier":              func(in *SLOInput) { in.Tier = 9 },
		"runbook":           func(in *SLOInput) { in.RunbookURL = "javascript:alert(1)" },
		"runbook password":  func(in *SLOInput) { in.RunbookURL = "https://a:b@example.com/x" },
		"windows swapped": func(in *SLOInput) {
			in.Alerting.Fast = &SLOBurn{Long: "5m", Short: "1h", Factor: 2, Severity: "warning"}
		},
		"factor":      func(in *SLOInput) { in.Alerting.Slow = &SLOBurn{Long: "1d", Short: "2h", Severity: "warning"} },
		"severity":    func(in *SLOInput) { in.Alerting.Slow = &SLOBurn{Long: "1d", Short: "2h", Factor: 3, Severity: "loud"} },
		"maintenance": func(in *SLOInput) { in.Exclusions.Maintenance = []string{"all"} },
		"service":     func(in *SLOInput) { in.ServiceID = "shop" },
	} {
		if ok(change) == nil {
			t.Errorf("%s was accepted", name)
		}
	}
}

// Burn-rate alerts: the defaults, chosen windows, and thresholds nothing
// can exceed.
func TestSLOBurnRules(t *testing.T) {
	in := SLOInput{Name: "Site", SLI: SLI{Type: "uptime", Ref: "00000000-0000-0000-0000-00000000000a"}, Target: 0.999, Alerting: SLOAlerting{FastBurn: true, SlowBurn: true}}
	in.RunbookURL = "https://example.com/runbook"
	in.Exclusions.Maintenance = []string{"00000000-0000-0000-0000-00000000000b"}
	if err := checkSLO(&in); err != nil {
		t.Fatal(err)
	}
	expr := func(r RuleInput) string {
		if _, err := checkRule(&r); err != nil {
			t.Fatal(err)
		}
		var q struct {
			Expr string `json:"expr"`
		}
		_ = json.Unmarshal(r.Queries[0], &q)
		return q.Expr
	}
	rules, err := sloRules("s1", in)
	if err != nil || len(rules) != 2 {
		t.Fatalf("%d rules, %v", len(rules), err)
	}
	if e := expr(rules[0]); e != `(slo:sli_error:ratio_rate1h{slo="s1"}) > 0.0144 and (slo:sli_error:ratio_rate5m{slo="s1"}) > 0.0144` {
		t.Fatal(e)
	}
	if e := expr(rules[1]); !strings.Contains(e, "rate6h") || !strings.Contains(e, "> 0.006") || rules[1].For != 900 || rules[1].Labels["severity"] != "warning" {
		t.Fatal(e)
	}
	if rules[0].Annotations["runbook_url"] != in.RunbookURL || len(rules[0].MuteWindows) != 1 {
		t.Fatalf("%+v", rules[0])
	}
	in.Target = 0.9
	in.Alerting = SLOAlerting{FastBurn: true, Fast: &SLOBurn{Long: "3d", Short: "6h", Factor: 14, ForMinutes: 60, Severity: "info"}}
	if rules, err = sloRules("s1", in); err != nil || len(rules) != 1 {
		t.Fatal(err)
	}
	if e := expr(rules[0]); !strings.Contains(e, "rate3d") || !strings.Contains(e, "> 0.99") || rules[0].For != 3600 || rules[0].Labels["severity"] != "info" {
		t.Fatal(e)
	}
}

func TestSLOScopeCovers(t *testing.T) {
	all, a, ab := promql.Scope{All: true, Instance: true}, promql.Scope{Environments: []string{"a"}}, promql.Scope{Environments: []string{"a", "b"}}
	for _, c := range []struct {
		name string
		x, y promql.Scope
		want bool
	}{{"all covers one", all, a, true}, {"one does not cover all", a, all, false}, {"more covers fewer", ab, a, true}, {"fewer does not cover more", a, ab, false},
		{"instance", a, promql.Scope{Environments: []string{"a"}, Instance: true}, false}, {"tenant", all, promql.Scope{Owner: "2"}, false},
		{"workspaces", promql.Scope{Environments: []string{"a"}, Tenants: []string{"x"}}, a, false}} {
		if covers(c.x, c.y) != c.want {
			t.Errorf("%s", c.name)
		}
	}
}

func TestServiceLevelReportFiles(t *testing.T) {
	when := time.Date(2026, 11, 3, 8, 0, 0, 0, time.UTC)
	end, met, got, missed := when.Add(time.Hour), false, 0.98, 864.0
	rep := ServiceLevelReport{Period: "2026-11", GeneratedAt: when, Items: []ServiceLevelItem{{Name: "=HYPERLINK(\"https://example.com\")", ServiceName: "Shöp", Target: 0.999, Achieved: &got, Met: &met,
		MissedMinutes: &missed, Unit: "events", Excluded: 12, Maintenance: 1, From: when, To: end, Exclusions: []SLOExclusion{{Title: "INC-7: Provider outage", Reason: "Outside our control", StartsAt: when, EndsAt: &end}}}}}
	text := string(rep.CSV())
	if strings.Contains(text, ",=HYP") || !strings.Contains(text, "'=HYPERLINK") || !strings.Contains(text, "Missed") || !strings.Contains(text, "INC-7: Provider outage (2026-11-03T08:00:00Z to 2026-11-03T09:00:00Z): Outside our control") {
		t.Fatal(text)
	}
	pdf, err := rep.PDF(datetime.Auto)
	if err != nil || !strings.HasPrefix(string(pdf), "%PDF-") {
		t.Fatal(err)
	}
}

// Metrics become events in buckets, with maintenance and exclusions left
// out; results stay with people whose reach covers them.
func TestSLOCollectsMetrics(t *testing.T) {
	m, db := testModule(t)
	h, _ := mux(m)
	ctx := context.Background()
	if _, err := db.Exec(ctx, `CREATE TABLE IF NOT EXISTS settings(key text PRIMARY KEY,value jsonb NOT NULL)`); err != nil {
		t.Fatal(err)
	}
	now := time.Now().Truncate(time.Minute)
	// Every five minutes over three hours: 100 requests, of which 10 fail
	// in the last hour.
	total, bad := 0.0, 0.0
	for at := now.Add(-3 * time.Hour); !at.After(now); at = at.Add(time.Minute) {
		total += 20
		if at.After(now.Add(-time.Hour)) {
			bad += 2
		}
		writeSample(t, m, "http_requests_total", map[string]string{"code": "200"}, at, total-bad)
		writeSample(t, m, "http_requests_total", map[string]string{"code": "500"}, at, bad)
	}
	in := SLOInput{Name: "API", SLI: SLI{Type: "ratio", Good: `http_requests_total{code!~"5.."}`, Total: `http_requests_total`}, Target: 0.9, WindowDays: 7}
	in.Public = true
	w := call(t, h, "POST", "/api/observe/slos", in, operatorUser, nil)
	if w.Code != 201 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	var slo SLO
	_ = json.Unmarshal(w.Body.Bytes(), &slo)
	get := func(u platform.User) SLO {
		t.Helper()
		w := call(t, h, "GET", "/api/observe/slos/"+slo.ID, nil, u, nil)
		if w.Code != 200 {
			t.Fatalf("%d %s", w.Code, w.Body)
		}
		var out SLO
		_ = json.Unmarshal(w.Body.Bytes(), &out)
		return out
	}
	m.CollectSLOs(ctx, now)
	m.CollectSLOs(ctx, now)
	s := get(operatorUser)
	if s.Standing == nil || s.CollectError != "" {
		t.Fatalf("%+v", s)
	}
	// About 3,600 requests with 120 failed ones: a ratio of a third of
	// the budget.
	if a := *s.Standing.Achieved; math.Abs(a-0.967) > 0.006 || s.Standing.Total < 3000 || s.Standing.Total > 3800 || s.Standing.State != "healthy" {
		t.Fatalf("%+v", s.Standing)
	}
	if b := s.Standing.BurnRates["30m"]; b == nil || math.Abs(*b-1) > 0.05 {
		t.Fatalf("burn %v", b)
	}

	// Leaving the bad hour out restores the budget; it needs a reason.
	from, to := now.Add(-70*time.Minute), now.Add(time.Hour)
	path := "/api/observe/slos/" + slo.ID + "/exclusions"
	if w := call(t, h, "POST", path, SLOExclusionInput{StartsAt: &from, EndsAt: &to}, operatorUser, nil); w.Code != 400 {
		t.Fatalf("without a reason: %d", w.Code)
	}
	if w := call(t, h, "POST", path, SLOExclusionInput{StartsAt: &from, EndsAt: &to, Reason: "Provider outage"}, viewerUser, nil); w.Code != 403 {
		t.Fatalf("viewer: %d", w.Code)
	}
	w = call(t, h, "POST", path, SLOExclusionInput{StartsAt: &from, EndsAt: &to, Reason: "Provider outage"}, operatorUser, nil)
	if w.Code != 201 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	var x SLOExclusion
	_ = json.Unmarshal(w.Body.Bytes(), &x)
	if s = get(operatorUser); *s.Standing.Achieved != 1 || s.Standing.Excluded < 1000 {
		t.Fatalf("%+v", s.Standing)
	}
	// The report explains it.
	w = call(t, h, "GET", "/api/observe/slo-reports?from="+now.UTC().Add(-48*time.Hour).Format("2006-01-02")+"&to="+now.UTC().Add(24*time.Hour).Format("2006-01-02"), nil, operatorUser, nil)
	var rep ServiceLevelReport
	if _ = json.Unmarshal(w.Body.Bytes(), &rep); w.Code != 200 || len(rep.Items) != 1 || rep.Items[0].Met == nil || !*rep.Items[0].Met || len(rep.Items[0].Exclusions) != 1 || rep.Items[0].Excluded < 1000 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	for _, f := range []string{"csv", "pdf"} {
		if w = call(t, h, "GET", "/api/observe/slo-reports?format="+f, nil, operatorUser, nil); w.Code != 200 || !strings.Contains(w.Header().Get("Content-Disposition"), "."+f) {
			t.Fatalf("%s: %d", f, w.Code)
		}
	}
	if w := call(t, h, "GET", "/api/observe/slo-reports?month=2020-01", nil, operatorUser, nil); w.Code != 400 {
		t.Fatalf("an old month: %d", w.Code)
	}
	if w := call(t, h, "DELETE", path+"/"+x.ID, nil, operatorUser, nil); w.Code != 200 {
		t.Fatalf("%d", w.Code)
	}

	// A tighter target is spent: the breach is on record until it is over.
	in.Target, in.Version = 0.99, slo.Version
	if w := call(t, h, "PUT", "/api/observe/slos/"+slo.ID, in, operatorUser, nil); w.Code != 200 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	m.CollectSLOs(ctx, now)
	breaches := func(q string) (out []SLOBreach) {
		w := call(t, h, "GET", "/api/observe/slo-breaches"+q, nil, operatorUser, nil)
		_ = json.Unmarshal(w.Body.Bytes(), &out)
		return out
	}
	if b := breaches("?open=1"); len(b) != 1 || b[0].SLO != "API" || b[0].Worst > -1 {
		t.Fatalf("%+v", b)
	}
	in.Target, in.Version = 0.9, 0
	call(t, h, "PUT", "/api/observe/slos/"+slo.ID, in, operatorUser, nil)
	m.CollectSLOs(ctx, now)
	if len(breaches("?open=1")) != 0 || len(breaches("")) != 1 {
		t.Fatal("the breach did not end")
	}

	// Someone with less reach sees the definition, not the result.
	limited := func(r *http.Request) *http.Request {
		return r.WithContext(platform.WithReacher(r.Context(), func(*http.Request, string) platform.Reach { return func(kind, id string) bool { return false } }))
	}
	rec := httptest.NewRecorder()
	req := httptest.NewRequest("GET", "/api/observe/slos/"+slo.ID, nil)
	h.ServeHTTP(rec, limited(req.WithContext(platform.WithUser(ctx, viewerUser))))
	var hidden SLO
	if _ = json.Unmarshal(rec.Body.Bytes(), &hidden); rec.Code != 200 || !hidden.Hidden || hidden.Standing != nil {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	rec = httptest.NewRecorder()
	req = httptest.NewRequest("GET", "/api/observe/slo-reports", nil)
	h.ServeHTTP(rec, limited(req.WithContext(platform.WithUser(ctx, viewerUser))))
	if rec.Code != 200 || strings.Contains(rec.Body.String(), "API") {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	// Status pages get the name, target and result of public ones only.
	if p, err := m.PublicSLOs(ctx, []string{slo.ID}); err != nil || p[slo.ID].Achieved == nil {
		t.Fatalf("%v %v", p, err)
	}
	in.Public, in.Version = false, 0
	call(t, h, "PUT", "/api/observe/slos/"+slo.ID, in, operatorUser, nil)
	if p, _ := m.PublicSLOs(ctx, []string{slo.ID}); len(p) != 0 {
		t.Fatal("a private SLO is public")
	}
	// Old buckets are merged into hours without losing events.
	old := now.AddDate(0, 0, -sloFineDays-1).Truncate(time.Hour)
	if _, err := db.Exec(ctx, `INSERT INTO obs_slo_buckets(slo_id,at,good,total) SELECT $1::uuid,$2::timestamptz+n*interval '5 minutes',4,5 FROM generate_series(0,11) n`, slo.ID, old); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(ctx, `INSERT INTO obs_slo_exclusions(id,slo_id,reason,starts_at,ends_at) VALUES(gen_random_uuid(),$1::uuid,'x',$2,$2::timestamptz+interval '10 minutes')`, slo.ID, old); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := m.compactSLOs(ctx, now); err != nil {
			t.Fatal(err)
		}
	}
	var n int
	var good, all, left float64
	if err := db.QueryRow(ctx, `SELECT count(*),sum(good),sum(total),sum(x_total) FROM obs_slo_buckets WHERE slo_id::text=$1 AND at<$2`, slo.ID, old.Add(2*time.Hour)).Scan(&n, &good, &all, &left); err != nil || n != 1 || good != 40 || all != 50 || left != 10 {
		t.Fatalf("%d %v %v %v %v", n, good, all, left, err)
	}
}

// An SLO that is not about metrics is counted by its hook, may be built
// only on what its editor may read, records its burn for its alerts and
// names its service on them.
func TestSLOCountedSources(t *testing.T) {
	m, _ := testModule(t)
	h, _ := mux(m)
	ctx := context.Background()
	log := &alertLog{}
	log.hook(m)
	monitor, other, service := "00000000-0000-0000-0000-00000000000a", "00000000-0000-0000-0000-00000000000b", "00000000-0000-0000-0000-00000000000c"
	readable := map[string]bool{"/api/uptime/monitors/" + monitor: true, "/api/inventory/assets/" + service: true}
	m.API = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !readable[r.URL.Path] {
			platform.Error(w, 404, "Not found")
			return
		}
		platform.JSON(w, 200, map[string]any{"name": "Shop"})
	})
	now := time.Now()
	var windowsOn []SLOSpan
	m.SLO = SLOSources{
		Count: func(_ context.Context, s SLI, from, to time.Time) ([]SLOBucket, error) {
			out := []SLOBucket{}
			for at := now.Add(-3 * time.Hour).Truncate(sloStep); at.Before(to); at = at.Add(sloStep) {
				if !at.Before(from) {
					out = append(out, SLOBucket{At: at, Good: 3, Total: 5})
				}
			}
			return out, nil
		},
		Maintenance: func(context.Context, []string, time.Time, time.Time) ([]SLOSpan, error) { return windowsOn, nil },
	}
	in := SLOInput{Name: "Shop is up", SLI: SLI{Type: "uptime", Ref: other}, Target: 0.99, WindowDays: 30, Alerting: SLOAlerting{FastBurn: true, Fast: &SLOBurn{Long: "1h", Short: "5m", Factor: 2, Severity: "critical"}}}
	if w := call(t, h, "POST", "/api/observe/slos", in, operatorUser, nil); w.Code != 400 {
		t.Fatalf("a monitor out of reach: %d %s", w.Code, w.Body)
	}
	in.SLI.Ref, in.ServiceID = monitor, other
	if w := call(t, h, "POST", "/api/observe/slos", in, operatorUser, nil); w.Code != 400 {
		t.Fatalf("a service out of reach: %d %s", w.Code, w.Body)
	}
	in.ServiceID = service
	if w := call(t, h, "POST", "/api/observe/slos", in, viewerUser, nil); w.Code != 403 {
		t.Fatalf("a viewer: %d", w.Code)
	}
	w := call(t, h, "POST", "/api/observe/slos", in, operatorUser, nil)
	var slo SLO
	if _ = json.Unmarshal(w.Body.Bytes(), &slo); w.Code != 201 || slo.SLI.Name != "Shop" || slo.ServiceName != "Shop" || len(slo.Rules) != 1 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	m.CollectSLOs(ctx, now)
	if err := m.Store.Flush(ctx); err != nil {
		t.Fatal(err)
	}
	// The recorded burn is there to chart.
	frames, err := m.Engine.Metrics(ctx, "A", query.MetricQuery{Expr: sloRecordMetric + `1h{slo="` + slo.ID + `"}`, Instant: true, Start: now, End: now.Add(time.Second), Scope: promql.Scope{All: true, Instance: true}})
	if v := framesToValue(frames, now); err != nil || len(v.Series) != 1 || math.Abs(v.Series[0].V[0]-0.4) > 1e-9 {
		t.Fatalf("%v %+v", err, v)
	}
	rules, err := m.loadRules(ctx, `WHERE r.slo_id::text=$1`, slo.ID)
	if err != nil || len(rules) != 1 {
		t.Fatalf("%d rules %v", len(rules), err)
	}
	for _, at := range []time.Time{now, now.Add(time.Second)} {
		if err := m.evalRule(ctx, &rules[0], nil, at); err != nil {
			t.Fatal(err)
		}
	}
	if n, _ := log.counts(); n != 1 {
		t.Fatalf("%d alerts", n)
	}
	if e := log.raised[0]; e.ServiceID != service || e.Service != "Shop" || e.Level != "critical" || e.Details["slo_url"] == "" || e.Details["label."+model.MetricName] != "" {
		t.Fatalf("%+v", e)
	}

	// Maintenance that is on now is left out, and stays out once it ends.
	in.Exclusions.Maintenance = []string{other}
	in.Version = 0
	if w := call(t, h, "PUT", "/api/observe/slos/"+slo.ID, in, operatorUser, nil); w.Code != 200 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	windowsOn = []SLOSpan{{From: now.Add(-6 * time.Minute)}}
	m.CollectSLOs(ctx, now)
	excluded := func() float64 {
		t.Helper()
		var out SLO
		_ = json.Unmarshal(call(t, h, "GET", "/api/observe/slos/"+slo.ID, nil, operatorUser, nil).Body.Bytes(), &out)
		return out.Standing.Excluded
	}
	first := excluded()
	windowsOn = nil
	m.CollectSLOs(ctx, now)
	if second := excluded(); first < 5 || second != first {
		t.Fatalf("excluded %v, then %v", first, second)
	}

	// Without access to the monitor the SLO is not there, and neither are
	// its rules.
	if w := call(t, h, "GET", "/api/observe/rules", nil, viewerUser, nil); !strings.Contains(w.Body.String(), in.Name) {
		t.Fatal(w.Body.String())
	}
	delete(readable, "/api/uptime/monitors/"+monitor)
	if w := call(t, h, "GET", "/api/observe/rules", nil, viewerUser, nil); w.Code != 200 || strings.Contains(w.Body.String(), in.Name) {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	if w := call(t, h, "GET", "/api/observe/rules/"+rules[0].UID, nil, viewerUser, nil); w.Code != 404 {
		t.Fatalf("%d", w.Code)
	}
	for _, c := range []struct{ method, path string }{{"GET", ""}, {"GET", "/report"}, {"GET", "/exclusions"}, {"DELETE", ""}} {
		if w := call(t, h, c.method, "/api/observe/slos/"+slo.ID+c.path, nil, operatorUser, nil); w.Code != 404 {
			t.Fatalf("%s %s: %d", c.method, c.path, w.Code)
		}
	}
	if w := call(t, h, "GET", "/api/observe/slos", nil, viewerUser, nil); strings.Contains(w.Body.String(), slo.ID) {
		t.Fatal(w.Body.String())
	}
}
