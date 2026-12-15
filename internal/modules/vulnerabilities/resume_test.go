package vulnerabilities

import (
	"slices"
	"testing"
	"time"
)

// TestResumeSteps checks how a run Core stopped goes on: only steps not
// started run; a step Core stopped in the middle of does not pass the
// canary, so the next step runs alone; failures recorded count towards the
// limit; and recorded steps that are not the plan's stop the run going on.
func TestResumeSteps(t *testing.T) {
	items := []PlanItem{{Action: "upgrade-packages", Target: "web-01"}, {Action: "upgrade-packages", Target: "web-02"}, {Action: "upgrade-packages", Target: "web-03"}}
	steps := func(statuses ...string) []StepResult {
		out := []StepResult{}
		for i, s := range statuses {
			out = append(out, StepResult{Index: i, Action: items[i].Action, Target: items[i].Target, Status: s})
		}
		return out
	}
	order := []int{0, 1, 2}
	cases := []struct {
		name     string
		steps    []StepResult
		left     []int
		failures int
		passed   bool
	}{
		{"canary interrupted", steps("running", "pending", "pending"), []int{1, 2}, 0, false},
		{"canary marked interrupted", steps("interrupted", "pending", "pending"), []int{1, 2}, 0, false},
		{"canary passed", steps("succeeded", "running", "pending"), []int{2}, 0, true},
		{"canary restart needed", steps("restart-needed", "pending", "pending"), []int{1, 2}, 0, true},
		{"canary changed but not verified", steps("unverified", "pending", "pending"), []int{1, 2}, 0, true},
		{"canary failed", steps("failed", "pending", "pending"), []int{1, 2}, 1, true},
		{"nothing changed yet", steps("unchanged", "manual", "pending"), []int{2}, 0, false},
	}
	for _, c := range cases {
		left, failures, passed, ok := resumeSteps(items, c.steps, order)
		if !ok || !slices.Equal(left, c.left) || failures != c.failures || passed != c.passed {
			t.Errorf("%s: left %v failures %d passed %v ok %v", c.name, left, failures, passed, ok)
		}
	}
	// Steps of another plan: another count, or another target at an index.
	if _, _, _, ok := resumeSteps(items, steps("succeeded", "pending"), order); ok {
		t.Error("resumed with fewer recorded steps than the plan has")
	}
	other := steps("succeeded", "pending", "pending")
	other[1].Target = "db-01"
	if _, _, _, ok := resumeSteps(items, other, order); ok {
		t.Error("resumed with a recorded step for another target")
	}
}

// TestResumeLate checks that a run goes on by itself only shortly after
// its last recorded activity.
func TestResumeLate(t *testing.T) {
	now := time.Date(2026, 12, 12, 10, 0, 0, 0, time.UTC)
	at := func(d time.Duration) *time.Time { x := now.Add(-d); return &x }
	if resumeLate(at(time.Hour), nil, now) {
		t.Error("a run started an hour ago is late")
	}
	if !resumeLate(at(10*time.Hour), nil, now) {
		t.Error("a run started ten hours ago with nothing recorded since is not late")
	}
	if resumeLate(at(10*time.Hour), []StepResult{{StartedAt: at(9 * time.Hour), FinishedAt: at(30 * time.Minute)}}, now) {
		t.Error("a step finished half an hour ago does not count")
	}
	if !resumeLate(nil, nil, now) {
		t.Error("a run with no recorded time is not late")
	}
}
