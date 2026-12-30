package flows

import (
	"encoding/json"
	"errors"
	"slices"
	"strings"
)

// Flows in the Component Catalog keep what a template keeps of a graph.

// ComponentGraph is a graph as the Component Catalog holds it, without
// credentials, pinned data or passwords, and what it asks for.
func ComponentGraph(raw json.RawMessage) (clean json.RawMessage, asks []string, err error) {
	var g Graph
	if err = json.Unmarshal(raw, &g); err != nil || len(g.Nodes) == 0 {
		return nil, nil, errors.New("The Flow has no steps")
	}
	ask := func(s string) {
		if s != "" && !slices.Contains(asks, s) {
			asks = append(asks, s)
		}
	}
	for _, need := range templateNeeds(&g) {
		if need.Kind == "plugin" && !need.Installed {
			ask("Plugin step " + need.Label + " (not installed)")
		} else {
			ask(need.Label)
		}
	}
	for _, n := range g.Nodes {
		t, ok := nodeType(n.Type)
		if !ok {
			if !strings.HasPrefix(n.Type, "plugin:") {
				ask("Step type " + n.Type + " (unknown here)")
			}
			continue
		}
		for _, slot := range t.Spec().Credentials {
			if n.Credentials[slot.Name] != "" || slot.Required {
				ask(slot.Label)
			}
		}
	}
	clean, err = json.Marshal(templateGraph(g))
	return clean, asks, err
}

// CarryCredentials gives a new version of a graph the credentials and
// passwords the one it replaces has on the same steps.
func CarryCredentials(next, now json.RawMessage) (json.RawMessage, error) {
	var a, b Graph
	if err := json.Unmarshal(next, &a); err != nil {
		return nil, err
	}
	if err := json.Unmarshal(now, &b); err != nil {
		return nil, err
	}
	have := map[string]Node{}
	for _, n := range b.Nodes {
		have[n.ID] = n
	}
	for i := range a.Nodes {
		n := &a.Nodes[i]
		old, ok := have[n.ID]
		if !ok || old.Type != n.Type {
			continue
		}
		n.Credentials = old.Credentials
		if t, ok := nodeType(n.Type); ok {
			for _, p := range t.Spec().Parameters {
				if v, set := old.Parameters[p.Name]; p.Type == "password" && set {
					if n.Parameters == nil {
						n.Parameters = map[string]any{}
					}
					n.Parameters[p.Name] = v
				}
			}
		}
	}
	a.Settings.ErrorFlow = b.Settings.ErrorFlow
	return json.Marshal(a)
}
