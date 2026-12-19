package recovery

import (
	"context"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
)

// fakeExecutor stands in for the code that does a step's work: it counts
// starts, answers what the test sets per step and records cancels and who
// it ran as. Nothing here is a live check of the real executors.
type fakeExecutor struct {
	mu       sync.Mutex
	starts   map[string]int
	results  map[string]Outcome // step ID -> what Poll answers next
	startOut map[string]Outcome // step ID -> what Start answers
	cancels  []string
	users    map[string]platform.User
	stuck    map[string]bool   // step ID -> its work cannot be stopped
	startErr map[string]error  // step ID -> what Start fails with
	works    map[string][]Work // step ID -> the work of each start
}

func newFakeExecutor() *fakeExecutor {
	return &fakeExecutor{starts: map[string]int{}, results: map[string]Outcome{}, startOut: map[string]Outcome{}, users: map[string]platform.User{}, stuck: map[string]bool{}, startErr: map[string]error{}, works: map[string][]Work{}}
}

func (e *fakeExecutor) Start(_ context.Context, w Work) (Outcome, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.starts[w.StepID]++
	e.users[w.StepID] = w.User
	e.works[w.StepID] = append(e.works[w.StepID], w)
	if err := e.startErr[w.StepID]; err != nil {
		return Outcome{}, err
	}
	if out, ok := e.startOut[w.StepID]; ok {
		return out, nil
	}
	return Outcome{State: stRunning, Ref: "ref-" + w.StepID, Link: "#Executions?job=" + w.StepID, Message: "queued"}, nil
}

func (e *fakeExecutor) Poll(_ context.Context, w Work, _ string) (Outcome, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if out, ok := e.results[w.StepID]; ok {
		return out, nil
	}
	return Outcome{State: stRunning}, nil
}

func (e *fakeExecutor) Cancel(_ context.Context, w Work, _ string) Stop {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.cancels = append(e.cancels, w.StepID)
	if e.stuck[w.StepID] {
		return Stop{Message: "the worker does not answer"}
	}
	return Stop{Stopped: true}
}

func (e *fakeExecutor) set(step, state, message string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.results[step] = Outcome{State: state, Message: message}
}

func (e *fakeExecutor) count(step string) int {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.starts[step]
}

// runFixture is a plan fixture with fake executors, a clock the test moves,
// people whose accounts it changes, and the notifications sent.
type runFixture struct {
	*planFixture
	ex      *fakeExecutor
	clock   time.Time
	users   map[string]platform.User
	stepUp  bool
	frozen  bool
	notices []Notice
}

func newRunFixture(t *testing.T) *runFixture {
	p := newPlanFixture(t)
	r := &runFixture{planFixture: p, ex: newFakeExecutor(), clock: time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC), stepUp: true,
		users: map[string]platform.User{"admin": {ID: "admin", Username: "admin", Role: "admin"}}}
	p.m.now = func() time.Time { return r.clock }
	p.m.Executors = map[string]Executor{StepAction: r.ex, StepRestore: r.ex, StepNotify: r.ex, StepCheck: r.ex}
	p.m.UserNow = func(_ context.Context, id string) (platform.User, bool) { u, ok := r.users[id]; return u, ok }
	p.m.StepUp = func(w http.ResponseWriter, _ *http.Request) bool {
		if !r.stepUp {
			platform.Error(w, 403, "Sign in again to continue")
		}
		return r.stepUp
	}
	p.m.Notify = func(_ context.Context, n Notice) { r.notices = append(r.notices, n) }
	p.m.Freeze = func(context.Context, platform.User, []string) (bool, string, error) {
		return r.frozen, "Year-end freeze", nil
	}
	p.m.OpenRunApproval = func(_ context.Context, q RunApprovalRequest) (string, error) {
		id := platform.ID()
		p.approvals[id] = "waiting"
		return id, nil
	}
	p.m.CancelRunApproval = func(context.Context, string) {}
	p.m.Snapshot = func(_ context.Context, _ platform.User, policy string) (string, string, error) {
		return "snap-" + policy, "Snapshot of " + policy, nil
	}
	p.items["backup-policy:"+policyFor(srvA)] = "Nightly"
	return r
}

// publish creates and publishes a plan as the administrator.
func (r *runFixture) publish(name string, d Definition) Plan {
	r.t.Helper()
	w := r.as("admin", "admin", "POST", "/api/recovery/plans", PlanInput{Name: name, Definition: &d}, tenant.Platform)
	if w.Code != 201 {
		r.t.Fatalf("create: %d %s", w.Code, w.Body.String())
	}
	plan := decode[Plan](r.t, w)
	if w := r.as("admin", "admin", "POST", "/api/recovery/plans/"+plan.ID+"/publish", PublishInput{Version: plan.Version}, tenant.Platform); w.Code != 200 {
		r.t.Fatalf("publish: %d %s", w.Code, w.Body.String())
	}
	return plan
}

func (r *runFixture) preview(who, role, planID string) RunPreview {
	r.t.Helper()
	return decode[RunPreview](r.t, r.as(who, role, "GET", "/api/recovery/plans/"+planID+"/run-preview", nil, tenant.Platform))
}

func (r *runFixture) start(who, role, planID string, in StartInput) (Run, int, string) {
	r.t.Helper()
	pv := r.preview(who, role, planID)
	if in.Version == 0 {
		in.Version, in.Hash = pv.Version, pv.Hash
	}
	if in.Snapshots == nil {
		in.Snapshots = map[string]string{}
		for _, c := range pv.Restores {
			in.Snapshots[c.StepID] = c.Snapshot
		}
	}
	if in.Reason == "" {
		in.Reason = "Data centre power loss"
	}
	w := r.as(who, role, "POST", "/api/recovery/plans/"+planID+"/runs", in, tenant.Platform)
	if w.Code >= 300 {
		return Run{}, w.Code, w.Body.String()
	}
	return decode[Run](r.t, w), w.Code, ""
}

func (r *runFixture) tick() {
	r.t.Helper()
	if err := r.m.Tick(r.ctx); err != nil {
		r.t.Fatal(err)
	}
}

func (r *runFixture) run(who, role, id string) Run {
	r.t.Helper()
	w := r.as(who, role, "GET", "/api/recovery/runs/"+id, nil, tenant.Platform)
	if w.Code != 200 {
		r.t.Fatalf("run: %d %s", w.Code, w.Body.String())
	}
	return decode[Run](r.t, w)
}

func stepState(run Run, id string) string {
	for _, s := range run.Steps {
		if s.StepID == id {
			return s.State
		}
	}
	return "missing"
}

func actionStep(id string, deps ...string) Step {
	return Step{ID: id, Type: StepAction, Title: "Run " + id, Item: actionID, DependsOn: deps}
}

// twoStages has a and b in parallel, then c after both.
func twoStages() Definition {
	return Definition{Stages: []Stage{
		{ID: "s1", Name: "Bring Up", Steps: []Step{actionStep("a"), actionStep("b")}},
		{ID: "s2", Name: "Check", Steps: []Step{actionStep("c")}},
	}}
}

func TestRunKeepsTheVersionItStartedWith(t *testing.T) {
	r := newRunFixture(t)
	plan := r.publish("Shop", twoStages())
	// A stale version or hash is refused.
	if _, code, _ := r.start("admin", "admin", plan.ID, StartInput{Version: 1, Hash: "x"}); code != 409 {
		t.Fatalf("stale hash: %d", code)
	}
	run, code, body := r.start("admin", "admin", plan.ID, StartInput{})
	if code != 201 {
		t.Fatalf("start: %d %s", code, body)
	}
	if run.State != runRunning || run.PlanVersion != 1 {
		t.Fatalf("run %+v", run.RunSummary)
	}
	// One active run per plan.
	if _, code, _ := r.start("admin", "admin", plan.ID, StartInput{}); code != 409 {
		t.Fatalf("a second run: %d", code)
	}
	r.tick()
	if r.ex.count("a") != 1 || r.ex.count("b") != 1 || r.ex.count("c") != 0 {
		t.Fatalf("parallel steps of stage one start, stage two waits: %v", r.ex.starts)
	}
	// A new published version and archiving the plan change nothing.
	d := twoStages()
	d.Stages[1].Steps[0].Title = "Something else"
	cur := decode[Plan](t, r.as("admin", "admin", "GET", "/api/recovery/plans/"+plan.ID, nil, tenant.Platform))
	w := r.as("admin", "admin", "PUT", "/api/recovery/plans/"+plan.ID, PlanUpdate{Name: "Shop", Definition: d, Version: cur.Version}, tenant.Platform)
	if w.Code != 200 {
		t.Fatalf("save: %d %s", w.Code, w.Body.String())
	}
	up := decode[Plan](t, w)
	if w := r.as("admin", "admin", "POST", "/api/recovery/plans/"+plan.ID+"/publish", PublishInput{Version: up.Version}, tenant.Platform); w.Code != 200 {
		t.Fatalf("publish 2: %d %s", w.Code, w.Body.String())
	}
	r.tick()
	r.ex.set("a", stSucceeded, "")
	r.ex.set("b", stSucceeded, "")
	r.tick()
	r.tick()
	r.ex.set("c", stSucceeded, "")
	r.tick()
	got := r.run("admin", "admin", run.ID)
	if got.State != runSucceeded || got.Next.Kind != "none" {
		t.Fatalf("finished run %s %+v %+v", got.State, got.Next, got.Steps)
	}
	for _, s := range got.Steps {
		if s.StepID == "c" && s.Title != "Run c" {
			t.Fatalf("the run took a newer version's step: %q", s.Title)
		}
	}
	// The record says who started it and every step.
	kinds := map[string]int{}
	for _, e := range got.Events {
		kinds[e.Kind]++
	}
	if kinds["run.started"] != 1 || kinds["step.started"] != 3 || kinds["step.succeeded"] != 3 || kinds["run.succeeded"] != 1 {
		t.Fatalf("events %v", kinds)
	}
	// A change to the record made in the database shows on the run.
	if _, err := r.db.Exec(r.ctx, `UPDATE recovery_run_events SET message='x' WHERE seq=2`); err != nil {
		t.Fatal(err)
	}
	if got := r.run("admin", "admin", run.ID); !strings.Contains(got.RecordProblem, "Event 2") {
		t.Fatalf("a changed record: %q", got.RecordProblem)
	}
	// Now a second run may start.
	if _, code, body := r.start("admin", "admin", plan.ID, StartInput{}); code != 201 {
		t.Fatalf("second run after the first ended: %d %s", code, body)
	}
}

func TestOnlyOneOfTwoStartsAtOnceWins(t *testing.T) {
	r := newRunFixture(t)
	plan := r.publish("Shop", twoStages())
	pv := r.preview("admin", "admin", plan.ID)
	codes := make(chan int, 2)
	var wg sync.WaitGroup
	for range 2 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			w := r.as("admin", "admin", "POST", "/api/recovery/plans/"+plan.ID+"/runs", StartInput{Version: pv.Version, Hash: pv.Hash, Reason: "Outage"}, tenant.Platform)
			codes <- w.Code
		}()
	}
	wg.Wait()
	close(codes)
	got := map[int]int{}
	for c := range codes {
		got[c]++
	}
	if got[201] != 1 || got[409] != 1 {
		t.Fatalf("codes %v", got)
	}
}

func TestAStepIsClaimedOnceAndOldClaimsWriteNothing(t *testing.T) {
	r := newRunFixture(t)
	plan := r.publish("Shop", twoStages())
	run, _, _ := r.start("admin", "admin", plan.ID, StartInput{})
	t0 := int64(tenant.Platform)
	fence, _, ok := r.m.claim(r.ctx, t0, run.ID, "a", modeForward)
	if !ok {
		t.Fatal("first claim")
	}
	if _, _, ok := r.m.claim(r.ctx, t0, run.ID, "a", modeForward); ok {
		t.Fatal("a step was claimed twice")
	}
	// Another Core took the step over: the old claim's result is dropped.
	if _, err := r.db.Exec(r.ctx, `UPDATE recovery_run_steps SET fence=fence+1 WHERE step_id='a'`); err != nil {
		t.Fatal(err)
	}
	row, _ := scanRunRow(r.db.QueryRow(r.ctx, `SELECT `+runRowColumns+` FROM recovery_runs WHERE id::text=$1`, run.ID))
	r.m.record(r.ctx, t0, row, actionStep("a"), fence, 1, Outcome{State: stSucceeded}, stStarting)
	if s := stepState(r.run("admin", "admin", run.ID), "a"); s != stStarting {
		t.Fatalf("an old claim wrote %s", s)
	}
	// Paused runs start nothing.
	r.as("admin", "admin", "POST", "/api/recovery/runs/"+run.ID+"/pause", RunAction{}, tenant.Platform)
	if _, _, ok := r.m.claim(r.ctx, t0, run.ID, "b", modeForward); ok {
		t.Fatal("a paused run started a step")
	}
}

func TestAStepInterruptedWhileStartingWaitsForADecision(t *testing.T) {
	r := newRunFixture(t)
	d := Definition{Stages: []Stage{{ID: "s1", Name: "One", Steps: []Step{actionStep("a"), {ID: "w", Type: StepWait, Title: "Settle", Minutes: 5}}}}}
	plan := r.publish("Shop", d)
	run, _, _ := r.start("admin", "admin", plan.ID, StartInput{})
	t0 := int64(tenant.Platform)
	// Core stops after claiming both steps, before recording anything.
	r.m.claim(r.ctx, t0, run.ID, "a", modeForward)
	r.m.claim(r.ctx, t0, run.ID, "w", modeForward)
	r.clock = r.clock.Add(leaseFor + time.Second)
	r.tick()
	got := r.run("admin", "admin", run.ID)
	if s := stepState(got, "a"); s != stDecision {
		t.Fatalf("an action interrupted while starting is %s, not left for a decision", s)
	}
	if r.ex.count("a") != 0 {
		t.Fatal("an interrupted action was started again blindly")
	}
	if s := stepState(got, "w"); s != stWaiting {
		t.Fatalf("a wait step is safe to repeat and should be waiting again: %s", s)
	}
	if got.Next.Kind != "decide" || got.Next.StepID != "a" {
		t.Fatalf("next %+v", got.Next)
	}
	// Run Again starts it once more.
	if w := r.as("admin", "admin", "POST", "/api/recovery/runs/"+run.ID+"/steps/a/decide", StepChoice{Decision: "again"}, tenant.Platform); w.Code != 200 {
		t.Fatalf("decide: %d %s", w.Code, w.Body.String())
	}
	r.tick()
	if r.ex.count("a") != 1 {
		t.Fatalf("starts %v", r.ex.starts)
	}
}

func TestRightsAreCheckedAgainAsEachStepStarts(t *testing.T) {
	r := newRunFixture(t)
	r.users["olga"] = platform.User{ID: "olga", Username: "olga", Role: "operator"}
	r.rights["olga"] = map[string]bool{RightRun: true}
	r.levels["olga"] = map[string]int{"action:" + actionID: 2}
	d := Definition{Stages: []Stage{{ID: "s1", Name: "One", Steps: []Step{actionStep("a"), actionStep("b", "a")}}}}
	plan := r.publish("Shop", d)
	run, code, body := r.start("olga", "operator+recovery.run", plan.ID, StartInput{})
	if code != 201 {
		t.Fatalf("start: %d %s", code, body)
	}
	// Made an administrator later: the run never runs with more than the
	// role it started with.
	r.users["olga"] = platform.User{ID: "olga", Username: "olga", Role: "admin"}
	r.tick()
	if u := r.ex.users["a"]; u.Role != "operator" {
		t.Fatalf("the step ran as %q", u.Role)
	}
	// The right is taken away: the next step does not start.
	r.users["olga"] = platform.User{ID: "olga", Username: "olga", Role: "operator"}
	r.rights["olga"] = map[string]bool{}
	r.ex.set("a", stSucceeded, "")
	r.tick()
	r.tick()
	got := r.run("admin", "admin", run.ID)
	if stepState(got, "b") != stFailed || r.ex.count("b") != 0 {
		t.Fatalf("b %s, starts %v", stepState(got, "b"), r.ex.starts)
	}
	if got.State != runAttention {
		t.Fatalf("run %s", got.State)
	}
	// Losing the use of the Action also stops a step.
	r.rights["olga"] = map[string]bool{RightRun: true}
	r.levels["olga"] = map[string]int{}
	if w := r.as("admin", "admin", "POST", "/api/recovery/runs/"+run.ID+"/steps/b/retry", StepChoice{}, tenant.Platform); w.Code != 200 {
		t.Fatalf("retry: %d %s", w.Code, w.Body.String())
	}
	r.tick()
	if got := r.run("admin", "admin", run.ID); stepState(got, "b") != stFailed || r.ex.count("b") != 0 {
		t.Fatalf("b ran without the use of its Action: %s", stepState(got, "b"))
	}
}

func TestRetriesTimeoutsAndConditions(t *testing.T) {
	r := newRunFixture(t)
	retry := actionStep("a")
	retry.Retries = 1
	slow := actionStep("slow")
	slow.TimeoutMinutes = 5
	onFail := actionStep("cleanup", "a")
	onFail.When = "failed"
	byVar := actionStep("site-b")
	byVar.When = "vars.site == b"
	d := Definition{Variables: []Variable{{Name: "site", Value: "a"}}, Stages: []Stage{{ID: "s1", Name: "One", Steps: []Step{retry, slow, onFail, byVar}}}}
	plan := r.publish("Shop", d)
	run, code, body := r.start("admin", "admin", plan.ID, StartInput{})
	if code != 201 {
		t.Fatalf("start %d %s", code, body)
	}
	r.tick()
	if r.ex.count("site-b") != 0 {
		t.Fatal("a step whose condition does not hold ran")
	}
	r.ex.set("a", stFailed, "connection refused")
	r.tick()
	got := r.run("admin", "admin", run.ID)
	if stepState(got, "a") != stPending {
		t.Fatalf("a with a retry left is %s", stepState(got, "a"))
	}
	r.clock = r.clock.Add(time.Minute)
	r.tick()
	if r.ex.count("a") != 2 {
		t.Fatalf("a tried %d times", r.ex.count("a"))
	}
	r.tick()
	got = r.run("admin", "admin", run.ID)
	if stepState(got, "a") != stFailed || stepState(got, "site-b") != stSkipped {
		t.Fatalf("a %s, site-b %s", stepState(got, "a"), stepState(got, "site-b"))
	}
	r.tick()
	if r.ex.count("cleanup") != 1 {
		t.Fatal("the step for failures did not run")
	}
	// The slow step times out: it is stopped and said to have maybe partly run.
	r.clock = r.clock.Add(6 * time.Minute)
	r.tick()
	got = r.run("admin", "admin", run.ID)
	if stepState(got, "slow") != stFailed || !strings.Contains(r.ex.cancels[0], "slow") {
		t.Fatalf("slow %s cancels %v", stepState(got, "slow"), r.ex.cancels)
	}
	for _, s := range got.Steps {
		if s.StepID == "slow" && !strings.Contains(s.Message, "may have partly run") {
			t.Fatalf("timeout message %q", s.Message)
		}
	}
}

func TestManualStepsPauseSkipAndAnHonestCancel(t *testing.T) {
	r := newRunFixture(t)
	r.users["bob"] = platform.User{ID: "bob", Username: "bob", Role: "operator"}
	r.users["alice"] = platform.User{ID: "alice", Username: "alice", Role: "viewer"}
	r.rights["bob"] = map[string]bool{RightRun: true}
	r.rights["alice"] = map[string]bool{RightView: true}
	r.levels["bob"] = map[string]int{"action:" + actionID: 2}
	r.levels["alice"] = map[string]int{"action:" + actionID: 1}
	d := Definition{Stages: []Stage{
		{ID: "s1", Name: "One", Owner: "alice", Steps: []Step{{ID: "m", Type: StepManual, Title: "Call the provider", Instructions: "Call them"}, actionStep("a")}},
		{ID: "s2", Name: "Two", Steps: []Step{actionStep("b"), actionStep("c", "b")}},
	}}
	plan := r.publish("Shop", d)
	run, _, _ := r.start("admin", "admin", plan.ID, StartInput{})
	r.tick()
	got := r.run("alice", "viewer+recovery.view", run.ID)
	if stepState(got, "m") != stWaiting || got.Steps[0].Owner != "alice" || !got.Steps[0].CanComplete {
		t.Fatalf("manual %+v", got.Steps[0])
	}
	if len(r.notices) == 0 || r.notices[len(r.notices)-1].Owner != "alice" || strings.Contains(r.notices[len(r.notices)-1].Title, "Call") {
		t.Fatalf("notices %+v", r.notices)
	}
	// Bob may run plans but is not the step's owner.
	if w := r.as("bob", "operator+recovery.run", "POST", "/api/recovery/runs/"+run.ID+"/steps/m/complete", StepChoice{Outcome: "done"}, tenant.Platform); w.Code != 403 {
		t.Fatalf("bob completed alice's step: %d", w.Code)
	}
	// Alice may complete it, not pause the run.
	if w := r.as("alice", "viewer+recovery.view", "POST", "/api/recovery/runs/"+run.ID+"/pause", RunAction{}, tenant.Platform); w.Code != 403 {
		t.Fatalf("alice paused: %d", w.Code)
	}
	if w := r.as("alice", "viewer+recovery.view", "POST", "/api/recovery/runs/"+run.ID+"/steps/m/complete", StepChoice{Outcome: "done", Note: "Done by phone"}, tenant.Platform); w.Code != 200 {
		t.Fatalf("complete: %d %s", w.Code, w.Body.String())
	}
	// Pause: no new step starts.
	r.as("bob", "operator+recovery.run", "POST", "/api/recovery/runs/"+run.ID+"/pause", RunAction{}, tenant.Platform)
	r.ex.set("a", stSucceeded, "")
	r.tick()
	if r.ex.count("b") != 0 {
		t.Fatal("a paused run started a step")
	}
	r.as("bob", "operator+recovery.run", "POST", "/api/recovery/runs/"+run.ID+"/resume", RunAction{}, tenant.Platform)
	r.tick()
	// Skipping needs a reason.
	if w := r.as("bob", "operator+recovery.run", "POST", "/api/recovery/runs/"+run.ID+"/steps/c/skip", StepChoice{}, tenant.Platform); w.Code != 400 {
		t.Fatalf("skip without reason: %d", w.Code)
	}
	if w := r.as("bob", "operator+recovery.run", "POST", "/api/recovery/runs/"+run.ID+"/steps/c/skip", StepChoice{Note: "Not needed at site B"}, tenant.Platform); w.Code != 200 {
		t.Fatalf("skip: %d %s", w.Code, w.Body.String())
	}
	// Cancel says what finished, what was stopped and what never started.
	w := r.as("bob", "operator+recovery.run", "POST", "/api/recovery/runs/"+run.ID+"/cancel", RunAction{Reason: "Power is back"}, tenant.Platform)
	if w.Code != 200 {
		t.Fatalf("cancel: %d %s", w.Code, w.Body.String())
	}
	rep := decode[CancelReport](t, w)
	if len(rep.Done) != 2 || len(rep.Stopped) != 1 || rep.Stopped[0].StepID != "b" || !strings.Contains(rep.Done[0].Note, "does not undo") {
		t.Fatalf("report %+v", rep)
	}
	if len(r.ex.cancels) != 1 || r.ex.cancels[0] != "b" {
		t.Fatalf("cancels %v", r.ex.cancels)
	}
	if got := r.run("admin", "admin", run.ID); got.State != runCancelled {
		t.Fatalf("state %s", got.State)
	}
}

func TestHiddenRunsLookMissing(t *testing.T) {
	r := newRunFixture(t)
	d := Definition{Stages: []Stage{{ID: "s1", Name: "One", Steps: []Step{
		{ID: "restore", Type: StepRestore, Title: "Restore alpha", Service: "server:" + srvA, Target: srvA, Backup: policyFor(srvA)}}}}}
	plan := r.publish("Shop", d)
	run, code, body := r.start("admin", "admin", plan.ID, StartInput{})
	if code != 201 {
		t.Fatalf("start %d %s", code, body)
	}
	r.rights["vic"] = map[string]bool{RightView: true, RightRun: true}
	if w := r.as("vic", "viewer+recovery.view", "GET", "/api/recovery/runs/"+run.ID, nil, tenant.Platform); w.Code != 404 {
		t.Fatalf("a hidden run: %d", w.Code)
	}
	if w := r.as("vic", "viewer+recovery.run", "POST", "/api/recovery/runs/"+run.ID+"/cancel", RunAction{Reason: "x"}, tenant.Platform); w.Code != 404 {
		t.Fatalf("cancelling a hidden run: %d", w.Code)
	}
	list := decode[struct{ Runs []RunSummary }](t, r.as("vic", "viewer+recovery.view", "GET", "/api/recovery/runs", nil, tenant.Platform))
	if len(list.Runs) != 0 {
		t.Fatal("a hidden run is listed")
	}
	if w := r.as("nobody", "viewer", "GET", "/api/recovery/runs", nil, tenant.Platform); w.Code != 403 {
		t.Fatalf("without a right: %d", w.Code)
	}
	if w := r.as("admin", "admin", "GET", "/api/recovery/runs/"+run.ID, nil, tenant.ID(2)); w.Code != 404 {
		t.Fatalf("another tenant: %d", w.Code)
	}
}

func TestDestructiveStepsNeedTypedConfirmationAndARecentSignIn(t *testing.T) {
	r := newRunFixture(t)
	d := Definition{Stages: []Stage{{ID: "s1", Name: "One", Steps: []Step{
		{ID: "restore", Type: StepRestore, Title: "Restore alpha", Service: "server:" + srvA, Target: srvA, Backup: policyFor(srvA), RestoreMode: RestoreReplace}}}}}
	plan := r.publish("Shop", d)
	pv := r.preview("admin", "admin", plan.ID)
	if pv.Confirm != "Shop" || len(pv.Destructive) != 1 || !strings.Contains(pv.Destructive[0].Replaces, "safety backup") {
		t.Fatalf("preview %+v", pv)
	}
	if _, code, _ := r.start("admin", "admin", plan.ID, StartInput{}); code != 400 {
		t.Fatalf("without confirmation: %d", code)
	}
	r.stepUp = false
	if _, code, _ := r.start("admin", "admin", plan.ID, StartInput{Confirm: "Shop"}); code != 403 {
		t.Fatalf("without a recent sign-in: %d", code)
	}
	r.stepUp = true
	// A Change Calendar freeze holds the run unless it is started with
	// break-glass.
	r.frozen = true
	if _, code, _ := r.start("admin", "admin", plan.ID, StartInput{Confirm: "Shop"}); code != 423 {
		t.Fatalf("during a freeze: %d", code)
	}
	run, code, body := r.start("admin", "admin", plan.ID, StartInput{Confirm: "Shop", BreakGlass: true})
	if code != 201 || !run.BreakGlass {
		t.Fatalf("break-glass: %d %s", code, body)
	}
	// Running a destructive step again needs its title typed back.
	r.tick()
	r.ex.set("restore", stFailed, "disk full")
	r.tick()
	if w := r.as("admin", "admin", "POST", "/api/recovery/runs/"+run.ID+"/steps/restore/retry", StepChoice{}, tenant.Platform); w.Code != 400 {
		t.Fatalf("retry without confirmation: %d", w.Code)
	}
	if w := r.as("admin", "admin", "POST", "/api/recovery/runs/"+run.ID+"/steps/restore/retry", StepChoice{Confirm: "Restore alpha"}, tenant.Platform); w.Code != 200 {
		t.Fatalf("retry: %d %s", w.Code, w.Body.String())
	}
}

func TestAnEditionRunsOnlyTheStepTypesItHas(t *testing.T) {
	r := newRunFixture(t)
	plan := r.publish("Shop", twoStages())
	delete(r.m.Executors, StepAction)
	pv := r.preview("admin", "admin", plan.ID)
	if len(pv.Problems) == 0 || !strings.Contains(strings.Join(pv.Problems, " "), "cannot run action steps") {
		t.Fatalf("problems %v", pv.Problems)
	}
	if _, code, body := r.start("admin", "admin", plan.ID, StartInput{}); code != 400 || !strings.Contains(body, "cannot run action") {
		t.Fatalf("start %d %s", code, body)
	}
}

func TestRunRecordsHoldNoSecrets(t *testing.T) {
	r := newRunFixture(t)
	plan := r.publish("Shop", twoStages())
	if _, code, _ := r.start("admin", "admin", plan.ID, StartInput{Reason: "Use ghp_0123456789abcdef0123456789abcdef0123 to log in"}); code != 400 {
		t.Fatalf("a secret in the reason: %d", code)
	}
	run, _, _ := r.start("admin", "admin", plan.ID, StartInput{})
	r.tick()
	r.ex.set("a", stFailed, "login failed with token ghp_0123456789abcdef0123456789abcdef0123")
	r.tick()
	got := r.run("admin", "admin", run.ID)
	for _, e := range got.Events {
		if strings.Contains(e.Message, "ghp_0123456789") {
			t.Fatalf("a secret reached the record: %q", e.Message)
		}
	}
	for _, s := range got.Steps {
		if strings.Contains(s.Message, "ghp_0123456789") {
			t.Fatalf("a secret reached a step: %q", s.Message)
		}
	}
}

func TestRollbackRunsTheRollbackStages(t *testing.T) {
	r := newRunFixture(t)
	d := Definition{Stages: []Stage{
		{ID: "s1", Name: "Fail Over", Steps: []Step{actionStep("a")}},
		{ID: "rb", Name: "Fail Back", Rollback: true, Steps: []Step{actionStep("undo")}},
	}}
	plan := r.publish("Shop", d)
	run, _, _ := r.start("admin", "admin", plan.ID, StartInput{})
	r.tick()
	if r.ex.count("undo") != 0 {
		t.Fatal("a rollback step ran with the plan")
	}
	r.ex.set("a", stFailed, "broken")
	r.tick()
	got := r.run("admin", "admin", run.ID)
	if got.State != runAttention || !got.HasRollback {
		t.Fatalf("state %s", got.State)
	}
	r.stepUp = false
	if w := r.as("admin", "admin", "POST", "/api/recovery/runs/"+run.ID+"/rollback", RunAction{}, tenant.Platform); w.Code != 403 {
		t.Fatalf("rollback without a recent sign-in: %d", w.Code)
	}
	r.stepUp = true
	if w := r.as("admin", "admin", "POST", "/api/recovery/runs/"+run.ID+"/rollback", RunAction{Reason: "Back to site A"}, tenant.Platform); w.Code != 200 {
		t.Fatalf("rollback: %d %s", w.Code, w.Body.String())
	}
	r.tick()
	r.ex.set("undo", stSucceeded, "")
	r.tick()
	if got := r.run("admin", "admin", run.ID); got.State != runRolledBack {
		t.Fatalf("state %s %+v", got.State, got.Steps)
	}
}

func TestRunApprovalComesFromSomeoneElse(t *testing.T) {
	r := newRunFixture(t)
	s := defaultSettings()
	s.RunApproval = true
	if w := r.as("admin", "admin", "PUT", "/api/recovery/settings", s, tenant.Platform); w.Code != 200 {
		t.Fatal(w.Body.String())
	}
	plan := r.publish("Shop", twoStages())
	run, code, body := r.start("admin", "admin", plan.ID, StartInput{})
	if code != 202 || run.State != runApproval {
		t.Fatalf("start %d %s %s", code, run.State, body)
	}
	r.tick()
	if r.ex.count("a") != 0 {
		t.Fatal("a run waiting for its Approval started a step")
	}
	if ok, _ := r.m.PermitRunApproval(tenant.With(r.ctx, tenant.Platform), run.ID, platform.User{ID: "admin", Username: "admin", Role: "admin"}); ok {
		t.Fatal("the person who started the run approves it")
	}
	r.approvals[run.ApprovalID] = "approved"
	r.tick()
	r.tick()
	if r.ex.count("a") != 1 {
		t.Fatalf("approved run: %v", r.ex.starts)
	}
}

func TestScheduleStopsLaterStagesAfterAFailure(t *testing.T) {
	d := twoStages()
	rows := map[string]*stepRow{"a": {StepID: "a", State: stFailed}, "b": {StepID: "b", State: stSucceeded}, "c": {StepID: "c", State: stPending}}
	if starts, _ := schedule(d, rows, nil, false, time.Now()); len(starts) != 0 {
		t.Fatalf("a failed stage let %v start", starts)
	}
	if outcome(d, rows, false, time.Now()) != "blocked" {
		t.Fatal("a failed required step does not block")
	}
	d.Stages[0].Steps[0].Optional = true
	if starts, _ := schedule(d, rows, nil, false, time.Now()); len(starts) != 1 || starts[0] != "c" {
		t.Fatalf("an optional failure blocked: %v", starts)
	}
}
