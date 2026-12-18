package recovery

import (
	"bytes"
	"strings"
	"testing"
	"time"

	"wemanageit/internal/platform/tenant"
)

func TestQuarterOf(t *testing.T) {
	name, from, to, err := quarterOf("", time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC))
	if err != nil || name != "2026-Q4" || from != time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC) || to != time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC) {
		t.Fatalf("%s %s %s %v", name, from, to, err)
	}
	for _, bad := range []string{"2026-Q5", "2026Q1", "26-Q1", "1999-Q1"} {
		if _, _, _, err := quarterOf(bad, time.Now()); err == nil {
			t.Errorf("%s was accepted", bad)
		}
	}
	if v := median([]int64{5, 1, 3, 9}); *v != 4 {
		t.Fatalf("median %d", *v)
	}
	if csvSafe("=cmd()") != "'=cmd()" || csvSafe("Shop") != "Shop" {
		t.Fatal("csvSafe")
	}
}

// The quarterly report counts the quarter's drills, compares the measured
// times with each service's objectives, lists the gaps and the trend, and
// exports as CSV and PDF; exports are audited.
func TestQuarterlyReport(t *testing.T) {
	d := newDrillFixture(t)
	plan := d.publish("Shop", drillPlan())
	target := d.target(srvC)
	// Alpha may be down for 10 hours and lose an hour; bravo has objectives
	// and no drill.
	in := ObjectivesInput{Items: []ObjectiveInput{{ServiceKey: "server:" + srvA, RTOMinutes: 600, RPOMinutes: 60}, {ServiceKey: "server:" + srvB, RTOMinutes: 60}}}
	if w := d.as("admin", "admin", "PUT", "/api/recovery/objectives", in, tenant.Platform); w.Code != 200 {
		t.Fatalf("objectives: %d %s", w.Code, w.Body.String())
	}
	run, code, msg := d.drill("admin", "admin", plan.ID, target)
	if code != 201 {
		t.Fatalf("drill: %d %s", code, msg)
	}
	d.tick()
	d.dex.set("restore", stSucceeded, "Restore test passed")
	d.dex.startOut["check"] = Outcome{State: stSucceeded, Message: "The agent answers"}
	for i := 0; i < 4; i++ {
		d.tick()
	}
	if got := d.run("admin", "admin", run.ID); got.State != runSucceeded || len(got.Results) != 1 {
		t.Fatalf("drill %s %+v", got.State, got.Results)
	}
	w := d.as("admin", "admin", "GET", "/api/recovery/reports/quarter", nil, tenant.Platform)
	if w.Code != 200 {
		t.Fatalf("report: %d %s", w.Code, w.Body.String())
	}
	rep := decode[QuarterReport](t, w)
	if rep.Quarter != "2026-Q4" || rep.Summary.Drills != 1 || rep.Summary.DrillsSucceeded != 1 || rep.Summary.Results != 1 || rep.Summary.OverRPO != 1 ||
		rep.Summary.WithinRTO != 1 || rep.Summary.ServicesWithObjectives != 2 || len(rep.Trend) != 4 || rep.Trend[3].Quarter != "2026-Q4" || rep.Trend[3].Results != 1 {
		t.Fatalf("report: %+v", rep)
	}
	if len(rep.Services) != 1 || rep.Services[0].WithinRPO == nil || *rep.Services[0].WithinRPO || len(rep.Runs) != 1 || rep.Runs[0].RecordProblem != "" {
		t.Fatalf("services %+v runs %+v", rep.Services, rep.Runs)
	}
	kinds := map[string]bool{}
	for _, g := range rep.Gaps {
		kinds[g.Kind] = true
	}
	if !kinds[GapOverRPO] || !kinds[GapNotDrilled] || kinds[GapOverRTO] {
		t.Fatalf("gaps: %+v", rep.Gaps)
	}
	// A run whose record was changed is a gap of its own.
	if _, err := d.db.Exec(d.ctx, `UPDATE recovery_run_events SET message='x' WHERE run_id::text=$1 AND seq=1`, run.ID); err != nil {
		t.Fatal(err)
	}
	d.clock = d.clock.Add(reportCacheFor) // past the cached report
	rep = decode[QuarterReport](t, d.as("admin", "admin", "GET", "/api/recovery/reports/quarter?quarter=2026-Q4", nil, tenant.Platform))
	if rep.Summary.RecordProblems != 1 || rep.Gaps[0].Kind != GapRecord {
		t.Fatalf("a changed record: %+v", rep.Gaps)
	}
	// An earlier quarter holds nothing of this one.
	old := decode[QuarterReport](t, d.as("admin", "admin", "GET", "/api/recovery/reports/quarter?quarter=2026-Q2", nil, tenant.Platform))
	if old.Summary.Drills != 0 || len(old.Services) != 0 {
		t.Fatalf("2026-Q2: %+v", old.Summary)
	}
	if w := d.as("admin", "admin", "GET", "/api/recovery/reports/quarter?quarter=2026-Q9", nil, tenant.Platform); w.Code != 400 {
		t.Fatalf("a bad quarter: %d", w.Code)
	}
	pdf := d.as("admin", "admin", "GET", "/api/recovery/reports/quarter?format=pdf", nil, tenant.Platform)
	if pdf.Code != 200 || !bytes.HasPrefix(pdf.Body.Bytes(), []byte("%PDF")) || pdf.Header().Get("Content-Type") != "application/pdf" {
		t.Fatalf("pdf: %d %s", pdf.Code, pdf.Header().Get("Content-Type"))
	}
	csv := d.as("admin", "admin", "GET", "/api/recovery/reports/quarter?format=csv", nil, tenant.Platform)
	if csv.Code != 200 || !strings.Contains(csv.Body.String(), "Largest data loss") || !strings.Contains(csv.Body.String(), "over-rpo") {
		t.Fatalf("csv: %d %s", csv.Code, csv.Body.String())
	}
	var exports int
	if err := d.db.QueryRow(d.ctx, `SELECT count(*) FROM audit WHERE action='recovery.report.export'`).Scan(&exports); err != nil || exports != 2 {
		t.Fatalf("exports audited: %d %v", exports, err)
	}
	// Someone without a Recovery right gets nothing.
	if w := d.as("eve", "viewer", "GET", "/api/recovery/reports/quarter", nil, tenant.Platform); w.Code != 403 {
		t.Fatalf("without a right: %d", w.Code)
	}
}
