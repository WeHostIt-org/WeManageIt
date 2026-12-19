package recovery

import (
	"strings"
	"testing"
	"time"
)

// TestWorkWithAnUnknownOutcomeWaitsForAPerson checks that a step whose work
// ended without an outcome (its Server dropped, so the agent's outcome is
// unknown, or Core restarted under it) is not tried again on its own even
// with retries left: a person decides, since it may have done its work.
// A plain failure is still tried again.
func TestWorkWithAnUnknownOutcomeWaitsForAPerson(t *testing.T) {
	r := newRunFixture(t)
	a, b := actionStep("a"), actionStep("b")
	a.Retries, b.Retries = 2, 2
	plan := r.publish("Shop", Definition{Stages: []Stage{{ID: "s1", Name: "One", Steps: []Step{a, b}}}})
	run, code, body := r.start("admin", "admin", plan.ID, StartInput{})
	if code != 201 {
		t.Fatalf("start: %d %s", code, body)
	}
	r.tick()
	r.ex.set("a", StUnknown, "The server went offline during the operation. Its outcome is unknown")
	r.ex.set("b", stFailed, "exit status 1")
	r.tick()
	got := r.run("admin", "admin", run.ID)
	for _, s := range got.Steps {
		switch s.StepID {
		case "a":
			if s.State != stDecision || !strings.Contains(s.Message, "without an outcome") || !strings.Contains(s.Message, "Mark Done") {
				t.Fatalf("unknown outcome: %s %q", s.State, s.Message)
			}
		case "b":
			if s.State != stPending || !strings.Contains(s.Message, "trying again") {
				t.Fatalf("plain failure: %s %q", s.State, s.Message)
			}
		}
	}
	r.clock = r.clock.Add(time.Hour)
	r.tick()
	if n := r.ex.count("a"); n != 1 {
		t.Fatalf("work with an unknown outcome started again on its own: %d starts", n)
	}
}

// TestExecutionWorkWithoutATimeoutIsBounded checks that work started
// without a timeout of its own is stopped and failed after workGiveUp, so
// a step never waits on lost work forever.
func TestExecutionWorkWithoutATimeoutIsBounded(t *testing.T) {
	r := newRunFixture(t)
	plan := r.publish("Shop", Definition{Stages: []Stage{{ID: "s1", Name: "One", Steps: []Step{actionStep("a")}}}})
	run, _, _ := r.start("admin", "admin", plan.ID, StartInput{})
	r.tick()
	r.clock = r.clock.Add(workGiveUp - time.Minute)
	r.tick()
	if s := stepState(r.run("admin", "admin", run.ID), "a"); s != stRunning {
		t.Fatalf("before the bound: %s", s)
	}
	r.clock = r.clock.Add(2 * time.Minute)
	r.tick()
	got := r.run("admin", "admin", run.ID)
	for _, s := range got.Steps {
		if s.StepID == "a" && (s.State != stFailed || !strings.Contains(s.Message, "24 hours")) {
			t.Fatalf("after the bound: %s %q", s.State, s.Message)
		}
	}
	if len(r.ex.cancels) != 1 {
		t.Fatalf("the work was not asked to stop: %v", r.ex.cancels)
	}
}

// TestADrillStepWithAnUnknownOutcomeFails checks that in a drill, whose
// work only touches its drill target, an unknown outcome fails the step as
// interrupted, so it may run again, rather than waiting for a decision.
func TestADrillStepWithAnUnknownOutcomeFails(t *testing.T) {
	d := newDrillFixture(t)
	plan := d.publish("Shop", drillPlan())
	run, code, msg := d.drill("admin", "admin", plan.ID, d.target(srvC))
	if code != 201 {
		t.Fatalf("drill: %d %s", code, msg)
	}
	d.tick()
	d.dex.set("restore", StUnknown, "The restore test was interrupted: the drill target's agent stopped answering")
	d.tick()
	for _, s := range d.run("admin", "admin", run.ID).Steps {
		if s.StepID == "restore" && (s.State == stDecision || !strings.Contains(s.Message, "Interrupted")) {
			t.Fatalf("drill restore: %s %q", s.State, s.Message)
		}
	}
}
