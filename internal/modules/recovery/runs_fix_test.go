package recovery

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
)

// Tests for the fixes found in review of recovery runs. Each fails without
// its fix.

func gatePlan() Definition {
	return Definition{Stages: []Stage{
		{ID: "s1", Name: "One", Steps: []Step{actionStep("a")}},
		{ID: "s2", Name: "Two", Steps: []Step{
			{ID: "gate", Type: StepApproval, Title: "Approve the restore", Instructions: "Check it"},
			actionStep("x", "gate"),
		}},
	}}
}

func (r *runFixture) post(who, role, path string, body any) (int, string) {
	r.t.Helper()
	w := r.as(who, role, "POST", path, body, tenant.Platform)
	return w.Code, w.Body.String()
}

func (r *runFixture) message(run Run, id string) string {
	for _, s := range run.Steps {
		if s.StepID == id {
			return s.Message
		}
	}
	return ""
}

func (r *runFixture) step(run Run, id string) RunStep {
	for _, s := range run.Steps {
		if s.StepID == id {
			return s
		}
	}
	r.t.Fatalf("no step %s", id)
	return RunStep{}
}

// 1. An approval step is a gate: the starter never passes it, and nobody
// passes it without the approval right, a recent sign-in and a reason.
func TestApprovalStepsCannotBePassedByTheStarter(t *testing.T) {
	r := newRunFixture(t)
	r.m.Executors[StepApproval] = r.ex
	r.users["ann"] = platform.User{ID: "ann", Username: "ann", Role: "admin"}
	r.users["bob"] = platform.User{ID: "bob", Username: "bob", Role: "operator"}
	r.rights["bob"] = map[string]bool{RightRun: true}
	r.levels["bob"] = map[string]int{"action:" + actionID: 2}
	plan := r.publish("Shop", gatePlan())
	run, code, body := r.start("admin", "admin", plan.ID, StartInput{})
	if code != 201 {
		t.Fatalf("start %d %s", code, body)
	}
	r.tick()
	path := "/api/recovery/runs/" + run.ID + "/steps/gate/skip"
	if code, _ := r.post("admin", "admin", path, StepChoice{Note: "no time"}); code != 403 {
		t.Fatalf("the starter skipped the approval step: %d", code)
	}
	if code, _ := r.post("bob", "operator+recovery.run", path, StepChoice{Note: "no time"}); code != 403 {
		t.Fatalf("someone without the approval right skipped it: %d", code)
	}
	r.stepUp = false
	if code, _ := r.post("ann", "admin", path, StepChoice{Note: "Approved by phone"}); code != 403 {
		t.Fatalf("passed without a recent sign-in: %d", code)
	}
	r.stepUp = true
	r.ex.set("a", stSucceeded, "")
	r.tick()
	r.tick()
	if r.ex.count("x") != 0 {
		t.Fatal("the gated step ran before its Approval")
	}
	// A rejected Approval fails the step; retrying asks for a new one.
	r.ex.set("gate", stFailed, "Rejected by ann; retry the step to ask for a new Approval")
	r.tick()
	if code, body := r.post("admin", "admin", "/api/recovery/runs/"+run.ID+"/steps/gate/retry", StepChoice{}); code != 200 {
		t.Fatalf("retry %d %s", code, body)
	}
	r.ex.set("gate", stRunning, "")
	r.tick()
	if r.ex.count("gate") != 2 || r.ex.works["gate"][1].Attempt != 2 {
		t.Fatalf("a retried approval step did not ask again: %d", r.ex.count("gate"))
	}
	if code, body := r.post("ann", "admin", "/api/recovery/runs/"+run.ID+"/steps/gate/skip", StepChoice{Note: "Approved by phone"}); code != 409 {
		// It is waiting for its Approval now, so it is not skipped.
		t.Fatalf("skip while asking %d %s", code, body)
	}
	// Someone else with the right, signed in again and with a reason, may.
	r.ex.set("gate", stFailed, "Rejected")
	r.tick()
	if code, body := r.post("ann", "admin", "/api/recovery/runs/"+run.ID+"/steps/gate/skip", StepChoice{Note: "Approved by phone"}); code != 200 {
		t.Fatalf("an approver skip %d %s", code, body)
	}
}

// 2. A restore restores the backup chosen and shown when the run started,
// for every attempt.
func TestARetriedRestoreRestoresTheBackupChosenAtStart(t *testing.T) {
	r := newRunFixture(t)
	snap := "snap-1"
	r.m.Snapshot = func(context.Context, platform.User, string) (string, string, error) {
		return snap, "Snapshot " + snap, nil
	}
	d := Definition{Stages: []Stage{{ID: "s1", Name: "One", Steps: []Step{
		{ID: "restore", Type: StepRestore, Title: "Restore alpha", Service: "server:" + srvA, Target: srvA, Backup: policyFor(srvA), RestoreMode: RestoreReplace}}}}}
	plan := r.publish("Shop", d)
	pv := r.preview("admin", "admin", plan.ID)
	if len(pv.Restores) != 1 || pv.Restores[0].Snapshot != "snap-1" || !strings.Contains(pv.Destructive[0].Replaces, "Snapshot snap-1") {
		t.Fatalf("preview %+v", pv)
	}
	if _, code, _ := r.start("admin", "admin", plan.ID, StartInput{Confirm: "Shop", Snapshots: map[string]string{"restore": "snap-0"}}); code != 409 {
		t.Fatalf("a start for another backup than the one shown: %d", code)
	}
	run, code, body := r.start("admin", "admin", plan.ID, StartInput{Confirm: "Shop"})
	if code != 201 {
		t.Fatalf("start %d %s", code, body)
	}
	// The safety backup made a newer snapshot meanwhile.
	snap = "snap-safety"
	r.tick()
	r.ex.set("restore", stFailed, "disk full")
	r.tick()
	if code, body := r.post("admin", "admin", "/api/recovery/runs/"+run.ID+"/steps/restore/retry", StepChoice{Confirm: "Restore alpha"}); code != 200 {
		t.Fatalf("retry %d %s", code, body)
	}
	r.ex.set("restore", stRunning, "")
	r.tick()
	works := r.ex.works["restore"]
	if len(works) != 2 || works[0].Snapshot != "snap-1" || works[1].Snapshot != "snap-1" {
		t.Fatalf("restored %+v", works)
	}
	if s := r.step(r.run("admin", "admin", run.ID), "restore"); s.Snapshot != "Snapshot snap-1" {
		t.Fatalf("the run shows %q", s.Snapshot)
	}
}

// 3. A retry looks again at the steps skipped because of the failure, and
// a run only succeeds when every step succeeded or was skipped on purpose.
func TestARetryLooksAgainAtStepsSkippedForTheFailure(t *testing.T) {
	r := newRunFixture(t)
	d := Definition{Stages: []Stage{{ID: "s1", Name: "One", Steps: []Step{actionStep("a"), actionStep("b", "a"), actionStep("c", "b")}}}}
	plan := r.publish("Shop", d)
	run, _, _ := r.start("admin", "admin", plan.ID, StartInput{})
	r.tick()
	r.ex.set("a", stFailed, "boom")
	r.tick()
	r.tick()
	got := r.run("admin", "admin", run.ID)
	if stepState(got, "b") != stSkipped || stepState(got, "c") != stSkipped || r.ex.count("c") != 0 {
		t.Fatalf("b %s c %s starts %v", stepState(got, "b"), stepState(got, "c"), r.ex.starts)
	}
	if code, body := r.post("admin", "admin", "/api/recovery/runs/"+run.ID+"/steps/a/retry", StepChoice{}); code != 200 {
		t.Fatalf("retry %d %s", code, body)
	}
	r.ex.set("a", stSucceeded, "")
	r.ex.set("b", stSucceeded, "")
	for i := 0; i < 6; i++ {
		r.tick()
	}
	if r.ex.count("b") != 1 || r.ex.count("c") != 1 {
		t.Fatalf("starts after the retry %v", r.ex.starts)
	}
	if got := r.run("admin", "admin", run.ID); got.State == runSucceeded {
		t.Fatal("the run succeeded while c is still running")
	}
	r.ex.set("c", stSucceeded, "")
	r.tick()
	if got := r.run("admin", "admin", run.ID); got.State != runSucceeded {
		t.Fatalf("state %s", got.State)
	}
}

func TestARunWithStepsSkippedByFailureDoesNotSucceed(t *testing.T) {
	r := newRunFixture(t)
	a := actionStep("a")
	a.Optional = true
	a.Service = "server:" + srvA
	b := actionStep("b", "a")
	b.Service = "server:" + srvA
	d := Definition{Stages: []Stage{{ID: "s1", Name: "One", Steps: []Step{a, b}}}}
	plan := r.publish("Shop", d)
	run, _, _ := r.start("admin", "admin", plan.ID, StartInput{})
	r.tick()
	r.ex.set("a", stFailed, "boom")
	r.tick()
	r.tick()
	got := r.run("admin", "admin", run.ID)
	if got.State != runSkipped || got.Next.Kind == "" {
		t.Fatalf("state %s next %+v", got.State, got.Next)
	}
	if r.step(got, "b").SkipBy != skipEngine {
		t.Fatalf("skip by %q", r.step(got, "b").SkipBy)
	}
	for _, s := range got.Measured.Services {
		if s.Seconds != nil {
			t.Fatalf("a service counts as back through skipped steps: %+v", s)
		}
	}
	// A person's skip on purpose still counts.
	r2 := newRunFixture(t)
	plan2 := r2.publish("Shop", twoStages())
	run2, _, _ := r2.start("admin", "admin", plan2.ID, StartInput{})
	if code, body := r2.post("admin", "admin", "/api/recovery/runs/"+run2.ID+"/steps/c/skip", StepChoice{Note: "Not needed"}); code != 200 {
		t.Fatalf("skip %d %s", code, body)
	}
	r2.tick()
	r2.ex.set("a", stSucceeded, "")
	r2.ex.set("b", stSucceeded, "")
	r2.tick()
	r2.tick()
	if got := r2.run("admin", "admin", run2.ID); got.State != runSucceeded {
		t.Fatalf("state %s", got.State)
	}
}

// 4. Work that starts while the run is cancelled is stopped, and the run
// says it may have started.
func TestWorkThatStartsDuringACancelIsStopped(t *testing.T) {
	for _, stuck := range []bool{false, true} {
		r := newRunFixture(t)
		r.ex.stuck["a"] = stuck
		plan := r.publish("Shop", twoStages())
		run, _, _ := r.start("admin", "admin", plan.ID, StartInput{})
		t0 := int64(tenant.Platform)
		fence, attempt, ok := r.m.claim(r.ctx, t0, run.ID, "a", modeForward)
		if !ok {
			t.Fatal("claim")
		}
		code, body := r.post("admin", "admin", "/api/recovery/runs/"+run.ID+"/cancel", RunAction{Reason: "stop"})
		if code != 200 || !strings.Contains(body, "may have started") {
			t.Fatalf("cancel %d %s", code, body)
		}
		row, _ := scanRunRow(r.db.QueryRow(r.ctx, `SELECT `+runRowColumns+` FROM recovery_runs WHERE id::text=$1`, run.ID))
		r.m.record(r.ctx, t0, row, actionStep("a"), fence, attempt, Outcome{State: stRunning, Ref: "job:123"}, stStarting)
		if !slices.Contains(r.ex.cancels, "a") {
			t.Fatal("work that started during the cancel was not asked to stop")
		}
		got := r.run("admin", "admin", run.ID)
		s := r.step(got, "a")
		if s.State != stCancelled || !strings.Contains(s.Message, "May have started") || s.StillRunning != stuck {
			t.Fatalf("stuck=%v: %+v", stuck, s)
		}
		// A claim taken before the cancel starts nothing afterwards.
		if _, _, ok := r.m.claim(r.ctx, t0, run.ID, "b", modeForward); ok {
			t.Fatal("a cancelled run claimed a step")
		}
	}
}

type contExecutor struct {
	*fakeExecutor
	conts int
}

func (c *contExecutor) Continue(_ context.Context, w Work, _ string) (Outcome, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.conts++
	c.results[w.StepID] = Outcome{State: stRunning}
	return Outcome{State: stRunning, Ref: "restore-job", Message: "Restoring over the original"}, nil
}

// 5. The restore after the safety backup is a new start: the run's state,
// the runner and the claim are checked again, and a unique key keeps it
// from starting twice.
func TestTheNextPartOfAStepIsANewStart(t *testing.T) {
	setup := func() (*runFixture, *contExecutor, Run) {
		r := newRunFixture(t)
		c := &contExecutor{fakeExecutor: r.ex}
		r.m.Executors[StepAction] = c
		plan := r.publish("Shop", Definition{Stages: []Stage{{ID: "s1", Name: "One", Steps: []Step{actionStep("a")}}}})
		run, _, _ := r.start("admin", "admin", plan.ID, StartInput{})
		r.tick()
		r.ex.mu.Lock()
		r.ex.results["a"] = Outcome{State: stContinue, Ref: "queue"}
		r.ex.mu.Unlock()
		return r, c, run
	}
	// Paused: nothing starts until it is resumed, then once.
	r, c, run := setup()
	r.post("admin", "admin", "/api/recovery/runs/"+run.ID+"/pause", RunAction{})
	r.tick()
	if c.conts != 0 {
		t.Fatal("the next part started in a paused run")
	}
	r.post("admin", "admin", "/api/recovery/runs/"+run.ID+"/resume", RunAction{})
	r.tick()
	r.tick()
	if c.conts != 1 || stepState(r.run("admin", "admin", run.ID), "a") != stRunning {
		t.Fatalf("continues %d", c.conts)
	}
	// Core stopped after taking the start's key: a person decides.
	r, c, run = setup()
	if _, err := r.db.Exec(r.ctx, `INSERT INTO recovery_run_starts(tenant_id,run_id,step_id,attempt,phase,ref,at) VALUES($1,$2::uuid,'a',1,'continue','queue',now())`, int64(tenant.Platform), run.ID); err != nil {
		t.Fatal(err)
	}
	r.tick()
	if c.conts != 0 || stepState(r.run("admin", "admin", run.ID), "a") != stDecision {
		t.Fatalf("continues %d state %s", c.conts, stepState(r.run("admin", "admin", run.ID), "a"))
	}
	// The runner lost their account: it does not start.
	r, c, run = setup()
	r.users["admin2"] = r.users["admin"]
	delete(r.users, "admin")
	r.tick()
	if c.conts != 0 || stepState(r.run("admin2", "admin", run.ID), "a") != stFailed {
		t.Fatalf("continues %d", c.conts)
	}
}

// 6. Timeouts and ends really stop the work and say when they could not;
// nothing else starts beside work that still runs.
func TestTimeoutsStopTheWorkAndNothingStartsBesideIt(t *testing.T) {
	r := newRunFixture(t)
	slow := actionStep("slow")
	slow.TimeoutMinutes = 5
	plan := r.publish("Shop", Definition{Stages: []Stage{
		{ID: "s1", Name: "One", Steps: []Step{slow}},
		{ID: "rb", Name: "Undo", Rollback: true, Steps: []Step{actionStep("undo")}},
	}})
	r.ex.stuck["slow"] = true
	run, _, _ := r.start("admin", "admin", plan.ID, StartInput{})
	r.tick()
	r.clock = r.clock.Add(6 * time.Minute)
	r.tick()
	got := r.run("admin", "admin", run.ID)
	s := r.step(got, "slow")
	if s.State != stFailed || !s.StillRunning || !strings.Contains(s.Message, "could not be stopped") {
		t.Fatalf("%+v", s)
	}
	if code, _ := r.post("admin", "admin", "/api/recovery/runs/"+run.ID+"/steps/slow/retry", StepChoice{}); code != 409 {
		t.Fatalf("retried beside work that still runs: %d", code)
	}
	if code, _ := r.post("admin", "admin", "/api/recovery/runs/"+run.ID+"/rollback", RunAction{Reason: "undo"}); code != 409 {
		t.Fatalf("rolled back beside work that still runs: %d", code)
	}
	if got.Next.Kind != "retry" {
		t.Fatalf("next %+v", got.Next)
	}
	// The work ends: the run stops tracking it, and the rollback may start.
	r.ex.set("slow", stFailed, "killed")
	r.tick()
	if r.step(r.run("admin", "admin", run.ID), "slow").StillRunning {
		t.Fatal("ended work is still tracked")
	}
	if code, body := r.post("admin", "admin", "/api/recovery/runs/"+run.ID+"/rollback", RunAction{Reason: "undo"}); code != 200 {
		t.Fatalf("rollback %d %s", code, body)
	}
}

// 6 and 7. A rollback never runs beside forward work, it is stored on the
// run, and pause and resume keep it; a run that ends stops every step.
func TestRollbackModeIsStoredAndWaitsForForwardWork(t *testing.T) {
	r := newRunFixture(t)
	d := Definition{Stages: []Stage{
		{ID: "s1", Name: "One", Steps: []Step{actionStep("a"), actionStep("b")}},
		{ID: "rb", Name: "Undo", Rollback: true, Steps: []Step{actionStep("r")}},
	}}
	plan := r.publish("Shop", d)
	run, _, _ := r.start("admin", "admin", plan.ID, StartInput{})
	r.tick()
	r.ex.set("a", stFailed, "boom")
	r.tick()
	if code, _ := r.post("admin", "admin", "/api/recovery/runs/"+run.ID+"/rollback", RunAction{Reason: "undo"}); code != 409 {
		t.Fatalf("a rollback started while b still runs: %d", code)
	}
	r.ex.set("b", stSucceeded, "")
	r.tick()
	if code, body := r.post("admin", "admin", "/api/recovery/runs/"+run.ID+"/rollback", RunAction{Reason: "undo"}); code != 200 {
		t.Fatalf("rollback %d %s", code, body)
	}
	r.post("admin", "admin", "/api/recovery/runs/"+run.ID+"/pause", RunAction{})
	r.post("admin", "admin", "/api/recovery/runs/"+run.ID+"/resume", RunAction{})
	got := r.run("admin", "admin", run.ID)
	if got.Mode != modeRollback || got.State != runRunning {
		t.Fatalf("mode %s state %s", got.Mode, got.State)
	}
	r.tick()
	if r.ex.count("r") != 1 {
		t.Fatalf("starts %v", r.ex.starts)
	}
	// The run ends for another reason (its copy no longer matches): the
	// rollback step that runs is asked to stop.
	if _, err := r.db.Exec(r.ctx, `UPDATE recovery_runs SET definition=jsonb_set(definition,'{stages,0,name}','"Changed"') WHERE id::text=$1`, run.ID); err != nil {
		t.Fatal(err)
	}
	r.tick()
	got = r.run("admin", "admin", run.ID)
	if got.State != runFailed || stepState(got, "r") != stCancelled || !slices.Contains(r.ex.cancels, "r") {
		t.Fatalf("state %s r %s cancels %v", got.State, stepState(got, "r"), r.ex.cancels)
	}
}

// 8. Approvals name nothing from the plan.
func TestApprovalTextsNameNothingFromThePlan(t *testing.T) {
	r := newRunFixture(t)
	var asked []RunApprovalRequest
	r.m.OpenRunApproval = func(_ context.Context, q RunApprovalRequest) (string, error) {
		asked = append(asked, q)
		id := platform.ID()
		r.approvals[id] = "waiting"
		return id, nil
	}
	s := defaultSettings()
	s.RunApproval = true
	r.as("admin", "admin", "PUT", "/api/recovery/settings", s, tenant.Platform)
	plan := r.publish("Secret Shop", twoStages())
	if _, code, body := r.start("admin", "admin", plan.ID, StartInput{Reason: "Payroll outage"}); code != 202 {
		t.Fatalf("start %d %s", code, body)
	}
	texts := RunApprovalTitle + StepApprovalTitle + ApprovalDescription("x")
	if len(asked) != 1 || strings.Contains(texts, "Secret") || strings.Contains(texts, "Payroll") {
		t.Fatalf("approval texts %q", texts)
	}
}

// 9 and 15. Expired and unknown Approval states end the step or the run;
// a run that waits without an Approval asks again.
func TestExpiredAndUnknownApprovalsEndTheStep(t *testing.T) {
	for state, want := range map[string]string{"waiting": stRunning, "approved": stSucceeded, "rejected": stFailed, "cancelled": stFailed, "expired": stFailed, "": stFailed, "archived": stFailed} {
		if got := ApprovalOutcome(state, "ann").State; got != want {
			t.Errorf("%q: %s, want %s", state, got, want)
		}
	}
	r := newRunFixture(t)
	fail := true
	r.m.OpenRunApproval = func(_ context.Context, q RunApprovalRequest) (string, error) {
		if fail {
			return "", errors.New("approvals down")
		}
		id := platform.ID()
		r.approvals[id] = "waiting"
		return id, nil
	}
	s := defaultSettings()
	s.RunApproval = true
	r.as("admin", "admin", "PUT", "/api/recovery/settings", s, tenant.Platform)
	plan := r.publish("Shop", twoStages())
	run, code, body := r.start("admin", "admin", plan.ID, StartInput{})
	if code != 202 {
		t.Fatalf("start %d %s", code, body)
	}
	fail = false
	r.tick()
	got := r.run("admin", "admin", run.ID)
	if got.State != runApproval || got.ApprovalID == "" {
		t.Fatalf("a run waiting without an Approval: %s %q", got.State, got.ApprovalID)
	}
	r.approvals[got.ApprovalID] = "expired"
	r.tick()
	if got := r.run("admin", "admin", run.ID); got.State != runRejected || !strings.Contains(got.Outcome, "expired") {
		t.Fatalf("state %s %q", got.State, got.Outcome)
	}
}

// 10. Published versions are signed and run records carry keyed hashes:
// the schema has no functions, triggers or identity columns (Core's
// database snapshots refuse them), so a change made in the database is
// found when the version runs or the run is read, not refused by the
// database.
func TestPublishedVersionsAndEventsShowChanges(t *testing.T) {
	r := newRunFixture(t)
	var n int
	if err := r.db.QueryRow(r.ctx, `SELECT (SELECT count(*) FROM pg_trigger g JOIN pg_class c ON c.oid=g.tgrelid WHERE NOT g.tgisinternal AND c.relnamespace=current_schema()::regnamespace AND c.relname LIKE 'recovery\_%')
 +(SELECT count(*) FROM pg_proc p WHERE p.pronamespace=current_schema()::regnamespace AND p.proname LIKE 'recovery\_%')
 +(SELECT count(*) FROM information_schema.columns WHERE table_schema=current_schema() AND table_name LIKE 'recovery\_%' AND (is_identity='YES' OR is_generated='ALWAYS'))`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("Recovery's schema holds %d triggers, functions, identity or generated columns (%v)", n, err)
	}
	plan := r.publish("Shop", twoStages())
	run, _, _ := r.start("admin", "admin", plan.ID, StartInput{})
	if got := r.run("admin", "admin", run.ID); got.RecordProblem != "" || len(got.Events) == 0 {
		t.Fatalf("a run as Core wrote it: %q %d", got.RecordProblem, len(got.Events))
	}
	// An event changed, then one removed, in the database.
	if _, err := r.db.Exec(r.ctx, `UPDATE recovery_run_events SET message='Nothing happened' WHERE seq=1`); err != nil {
		t.Fatal(err)
	}
	if got := r.run("admin", "admin", run.ID); !strings.Contains(got.RecordProblem, "Event 1 of the run's record was changed") {
		t.Fatalf("a changed event: %q", got.RecordProblem)
	}
	if _, err := r.db.Exec(r.ctx, `DELETE FROM recovery_run_events WHERE seq=1`); err != nil {
		t.Fatal(err)
	}
	if got := r.run("admin", "admin", run.ID); !strings.Contains(got.RecordProblem, "missing") {
		t.Fatalf("a removed event: %q", got.RecordProblem)
	}
	// A published version changed in the database no longer matches its
	// signature, so it cannot run, and the run that started from it stops.
	if _, err := r.db.Exec(r.ctx, `UPDATE recovery_plan_versions SET definition=jsonb_set(definition,'{stages,1,steps,0,title}','"Tampered"')`); err != nil {
		t.Fatal(err)
	}
	if _, code, body := r.start("admin", "admin", plan.ID, StartInput{}); code != 409 || !strings.Contains(body, "changed in the database") {
		t.Fatalf("a changed version: %d %s", code, body)
	}
	r.tick()
	if got := r.run("admin", "admin", run.ID); got.State != runFailed {
		t.Fatalf("state %s", got.State)
	}
}

// 11. A check with nothing to check fails.
func TestACheckWithNothingToCheckFails(t *testing.T) {
	r := newRunFixture(t)
	// Plans refuse a check with nothing to check; a service whose Server
	// is gone by the time the step runs still reaches the engine.
	plan := r.publish("Shop", Definition{Stages: []Stage{{ID: "s1", Name: "One", Steps: []Step{{ID: "chk", Type: StepCheck, Title: "Check", Target: srvA}}}}})
	run, code, body := r.start("admin", "admin", plan.ID, StartInput{})
	if code != 201 {
		t.Fatalf("start %d %s", code, body)
	}
	row, _ := scanRunRow(r.db.QueryRow(r.ctx, `SELECT `+runRowColumns+` FROM recovery_runs WHERE id::text=$1`, run.ID))
	r.m.begin(r.ctx, int64(tenant.Platform), row, Step{ID: "chk", Type: StepCheck, Title: "Check"}, "")
	r.tick()
	got := r.run("admin", "admin", run.ID)
	if stepState(got, "chk") != stFailed || r.ex.count("chk") != 0 || got.State == runSucceeded {
		t.Fatalf("check %s run %s", stepState(got, "chk"), got.State)
	}
}

// 12. A start error that does not show the work did not begin goes to a
// person.
func TestUnclearStartErrorsGoToADecision(t *testing.T) {
	r := newRunFixture(t)
	r.ex.startErr["a"] = errors.New("connection reset")
	r.ex.startErr["b"] = NotStarted(errors.New("the Action is disabled"))
	plan := r.publish("Shop", twoStages())
	run, _, _ := r.start("admin", "admin", plan.ID, StartInput{})
	r.tick()
	got := r.run("admin", "admin", run.ID)
	if stepState(got, "a") != stDecision || stepState(got, "b") != stFailed {
		t.Fatalf("a %s b %s", stepState(got, "a"), stepState(got, "b"))
	}
}

// 13. Rights: break-glass needs the approval right too; a named owner's
// manual step is skipped only by them, an approver or an administrator;
// the active-run limit names no count.
func TestBreakGlassOwnersAndCounts(t *testing.T) {
	r := newRunFixture(t)
	r.users["olga"] = platform.User{ID: "olga", Username: "olga", Role: "operator"}
	r.rights["olga"] = map[string]bool{RightRun: true, RightBreakGlass: true}
	r.levels["olga"] = map[string]int{"action:" + actionID: 2}
	r.frozen = true
	plan := r.publish("Shop", twoStages())
	if _, code, _ := r.start("olga", "operator+recovery.run", plan.ID, StartInput{BreakGlass: true}); code != 403 {
		t.Fatalf("break-glass without the approval right: %d", code)
	}
	r.rights["olga"][RightApprove] = true
	if _, code, body := r.start("olga", "operator+recovery.run", plan.ID, StartInput{BreakGlass: true}); code != 201 {
		t.Fatalf("break-glass %d %s", code, body)
	}
	r.frozen = false
	s := defaultSettings()
	s.MaxActiveRuns = 1
	r.as("admin", "admin", "PUT", "/api/recovery/settings", s, tenant.Platform)
	plan2 := r.publish("Other", twoStages())
	if _, code, body := r.start("admin", "admin", plan2.ID, StartInput{}); code != 409 || strings.ContainsAny(body, "0123456789") {
		t.Fatalf("limit %d %s", code, body)
	}

	r2 := newRunFixture(t)
	r2.users["bob"] = platform.User{ID: "bob", Username: "bob", Role: "operator"}
	r2.rights["bob"] = map[string]bool{RightRun: true}
	r2.levels["bob"] = map[string]int{"action:" + actionID: 2}
	plan3 := r2.publish("Shop", Definition{Stages: []Stage{{ID: "s1", Name: "One", Owner: "alice", Steps: []Step{{ID: "m", Type: StepManual, Title: "Call", Instructions: "Call the provider"}}}}})
	run, _, _ := r2.start("admin", "admin", plan3.ID, StartInput{})
	if code, _ := r2.post("bob", "operator+recovery.run", "/api/recovery/runs/"+run.ID+"/steps/m/skip", StepChoice{Note: "skip"}); code != 403 {
		t.Fatalf("bob skipped alice's step: %d", code)
	}
	if code, body := r2.post("admin", "admin", "/api/recovery/runs/"+run.ID+"/steps/m/skip", StepChoice{Note: "skip"}); code != 200 {
		t.Fatalf("admin %d %s", code, body)
	}
}

func TestHiddenRunsAreLeftOutOfPages(t *testing.T) {
	r := newRunFixture(t)
	r.rights["vic"] = map[string]bool{RightView: true}
	hidden := Definition{Stages: []Stage{{ID: "s1", Name: "One", Steps: []Step{
		{ID: "restore", Type: StepRestore, Title: "Restore alpha", Service: "server:" + srvA, Target: srvA, Backup: policyFor(srvA)}}}}}
	open := r.publish("Open", Definition{Stages: []Stage{{ID: "s1", Name: "One", Steps: []Step{{ID: "w", Type: StepWait, Title: "Wait", Minutes: 1}}}}})
	closed := r.publish("Closed", hidden)
	s := defaultSettings()
	s.MaxActiveRuns = 50
	r.as("admin", "admin", "PUT", "/api/recovery/settings", s, tenant.Platform)
	seen, _, _ := r.start("admin", "admin", open.ID, StartInput{})
	r.clock = r.clock.Add(time.Second)
	if _, code, body := r.start("admin", "admin", closed.ID, StartInput{}); code != 201 {
		t.Fatalf("start %d %s", code, body)
	}
	// One run per page: the hidden newest run does not take the page.
	list := decode[struct {
		Runs []RunSummary
		Next string
	}](t, r.as("vic", "viewer+recovery.view", "GET", "/api/recovery/runs?limit=1", nil, tenant.Platform))
	if len(list.Runs) != 1 || list.Runs[0].ID != seen.ID || list.Next != "" {
		t.Fatalf("page %+v", list)
	}
}

// 14. One engine pass reads the runner once per run.
func TestAPassReadsTheRunnerOnce(t *testing.T) {
	r := newRunFixture(t)
	calls := 0
	users := r.m.UserNow
	r.m.UserNow = func(ctx context.Context, id string) (platform.User, bool) {
		calls++
		return users(ctx, id)
	}
	d := Definition{Stages: []Stage{{ID: "s1", Name: "One", Steps: []Step{actionStep("a"), actionStep("b"), actionStep("c")}}}}
	plan := r.publish("Shop", d)
	r.start("admin", "admin", plan.ID, StartInput{})
	calls = 0
	r.tick()
	if r.ex.count("c") != 1 || calls != 1 {
		t.Fatalf("starts %v, runner read %d times", r.ex.starts, calls)
	}
}

// 16. The next action fits the run's mode.
func TestTheNextActionFitsTheMode(t *testing.T) {
	d := Definition{Stages: []Stage{
		{ID: "s1", Name: "One", Steps: []Step{actionStep("a")}},
		{ID: "rb", Name: "Undo", Rollback: true, Steps: []Step{actionStep("r")}},
	}}
	rows := map[string]*stepRow{"a": {StepID: "a", State: stFailed}, "r": {StepID: "r", Rollback: true, State: stFailed}}
	if n := nextAction(runAttention, modeRollback, d, rows, true); n.StepID != "r" || !strings.Contains(n.Text, "Rollback step") {
		t.Fatalf("rollback next %+v", n)
	}
	if n := nextAction(runPaused, modeRollback, d, rows, true); !strings.Contains(n.Text, "rollback") {
		t.Fatalf("paused rollback %+v", n)
	}
	if n := nextAction(runSkipped, modeForward, d, map[string]*stepRow{"a": {StepID: "a", State: stSkipped, SkipBy: skipEngine}, "r": {StepID: "r", Rollback: true, State: stPending}}, true); n.Kind != "rollback" {
		t.Fatalf("finished with skipped steps %+v", n)
	}
}
