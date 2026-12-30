package flows

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"strings"
	"sync"
	"time"

	"wemanageit/internal/modules/credentials"
	"wemanageit/internal/modules/flows/llm"
	"wemanageit/internal/platform"
)

// runEvaluation runs each case as a test run, evalParallelism at a time,
// scores it, and keeps the run's progress current. It stops when ctx ends
// or the run is cancelled (on any Core: the row's state is checked).
func (m *Module) runEvaluation(ctx context.Context, u platform.User, runID string, f Flow, e Evaluation, cases []EvalCase) {
	g, err := evalGraph(*f.Graph, e.Target)
	if err != nil {
		m.finishEvalRun(ctx, runID, f.ID, err)
		return
	}
	judge := &evalJudge{m: m, u: u, f: f, e: e}
	defer judge.done()
	stop := func() bool {
		if ctx.Err() != nil {
			return true
		}
		var state string
		_ = m.DB.QueryRow(context.WithoutCancel(ctx), `SELECT state FROM flow_eval_runs WHERE id=$1`, runID).Scan(&state)
		return state != "running"
	}
	sem := make(chan struct{}, evalParallelism)
	var wg sync.WaitGroup
	for i, c := range cases {
		if stop() {
			break
		}
		sem <- struct{}{}
		wg.Add(1)
		go func(i int, c EvalCase) {
			defer wg.Done()
			defer func() { <-sem }()
			// Cases run at once and checking a graph tidies its nodes in
			// place, so each case gets its own copy.
			res := m.runCase(ctx, u, runID, f, e, cloneGraph(g), c, judge, stop)
			m.saveResult(context.WithoutCancel(ctx), runID, i, c, res)
			m.publishEvals(ctx, f.ID)
		}(i, c)
	}
	wg.Wait()
	m.finishEvalRun(ctx, runID, f.ID, nil)
}

// runCase runs and scores one case.
func (m *Module) runCase(ctx context.Context, u platform.User, runID string, f Flow, e Evaluation, g Graph, c EvalCase, judge *evalJudge, stop func() bool) EvalResult {
	res := EvalResult{CaseID: c.ID, CaseName: c.Name, Expected: c.Expected, Checks: []EvalCheckResult{}}
	fail := func(state, why string) EvalResult {
		res.State, res.Error = state, why
		res.Checks = []EvalCheckResult{}
		return res
	}
	name := f.Name
	if e.Target != "flow" {
		if n := g.node(e.Target); n != nil {
			name += " · " + n.Name
		}
	}
	p, err := m.planGraph(ctx, f.WorkspaceID, f.ID, name, f.Version, g, c.Input, true)
	if err != nil {
		return fail("failed", strings.Join(problems(err), ". "))
	}
	p.Source = "evaluation"
	p.Evaluation = &EvalPlan{Allowed: e.Allowed}
	job, err := m.Jobs.Enqueue(ctx, u, "flow.run", "flow-eval:"+runID+":"+c.ID, "Evaluation: "+e.Name+" · "+c.Name, p)
	if err != nil {
		return fail("failed", "Could not queue the case: "+err.Error())
	}
	res.JobID = job.ID
	deadline := time.Now().Add(evalCaseTimeout)
	var run Run
	for {
		run, err = m.Run(context.WithoutCancel(ctx), job.ID)
		if err == nil && run.State != "pending" && run.State != "running" && run.State != "waiting" {
			break
		}
		if time.Now().After(deadline) || stop() {
			_, _ = m.Jobs.Cancel(context.WithoutCancel(ctx), u, job.ID)
			if time.Now().After(deadline) {
				return fail("failed", "The case did not finish within 10 minutes")
			}
			return fail("cancelled", "Cancelled")
		}
		select {
		case <-ctx.Done():
		case <-time.After(400 * time.Millisecond):
		}
	}
	if run.FinishedAt != nil {
		res.DurationMs = run.FinishedAt.Sub(run.StartedAt).Milliseconds()
	}
	if len(run.Result) > 0 {
		_ = json.Unmarshal(run.Result, &res.Output)
	}
	if run.State != "succeeded" {
		why := "The run " + run.State
		for _, n := range run.Nodes {
			if n.Error != "" {
				why = n.Name + ": " + n.Error
				break
			}
		}
		res.State, res.Error = "failed", why
		// A failed run still gets its checks: a check may expect the failure.
	} else {
		res.State = "done"
	}
	// The run's own model calls, as AI nodes audit them.
	var micros int64
	var unpriced bool
	_ = m.DB.QueryRow(context.WithoutCancel(ctx), `SELECT COALESCE(sum((details->>'costUsd')::double precision*1e6),0)::bigint, COALESCE(bool_or(NOT details ? 'costUsd'),false)
 FROM audit WHERE action='ai.call' AND resource=$1 AND details->>'run'=$2`, f.ID, job.ID).Scan(&micros, &unpriced)
	res.micros, res.unpriced = micros, unpriced
	for _, ch := range e.Checks {
		if ch.Kind == "code" {
			res.Checks = append(res.Checks, scoreCode(ctx, ch, c, res))
			continue
		}
		if ch.Kind == "judge" {
			r, tally := judge.score(ctx, ch, c, res.Output)
			res.Checks = append(res.Checks, r)
			res.micros += tally.micros
			res.unpriced = res.unpriced || tally.unpriced
			continue
		}
		res.Checks = append(res.Checks, scoreCheck(ch, res.Output, c.Expected, time.Duration(res.DurationMs)*time.Millisecond))
	}
	res.Score = evalScore(e.Checks, res.Checks)
	res.Passed = res.State == "done" && res.Score >= e.PassMark
	return res
}

func (m *Module) saveResult(ctx context.Context, runID string, position int, c EvalCase, res EvalResult) {
	b, _ := json.Marshal(resultData{Output: res.Output, Expected: res.Expected, Checks: res.Checks})
	sealed := m.Vault.Seal(string(b))
	_, _ = m.DB.Exec(ctx, `INSERT INTO flow_eval_results(run_id,case_id,position,case_name,job_id,state,data,score,passed,duration_ms,error)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11) ON CONFLICT (run_id,case_id) DO NOTHING`,
		runID, c.ID, position, c.Name, res.JobID, res.State, sealed, res.Score, res.Passed, res.DurationMs, res.Error)
	passed := 0
	if res.Passed {
		passed = 1
	}
	_, _ = m.DB.Exec(ctx, `UPDATE flow_eval_runs SET done=done+1,passed=passed+$2,cost_micros=cost_micros+$3,unpriced=unpriced OR $4,heartbeat=now() WHERE id=$1`, runID, passed, res.micros, res.unpriced)
}

// finishEvalRun scores a run from its results, unless it was cancelled.
func (m *Module) finishEvalRun(ctx context.Context, runID, flowID string, err error) {
	ctx = context.WithoutCancel(ctx)
	state, why := "done", ""
	if err != nil {
		state, why = "failed", err.Error()
	}
	_, _ = m.DB.Exec(ctx, `UPDATE flow_eval_runs SET state=$2,error=$3,finished_at=now(),
 score=(SELECT round(avg(score)::numeric,3)::double precision FROM flow_eval_results WHERE run_id=$1)
 WHERE id=$1 AND state='running'`, runID, state, why)
	_, _ = m.DB.Exec(ctx, `UPDATE flow_eval_runs SET score=(SELECT round(avg(score)::numeric,3)::double precision FROM flow_eval_results WHERE run_id=$1)
 WHERE id=$1 AND score IS NULL`, runID)
	m.publishEvals(ctx, flowID)
}

// evalJudge scores AI Judge checks with the Evaluation's model, opened
// once per run, as the person who started it.
type evalJudge struct {
	m    *Module
	u    platform.User
	f    Flow
	e    Evaluation
	once sync.Once
	am   *aiModel
	use  credentials.Use
	err  error
	used bool
	mu   sync.Mutex
}

func (j *evalJudge) open(ctx context.Context) (*aiModel, error) {
	j.once.Do(func() {
		if j.e.Judge == nil || j.e.Judge.Credential == "" {
			j.err = errors.New("choose a model Credential for AI Judge checks")
			return
		}
		model := strings.TrimSpace(j.e.Judge.Model)
		if model == "" {
			model = defaultJudgeName
		}
		j.use = credentials.Use{Workspace: j.f.WorkspaceID, UserID: j.u.ID, Flow: j.f.Name, Node: "AI Judge", Credential: j.e.Judge.Credential}
		j.am, j.err = j.m.useModel(ctx, j.use, model)
	})
	return j.am, j.err
}

// done audits the run's use of the judge's Credential.
func (j *evalJudge) done() {
	j.mu.Lock()
	used := j.used
	j.mu.Unlock()
	if used && j.m.Credentials != nil {
		j.m.Credentials.Done(context.Background(), j.use, nil)
	}
}

// judgeSchema is the JSON a judge replies with.
var judgeSchema = map[string]any{
	"type": "object", "additionalProperties": false, "required": []string{"score", "reason"},
	"properties": map[string]any{
		"score":  map[string]any{"type": "number", "description": "0 (fails the rubric) to 1 (fully meets it)"},
		"reason": map[string]any{"type": "string", "description": "One sentence on why"},
	},
}

const judgeSystem = `You grade one output of an automation against a rubric. Read the case's input, the expected output if there is one, and the actual output, then score how well the actual output meets the rubric from 0 (not at all) to 1 (fully). Judge only against the rubric. Reply with JSON: {"score": number, "reason": one short sentence}.`

// score asks the judge for one check's score.
func (j *evalJudge) score(ctx context.Context, ch EvalCheck, c EvalCase, output any) (EvalCheckResult, *aiTally) {
	out := EvalCheckResult{Kind: "judge", Field: ch.Field}
	tally := &aiTally{}
	am, err := j.open(ctx)
	if err != nil {
		out.Detail = "AI Judge: " + err.Error()
		return out, tally
	}
	got, _ := fieldOf(normJSON(output), ch.Field)
	want, _ := fieldOf(normJSON(c.Expected), ch.Field)
	prompt := fmt.Sprintf("Rubric:\n%s\n\nInput:\n%s\n\nExpected output:\n%s\n\nActual output:\n%s",
		str(ch.Value), clipResult(textOf(c.Input), 16000), clipResult(textOf(want), 16000), clipResult(textOf(got), 32000))
	req := llm.Request{Model: am.name, System: judgeSystem, Messages: []llm.Message{llm.Text("user", prompt)}, MaxTokens: 2000, JSONSchema: judgeSchema}
	if am.api == "anthropic" {
		req.Effort = "low"
	}
	j.mu.Lock()
	j.used = true
	j.mu.Unlock()
	res, err := j.m.modelCall(ctx, j.f.WorkspaceID, j.f.ID, am, req, tally, nil)
	if err != nil {
		out.Detail = "AI Judge: " + err.Error()
		return out, tally
	}
	if res.StopReason == llm.StopRefusal {
		out.Detail = "AI Judge declined to grade this output"
		return out, tally
	}
	var v struct {
		Score  float64 `json:"score"`
		Reason string  `json:"reason"`
	}
	if err := json.Unmarshal([]byte(jsonText(res.Message.TextOf())), &v); err != nil {
		out.Detail = "AI Judge gave no score"
		return out, tally
	}
	out.Score = math.Max(0, math.Min(1, v.Score))
	out.Detail = fmt.Sprintf("AI Judge %.2f: %s", out.Score, strings.TrimSpace(v.Reason))
	return out, tally
}

// jsonText is the JSON object in a reply, without any fence around it.
func jsonText(s string) string {
	s = strings.TrimSpace(s)
	if i, k := strings.Index(s, "{"), strings.LastIndex(s, "}"); i >= 0 && k > i {
		return s[i : k+1]
	}
	return s
}

// useModel opens a model through a Credential outside a Flow run: requests
// go through the Credentials service, which checks the person's use
// access and adds the key at egress.
func (m *Module) useModel(ctx context.Context, use credentials.Use, model string) (*aiModel, error) {
	if m.Credentials == nil {
		return nil, errNoCredentials
	}
	info, err := m.Credentials.Describe(ctx, use)
	if err != nil {
		return nil, err
	}
	prov, ok := llm.ProviderOf(info.Type)
	if !ok {
		return nil, fmt.Errorf("the Credential %s is a %s, not a model provider's", info.Name, info.Type)
	}
	use.Purpose = credentials.PurposeAIModel
	doer := llm.DoerFunc(func(req *http.Request) (*http.Response, error) {
		return m.Credentials.Do(req.Context(), use, req)
	})
	am, err := llm.New(prov, info.BaseURL, model, doer)
	if err != nil {
		return nil, err
	}
	return &aiModel{model: am, provider: prov.Name, name: model, api: prov.API, user: use.UserID, endpoint: endpointOf(prov, info.BaseURL)}, nil
}
