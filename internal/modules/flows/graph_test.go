package flows

import (
	"encoding/json"
	"strings"
	"testing"
)

func items(objs ...map[string]any) []Item {
	out := make([]Item, len(objs))
	for i, o := range objs {
		out[i] = Item{JSON: o}
	}
	return out
}

func jsonString(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

func TestCheckGraph(t *testing.T) {
	good := func() *Graph {
		return &Graph{
			Nodes: []Node{
				{ID: "start", Name: "Start", Type: "trigger.manual"},
				{ID: "test", Name: "Test", Type: "core.if", Parameters: map[string]any{"condition": "{{ $json.n > 1 }}"}},
				{ID: "a", Name: "A", Type: "core.noop"},
				{ID: "b", Name: "B", Type: "core.noop"},
				{ID: "join", Name: "Join", Type: "core.merge", Parameters: map[string]any{"mode": "append"}},
			},
			Edges: []Edge{
				{ID: "e1", Source: "start", Target: "test"},
				{ID: "e2", Source: "test", SourceHandle: "true", Target: "a"},
				{ID: "e3", Source: "test", SourceHandle: "false", Target: "b"},
				{ID: "e4", Source: "a", Target: "join", TargetHandle: "in0"},
				{ID: "e5", Source: "b", Target: "join", TargetHandle: "in1"},
			},
		}
	}
	if err := checkGraph(good()); err != nil {
		t.Fatalf("good graph: %v", err)
	}
	cases := []struct {
		want   string
		change func(g *Graph)
	}{
		{"loop back", func(g *Graph) { g.Edges = append(g.Edges, Edge{ID: "back", Source: "join", Target: "test"}) }},
		{"has no output \"maybe\"", func(g *Graph) { g.Edges[1].SourceHandle = "maybe" }},
		{"has no input \"in5\"", func(g *Graph) { g.Edges[3].TargetHandle = "in5" }},
		{"Two nodes are called A", func(g *Graph) { g.Nodes[3].Name = "A" }},
		{"Two nodes have the ID a", func(g *Graph) { g.Nodes[3].ID = "a" }},
		{"unknown node type", func(g *Graph) { g.Nodes[2].Type = "core.nothing" }},
		{"Node IDs are lower-case", func(g *Graph) { g.Nodes[2].ID = "Bad-ID" }},
		{"connected to itself", func(g *Graph) { g.Edges = append(g.Edges, Edge{ID: "self", Source: "a", Target: "a"}) }},
		{"does not exist", func(g *Graph) { g.Edges[0].Target = "gone" }},
		{"Allow 1 to", func(g *Graph) { g.Settings.Concurrency = 1000 }},
		{"Pinned data names a node", func(g *Graph) { g.PinData = map[string][]Item{"gone": items(map[string]any{})} }},
		{"on error", func(g *Graph) { g.Nodes[2].Settings.OnError = "explode" }},
	}
	for _, tc := range cases {
		g := good()
		tc.change(g)
		if err := checkGraph(g); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("want %q, got %v", tc.want, err)
		}
	}
	// The error output is there only when the node uses it.
	g := good()
	g.Edges = append(g.Edges, Edge{ID: "err", Source: "a", SourceHandle: "error", Target: "b"})
	if err := checkGraph(g); err == nil {
		t.Fatal("error output without onError errorOutput")
	}
	g.Nodes[2].Settings.OnError = "errorOutput"
	if err := checkGraph(g); err != nil {
		t.Fatalf("error output: %v", err)
	}
}

func TestDownstream(t *testing.T) {
	g := &Graph{
		Nodes: []Node{{ID: "start"}, {ID: "a"}, {ID: "b"}, {ID: "fail"}, {ID: "c"}},
		Edges: []Edge{{Source: "start", Target: "a"}, {Source: "a", Target: "b"}, {Source: "fail", Target: "c"}},
	}
	got := downstream(g, "start")
	if !got["start"] || !got["a"] || !got["b"] || got["fail"] || got["c"] {
		t.Fatalf("downstream %v", got)
	}
}

func TestTemplates(t *testing.T) {
	s := &ExprScope{
		Item:  Item{JSON: map[string]any{"n": 2.0, "name": "ann"}},
		Index: 1,
		Input: items(map[string]any{"n": 1.0}, map[string]any{"n": 2.0}),
		Nodes: func(name string) ([]Item, bool) {
			if name == "Fetch" {
				return items(map[string]any{"id": 7.0}), true
			}
			return nil, false
		},
		NodeNames: []string{"Fetch"},
		Legacy: func(name string) any {
			if name == "results" {
				return map[string]any{"a": 5.0}
			}
			return nil
		},
	}
	for tmpl, want := range map[string]any{
		"plain":                                 "plain",
		"{{ $json.n * 2 }}":                     4.0,
		"{{ $json }}":                           map[string]any{"n": 2.0, "name": "ann"},
		"hi {{ $json.name }} #{{ $itemIndex }}": "hi ann #1",
		"{{ $input.all().length }}":             2.0,
		"{{ $input.first().json.n }}":           1.0,
		"{{ $node.Fetch.json.id }}":             7.0,
		"{{ results.a + 1 }}":                   6.0,
		"obj {{ ({a: 1}) }}":                    `obj {"a":1}`,
		"{{ null }}x":                           "x",
	} {
		got, err := graphExpressions.Eval(tmpl, s)
		if err != nil {
			t.Errorf("%s: %v", tmpl, err)
			continue
		}
		if jsonString(got) != jsonString(want) {
			t.Errorf("%s = %s, want %s", tmpl, jsonString(got), jsonString(want))
		}
	}
	for _, bad := range []string{"{{ 1 +", "{{ }}", "{{ (( }}"} {
		if graphExpressions.Check(bad) == nil {
			t.Errorf("%q passed the check", bad)
		}
	}
	if _, err := graphExpressions.Eval("{{ while (true) {} }}", s); err == nil {
		t.Error("a stuck expression ran")
	}
	p, err := evalParams(map[string]any{"x": "{{ $json.n }}", "list": []any{"{{ $json.name }}", 3.0}}, s)
	if err != nil || jsonString(p) != `{"list":["ann",3],"x":2}` {
		t.Fatalf("params %s %v", jsonString(p), err)
	}
}

func TestItemsOf(t *testing.T) {
	for _, tc := range []struct {
		in   any
		want string
	}{
		{map[string]any{"a": 1.0}, `[{"json":{"a":1}}]`},
		{[]any{map[string]any{"a": 1.0}, map[string]any{"a": 2.0}}, `[{"json":{"a":1}},{"json":{"a":2}}]`},
		{[]any{1.0, 2.0}, `[{"json":{"result":[1,2]}}]`},
		{"x", `[{"json":{"result":"x"}}]`},
		{nil, `[]`},
	} {
		if got := jsonString(itemsOf(tc.in)); got != tc.want {
			t.Errorf("itemsOf(%v) = %s, want %s", tc.in, got, tc.want)
		}
	}
	out, _, err := normalizeItems([][]Item{{{}, {}}}, [][]Item{items(map[string]any{}, map[string]any{})})
	if err != nil || jsonString(out) != `[[{"json":{},"pairedItem":[{"item":0}]},{"json":{},"pairedItem":[{"item":1}]}]]` {
		t.Fatalf("normalize %s %v", jsonString(out), err)
	}
	big := Item{JSON: map[string]any{"s": strings.Repeat("x", maxItemBytes)}}
	if _, _, err := normalizeItems([][]Item{{big}}, nil); err == nil {
		t.Fatal("an item over 1 MiB passed")
	}
}

func TestMerge(t *testing.T) {
	left := items(map[string]any{"id": 1.0, "a": "x"}, map[string]any{"id": 2.0, "a": "y"}, map[string]any{"id": 3.0, "a": "z"})
	right := items(map[string]any{"id": 2.0, "b": "Y"}, map[string]any{"id": 4.0, "b": "W"})
	run := func(params map[string]any, arrived int) string {
		t.Helper()
		c := &NodeCall{Node: &Node{Type: "core.merge", Parameters: params}, Inputs: [][]Item{left, right}, Arrived: arrived}
		out, err := merge(c)
		if err != nil {
			t.Fatalf("%v: %v", params, err)
		}
		return jsonString(jsonOf(out[0]))
	}
	for _, tc := range []struct {
		params map[string]any
		want   string
	}{
		{map[string]any{"mode": "append"}, `[{"a":"x","id":1},{"a":"y","id":2},{"a":"z","id":3},{"b":"Y","id":2},{"b":"W","id":4}]`},
		{map[string]any{"mode": "combineByPosition"}, `[{"a":"x","b":"Y","id":2},{"a":"y","b":"W","id":4}]`},
		{map[string]any{"mode": "combineByPosition", "join": "left"}, `[{"a":"x","b":"Y","id":2},{"a":"y","b":"W","id":4},{"a":"z","id":3}]`},
		{map[string]any{"mode": "combineByKey", "field1": "id"}, `[{"a":"y","b":"Y","id":2}]`},
		{map[string]any{"mode": "combineByKey", "field1": "id", "join": "left"}, `[{"a":"x","id":1},{"a":"y","b":"Y","id":2},{"a":"z","id":3}]`},
		{map[string]any{"mode": "combineByKey", "field1": "id", "join": "outer"}, `[{"a":"x","id":1},{"a":"y","b":"Y","id":2},{"a":"z","id":3},{"b":"W","id":4}]`},
		{map[string]any{"mode": "chooseInput", "choose": 2.0}, `[{"b":"Y","id":2},{"b":"W","id":4}]`},
	} {
		if got := run(tc.params, 0); got != tc.want {
			t.Errorf("%v = %s\nwant %s", tc.params, got, tc.want)
		}
	}
	if got := run(map[string]any{"mode": "allCombinations"}, 0); strings.Count(got, "{") != 6 {
		t.Errorf("allCombinations %s", got)
	}
	if got := run(map[string]any{"mode": "firstArrived"}, 1); got != `[{"b":"Y","id":2},{"b":"W","id":4}]` {
		t.Errorf("firstArrived %s", got)
	}
	// Merged items pair to their inputs.
	c := &NodeCall{Node: &Node{Type: "core.merge", Parameters: map[string]any{"mode": "append"}}, Inputs: [][]Item{left, right}}
	out, _ := merge(c)
	if p := out[0][3].PairedItem; len(p) != 1 || p[0].Input != 1 || p[0].Item != 0 {
		t.Errorf("pairing %+v", p)
	}
}

func TestConvert(t *testing.T) {
	script := func(id, expr string) Step {
		return Step{ID: id, Value: ModuleValue{Type: "rawscript", Language: "deno", Content: "export function main(x: any) { return x; }",
			InputTransforms: map[string]InputTransform{"x": {Type: "javascript", Expr: expr}}}}
	}
	def := OpenFlow{Summary: "Converted", Value: FlowValue{Modules: []Step{
		script("a", "flow_input.n"),
		{ID: "loop", Value: ModuleValue{Type: "forloopflow", Iterator: &InputTransform{Type: "javascript", Expr: "flow_input.names"},
			Modules: []Step{script("greet", "flow_input.iter.value")}}},
		{ID: "br", Value: ModuleValue{Type: "branchone", Branches: []Branch{{Expr: "results.a > 1", Modules: []Step{script("big", "1")}}},
			Default: []Step{script("small", "2")}}},
		script("last", "results.br"),
	}}}
	conv := Convert(def)
	if len(conv.Problems) > 0 {
		t.Fatalf("problems %v", conv.Problems)
	}
	if err := checkGraph(&conv.Graph); err != nil {
		t.Fatalf("converted graph: %v", err)
	}
	types := map[string]string{}
	for _, n := range conv.Graph.Nodes {
		types[n.ID] = n.Type
	}
	for id, typ := range map[string]string{"start": "trigger.manual", "a": "core.code", "loop_split": "core.splitOut", "greet": "core.code",
		"loop": "core.aggregate", "br_switch": "core.switch", "big": "core.code", "small": "core.code", "br": "core.merge", "last": "core.code"} {
		if types[id] != typ {
			t.Errorf("node %s is %q, want %s (%v)", id, types[id], typ, types)
		}
	}
	if n := conv.Graph.node("greet"); n.Settings.Mode != "perItem" {
		t.Errorf("loop body runs %q", n.Settings.Mode)
	}
	if !strings.Contains(jsonString(conv.Graph.node("greet").Parameters), "$iter.value") {
		t.Errorf("loop expression %s", jsonString(conv.Graph.node("greet").Parameters))
	}

	// What a graph cannot express stops the conversion.
	for _, def := range []OpenFlow{
		{Value: FlowValue{EarlyReturn: "a", Modules: []Step{script("a", "1")}}},
		{Value: FlowValue{Modules: []Step{{ID: "w", Value: ModuleValue{Type: "whileloopflow", Modules: []Step{script("a", "1")}}}}}},
	} {
		if conv := Convert(def); len(conv.Problems) == 0 {
			t.Errorf("converted %+v", def.Value)
		}
	}
}
