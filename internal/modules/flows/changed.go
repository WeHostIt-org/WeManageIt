package flows

import (
	"encoding/json"
	"slices"
	"sort"
)

// Changed nodes: the Builder marks the nodes that differ from the graph a
// test run ran, and a partial test run that reuses that run runs only
// them and what depends on them. web/src/modules/flows/builder/changed.ts
// has the same rules; testdata/changed.json holds cases both test.

// ChangedNodes compares the graph a run ran with the editor's: Changed
// are the nodes that differ, Stale the ones after a changed node, whose
// earlier output may no longer hold. Both are sorted node IDs.
type ChangedNodes struct {
	Changed []string `json:"changed"`
	Stale   []string `json:"stale"`
}

// IDs are the changed and stale nodes together.
func (c ChangedNodes) IDs() map[string]bool {
	out := map[string]bool{}
	for _, id := range c.Changed {
		out[id] = true
	}
	for _, id := range c.Stale {
		out[id] = true
	}
	return out
}

// changedNodes finds what changed between before (a run's graph) and
// after. A node changed when it is new, or its type, version, parameters,
// credentials, settings, pinned data or incoming connections differ.
// Moving or renaming a node, notes, groups and Flow settings change
// nothing; a rename rewrites references in other nodes, which then count
// as changed themselves.
func changedNodes(before, after *Graph) ChangedNodes {
	out := ChangedNodes{Changed: []string{}, Stale: []string{}}
	if after == nil {
		return out
	}
	old := map[string]string{}
	oldIns := map[string]string{}
	if before != nil {
		for i := range before.Nodes {
			old[before.Nodes[i].ID] = nodeFingerprint(before, &before.Nodes[i])
		}
		oldIns = incoming(before)
	}
	newIns := incoming(after)
	changed := map[string]bool{}
	for i := range after.Nodes {
		n := &after.Nodes[i]
		was, ok := old[n.ID]
		if !ok || was != nodeFingerprint(after, n) || oldIns[n.ID] != newIns[n.ID] {
			changed[n.ID] = true
		}
	}
	stale := map[string]bool{}
	next := dependents(after)
	var visit func(string)
	visit = func(id string) {
		for _, to := range next[id] {
			if changed[to] || stale[to] {
				continue
			}
			stale[to] = true
			visit(to)
		}
	}
	for id := range changed {
		visit(id)
	}
	for id := range changed {
		out.Changed = append(out.Changed, id)
	}
	for id := range stale {
		out.Stale = append(out.Stale, id)
	}
	sort.Strings(out.Changed)
	sort.Strings(out.Stale)
	return out
}

// dependents are the nodes whose output depends on each node: the targets
// of its item connections, and for a tool node the AI Agent using it.
func dependents(g *Graph) map[string][]string {
	byID := make(map[string]*Node, len(g.Nodes))
	for i := range g.Nodes {
		byID[g.Nodes[i].ID] = &g.Nodes[i]
	}
	next := map[string][]string{}
	for _, e := range g.Edges {
		if isToolEdge(byID, e) {
			next[e.Target] = append(next[e.Target], e.Source)
		} else {
			next[e.Source] = append(next[e.Source], e.Target)
		}
	}
	return next
}

// incoming describes each node's incoming connections, so that adding,
// removing or re-plugging one changes the node.
func incoming(g *Graph) map[string]string {
	ins := map[string][]string{}
	for _, e := range g.Edges {
		ins[e.Target] = append(ins[e.Target], e.Source+"\x00"+e.SourceHandle+"\x00"+e.TargetHandle)
	}
	out := make(map[string]string, len(ins))
	for id, list := range ins {
		slices.Sort(list)
		list = slices.Compact(list)
		b, _ := json.Marshal(list)
		out[id] = string(b)
	}
	return out
}

// nodeFingerprint is a node's settings as canonical JSON, without its
// name and position, and with empty values left out, so that a field
// set to its empty value matches one that was never set.
func nodeFingerprint(g *Graph, n *Node) string {
	v := map[string]any{
		"type":        n.Type,
		"typeVersion": n.TypeVersion,
		"parameters":  n.Parameters,
		"credentials": n.Credentials,
		"settings":    n.Settings,
		"pin":         g.PinData[n.ID],
	}
	raw, err := json.Marshal(v)
	if err != nil {
		return ""
	}
	var generic any
	if json.Unmarshal(raw, &generic) != nil {
		return string(raw)
	}
	b, _ := json.Marshal(prune(generic))
	return string(b)
}

// prune drops empty values: null, false, 0, "", and empty lists and
// objects (after pruning what they hold). It returns nil when nothing is
// left.
func prune(v any) any {
	switch t := v.(type) {
	case map[string]any:
		out := map[string]any{}
		for k, x := range t {
			if p := prune(x); p != nil {
				out[k] = p
			}
		}
		if len(out) == 0 {
			return nil
		}
		return out
	case []any:
		// Lists keep their places: an emptied entry stays as null.
		if len(t) == 0 {
			return nil
		}
		out := make([]any, len(t))
		for i, x := range t {
			out[i] = prune(x)
		}
		return out
	case string:
		if t == "" {
			return nil
		}
	case bool:
		if !t {
			return nil
		}
	case float64:
		if t == 0 {
			return nil
		}
	case nil:
		return nil
	}
	return v
}
