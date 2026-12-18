package actions

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"wemanageit/internal/modules/jobs"
	"wemanageit/internal/platform"
)

// Draft is an Action's unsaved work. One draft is shared by everyone
// editing the Action; runs use the deployed version until it is deployed.
type Draft struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	Runtime     string         `json:"runtime"`
	Settings    Settings       `json:"settings"`
	Script      string         `json:"script"`
	Arguments   map[string]any `json:"arguments"`
	Schema      *Schema        `json:"schema"`
	Codebase    string         `json:"codebase,omitempty"`
	// BaseVersion is the deployed version the draft started from.
	BaseVersion int       `json:"baseVersion"`
	UpdatedBy   string    `json:"updatedBy"`
	UpdatedAt   time.Time `json:"updatedAt"`
}

// Version is a deployed version of an Action.
type Version struct {
	Version     int            `json:"version"`
	Name        string         `json:"name"`
	Description string         `json:"description"`
	Runtime     string         `json:"runtime"`
	Settings    Settings       `json:"settings"`
	Script      string         `json:"script,omitempty"`
	Arguments   map[string]any `json:"arguments,omitempty"`
	Schema      *Schema        `json:"schema,omitempty"`
	Codebase    string         `json:"codebase,omitempty"`
	Message     string         `json:"message"`
	DeployedBy  string         `json:"deployedBy"`
	DeployedAt  time.Time      `json:"deployedAt"`
}

type DeployInput struct {
	// Version is the deployed version the draft is deployed over.
	Version int    `json:"version"`
	Message string `json:"message"`
}

type InferInput struct {
	Runtime string  `json:"runtime"`
	Script  string  `json:"script"`
	Schema  *Schema `json:"schema"`
}

type Inferred struct {
	Schema *Schema `json:"schema"`
	// Supported reports whether the runtime reads parameters; Main whether
	// the script has a main function (or parameter block) to read.
	Supported bool `json:"supported"`
	Main      bool `json:"main"`
}

type CallInput struct {
	Version        int            `json:"version"`
	Arguments      map[string]any `json:"arguments"`
	TimeoutSeconds int            `json:"timeoutSeconds"`
}

type CallResult struct {
	JobID string `json:"jobId"`
	// WorkflowRunID is the run of a durable workflow; JobID is then its
	// first replay.
	WorkflowRunID string          `json:"workflowRunId,omitempty"`
	State         string          `json:"state"`
	Result        json.RawMessage `json:"result"`
	Output        string          `json:"output"`
}

type RunResult struct {
	Result  json.RawMessage `json:"result"`
	Test    bool            `json:"test"`
	Version int             `json:"version"`
}

// openDraft reads a stored draft, decrypting its script.
func (m *Module) openDraft(raw []byte) (*Draft, error) {
	if len(raw) == 0 || string(raw) == "null" {
		return nil, nil
	}
	var d Draft
	if err := json.Unmarshal(raw, &d); err != nil {
		return nil, err
	}
	script, err := m.Vault.Open(d.Script)
	if err != nil {
		return nil, err
	}
	d.Script = script
	return &d, nil
}

// runPayload merges defaults, run arguments and the inputs schema.
func runPayload(id, name, runtime string, settings Settings, script string, defaults map[string]any, schema *Schema, given map[string]any) (payload, error) {
	merged := map[string]any{}
	for k, v := range defaults {
		merged[k] = v
	}
	for k, v := range given {
		merged[k] = v
	}
	merged, err := schema.Apply(merged)
	if err != nil {
		return payload{}, err
	}
	if b, _ := json.Marshal(merged); len(b) > maxArguments {
		return payload{}, errors.New("Arguments must be 16 KiB or less")
	}
	return payload{ActionID: id, Name: name, Runtime: runtime, Settings: settings, Script: script, Arguments: merged, Schema: schema}, nil
}

// recordVersion keeps the deployed version in the history.
func (m *Module) recordVersion(r *http.Request, id, message, user string) {
	_, _ = m.DB.Exec(r.Context(), `INSERT INTO action_versions(action_id,version,name,description,runtime,settings,script,arguments,schema,codebase,message,deployed_by)
 SELECT id,version,name,description,runtime,settings,script,arguments,schema,codebase,$2,$3 FROM actions WHERE id::text=$1 ON CONFLICT DO NOTHING`, id, message, user)
}

func (m *Module) saveDraft(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in Input
	if !platform.Decode(w, r, &in) {
		return
	}
	in.WorkspaceID = m.workspaceOf(r.Context(), r.PathValue("id"))
	if m.hostPlaced(r.Context(), r.PathValue("id")) && !instanceAdmin(r.Context()) {
		platform.Error(w, 403, errHostAdmin.Error())
		return
	}
	_, err := validate(&in)
	in.workspace = m.WorkspaceOf(r.Context(), r.PathValue("id"))
	in.id = r.PathValue("id")
	if err == nil {
		err = m.validateRuntime(r.Context(), &in)
	}
	if err == nil {
		err = in.Schema.Validate()
	}
	if err == nil {
		err = m.validCodebase(r, in.Codebase, in.Runtime)
	}
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	in.Schema = InferSchema(in.Runtime, in.Script, in.Schema)
	id, user := r.PathValue("id"), platform.CurrentUser(r).Username
	if m.languageChanged(w, r, id, in.Runtime) {
		return
	}
	d := Draft{Name: in.Name, Description: in.Description, Runtime: in.Runtime, Settings: in.Settings, Script: m.Vault.Seal(in.Script),
		Arguments: in.Arguments, Schema: in.Schema, Codebase: in.Codebase, BaseVersion: in.Version, UpdatedBy: user, UpdatedAt: time.Now().UTC()}
	raw, _ := json.Marshal(d)
	tag, err := m.DB.Exec(r.Context(), `UPDATE actions SET draft=$2 WHERE id::text=$1`, id, raw)
	if err != nil || tag.RowsAffected() == 0 {
		platform.Error(w, 404, "Action not found")
		return
	}
	platform.Audit(m.DB, r, "action.draft", id, "success")
	a, err := m.load(r, id)
	if err != nil {
		platform.Error(w, 500, "Could not load the Action")
		return
	}
	if m.Saved != nil {
		m.Saved(a.ID, a.Version, user, true)
	}
	platform.JSON(w, 200, a)
}

func (m *Module) discardDraft(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	if m.hostPlaced(r.Context(), r.PathValue("id")) && !instanceAdmin(r.Context()) {
		platform.Error(w, 403, errHostAdmin.Error())
		return
	}
	tag, err := m.DB.Exec(r.Context(), `UPDATE actions SET draft=NULL WHERE id::text=$1`, r.PathValue("id"))
	if err != nil || tag.RowsAffected() == 0 {
		platform.Error(w, 404, "Action not found")
		return
	}
	platform.Audit(m.DB, r, "action.draft.discard", r.PathValue("id"), "success")
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

// deploy makes the draft the deployed version, with a message, and keeps
// it in the history. It refuses when the deployed version changed since
// the draft started from it.
func (m *Module) deploy(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in DeployInput
	if !platform.Decode(w, r, &in) {
		return
	}
	in.Message = strings.TrimSpace(in.Message)
	if len(in.Message) > 500 {
		platform.Error(w, 400, "Keep the deploy message to 500 characters")
		return
	}
	id, user := r.PathValue("id"), platform.CurrentUser(r).Username
	if m.hostPlaced(r.Context(), id) && !instanceAdmin(r.Context()) {
		platform.Error(w, 403, errHostAdmin.Error())
		return
	}
	tx, err := m.DB.Begin(r.Context())
	if err != nil {
		platform.Error(w, 503, "Action storage unavailable")
		return
	}
	defer tx.Rollback(r.Context())
	var version int
	var raw []byte
	var language string
	if err = tx.QueryRow(r.Context(), `SELECT version,draft,runtime FROM actions WHERE id::text=$1 FOR UPDATE`, id).Scan(&version, &raw, &language); err != nil {
		platform.Error(w, 404, "Action not found")
		return
	}
	d, err := m.openDraft(raw)
	switch {
	case err != nil:
		platform.Error(w, 500, "Could not read the draft")
		return
	case d == nil:
		platform.Error(w, 409, "There is no draft to deploy")
		return
	case in.Version != version:
		platform.Error(w, 409, "This Action changed since you opened it. Reload it before deploying.")
		return
	case sameLanguage(language) != sameLanguage(d.Runtime):
		platform.Error(w, 409, languageFixed)
		return
	case d.BaseVersion != version:
		platform.Error(w, 409, "The draft started from version "+strconv.Itoa(d.BaseVersion)+", but version "+strconv.Itoa(version)+" is deployed. Compare them and save the draft again to deploy over it.")
		return
	}
	settings, _ := json.Marshal(d.Settings)
	arguments, _ := json.Marshal(d.Arguments)
	schema := []byte("{}")
	if d.Schema != nil {
		schema, _ = json.Marshal(d.Schema)
	}
	_, err = tx.Exec(r.Context(), `UPDATE actions SET name=$2,description=$3,runtime=$4,settings=$5,script=$6,arguments=$7,schema=$8,
 version=version+1,updated_at=now(),updated_by=$9,codebase=$10,draft=NULL WHERE id::text=$1`, id, d.Name, d.Description, d.Runtime, settings, m.Vault.Seal(d.Script), arguments, schema, user, d.Codebase)
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "23505" {
		platform.Error(w, 409, "Another Action in this workspace has the name "+d.Name)
		return
	}
	if err == nil {
		// Run Without Approval covers only the version it was turned on for.
		clearHostWaiver(r.Context(), tx, id)
	}
	if err != nil || tx.Commit(r.Context()) != nil {
		platform.Error(w, 500, "Could not deploy the Action")
		return
	}
	platform.Audit(m.DB, r, "action.deploy", id, "success")
	m.recordVersion(r, id, in.Message, user)
	a, err := m.load(r, id)
	if err != nil {
		platform.Error(w, 500, "Could not load the Action")
		return
	}
	// Resolve the dependencies ahead of the runs.
	_, _ = m.queueLock(r.Context(), platform.CurrentUser(r), a)
	if m.Saved != nil {
		m.Saved(a.ID, a.Version, user, false)
	}
	platform.JSON(w, 200, a)
}

// test runs the draft, or the deployed version when there is none, as a
// test run: recorded and shown as one, never changing what is deployed.
func (m *Module) test(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in RunInput
	if !platform.Decode(w, r, &in) {
		return
	}
	a, err := m.load(r, r.PathValue("id"))
	if err != nil {
		platform.Error(w, 404, "Action not found")
		return
	}
	name, runtime, settings, script, defaults, schema, codebase := a.Name, a.Runtime, a.Settings, a.Script, a.Arguments, a.Schema, a.Codebase
	if d := a.Draft; d != nil {
		name, runtime, settings, script, defaults, schema, codebase = d.Name, d.Runtime, d.Settings, d.Script, d.Arguments, d.Schema, d.Codebase
	}
	p, err := runPayload(a.ID, name, runtime, settings, script, defaults, schema, in.Arguments)
	if err == nil && onHosts(runtime, settings) {
		// A test run on hosts runs the draft: an instance administrator's,
		// always with an Approval.
		u := platform.CurrentUser(r)
		p.UserID, p.Test, p.Version, p.Caps = u.ID, true, a.Version, platform.RunCapsFrom(r.Context())
		m.startHost(w, r, a.WorkspaceID, p, "test")
		return
	}
	if err == nil {
		err = m.mayBind(r.Context(), a.WorkspaceID, settings)
	}
	if err == nil {
		p.Codebase = codebase
		err = m.prepare(r.Context(), &p, a.WorkspaceID)
	}
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	u := platform.CurrentUser(r)
	p.UserID, p.Test, p.Version, p.Caps = u.ID, true, a.Version, platform.RunCapsFrom(r.Context())
	m.startOrQueue(w, r, a.WorkspaceID, p, "Test: "+name)
}

func (m *Module) versions(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	rows, err := m.DB.Query(r.Context(), `SELECT version,name,description,runtime,settings,message,deployed_by,deployed_at FROM action_versions WHERE action_id::text=$1 ORDER BY version DESC LIMIT 100`, r.PathValue("id"))
	if err != nil {
		platform.Error(w, 500, "Could not load versions")
		return
	}
	defer rows.Close()
	out := []Version{}
	for rows.Next() {
		var v Version
		if err = rows.Scan(&v.Version, &v.Name, &v.Description, &v.Runtime, &v.Settings, &v.Message, &v.DeployedBy, &v.DeployedAt); err != nil {
			platform.Error(w, 500, "Could not read versions")
			return
		}
		out = append(out, v)
	}
	platform.JSON(w, 200, out)
}

func (m *Module) versionDetail(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var v Version
	var script string
	var arguments []byte
	err := m.DB.QueryRow(r.Context(), `SELECT version,name,description,runtime,settings,script,arguments,schema,codebase,message,deployed_by,deployed_at FROM action_versions WHERE action_id::text=$1 AND version::text=$2`,
		r.PathValue("id"), r.PathValue("version")).Scan(&v.Version, &v.Name, &v.Description, &v.Runtime, &v.Settings, &script, &arguments, &v.Schema, &v.Codebase, &v.Message, &v.DeployedBy, &v.DeployedAt)
	if err != nil {
		platform.Error(w, 404, "Version not found")
		return
	}
	if v.Script, err = m.Vault.Open(script); err != nil {
		platform.Error(w, 500, "Could not read the version")
		return
	}
	_ = json.Unmarshal(arguments, &v.Arguments)
	platform.JSON(w, 200, v)
}

// infer reads a script's parameters and merges them into its inputs.
func (m *Module) infer(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in InferInput
	if !platform.Decode(w, r, &in) {
		return
	}
	if len(in.Script) > maxScript {
		platform.Error(w, 400, "Provide a script of up to 256 KiB")
		return
	}
	if !Infers(in.Runtime) {
		if in.Schema != nil {
			in.Schema.Main = false
		}
		platform.JSON(w, 200, Inferred{Schema: Merge(in.Schema, nil, false)})
		return
	}
	params, main := Infer(in.Runtime, in.Script)
	platform.JSON(w, 200, Inferred{Schema: Merge(in.Schema, params, main), Supported: true, Main: main})
}

func (m *Module) result(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var out RunResult
	var raw []byte
	err := m.DB.QueryRow(r.Context(), `SELECT test,version,result FROM action_results WHERE job_id::text=$1 AND action_id::text=$2`, r.PathValue("job"), r.PathValue("id")).Scan(&out.Test, &out.Version, &raw)
	if errors.Is(err, pgx.ErrNoRows) {
		platform.Error(w, 404, "Run not found")
		return
	}
	if err != nil {
		platform.Error(w, 500, "Could not load the result")
		return
	}
	if raw != nil {
		out.Result = raw
	}
	platform.JSON(w, 200, out)
}

// call runs the deployed version and waits for it, for apps and other
// callers that need the result: 200 when it finished, 202 with the job
// when it is still running at the timeout.
func (m *Module) call(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in CallInput
	if !platform.Decode(w, r, &in) {
		return
	}
	if in.TimeoutSeconds <= 0 {
		in.TimeoutSeconds = 60
	}
	if in.TimeoutSeconds > 300 {
		platform.Error(w, 400, "Wait at most 300 seconds")
		return
	}
	a, err := m.load(r, r.PathValue("id"))
	if err != nil {
		platform.Error(w, 404, "Action not found")
		return
	}
	if in.Version != 0 && in.Version != a.Version {
		platform.Error(w, 409, "This Action changed; version "+strconv.Itoa(a.Version)+" is deployed")
		return
	}
	if onHosts(a.Runtime, a.Settings) {
		platform.Error(w, 400, "This script runs on Server hosts: start it with POST /api/actions/{id}/run and follow its host run")
		return
	}
	p, err := runPayload(a.ID, a.Name, a.Runtime, a.Settings, a.Script, a.Arguments, a.Schema, in.Arguments)
	if err == nil {
		p.Codebase = a.Codebase
		err = m.prepare(r.Context(), &p, a.WorkspaceID)
	}
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	u := platform.CurrentUser(r)
	p.UserID, p.Version, p.Caps = u.ID, a.Version, platform.RunCapsFrom(r.Context())
	ctx, cancel := context.WithTimeout(r.Context(), time.Duration(in.TimeoutSeconds)*time.Second)
	defer cancel()
	// A durable workflow answers when its run ends, however many replays
	// that takes.
	if IsWorkflow(a.Runtime, a.Script) {
		run, j, err := m.startWorkflow(r.Context(), u, a.WorkspaceID, p)
		if err != nil {
			if errors.Is(err, jobs.ErrBusy) {
				jobs.Accepted(w, j, err)
			} else {
				platform.Error(w, 400, err.Error())
			}
			return
		}
		out := CallResult{JobID: j.ID, State: run.State, WorkflowRunID: run.ID}
		run, ended := m.waitWorkflow(ctx, run.ID)
		out.State, out.Result = run.State, run.Result
		if !ended {
			platform.JSON(w, 202, out)
			return
		}
		platform.JSON(w, 200, out)
		return
	}
	j, err := m.Jobs.Enqueue(r.Context(), u, "action.run", "action:"+a.ID, "Action: "+a.Name, p)
	if err != nil {
		jobs.Accepted(w, j, err)
		return
	}
	out := CallResult{JobID: j.ID, State: j.State}
	for {
		current, err := m.Jobs.Get(ctx, j.ID)
		if err == nil {
			out.State, out.Output = current.State, current.Output
			if current.State != "pending" && current.State != "running" {
				var raw []byte
				if m.DB.QueryRow(r.Context(), `SELECT result FROM action_results WHERE job_id::text=$1`, j.ID).Scan(&raw) == nil && raw != nil {
					out.Result = raw
				}
				platform.JSON(w, 200, out)
				return
			}
		}
		select {
		case <-ctx.Done():
			platform.JSON(w, 202, out)
			return
		case <-time.After(250 * time.Millisecond):
		}
	}
}

// PrepareRun prepares a run of the deployed version as a Procedure step;
// it runs as the Procedure's actor.
func (m *Module) PrepareRun(ctx context.Context, id string, arguments map[string]any) (jobs.Prepared, error) {
	var name, runtime, script, workspaceID, codebase string
	var version int
	var settings Settings
	var defaults []byte
	var schema *Schema
	err := m.DB.QueryRow(ctx, `SELECT name,runtime,settings,script,arguments,schema,version,workspace_id,codebase FROM actions WHERE id::text=$1`, id).Scan(&name, &runtime, &settings, &script, &defaults, &schema, &version, &workspaceID, &codebase)
	if err != nil {
		return jobs.Prepared{}, errors.New("Action not found")
	}
	if script, err = m.Vault.Open(script); err != nil {
		return jobs.Prepared{}, err
	}
	if IsWorkflow(runtime, script) {
		return jobs.Prepared{}, errors.New("Action " + name + " is a durable workflow; start it from Actions or the API")
	}
	var d map[string]any
	_ = json.Unmarshal(defaults, &d)
	p, err := runPayload(id, name, runtime, settings, script, d, schema, arguments)
	if err == nil {
		p.Codebase = codebase
		err = m.prepare(ctx, &p, workspaceID)
	}
	if err != nil {
		return jobs.Prepared{}, errors.New("Action " + name + ": " + err.Error())
	}
	p.Version = version
	return jobs.Prepare("action.run", "action:"+id, "Action: "+name, p)
}
