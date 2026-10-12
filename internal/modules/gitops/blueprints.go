package gitops

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"wemanageit/internal/modules/pangolin"
)

// planBlueprint compares a declared Pangolin blueprint with what this sync
// last applied and with Pangolin now. Resources another configuration
// owner manages block the plan; drift from Git is applied again.
func (m *Module) planBlueprint(ctx context.Context, st *state, b BlueprintResource) (Step, error) {
	if m.Pangolin == nil {
		return Step{}, errors.New("Pangolin is unavailable")
	}
	content := b.Blueprint
	if b.File != "" {
		read, err := st.workspace.trees[""].Read(b.File)
		if err != nil {
			return Step{}, fmt.Errorf("pangolin_blueprint %q: %s", b.Name, err)
		}
		content = read
	}
	blueprint, err := pangolin.ParseBlueprint(content)
	if err != nil {
		return Step{}, fmt.Errorf("pangolin_blueprint %q: %s", b.Name, err)
	}
	owner := "blueprint:" + st.sync.Name + "/" + b.Name
	plan, err := m.Pangolin.PlanBlueprint(ctx, b.Connection, owner, blueprint)
	if err != nil {
		return Step{}, fmt.Errorf("pangolin_blueprint %q: %s", b.Name, err)
	}
	if len(plan.Conflicts) > 0 {
		return Step{}, fmt.Errorf("pangolin_blueprint %q: %s", b.Name, strings.Join(plan.Conflicts, "; "))
	}
	canonical, _ := json.MarshalIndent(blueprint, "", "  ")
	text := string(canonical) + "\n"
	step := Step{Kind: "pangolin_blueprint", Name: b.Name, Environment: b.Connection, key: plan.ConnectionID + "/" + b.Name, Desired: digest(text), state: text,
		connID: plan.ConnectionID, owner: owner, blueprint: blueprint}
	o, owned := st.owned["pangolin_blueprint|"+step.key]
	switch {
	case !owned:
		step.Action = "create"
		step.Diff = lineDiff("", text)
	case o.Digest == step.Desired && len(plan.Drift) == 0:
		step.Action = "unchanged"
		step.Current = o.Digest
	default:
		step.Action = "update"
		step.Current = o.Digest
		if o.Digest != step.Desired {
			step.Diff = lineDiff(o.State, text)
		}
	}
	for _, key := range plan.Creates {
		step.Notes = append(step.Notes, "Creates "+key+" in Pangolin.")
	}
	for _, d := range plan.Drift {
		step.Notes = append(step.Notes, "Drift: "+d+"; applying restores Git.")
	}
	step.Notes = append(step.Notes, "Pangolin does not delete resources a blueprint no longer declares; remove those in Pangolin.")
	return step, nil
}
