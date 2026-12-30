package flows

import (
	"encoding/json"
	"fmt"
	"math"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"time"
)

// Evaluations (docs/FLOW-EVALUATIONS.md) run a dataset of test cases
// through a Flow, or through one of its AI Agent or LLM Call nodes, score
// each output with the Evaluation's checks, and keep the scores with the
// Flow version they ran against. Cases run as test runs; nodes that
// change things are skipped unless the Evaluation allows them, and
// Approval and Wait nodes pass their items straight on. Nothing is
// deleted: Evaluations and cases are archived.

const schemaEvals = `
CREATE TABLE IF NOT EXISTS flow_evaluations (
 id uuid PRIMARY KEY, flow_id uuid NOT NULL, workspace_id uuid NOT NULL, name text NOT NULL,
 description text NOT NULL DEFAULT '', target text NOT NULL DEFAULT 'flow', config jsonb NOT NULL DEFAULT '{}',
 created_by text NOT NULL DEFAULT '', created_at timestamptz NOT NULL DEFAULT now(),
 updated_by text NOT NULL DEFAULT '', updated_at timestamptz NOT NULL DEFAULT now(), archived_at timestamptz
);
CREATE INDEX IF NOT EXISTS flow_evaluations_flow ON flow_evaluations(flow_id) WHERE archived_at IS NULL;
CREATE TABLE IF NOT EXISTS flow_eval_cases (
 id uuid PRIMARY KEY, evaluation_id uuid NOT NULL, name text NOT NULL, data text NOT NULL, position integer NOT NULL DEFAULT 0,
 updated_by text NOT NULL DEFAULT '', updated_at timestamptz NOT NULL DEFAULT now(), archived_at timestamptz
);
CREATE INDEX IF NOT EXISTS flow_eval_cases_eval ON flow_eval_cases(evaluation_id, position) WHERE archived_at IS NULL;
CREATE TABLE IF NOT EXISTS flow_eval_runs (
 id uuid PRIMARY KEY, evaluation_id uuid NOT NULL, flow_id uuid NOT NULL, version integer NOT NULL, target text NOT NULL,
 state text NOT NULL, started_by text NOT NULL DEFAULT '', started_at timestamptz NOT NULL DEFAULT now(),
 heartbeat timestamptz NOT NULL DEFAULT now(), finished_at timestamptz,
 total integer NOT NULL DEFAULT 0, done integer NOT NULL DEFAULT 0, passed integer NOT NULL DEFAULT 0,
 score double precision, cost_micros bigint NOT NULL DEFAULT 0, unpriced boolean NOT NULL DEFAULT false, error text NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS flow_eval_runs_eval ON flow_eval_runs(evaluation_id, started_at DESC);
CREATE TABLE IF NOT EXISTS flow_eval_results (
 run_id uuid NOT NULL, case_id uuid NOT NULL, position integer NOT NULL DEFAULT 0, case_name text NOT NULL DEFAULT '',
 job_id text NOT NULL DEFAULT '', state text NOT NULL, data text NOT NULL DEFAULT '', score double precision NOT NULL DEFAULT 0,
 passed boolean NOT NULL DEFAULT false, duration_ms bigint NOT NULL DEFAULT 0, error text NOT NULL DEFAULT '',
 PRIMARY KEY(run_id, case_id)
);
ALTER TABLE flow_eval_runs ADD COLUMN IF NOT EXISTS unsaved boolean NOT NULL DEFAULT false;`

// Limits.
const (
	maxEvalCases     = 500
	maxEvalChecks    = 20
	evalParallelism  = 4
	evalCaseTimeout  = 10 * time.Minute
	defaultPassMark  = 0.8
	defaultJudgeName = "claude-haiku-5-5"
)

// Check kinds.
var evalCheckKinds = []string{"equals", "contains", "regex", "includes", "number", "duration", "code", "judge"}

// Evaluation is a dataset of test cases for a Flow, and how to score them.
type Evaluation struct {
	ID          string `json:"id"`
	FlowID      string `json:"flowId"`
	WorkspaceID string `json:"workspaceId"`
	Name        string `json:"name"`
	Description string `json:"description"`
	// Target is "flow", or the ID of the AI Agent or LLM Call node the
	// cases run through.
	Target string `json:"target"`
	EvalConfig
	Cases     int       `json:"cases"`
	LastRun   *EvalRun  `json:"lastRun,omitempty"`
	UpdatedAt time.Time `json:"updatedAt"`
	UpdatedBy string    `json:"updatedBy"`
}

// EvalConfig is an Evaluation's checks and settings.
type EvalConfig struct {
	Checks []EvalCheck `json:"checks"`
	// PassMark is the score a case passes at, 0 to 1; 0 is 0.8.
	PassMark float64 `json:"passMark"`
	// Allowed are nodes that run although they change things.
	Allowed []string `json:"allowed"`
	// Judge is the model AI Judge checks use.
	Judge *EvalJudge `json:"judge,omitempty"`
}

// EvalJudge is an AI Judge's model: a model provider Credential and a model.
type EvalJudge struct {
	Credential string `json:"credential"`
	Model      string `json:"model"`
}

// EvalCheck scores an output from 0 to 1. Field is a dotted path into the
// output (and the expected output); empty is all of it. Value is a
// Regex's pattern, a Number Within's tolerance, a Finished Within's
// seconds, a Custom Code's script, or an AI Judge's rubric; the other kinds compare with the
// case's expected output.
type EvalCheck struct {
	Kind   string  `json:"kind"`
	Field  string  `json:"field,omitempty"`
	Value  any     `json:"value,omitempty"`
	Weight float64 `json:"weight"`
}

// EvalCase is one test case: the trigger's (or node's) input, and the
// output expected.
type EvalCase struct {
	ID        string         `json:"id"`
	Name      string         `json:"name"`
	Input     map[string]any `json:"input"`
	Expected  any            `json:"expected"`
	Notes     string         `json:"notes,omitempty"`
	Position  int            `json:"position"`
	UpdatedAt time.Time      `json:"updatedAt"`
	UpdatedBy string         `json:"updatedBy"`
}

// EvalRun is one run of an Evaluation against a Flow version.
type EvalRun struct {
	ID           string `json:"id"`
	EvaluationID string `json:"evaluationId"`
	FlowID       string `json:"flowId"`
	Version      int    `json:"version"`
	// Unsaved marks a run of the editor's graph, changed since Version.
	Unsaved    bool       `json:"unsaved"`
	Target     string     `json:"target"`
	State      string     `json:"state"`
	StartedBy  string     `json:"startedBy"`
	StartedAt  time.Time  `json:"startedAt"`
	FinishedAt *time.Time `json:"finishedAt,omitempty"`
	Total      int        `json:"total"`
	Done       int        `json:"done"`
	Passed     int        `json:"passed"`
	Score      *float64   `json:"score"`
	CostUSD    *float64   `json:"costUsd"`
	Error      string     `json:"error,omitempty"`
	// Results are its cases' results, on GET of one run.
	Results []EvalResult `json:"results,omitempty"`
}

// EvalResult is one case's result in a run.
type EvalResult struct {
	CaseID     string            `json:"caseId"`
	CaseName   string            `json:"caseName"`
	JobID      string            `json:"jobId,omitempty"`
	State      string            `json:"state"`
	Output     any               `json:"output,omitempty"`
	Expected   any               `json:"expected,omitempty"`
	Score      float64           `json:"score"`
	Passed     bool              `json:"passed"`
	Checks     []EvalCheckResult `json:"checks"`
	DurationMs int64             `json:"durationMs"`
	Error      string            `json:"error,omitempty"`
	// micros and unpriced are what its model calls cost, for the run's total.
	micros   int64
	unpriced bool
}

// EvalCheckResult is what one check scored, and why.
type EvalCheckResult struct {
	Kind   string  `json:"kind"`
	Field  string  `json:"field,omitempty"`
	Score  float64 `json:"score"`
	Detail string  `json:"detail"`
}

// EvalPlan marks a run as an evaluation's: nodes that change things are
// skipped unless Allowed lists them.
type EvalPlan struct {
	Allowed []string `json:"allowed,omitempty"`
}

// checkEvalConfig reports what is wrong with an Evaluation's settings, on
// a Flow's graph.
func checkEvalConfig(c *EvalConfig, target string, g *Graph) []string {
	var out []string
	if c.PassMark < 0 || c.PassMark > 1 {
		out = append(out, "The pass mark is 0 to 1")
	}
	if len(c.Checks) == 0 {
		out = append(out, "Add at least one check")
	}
	if len(c.Checks) > maxEvalChecks {
		out = append(out, fmt.Sprintf("Use at most %d checks", maxEvalChecks))
	}
	judge := false
	for i, ch := range c.Checks {
		n := fmt.Sprintf("Check %d", i+1)
		if !slices.Contains(evalCheckKinds, ch.Kind) {
			out = append(out, n+": choose a kind of check")
			continue
		}
		if ch.Weight < 0 || ch.Weight > 100 {
			out = append(out, n+": the weight is 0 to 100")
		}
		switch ch.Kind {
		case "regex":
			if _, err := regexp.Compile(str(ch.Value)); err != nil || str(ch.Value) == "" {
				out = append(out, n+": enter a valid regular expression")
			}
		case "number", "duration":
			if v, ok := num(ch.Value); !ok || v < 0 {
				out = append(out, n+": enter a number of 0 or more")
			}
		case "code":
			if strings.TrimSpace(str(ch.Value)) == "" {
				out = append(out, n+": write the script that scores the output")
			} else if err := checkEvalCode(str(ch.Value)); err != nil {
				out = append(out, n+": "+err.Error())
			}
		case "judge":
			judge = true
			if strings.TrimSpace(str(ch.Value)) == "" {
				out = append(out, n+": describe what a good answer is")
			}
		}
	}
	if judge && (c.Judge == nil || c.Judge.Credential == "") {
		out = append(out, "AI Judge checks need a model Credential")
	}
	if g != nil {
		if target != "flow" {
			n := g.node(target)
			if n == nil || n.Type != "ai.agent" && n.Type != "ai.llm" {
				out = append(out, "Choose the Flow, or one of its AI Agent or LLM Call nodes")
			}
		}
		for _, id := range c.Allowed {
			if g.node(id) == nil {
				out = append(out, "A node allowed to run is no longer in the Flow")
				break
			}
		}
	}
	return out
}

// changesThings says whether a node changes something outside the run,
// so an evaluation skips it: WeManageIt nodes other than queries and
// Stack status, Run Flow, HTTP requests other than GET, HEAD and OPTIONS,
// Send Email, Write File, Database operations other than Select (a query
// may write), Object Storage operations other than reads, and plugin
// operations that are not reads.
func changesThings(n *Node) bool {
	t := typeOf(n.Type)
	if t == nil {
		return false
	}
	spec := t.Spec()
	if spec.Trigger {
		return false
	}
	switch {
	case n.Type == "wmi.inventory", n.Type == "wmi.observe.query", n.Type == "wmi.change.check", n.Type == "wmi.slo", n.Type == "wmi.readiness":
		return false
	case n.Type == "wmi.stack":
		return optionOr(n, "operation", "status") != "status"
	case spec.Group == "wmi", n.Type == "core.subflow", n.Type == coderType, n.Type == "core.sendEmail", n.Type == "core.writeFile", reachesOut(n):
		return true
	case n.Type == "ai.image":
		return optionOr(n, "store", "run") == "bucket"
	case n.Type == "core.database":
		return optionOr(n, "operation", "executeQuery") != "select"
	case n.Type == "core.objectStorage":
		switch optionOr(n, "operation", "listObjects") {
		case "listObjects", "getObject", "presignUrl":
			return false
		}
		return true
	case n.Type == "core.http":
		m := strings.ToUpper(optionOr(n, "method", "GET"))
		return m != "GET" && m != "HEAD" && m != "OPTIONS"
	case spec.Plugin != nil && len(spec.Operations) > 0:
		op := paramString(n, "operation")
		if op == "" {
			op = spec.Operations[0].ID
		}
		for _, o := range spec.Operations {
			if o.ID == op {
				return o.Action != "read"
			}
		}
		return true
	}
	return false
}

// reachesOut are the SSH, SFTP and Git nodes and the protocol nodes
// (protocolTypes, such as Redis): an evaluation never runs them, even reads and even when it allows the node, since they reach
// hosts outside WeManageIt.
func reachesOut(n *Node) bool {
	return n.Type == "core.ssh" || n.Type == "core.sftp" || n.Type == "core.git" || protocolTypes[n.Type]
}

// evalPasses are nodes an evaluation passes items straight through:
// nobody approves an evaluation, and it does not wait.
func evalPasses(n *Node) bool { return n.Type == "core.approval" || n.Type == "core.wait" }

// evalSkip says how an evaluation run treats a node: pass its items on
// with why, or run it ("").
func (p *EvalPlan) skip(n *Node) string {
	if p != nil && reachesOut(n) {
		return "not run in evaluations: it reaches hosts outside WeManageIt"
	}
	if p == nil || slices.Contains(p.Allowed, n.ID) {
		return ""
	}
	if evalPasses(n) {
		return "passed on in evaluations"
	}
	if changesThings(n) {
		return "not run in evaluations: it changes things"
	}
	return ""
}

// fieldOf is the value at a dotted path (a.b.0.c) of v; empty is v.
func fieldOf(v any, path string) (any, bool) {
	if path = strings.TrimSpace(path); path == "" {
		return v, true
	}
	for _, k := range strings.Split(path, ".") {
		switch t := v.(type) {
		case map[string]any:
			x, ok := t[k]
			if !ok {
				return nil, false
			}
			v = x
		case []any:
			var i int
			if _, err := fmt.Sscanf(k, "%d", &i); err != nil || i < 0 || i >= len(t) {
				return nil, false
			}
			v = t[i]
		default:
			return nil, false
		}
	}
	return v, true
}

// normJSON is v as JSON decodes it, so numbers compare equal whatever
// their Go type.
func normJSON(v any) any {
	b, err := json.Marshal(v)
	if err != nil {
		return v
	}
	var out any
	_ = json.Unmarshal(b, &out)
	return out
}

// textOf is a value as text: strings as they are, anything else as JSON.
func textOf(v any) string {
	if s, ok := v.(string); ok {
		return s
	}
	b, _ := json.Marshal(v)
	return string(b)
}

// includes says whether every field of want is in got with the same value,
// recursively; lists must match item by item.
func includes(got, want any) bool {
	wm, ok := want.(map[string]any)
	if !ok {
		return reflect.DeepEqual(got, want)
	}
	gm, ok := got.(map[string]any)
	if !ok {
		return false
	}
	for k, wv := range wm {
		gv, ok := gm[k]
		if !ok || !includes(gv, wv) {
			return false
		}
	}
	return true
}

// clip1 shortens a value for a check's detail.
func clip1(v any) string {
	s := textOf(v)
	if r := []rune(s); len(r) > 80 {
		return string(r[:80]) + "…"
	}
	return s
}

// scoreCheck scores one check that needs no model or script; judge and
// code checks are scored by the caller.
func scoreCheck(ch EvalCheck, output, expected any, duration time.Duration) EvalCheckResult {
	out := EvalCheckResult{Kind: ch.Kind, Field: ch.Field}
	got, have := fieldOf(normJSON(output), ch.Field)
	want, haveWant := fieldOf(normJSON(expected), ch.Field)
	pass := func(ok bool, yes, no string) EvalCheckResult {
		if ok {
			out.Score, out.Detail = 1, yes
		} else {
			out.Score, out.Detail = 0, no
		}
		return out
	}
	name := "output"
	if ch.Field != "" {
		name = ch.Field
	}
	switch ch.Kind {
	case "equals":
		if !haveWant {
			return pass(false, "", "the expected output has no "+name)
		}
		return pass(have && reflect.DeepEqual(got, want), name+" matches",
			fmt.Sprintf("%s: expected %s, got %s", name, clip1(want), clip1(got)))
	case "contains":
		if !haveWant {
			return pass(false, "", "the expected output has no "+name)
		}
		return pass(have && strings.Contains(strings.ToLower(textOf(got)), strings.ToLower(textOf(want))),
			name+" contains "+clip1(want), fmt.Sprintf("%s does not contain %s", name, clip1(want)))
	case "regex":
		re, err := regexp.Compile(str(ch.Value))
		if err != nil {
			return pass(false, "", "the regular expression is not valid")
		}
		return pass(have && re.MatchString(textOf(got)), name+" matches "+str(ch.Value), name+" does not match "+str(ch.Value))
	case "includes":
		if !haveWant {
			return pass(false, "", "the expected output has no "+name)
		}
		return pass(have && includes(got, want), name+" includes the expected fields",
			fmt.Sprintf("%s: expected to include %s, got %s", name, clip1(want), clip1(got)))
	case "number":
		tol, _ := num(ch.Value)
		g, ok1 := num(got)
		w, ok2 := num(want)
		if !ok1 || !ok2 {
			return pass(false, "", name+" is not a number in both outputs")
		}
		return pass(math.Abs(g-w) <= tol, fmt.Sprintf("%s is within %g of %g", name, tol, w),
			fmt.Sprintf("%s: %g is more than %g from %g", name, g, tol, w))
	case "duration":
		secs, _ := num(ch.Value)
		return pass(duration.Seconds() <= secs, fmt.Sprintf("finished in %.1f s", duration.Seconds()),
			fmt.Sprintf("took %.1f s, more than %g s", duration.Seconds(), secs))
	}
	return pass(false, "", "unknown check")
}

// evalScore is a case's score: its checks' weighted mean (a weight of 0
// counts as 1).
func evalScore(checks []EvalCheck, results []EvalCheckResult) float64 {
	var sum, total float64
	for i, r := range results {
		w := 1.0
		if i < len(checks) && checks[i].Weight > 0 {
			w = checks[i].Weight
		}
		sum += r.Score * w
		total += w
	}
	if total == 0 {
		return 0
	}
	return math.Round(sum/total*1000) / 1000
}

// evalGraph is the graph a case runs through: the Flow's own for a Flow
// target; for a node target, a Start that hands the case's input to a
// copy of the node and its tools.
func evalGraph(g Graph, target string) (Graph, error) {
	if target == "flow" {
		return g, nil
	}
	n := g.node(target)
	if n == nil {
		return Graph{}, fmt.Errorf("the node this Evaluation runs through is no longer in the Flow")
	}
	out := Graph{Settings: g.Settings, PinData: map[string][]Item{}}
	start := Node{ID: "evaluation_start", Name: "Evaluation Input", Type: "trigger.manual", Position: [2]float64{n.Position[0] - 300, n.Position[1]}}
	for out.node(start.ID) != nil || g.node(start.ID) != nil {
		start.ID += "_"
	}
	for _, x := range g.Nodes {
		if x.Name == start.Name {
			start.Name = "Evaluation Input (Test)"
		}
	}
	out.Nodes = append(out.Nodes, start, *n)
	out.Edges = append(out.Edges, Edge{ID: "evaluation_in", Source: start.ID, Target: n.ID})
	// Its tools, and the tools of the agents among them.
	for next := []string{n.ID}; len(next) > 0; next = next[1:] {
		for _, e := range g.Edges {
			if e.Source != next[0] || e.SourceHandle != toolsHandle {
				continue
			}
			if t := g.node(e.Target); t != nil && out.node(t.ID) == nil {
				out.Nodes = append(out.Nodes, *t)
				next = append(next, t.ID)
			}
			out.Edges = append(out.Edges, e)
		}
	}
	for id, items := range g.PinData {
		if id != n.ID && out.node(id) != nil {
			out.PinData[id] = items
		}
	}
	return out, nil
}
