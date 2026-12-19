package recovery

import (
	"context"
	"strings"
	"testing"
	"time"

	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
)

// drillFixture adds drills to the run fixture: Server tags the test
// changes, drill executors apart from the live ones, and a cleanup it
// answers. srvC (no protected service runs on it) is the drill Server.
type drillFixture struct {
	*runFixture
	dex       *fakeExecutor
	tags      map[string][]string
	cleanups  []DrillCleanup
	leftovers []string
	busy      bool
	// reached are the endpoints the drills' reach checks tried; reachable
	// those the stand-in answers as open.
	reached   []ReachEndpoint
	reachable []ReachEndpoint
}

func newDrillFixture(t *testing.T) *drillFixture {
	r := newRunFixture(t)
	d := &drillFixture{runFixture: r, dex: newFakeExecutor(), tags: map[string][]string{srvC: {"recovery-drill"}}}
	names := map[string]string{srvA: "alpha", srvB: "bravo", srvC: "charlie"}
	r.items["server:"+srvC] = "charlie"
	r.m.DrillServer = func(_ context.Context, id string) (string, []string, bool) {
		n, ok := names[id]
		return n, d.tags[id], ok
	}
	r.m.DrillExecutors = map[string]Executor{StepRestore: d.dex, StepCheck: d.dex, StepApproval: d.dex}
	r.m.SnapshotTime = func(context.Context, string) (time.Time, bool) { return r.clock.Add(-6 * time.Hour), true }
	// The agents connect from 10.0.0.11 to .13; the reach check is a
	// stand-in (a live network is not part of the tests).
	r.m.PeerAddresses = func(_ context.Context, ids []string) map[string]string {
		addrs := map[string]string{srvA: "10.0.0.11", srvB: "10.0.0.12", srvC: "10.0.0.13"}
		out := map[string]string{}
		for _, id := range ids {
			if a, ok := addrs[id]; ok {
				out[id] = a
			}
		}
		return out
	}
	r.m.Reach = func(_ context.Context, _ string, eps []ReachEndpoint) ([]ReachEndpoint, int, error) {
		d.reached = append(d.reached, eps...)
		return d.reachable, len(eps), nil
	}
	r.m.CleanDrill = func(_ context.Context, c DrillCleanup) ([]string, bool) {
		d.cleanups = append(d.cleanups, c)
		return d.leftovers, !d.busy
	}
	return d
}

// target makes a drill target on the Server as the administrator.
func (d *drillFixture) target(server string) string {
	d.t.Helper()
	w := d.as("admin", "admin", "POST", "/api/recovery/drill-targets", DrillTargetInput{Name: "Scratch " + server[len(server)-1:], ServerID: server, Enabled: true, ReceivesCredentials: true}, tenant.Platform)
	if w.Code != 200 {
		d.t.Fatalf("target: %d %s", w.Code, w.Body.String())
	}
	return decode[map[string]string](d.t, w)["id"]
}

func (d *drillFixture) drillPreview(who, role, planID, target string) DrillPreview {
	d.t.Helper()
	return decode[DrillPreview](d.t, d.as(who, role, "GET", "/api/recovery/plans/"+planID+"/drill-preview?target="+target, nil, tenant.Platform))
}

func (d *drillFixture) drill(who, role, planID, target string) (Run, int, string) {
	d.t.Helper()
	pv := d.drillPreview(who, role, planID, target)
	in := DrillInput{Version: pv.Version, Hash: pv.Hash, Target: target, Reason: "Quarterly rehearsal", Snapshots: map[string]string{}}
	for _, c := range pv.Restores {
		in.Snapshots[c.StepID] = c.Snapshot
	}
	w := d.as(who, role, "POST", "/api/recovery/plans/"+planID+"/drills", in, tenant.Platform)
	if w.Code >= 300 {
		return Run{}, w.Code, w.Body.String()
	}
	return decode[Run](d.t, w), w.Code, ""
}

// drillPlan restores alpha, checks it and tells the team.
func drillPlan() Definition {
	return Definition{Stages: []Stage{{ID: "s1", Name: "Servers", Steps: []Step{
		{ID: "restore", Type: StepRestore, Title: "Restore alpha", Service: "server:" + srvA, Target: srvA, Backup: policyFor(srvA)},
		{ID: "check", Type: StepCheck, Title: "Check alpha", Service: "server:" + srvA, DependsOn: []string{"restore"}},
		{ID: "tell", Type: StepNotify, Title: "Tell the shop team", Instructions: "Alpha is back", DependsOn: []string{"check"}},
	}}}}
}

func TestDrillsActOnlyOnTheIsolatedTarget(t *testing.T) {
	d := newDrillFixture(t)
	plan := d.publish("Shop", drillPlan())
	target := d.target(srvC)
	pv := d.drillPreview("admin", "admin", plan.ID, target)
	if len(pv.Problems) != 0 || len(pv.Isolation) != 5 || len(pv.NotSent) != 1 {
		t.Fatalf("preview: %+v", pv)
	}
	run, code, msg := d.drill("admin", "admin", plan.ID, target)
	if code != 201 || run.Kind != kindDrill || run.DrillTarget == "" {
		t.Fatalf("drill: %d %s %+v", code, msg, run.RunSummary)
	}
	d.tick()
	d.dex.set("restore", stSucceeded, "Restore test passed")
	d.dex.startOut["check"] = Outcome{State: stSucceeded, Message: "The agent answers"}
	d.tick()
	d.tick()
	d.tick()
	got := d.run("admin", "admin", run.ID)
	if got.State != runSucceeded {
		t.Fatalf("state %s: %+v", got.State, got.Steps)
	}
	// Restore and check ran on the drill Server only, through the drill
	// executors; the live executors never ran, and nothing was sent.
	for _, id := range []string{"restore", "check"} {
		works := d.dex.works[id]
		if len(works) != 1 || works[0].Server != srvC || !works[0].Drill {
			t.Fatalf("%s ran as %+v", id, works)
		}
	}
	if n := d.ex.count("restore") + d.ex.count("check") + d.ex.count("tell"); n != 0 {
		t.Fatalf("live executors started %d times", n)
	}
	if stepState(got, "tell") != stSucceeded || !strings.Contains(got.Steps[2].Message, "Not sent") {
		t.Fatalf("notify: %+v", got.Steps[2])
	}
	// Cleaned up, and the times say how they were measured.
	d.tick()
	got = d.run("admin", "admin", run.ID)
	if got.Cleanup != cleanupCleaned || len(d.cleanups) != 1 || d.cleanups[0].Server != srvC {
		t.Fatalf("cleanup %q %+v", got.Cleanup, d.cleanups)
	}
	if len(got.Results) != 1 || !got.Results[0].Counted || got.Results[0].RTOSeconds == nil || got.Results[0].RPOSeconds == nil ||
		*got.Results[0].RPOSeconds != 6*3600 || !strings.Contains(got.Results[0].Method, "drill target Scratch") {
		t.Fatalf("results: %+v", got.Results)
	}
	// A live run of the plan is never held back by a drill.
	if _, code, msg := d.drill("admin", "admin", plan.ID, target); code != 201 {
		t.Fatalf("a second drill after the first ended: %d %s", code, msg)
	}
	if _, code, msg := d.start("admin", "admin", plan.ID, StartInput{}); code != 201 {
		t.Fatalf("a live run beside a drill: %d %s", code, msg)
	}
}

func TestDrillsAreRefusedWhereIsolationCannotBeShown(t *testing.T) {
	d := newDrillFixture(t)
	plan := d.publish("Shop", drillPlan())
	// A Server without the drill tag cannot be a target.
	if w := d.as("admin", "admin", "POST", "/api/recovery/drill-targets", DrillTargetInput{Name: "Bravo", ServerID: srvB, Enabled: true}, tenant.Platform); w.Code != 400 {
		t.Fatalf("an untagged Server: %d", w.Code)
	}
	// One Recovery protects as production (it has objectives) is not set
	// apart, tag or not.
	if w := d.as("admin", "admin", "PUT", "/api/recovery/objectives", ObjectivesInput{Items: []ObjectiveInput{{ServiceKey: "server:" + srvB, RTOMinutes: 60, RPOMinutes: 60}}}, tenant.Platform); w.Code != 200 {
		t.Fatalf("objectives: %d %s", w.Code, w.Body.String())
	}
	d.tags[srvB] = []string{"recovery-drill"}
	busy := d.target(srvB)
	if _, code, msg := d.drill("admin", "admin", plan.ID, busy); code != 400 || !strings.Contains(msg, "protects it as production") {
		t.Fatalf("a Server with a service: %d %s", code, msg)
	}
	// A plan that names the target's Server cannot be drilled on it.
	named := drillPlan()
	named.Stages[0].Steps[1].Target = srvC
	namedPlan := d.publish("Names charlie", named)
	target := d.target(srvC)
	if _, code, msg := d.drill("admin", "admin", namedPlan.ID, target); code != 400 || !strings.Contains(msg, "names the drill target") {
		t.Fatalf("a plan naming the target: %d %s", code, msg)
	}
	// While it does, no plan drills there: the Server counts as production.
	if _, code, msg := d.drill("admin", "admin", plan.ID, target); code != 400 || !strings.Contains(msg, "A recovery plan names") {
		t.Fatalf("another plan on a Server a plan names: %d %s", code, msg)
	}
	if w := d.as("admin", "admin", "POST", "/api/recovery/plans/"+namedPlan.ID+"/archive", VersionInput{Version: decode[Plan](t, d.as("admin", "admin", "GET", "/api/recovery/plans/"+namedPlan.ID, nil, tenant.Platform)).Version}, tenant.Platform); w.Code != 200 {
		t.Fatalf("archive: %d %s", w.Code, w.Body.String())
	}
	// Isolation is checked again before every step: once the tag goes,
	// the drill stops and is cleaned up.
	run, code, msg := d.drill("admin", "admin", plan.ID, target)
	if code != 201 {
		t.Fatalf("drill: %d %s", code, msg)
	}
	d.tick()
	d.tags[srvC] = nil
	d.dex.set("restore", stSucceeded, "")
	d.tick()
	d.tick()
	got := d.run("admin", "admin", run.ID)
	if got.State != runFailed || !strings.Contains(got.Outcome, "drill tag") || d.dex.count("check") != 0 {
		t.Fatalf("after the tag went: %s %q check started %d", got.State, got.Outcome, d.dex.count("check"))
	}
	if got.Cleanup != cleanupCleaned {
		t.Fatalf("cleanup: %q", got.Cleanup)
	}
	// Without it a new drill is refused.
	if _, code, _ := d.drill("admin", "admin", plan.ID, target); code != 400 {
		t.Fatalf("a target that lost its tag: %d", code)
	}
}

func TestDestructiveAndUnconfinedStepsCannotBePartOfADrill(t *testing.T) {
	d := newDrillFixture(t)
	target := d.target(srvC)
	replace := drillPlan()
	replace.Stages[0].Steps[0].RestoreMode = RestoreReplace
	for name, def := range map[string]Definition{"Replace": replace, "Action": twoStages()} {
		plan := d.publish(name, def)
		pv := d.drillPreview("admin", "admin", plan.ID, target)
		if len(pv.Problems) == 0 {
			t.Fatalf("%s: no problem in the preview", name)
		}
		_, code, msg := d.drill("admin", "admin", plan.ID, target)
		if code != 400 || !strings.Contains(msg, "cannot be part of a drill") {
			t.Fatalf("%s: %d %s", name, code, msg)
		}
	}
	if n := d.dex.count("restore") + d.ex.count("a"); n != 0 {
		t.Fatalf("work started: %d", n)
	}
}

func TestDrillsAreAlwaysCleanedUpAndLeftoversReported(t *testing.T) {
	d := newDrillFixture(t)
	plan := d.publish("Shop", drillPlan())
	target := d.target(srvC)
	run, code, msg := d.drill("admin", "admin", plan.ID, target)
	if code != 201 {
		t.Fatalf("drill: %d %s", code, msg)
	}
	d.tick()
	// Cancelled while restoring: its restore is still running, so cleanup
	// waits for it, then reports what it could not remove.
	if w := d.as("admin", "admin", "POST", "/api/recovery/runs/"+run.ID+"/cancel", RunAction{Reason: "Stop the rehearsal"}, tenant.Platform); w.Code != 200 {
		t.Fatalf("cancel: %d %s", w.Code, w.Body.String())
	}
	d.busy = true
	d.tick()
	if got := d.run("admin", "admin", run.ID); got.Cleanup != cleanupPending {
		t.Fatalf("cleanup while work runs: %q", got.Cleanup)
	}
	d.busy = false
	d.leftovers = []string{"Restore alpha: the restore test's temporary directory on the drill target was not removed"}
	d.tick()
	got := d.run("admin", "admin", run.ID)
	if got.Cleanup != cleanupLeftovers || len(got.Leftovers) != 1 {
		t.Fatalf("leftovers: %q %+v", got.Cleanup, got.Leftovers)
	}
	if !d.open["recovery_drill_failed:target:"+target] || !d.open["recovery_drill_failed:"+plan.ID] {
		t.Fatalf("alerts: %+v", d.open)
	}
	// Work that never ends is reported as left over an hour later.
	d.leftovers = nil
	run2, code, msg := d.drill("admin", "admin", plan.ID, target)
	if code != 201 {
		t.Fatalf("drill: %d %s", code, msg)
	}
	d.tick()
	d.as("admin", "admin", "POST", "/api/recovery/runs/"+run2.ID+"/cancel", RunAction{Reason: "Stop"}, tenant.Platform)
	d.busy = true
	d.tick()
	d.clock = d.clock.Add(61 * time.Minute)
	d.tick()
	got = d.run("admin", "admin", run2.ID)
	if got.Cleanup != cleanupLeftovers || !strings.Contains(strings.Join(got.Leftovers, " "), "still running an hour") {
		t.Fatalf("given up: %q %+v", got.Cleanup, got.Leftovers)
	}
}

func TestScheduledDrillsRunAsTheirPersonAndStopWhenTheRightGoes(t *testing.T) {
	d := newDrillFixture(t)
	plan := d.publish("Shop", drillPlan())
	target := d.target(srvC)
	role := "operator+right:recovery.drill"
	d.rights["dana"] = map[string]bool{RightDrill: true}
	d.users["dana"] = platform.User{ID: "dana", Username: "dana", Role: "operator"}
	d.levels["dana"] = map[string]int{"server:" + srvA: 2, "backup-policy:" + policyFor(srvA): 2}
	// Someone without the drill right cannot schedule drills.
	d.rights["vic"] = map[string]bool{RightView: true}
	if w := d.as("vic", "operator+right:recovery.view", "POST", "/api/recovery/drill-schedules", DrillScheduleInput{PlanID: plan.ID, TargetID: target, EveryDays: 30, Enabled: true}, tenant.Platform); w.Code != 403 {
		t.Fatalf("schedule without the right: %d", w.Code)
	}
	first := d.clock.Add(time.Hour)
	w := d.as("dana", role, "POST", "/api/recovery/drill-schedules", DrillScheduleInput{PlanID: plan.ID, TargetID: target, EveryDays: 30, NextAt: &first, Enabled: true}, tenant.Platform)
	if w.Code != 200 {
		t.Fatalf("schedule: %d %s", w.Code, w.Body.String())
	}
	sid := decode[map[string]string](t, w)["id"]
	d.tick()
	if n := len(d.dex.works["restore"]); n != 0 {
		t.Fatalf("started before it was due: %d", n)
	}
	d.clock = d.clock.Add(2 * time.Hour)
	d.evaluate()
	d.tick()
	d.tick()
	works := d.dex.works["restore"]
	if len(works) != 1 || works[0].User.Username != "dana" || works[0].Server != srvC {
		var why string
		_ = d.db.QueryRow(d.ctx, `SELECT paused_reason FROM recovery_drill_schedules WHERE id::text=$1`, sid).Scan(&why)
		t.Fatalf("scheduled drill ran as %+v (paused: %q)", works, why)
	}
	// Dana loses the right: the drill stops and the schedule pauses.
	d.rights["dana"] = map[string]bool{}
	d.tick()
	var state, paused string
	var enabled bool
	if err := d.db.QueryRow(d.ctx, `SELECT r.state,s.enabled,s.paused_reason FROM recovery_drill_schedules s JOIN recovery_runs r ON r.id=s.last_run WHERE s.id::text=$1`, sid).Scan(&state, &enabled, &paused); err != nil {
		t.Fatal(err)
	}
	if state != runFailed || enabled || !strings.Contains(paused, "dana") {
		t.Fatalf("after the right went: run %s, enabled %v, %q", state, enabled, paused)
	}
	// Saved again by someone who holds it, it runs as them; a person whose
	// account is gone pauses it when due.
	d.rights["dana"] = map[string]bool{RightDrill: true}
	list := decode[struct {
		Schedules []DrillSchedule `json:"schedules"`
	}](t, d.as("dana", role, "GET", "/api/recovery/drill-schedules", nil, tenant.Platform))
	if len(list.Schedules) != 1 {
		t.Fatalf("schedules: %+v", list)
	}
	soon := d.clock.Add(time.Minute)
	if w := d.as("dana", role, "PUT", "/api/recovery/drill-schedules/"+sid, DrillScheduleInput{PlanID: plan.ID, TargetID: target, EveryDays: 30, NextAt: &soon, Enabled: true, Version: list.Schedules[0].Version}, tenant.Platform); w.Code != 200 {
		t.Fatalf("save again: %d %s", w.Code, w.Body.String())
	}
	delete(d.users, "dana")
	d.clock = d.clock.Add(2 * time.Minute)
	d.tick()
	if err := d.db.QueryRow(d.ctx, `SELECT enabled,paused_reason FROM recovery_drill_schedules WHERE id::text=$1`, sid).Scan(&enabled, &paused); err != nil {
		t.Fatal(err)
	}
	if enabled || !strings.Contains(paused, "no longer active") {
		t.Fatalf("a gone account: %v %q", enabled, paused)
	}
}

func TestMeasuredTimesCountOnlyStepsThatSucceededByTheirOwnWork(t *testing.T) {
	start := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)
	at := func(m int) *time.Time { v := start.Add(time.Duration(m) * time.Minute); return &v }
	d := Definition{Stages: []Stage{{ID: "s", Name: "S", Steps: []Step{
		{ID: "r1", Type: StepRestore, Title: "Restore one", Service: "one"},
		{ID: "c1", Type: StepCheck, Title: "Check one", Service: "one"},
		{ID: "r2", Type: StepRestore, Title: "Restore two", Service: "two"},
		{ID: "c2", Type: StepCheck, Title: "Check two", Service: "two"},
		{ID: "m3", Type: StepManual, Title: "Start three", Service: "three"},
		{ID: "r4", Type: StepRestore, Title: "Restore four", Service: "four"},
	}}}}
	rows := map[string]*stepRow{
		"r1": {StepID: "r1", State: stSucceeded, FinishedAt: at(20), SnapLabel: "s1"},
		"c1": {StepID: "c1", State: stSucceeded, FinishedAt: at(25)},
		"r2": {StepID: "r2", State: stSucceeded, FinishedAt: at(10)},
		"c2": {StepID: "c2", State: stSkipped},
		"m3": {StepID: "m3", State: stSucceeded, FinishedAt: at(5), DoneBy: "olga"},
		"r4": {StepID: "r4", State: stSucceeded, FinishedAt: at(7), DoneBy: "olga"},
	}
	snaps := map[string]time.Time{"r1": start.Add(-3 * time.Hour)}
	objs := map[string]Objective{"one": {RTOMinutes: 20, RPOMinutes: 240}}
	res := drillMeasure(d, rows, snaps, objs, map[string]string{"one": "One"}, start, "drill target Server charlie")
	if len(res) != 4 {
		t.Fatalf("results: %+v", res)
	}
	one := res[0]
	one.judge()
	if !one.Counted || *one.RTOSeconds != 25*60 || *one.RPOSeconds != 3*3600 || *one.RTOWithin || !*one.RPOWithin || !strings.Contains(one.Method, "RPO: how old the backup restored (s1)") {
		t.Fatalf("one: %+v", one)
	}
	for i, want := range []string{"skipped steps never count", "No restore test of the service passed", "marked done by olga"} {
		r := res[i+1]
		if r.Counted || r.RTOSeconds != nil || !strings.Contains(r.Why, want) || !strings.HasPrefix(r.Method, "Not counted") {
			t.Fatalf("%s: %+v", r.Service, r)
		}
	}
}

// TestDrillVerifiesADatabase: a database probe in a drill gets the
// snapshot chosen when the drill starts, runs on the drill target through
// the drill executor, and counts as showing the data came back.
func TestDrillVerifiesADatabase(t *testing.T) {
	d := newDrillFixture(t)
	d.m.DrillExecutors[StepVerify] = d.dex
	plan := d.publish("Probe", Definition{Stages: []Stage{{ID: "s1", Name: "Data", Steps: []Step{
		{ID: "probe", Type: StepVerify, Title: "Probe alpha's database", Service: "server:" + srvA, Target: srvA, Backup: policyFor(srvA), Probe: "sqlite", Path: "/srv/app/app.db"},
	}}}})
	target := d.target(srvC)
	pv := d.drillPreview("admin", "admin", plan.ID, target)
	if len(pv.Problems) != 0 || len(pv.Restores) != 1 || pv.Restores[0].StepID != "probe" || pv.Restores[0].Snapshot == "" {
		t.Fatalf("preview: %+v", pv)
	}
	run, code, msg := d.drill("admin", "admin", plan.ID, target)
	if code != 201 {
		t.Fatalf("drill: %d %s", code, msg)
	}
	d.tick()
	d.dex.set("probe", stSucceeded, "The database probe passed")
	d.tick()
	d.tick()
	got := d.run("admin", "admin", run.ID)
	works := d.dex.works["probe"]
	if got.State != runSucceeded || len(works) != 1 || works[0].Server != srvC || !works[0].Drill || works[0].Snapshot == "" || works[0].Step.Probe != "sqlite" {
		t.Fatalf("state %s, works %+v", got.State, works)
	}
	d.tick()
	got = d.run("admin", "admin", run.ID)
	if len(got.Results) != 1 || !got.Results[0].Counted {
		t.Fatalf("results: %+v", got.Results)
	}
}
