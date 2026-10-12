package flows

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestEvaluate(t *testing.T) {
	vars := map[string]any{"flow_input": map[string]any{"names": []any{"a", "b"}, "iter": map[string]any{"index": 1.0}}, "results": map[string]any{"x": map[string]any{"n": 2.0}}}
	for expr, want := range map[string]string{
		"flow_input.names.map((n) => n.toUpperCase())": `["A","B"]`,
		"results.x.n * flow_input.iter.index + 1":      `3`,
		"({a: 1, b: [true, null]})":                    `{"a":1,"b":[true,null]}`,
		"undefined":                                    `null`,
		"`${flow_input.names.length} names`":           `"2 names"`,
	} {
		got, err := evaluate(expr, vars)
		b, _ := json.Marshal(got)
		if err != nil || string(b) != want {
			t.Errorf("%s = %s (%v), want %s", expr, b, err, want)
		}
	}
	start := time.Now()
	if _, err := evaluate("(() => { while (true) {} })()", nil); err == nil || !strings.Contains(err.Error(), "took over a second") || time.Since(start) > 3*time.Second {
		t.Fatalf("runaway expression: %v", err)
	}
	if _, err := evaluate("results.missing.field", vars); err == nil || !strings.Contains(err.Error(), "TypeError") {
		t.Fatalf("error %v", err)
	}
	if ok, err := truthy("results.x.n > 1", vars); !ok || err != nil {
		t.Fatal("truthy")
	}
	if err := compile("results.a >"); err == nil {
		t.Fatal("bad syntax compiled")
	}
}

func TestCheck(t *testing.T) {
	good := OpenFlow{Value: FlowValue{EarlyReturn: "a", Modules: []Step{
		{ID: "a", Value: ModuleValue{Type: "rawscript", Language: "python3", Content: "def main(): pass"}},
		{ID: "loop", Value: ModuleValue{Type: "forloopflow", Iterator: &InputTransform{Type: "javascript", Expr: "[1,2]"}, Modules: []Step{
			{ID: "inner", Value: ModuleValue{Type: "identity"}},
		}}},
	}, Groups: []Group{{ID: "g", Summary: "Start", Modules: []string{"a", "loop"}}}}}
	if err := check(&good); err != nil {
		t.Fatal(err)
	}
	bad := OpenFlow{Value: FlowValue{EarlyReturn: "inner", Modules: []Step{
		{ID: "A", Value: ModuleValue{Type: "rawscript", Language: "cobol"}},
		{ID: "b", Value: ModuleValue{Type: "branchone"}},
		{ID: "c", Timeout: -1, CacheTTL: 99999999, Value: ModuleValue{Type: "script"},
			Retry: &Retry{Exponential: &ExponentialRetry{Attempts: 3, Multiplier: 50}}, Sleep: &InputTransform{Type: "static", Value: 1e9}},
		{ID: "c", Value: ModuleValue{Type: "teleport"}},
	}, Groups: []Group{{Summary: "G", Modules: []string{"nope"}}}}}
	err := check(&bad)
	var p *Problems
	if err == nil || !jsonAs(err, &p) {
		t.Fatalf("check %v", err)
	}
	all := strings.Join(p.List, "\n")
	for _, want := range []string{"Step IDs are lower-case", "unknown language", "write the script", "give 1 to 32 branches", "choose the Action", "timeout is at most", "cache results", "exponential retries", "sleep 0 to", "Two steps have the ID c", "unknown step type", "Early return names inner", "names a step that does not exist"} {
		if !strings.Contains(all, want) {
			t.Errorf("missing %q in:\n%s", want, all)
		}
	}
	if rt, err := runtimeOf(ModuleValue{Language: "postgresql"}); rt != "sql" || err != nil {
		t.Fatal("sql language")
	}
	if rt, err := runtimeOf(ModuleValue{Language: "python3", Runtime: "browser"}); rt != "browser" || err != nil {
		t.Fatal("runtime override")
	}
}

func jsonAs(err error, p **Problems) bool {
	v, ok := err.(*Problems)
	*p = v
	return ok
}

func TestFailureReason(t *testing.T) {
	out := "Execution started. You may leave this page.\nRunning Action \"x\"\nerror: Uncaught (in promise) Error: kaboom\n    at main (file:///action.ts:1:30)\nAction exited with status 1\n\nExecution failed."
	if got := failureReason(out); got != "error: Uncaught (in promise) Error: kaboom" {
		t.Fatalf("got %q", got)
	}
}
