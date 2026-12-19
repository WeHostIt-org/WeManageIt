package secanalytics

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"wemanageit/internal/behave"
	"wemanageit/internal/modules/alerts"
)

// Regression tests for the SA1b security review.

func onlyFinding(t *testing.T, f *fixture) BehaviourFinding {
	t.Helper()
	var v BehaviourView
	f.admin("GET", "/api/detections/behaviour?status=all", nil, &v)
	if len(v.Findings) != 1 {
		t.Fatalf("findings: %+v", v.Findings)
	}
	return v.Findings[0]
}

// Truncation reaches everything the API returns (subject, peer, summary,
// key, evidence), alert keys carry no address, IPv4-mapped addresses are
// cut, a bad row never stops Upkeep, and a finding seen again after its
// row was cut is cut again in its turn.
func TestReviewBehaviourTruncation(t *testing.T) {
	f := newFixture(t)
	scanCorpus(t, f, f.now.Add(-30*time.Minute), "198.51.100.99")
	if err := f.m.BehaviourOnce(f.ctx); err != nil {
		t.Fatal(err)
	}
	if len(f.raised) != 1 || strings.Contains(f.raised[0].Key, "198.51") {
		t.Fatalf("alert key carries an address: %+v", f.raised)
	}
	b := onlyFinding(t, f)
	// A broken row beside it.
	if _, err := f.m.DB.Exec(f.ctx, `INSERT INTO sec_behaviour_findings(id,key,detector,severity,title,summary,subject,finding,first_at,last_at,detected_at,updated_at)
 VALUES('00000000-0000-4000-8000-000000000001','broken','scanning','low','x','::ffff:203.0.113.9 seen','::ffff:203.0.113.9','"not an object"',$1,$1,$1,$1)`, f.now); err != nil {
		t.Fatal(err)
	}
	if _, err := f.m.DB.Exec(f.ctx, `UPDATE sec_behaviour_findings SET last_at=$1`, f.now.Add(-60*24*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if err := f.m.Upkeep(f.ctx); err != nil {
		t.Fatal(err)
	}
	var got BehaviourFinding
	f.admin("GET", "/api/detections/behaviour/"+b.ID, nil, &got)
	raw, _ := json.Marshal(got)
	if !got.Truncated || strings.Contains(string(raw), "198.51.100.99") || !strings.Contains(got.Finding.Key, "198.51.100.0/24") || len(got.Finding.Evidence) != 0 {
		t.Fatalf("API returned more than the cut finding: %s", raw)
	}
	var subj string
	var cut bool
	if err := f.m.DB.QueryRow(f.ctx, `SELECT subject,ip_truncated FROM sec_behaviour_findings WHERE key='broken' OR id='00000000-0000-4000-8000-000000000001'`).Scan(&subj, &cut); err != nil || !cut || strings.Contains(subj, "203.0.113.9") {
		t.Fatalf("broken or mapped row: %q %v %v", subj, cut, err)
	}
	if truncAddr("::ffff:203.0.113.9") != "203.0.113.0/24" || truncAddr("2001:db8:1:2::5") != "2001:db8:1::/48" || truncText("from 198.51.100.7, then") != "from 198.51.100.0/24, then" {
		t.Fatal("address cutting")
	}
	// Seen again: a new row with full addresses, cut again later, kept
	// apart from the first.
	f.advance(time.Minute)
	scanCorpus(t, f, f.now.Add(-5*time.Minute), "198.51.100.99")
	if err := f.m.BehaviourOnce(f.ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := f.m.DB.Exec(f.ctx, `UPDATE sec_behaviour_findings SET last_at=$1`, f.now.Add(-60*24*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if err := f.m.Upkeep(f.ctx); err != nil {
		t.Fatal(err)
	}
	var full int
	if err := f.m.DB.QueryRow(f.ctx, `SELECT count(*) FROM sec_behaviour_findings WHERE NOT ip_truncated OR subject LIKE '198.51.100.99%'`).Scan(&full); err != nil || full != 0 {
		t.Fatalf("%d rows kept full addresses (%v)", full, err)
	}
}

// False-positive verdicts expire and give way to a higher severity;
// reviewed findings that open again and severities that cross the
// threshold later alert.
func TestReviewBehaviourVerdictsAndAlerts(t *testing.T) {
	f := newFixture(t)
	scanCorpus(t, f, f.now.Add(-30*time.Minute), "198.51.100.99")
	if err := f.m.BehaviourOnce(f.ctx); err != nil {
		t.Fatal(err)
	}
	b := onlyFinding(t, f)
	pass := func(source string) {
		t.Helper()
		f.advance(time.Minute)
		scanCorpus(t, f, f.now.Add(-5*time.Minute), source)
		if err := f.m.BehaviourOnce(f.ctx); err != nil {
			t.Fatal(err)
		}
	}
	// Reviewed (not a false positive), seen again later: open and alerted.
	f.admin("POST", "/api/detections/behaviour/"+b.ID+"/close", map[string]any{"note": "checked"}, &b)
	pass("198.51.100.99")
	b = onlyFinding(t, f)
	if !b.Open || len(f.raised) != 2 {
		t.Fatalf("reopened: open %v, %d alerts", b.Open, len(f.raised))
	}
	// Crossing the threshold later alerts: it was low (below medium) and
	// never alerted.
	if _, err := f.m.DB.Exec(f.ctx, `UPDATE sec_behaviour_findings SET severity='low',alerted_severity=''`); err != nil {
		t.Fatal(err)
	}
	pass("198.51.100.99")
	if len(f.raised) != 3 {
		t.Fatalf("crossing the threshold did not alert: %d", len(f.raised))
	}
	pass("198.51.100.99")
	if len(f.raised) != 3 {
		t.Fatalf("alerted twice for one opening: %d", len(f.raised))
	}
	// A false positive holds, then expires.
	f.admin("POST", "/api/detections/behaviour/"+b.ID+"/close", map[string]any{"falsePositive": true}, &b)
	pass("198.51.100.99")
	if b = onlyFinding(t, f); b.Open {
		t.Fatal("a fresh false positive opened")
	}
	if _, err := f.m.DB.Exec(f.ctx, `UPDATE sec_behaviour_findings SET closed_at=$1`, f.now.Add(-61*24*time.Hour)); err != nil {
		t.Fatal(err)
	}
	pass("198.51.100.99")
	if b = onlyFinding(t, f); !b.Open || b.FalsePositive {
		t.Fatalf("expired false positive stayed closed: %+v", b)
	}
	// A false positive gives way when the severity rises.
	f.admin("POST", "/api/detections/behaviour/"+b.ID+"/close", map[string]any{"falsePositive": true}, &b)
	if _, err := f.m.DB.Exec(f.ctx, `UPDATE sec_behaviour_findings SET severity='low'`); err != nil {
		t.Fatal(err)
	}
	pass("198.51.100.99")
	if b = onlyFinding(t, f); !b.Open {
		t.Fatal("a higher severity did not open a false positive")
	}
}

// Sign-in findings alert administrators only (identity alerts) and carry
// no address or account.
func TestReviewBehaviourSignInAlerts(t *testing.T) {
	f := newFixture(t)
	for i := range 6 {
		if _, err := f.m.DB.Exec(f.ctx, `INSERT INTO audit(actor,action,resource,outcome,address,created_at) VALUES('','auth.login','','failed','198.51.100.5',$1)`, f.now.Add(time.Duration(i-40)*time.Minute)); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := f.m.DB.Exec(f.ctx, `INSERT INTO audit(actor,action,resource,outcome,address,created_at) VALUES('deploy','auth.login','','success','198.51.100.5',$1)`, f.now.Add(-30*time.Minute)); err != nil {
		t.Fatal(err)
	}
	if err := f.m.BehaviourOnce(f.ctx); err != nil {
		t.Fatal(err)
	}
	var e *alerts.Event
	for i := range f.raised {
		if f.raised[i].Details["detector"] == "auth-fail-success" {
			e = &f.raised[i]
		}
	}
	if e == nil {
		t.Fatalf("no sign-in alert: %+v", f.raised)
	}
	raw, _ := json.Marshal(e)
	if e.Type != alerts.Identity || e.Details["userId"] != "" || strings.Contains(string(raw), "198.51.100.5") || strings.Contains(string(raw), "deploy") {
		t.Fatalf("sign-in alert: %s", raw)
	}
}

// Reads that hit their limit say so, and new findings about one subject
// are limited per pass with one summary alert.
func TestReviewBehaviourReadsAndRates(t *testing.T) {
	f := newFixture(t)
	old := behaviourMaxRows
	behaviourMaxRows = 10
	t.Cleanup(func() { behaviourMaxRows = old })
	scanCorpus(t, f, f.now.Add(-30*time.Minute), "198.51.100.99")
	in, err := f.m.behaviourInput(f.ctx, f.now.Add(-time.Hour), f.now)
	if err != nil || !in.Truncated || len(in.Flows) != 10 || !in.Flows[0].At.After(in.Flows[9].At) {
		t.Fatalf("read: truncated %v, %d flows, %v", in.Truncated, len(in.Flows), err)
	}
	behaviourMaxRows = old
	// New findings about one subject past the per-pass limit are left out,
	// with one summary alert.
	res := []behave.Finding{}
	for i := range behaviourNewPerSubject + 3 {
		res = append(res, behave.Finding{Key: "scanning|x|198.51.100.77|192.0.2." + string(rune('a'+i)), Detector: "scanning", Kind: behave.KindFlow, Severity: behave.Medium, Subject: "198.51.100.77", Title: "Scanning", Summary: "s"})
	}
	s, _ := readBehaviour(f.ctx, f.m.DB)
	n, skipped := 0, 0
	for i, x := range res {
		r, err := f.m.recordFinding(f.ctx, x, s, i < behaviourNewPerSubject)
		if err != nil {
			t.Fatal(err)
		}
		if r.inserted {
			n++
		}
		if r.skipped {
			skipped++
		}
	}
	if n != behaviourNewPerSubject || skipped != 3 {
		t.Fatalf("per-subject limit: %d kept, %d left out", n, skipped)
	}
	f.m.raiseLeftOut(f.ctx, res[0], 3)
	if last := f.raised[len(f.raised)-1]; !strings.HasPrefix(last.Key, "behaviour:many:") || strings.Contains(last.Key, "198.51") {
		t.Fatalf("summary alert: %+v", last)
	}
}

// The pass's state is in the database for every Core, a pass runs in its
// own goroutine once at a time, and Flow Replay takes a hunt slot.
func TestReviewBehaviourStatusAndReplaySlots(t *testing.T) {
	f := newFixture(t)
	if err := f.m.BehaviourOnce(f.ctx); err != nil {
		t.Fatal(err)
	}
	other, err := New(f.ctx, f.m.DB)
	if err != nil {
		t.Fatal(err)
	}
	if st := other.readStatus(f.ctx); st == nil || st.At.IsZero() || st.Running {
		t.Fatalf("status not shared: %+v", st)
	}
	f.m.mu.Lock()
	f.m.behaviour.running = true
	f.m.mu.Unlock()
	f.m.behaviourDue(f.ctx)
	f.m.mu.Lock()
	next := f.m.behaviour.nextRun
	f.m.mu.Unlock()
	if !next.IsZero() {
		t.Fatal("a second pass started while one runs")
	}
	f.m.mu.Lock()
	f.m.behaviour.running = false
	f.m.mu.Unlock()
	var releases []func()
	for range maxHuntsPerPerson {
		rel, err := f.m.huntSlot("admin-1")
		if err != nil {
			t.Fatal(err)
		}
		releases = append(releases, rel)
	}
	if code, _ := f.call("admin-1", "admin", "GET", "/api/hunt/flow-replay?server="+f.envA, nil); code != 429 {
		t.Fatalf("replay past the person's hunt slots: %d", code)
	}
	for _, rel := range releases {
		rel()
	}
}

// Exclusions and groups are for administrators; broad exclusions need a
// confirmation; unknown groups are refused; exports are audited; the key
// is unique per tenant.
func TestReviewBehaviourSettingsAndExports(t *testing.T) {
	f := newFixture(t)
	groupTable(t, f, "6f1c2d3e-4b5a-4c6d-8e7f-9a0b1c2d3e4f", f.envA)
	var s BehaviourSettings
	f.admin("GET", "/api/detections/behaviour/settings", nil, &s)
	try := func(change func(*BehaviourSettings)) int {
		x := s
		x.Detectors = map[string]DetectorSetting{}
		for k, d := range s.Detectors {
			x.Detectors[k] = d
		}
		change(&x)
		code, _ := f.call("admin-1", "admin", "PUT", "/api/detections/behaviour/settings", x)
		return code
	}
	for _, bad := range []func(*BehaviourSettings){
		func(x *BehaviourSettings) { x.ExcludeNetworks = []string{"0.0.0.0/0"} },
		func(x *BehaviourSettings) { x.ExcludeNetworks = []string{"::ffff:0:0/96"} },
		func(x *BehaviourSettings) { x.ExcludeNetworks = []string{"::/0"} },
		func(x *BehaviourSettings) { x.ExcludeDomains = []string{"com"} },
		func(x *BehaviourSettings) { x.ExcludeDomains = []string{"*.co.uk"} },
		func(x *BehaviourSettings) {
			x.Detectors["scanning"] = DetectorSetting{On: true, Groups: []string{"11111111-2222-4333-8444-555555555555"}}
		},
		func(x *BehaviourSettings) { x.FalsePositiveDays = 400 },
	} {
		if code := try(bad); code != 400 {
			t.Fatalf("bad settings saved: %d", code)
		}
	}
	if code := try(func(x *BehaviourSettings) {
		x.ExcludeDomains, x.ConfirmBroad = []string{"com"}, true
		x.ExcludeServers = []string{f.envB}
		x.Detectors["scanning"] = DetectorSetting{On: true, Groups: []string{"6f1c2d3e-4b5a-4c6d-8e7f-9a0b1c2d3e4f"}}
	}); code != 200 {
		t.Fatalf("confirmed broad exclusion: %d", code)
	}
	code, body := f.call("reader-a1", "viewer", "GET", "/api/detections/behaviour", nil)
	if code != 200 || strings.Contains(string(body), "6f1c2d3e") || strings.Contains(string(body), f.envB) || strings.Contains(string(body), `"com"`) {
		t.Fatalf("a viewer sees exclusions or groups: %d %.300s", code, body)
	}
	// Exports are audited.
	scanCorpus(t, f, f.now.Add(-30*time.Minute), "198.51.100.99")
	if err := f.m.BehaviourOnce(f.ctx); err != nil {
		t.Fatal(err)
	}
	b := onlyFinding(t, f)
	if code, _ := f.call("admin-1", "admin", "GET", "/api/detections/behaviour/"+b.ID+"/export?format=csv", nil); code != 200 {
		t.Fatal(code)
	}
	var n int
	if err := f.m.DB.QueryRow(f.ctx, `SELECT count(*) FROM audit WHERE action='detections.behaviour.export' AND resource=$1`, b.ID).Scan(&n); err != nil || n != 1 {
		t.Fatalf("export audited %d (%v)", n, err)
	}
	var def string
	if err := f.m.DB.QueryRow(f.ctx, `SELECT indexdef FROM pg_indexes WHERE indexname='sec_behaviour_findings_tenant_key' AND schemaname=current_schema()`).Scan(&def); err != nil || !strings.Contains(def, "tenant_id, key") {
		t.Fatalf("unique key without the tenant: %q (%v)", def, err)
	}
}
