package flows

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"wemanageit/internal/modules/live"
	"wemanageit/internal/platform"

	"github.com/jackc/pgx/v5"
)

func (m *Module) registerEvals(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/flows/{id}/evaluations", m.listEvals)
	mux.HandleFunc("GET /api/flows/ai/evaluations", m.workspaceEvals)
	mux.HandleFunc("POST /api/flows/{id}/evaluations", m.createEval)
	mux.HandleFunc("GET /api/flows/{id}/evaluations/{evaluation}", m.getEval)
	mux.HandleFunc("PUT /api/flows/{id}/evaluations/{evaluation}", m.updateEval)
	mux.HandleFunc("POST /api/flows/{id}/evaluations/{evaluation}/archive", m.archiveEval)
	mux.HandleFunc("GET /api/flows/{id}/evaluations/{evaluation}/cases", m.listCases)
	mux.HandleFunc("POST /api/flows/{id}/evaluations/{evaluation}/cases", m.addCase)
	mux.HandleFunc("POST /api/flows/{id}/evaluations/{evaluation}/cases/import", m.importCases)
	mux.HandleFunc("POST /api/flows/{id}/evaluations/{evaluation}/cases/from-run", m.caseFromRun)
	mux.HandleFunc("PUT /api/flows/{id}/evaluations/{evaluation}/cases/{caseId}", m.updateCase)
	mux.HandleFunc("POST /api/flows/{id}/evaluations/{evaluation}/cases/{caseId}/archive", m.archiveCase)
	mux.HandleFunc("GET /api/flows/{id}/evaluations/{evaluation}/runs", m.listEvalRuns)
	mux.HandleFunc("POST /api/flows/{id}/evaluations/{evaluation}/runs", m.startEvalRun)
	mux.HandleFunc("GET /api/flows/{id}/evaluation-runs/{run}", m.getEvalRun)
	mux.HandleFunc("POST /api/flows/{id}/evaluation-runs/{run}/cancel", m.cancelEvalRun)
}

// EvaluationInput creates or changes an Evaluation.
type EvaluationInput struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	Target      string `json:"target"`
	EvalConfig
}

// EvalCaseInput adds or changes a case.
type EvalCaseInput struct {
	Name     string         `json:"name"`
	Input    map[string]any `json:"input"`
	Expected any            `json:"expected"`
	Notes    string         `json:"notes"`
}

// EvalCasesImport adds many cases at once.
type EvalCasesImport struct {
	Cases []EvalCaseInput `json:"cases"`
}

// EvalCaseFromRun adds a case from an execution of the Flow.
type EvalCaseFromRun struct {
	JobID string `json:"jobId"`
	Name  string `json:"name"`
}

// EvalRunInput starts a run; Version 0 is the saved version. Graph, the
// editor's unsaved graph, runs instead of a saved version. Configuration
// stands in for an agent configuration the Flow uses.
type EvalRunInput struct {
	Version       int                `json:"version"`
	Graph         *Graph             `json:"graph,omitempty"`
	Configuration *EvalConfiguration `json:"configuration,omitempty"`
}

// EvalConfiguration is an agent configuration as edited, to try before it
// is saved.
type EvalConfiguration struct {
	ID     string      `json:"id"`
	Config AgentConfig `json:"config"`
}

// evalsPath is what open Evaluation views of a Flow refetch.
func evalsPath(flowID string) string { return "/flows/" + flowID + "/evaluations" }

func (m *Module) publishEvals(ctx context.Context, flowID string) {
	_ = live.Publish(context.WithoutCancel(ctx), m.DB, evalsPath(flowID))
}

// evalOf loads an Evaluation of a Flow the caller has level on.
func (m *Module) evalOf(w http.ResponseWriter, r *http.Request, level int) (Flow, Evaluation, bool) {
	f, ok := m.flowFor(w, r, level)
	if !ok {
		return f, Evaluation{}, false
	}
	e, err := m.readEval(r.Context(), f.ID, r.PathValue("evaluation"))
	if err != nil {
		platform.Error(w, 404, "Evaluation not found")
		return f, e, false
	}
	return f, e, true
}

func (m *Module) readEval(ctx context.Context, flowID, id string) (Evaluation, error) {
	var e Evaluation
	var config []byte
	err := m.DB.QueryRow(ctx, `SELECT e.id::text,e.flow_id::text,e.workspace_id::text,e.name,e.description,e.target,e.config,e.updated_at,e.updated_by,
 (SELECT count(*) FROM flow_eval_cases c WHERE c.evaluation_id=e.id AND c.archived_at IS NULL)
 FROM flow_evaluations e WHERE e.flow_id::text=$1 AND e.id::text=$2 AND e.archived_at IS NULL`, flowID, id).
		Scan(&e.ID, &e.FlowID, &e.WorkspaceID, &e.Name, &e.Description, &e.Target, &config, &e.UpdatedAt, &e.UpdatedBy, &e.Cases)
	if err != nil {
		return e, err
	}
	_ = json.Unmarshal(config, &e.EvalConfig)
	normConfig(&e.EvalConfig)
	return e, nil
}

func normConfig(c *EvalConfig) {
	if c.Checks == nil {
		c.Checks = []EvalCheck{}
	}
	if c.Allowed == nil {
		c.Allowed = []string{}
	}
	if c.PassMark == 0 {
		c.PassMark = defaultPassMark
	}
}

func (m *Module) listEvals(w http.ResponseWriter, r *http.Request) {
	f, ok := m.flowFor(w, r, 1)
	if !ok {
		return
	}
	ctx := r.Context()
	m.markStale(ctx)
	rows, err := m.DB.Query(ctx, `SELECT e.id::text FROM flow_evaluations e WHERE e.flow_id=$1 AND e.archived_at IS NULL ORDER BY e.name`, f.ID)
	if err != nil {
		platform.Error(w, 500, "Could not load Evaluations")
		return
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		platform.Error(w, 500, "Could not load Evaluations")
		return
	}
	out := []Evaluation{}
	for _, id := range ids {
		e, err := m.readEval(ctx, f.ID, id)
		if err != nil {
			continue
		}
		if runs, err := m.evalRuns(ctx, id, 1); err == nil && len(runs) > 0 {
			e.LastRun = &runs[0]
		}
		out = append(out, e)
	}
	platform.JSON(w, 200, out)
}

func (m *Module) getEval(w http.ResponseWriter, r *http.Request) {
	_, e, ok := m.evalOf(w, r, 1)
	if !ok {
		return
	}
	if runs, err := m.evalRuns(r.Context(), e.ID, 1); err == nil && len(runs) > 0 {
		e.LastRun = &runs[0]
	}
	platform.JSON(w, 200, e)
}

// checkEvalInput trims an Evaluation's input and lists its problems.
func checkEvalInput(in *EvaluationInput, f Flow) []string {
	in.Name, in.Description = strings.TrimSpace(in.Name), strings.TrimSpace(in.Description)
	if in.Target == "" {
		in.Target = "flow"
	}
	normConfig(&in.EvalConfig)
	var out []string
	if in.Name == "" || utf8.RuneCountInString(in.Name) > 120 {
		out = append(out, "Name the Evaluation, in at most 120 characters")
	}
	if utf8.RuneCountInString(in.Description) > 2000 {
		out = append(out, "Keep the description to 2000 characters")
	}
	if f.Kind != KindGraph {
		out = append(out, "Evaluations need a Builder Flow; convert this one first")
	}
	return append(out, checkEvalConfig(&in.EvalConfig, in.Target, f.Graph)...)
}

func (m *Module) createEval(w http.ResponseWriter, r *http.Request) {
	f, ok := m.flowFor(w, r, 3)
	if !ok {
		return
	}
	var in EvaluationInput
	if !platform.Decode(w, r, &in) {
		return
	}
	if p := checkEvalInput(&in, f); len(p) > 0 {
		platform.Error(w, 400, strings.Join(p, ". "))
		return
	}
	config, _ := json.Marshal(in.EvalConfig)
	id, user := platform.ID(), platform.CurrentUser(r).Username
	_, err := m.DB.Exec(r.Context(), `INSERT INTO flow_evaluations(id,flow_id,workspace_id,name,description,target,config,created_by,updated_by)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,$8)`, id, f.ID, f.WorkspaceID, in.Name, in.Description, in.Target, config, user)
	if err != nil {
		platform.Error(w, 500, "Could not save the Evaluation")
		return
	}
	platform.Audit(m.DB, r, "flow.evaluation.create", f.ID+"/"+id, "success")
	e, _ := m.readEval(r.Context(), f.ID, id)
	platform.JSON(w, 201, e)
}

func (m *Module) updateEval(w http.ResponseWriter, r *http.Request) {
	f, e, ok := m.evalOf(w, r, 3)
	if !ok {
		return
	}
	var in EvaluationInput
	if !platform.Decode(w, r, &in) {
		return
	}
	if p := checkEvalInput(&in, f); len(p) > 0 {
		platform.Error(w, 400, strings.Join(p, ". "))
		return
	}
	config, _ := json.Marshal(in.EvalConfig)
	_, err := m.DB.Exec(r.Context(), `UPDATE flow_evaluations SET name=$2,description=$3,target=$4,config=$5,updated_by=$6,updated_at=now() WHERE id=$1`,
		e.ID, in.Name, in.Description, in.Target, config, platform.CurrentUser(r).Username)
	if err != nil {
		platform.Error(w, 500, "Could not save the Evaluation")
		return
	}
	platform.Audit(m.DB, r, "flow.evaluation.update", f.ID+"/"+e.ID, "success")
	e, _ = m.readEval(r.Context(), f.ID, e.ID)
	platform.JSON(w, 200, e)
}

func (m *Module) archiveEval(w http.ResponseWriter, r *http.Request) {
	f, e, ok := m.evalOf(w, r, 3)
	if !ok {
		return
	}
	if _, err := m.DB.Exec(r.Context(), `UPDATE flow_evaluations SET archived_at=now(),updated_by=$2,updated_at=now() WHERE id=$1`, e.ID, platform.CurrentUser(r).Username); err != nil {
		platform.Error(w, 500, "Could not archive the Evaluation")
		return
	}
	platform.Audit(m.DB, r, "flow.evaluation.archive", f.ID+"/"+e.ID, "success")
	platform.JSON(w, 200, map[string]any{"archived": true})
}

// caseData is what a case's sealed data holds.
type caseData struct {
	Input    map[string]any `json:"input"`
	Expected any            `json:"expected"`
	Notes    string         `json:"notes,omitempty"`
}

func (m *Module) readCases(ctx context.Context, evalID string) ([]EvalCase, error) {
	rows, err := m.DB.Query(ctx, `SELECT id::text,name,data,position,updated_at,updated_by FROM flow_eval_cases
 WHERE evaluation_id::text=$1 AND archived_at IS NULL ORDER BY position,name`, evalID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []EvalCase{}
	for rows.Next() {
		var c EvalCase
		var sealed string
		if err := rows.Scan(&c.ID, &c.Name, &sealed, &c.Position, &c.UpdatedAt, &c.UpdatedBy); err != nil {
			return nil, err
		}
		var d caseData
		if raw, err := m.Vault.Open(sealed); err == nil {
			_ = json.Unmarshal([]byte(raw), &d)
		}
		c.Input, c.Expected, c.Notes = d.Input, d.Expected, d.Notes
		if c.Input == nil {
			c.Input = map[string]any{}
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

func (m *Module) listCases(w http.ResponseWriter, r *http.Request) {
	_, e, ok := m.evalOf(w, r, 1)
	if !ok {
		return
	}
	cases, err := m.readCases(r.Context(), e.ID)
	if err != nil {
		platform.Error(w, 500, "Could not load the cases")
		return
	}
	platform.JSON(w, 200, cases)
}

// checkCase trims a case and says what is wrong with it.
func checkCase(in *EvalCaseInput) string {
	in.Name, in.Notes = strings.TrimSpace(in.Name), strings.TrimSpace(in.Notes)
	if in.Name == "" || utf8.RuneCountInString(in.Name) > 200 {
		return "Name each case, in at most 200 characters"
	}
	if in.Input == nil {
		in.Input = map[string]any{}
	}
	b, _ := json.Marshal(caseData{in.Input, in.Expected, in.Notes})
	if len(b) > 256<<10 {
		return "Keep each case under 256 KB"
	}
	return ""
}

// insertCases adds cases after the last one.
func (m *Module) insertCases(ctx context.Context, evalID, user string, cases []EvalCaseInput) ([]string, error) {
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	var count, next int
	if err = tx.QueryRow(ctx, `SELECT count(*),COALESCE(max(position)+1,0) FROM flow_eval_cases WHERE evaluation_id::text=$1 AND archived_at IS NULL`, evalID).Scan(&count, &next); err != nil {
		return nil, err
	}
	if count+len(cases) > maxEvalCases {
		return nil, errTooManyCases
	}
	var ids []string
	for i, c := range cases {
		id := platform.ID()
		b, _ := json.Marshal(caseData{c.Input, c.Expected, c.Notes})
		if _, err = tx.Exec(ctx, `INSERT INTO flow_eval_cases(id,evaluation_id,name,data,position,updated_by) VALUES($1,$2,$3,$4,$5,$6)`,
			id, evalID, c.Name, m.Vault.Seal(string(b)), next+i, user); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, tx.Commit(ctx)
}

var errTooManyCases = errors.New("An Evaluation holds at most 500 cases")

func (m *Module) addCases(w http.ResponseWriter, r *http.Request, f Flow, e Evaluation, cases []EvalCaseInput) {
	if len(cases) == 0 {
		platform.Error(w, 400, "Add at least one case")
		return
	}
	for i := range cases {
		if p := checkCase(&cases[i]); p != "" {
			platform.Error(w, 400, p)
			return
		}
	}
	ids, err := m.insertCases(r.Context(), e.ID, platform.CurrentUser(r).Username, cases)
	if errors.Is(err, errTooManyCases) {
		platform.Error(w, 400, err.Error())
		return
	}
	if err != nil {
		platform.Error(w, 500, "Could not save the cases")
		return
	}
	platform.Audit(m.DB, r, "flow.evaluation.update", f.ID+"/"+e.ID, "success")
	m.publishEvals(r.Context(), f.ID)
	platform.JSON(w, 201, map[string]any{"ids": ids})
}

func (m *Module) addCase(w http.ResponseWriter, r *http.Request) {
	f, e, ok := m.evalOf(w, r, 3)
	if !ok {
		return
	}
	var in EvalCaseInput
	if !platform.Decode(w, r, &in) {
		return
	}
	m.addCases(w, r, f, e, []EvalCaseInput{in})
}

func (m *Module) importCases(w http.ResponseWriter, r *http.Request) {
	f, e, ok := m.evalOf(w, r, 3)
	if !ok {
		return
	}
	var in EvalCasesImport
	if !platform.Decode(w, r, &in) {
		return
	}
	m.addCases(w, r, f, e, in.Cases)
}

// caseFromRun makes a case of an execution of the Flow: its trigger's item
// (or, for a node target, the target node's first input item) as input,
// and its result (or the node's first output item) as expected output.
func (m *Module) caseFromRun(w http.ResponseWriter, r *http.Request) {
	f, e, ok := m.evalOf(w, r, 3)
	if !ok {
		return
	}
	var in EvalCaseFromRun
	if !platform.Decode(w, r, &in) {
		return
	}
	ctx := r.Context()
	run, err := m.Run(ctx, in.JobID)
	if err != nil || run.FlowID != f.ID || run.Graph == nil {
		platform.Error(w, 400, "Choose an execution of this Flow")
		return
	}
	first := func(path string, handle int) map[string]any {
		var raw []byte
		if m.DB.QueryRow(ctx, `SELECT output FROM flow_node_runs WHERE job_id::text=$1 AND path=$2 ORDER BY run_index DESC LIMIT 1`, in.JobID, path).Scan(&raw) != nil {
			return nil
		}
		var outs [][]Item
		_ = json.Unmarshal(raw, &outs)
		if handle < len(outs) && len(outs[handle]) > 0 {
			return outs[handle][0].JSON
		}
		return nil
	}
	c := EvalCaseInput{Name: strings.TrimSpace(in.Name)}
	if c.Name == "" {
		c.Name = "From execution #" + itoa(run.Number)
	}
	if e.Target == "flow" {
		for _, n := range run.Graph.Nodes {
			if t := typeOf(n.Type); t != nil && t.Spec().Trigger {
				if item := first(n.ID, 0); item != nil {
					c.Input = item
					break
				}
			}
		}
		if len(run.Result) > 0 {
			_ = json.Unmarshal(run.Result, &c.Expected)
		}
	} else {
		for _, edge := range run.Graph.Edges {
			if edge.Target == e.Target && edge.TargetHandle != toolHandle {
				src := run.Graph.node(edge.Source)
				if src == nil {
					continue
				}
				_, outs := ports(src)
				h := 0
				for i, o := range outs {
					if o == edge.SourceHandle {
						h = i
					}
				}
				if item := first(src.ID, h); item != nil {
					c.Input = item
					break
				}
			}
		}
		if item := first(e.Target, 0); item != nil {
			c.Expected = item
		}
	}
	if c.Input == nil && c.Expected == nil {
		platform.Error(w, 400, "That execution has no items to make a case of")
		return
	}
	m.addCases(w, r, f, e, []EvalCaseInput{c})
}

func itoa(n int64) string {
	b, _ := json.Marshal(n)
	return string(b)
}

func (m *Module) updateCase(w http.ResponseWriter, r *http.Request) {
	f, e, ok := m.evalOf(w, r, 3)
	if !ok {
		return
	}
	var in EvalCaseInput
	if !platform.Decode(w, r, &in) {
		return
	}
	if p := checkCase(&in); p != "" {
		platform.Error(w, 400, p)
		return
	}
	b, _ := json.Marshal(caseData{in.Input, in.Expected, in.Notes})
	tag, err := m.DB.Exec(r.Context(), `UPDATE flow_eval_cases SET name=$3,data=$4,updated_by=$5,updated_at=now()
 WHERE id::text=$1 AND evaluation_id::text=$2 AND archived_at IS NULL`, r.PathValue("caseId"), e.ID, in.Name, m.Vault.Seal(string(b)), platform.CurrentUser(r).Username)
	if err != nil {
		platform.Error(w, 500, "Could not save the case")
		return
	}
	if tag.RowsAffected() == 0 {
		platform.Error(w, 404, "Case not found")
		return
	}
	platform.Audit(m.DB, r, "flow.evaluation.update", f.ID+"/"+e.ID, "success")
	m.publishEvals(r.Context(), f.ID)
	platform.JSON(w, 200, map[string]any{"saved": true})
}

func (m *Module) archiveCase(w http.ResponseWriter, r *http.Request) {
	f, e, ok := m.evalOf(w, r, 3)
	if !ok {
		return
	}
	tag, err := m.DB.Exec(r.Context(), `UPDATE flow_eval_cases SET archived_at=now(),updated_by=$3,updated_at=now()
 WHERE id::text=$1 AND evaluation_id::text=$2 AND archived_at IS NULL`, r.PathValue("caseId"), e.ID, platform.CurrentUser(r).Username)
	if err != nil {
		platform.Error(w, 500, "Could not archive the case")
		return
	}
	if tag.RowsAffected() == 0 {
		platform.Error(w, 404, "Case not found")
		return
	}
	platform.Audit(m.DB, r, "flow.evaluation.update", f.ID+"/"+e.ID, "success")
	m.publishEvals(r.Context(), f.ID)
	platform.JSON(w, 200, map[string]any{"archived": true})
}

// markStale fails runs whose Core stopped minding them: their heartbeat
// is more than five minutes old.
func (m *Module) markStale(ctx context.Context) {
	_, _ = m.DB.Exec(ctx, `UPDATE flow_eval_runs SET state='failed',finished_at=now(),error='Core stopped while this ran'
 WHERE state='running' AND heartbeat < now() - interval '5 minutes'`)
}

const evalRunColumns = `id::text,evaluation_id::text,flow_id::text,version,unsaved,target,state,started_by,started_at,finished_at,total,done,passed,score,cost_micros,unpriced,error`

func scanEvalRun(row pgx.Row) (EvalRun, error) {
	var x EvalRun
	var micros int64
	var unpriced bool
	err := row.Scan(&x.ID, &x.EvaluationID, &x.FlowID, &x.Version, &x.Unsaved, &x.Target, &x.State, &x.StartedBy, &x.StartedAt, &x.FinishedAt,
		&x.Total, &x.Done, &x.Passed, &x.Score, &micros, &unpriced, &x.Error)
	if err == nil && !unpriced {
		usd := float64(micros) / 1e6
		x.CostUSD = &usd
	}
	return x, err
}

func (m *Module) evalRuns(ctx context.Context, evalID string, limit int) ([]EvalRun, error) {
	rows, err := m.DB.Query(ctx, `SELECT `+evalRunColumns+` FROM flow_eval_runs WHERE evaluation_id::text=$1 ORDER BY started_at DESC LIMIT $2`, evalID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []EvalRun{}
	for rows.Next() {
		x, err := scanEvalRun(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, x)
	}
	return out, rows.Err()
}

func (m *Module) listEvalRuns(w http.ResponseWriter, r *http.Request) {
	_, e, ok := m.evalOf(w, r, 1)
	if !ok {
		return
	}
	m.markStale(r.Context())
	runs, err := m.evalRuns(r.Context(), e.ID, 100)
	if err != nil {
		platform.Error(w, 500, "Could not load the runs")
		return
	}
	platform.JSON(w, 200, runs)
}

// resultData is what a result's sealed data holds.
type resultData struct {
	Output   any               `json:"output,omitempty"`
	Expected any               `json:"expected,omitempty"`
	Checks   []EvalCheckResult `json:"checks"`
}

func (m *Module) getEvalRun(w http.ResponseWriter, r *http.Request) {
	f, ok := m.flowFor(w, r, 1)
	if !ok {
		return
	}
	ctx := r.Context()
	m.markStale(ctx)
	x, err := scanEvalRun(m.DB.QueryRow(ctx, `SELECT `+evalRunColumns+` FROM flow_eval_runs WHERE id::text=$1 AND flow_id=$2`, r.PathValue("run"), f.ID))
	if err != nil {
		platform.Error(w, 404, "Run not found")
		return
	}
	rows, err := m.DB.Query(ctx, `SELECT case_id::text,case_name,job_id,state,data,score,passed,duration_ms,error FROM flow_eval_results WHERE run_id::text=$1 ORDER BY position`, x.ID)
	if err != nil {
		platform.Error(w, 500, "Could not load the results")
		return
	}
	defer rows.Close()
	x.Results = []EvalResult{}
	for rows.Next() {
		var res EvalResult
		var sealed string
		if err := rows.Scan(&res.CaseID, &res.CaseName, &res.JobID, &res.State, &sealed, &res.Score, &res.Passed, &res.DurationMs, &res.Error); err != nil {
			platform.Error(w, 500, "Could not read the results")
			return
		}
		var d resultData
		if raw, err := m.Vault.Open(sealed); err == nil {
			_ = json.Unmarshal([]byte(raw), &d)
		}
		res.Output, res.Expected, res.Checks = d.Output, d.Expected, d.Checks
		if res.Checks == nil {
			res.Checks = []EvalCheckResult{}
		}
		x.Results = append(x.Results, res)
	}
	platform.JSON(w, 200, x)
}

func (m *Module) startEvalRun(w http.ResponseWriter, r *http.Request) {
	f, e, ok := m.evalOf(w, r, 2)
	if !ok {
		return
	}
	var in EvalRunInput
	if r.ContentLength != 0 && !platform.Decode(w, r, &in) {
		return
	}
	ctx := r.Context()
	if in.Graph != nil {
		// Running a graph that is not saved is testing the Flow, which
		// takes the right to edit it.
		if _, ok = m.flowFor(w, r, 3); !ok {
			return
		}
		if err := checkGraph(in.Graph); err != nil {
			badDefinition(w, err)
			return
		}
		f.Kind, f.Graph = KindGraph, in.Graph
	} else if in.Version != 0 && in.Version != f.Version {
		v, err := m.readVersion(ctx, f.ID, itoa(int64(in.Version)))
		if err != nil {
			platform.Error(w, 404, "Version not found")
			return
		}
		f.Version, f.Kind, f.Graph, f.Definition = v.Version, v.Kind, v.Graph, v.Definition
	}
	if f.Kind != KindGraph || f.Graph == nil {
		platform.Error(w, 400, "Evaluations need a Builder Flow")
		return
	}
	if in.Configuration != nil {
		if _, ok = m.flowFor(w, r, 3); !ok {
			return
		}
		g, err := m.tryConfig(ctx, *f.Graph, in.Configuration)
		if err != nil {
			platform.Error(w, 400, err.Error())
			return
		}
		f.Graph = &g
	}
	if p := checkEvalConfig(&e.EvalConfig, e.Target, f.Graph); len(p) > 0 {
		platform.Error(w, 400, strings.Join(p, ". "))
		return
	}
	cases, err := m.readCases(ctx, e.ID)
	if err != nil {
		platform.Error(w, 500, "Could not load the cases")
		return
	}
	if len(cases) == 0 {
		platform.Error(w, 400, "Add a case first")
		return
	}
	var busy bool
	_ = m.DB.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM flow_eval_runs WHERE evaluation_id::text=$1 AND state='running' AND heartbeat > now() - interval '5 minutes')`, e.ID).Scan(&busy)
	if busy {
		platform.Error(w, 409, "This Evaluation is already running")
		return
	}
	u := platform.CurrentUser(r)
	id := platform.ID()
	if _, err = m.DB.Exec(ctx, `INSERT INTO flow_eval_runs(id,evaluation_id,flow_id,version,target,state,started_by,total,unsaved) VALUES($1,$2,$3,$4,$5,'running',$6,$7,$8)`,
		id, e.ID, f.ID, f.Version, e.Target, u.Username, len(cases), in.Graph != nil || in.Configuration != nil); err != nil {
		platform.Error(w, 500, "Could not start the run")
		return
	}
	platform.Audit(m.DB, r, "flow.evaluation.run", f.ID+"/"+e.ID, "success")
	// The run outlives the request, keeping its caller and delegation.
	runCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Duration(len(cases)/evalParallelism+1)*evalCaseTimeout+time.Minute)
	m.evalCancels.Store(id, cancel)
	go func() {
		defer cancel()
		defer m.evalCancels.Delete(id)
		m.runEvaluation(runCtx, u, id, f, e, cases)
	}()
	m.publishEvals(ctx, f.ID)
	x, _ := scanEvalRun(m.DB.QueryRow(ctx, `SELECT `+evalRunColumns+` FROM flow_eval_runs WHERE id=$1`, id))
	platform.JSON(w, 202, x)
}

func (m *Module) cancelEvalRun(w http.ResponseWriter, r *http.Request) {
	f, ok := m.flowFor(w, r, 2)
	if !ok {
		return
	}
	ctx := r.Context()
	tag, err := m.DB.Exec(ctx, `UPDATE flow_eval_runs SET state='cancelled',finished_at=now(),error=$3 WHERE id::text=$1 AND flow_id=$2 AND state='running'`,
		r.PathValue("run"), f.ID, "Cancelled by "+platform.CurrentUser(r).Username)
	if err != nil {
		platform.Error(w, 500, "Could not cancel the run")
		return
	}
	if tag.RowsAffected() == 0 {
		platform.Error(w, 409, "That run is not running")
		return
	}
	if c, ok := m.evalCancels.Load(r.PathValue("run")); ok {
		c.(context.CancelFunc)()
	}
	platform.Audit(m.DB, r, "flow.evaluation.cancel", f.ID+"/"+r.PathValue("run"), "success")
	m.publishEvals(ctx, f.ID)
	platform.JSON(w, 200, map[string]any{"cancelled": true})
}

// WorkspaceEvaluation is an Evaluation as Artificial Intelligence →
// Evaluations lists it, with its Flow's name.
type WorkspaceEvaluation struct {
	Evaluation
	FlowName string `json:"flowName"`
}

// workspaceEvals lists the Evaluations of every Flow in a workspace the
// caller may read, with each one's last run, for the AI workspace.
func (m *Module) workspaceEvals(w http.ResponseWriter, r *http.Request) {
	ws, _, ok := m.aiWorkspace(w, r, r.URL.Query().Get("workspaceId"))
	if !ok {
		return
	}
	ctx := r.Context()
	m.markStale(ctx)
	all, readable := m.readableFlows(ctx, ws)
	rows, err := m.DB.Query(ctx, `SELECT e.id::text,f.id::text,f.name FROM flow_evaluations e JOIN flows f ON f.id=e.flow_id
 WHERE f.workspace_id::text=$1 AND e.archived_at IS NULL ORDER BY f.name,e.name LIMIT 500`, ws)
	if err != nil {
		platform.Error(w, 500, "Could not load Evaluations")
		return
	}
	type ref struct{ id, flow, name string }
	var refs []ref
	for rows.Next() {
		var x ref
		if rows.Scan(&x.id, &x.flow, &x.name) == nil && (all || slices.Contains(readable, x.flow)) {
			refs = append(refs, x)
		}
	}
	rows.Close()
	out := []WorkspaceEvaluation{}
	for _, x := range refs {
		e, err := m.readEval(ctx, x.flow, x.id)
		if err != nil {
			continue
		}
		if runs, err := m.evalRuns(ctx, x.id, 1); err == nil && len(runs) > 0 {
			e.LastRun = &runs[0]
		}
		out = append(out, WorkspaceEvaluation{Evaluation: e, FlowName: x.name})
	}
	platform.JSON(w, 200, out)
}
