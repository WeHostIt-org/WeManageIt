package flows

import (
	"encoding/json"
	"os"
	"slices"
	"testing"
)

// changedCases are testdata/changed.json, which the Builder's
// changed.test.ts runs too, so both sides mark the same nodes.
type changedCases struct {
	Base  map[string]any `json:"base"`
	Cases []struct {
		Name    string           `json:"name"`
		Edits   []map[string]any `json:"edits"`
		Changed []string         `json:"changed"`
		Stale   []string         `json:"stale"`
	} `json:"cases"`
}

func TestChangedNodes(t *testing.T) {
	raw, err := os.ReadFile("testdata/changed.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases changedCases
	if err := json.Unmarshal(raw, &cases); err != nil {
		t.Fatal(err)
	}
	toGraph := func(v any) *Graph {
		b, _ := json.Marshal(v)
		var g Graph
		if err := json.Unmarshal(b, &g); err != nil {
			t.Fatal(err)
		}
		return &g
	}
	before := toGraph(cases.Base)
	for _, c := range cases.Cases {
		t.Run(c.Name, func(t *testing.T) {
			var after map[string]any
			_ = json.Unmarshal(caseJSON(cases.Base), &after)
			for _, e := range c.Edits {
				applyEdit(t, after, e)
			}
			got := changedNodes(before, toGraph(after))
			if !slices.Equal(got.Changed, c.Changed) || !slices.Equal(got.Stale, c.Stale) {
				t.Errorf("changed %v stale %v, want %v and %v", got.Changed, got.Stale, c.Changed, c.Stale)
			}
		})
	}
	// Without an earlier graph every node is changed.
	if got := changedNodes(nil, before); len(got.Changed) != len(before.Nodes) || len(got.Stale) != 0 {
		t.Errorf("no earlier graph: %+v", got)
	}
}

func caseJSON(v any) []byte {
	b, _ := json.Marshal(v)
	return b
}

// applyEdit applies one of the fixture's edits to a graph's JSON.
func applyEdit(t *testing.T, g map[string]any, e map[string]any) {
	t.Helper()
	path, _ := e["path"].([]any)
	find := func(list string, id string) map[string]any {
		for _, x := range g[list].([]any) {
			if m := x.(map[string]any); m["id"] == id {
				return m
			}
		}
		t.Fatalf("no %s %s", list, id)
		return nil
	}
	switch e["op"] {
	case "set":
		setCasePath(find("nodes", e["node"].(string)), path, e["value"])
	case "edge":
		setCasePath(find("edges", e["id"].(string)), path, e["value"])
	case "graph":
		setCasePath(g, path, e["value"])
	case "removeEdge":
		g["edges"] = slices.DeleteFunc(g["edges"].([]any), func(x any) bool { return x.(map[string]any)["id"] == e["id"] })
	case "addNode":
		g["nodes"] = append(g["nodes"].([]any), e["value"])
	case "addEdge":
		g["edges"] = append(g["edges"].([]any), e["value"])
	default:
		t.Fatalf("unknown edit %v", e["op"])
	}
}

func setCasePath(v any, path []any, value any) {
	for i, key := range path {
		last := i == len(path)-1
		switch k := key.(type) {
		case string:
			m := v.(map[string]any)
			if last {
				m[k] = value
				return
			}
			if m[k] == nil {
				m[k] = map[string]any{}
			}
			v = m[k]
		case float64:
			l := v.([]any)
			if last {
				l[int(k)] = value
				return
			}
			v = l[int(k)]
		}
	}
}
