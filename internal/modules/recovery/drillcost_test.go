package recovery

import (
	"strings"
	"testing"

	"wemanageit/internal/platform/tenant"
)

func TestCostMoney(t *testing.T) {
	for in, want := range map[string]int64{"5": 5_000_000, "12.50": 12_500_000, "0.000001": 1, "1000000": 1_000_000_000_000} {
		if v, ok := parseMicros(in); !ok || v != want {
			t.Fatalf("%s: %d %v", in, v, ok)
		}
	}
	for _, in := range []string{"", "-1", "1.2.3", "1,5", "12.1234567", "10000000", ".5"} {
		if _, ok := parseMicros(in); ok {
			t.Fatalf("%q read", in)
		}
	}
	if formatMicros(12_500_000) != "12.50" || formatMicros(1) != "0.000001" || formatMicros(3_000_000) != "3.00" {
		t.Fatalf("format %s %s", formatMicros(12_500_000), formatMicros(1))
	}
	if hourlyOf(7_300_000) != 10_000 || hourlyOf(7_300_001) != 10_001 || billedHours(0) != 1 || billedHours(61*60e9) != 2 {
		t.Fatal("hours")
	}
}

// TestDrillCostCaps: a cloud target needs both caps; a drill whose
// estimate (every hour it may prepare and run, at the catalog's price)
// passes either cap is refused; a drill whose server costs more than the
// estimate stops when its cost reaches the cap; what it cost counts
// against the month (WMI-1485). Cloud is a stand-in.
func TestDrillCostCaps(t *testing.T) {
	d := newDrillFixture(t)
	plan := d.publish("Shop", drillPlan())
	fc := &fakeCloud{state: EphemeralState{State: "preparing"}, goneOn: 0, monthly: 7_300_000}
	d.m.Ephemeral = fc
	in := cloudTarget()
	in.DrillCostCap = ""
	if _, code, _ := d.kindTarget(in); code != 400 {
		t.Fatalf("no cap: %d", code)
	}
	in.DrillCostCap, in.MonthlyCostCap = "2", "1"
	if _, code, _ := d.kindTarget(in); code != 400 {
		t.Fatalf("a month cap under the drill cap: %d", code)
	}
	// 0.01 an hour for up to 30 + 240 minutes, an hour of cleanup and 15
	// minutes to destroy: six started hours, 0.06.
	in.DrillCostCap, in.MonthlyCostCap = "0.04", "0.12"
	target, code, msg := d.kindTarget(in)
	if code != 200 {
		t.Fatalf("target: %d %s", code, msg)
	}
	if _, code, msg := d.drill("admin", "admin", plan.ID, target); code != 400 || !strings.Contains(msg, "more than the target's cap of 0.04 EUR per drill") {
		t.Fatalf("over the drill cap: %d %s", code, msg)
	}
	in.DrillCostCap, in.Version = "0.06", 1
	if _, code, msg := d.saveTarget(target, in); code != 200 {
		t.Fatalf("save: %d %s", code, msg)
	}
	pv := d.drillPreview("admin", "admin", plan.ID, target)
	if len(pv.Problems) != 0 || !strings.Contains(strings.Join(pv.Isolation, " "), "at most 0.06 EUR") {
		t.Fatalf("preview: %+v", pv)
	}
	// An unknown price refuses the drill.
	fc.monthly = 0
	if _, code, _ := d.drill("admin", "admin", plan.ID, target); code != 400 {
		t.Fatalf("an unknown price: %d", code)
	}
	fc.monthly = 7_300_000
	run, code, msg := d.drill("admin", "admin", plan.ID, target)
	if code != 201 {
		t.Fatalf("drill: %d %s", code, msg)
	}
	d.tick()
	// The server Cloud made costs ten times the catalog's price: its first
	// hour, 0.10, reaches the cap, and the drill stops before any step.
	fc.state = EphemeralState{State: "ready", ServerID: srvE, Monthly: 73_000_000, Currency: "EUR"}
	d.tick()
	got := d.run("admin", "admin", run.ID)
	if got.State != runFailed || !strings.Contains(got.Outcome, "reaches the target's cap of 0.06 EUR per drill") || len(d.dex.works["restore"]) != 0 {
		t.Fatalf("state %s: %q", got.State, got.Outcome)
	}
	d.tick()
	d.tick()
	if got = d.run("admin", "admin", run.ID); got.DrillCost != "0.10" || got.DrillCurrency != "EUR" || fc.removes == 0 {
		t.Fatalf("cost %q %q after %d removes", got.DrillCost, got.DrillCurrency, fc.removes)
	}
	// 0.10 spent of 0.12 this month: a drill estimated at 0.06 is refused.
	fc.state = EphemeralState{State: "preparing"}
	if _, code, msg := d.drill("admin", "admin", plan.ID, target); code != 400 || !strings.Contains(msg, "already cost 0.10 EUR of its 0.12 EUR this month") {
		t.Fatalf("over the month cap: %d %s", code, msg)
	}
	list := d.targets()
	for _, tg := range list {
		if tg.ID == target && (tg.MonthCost != "0.10" || tg.Currency != "EUR" || tg.DrillCostCap != "0.06") {
			t.Fatalf("target %+v", tg)
		}
	}
}
func (d *drillFixture) saveTarget(id string, in DrillTargetInput) (string, int, string) {
	d.t.Helper()
	in.Enabled, in.ReceivesCredentials = true, true
	w := d.as("admin", "admin", "PUT", "/api/recovery/drill-targets/"+id, in, tenant.Platform)
	return id, w.Code, w.Body.String()
}

func (d *drillFixture) targets() []DrillTarget {
	d.t.Helper()
	return decode[struct {
		Targets []DrillTarget `json:"targets"`
	}](d.t, d.as("admin", "admin", "GET", "/api/recovery/drill-targets", nil, tenant.Platform)).Targets
}
