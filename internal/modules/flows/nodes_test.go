package flows

import (
	"context"
	"fmt"
	"io"
	"strings"
	"sync"
	"testing"
)

// testGraphRun is a graph run held in memory: no database, no jobs.
func testGraphRun(t *testing.T, g *Graph) *graphRun {
	t.Helper()
	if err := checkGraph(g); err != nil {
		t.Fatalf("checkGraph: %v", err)
	}
	r := newGraphRun(&Module{}, plan{Name: "Test", FlowID: "flow", WorkspaceID: "ws", Graph: g}, g, "", map[string]any{}, &graphStore{recs: map[string]*nodeRec{}})
	r.id, r.parent, r.out, r.logMu = "00000000-0000-0000-0000-000000000001", "00000000-0000-0000-0000-000000000001", io.Discard, &sync.Mutex{}
	return r
}

// runOne runs one node of a type on input items and returns its outputs.
func runOne(t *testing.T, typ string, params map[string]any, inputs ...[]Item) ([][]Item, error) {
	t.Helper()
	n := Node{ID: "node", Name: "Node", Type: typ, Parameters: params}
	g := &Graph{Nodes: []Node{n}}
	r := testGraphRun(t, g)
	if len(inputs) == 0 {
		inputs = [][]Item{{}}
	}
	ins, _ := ports(&g.Nodes[0])
	for len(inputs) < len(ins) {
		inputs = append(inputs, []Item{})
	}
	r.record(&g.Nodes[0], inputs)
	c := &NodeCall{r: r, Node: &g.Nodes[0], Path: "node", Inputs: inputs, All: inputs[0], creds: &nodeCreds{}}
	return nodeTypes[typ].Run(context.Background(), c)
}

// mustRun is runOne that fails the test on an error, giving the first
// output's JSON.
func mustRun(t *testing.T, typ string, params map[string]any, in []Item) string {
	t.Helper()
	out, err := runOne(t, typ, params, in)
	if err != nil {
		t.Fatalf("%s %v: %v", typ, params, err)
	}
	return jsonString(jsonOf(out[0]))
}

// checkProblems runs a node type's Check.
func checkProblems(typ string, params map[string]any) string {
	var list []string
	nodeTypes[typ].Check(&Node{Type: typ, Parameters: params}, func(f string, a ...any) {
		list = append(list, strings.TrimSpace(fmt.Sprintf(f, a...)))
	})
	return strings.Join(list, "; ")
}

// runGraph runs a whole graph from its Start with input, in memory.
func runGraph(t *testing.T, g *Graph, input map[string]any) (*graphRun, error) {
	t.Helper()
	r := testGraphRun(t, g)
	err := r.execute(context.Background(), startTrigger(g, ""), Item{JSON: input})
	return r, err
}

// outputOf is a node's first output in a run.
func outputOf(r *graphRun, id string, handle int) string {
	rec := r.rec(id)
	if rec == nil || handle >= len(rec.outputs) {
		return "<none>"
	}
	return jsonString(jsonOf(rec.outputs[handle]))
}
