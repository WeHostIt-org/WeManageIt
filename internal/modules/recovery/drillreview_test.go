package recovery

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"wemanageit/internal/platform/tenant"
)

// TestDrillServerNeverLeftBehind: when a drill's step cleanup does not end
// within the hour, its ephemeral server is still destroyed; while Cloud has
// not destroyed it the drill stays in cleanup, a second drill cannot start
// on the target, an alert names the server and its cost, and removal goes
// on past the hour. The run's own kind decides the removal, not the target
// as it is now (security review, stage 8).
func TestDrillServerNeverLeftBehind(t *testing.T) {
	d := newDrillFixture(t)
	plan := d.publish("Shop", drillPlan())
	fc := &fakeCloud{state: EphemeralState{State: "preparing"}, goneOn: 1000, monthly: 7_300_000}
	d.m.Ephemeral = fc
	target, code, msg := d.kindTarget(cloudTarget())
	if code != 200 {
		t.Fatalf("target: %d %s", code, msg)
	}
	run, code, msg := d.drill("admin", "admin", plan.ID, target)
	if code != 201 {
		t.Fatalf("drill: %d %s", code, msg)
	}
	// The steps' work never ends.
	d.busy = true
	d.tick()
	fc.state = EphemeralState{State: "ready", ServerID: srvE, Monthly: 7_300_000, Currency: "EUR"}
	d.tick()
	d.dex.set("restore", stSucceeded, "Restore test passed")
	d.dex.startOut["check"] = Outcome{State: stSucceeded, Message: "The agent answers"}
	d.tick()
	d.tick()
	d.tick()
	if got := d.run("admin", "admin", run.ID); got.State != runSucceeded {
		t.Fatalf("state %s", got.State)
	}
	// The target is changed to a Server target meanwhile: the run still
	// removes the cloud server it made.
	in := DrillTargetInput{Name: "Ephemeral", ServerID: srvC, Version: 1}
	if _, code, msg := d.saveTarget(target, in); code != 200 {
		t.Fatalf("save: %d %s", code, msg)
	}
	d.tick()
	if fc.removes != 0 {
		t.Fatal("the server was removed before the steps' cleanup ended or gave up")
	}
	if _, code, _ := d.drill("admin", "admin", plan.ID, target); code != 409 {
		t.Fatalf("a second drill while the first's server is still there: %d", code)
	}
	d.clock = d.clock.Add(61 * time.Minute)
	d.tick()
	got := d.run("admin", "admin", run.ID)
	if fc.removes == 0 || got.Cleanup != "pending" || len(got.Leftovers) != 1 || !strings.Contains(got.Leftovers[0], ephemeralName(run.ID)) {
		t.Fatalf("after the hour: %d removes, cleanup %q %v", fc.removes, got.Cleanup, got.Leftovers)
	}
	e, ok := d.raised[envAlertKey(run.ID)]
	if !ok || e.Details["server"] != ephemeralName(run.ID) || !strings.Contains(e.Message, "EUR") {
		t.Fatalf("alert %+v", e)
	}
	// Its cost goes on counting until it is gone.
	before := got.DrillCost
	d.clock = d.clock.Add(3 * time.Hour)
	d.tick()
	if got = d.run("admin", "admin", run.ID); got.DrillCost == before {
		t.Fatalf("cost stopped at %s", before)
	}
	n := fc.removes
	fc.goneOn = 0
	d.tick()
	got = d.run("admin", "admin", run.ID)
	if fc.removes == n || got.Cleanup != cleanupLeftovers || !strings.Contains(strings.Join(got.Leftovers, " "), "still running an hour after") {
		t.Fatalf("after it is gone: cleanup %q %v", got.Cleanup, got.Leftovers)
	}
	if d.open[envAlertKey(run.ID)] {
		t.Fatal("the server alert stayed open")
	}
}

// TestDrillFindsItsUnrecordedServer: a server Cloud created for the drill,
// whose ID the drill did not record, is found by its name, not asked for
// again.
func TestDrillFindsItsUnrecordedServer(t *testing.T) {
	d := newDrillFixture(t)
	plan := d.publish("Shop", drillPlan())
	fc := &fakeCloud{state: EphemeralState{State: "preparing"}, goneOn: 0, monthly: 7_300_000}
	d.m.Ephemeral = fc
	target, _, _ := d.kindTarget(cloudTarget())
	run, code, msg := d.drill("admin", "admin", plan.ID, target)
	if code != 201 {
		t.Fatalf("drill: %d %s", code, msg)
	}
	fc.found = ephemeralName(run.ID)
	d.tick()
	var env, kind string
	if err := d.db.QueryRow(d.ctx, `SELECT drill_env,drill_env_kind FROM recovery_runs WHERE id::text=$1`, run.ID).Scan(&env, &kind); err != nil {
		t.Fatal(err)
	}
	if len(fc.asked) != 0 || env != "cloud-1" || kind != TargetCloud {
		t.Fatalf("asked %d times, recorded %q (%s)", len(fc.asked), env, kind)
	}
}

// TestProductionOnlyTargetsAndSnapshots: a Cloud connection or Proxmox
// integration marked production-only keeps drills off it, and a restore
// whose chosen backup sits in a production-only repository does not start.
func TestProductionOnlyTargetsAndSnapshots(t *testing.T) {
	d := newDrillFixture(t)
	d.m.ProductionOptions = func(context.Context) ProductionOptionLists {
		return ProductionOptionLists{Repositories: []CatalogEntry{{ID: "repo-1", Name: "Production backups"}},
			Integrations: []CatalogEntry{{ID: "pve-1", Name: "Production cluster"}}, CloudConnections: []CatalogEntry{{ID: "conn-1", Name: "Example Cloud"}}}
	}
	if w := d.as("admin", "admin", "PUT", "/api/recovery/production-credentials",
		ProductionCredentialsInput{ProductionLists: ProductionLists{CloudConnections: []string{"conn-1"}, Integrations: []string{"pve-1"}}}, tenant.Platform); w.Code != 200 {
		t.Fatalf("save: %d %s", w.Code, w.Body.String())
	}
	def := Definition{Stages: []Stage{{Steps: []Step{{ID: "v", Type: StepVerify, Title: "Verify", Probe: ProbeProxmox, Cluster: "pve-1"}}}}}
	probs := d.m.productionProblems(d.ctx, int64(tenant.Platform), def, drillTargetRow{Kind: TargetCloud, CloudConnection: "conn-1"})
	if len(probs) != 2 || !strings.Contains(probs[0], "Cloud connection is production-only") || !strings.Contains(probs[1], "Proxmox integration is production-only") {
		t.Fatalf("problems %v", probs)
	}
	// The policy's repositories are fine, but the backup chosen is in a
	// production-only one.
	d.m.SnapshotRepository = func(context.Context, string) string { return "repo-1" }
	if w := d.as("admin", "admin", "PUT", "/api/recovery/production-credentials",
		ProductionCredentialsInput{ProductionLists: ProductionLists{Repositories: []string{"repo-1"}}, Version: 1}, tenant.Platform); w.Code != 200 {
		t.Fatalf("save: %d %s", w.Code, w.Body.String())
	}
	plan := d.publish("Shop", drillPlan())
	run, code, msg := d.drill("admin", "admin", plan.ID, d.target(srvC))
	if code != 201 {
		t.Fatalf("drill: %d %s", code, msg)
	}
	d.tick()
	d.tick()
	if len(d.dex.works["restore"]) != 0 {
		t.Fatal("a restore from a production-only repository started")
	}
	if got := d.run("admin", "admin", run.ID); !strings.Contains(got.Outcome+strings.Join(stepMessages(got), " "), "production-only repository") {
		t.Fatalf("outcome %q", got.Outcome)
	}
}

func stepMessages(r Run) []string {
	out := []string{}
	for _, s := range r.Steps {
		out = append(out, s.Message)
	}
	return out
}

// TestDrillTargetSavesThatWeaken: turning the reach check off, taking an
// endpoint off or raising a cap needs a recent sign-in; the endpoints are
// shown to administrators only.
func TestDrillTargetSavesThatWeaken(t *testing.T) {
	d := newDrillFixture(t)
	in := DrillTargetInput{Name: "Scratch", ServerID: srvC, ProductionEndpoints: []string{"10.0.0.20:5432"}}
	target, code, msg := d.kindTarget(in)
	if code != 200 {
		t.Fatalf("target: %d %s", code, msg)
	}
	d.stepUp = false
	off := false
	for name, change := range map[string]func(*DrillTargetInput){
		"reach off":        func(i *DrillTargetInput) { i.ReachCheck = &off },
		"endpoint removed": func(i *DrillTargetInput) { i.ProductionEndpoints = []string{} },
		"port removed":     func(i *DrillTargetInput) { i.ProductionPorts = []int{22} },
	} {
		x := in
		x.Version = 1
		change(&x)
		if _, code, _ := d.saveTarget(target, x); code != http.StatusForbidden {
			t.Errorf("%s without a recent sign-in: %d", name, code)
		}
	}
	x := in
	x.Version, x.ProductionEndpoints = 1, []string{"10.0.0.20:5432", "10.0.0.21:6379"}
	if _, code, msg := d.saveTarget(target, x); code != 200 {
		t.Fatalf("adding an endpoint: %d %s", code, msg)
	}
	d.stepUp = true
	if !weakensIsolation(&drillTargetRow{Kind: TargetCloud, ReachCheck: true, DrillCostCap: 1, MonthlyCostCap: 5}, DrillTargetInput{Kind: TargetCloud, drillCap: 2, monthCap: 5}, true) {
		t.Error("a higher cap does not weaken")
	}
	d.rights["op"] = map[string]bool{RightView: true}
	w := d.as("op", "operator", "GET", "/api/recovery/drill-targets", nil, tenant.Platform)
	if strings.Contains(w.Body.String(), "10.0.0.20") {
		t.Fatal("endpoints shown to a non-administrator")
	}
}
