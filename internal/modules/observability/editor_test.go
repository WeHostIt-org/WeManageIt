package observability

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestCheckQuery(t *testing.T) {
	for _, c := range []struct {
		lang, q   string
		valid     bool
		start     int
		formatted string
	}{
		{"promql", `sum by(job)(rate(x[5m]))`, true, 0, `sum by (job) (rate(x[5m]))`},
		{"promql", `rate(x[$__rate_interval])`, true, 0, ""},
		{"promql", `x{job="$job"} offset $shift`, true, 0, ""},
		{"promql", `topk($n, x)`, true, 0, ""},
		{"promql", `sum(rate(x[5m])`, false, 14, ""},
		{"promql", `nope(x)`, false, 0, ""},
		{"logql", `  {app="x"} |= "a"  | json`, true, 0, `{app="x"} |= "a" | json`},
		{"logql", `  {app="x"} | json a=`, false, 20, ""},
		{"traceql", `{ name = "a" && duration > 1s }`, true, 0, `{ name = "a" && duration > 1s }`},
		{"traceql", `{ name = "a" && }`, false, 16, ""},
		{"traceql", ``, true, 0, ""},
	} {
		res, ok := checkQuery(c.lang, c.q)
		if !ok || res.Valid != c.valid {
			t.Errorf("%s %q: %+v", c.lang, c.q, res)
			continue
		}
		if !c.valid {
			if res.Problem == nil || res.Problem.Start != c.start || res.Problem.End <= res.Problem.Start || strings.Contains(res.Problem.Message, "at character") {
				t.Errorf("%s %q: problem %+v, want start %d", c.lang, c.q, res.Problem, c.start)
			}
			continue
		}
		if res.Formatted != c.formatted {
			t.Errorf("%s %q: formatted %q, want %q", c.lang, c.q, res.Formatted, c.formatted)
		}
	}
	if withoutVariables(`a[$__interval] + ${x:raw} + "$y"`) != `a[5m         ] + 1        + "$y"` {
		t.Errorf("stand-ins %q", withoutVariables(`a[$__interval] + ${x:raw} + "$y"`))
	}
}

func TestEditorEndpoints(t *testing.T) {
	m, _ := testModule(t)
	private, _ := mux(m)
	w := call(t, private, "POST", "/api/observe/editor/check", map[string]any{"language": "promql", "query": "sum(x", "format": true}, viewerUser, nil)
	var res EditorCheck
	if json.Unmarshal(w.Body.Bytes(), &res); w.Code != 200 || res.Valid || res.Problem == nil {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	if w := call(t, private, "POST", "/api/observe/editor/check", map[string]any{"language": "sql", "query": "x"}, viewerUser, nil); w.Code != 400 {
		t.Errorf("unknown language: %d", w.Code)
	}
	big := strings.Repeat("x", 70<<10)
	if w := call(t, private, "POST", "/api/observe/editor/check", map[string]any{"language": "promql", "query": big}, viewerUser, nil); w.Code < 400 {
		t.Errorf("oversized body: %d", w.Code)
	}
	for _, lang := range []string{"promql", "logql", "traceql"} {
		w := call(t, private, "GET", "/api/observe/editor/functions?language="+lang, nil, viewerUser, nil)
		var fns []EditorFunction
		if json.Unmarshal(w.Body.Bytes(), &fns); w.Code != 200 || len(fns) < 10 {
			t.Errorf("%s: %d %d functions", lang, w.Code, len(fns))
		}
	}
}
