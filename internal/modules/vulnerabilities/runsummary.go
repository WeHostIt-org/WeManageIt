package vulnerabilities

import "slices"

// RunSummary is what a remediation run achieved, from its steps: the
// findings of the steps it ran (Targeted, excluded steps and steps with
// nothing to run left out), how many of those a step verified as no longer
// reported (Verified), how many steps ended with each status (Outcomes),
// how many failed (failed, rolled-back, rollback-failed or stale), and how
// many wait on a person (NeedsYou): steps left to do by hand and merge
// requests waiting to be merged. It is worked out from the steps, so runs
// stored before it existed have one too.
type RunSummary struct {
	Targeted int            `json:"targeted"`
	Verified int            `json:"verified"`
	Outcomes map[string]int `json:"outcomes"`
	Failed   int            `json:"failed"`
	Manual   int            `json:"manual"`
	Proposed int            `json:"proposed"`
	NeedsYou int            `json:"needsYou"`
}

// failedStep reports whether a step status counts towards the failure
// limit.
func failedStep(status string) bool {
	return slices.Contains([]string{"failed", "rolled-back", "rollback-failed", "stale"}, status)
}

// summarizeRun works out a run's summary from its steps.
func summarizeRun(steps []StepResult) RunSummary {
	s := RunSummary{Outcomes: map[string]int{}}
	targeted, verified := map[string]bool{}, map[string]bool{}
	for _, step := range steps {
		s.Outcomes[step.Status]++
		switch {
		case failedStep(step.Status):
			s.Failed++
		case step.Status == "manual":
			s.Manual++
		case step.Status == "proposed":
			s.Proposed++
		}
		for _, id := range step.Resolved {
			verified[id] = true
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
	for id := range verified {
		if targeted[id] {
			s.Verified++
		}
	}
	s.Targeted = len(targeted)
	s.NeedsYou = s.Manual + s.Proposed
	return s
}

// runStatus is a finished run's status: succeeded only when every finding
// it targeted was verified; partial when some were, or when some steps
// failed and others did something; no-change when no step failed and
// nothing was verified (steps left to a person, merge requests waiting,
// images already up to date); failed when steps failed and none did
// anything.
func runStatus(s RunSummary) string {
	did := s.Verified > 0 || s.Outcomes["succeeded"] > 0 || s.Proposed > 0
	switch {
	case s.Failed > 0 && did:
		return "partial"
	case s.Failed > 0:
		return "failed"
	case s.Targeted > 0 && s.Verified >= s.Targeted:
		return "succeeded"
	case s.Verified > 0:
		return "partial"
	default:
		return "no-change"
	}
}
