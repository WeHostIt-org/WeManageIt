package flows

import (
	"strings"
	"testing"
)

func TestRunFlowItems(t *testing.T) {
	inner := Graph{Nodes: []Node{
		{ID: "start", Name: "Start", Type: "trigger.manual"},
		{ID: "split", Name: "Split", Type: "core.splitOut", Parameters: map[string]any{"field": "items"}},
		{ID: "code", Name: "Code", Type: "core.code", Parameters: map[string]any{"run": "each", "code": `return {n: $json.n * 10, tag: $("Start").first().json.tag};`}},
	}, Edges: []Edge{{ID: "e1", Source: "start", Target: "split"}, {ID: "e2", Source: "split", Target: "code"}}}
	n := Node{ID: "sub", Name: "Sub", Type: "core.subflow", Parameters: map[string]any{"flow": "inner", "source": "items",
		"inputs": map[string]any{"tag": "{{ $json.n }}"}}}
	g := &Graph{Nodes: []Node{n}}
	r := testGraphRun(t, g)
	r.p.SubGraphs = map[string]Graph{"sub": inner}
	in := []Item{{JSON: map[string]any{"n": 1.0}}, {JSON: map[string]any{"n": 2.0}}}
	r.record(&g.Nodes[0], [][]Item{in})
	c := &NodeCall{r: r, Node: &g.Nodes[0], Path: "sub", Inputs: [][]Item{in}, All: in, creds: &nodeCreds{}}
	out, err := nodeTypes["core.subflow"].Run(t.Context(), c)
	if err != nil {
		t.Fatal(err)
	}
	// All items go in at once; the inputs are evaluated for the first.
	if got := jsonString(jsonOf(out[0])); got != `[{"n":10,"tag":1},{"n":20,"tag":1}]` {
		t.Fatalf("items: %s", got)
	}
	// Not waiting needs a database to start the run on.
	c.Node.Parameters["wait"] = false
	if _, err := nodeTypes["core.subflow"].Run(t.Context(), c); err == nil || !strings.Contains(err.Error(), "cannot start") {
		t.Fatalf("no wait: %v", err)
	}
	if p := checkProblems("core.subflow", map[string]any{"flow": "x", "source": "everything"}); !strings.Contains(p, "source") {
		t.Fatalf("check: %q", p)
	}
}
