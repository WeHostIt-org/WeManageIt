package iac

import (
	"encoding/json"
	"errors"
	"slices"
	"sort"
	"strings"
)

// pulumiPlan is what Core reads of a saved Pulumi update plan (`pulumi
// preview --save-plan`): each resource's goal and the operations `pulumi
// up --plan` holds the update to. The diff comes from this file, read in
// Core, never from what the previewed program printed.
type pulumiPlan struct {
	ResourcePlans map[string]struct {
		Goal *struct {
			Type      string `json:"type"`
			Name      string `json:"name"`
			Provider  string `json:"provider"`
			InputDiff struct {
				Adds    map[string]json.RawMessage `json:"adds"`
				Updates map[string]json.RawMessage `json:"updates"`
				Deletes []string                   `json:"deletes"`
			} `json:"inputDiff"`
		} `json:"goal"`
		Steps []string `json:"steps"`
	} `json:"resourcePlans"`
}

// pulumiSecretSig marks an encrypted secret value in Pulumi's files.
const pulumiSecretSig = "4dabf18193072939515e22adb298388d"

// unsecret replaces Pulumi's secret objects with "[secret]".
func unsecret(v any, depth int) any {
	if depth > 64 {
		return LargeValue
	}
	switch x := v.(type) {
	case map[string]any:
		if _, ok := x[pulumiSecretSig]; ok {
			return "[secret]"
		}
		for k, e := range x {
			x[k] = unsecret(e, depth+1)
		}
	case []any:
		for i, e := range x {
			x[i] = unsecret(e, depth+1)
		}
	}
	return v
}

// urnPart gives a Pulumi URN's type (part 2) or name (part 3): URNs are
// urn:pulumi:<stack>::<project>::<parent types$type>::<name>.
func urnPart(urn string, part int) string {
	parts := strings.SplitN(urn, "::", 4)
	if len(parts) <= part {
		return ""
	}
	s := parts[part]
	if part == 2 {
		s = s[strings.LastIndex(s, "$")+1:]
	}
	return s
}

// parsePulumiPlan turns a saved update plan into a Diff like a plan's:
// each planned resource a change (its URN as the address) with the inputs
// it is held to, masked and bounded the same way. The stack itself and
// resources that stay the same are left out, a replacement counts once,
// and a provider's inputs (which hold its settings and keys) are never
// shown.
func parsePulumiPlan(raw []byte, secrets []string) (Diff, error) {
	var p pulumiPlan
	if err := json.Unmarshal(raw, &p); err != nil || p.ResourcePlans == nil {
		return Diff{}, errors.New("The saved Pulumi plan could not be read")
	}
	secrets = usable(maskForms(secrets))
	d := Diff{Changes: []ResourceChange{}, Outputs: []OutputChange{}}
	urns := make([]string, 0, len(p.ResourcePlans))
	for u := range p.ResourcePlans {
		urns = append(urns, u)
	}
	sort.Strings(urns)
	size := 0
	for _, urn := range urns {
		rp := p.ResourcePlans[urn]
		has := func(ops ...string) bool {
			for _, o := range ops {
				if slices.Contains(rp.Steps, o) {
					return true
				}
			}
			return false
		}
		var action string
		var actions []string
		importing := false
		switch {
		case has("replace", "create-replacement", "delete-replaced", "import-replacement", "read-replacement"):
			action, actions = "replace", []string{"delete", "create"}
			d.Summary.Add++
			d.Summary.Destroy++
		case has("create"):
			action, actions = "create", []string{"create"}
			d.Summary.Add++
		case has("update"):
			action, actions = "update", []string{"update"}
			d.Summary.Change++
		case has("delete"):
			action, actions = "delete", []string{"delete"}
			d.Summary.Destroy++
		case has("import"):
			action, actions, importing = "no-op", []string{"no-op"}, true
			d.Summary.Import++
		case has("read"):
			action, actions = "read", []string{"read"}
		default:
			continue
		}
		typ, name, provider := urnPart(urn, 2), urnPart(urn, 3), ""
		var after json.RawMessage
		var reason string
		if g := rp.Goal; g != nil {
			if g.Type != "" {
				typ = g.Type
			}
			if g.Name != "" {
				name = g.Name
			}
			provider = urnPart(g.Provider, 2)
			inputs := map[string]any{}
			for _, m := range []map[string]json.RawMessage{g.InputDiff.Adds, g.InputDiff.Updates} {
				for k, v := range m {
					var x any
					if json.Unmarshal(v, &x) == nil {
						inputs[k] = unsecret(x, 0)
					}
				}
			}
			if len(inputs) > 0 {
				after, _ = json.Marshal(inputs)
			}
			if n := len(g.InputDiff.Deletes); n > 0 {
				reason = "removes " + itoa(n) + " inputs"
			}
		}
		if typ == "pulumi:pulumi:Stack" {
			continue
		}
		var cut []string
		change := ResourceChange{
			Address: clip(maskText(urn, secrets), 512), Type: clip(typ, 128), Name: clip(maskText(name, secrets), 256),
			Provider: clip(provider, 256), Actions: actions, Action: action, Importing: importing, Reason: reason,
		}
		if strings.HasPrefix(typ, "pulumi:providers:") {
			// A provider's settings may hold keys: never shown.
			change.After, cut = SensitiveValue, []string{"after"}
		} else {
			change.After = masked(after, nil, nil, secrets, "after", &cut)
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
		if in.WorkspaceName != "" && !workspacePattern.MatchString(in.WorkspaceName) {
			return errors.New("A workspace name is letters, digits, - and _")
		}
		return nil
	}
	switch {
	case in.Backend != "repository":
		return errors.New("A Pulumi environment keeps its state in the stack's own backend: choose the repository's backend")
	case in.WorkspaceName == "" || !stackPattern.MatchString(in.WorkspaceName):
		return errors.New("Name the Pulumi stack this environment previews and updates: stack, project/stack or organization/project/stack")
	case in.CostEstimate:
		return errors.New("Cost estimates are for OpenTofu and Terraform projects")
	}
	return nil
}
