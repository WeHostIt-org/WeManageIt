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
			Aliases             []json.RawMessage `json:"aliases"`
			Protect             *bool             `json:"protect"`
			RetainOnDelete      *bool             `json:"retainOnDelete"`
			DeleteBeforeReplace *bool             `json:"deleteBeforeReplace"`
		} `json:"goal"`
		Steps []string `json:"steps"`
	} `json:"resourcePlans"`
}

// Pulumi's markers in its files: an encrypted secret value, and a value
// decided only when the update runs.
const (
	pulumiSecretSig = "4dabf18193072939515e22adb298388d"
	pulumiUnknown   = "04da6b54-80e4-46f7-96ec-b56ff0331ba9"
)

// pulumiValue replaces Pulumi's secret objects with "[secret]" and its
// unknown values with "(known after apply)", noting those, at any depth.
func pulumiValue(v any, depth int, unknown *bool) any {
	if depth > 64 {
		return LargeValue
	}
	switch x := v.(type) {
	case string:
		if x == pulumiUnknown {
			*unknown = true
			return UnknownValue
		}
	case map[string]any:
		if _, ok := x[pulumiSecretSig]; ok {
			return "[secret]"
		}
		for k, e := range x {
			x[k] = pulumiValue(e, depth+1, unknown)
		}
	case []any:
		for i, e := range x {
			x[i] = pulumiValue(e, depth+1, unknown)
		}
	}
	return v
}

// pulumiSteps are the step sequences Core understands, by their sorted
// operations, with the action they show. Any other sequence refuses the
// plan, so nothing is applied that the diff does not describe.
var pulumiSteps = map[string]string{
	"create": "create",
	"update": "update",
	"delete": "delete",
	"read":   "read",
	"import": "import",
	"create-replacement,delete-replaced,replace": "replace",
	"delete-replaced,import-replacement,replace": "replace",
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
// each planned resource a change (its URN as the address) with every
// operation, the inputs it is held to (masked and bounded the same way)
// and the options that change what an update may do. The stack itself
// and resources that stay the same are left out, a replacement counts
// once, and a provider's inputs (which hold its settings and keys) are
// never shown. Inputs decided only at apply are marked, and counted as
// deferred. A step sequence Core does not know refuses the plan.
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
		steps := slices.Clone(rp.Steps)
		sort.Strings(steps)
		steps = slices.Compact(steps)
		if len(steps) == 0 || (len(steps) == 1 && steps[0] == "same") {
			continue
		}
		kind, ok := pulumiSteps[strings.Join(steps, ",")]
		if !ok {
			return Diff{}, errors.New("The saved Pulumi plan holds operations WeManageIt does not show (" + clip(strings.Join(steps, ", "), 200) + "); the plan was refused")
		}
		action, actions, importing := kind, []string{kind}, false
		switch kind {
		case "replace":
			actions = []string{"delete", "create"}
			d.Summary.Add++
			d.Summary.Destroy++
		case "create":
			d.Summary.Add++
		case "update":
			d.Summary.Change++
		case "delete":
			d.Summary.Destroy++
		case "import":
			action, actions, importing = "no-op", []string{"no-op"}, true
			d.Summary.Import++
		}
		typ, name, provider := urnPart(urn, 2), urnPart(urn, 3), ""
		var after json.RawMessage
		var reason []string
		var options []string
		unknown := false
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
						inputs[k] = pulumiValue(x, 0, &unknown)
					}
				}
			}
			if len(inputs) > 0 {
				after, _ = json.Marshal(inputs)
			}
			if n := len(g.InputDiff.Deletes); n > 0 {
				reason = append(reason, "removes "+itoa(n)+" inputs")
			}
			if n := len(g.Aliases); n > 0 {
				options = append(options, "aliases: "+itoa(n))
			}
			for _, o := range []struct {
				name string
				v    *bool
			}{{"protect", g.Protect}, {"retainOnDelete", g.RetainOnDelete}, {"deleteBeforeReplace", g.DeleteBeforeReplace}} {
				if o.v != nil && *o.v {
					options = append(options, o.name)
				}
			}
		}
		if typ == "pulumi:pulumi:Stack" {
			continue
		}
		if unknown {
			d.Summary.Deferred++
			reason = append(reason, "values decided at apply")
		}
		var cut []string
		change := ResourceChange{
			Address: clip(maskText(urn, secrets), 512), Type: clip(typ, 128), Name: clip(maskText(name, secrets), 256),
			Provider: clip(provider, 256), Actions: actions, Action: action, Importing: importing, Reason: strings.Join(reason, "; "),
			Operations: slices.Clone(rp.Steps), Options: options, Unknown: unknown,
		}
		if len(change.Operations) > 10 {
			change.Operations = change.Operations[:10]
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
