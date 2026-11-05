package flows

import (
	"strings"
	"testing"
)

func TestCodeJavaScript(t *testing.T) {
	in := []Item{{JSON: map[string]any{"n": 1.0}}, {JSON: map[string]any{"n": 2.0}}}
	run := func(params map[string]any) (string, error) {
		out, err := runOne(t, "core.code", params, in)
		if err != nil {
			return "", err
		}
		return jsonString(jsonOf(out[0])), nil
	}
	cases := []struct {
		params map[string]any
		want   string
	}{
		{map[string]any{"code": defaultScript}, `[{"checked":true,"n":1},{"checked":true,"n":2}]`},
		{map[string]any{"code": `return {total: $input.all().reduce((s, i) => s + i.json.n, 0)};`}, `[{"total":3}]`},
		{map[string]any{"run": "each", "code": `return {double: $json.n * 2, index: $itemIndex};`}, `[{"double":2,"index":0},{"double":4,"index":1}]`},
		{map[string]any{"run": "each", "code": `return [$input.item.json, {copy: true}];`}, `[{"n":1},{"copy":true},{"n":2},{"copy":true}]`},
		{map[string]any{"code": `return items.filter(i => i.json.n > 1);`}, `[{"n":2}]`},
		{map[string]any{"code": `return [{json: {a: 1}, pairedItem: 1}];`}, `[{"a":1}]`},
		{map[string]any{"code": `return null;`}, `[]`},
		{map[string]any{"code": `return {when: DateTime.fromISO("2026-01-02T03:04:05Z").toFormat("yyyy-MM-dd")};`}, `[{"when":"2026-01-02"}]`},
		{map[string]any{"code": "const t = `{{ not an expression }}`; return {t};"}, `[{"t":"{{ not an expression }}"}]`},
		{map[string]any{"code": `return {flow: $flow.name};`}, `[{"flow":"Test"}]`},
	}
	for _, c := range cases {
		got, err := run(c.params)
		if err != nil || got != c.want {
			t.Errorf("%v: %s %v, want %s", c.params["code"], got, err, c.want)
		}
	}
	out, _ := runOne(t, "core.code", map[string]any{"run": "each", "code": `return {i: $itemIndex};`}, in)
	if out[0][1].PairedItem[0].Item != 1 {
		t.Fatalf("each pairs with its item: %v", out[0][1].PairedItem)
	}
	out, _ = runOne(t, "core.code", map[string]any{"code": `return [{json: {a: 1}, pairedItem: 1}];`}, in)
	if out[0][0].PairedItem[0].Item != 1 {
		t.Fatalf("pairedItem: %v", out[0][0].PairedItem)
	}

	fails := []struct{ code, want string }{
		{`throw new Error("nope");`, "nope (line 1)"},
		{"const a = 1;\nnull.x;", "line 2"},
		{`return 5;`, "returned the number 5; return an object"},
		{`return [1];`, "entry 0 is the number 1"},
		{`while (true) {}`, "took over 1s"},
		{`return require("fs");`, "require is not defined"},
		{`return fetch("http://example.com");`, "fetch is not defined"},
		{`setTimeout(() => {}, 1);`, "setTimeout is not defined"},
		{`function f() { f(); } f();`, "nest more than"},
	}
	for _, f := range fails {
		_, err := run(map[string]any{"code": f.code, "timeout": 1.0})
		if err == nil || !strings.Contains(err.Error(), f.want) {
			t.Errorf("%s: %v, want %q", f.code, err, f.want)
		}
	}

	for params, want := range map[*map[string]any]string{
		{"code": "return {"}:                      "does not compile",
		{"code": ""}:                              "write the script",
		{"code": "return 1", "timeout": 600.0}:    "1 to 60 seconds",
		{"code": "return 1", "run": "sometimes"}:  "run",
		{"code": "return 1", "mode": "elsewhere"}: "javascript or in a runtime",
		{"code": "return $secrets.x"}:             "secrets are never readable",
	} {
		if p := checkProblems("core.code", *params); !strings.Contains(p, want) {
			t.Errorf("check %v: %q, want %q", *params, p, want)
		}
	}
	// Nodes saved before modes existed name a language and keep running in
	// a runtime.
	if m := codeMode(&Node{Parameters: map[string]any{"language": "python3", "code": "x"}}); m != "runtime" {
		t.Fatalf("legacy mode: %s", m)
	}
}

func TestCodeConsoleAndNodes(t *testing.T) {
	g := &Graph{Nodes: []Node{
		{ID: "start", Name: "Start", Type: "trigger.manual"},
		{ID: "set", Name: "Make", Type: "core.set", Parameters: map[string]any{"mode": "json", "json": `{{ {list: [1, 2, 3]} }}`}},
		{ID: "split", Name: "Split", Type: "core.splitOut", Parameters: map[string]any{"field": "list"}},
		{ID: "code", Name: "Code", Type: "core.code", Parameters: map[string]any{"run": "each",
			"code": `console.log("item", $itemIndex, {v: $json.value}); return {v: $json.value, all: $("Make").first().json.list.length};`}},
	}, Edges: []Edge{{ID: "e1", Source: "start", Target: "set"}, {ID: "e2", Source: "set", Target: "split"}, {ID: "e3", Source: "split", Target: "code"}}}
	var log strings.Builder
	r := testGraphRun(t, g)
	r.out = &log
	if err := r.execute(t.Context(), startTrigger(g, ""), Item{JSON: map[string]any{}}); err != nil {
		t.Fatal(err)
	}
	if got := outputOf(r, "code", 0); got != `[{"all":3,"v":1},{"all":3,"v":2},{"all":3,"v":3}]` {
		t.Fatalf("code: %s", got)
	}
	if !strings.Contains(log.String(), `Code: console: item 2 {"v":3}`) {
		t.Fatalf("console: %s", log.String())
	}
}
