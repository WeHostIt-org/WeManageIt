package pluginkit

import (
	"fmt"
	"math"
	"strconv"
	"strings"
)

// Tool is a read handler people reach by name outside the plugin's page
// (API 18): the assistant and MCP clients list and run it, and so does
// `wmi plugin tool`. It runs as the page's own reads do, for the person
// asking, with only the declared inputs.
type Tool struct {
	ID    string `json:"id"`
	Label string `json:"label"`
	// Description tells the person, or the model, what it answers.
	Description string  `json:"description"`
	Handler     string  `json:"handler"`
	Inputs      []Field `json:"inputs,omitempty"`
}

var toolInputs = map[string]bool{"text": true, "number": true, "boolean": true, "select": true, "url": true}

// Tools are the plugin's tools, none for an older API.
func (m *Manifest) Tools() []Tool {
	if m.API < 18 || m.Contributes == nil {
		return nil
	}
	return m.Contributes.Tools
}

// ToolOf finds a declared tool.
func (m *Manifest) ToolOf(id string) (Tool, bool) {
	for _, t := range m.Tools() {
		if t.ID == id {
			return t, true
		}
	}
	return Tool{}, false
}

// CheckInput gives a tool's handler only declared inputs, each of its
// type: numbers and booleans may come as text, as the CLI sends them.
func (t Tool) CheckInput(in map[string]any) (map[string]any, error) {
	known := map[string]bool{}
	out := map[string]any{}
	for _, f := range t.Inputs {
		known[f.ID] = true
		v, given := in[f.ID]
		if s, ok := v.(string); !given || v == nil || (ok && strings.TrimSpace(s) == "") {
			if f.Required {
				return nil, fmt.Errorf("%s is required", f.ID)
			}
			continue
		}
		switch f.Type {
		case "number":
			switch x := v.(type) {
			case float64:
				out[f.ID] = x
			case string:
				n, err := strconv.ParseFloat(strings.TrimSpace(x), 64)
				if err != nil || math.IsNaN(n) || math.IsInf(n, 0) {
					return nil, fmt.Errorf("%s must be a number", f.ID)
				}
				out[f.ID] = n
			default:
				return nil, fmt.Errorf("%s must be a number", f.ID)
			}
		case "boolean":
			switch x := v.(type) {
			case bool:
				out[f.ID] = x
			case string:
				if x != "true" && x != "false" {
					return nil, fmt.Errorf("%s must be true or false", f.ID)
				}
				out[f.ID] = x == "true"
			default:
				return nil, fmt.Errorf("%s must be true or false", f.ID)
			}
		default:
			s, ok := v.(string)
			if !ok || len(s) > 2000 {
				return nil, fmt.Errorf("%s must be text, up to 2000 characters", f.ID)
			}
			if f.Type == "select" {
				listed := false
				for _, o := range f.Options {
					listed = listed || o.Value == s
				}
				if !listed {
					return nil, fmt.Errorf("%s is not one of its choices", f.ID)
				}
			}
			out[f.ID] = s
		}
	}
	for k := range in {
		if !known[k] {
			return nil, fmt.Errorf("unknown input %q", k)
		}
	}
	return out, nil
}

// toolProblems checks contributes.tools.
func (m *Manifest) toolProblems(handler func(where, name, mode string), fields func(where string, list []Field) map[string]Field, bad func(string, ...any)) {
	if m.Contributes == nil || len(m.Contributes.Tools) == 0 {
		return
	}
	if m.API < 18 {
		bad("contributes.tools needs api 18")
	}
	if len(m.Contributes.Tools) > 20 {
		bad("contributes.tools: up to 20")
	}
	seen := map[string]bool{}
	core := m.ContributionHandlers()
	for _, t := range m.Contributes.Tools {
		w := fmt.Sprintf("tool %q", t.ID)
		if !flowTemplateID.MatchString(t.ID) || seen[t.ID] {
			bad("%s: ids are unique lowercase letters, digits and dashes", w)
		}
		seen[t.ID] = true
		if l := strings.TrimSpace(t.Label); l == "" || len(l) > 60 {
			bad("%s: label is required, up to 60 characters", w)
		}
		if d := strings.TrimSpace(t.Description); d == "" || len(d) > 400 {
			bad("%s: description is required, up to 400 characters", w)
		}
		handler(w, t.Handler, "read")
		if core[t.Handler] {
			bad("%s: only WeManageIt runs %s", w, t.Handler)
		}
		if len(t.Inputs) > 12 {
			bad("%s: up to 12 inputs", w)
		}
		fields(w, t.Inputs)
		for _, f := range t.Inputs {
			if !toolInputs[f.Type] || f.OptionsFrom != "" || f.Multiple {
				bad("%s input %q: inputs are text, url, number, boolean or a select with fixed options", w, f.ID)
			}
		}
	}
}

// toolGrants names each tool, so an update that adds one asks for consent.
func (m *Manifest) toolGrants() []string {
	out := []string{}
	for _, t := range m.Tools() {
		out = append(out, "tool:"+t.ID)
	}
	return out
}
