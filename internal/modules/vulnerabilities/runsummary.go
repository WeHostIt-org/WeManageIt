package vulnerabilities

import (
	"slices"
	"strings"
)

// RunSummary is what a remediation run achieved, from its steps: the
// findings of the steps it ran (Targeted, excluded steps and steps with
// nothing to run left out), how many of those a step verified as no longer
// reported (Verified), how many steps ended with each status (Outcomes),
// how many failed (failed, rolled-back, rollback-failed or stale), and how
// many wait on a person (NeedsYou): steps left to do by hand, merge
// requests waiting to be merged, servers waiting for a restart (Restart),
// steps stopped in the middle (Interrupted: Core stopped, or the step
// stalled), to be checked, and steps whose rescan could not read what they
// changed (Unverified).
// WaitingRestart, WaitingUpstream and NoFix count the findings that wait
// for a server's restart, for a fixed image or package to be published,
// and that have no fixed version at all; NoFixTargets groups the last by
// what they are in. It is worked out from the steps, so runs stored before
// it existed have one too.
type RunSummary struct {
	Targeted        int            `json:"targeted"`
	Verified        int            `json:"verified"`
	Outcomes        map[string]int `json:"outcomes"`
	Failed          int            `json:"failed"`
	Manual          int            `json:"manual"`
	Proposed        int            `json:"proposed"`
	Restart         int            `json:"restart"`
	Interrupted     int            `json:"interrupted"`
	Unverified      int            `json:"unverified"`
	NeedsYou        int            `json:"needsYou"`
	WaitingRestart  int            `json:"waitingRestart"`
	WaitingUpstream int            `json:"waitingUpstream"`
	NoFix           int            `json:"noFix"`
	NoFixTargets    []RunTarget    `json:"noFixTargets"`
}

// RunTarget is an image or server whose findings have no fixed version, with
// the servers it is on and how many findings. Step is another step of the
// run for the same target, under which it is shown so the target is listed
// once; -1 when it has none. Steps are the run's steps it stands for.
type RunTarget struct {
	Target      string `json:"target"`
	Environment string `json:"environment"`
	Findings    int    `json:"findings"`
	Step        int    `json:"step"`
	Steps       []int  `json:"steps"`
}

// failedStep reports whether a step status counts towards the failure
// limit.
func failedStep(status string) bool {
	return slices.Contains([]string{"failed", "rolled-back", "rollback-failed", "stale"}, status)
}

// placesNames are the names of the servers a plan item is planned for.
func placesNames(item PlanItem) string {
	names := []string{}
	for _, p := range item.Places {
		if p.Environment != "" && !slices.Contains(names, p.Environment) {
			names = append(names, p.Environment)
		}
	}
	return strings.Join(names, ", ")
}

// summarizeRun works out a run's summary from its steps.
func summarizeRun(steps []StepResult) RunSummary {
	s := RunSummary{Outcomes: map[string]int{}, NoFixTargets: []RunTarget{}}
	targeted, verified := map[string]bool{}, map[string]bool{}
	restart, upstream, nofix := map[string]bool{}, map[string]bool{}, map[string]bool{}
	for _, step := range steps {
		s.Outcomes[step.Status]++
		switch {
		case failedStep(step.Status):
			s.Failed++
		case step.Status == "manual":
			s.Manual++
		case step.Status == "proposed":
			s.Proposed++
		case step.Status == "restart-needed":
			s.Restart++
		case step.Status == "interrupted":
			s.Interrupted++
		case step.Status == "unverified":
			s.Unverified++
		}
		for _, id := range step.Resolved {
			verified[id] = true
		}
		for _, id := range step.Pending {
			restart[id] = true
		}
		switch step.Status {
		case "waiting-upstream":
			for _, f := range step.Findings {
				if !slices.Contains(step.Resolved, f.ID) {
					upstream[f.ID] = true
				}
			}
		case "no-fix":
			ids := map[string]bool{}
			for _, f := range step.Findings {
				nofix[f.ID], ids[f.ID] = true, true
			}
			i := slices.IndexFunc(s.NoFixTargets, func(t RunTarget) bool { return t.Target == step.Target })
			if i < 0 {
				s.NoFixTargets = append(s.NoFixTargets, RunTarget{Target: step.Target, Step: -1, Steps: []int{}})
				i = len(s.NoFixTargets) - 1
			}
			t := &s.NoFixTargets[i]
			t.Findings += len(ids)
			t.Steps = append(t.Steps, step.Index)
			for _, env := range strings.Split(step.Environment, ", ") {
				if env != "" && !slices.Contains(strings.Split(t.Environment, ", "), env) {
					t.Environment = strings.TrimPrefix(t.Environment+", "+env, ", ")
				}
			}
		}
		// Steps with nothing to run (no fix, mitigated, waiting upstream)
		// and excluded steps were not the run's to fix.
		if step.Status == "excluded" || (!slices.Contains(executable, step.Action) && step.Procedure == "") {
			continue
		}
		for _, f := range step.Findings {
			targeted[f.ID] = true
		}
	}
	// A target that another step of the run lists is shown under it, once.
	for i := range s.NoFixTargets {
		t := &s.NoFixTargets[i]
		for _, step := range steps {
			if step.Target == t.Target && step.Status != "no-fix" {
				t.Step = step.Index
				break
			}
		}
	}
	for id := range verified {
		if targeted[id] {
			s.Verified++
		}
		delete(restart, id)
		delete(upstream, id)
	}
	s.Targeted = len(targeted)
	s.WaitingRestart, s.WaitingUpstream, s.NoFix = len(restart), len(upstream), len(nofix)
	s.NeedsYou = s.Manual + s.Proposed + s.Restart + s.Interrupted + s.Unverified
	return s
}

// runStatus is a finished run's status, from what happened: failed when
// steps failed or rolled back and none did anything (partial when others
// did); otherwise needs-you when a step waits on a person (by hand, a merge
// request, a restart, or a step to check after Core stopped during it);
// succeeded when every finding it targeted was verified; waiting-upstream
// when findings wait for a fixed image or package to be published; partial
// when some were verified; no-fix when it had nothing to run but findings
// without a fixed version; no-change otherwise (excluded, not in use).
func runStatus(s RunSummary) string {
	did := s.Verified > 0 || s.Outcomes["succeeded"] > 0 || s.Proposed > 0
	switch {
	case s.Failed > 0 && did:
		return "partial"
	case s.Failed > 0:
		return "failed"
	case s.NeedsYou > 0:
		return "needs-you"
	case s.Targeted > 0 && s.Verified >= s.Targeted:
		return "succeeded"
	case s.WaitingUpstream > 0:
		return "waiting-upstream"
	case s.Verified > 0:
		return "partial"
	case s.Targeted == 0 && s.NoFix > 0:
		return "no-fix"
	default:
		return "no-change"
	}
}

// runLabel names a run status in text.
func runLabel(status string) string {
	switch status {
	case "succeeded":
		return "Done"
	case "no-change":
		return "No Change"
	case "needs-you":
		return "Needs You"
	case "waiting-upstream":
		return "Waiting on Upstream"
	case "no-fix":
		return "No Fix Yet"
	case "partial":
		return "Partial"
	}
	if status == "" {
		return status
	}
	return strings.ToUpper(status[:1]) + status[1:]
}
