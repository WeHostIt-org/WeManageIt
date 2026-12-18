package recovery

import (
	"context"
	"strings"
	"testing"
	"time"

	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
)

// Regression tests for the RO4 security review (items 2 to 12).

// manualCheckPlan has a manual step and a check of alpha, and no restore.
func manualCheckPlan() Definition {
	return Definition{Stages: []Stage{{ID: "s1", Name: "S", Steps: []Step{
		{ID: "m", Type: StepManual, Title: "Switch DNS", Instructions: "Point DNS at the restored service", Service: "server:" + srvA},
		{ID: "check", Type: StepCheck, Title: "Check alpha", Service: "server:" + srvA, DependsOn: []string{"m"}},
	}}}}
}

// dana holds only the Recovery drill right.
const danaRole = "operator+right:recovery.drill"

func (d *drillFixture) dana() {
	d.rights["dana"] = map[string]bool{RightDrill: true}
	d.users["dana"] = platform.User{ID: "dana", Username: "dana", Role: "operator"}
	d.levels["dana"] = map[string]int{"server:" + srvA: 2, "server:" + srvC: 2, "backup-policy:" + policyFor(srvA): 1}
}

func finishDrill(d *drillFixture, n int) {
	for i := 0; i < n; i++ {
		d.tick()
	}
}

// 2. A drill restore needs the right to use the backup policy, a target an
// administrator confirmed may receive the repositories' credentials, and a
// recent sign-in; the policy's variables and hooks run only where an
// administrator allowed them.
func TestReviewDrillRestoresNeedPolicyUseCredentialsAndSignIn(t *testing.T) {
	d := newDrillFixture(t)
	d.dana()
	plan := d.publish("Shop", drillPlan())
	w := d.as("admin", "admin", "POST", "/api/recovery/drill-targets", DrillTargetInput{Name: "Plain", ServerID: srvC, Enabled: true}, tenant.Platform)
	if w.Code != 200 {
		t.Fatal(w.Body.String())
	}
	target := decode[map[string]string](t, w)["id"]
	if _, code, msg := d.drill("admin", "admin", plan.ID, target); code != 400 || !strings.Contains(msg, "credentials") {
		t.Fatalf("a target nobody confirmed for credentials: %d %s", code, msg)
	}
	if w := d.as("admin", "admin", "PUT", "/api/recovery/drill-targets/"+target, DrillTargetInput{Name: "Plain", ServerID: srvC, Enabled: true, ReceivesCredentials: true, Version: 1}, tenant.Platform); w.Code != 200 {
		t.Fatal(w.Body.String())
	}
	pv := d.drillPreview("admin", "admin", plan.ID, target)
	if !pv.NeedsSignIn || len(pv.Notes) != 2 || !strings.Contains(pv.Notes[0], "admin") || !strings.Contains(pv.Notes[1], "without the backup policies' variables") {
		t.Fatalf("preview: %+v", pv)
	}
	// dana may only see the backup policy.
	if _, code, msg := d.drill("dana", danaRole, plan.ID, target); code != 400 || !strings.Contains(msg, "right to use its backup policy") {
		t.Fatalf("a drill restore without the policy's use: %d %s", code, msg)
	}
	d.stepUp = false
	if _, code, _ := d.drill("admin", "admin", plan.ID, target); code != 403 {
		t.Fatalf("a restoring drill without a recent sign-in: %d", code)
	}
	d.stepUp = true
	run, code, msg := d.drill("admin", "admin", plan.ID, target)
	if code != 201 {
		t.Fatalf("drill: %d %s", code, msg)
	}
	d.tick()
	if works := d.dex.works["restore"]; len(works) != 1 || works[0].DrillPolicyEnv {
		t.Fatalf("policy variables and hooks without an administrator's leave: %+v", works)
	}
	_ = run.ID
}

// 3. A check that the drill target's agent answers verifies nothing.
func TestReviewACheckAloneDoesNotCount(t *testing.T) {
	d := newDrillFixture(t)
	plan := d.publish("Shop", manualCheckPlan())
	target := d.target(srvC)
	run, code, msg := d.drill("admin", "admin", plan.ID, target)
	if code != 201 {
		t.Fatalf("drill: %d %s", code, msg)
	}
	d.tick()
	if w := d.as("admin", "admin", "POST", "/api/recovery/runs/"+run.ID+"/steps/m/complete", StepChoice{Outcome: "done"}, tenant.Platform); w.Code != 200 {
		t.Fatalf("complete: %d %s", w.Code, w.Body.String())
	}
	d.dex.startOut["check"] = Outcome{State: stSucceeded, Message: "The Server's agent answers"}
	finishDrill(d, 4)
	got := d.run("admin", "admin", run.ID)
	if len(got.Results) != 1 || got.Results[0].Counted || !strings.Contains(got.Results[0].Why, "Only a check") {
		t.Fatalf("results: %+v", got.Results)
	}
}

// 4, 7. A step run again keeps its earlier work for cleanup, still counts
// when it then succeeds by its own work, and names who ran it again apart
// from who did it.
func TestReviewARetriedRestoreCountsAndEveryAttemptIsCleaned(t *testing.T) {
	d := newDrillFixture(t)
	plan := d.publish("Shop", drillPlan())
	target := d.target(srvC)
	run, code, msg := d.drill("admin", "admin", plan.ID, target)
	if code != 201 {
		t.Fatalf("drill: %d %s", code, msg)
	}
	d.tick()
	d.dex.set("restore", stFailed, "agent lost")
	finishDrill(d, 2)
	d.dex.startOut["restore"] = Outcome{State: stRunning, Ref: "ref-restore-2", Message: "queued again"}
	d.dex.results = map[string]Outcome{}
	if w := d.as("admin", "admin", "POST", "/api/recovery/runs/"+run.ID+"/steps/restore/retry", StepChoice{Note: "try again"}, tenant.Platform); w.Code != 200 {
		t.Fatalf("retry: %d %s", w.Code, w.Body.String())
	}
	d.tick()
	d.dex.set("restore", stSucceeded, "Restore test passed")
	d.dex.startOut["check"] = Outcome{State: stSucceeded, Message: "The agent answers"}
	finishDrill(d, 6)
	got := d.run("admin", "admin", run.ID)
	if got.State != runSucceeded || len(got.Results) != 1 || !got.Results[0].Counted {
		t.Fatalf("state %s results %+v", got.State, got.Results)
	}
	for _, s := range got.Steps {
		if s.StepID == "restore" && (s.RetriedBy != "admin" || s.DoneBy != "") {
			t.Fatalf("restore: retried by %q, done by %q", s.RetriedBy, s.DoneBy)
		}
	}
	refs := []string{}
	for _, c := range d.cleanups {
		for _, s := range c.Steps {
			if s.StepID == "restore" {
				refs = append(refs, s.Ref)
			}
		}
	}
	if strings.Join(refs, ",") != "ref-restore,ref-restore-2" {
		t.Fatalf("cleanup looked at %v", refs)
	}
}

// 5. A drill's notices are drill notices and obey the drill setting.
func TestReviewDrillNoticesAreDrillNotices(t *testing.T) {
	d := newDrillFixture(t)
	plan := d.publish("Shop", manualCheckPlan())
	target := d.target(srvC)
	run, code, msg := d.drill("admin", "admin", plan.ID, target)
	if code != 201 {
		t.Fatalf("drill: %d %s", code, msg)
	}
	d.tick()
	if len(d.notices) == 0 {
		t.Fatal("no notice for the manual step")
	}
	for _, n := range d.notices {
		if !strings.HasPrefix(n.Type, "recovery.drill.") || !strings.Contains(strings.ToLower(n.Title), "drill") || !strings.HasPrefix(n.Body, "Drill") {
			t.Fatalf("a drill notice as a live one: %+v", n)
		}
	}
	s := defaultSettings()
	s.NotifyDrills = false
	if w := d.as("admin", "admin", "PUT", "/api/recovery/settings", s, tenant.Platform); w.Code != 200 {
		t.Fatal(w.Body.String())
	}
	d.notices = nil
	// The manual step is done, so the drill goes on and ends; nothing of
	// it is sent any more.
	if w := d.as("admin", "admin", "POST", "/api/recovery/runs/"+run.ID+"/steps/m/complete", StepChoice{Outcome: "done"}, tenant.Platform); w.Code != 200 {
		t.Fatalf("complete: %d %s", w.Code, w.Body.String())
	}
	d.dex.startOut["check"] = Outcome{State: stSucceeded, Message: "The agent answers"}
	finishDrill(d, 5)
	if got := d.run("admin", "admin", run.ID); got.State != runSucceeded {
		t.Fatalf("state %s", got.State)
	}
	if len(d.notices) != 0 {
		t.Fatalf("notices with drill notifications off: %+v", d.notices)
	}
}

// 6. A holder of the drill right completes the manual steps of their drill,
// and sees no live run.
func TestReviewDrillHoldersCompleteTheirManualSteps(t *testing.T) {
	d := newDrillFixture(t)
	d.dana()
	plan := d.publish("Shop", manualCheckPlan())
	target := d.target(srvC)
	run, code, msg := d.drill("dana", danaRole, plan.ID, target)
	if code != 201 {
		t.Fatalf("drill: %d %s", code, msg)
	}
	d.tick()
	if w := d.as("dana", danaRole, "POST", "/api/recovery/runs/"+run.ID+"/steps/m/complete", StepChoice{Outcome: "done"}, tenant.Platform); w.Code != 200 {
		t.Fatalf("complete as the drill's person: %d %s", w.Code, w.Body.String())
	}
	live, code, msg := d.start("admin", "admin", plan.ID, StartInput{})
	if code != 201 {
		t.Fatalf("live run: %d %s", code, msg)
	}
	if w := d.as("dana", danaRole, "GET", "/api/recovery/runs/"+live.ID, nil, tenant.Platform); w.Code != 404 {
		t.Fatalf("a drill holder read a live run: %d", w.Code)
	}
}

// 8. One drill runs on a Server at a time, whichever target names it.
func TestReviewOneDrillPerServer(t *testing.T) {
	d := newDrillFixture(t)
	plan := d.publish("Shop", drillPlan())
	t1 := d.target(srvC)
	w := d.as("admin", "admin", "POST", "/api/recovery/drill-targets", DrillTargetInput{Name: "Other", ServerID: srvC, Enabled: true, ReceivesCredentials: true}, tenant.Platform)
	if w.Code != 200 {
		t.Fatalf("second target: %d %s", w.Code, w.Body.String())
	}
	t2 := decode[map[string]string](t, w)["id"]
	if _, code, msg := d.drill("admin", "admin", plan.ID, t1); code != 201 {
		t.Fatalf("first: %d %s", code, msg)
	}
	if _, code, msg := d.drill("admin", "admin", plan.ID, t2); code != 409 || !strings.Contains(msg, "Server") {
		t.Fatalf("a second drill on the same Server: %d %s", code, msg)
	}
	if pv := d.drillPreview("admin", "admin", plan.ID, t2); pv.ActiveDrill == "" {
		t.Fatal("the preview does not show the drill on the Server")
	}
}

// 9. Targets name no Server the person may not see.
func TestReviewTargetsNameNoHiddenServer(t *testing.T) {
	d := newDrillFixture(t)
	d.target(srvC)
	d.tags[srvC] = nil
	d.rights["vic"] = map[string]bool{RightView: true}
	d.users["vic"] = platform.User{ID: "vic", Username: "vic", Role: "operator"}
	w := d.as("vic", "operator+right:recovery.view", "GET", "/api/recovery/drill-targets", nil, tenant.Platform)
	if w.Code != 200 || strings.Contains(w.Body.String(), "charlie") || strings.Contains(w.Body.String(), srvC) {
		t.Fatalf("%d %s", w.Code, w.Body.String())
	}
}

// 11. Only an administrator makes a Server a drill target, recorded; a
// Server a plan names, the source of a backup policy, or stale facts are
// not shown to be set apart.
func TestReviewIsolationIsShownFreshAndOnlyAdministratorsApprove(t *testing.T) {
	d := newDrillFixture(t)
	d.rights["mia"] = map[string]bool{RightManage: true}
	d.users["mia"] = platform.User{ID: "mia", Username: "mia", Role: "operator"}
	d.levels["mia"] = map[string]int{"server:" + srvC: 2}
	if w := d.as("mia", "operator+right:recovery.manage", "POST", "/api/recovery/drill-targets", DrillTargetInput{Name: "Mine", ServerID: srvC, Enabled: true}, tenant.Platform); w.Code != 403 {
		t.Fatalf("a manager made a drill target: %d %s", w.Code, w.Body.String())
	}
	target := d.target(srvC)
	list := decode[struct{ Targets []DrillTarget }](t, d.as("admin", "admin", "GET", "/api/recovery/drill-targets", nil, tenant.Platform))
	if len(list.Targets) != 1 || list.Targets[0].ApprovedBy != "admin" || list.Targets[0].ApprovedAt == nil || !list.Targets[0].Isolated {
		t.Fatalf("targets: %+v", list.Targets)
	}
	// A plan that names the Server makes it production.
	d.publish("Charlie", Definition{Stages: []Stage{{ID: "s1", Name: "S", Steps: []Step{{ID: "m", Type: StepManual, Title: "Look", Instructions: "Look at it", Service: "server:" + srvC}}}}})
	plan := d.publish("Shop", drillPlan())
	if pv := d.drillPreview("admin", "admin", plan.ID, target); !strings.Contains(strings.Join(pv.Problems, " "), "A recovery plan names") {
		t.Fatalf("named by a plan: %+v", pv.Problems)
	}
	// The source of a backup policy is production.
	d2 := newDrillFixture(t)
	d2.m.BackupSource = func(_ context.Context, id string) bool { return id == srvC }
	if w := d2.as("admin", "admin", "POST", "/api/recovery/drill-targets", DrillTargetInput{Name: "Src", ServerID: srvC, Enabled: true}, tenant.Platform); w.Code != 400 || !strings.Contains(w.Body.String(), "backup policy") {
		t.Fatalf("a backup source as a target: %d %s", w.Code, w.Body.String())
	}
	// Stale facts cannot show what runs there now.
	d3 := newDrillFixture(t)
	plan3 := d3.publish("Shop", drillPlan())
	target3 := d3.target(srvC)
	d3.clock = time.Now().Add(48 * time.Hour)
	if pv := d3.drillPreview("admin", "admin", plan3.ID, target3); !strings.Contains(strings.Join(pv.Problems, " "), "older than two collection intervals") {
		t.Fatalf("stale facts: %+v", pv.Problems)
	}
}

// 12. Changing a schedule needs sight of the plan it drills now.
func TestReviewSchedulesNeedSightOfTheirPlan(t *testing.T) {
	d := newDrillFixture(t)
	d.dana()
	hidden := d.publish("Hidden", Definition{Stages: []Stage{{ID: "s1", Name: "S", Steps: []Step{{ID: "m", Type: StepManual, Title: "Look", Instructions: "Look at it", Service: "server:" + srvB}}}}})
	visible := d.publish("Shop", manualCheckPlan())
	target := d.target(srvC)
	w := d.as("admin", "admin", "POST", "/api/recovery/drill-schedules", DrillScheduleInput{PlanID: hidden.ID, TargetID: target, EveryDays: 7, Enabled: false}, tenant.Platform)
	if w.Code != 200 {
		t.Fatalf("schedule: %d %s", w.Code, w.Body.String())
	}
	id := decode[map[string]string](t, w)["id"]
	d.hidden["server:"+srvB] = true
	w = d.as("dana", danaRole, "PUT", "/api/recovery/drill-schedules/"+id, DrillScheduleInput{PlanID: visible.ID, TargetID: target, EveryDays: 7, Enabled: false, Version: 1}, tenant.Platform)
	if w.Code != 404 {
		t.Fatalf("took over a schedule of a hidden plan: %d %s", w.Code, w.Body.String())
	}
}
