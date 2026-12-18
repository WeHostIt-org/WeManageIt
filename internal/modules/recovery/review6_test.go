package recovery

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
)

// aiGet reads a Recovery route as an AI client of the administrator.
func aiGet(t *testing.T, f *runFixture, path string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest("GET", path, nil)
	ctx := platform.WithUser(tenant.With(req.Context(), tenant.Platform), platform.User{ID: "admin", Username: "admin", Role: "admin"})
	ctx = platform.WithAIPrincipal(ctx, platform.AIPrincipal{Kind: "key", ID: "k1", UserID: "admin", Tier: "read"})
	w := httptest.NewRecorder()
	f.mux.ServeHTTP(w, req.WithContext(ctx))
	return w
}

// An AI client reads no cutover value anywhere: not in the plan's draft,
// a published version, a comparison or an export, and not in the run's
// step messages or events. A person reads them as before.
func TestAIClientsSeeNoCutoverValuesAnywhere(t *testing.T) {
	c := newCutoverFixture(t)
	run, plan := c.switchedAndFailed()
	if w := c.as("admin", "admin", "GET", "/api/recovery/plans/"+plan.ID, nil, tenant.Platform); !strings.Contains(w.Body.String(), "203.0.113.20") {
		t.Fatalf("an administrator should read the plan's values: %d", w.Code)
	}
	for _, path := range []string{
		"/api/recovery/plans/" + plan.ID,
		"/api/recovery/plans/" + plan.ID + "/versions/1",
		"/api/recovery/plans/" + plan.ID + "/diff?from=0&to=1",
		"/api/recovery/plans/" + plan.ID + "/export?version=1",
		"/api/recovery/runs/" + run.ID,
	} {
		w := aiGet(t, c.runFixture, path)
		if w.Code != 200 {
			t.Fatalf("%s: %d %s", path, w.Code, w.Body.String())
		}
		if body := w.Body.String(); strings.Contains(body, "203.0.113.") || strings.Contains(body, "app.example.com") {
			t.Fatalf("%s gave an AI client cutover values: %s", path, body)
		}
	}
	// A plan whose record takes its value from a variable keeps that
	// variable's value from AI clients too.
	d := withoutCutoverValues(Definition{Variables: []Variable{{Name: "ip", Value: "198.51.100.7"}, {Name: "other", Value: "kept"}},
		Environments: []Environment{{Name: "dr", Values: map[string]string{"ip": "198.51.100.8"}}},
		Stages:       []Stage{{ID: "s", Name: "S", Steps: []Step{{ID: "x", Type: StepCutover, Records: []RecordChange{{To: "{{vars.ip}}"}}}}}}})
	if d.Variables[0].Value != "" || d.Variables[1].Value != "kept" || d.Environments[0].Values["ip"] != "" || d.Stages[0].Steps[0].Records != nil {
		t.Fatalf("what an AI client reads: %+v", d)
	}
}

// Someone who holds only the drill right reads a report of drills: no
// live run in its counts, runs, gaps, links or exports.
func TestDrillsOnlyReportLeavesLiveRunsOut(t *testing.T) {
	d := newDrillFixture(t)
	def := drillPlan()
	def.Docs = []DocLink{{Title: "Runbook", Link: "#docs/ops/recovery/shop.md"}}
	plan := d.publish("Shop", def)
	live, code, msg := d.start("admin", "admin", plan.ID, StartInput{})
	if code >= 300 {
		t.Fatalf("start: %d %s", code, msg)
	}
	if w := d.as("admin", "admin", "POST", "/api/recovery/runs/"+live.ID+"/cancel", RunAction{Reason: "rehearsal over"}, tenant.Platform); w.Code != 200 {
		t.Fatalf("cancel: %d %s", w.Code, w.Body.String())
	}
	all := decode[QuarterReport](t, d.as("admin", "admin", "GET", "/api/recovery/reports/quarter", nil, tenant.Platform))
	if all.Summary.LiveRuns != 1 || all.DrillsOnly {
		t.Fatalf("an administrator's report: %+v", all.Summary)
	}
	d.rights["dana"] = map[string]bool{RightDrill: true}
	d.users["dana"] = platform.User{ID: "dana", Username: "dana", Role: "operator"}
	d.levels["dana"] = map[string]int{"server:" + srvA: 2, "backup-policy:" + policyFor(srvA): 2}
	role := "operator+right:recovery.drill"
	rep := decode[QuarterReport](t, d.as("dana", role, "GET", "/api/recovery/reports/quarter", nil, tenant.Platform))
	if !rep.DrillsOnly || rep.Summary.LiveRuns != 0 || len(rep.Runs) != 0 || len(rep.Links) != 0 {
		t.Fatalf("a drills-only report: %+v runs %+v links %+v", rep.Summary, rep.Runs, rep.Links)
	}
	for _, g := range rep.Gaps {
		if g.RunID == live.ID {
			t.Fatalf("a live run's gap: %+v", g)
		}
	}
	csv := d.as("dana", role, "GET", "/api/recovery/reports/quarter?format=csv", nil, tenant.Platform)
	if csv.Code != 200 || !strings.Contains(csv.Body.String(), "Drills only") || strings.Contains(csv.Body.String(), live.ID) {
		t.Fatalf("a drills-only export: %d %s", csv.Code, csv.Body.String())
	}
}

// Evidence recorded in Compliance holds counts and the link, never a plan
// or service name; quarters that have not started are refused.
func TestReportEvidenceHoldsCountsOnly(t *testing.T) {
	d := newDrillFixture(t)
	plan := d.publish("Shopfront", drillPlan())
	run, code, msg := d.start("admin", "admin", plan.ID, StartInput{})
	if code >= 300 {
		t.Fatalf("start: %d %s", code, msg)
	}
	d.as("admin", "admin", "POST", "/api/recovery/runs/"+run.ID+"/cancel", RunAction{Reason: "rehearsal over"}, tenant.Platform)
	in := ObjectivesInput{Items: []ObjectiveInput{{ServiceKey: "server:" + srvB, RTOMinutes: 60}}}
	if w := d.as("admin", "admin", "PUT", "/api/recovery/objectives", in, tenant.Platform); w.Code != 200 {
		t.Fatalf("objectives: %d %s", w.Code, w.Body.String())
	}
	var text string
	d.m.RecordEvidence = func(_ *http.Request, _, _, _, evidence, _ string) error {
		text = evidence
		return nil
	}
	if w := d.as("admin", "admin", "POST", "/api/recovery/reports/quarter/evidence", EvidenceInput{Quarter: "2026-Q4", Framework: "iso27001", Control: "A.5.30"}, tenant.Platform); w.Code != 200 {
		t.Fatalf("record: %d %s", w.Code, w.Body.String())
	}
	if !strings.Contains(text, "not drilled 1") || strings.Contains(text, "Shopfront") || strings.Contains(text, "bravo") || strings.Contains(text, "admin") {
		t.Fatalf("evidence text: %q", text)
	}
	for _, q := range []string{"2027-Q1", "2030-Q2"} {
		if w := d.as("admin", "admin", "POST", "/api/recovery/reports/quarter/evidence", EvidenceInput{Quarter: q, Framework: "iso27001", Control: "A.5.30"}, tenant.Platform); w.Code != 400 {
			t.Fatalf("%s as evidence: %d", q, w.Code)
		}
		if w := d.as("admin", "admin", "GET", "/api/recovery/reports/quarter?quarter="+q, nil, tenant.Platform); w.Code != 400 {
			t.Fatalf("%s report: %d", q, w.Code)
		}
	}
}

// Lists are newest first, and a report that could not read everything
// says so in the page's data, the CSV, the PDF and the evidence.
func TestReportsMarkWhatTheyLeaveOut(t *testing.T) {
	rep := QuarterReport{Quarter: "2026-Q4", Truncated: true, DrillsOnly: true}
	if !strings.Contains(string(rep.CSV()), "Truncated") || !strings.Contains(rep.evidenceText(), "Truncated") || !strings.Contains(rep.evidenceText(), "Drills only") {
		t.Fatal("the truncated mark is missing")
	}
	if b, err := rep.PDF(); err != nil || len(b) == 0 {
		t.Fatalf("pdf: %v", err)
	}
	r := newRunFixture(t)
	plan := r.publish("Shop", twoStages())
	var ids []string
	for i := 0; i < 2; i++ {
		run, code, msg := r.start("admin", "admin", plan.ID, StartInput{})
		if code >= 300 {
			t.Fatalf("start: %d %s", code, msg)
		}
		r.as("admin", "admin", "POST", "/api/recovery/runs/"+run.ID+"/cancel", RunAction{Reason: "rehearsal over"}, tenant.Platform)
		ids = append(ids, run.ID)
		r.clock = r.clock.Add(reportCacheFor)
	}
	got := decode[QuarterReport](t, r.as("admin", "admin", "GET", "/api/recovery/reports/quarter", nil, tenant.Platform))
	if len(got.Runs) != 2 || got.Runs[0].ID != ids[1] || got.Truncated {
		t.Fatalf("runs %+v", got.Runs)
	}
}

// A person's report is reused briefly, and their downloads are limited per
// hour, counted in the database.
func TestReportsAreCachedAndDownloadsLimited(t *testing.T) {
	r := newRunFixture(t)
	first := decode[QuarterReport](t, r.as("admin", "admin", "GET", "/api/recovery/reports/quarter", nil, tenant.Platform))
	plan := r.publish("Shop", twoStages())
	run, code, msg := r.start("admin", "admin", plan.ID, StartInput{})
	if code >= 300 {
		t.Fatalf("start: %d %s", code, msg)
	}
	r.as("admin", "admin", "POST", "/api/recovery/runs/"+run.ID+"/cancel", RunAction{Reason: "rehearsal over"}, tenant.Platform)
	if again := decode[QuarterReport](t, r.as("admin", "admin", "GET", "/api/recovery/reports/quarter", nil, tenant.Platform)); again.Summary.LiveRuns != first.Summary.LiveRuns {
		t.Fatal("the report was not reused")
	}
	r.clock = r.clock.Add(reportCacheFor)
	if later := decode[QuarterReport](t, r.as("admin", "admin", "GET", "/api/recovery/reports/quarter", nil, tenant.Platform)); later.Summary.LiveRuns != 1 {
		t.Fatalf("after the cache: %+v", later.Summary)
	}
	for i := 0; i < maxExportsPerHour; i++ {
		if w := r.as("admin", "admin", "GET", "/api/recovery/reports/quarter?format=csv", nil, tenant.Platform); w.Code != 200 {
			t.Fatalf("download %d: %d %s", i, w.Code, w.Body.String())
		}
	}
	if w := r.as("admin", "admin", "GET", "/api/recovery/reports/quarter?format=csv", nil, tenant.Platform); w.Code != 429 {
		t.Fatalf("past the limit: %d", w.Code)
	}
	r.clock = r.clock.Add(time.Hour + time.Minute)
	if w := r.as("admin", "admin", "GET", "/api/recovery/reports/quarter?format=csv", nil, tenant.Platform); w.Code != 200 {
		t.Fatalf("an hour later: %d", w.Code)
	}
}
