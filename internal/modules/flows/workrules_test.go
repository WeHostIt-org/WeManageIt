package flows

import (
	"slices"
	"testing"
)

func TestWorkRuleProjects(t *testing.T) {
	node := func(typ string, params map[string]any) Node {
		return Node{ID: typ, Type: typ, Parameters: params}
	}
	created := []any{"work.issue.created"}
	cases := []struct {
		name  string
		nodes []Node
		want  []string
		ok    bool
	}{
		{"named by its trigger", []Node{node("trigger.wmi", map[string]any{"events": created, "match": map[string]any{"project": "ops"}})}, []string{"OPS"}, true},
		{"named by the node", []Node{node("wmi.work", map[string]any{"operation": "create", "project": "WEB"})}, []string{"WEB"}, true},
		{"named once", []Node{node("trigger.wmi", map[string]any{"events": created, "match": map[string]any{"project": "OPS"}}), node("wmi.work", map[string]any{"operation": "create", "project": "OPS"})}, []string{"OPS"}, true},
		{"an expression names none", []Node{node("wmi.work", map[string]any{"operation": "create", "project": "{{ $json.project }}"})}, []string{}, true},
		{"any project", []Node{node("trigger.wmi", map[string]any{"events": created})}, []string{}, true},
		{"nothing with Work", []Node{node("trigger.wmi", map[string]any{"events": []any{"alert.opened"}})}, []string{}, false},
	}
	for _, c := range cases {
		r, ok := workRule(Flow{Graph: &Graph{Nodes: c.nodes}})
		if ok != c.ok || !slices.Equal(r.Projects, c.want) {
			t.Errorf("%s: %v %v, want %v %v", c.name, r.Projects, ok, c.want, c.ok)
		}
	}
}
