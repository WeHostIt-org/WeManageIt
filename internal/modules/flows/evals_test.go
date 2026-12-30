package flows

import (
	"bytes"
	"context"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestScoreChecks(t *testing.T) {
	out := map[string]any{"priority": "high", "reply": "Restarted the web Stack.", "count": 4.2, "meta": map[string]any{"a": 1, "b": 2}}
	want := map[string]any{"priority": "high", "reply": "restarted", "count": 4, "meta": map[string]any{"a": 1}}
	for _, c := range []struct {
		check EvalCheck
		score float64
	}{
		{EvalCheck{Kind: "equals", Field: "priority"}, 1},
		{EvalCheck{Kind: "equals", Field: "reply"}, 0},
		{EvalCheck{Kind: "contains", Field: "reply"}, 1},
		{EvalCheck{Kind: "regex", Field: "reply", Value: `Stack\.$`}, 1},
		{EvalCheck{Kind: "regex", Field: "reply", Value: `(`}, 0},
		{EvalCheck{Kind: "includes", Field: "meta"}, 1},
		{EvalCheck{Kind: "includes"}, 0},
		{EvalCheck{Kind: "number", Field: "count", Value: 0.5}, 1},
		{EvalCheck{Kind: "number", Field: "count", Value: 0.1}, 0},
		{EvalCheck{Kind: "duration", Value: 5}, 1},
		{EvalCheck{Kind: "equals", Field: "missing"}, 0},
	} {
		if got := scoreCheck(c.check, out, want, 2*time.Second); got.Score != c.score {
			t.Errorf("%+v: %+v, want %v", c.check, got, c.score)
		}
	}
	checks := []EvalCheck{{Kind: "equals", Weight: 3}, {Kind: "contains", Weight: 0}}
	if s := evalScore(checks, []EvalCheckResult{{Score: 1}, {Score: 0}}); s != 0.75 {
		t.Fatalf("score = %v", s)
	}
}

// A Custom Code check scores with its own script.
func TestScoreCode(t *testing.T) {
	res := EvalResult{State: "done", Output: map[string]any{"text": "Restarted web", "steps": []any{1, 2, 3}}, DurationMs: 1500}
	c := EvalCase{Input: map[string]any{"service": "web"}, Expected: map[string]any{"max": 4}}
	for _, x := range []struct {
		code   string
		score  float64
		detail string
	}{
		{`return output.text.includes(input.service)`, 1, "passed"},
		{`return output.steps.length > expected.max`, 0, "failed"},
		{`return 0.25`, 0.25, "0.25"},
		{`return {score: output.steps.length / 4, reason: "used " + output.steps.length + " steps"}`, 0.75, "used 3 steps"},
		{`return {score: 7}`, 1, "1.00"},
		{`return seconds < 2 && state === "done"`, 1, "passed"},
		{`throw new Error("no text")`, 0, "no text"},
		{`return "good"`, 0, "return true, false"},
		{`const x = 1;`, 0, "return true, false"},
	} {
		got := scoreCode(context.Background(), EvalCheck{Kind: "code", Value: x.code}, c, res)
		if got.Score != x.score || !strings.Contains(got.Detail, x.detail) {
			t.Errorf("%s: %+v, want %v %q", x.code, got, x.score, x.detail)
		}
	}
	if p := checkEvalConfig(&EvalConfig{Checks: []EvalCheck{{Kind: "code", Value: "return ("}}}, "flow", nil); len(p) != 1 || !strings.Contains(p[0], "does not compile") {
		t.Fatalf("a broken script: %v", p)
	}
}

func TestChangesThings(t *testing.T) {
	for _, c := range []struct {
		n    Node
		want bool
	}{
		{Node{Type: "core.http", Parameters: map[string]any{"method": "GET"}}, false},
		{Node{Type: "core.http", Parameters: map[string]any{"method": "POST"}}, true},
		{Node{Type: "wmi.inventory"}, false},
		{Node{Type: "wmi.slo"}, false},
		{Node{Type: "wmi.readiness"}, false},
		{Node{Type: "wmi.stack", Parameters: map[string]any{"operation": "status"}}, false},
		{Node{Type: "wmi.stack", Parameters: map[string]any{"operation": "deploy"}}, true},
		{Node{Type: "wmi.action"}, true},
		{Node{Type: "core.subflow"}, true},
		{Node{Type: "core.set"}, false},
		{Node{Type: "core.sendEmail"}, true},
		{Node{Type: "core.writeFile"}, true},
		{Node{Type: "core.readFile"}, false},
		{Node{Type: "core.database"}, true},
		{Node{Type: "core.database", Parameters: map[string]any{"operation": "executeQuery"}}, true},
		{Node{Type: "core.database", Parameters: map[string]any{"operation": "select"}}, false},
		{Node{Type: "core.database", Parameters: map[string]any{"operation": "insert"}}, true},
		{Node{Type: "core.objectStorage"}, false},
		{Node{Type: "core.objectStorage", Parameters: map[string]any{"operation": "getObject"}}, false},
		{Node{Type: "core.objectStorage", Parameters: map[string]any{"operation": "putObject"}}, true},
		{Node{Type: "core.objectStorage", Parameters: map[string]any{"operation": "deleteObject"}}, true},
	} {
		if got := changesThings(&c.n); got != c.want {
			t.Errorf("%s %v: %v, want %v", c.n.Type, c.n.Parameters, got, c.want)
		}
	}
	p := &EvalPlan{Allowed: []string{"allowed"}}
	if p.skip(&Node{ID: "allowed", Type: "wmi.action"}) != "" || p.skip(&Node{ID: "x", Type: "core.approval"}) == "" {
		t.Fatal("skip")
	}
	var none *EvalPlan
	if none.skip(&Node{Type: "wmi.action"}) != "" {
		t.Fatal("no evaluation skips nothing")
	}
}

func TestEvalGraphForANode(t *testing.T) {
	g := agentGraph(nil, adder())
	g.PinData = map[string][]Item{"add": {{JSON: map[string]any{"sum": 3}}}, "agent": {{JSON: map[string]any{}}}}
	out, err := evalGraph(*g, "agent")
	if err != nil {
		t.Fatal(err)
	}
	if err := checkGraph(&out); err != nil {
		t.Fatal(err)
	}
	if len(out.Nodes) != 3 || out.Nodes[0].Type != "trigger.manual" || out.node("start") != nil || len(out.PinData) != 1 {
		t.Fatalf("graph = %+v", out)
	}
	if _, err := evalGraph(*g, "gone"); err == nil {
		t.Fatal("a missing node is an error")
	}
}

// An evaluation run skips a POST request and passes its items through.
func TestEvaluationSkipsChanges(t *testing.T) {
	g := &Graph{Nodes: []Node{
		{ID: "start", Name: "Start", Type: "trigger.manual"},
		{ID: "post", Name: "Post", Type: "core.http", Parameters: map[string]any{"method": "POST", "url": "http://127.0.0.1:1/never"}},
		{ID: "done", Name: "Done", Type: "core.noop"},
	}, Edges: []Edge{{ID: "a", Source: "start", Target: "post"}, {ID: "b", Source: "post", Target: "done"}}}
	if err := checkGraph(g); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	r := newGraphRun(&Module{}, plan{Name: "Test", FlowID: "flow", WorkspaceID: "ws", Graph: g, Test: true, Evaluation: &EvalPlan{}}, g, "",
		map[string]any{"x": 1}, &graphStore{recs: map[string]*nodeRec{}})
	runs++
	id := fmt.Sprintf("00000000-0000-0000-0000-%012d", runs)
	r.id, r.parent, r.out, r.logMu = id, id, &out, &sync.Mutex{}
	if err := r.execute(context.Background(), startTrigger(g, ""), Item{JSON: map[string]any{"x": 1}}); err != nil {
		t.Fatal(err)
	}
	if got := r.rec("done").outputs[0]; len(got) != 1 || got[0].JSON["x"] != 1 {
		t.Fatalf("done = %v", jsonOf(got))
	}
	if !strings.Contains(out.String(), "Post: ") {
		t.Fatalf("log = %s", out.String())
	}
}
