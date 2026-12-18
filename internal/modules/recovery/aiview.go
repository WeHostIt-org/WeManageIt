package recovery

import (
	"context"
	"maps"
	"slices"
	"strings"

	"wemanageit/internal/platform"
)

// AI clients and the assistant read plans and runs, but never where
// production traffic is switched to: the records a cutover or maintenance
// step changes, their values and the variables those values use are left
// out of everything they read, and the text Recovery wrote about those
// steps is replaced by neutral words (docs/RECOVERY.md#cutover).

func isAI(ctx context.Context) bool {
	_, ai := platform.AIPrincipalFrom(ctx)
	return ai
}

// forAI is a definition without its switching values, for an AI principal;
// for anyone else it is the definition as it is.
func forAI(ctx context.Context, d Definition) Definition {
	if !isAI(ctx) {
		return d
	}
	return withoutCutoverValues(d)
}

// withoutCutoverValues copies a definition with the records of its cutover
// and maintenance steps, their on or off, and the variables their values
// use, taken out.
func withoutCutoverValues(d Definition) Definition {
	used := map[string]bool{}
	out := d
	out.Stages = slices.Clone(d.Stages)
	for i := range out.Stages {
		out.Stages[i].Steps = slices.Clone(out.Stages[i].Steps)
		for j := range out.Stages[i].Steps {
			s := &out.Stages[i].Steps[j]
			if !s.Cutover() {
				continue
			}
			for _, rec := range s.Records {
				for _, m := range varUse.FindAllStringSubmatch(rec.To, -1) {
					used[m[1]] = true
				}
			}
			s.Records, s.Maintenance = nil, ""
		}
	}
	if len(used) == 0 {
		return out
	}
	out.Variables = slices.Clone(d.Variables)
	for i := range out.Variables {
		if used[out.Variables[i].Name] {
			out.Variables[i].Value = ""
		}
	}
	out.Environments = slices.Clone(d.Environments)
	for i := range out.Environments {
		vals := maps.Clone(out.Environments[i].Values)
		for k := range vals {
			if used[k] {
				vals[k] = ""
			}
		}
		out.Environments[i].Values = vals
	}
	return out
}

// planForAI takes the switching values out of a plan's draft and waiting
// version for an AI principal.
func planForAI(ctx context.Context, p *Plan) {
	if !isAI(ctx) {
		return
	}
	p.Draft = withoutCutoverValues(p.Draft)
	if p.Pending != nil {
		pend := *p.Pending
		pend.Definition = withoutCutoverValues(pend.Definition)
		p.Pending = &pend
	}
}

// cutoverStepWords is what an AI principal reads for the message of a
// cutover or maintenance step: its state, never the records.
func cutoverStepWords(state string) string {
	switch state {
	case stSucceeded:
		return "The step switched what it changes."
	case stFailed:
		return "The step did not finish switching."
	case stPending, "":
		return ""
	}
	return "The step is " + strings.ReplaceAll(state, "_", " ") + "."
}

// cutoverEventWords is what an AI principal reads for an event about a
// cutover or maintenance step.
func cutoverEventWords(kind string) string {
	switch kind {
	case kindCutoverSaved:
		return "Saved the values this step changes."
	}
	return "An event of a step that switches traffic (" + kind + ")."
}
