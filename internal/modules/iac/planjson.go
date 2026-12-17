package iac

import (
	"encoding/json"
	"errors"
	"sort"
	"strings"
)

// ResourceChange is one resource in a plan's diff, with every sensitive
// value replaced.
type ResourceChange struct {
	Address   string   `json:"address"`
	Module    string   `json:"module,omitempty"`
	Type      string   `json:"type"`
	Name      string   `json:"name"`
	Provider  string   `json:"provider"`
	Actions   []string `json:"actions"`
	Action    string   `json:"action"`
	Importing bool     `json:"importing,omitempty"`
	Reason    string   `json:"reason,omitempty"`
	Before    any      `json:"before"`
	After     any      `json:"after"`
}

// OutputChange is one root output in a plan.
type OutputChange struct {
	Name      string `json:"name"`
	Action    string `json:"action"`
	Sensitive bool   `json:"sensitive"`
	After     any    `json:"after"`
}

// Diff is what Core keeps of a plan: counts and masked changes, never the
// plan's variables, configuration or prior state.
type Diff struct {
	Summary   Summary          `json:"summary"`
	Changes   []ResourceChange `json:"changes"`
	Outputs   []OutputChange   `json:"outputs"`
	Truncated bool             `json:"truncated"`
}

// Placeholders shown instead of values.
const (
	SensitiveValue = "(sensitive value)"
	UnknownValue   = "(known after apply)"
	LargeValue     = "(value too large to show)"
	MaskedValue    = "(masked)"
)

// maxChanges bounds the changes kept per run; maxValue each value's JSON.
const (
	maxChanges = 1000
	maxValue   = 16 << 10
)

type planChange struct {
	Actions         []string        `json:"actions"`
	Before          json.RawMessage `json:"before"`
	After           json.RawMessage `json:"after"`
	AfterUnknown    json.RawMessage `json:"after_unknown"`
	BeforeSensitive json.RawMessage `json:"before_sensitive"`
	AfterSensitive  json.RawMessage `json:"after_sensitive"`
	Importing       json.RawMessage `json:"importing"`
}

type planJSON struct {
	ResourceChanges []struct {
		Address       string     `json:"address"`
		ModuleAddress string     `json:"module_address"`
		Mode          string     `json:"mode"`
		Type          string     `json:"type"`
		Name          string     `json:"name"`
		Provider      string     `json:"provider_name"`
		ActionReason  string     `json:"action_reason"`
		Change        planChange `json:"change"`
	} `json:"resource_changes"`
	OutputChanges map[string]planChange `json:"output_changes"`
}

// parsePlan reads `show -json` output and masks it: values the plan marks
// sensitive, values not known until apply, any text that holds one of
// secrets, and values too large to show.
func parsePlan(raw []byte, secrets []string) (Diff, error) {
	var p planJSON
	if err := json.Unmarshal(raw, &p); err != nil {
		return Diff{}, errors.New("The plan's JSON could not be read")
	}
	secrets = usable(secrets)
	d := Diff{Changes: []ResourceChange{}, Outputs: []OutputChange{}}
	for _, rc := range p.ResourceChanges {
		action := actionOf(rc.Change.Actions)
		importing := len(rc.Change.Importing) > 0 && string(rc.Change.Importing) != "null"
		switch action {
		case "create":
			d.Summary.Add++
		case "update":
			d.Summary.Change++
		case "delete":
			d.Summary.Destroy++
		case "replace":
			d.Summary.Add++
			d.Summary.Destroy++
		}
		if importing {
			d.Summary.Import++
		}
		if action == "no-op" && !importing {
			continue
		}
		if len(d.Changes) >= maxChanges {
			d.Truncated = true
			continue
		}
		d.Changes = append(d.Changes, ResourceChange{
			Address: clip(rc.Address, 512), Module: clip(rc.ModuleAddress, 512), Type: clip(rc.Type, 128), Name: clip(rc.Name, 256),
			Provider: clip(rc.Provider, 256), Actions: rc.Change.Actions, Action: action, Importing: importing, Reason: clip(rc.ActionReason, 128),
			Before: masked(rc.Change.Before, rc.Change.BeforeSensitive, nil, secrets),
			After:  masked(rc.Change.After, rc.Change.AfterSensitive, rc.Change.AfterUnknown, secrets),
		})
	}
	names := make([]string, 0, len(p.OutputChanges))
	for n := range p.OutputChanges {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, n := range names {
		c := p.OutputChanges[n]
		if len(d.Outputs) >= maxChanges {
			d.Truncated = true
			break
		}
		sensitive := isTrue(c.AfterSensitive) || isTrue(c.BeforeSensitive)
		o := OutputChange{Name: clip(n, 256), Action: actionOf(c.Actions), Sensitive: sensitive}
		if sensitive {
			o.After = SensitiveValue
		} else {
			o.After = masked(c.After, c.AfterSensitive, c.AfterUnknown, secrets)
		}
		d.Outputs = append(d.Outputs, o)
	}
	return d, nil
}

// actionOf names a change's actions as one word.
func actionOf(actions []string) string {
	switch strings.Join(actions, ",") {
	case "create":
		return "create"
	case "update":
		return "update"
	case "delete":
		return "delete"
	case "delete,create", "create,delete":
		return "replace"
	case "read":
		return "read"
	case "forget":
		return "forget"
	}
	return "no-op"
}

func isTrue(raw json.RawMessage) bool { return strings.TrimSpace(string(raw)) == "true" }

// masked decodes a value and replaces what must not be shown.
func masked(raw, sensitive, unknown json.RawMessage, secrets []string) any {
	if len(raw) == 0 || string(raw) == "null" {
		if isTrue(unknown) {
			return UnknownValue
		}
		return nil
	}
	if len(raw) > 4*maxValue {
		return LargeValue
	}
	var v any
	if json.Unmarshal(raw, &v) != nil {
		return nil
	}
	var s, u any
	_ = json.Unmarshal(sensitive, &s)
	_ = json.Unmarshal(unknown, &u)
	v = mask(v, s, u, secrets, 0)
	if b, err := json.Marshal(v); err != nil || len(b) > maxValue {
		return LargeValue
	}
	return v
}

// mask walks a value beside its sensitivity and unknown markers, which
// have the same shape (true for a whole value).
func mask(v, sensitive, unknown any, secrets []string, depth int) any {
	if sensitive == true {
		return SensitiveValue
	}
	if unknown == true {
		return UnknownValue
	}
	if depth > 32 {
		return LargeValue
	}
	switch x := v.(type) {
	case map[string]any:
		sm, _ := sensitive.(map[string]any)
		um, _ := unknown.(map[string]any)
		out := make(map[string]any, len(x))
		for k, e := range x {
			out[k] = mask(e, sm[k], um[k], secrets, depth+1)
		}
		// Attributes only known after apply are in the marker alone.
		for k, e := range um {
			if _, ok := out[k]; !ok && e == true {
				out[k] = UnknownValue
			}
		}
		return out
	case []any:
		sl, _ := sensitive.([]any)
		ul, _ := unknown.([]any)
		out := make([]any, len(x))
		for i, e := range x {
			var se, ue any
			if i < len(sl) {
				se = sl[i]
			}
			if i < len(ul) {
				ue = ul[i]
			}
			out[i] = mask(e, se, ue, secrets, depth+1)
		}
		return out
	case string:
		for _, s := range secrets {
			if strings.Contains(x, s) {
				return MaskedValue
			}
		}
		return x
	}
	return v
}

// usable are the secrets worth matching: long enough not to hide ordinary
// words, longest first.
func usable(secrets []string) []string {
	out := []string{}
	for _, s := range secrets {
		if len(strings.TrimSpace(s)) >= 4 && !contains(out, s) {
			out = append(out, s)
		}
	}
	sort.Slice(out, func(i, j int) bool { return len(out[i]) > len(out[j]) })
	return out
}

func clip(s string, n int) string {
	if len(s) > n {
		return s[:n]
	}
	return s
}
