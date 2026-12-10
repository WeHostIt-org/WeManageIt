package vulnerabilities

import "testing"

func TestRunStatus(t *testing.T) {
	step := func(action, status string, findings []string, resolved ...string) StepResult {
		s := StepResult{Action: action, Status: status, Resolved: resolved}
		for _, id := range findings {
			s.Findings = append(s.Findings, PlanFinding{ID: id})
		}
		return s
	}
	for _, c := range []struct {
		name               string
		steps              []StepResult
		status             string
		targeted, verified int
		needsYou           int
	}{
		{"every finding verified", []StepResult{step("update-image", "succeeded", []string{"a", "b"}, "a", "b"), step("no-fix", "skipped", []string{"c"})}, "succeeded", 2, 2, 0},
		{"some verified, none failed", []StepResult{step("update-image", "succeeded", []string{"a"}, "a"), step("upgrade-packages", "manual", []string{"b"})}, "partial", 2, 1, 1},
		{"some verified, some failed", []StepResult{step("update-image", "succeeded", []string{"a"}, "a"), step("update-image", "rolled-back", []string{"b"})}, "partial", 2, 1, 0},
		{"failed, nothing done", []StepResult{step("update-image", "failed", []string{"a"}), step("update-image", "stopped", []string{"b"})}, "failed", 2, 0, 0},
		{"failed with a merge request", []StepResult{step("update-image", "proposed", []string{"a"}), step("update-image", "stale", []string{"b"})}, "partial", 2, 0, 1},
		{"all left to a person", []StepResult{step("update-image", "manual", []string{"a"}), step("rebuild-image", "manual", []string{"b"})}, "no-change", 2, 0, 2},
		{"already up to date", []StepResult{step("update-image", "unchanged", []string{"a"}), step("upgrade-packages", "unchanged", []string{"b"})}, "no-change", 2, 0, 0},
		{"merge requests waiting", []StepResult{step("use-fixed-image", "proposed", []string{"a"})}, "no-change", 1, 0, 1},
		{"not in use and excluded", []StepResult{step("update-image", "skipped", []string{"a"}), step("update-image", "excluded", []string{"b"})}, "no-change", 1, 0, 0},
		{"nothing to run", []StepResult{step("no-fix", "skipped", []string{"a"})}, "no-change", 0, 0, 0},
		{"a manual step that verified some", []StepResult{step("update-image", "manual", []string{"a", "b"}, "a")}, "partial", 2, 1, 1},
		{"one finding in two steps", []StepResult{step("update-image", "succeeded", []string{"a"}, "a"), step("rebuild-image", "unchanged", []string{"a"})}, "succeeded", 1, 1, 0},
	} {
		s := summarizeRun(c.steps)
		if got := runStatus(s); got != c.status || s.Targeted != c.targeted || s.Verified != c.verified || s.NeedsYou != c.needsYou {
			t.Errorf("%s: %s %+v", c.name, got, s)
		}
	}
	if runLabel("no-change") != "No Change" || runLabel("succeeded") != "Succeeded" {
		t.Fatal("labels")
	}
}
