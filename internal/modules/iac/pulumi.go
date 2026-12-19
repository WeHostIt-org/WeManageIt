package iac

import (
	"encoding/json"
	"errors"
	"io"
	"strings"
)

// pulumiPreview is what Core reads of `pulumi preview --json`: its steps.
// Secret values are already "[secret]" in it (Core never asks for
// --show-secrets).
type pulumiPreview struct {
	Steps []struct {
		Op       string          `json:"op"`
		URN      string          `json:"urn"`
		Provider string          `json:"provider"`
		OldState *pulumiResource `json:"oldState"`
		NewState *pulumiResource `json:"newState"`
	} `json:"steps"`
}

type pulumiResource struct {
	Type   string          `json:"type"`
	Inputs json.RawMessage `json:"inputs"`
}

// parsePulumiPreview turns a Pulumi preview into a Diff like a plan's:
// each step a resource change (its URN as the address), its inputs before
// and after, masked and bounded the same way. The stack resource itself
// and steps that change nothing are left out; a replacement counts once.
func parsePulumiPreview(r io.Reader, secrets []string) (Diff, error) {
	var p pulumiPreview
	dec := json.NewDecoder(io.LimitReader(r, maxPlanJSON))
	if err := dec.Decode(&p); err != nil {
		return Diff{}, errors.New("The Pulumi preview is not valid JSON")
	}
	secrets = usable(maskForms(secrets))
	d := Diff{Changes: []ResourceChange{}, Outputs: []OutputChange{}}
	size := 0
	for _, s := range p.Steps {
		var action string
		var actions []string
		importing := false
		switch s.Op {
		case "create":
			action, actions = "create", []string{"create"}
			d.Summary.Add++
		case "update":
			action, actions = "update", []string{"update"}
			d.Summary.Change++
		case "delete":
			action, actions = "delete", []string{"delete"}
			d.Summary.Destroy++
		case "replace":
			action, actions = "replace", []string{"delete", "create"}
			d.Summary.Add++
			d.Summary.Destroy++
		case "import", "import-replacement":
			action, actions, importing = "no-op", []string{"no-op"}, true
			d.Summary.Import++
		case "read":
			action, actions = "read", []string{"read"}
		default:
			// same, refresh, discard, the create and delete halves of a
			// replacement, and anything newer: nothing more to show.
			continue
		}
		typ := ""
		var before, after json.RawMessage
		if s.OldState != nil {
			typ, before = s.OldState.Type, s.OldState.Inputs
		}
		if s.NewState != nil {
			typ, after = s.NewState.Type, s.NewState.Inputs
		}
		if typ == "pulumi:pulumi:Stack" {
			continue
		}
		name := s.URN
		if i := strings.LastIndex(name, "::"); i >= 0 {
			name = name[i+2:]
		}
		// A provider reference is its URN and ID; its type (such as
		// pulumi:providers:aws) is what is shown.
		provider := ""
		if parts := strings.Split(s.Provider, "::"); len(parts) >= 3 {
			provider = parts[2]
		}
		var cut []string
		change := ResourceChange{
			Address: clip(maskText(s.URN, secrets), 512), Type: clip(typ, 128), Name: clip(maskText(name, secrets), 256),
			Provider: clip(maskText(provider, secrets), 256), Actions: actions, Action: action, Importing: importing,
			Before: masked(before, nil, nil, secrets, "before", &cut),
			After:  masked(after, nil, nil, secrets, "after", &cut),
		}
		change.Cut = clipCut(cut)
		d.add(change, &size)
	}
	return d, nil
}

// readPulumiOutputs turns `pulumi stack output --json` into what is kept:
// secret outputs (shown as "[secret]") are kept as sensitive with no
// value, the rest bounded.
func readPulumiOutputs(b []byte) []OutputValue {
	var raw map[string]json.RawMessage
	out := []OutputValue{}
	if json.Unmarshal(b, &raw) != nil {
		return out
	}
	for name, v := range raw {
		if !variablePattern.MatchString(name) || len(out) >= 200 {
			continue
		}
		o := OutputValue{Name: name, Sensitive: string(v) == `"[secret]"`}
		if !o.Sensitive && len(v) <= 64<<10 {
			o.Value = v
		}
		out = append(out, o)
	}
	return out
}

// checkPulumi checks a Pulumi project's environment: its state stays in
// the stack's own backend (named by the repository's Pulumi.yaml or the
// environment's variables), so it names a stack, and neither built-in
// state, cost estimates nor configuration scans apply.
func checkPulumi(p Project, in EnvironmentInput) error {
	if p.Tool != "pulumi" {
		return nil
	}
	switch {
	case in.Backend != "repository":
		return errors.New("A Pulumi environment keeps its state in the stack's own backend: choose the repository's backend")
	case in.WorkspaceName == "":
		return errors.New("Name the Pulumi stack this environment previews and updates")
	case in.CostEstimate:
		return errors.New("Cost estimates are for OpenTofu and Terraform projects")
	}
	return nil
}
