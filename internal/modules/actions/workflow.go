package actions

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"wemanageit/internal/modules/jobs"
	"wemanageit/internal/platform"
)

// Durable workflows are Actions whose scripts import the workflow helpers
// (./workflow.ts in TypeScript, wmi_workflow in Python). A run replays the
// script's main from the start: calls that finished return their recorded
// results, and the first call that has not run yet suspends the run. Each
// replay and each task is an ordinary short execution; between them a run
// holds no worker, and RunWorkflows resumes it when its tasks finish or
// its sleeps end.

//go:embed sdk/workflow.ts
var workflowTS string

//go:embed sdk/wmi_workflow.py
var workflowPy string

var (
	errorLine        = regexp.MustCompile(`^[A-Za-z_.]*(Error|Exception): `)
	tsWorkflowImport = regexp.MustCompile(`(?m)\bfrom\s*["']\./workflow\.ts["']`)
	pyWorkflowImport = regexp.MustCompile(`(?m)^\s*(?:from\s+wmi_workflow\s+import|import\s+wmi_workflow\b)`)
)

// IsWorkflow reports whether a script is a durable workflow.
func IsWorkflow(runtime, script string) bool {
	switch runtime {
	case "deno", "bun", "node":
		return tsWorkflowImport.MatchString(script)
	case "python":
		return pyWorkflowImport.MatchString(script)
	}
	return false
}

// WorkflowExec makes a run a workflow replay (orchestrate) or one task.
type WorkflowExec struct {
	RunID string          `json:"runId"`
	Mode  string          `json:"mode"`
	Task  string          `json:"task,omitempty"`
	Args  []any           `json:"args,omitempty"`
	State json.RawMessage `json:"state,omitempty"`
	// Secret and Base let a replay build its approvals' links.
	Secret string `json:"secret,omitempty"`
	Base   string `json:"base,omitempty"`
}

const (
	denoWorkflowWrapper = `import "./wmi.js";
const wf = await import("./workflow.ts");
const action = await import("./action.ts");
let result;
if (Deno.env.get("WMI_WORKFLOW") === "task") {
  result = await wf.runTask(Deno.env.get("WMI_TASK") ?? "", JSON.parse(Deno.env.get("WMI_TASK_ARGS") ?? "[]"));
} else {
  const main = action.main ?? action.default;
  if (typeof main !== "function") throw new Error("A workflow exports a main function");
  const input = globalThis.args ?? {};
  const order = JSON.parse(Deno.env.get("WMI_ORDER") ?? "[]");
  result = await main(...order.map((k) => input[k]));
}
if (result !== undefined) await Deno.writeTextFile(Deno.env.get("WMI_RESULT") ?? "result.json", JSON.stringify(result));
`
	nodeWorkflowWrapper = `import * as wf from "./workflow.ts";
import * as action from "./action.ts";
let result: unknown;
if (process.env.WMI_WORKFLOW === "task") {
  result = await wf.runTask(process.env.WMI_TASK ?? "", JSON.parse(process.env.WMI_TASK_ARGS ?? "[]"));
} else {
  const main = (action as any).main ?? (action as any).default;
  if (typeof main !== "function") throw new Error("A workflow exports a main function");
  const input = JSON.parse(process.env.WMI_ARGS ?? "{}");
  const order: string[] = JSON.parse(process.env.WMI_ORDER ?? "[]");
  result = await main(...order.map((k) => input[k]));
}
if (result !== undefined) {
  const fs = await import("node:fs");
  fs.writeFileSync(process.env.WMI_RESULT ?? "/work/result.json", JSON.stringify(result));
}
`
	pythonWorkflowWrapper = `import asyncio, inspect, json, os, runpy, sys
import wmi_workflow

namespace = runpy.run_path("/work/action.py", run_name="wmi_action")
if os.environ.get("WMI_WORKFLOW") == "task":
    result = wmi_workflow.run_task(os.environ.get("WMI_TASK", ""), json.loads(os.environ.get("WMI_TASK_ARGS", "[]")))
else:
    main = namespace.get("main")
    if main is None:
        raise SystemExit("A workflow defines a main function")
    inputs = json.loads(os.environ.get("WMI_ARGS", "{}"))
    order = json.loads(os.environ.get("WMI_ORDER", "[]"))
    value = main(**{k: inputs[k] for k in order if k in inputs})
    result = asyncio.run(value) if inspect.isawaitable(value) else value
if result is not None:
    with open(os.environ.get("WMI_RESULT", "/work/result.json"), "w") as f:
        json.dump(result, f, default=str)
`
)

// workflowFiles are the files a workflow run adds under /work.
func workflowFiles(runtime string, w *WorkflowExec) map[string]string {
	state := string(w.State)
	if state == "" {
		state = "[]"
	}
	files := map[string]string{"workflow-state.json": state}
	if runtime == "python" {
		files["main.py"], files["wmi_workflow.py"] = pythonWorkflowWrapper, workflowPy
	} else {
		files["main.ts"], files["workflow.ts"] = nodeWorkflowWrapper, workflowTS
	}
	return files
}

// workflowEnv is a workflow run's environment; dir is where its files are.
func workflowEnv(w *WorkflowExec, dir string) []string {
	args := []byte("[]")
	if len(w.Args) > 0 {
		args, _ = json.Marshal(w.Args)
	}
	return []string{"WMI_WORKFLOW=" + w.Mode, "WMI_WORKFLOW_STATE=" + dir + "/workflow-state.json", "WMI_WORKFLOW_OUT=" + dir + "/workflow.json",
		"WMI_TASK=" + w.Task, "WMI_TASK_ARGS=" + string(args), "WMI_WORKFLOW_RUN=" + w.RunID, "WMI_WORKFLOW_RESUME_SECRET=" + w.Secret,
		"WMI_WORKFLOW_RESUME_BASE=" + w.Base}
}

// saveWorkflowOutput keeps what a replay asked for when it suspended.
func (m *Module) saveWorkflowOutput(ctx context.Context, job string, raw []byte) {
	if len(raw) == 0 || !json.Valid(raw) {
		return
	}
	cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	_, _ = m.DB.Exec(cleanup, `INSERT INTO workflow_outputs(job_id,output) VALUES($1,$2::json) ON CONFLICT (job_id) DO UPDATE SET output=EXCLUDED.output`, job, string(raw))
}

// WorkflowRun is a run of a durable workflow.
type WorkflowRun struct {
	ID         string          `json:"id"`
	ActionID   string          `json:"actionId"`
	Name       string          `json:"name"`
	Version    int             `json:"version"`
	Test       bool            `json:"test"`
	State      string          `json:"state"`
	Result     json.RawMessage `json:"result"`
	Error      string          `json:"error,omitempty"`
	Replays    int             `json:"replays"`
	ReplayJob  *string         `json:"replayJob"`
	Actor      string          `json:"actor"`
	CreatedAt  time.Time       `json:"createdAt"`
	UpdatedAt  time.Time       `json:"updatedAt"`
	FinishedAt *time.Time      `json:"finishedAt"`
	Tasks      []WorkflowTask  `json:"tasks,omitempty"`
}

// WorkflowTask is one call of a workflow: a task, Action, Flow, sleep or
// step. Replay is the replay that asked for it; calls asked for together
// ran in parallel.
type WorkflowTask struct {
	Seq    int             `json:"seq"`
	Kind   string          `json:"kind"`
	Name   string          `json:"name"`
	State  string          `json:"state"`
	JobID  *string         `json:"jobId"`
	Replay int             `json:"replay"`
	Result json.RawMessage `json:"result"`
	Error  string          `json:"error,omitempty"`
	WakeAt *time.Time      `json:"wakeAt"`
	// ApprovalID names an approval call's approval.
	ApprovalID string     `json:"approvalId,omitempty"`
	StartedAt  time.Time  `json:"startedAt"`
	FinishedAt *time.Time `json:"finishedAt"`
}

const (
	maxWorkflowCalls   = 1000
	maxWorkflowReplays = 1000
	maxWorkflowSleep   = 30 * 24 * 3600
)

type workflowOutput struct {
	Suspend  bool              `json:"suspend"`
	Requests []workflowRequest `json:"requests"`
	Steps    []workflowEntry   `json:"steps"`
}

type workflowRequest struct {
	Seq     int            `json:"seq"`
	Kind    string         `json:"kind"`
	Name    string         `json:"name"`
	Args    []any          `json:"args"`
	Input   map[string]any `json:"input"`
	Seconds float64        `json:"seconds"`
	// Approval holds an approval call's options.
	Approval *approvalOptions `json:"approval"`
}

type approvalOptions struct {
	Title          string          `json:"title"`
	Description    string          `json:"description"`
	Form           json.RawMessage `json:"form"`
	TimeoutSeconds float64         `json:"timeoutSeconds"`
	RequireAuth    bool            `json:"requireAuth"`
	DisallowSelf   bool            `json:"disallowSelfApproval"`
	Groups         []string        `json:"groups"`
}

type workflowEntry struct {
	Seq    int             `json:"seq"`
	Kind   string          `json:"kind"`
	Name   string          `json:"name"`
	Result json.RawMessage `json:"result,omitempty"`
	Error  *string         `json:"error,omitempty"`
}

// startWorkflow records a run and queues its first replay.
func (m *Module) startWorkflow(ctx context.Context, u platform.User, workspaceID string, p payload) (WorkflowRun, jobs.Job, error) {
	if p.Schema == nil || !p.Schema.Main {
		return WorkflowRun{}, jobs.Job{}, errors.New("A workflow needs a main function")
	}
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		return WorkflowRun{}, jobs.Job{}, err
	}
	defer tx.Rollback(ctx)
	id, j, err := m.startWorkflowTx(ctx, tx, u, workspaceID, p)
	if err != nil {
		return WorkflowRun{}, j, err
	}
	if err = tx.Commit(ctx); err != nil {
		return WorkflowRun{}, j, err
	}
	run, err := m.workflowRun(ctx, id, false)
	return run, j, err
}

// startWorkflowTx records a run and queues its first replay in tx.
func (m *Module) startWorkflowTx(ctx context.Context, tx pgx.Tx, u platform.User, workspaceID string, p payload) (string, jobs.Job, error) {
	if p.Schema == nil || !p.Schema.Main {
		return "", jobs.Job{}, errors.New("A workflow needs a main function")
	}
	snapshot, _ := json.Marshal(p)
	id := platform.ID()
	if _, err := tx.Exec(ctx, `INSERT INTO workflow_runs(id,action_id,workspace_id,name,version,test,state,snapshot,actor_id,actor) VALUES($1,$2,$3,$4,$5,$6,'replaying',$7,$8,$9)`,
		id, p.ActionID, workspaceID, p.Name, p.Version, p.Test, m.Vault.Seal(string(snapshot)), u.ID, u.Username); err != nil {
		return "", jobs.Job{}, err
	}
	j, err := m.enqueueReplay(ctx, tx, u, id, p, 1, nil)
	return id, j, err
}

// enqueueReplay queues a replay with the calls finished so far. Replays use
// the Action's resource, so they appear among its runs and one replays at
// a time.
func (m *Module) enqueueReplay(ctx context.Context, tx pgx.Tx, u platform.User, runID string, p payload, replay int, state []workflowEntry) (jobs.Job, error) {
	if state == nil {
		state = []workflowEntry{}
	}
	raw, _ := json.Marshal(state)
	p.Workflow = &WorkflowExec{RunID: runID, Mode: "orchestrate", State: raw}
	if m.Approvals != nil {
		secret, err := m.Approvals.Secret(ctx, "workflow", runID)
		if err != nil {
			return jobs.Job{}, err
		}
		p.Workflow.Secret, p.Workflow.Base = secret, m.PublicURL(ctx)
	}
	label := fmt.Sprintf("Workflow %s: replay %d", p.Name, replay)
	j, err := m.Jobs.EnqueueTx(ctx, tx, u, "action.run", "action:"+p.ActionID, label, p)
	if err != nil {
		return j, err
	}
	_, err = tx.Exec(ctx, `UPDATE workflow_runs SET state='replaying',replay_job=$2,replays=$3,updated_at=now() WHERE id=$1`, runID, j.ID, replay)
	return j, err
}

// RunWorkflows advances suspended workflow runs until ctx ends.
func (m *Module) RunWorkflows(ctx context.Context) {
	interval := m.Jobs.PollInterval
	if interval <= 0 || interval > time.Second {
		interval = time.Second
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		m.advanceWorkflows(ctx)
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func (m *Module) advanceWorkflows(ctx context.Context) {
	rows, err := m.DB.Query(ctx, `SELECT id FROM workflow_runs WHERE state IN ('replaying','waiting') ORDER BY updated_at LIMIT 200`)
	if err != nil {
		return
	}
	var ids []string
	for rows.Next() {
		var id string
		if rows.Scan(&id) == nil {
			ids = append(ids, id)
		}
	}
	rows.Close()
	for _, id := range ids {
		if ctx.Err() != nil {
			return
		}
		_ = m.advance(ctx, id)
	}
}

// advance moves one run along: from a finished replay to its result or
// its new calls, and from finished calls to the next replay.
func (m *Module) advance(ctx context.Context, id string) error {
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	var state, sealed, actorID string
	var replay int
	var replayJob *string
	err = tx.QueryRow(ctx, `SELECT state,snapshot,actor_id,replays,replay_job::text FROM workflow_runs WHERE id::text=$1 FOR UPDATE SKIP LOCKED`, id).
		Scan(&state, &sealed, &actorID, &replay, &replayJob)
	if err != nil {
		return nil
	}
	finish := func(state string, result json.RawMessage, message string) error {
		var res any
		if result != nil {
			res = string(result)
		}
		_, err := tx.Exec(ctx, `UPDATE workflow_runs SET state=$2,result=$3::json,error=$4,finished_at=now(),updated_at=now() WHERE id::text=$1`, id, state, res, message)
		if err == nil {
			err = tx.Commit(ctx)
		}
		return err
	}
	var u platform.User
	if tx.QueryRow(ctx, `SELECT id,username,role FROM users WHERE id::text=$1 AND role='admin' AND status='active'`, actorID).Scan(&u.ID, &u.Username, &u.Role) != nil {
		return finish("failed", nil, "The administrator who started the workflow can no longer run it")
	}
	raw, err := m.Vault.Open(sealed)
	if err != nil {
		return finish("failed", nil, "The workflow could not be read")
	}
	var p payload
	if err = json.Unmarshal([]byte(raw), &p); err != nil {
		return finish("failed", nil, "The workflow could not be read")
	}
	switch state {
	case "replaying":
		if replayJob == nil {
			return nil
		}
		j, err := m.Jobs.Get(ctx, *replayJob)
		if err != nil || j.State == "pending" || j.State == "running" {
			return nil
		}
		if j.State != "succeeded" {
			return finish("failed", nil, failureLine(j.Output, "The replay "+j.State))
		}
		var out []byte
		_ = tx.QueryRow(ctx, `SELECT output FROM workflow_outputs WHERE job_id::text=$1`, j.ID).Scan(&out)
		var o workflowOutput
		if out != nil {
			_ = json.Unmarshal(out, &o)
		}
		if !o.Suspend {
			var result []byte
			_ = tx.QueryRow(ctx, `SELECT result FROM action_results WHERE job_id::text=$1`, j.ID).Scan(&result)
			return finish("succeeded", result, "")
		}
		var count int
		_ = tx.QueryRow(ctx, `SELECT count(*) FROM workflow_tasks WHERE run_id::text=$1`, id).Scan(&count)
		if count+len(o.Requests)+len(o.Steps) > maxWorkflowCalls {
			return finish("failed", nil, fmt.Sprintf("A workflow makes at most %d calls", maxWorkflowCalls))
		}
		for _, s := range o.Steps {
			if _, err = tx.Exec(ctx, `INSERT INTO workflow_tasks(run_id,seq,kind,name,state,replay,result,finished_at) VALUES($1,$2,'step',$3,'succeeded',$4,$5::json,now()) ON CONFLICT DO NOTHING`,
				id, s.Seq, short(s.Name, 200), replay, nullJSON(s.Result)); err != nil {
				return err
			}
		}
		for _, r := range o.Requests {
			if err = m.request(ctx, tx, u, id, replay, p, r); err != nil {
				return err
			}
		}
		if _, err = tx.Exec(ctx, `UPDATE workflow_runs SET state='waiting',updated_at=now() WHERE id::text=$1`, id); err != nil {
			return err
		}
		return tx.Commit(ctx)
	case "waiting":
		rows, err := tx.Query(ctx, `SELECT seq,kind,name,state,job_id::text,wake_at FROM workflow_tasks WHERE run_id::text=$1 AND state IN ('running','sleeping','waiting')`, id)
		if err != nil {
			return err
		}
		type open struct {
			seq            int
			kind, name, st string
			job            *string
			wake           *time.Time
		}
		var pending []open
		for rows.Next() {
			var o open
			if rows.Scan(&o.seq, &o.kind, &o.name, &o.st, &o.job, &o.wake) == nil {
				pending = append(pending, o)
			}
		}
		rows.Close()
		left := 0
		for _, o := range pending {
			switch {
			case o.st == "waiting":
				if m.Approvals == nil {
					left++
					continue
				}
				a, err := m.Approvals.Get(ctx, "workflow", id, o.name)
				if err != nil || a.State == "waiting" {
					left++
					continue
				}
				if a.State == "approved" {
					result, _ := json.Marshal(a.Result())
					_, err = tx.Exec(ctx, `UPDATE workflow_tasks SET state='succeeded',result=$3::json,finished_at=now() WHERE run_id::text=$1 AND seq=$2`, id, o.seq, string(result))
				} else {
					_, err = tx.Exec(ctx, `UPDATE workflow_tasks SET state='failed',error=$3,finished_at=now() WHERE run_id::text=$1 AND seq=$2`, id, o.seq, a.Failure())
				}
				if err != nil {
					return err
				}
			case o.st == "sleeping":
				if o.wake != nil && !o.wake.After(time.Now()) {
					if _, err = tx.Exec(ctx, `UPDATE workflow_tasks SET state='succeeded',finished_at=now() WHERE run_id::text=$1 AND seq=$2`, id, o.seq); err != nil {
						return err
					}
				} else {
					left++
				}
			case o.job != nil:
				j, err := m.Jobs.Get(ctx, *o.job)
				if err != nil || j.State == "pending" || j.State == "running" {
					left++
					continue
				}
				if o.kind == "flow" {
					// A Flow waiting for an approval ends its execution and
					// resumes on another.
					var fstate string
					var current *string
					_ = tx.QueryRow(ctx, `SELECT state,current_job::text FROM flow_runs WHERE job_id::text=$1`, j.ID).Scan(&fstate, &current)
					if fstate == "waiting" {
						left++
						continue
					}
					if current != nil && *current != j.ID {
						cj, err := m.Jobs.Get(ctx, *current)
						if err != nil || cj.State == "pending" || cj.State == "running" {
							left++
							continue
						}
						cj.ID = j.ID
						j = cj
					}
				}
				var result []byte
				if j.State == "succeeded" {
					if o.kind == "flow" {
						_ = tx.QueryRow(ctx, `SELECT result FROM flow_runs WHERE job_id::text=$1`, j.ID).Scan(&result)
					} else {
						_ = tx.QueryRow(ctx, `SELECT result FROM action_results WHERE job_id::text=$1`, j.ID).Scan(&result)
					}
					_, err = tx.Exec(ctx, `UPDATE workflow_tasks SET state='succeeded',result=$3::json,finished_at=now() WHERE run_id::text=$1 AND seq=$2`, id, o.seq, nullJSON(result))
				} else {
					_, err = tx.Exec(ctx, `UPDATE workflow_tasks SET state='failed',error=$3,finished_at=now() WHERE run_id::text=$1 AND seq=$2`, id, o.seq, failureLine(j.Output, "execution "+j.State))
				}
				if err != nil {
					return err
				}
			default:
				left++
			}
		}
		if left > 0 {
			return tx.Commit(ctx)
		}
		if replay >= maxWorkflowReplays {
			return finish("failed", nil, fmt.Sprintf("A workflow replays at most %d times", maxWorkflowReplays))
		}
		entries, err := m.workflowState(ctx, tx, id)
		if err != nil {
			return err
		}
		if _, err = m.enqueueReplay(ctx, tx, u, id, p, replay+1, entries); errors.Is(err, jobs.ErrBusy) {
			// Another run of the Action is replaying; try again shortly.
			return nil
		} else if err != nil {
			return err
		}
		return tx.Commit(ctx)
	}
	return nil
}

// request starts one call a replay asked for.
func (m *Module) request(ctx context.Context, tx pgx.Tx, u platform.User, runID string, replay int, p payload, r workflowRequest) error {
	name := short(r.Name, 200)
	insert := func(state string, job *string, wake *time.Time, message string) error {
		var errText any
		if message != "" {
			errText = message
		}
		_, err := tx.Exec(ctx, `INSERT INTO workflow_tasks(run_id,seq,kind,name,state,replay,job_id,wake_at,error,finished_at)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,CASE WHEN $5='failed' THEN now() END) ON CONFLICT DO NOTHING`, runID, r.Seq, r.Kind, name, state, replay, job, wake, errText)
		return err
	}
	var prepared jobs.Prepared
	var err error
	label := fmt.Sprintf("Workflow %s: %s %s", p.Name, r.Kind, name)
	switch r.Kind {
	case "sleep":
		if r.Seconds < 0 || r.Seconds > maxWorkflowSleep {
			return insert("failed", nil, nil, "Sleep for 0 seconds to 30 days")
		}
		wake := time.Now().Add(time.Duration(r.Seconds * float64(time.Second)))
		return insert("sleeping", nil, &wake, "")
	case "approval":
		return m.openApproval(ctx, tx, u, runID, replay, p, r, insert)
	case "task":
		t := p
		t.Workflow = &WorkflowExec{RunID: runID, Mode: "task", Task: r.Name, Args: r.Args}
		prepared, err = jobs.Prepare("action.run", fmt.Sprintf("workflow-task:%s:%d", runID, r.Seq), label, t)
	case "action":
		var snap Snapshot
		var workspace string
		_ = tx.QueryRow(ctx, `SELECT workspace_id::text FROM workflow_runs WHERE id::text=$1`, runID).Scan(&workspace)
		if snap, err = m.SnapshotAction(ctx, workspace, r.Name); err == nil {
			prepared, err = m.PrepareStep(snap, r.Input, label, 0)
		}
	case "flow":
		if m.PrepareFlow == nil {
			err = errors.New("Flows are unavailable")
		} else {
			var workspace string
			_ = tx.QueryRow(ctx, `SELECT workspace_id::text FROM workflow_runs WHERE id::text=$1`, runID).Scan(&workspace)
			prepared, err = m.PrepareFlow(ctx, workspace, r.Name, r.Input)
		}
	default:
		err = fmt.Errorf("unknown call %s", r.Kind)
	}
	if err != nil {
		// The replay sees the failure at that call.
		return insert("failed", nil, nil, err.Error())
	}
	j, err := m.Jobs.EnqueueTx(ctx, tx, u, prepared.Kind, prepared.Resource, prepared.Label, prepared.Payload)
	if err != nil {
		return insert("failed", nil, nil, err.Error())
	}
	return insert("running", &j.ID, nil, "")
}

// workflowState is the finished calls, in order, for the next replay.
func (m *Module) workflowState(ctx context.Context, tx pgx.Tx, runID string) ([]workflowEntry, error) {
	rows, err := tx.Query(ctx, `SELECT seq,kind,name,result,error FROM workflow_tasks WHERE run_id::text=$1 AND state IN ('succeeded','failed') ORDER BY seq`, runID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []workflowEntry{}
	for rows.Next() {
		var e workflowEntry
		var result []byte
		if err = rows.Scan(&e.Seq, &e.Kind, &e.Name, &result, &e.Error); err != nil {
			return nil, err
		}
		if result != nil {
			e.Result = result
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

func nullJSON(raw []byte) any {
	if len(raw) == 0 {
		return nil
	}
	return string(raw)
}

func short(s string, n int) string {
	if len(s) > n {
		return s[:n]
	}
	return s
}

// failureLine picks the line of a failed execution's output that says why.
func failureLine(output, fallback string) string {
	lines := strings.Split(strings.TrimSpace(output), "\n")
	// An error line first (Deno's "error: Uncaught …", Python's
	// "ValueError: …"), before any line that merely mentions an error.
	for i := len(lines) - 1; i >= 0; i-- {
		l := strings.TrimSpace(lines[i])
		if strings.HasPrefix(l, "error:") || errorLine.MatchString(l) {
			return short(l, 500)
		}
	}
	last := ""
	for i := len(lines) - 1; i >= 0; i-- {
		l := strings.TrimSpace(lines[i])
		switch {
		case l == "" || strings.HasPrefix(l, "Execution ") || strings.HasPrefix(l, "Action exited with status") || strings.HasPrefix(l, "at ") || strings.HasPrefix(l, "File \""):
			continue
		case strings.Contains(l, "Error") || strings.Contains(l, "error") || strings.Contains(l, "Exception"):
			return short(l, 500)
		case last == "":
			last = l
		}
	}
	if last == "" {
		return fallback
	}
	return short(last, 500)
}

// workflowRun reads a run, with its calls when asked.
func (m *Module) workflowRun(ctx context.Context, id string, withTasks bool) (WorkflowRun, error) {
	var r WorkflowRun
	var result []byte
	var errText *string
	err := m.DB.QueryRow(ctx, `SELECT id,action_id,name,version,test,state,result,error,replays,replay_job::text,actor,created_at,updated_at,finished_at FROM workflow_runs WHERE id::text=$1`, id).
		Scan(&r.ID, &r.ActionID, &r.Name, &r.Version, &r.Test, &r.State, &result, &errText, &r.Replays, &r.ReplayJob, &r.Actor, &r.CreatedAt, &r.UpdatedAt, &r.FinishedAt)
	if err != nil {
		return r, err
	}
	if result != nil {
		r.Result = result
	}
	if errText != nil {
		r.Error = *errText
	}
	if !withTasks {
		return r, nil
	}
	rows, err := m.DB.Query(ctx, `SELECT seq,kind,name,state,job_id::text,replay,result,error,wake_at,started_at,finished_at FROM workflow_tasks WHERE run_id::text=$1 ORDER BY seq`, id)
	if err != nil {
		return r, err
	}
	defer rows.Close()
	r.Tasks = []WorkflowTask{}
	for rows.Next() {
		var t WorkflowTask
		var res []byte
		var e *string
		if err = rows.Scan(&t.Seq, &t.Kind, &t.Name, &t.State, &t.JobID, &t.Replay, &res, &e, &t.WakeAt, &t.StartedAt, &t.FinishedAt); err != nil {
			return r, err
		}
		if res != nil {
			t.Result = res
		}
		if e != nil {
			t.Error = *e
		}
		r.Tasks = append(r.Tasks, t)
	}
	if err = rows.Err(); err != nil {
		return r, err
	}
	rows.Close()
	for i, t := range r.Tasks {
		if t.Kind == "approval" && m.Approvals != nil {
			if a, err := m.Approvals.Get(ctx, "workflow", id, t.Name); err == nil {
				r.Tasks[i].ApprovalID = a.ID
			}
		}
	}
	return r, nil
}
