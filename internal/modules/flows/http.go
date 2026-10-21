package flows

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"gopkg.in/yaml.v3"
	"wemanageit/internal/modules/jobs"
	"wemanageit/internal/modules/workspaces"
	"wemanageit/internal/platform"
)

func (m *Module) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/flows", m.list)
	mux.HandleFunc("POST /api/flows", m.save)
	mux.HandleFunc("GET /api/flows/languages", m.languages)
	mux.HandleFunc("POST /api/flows/check", m.checkDefinition)
	mux.HandleFunc("POST /api/flows/test", m.test)
	mux.HandleFunc("POST /api/flows/openflow", m.parse)
	mux.HandleFunc("GET /api/flows/{id}", m.get)
	mux.HandleFunc("PUT /api/flows/{id}", m.save)
	mux.HandleFunc("DELETE /api/flows/{id}", m.remove)
	mux.HandleFunc("GET /api/flows/{id}/openflow", m.export)
	mux.HandleFunc("POST /api/flows/{id}/run", m.run)
	mux.HandleFunc("POST /api/flows/{id}/call", m.call)
	mux.HandleFunc("GET /api/flows/{id}/runs", m.runs)
	mux.HandleFunc("GET /api/flow-runs/{job}", m.runDetail)
	mux.HandleFunc("POST /api/flow-runs/{job}/cancel", m.cancelRun)
	mux.HandleFunc("POST /api/flow-runs/{job}/restart", m.restart)
}

// Input saves a flow.
type Input struct {
	WorkspaceID string   `json:"workspaceId"`
	Name        string   `json:"name"`
	Description string   `json:"description"`
	Definition  OpenFlow `json:"definition"`
	Version     int      `json:"version"`
}

// CheckInput checks a definition without saving it.
type CheckInput struct {
	WorkspaceID string   `json:"workspaceId"`
	FlowID      string   `json:"flowId"`
	Definition  OpenFlow `json:"definition"`
}

// CheckResult lists what is wrong; empty when the flow can run.
type CheckResult struct {
	Problems []string `json:"problems"`
}

// RunInput runs a saved flow.
type RunInput struct {
	Version int            `json:"version"`
	Input   map[string]any `json:"input"`
}

// TestInput runs the editor's definition, unsaved, with mocks.
type TestInput struct {
	WorkspaceID string         `json:"workspaceId"`
	FlowID      string         `json:"flowId"`
	Name        string         `json:"name"`
	Definition  OpenFlow       `json:"definition"`
	Input       map[string]any `json:"input"`
}

type CallInput struct {
	Version        int            `json:"version"`
	Input          map[string]any `json:"input"`
	TimeoutSeconds int            `json:"timeoutSeconds"`
}

// CallResult is a finished run's result, or the early result of one that
// returned early and continues.
type CallResult struct {
	JobID  string          `json:"jobId"`
	State  string          `json:"state"`
	Early  bool            `json:"early"`
	Result json.RawMessage `json:"result"`
}

// Run is a run with its steps and the definition it ran.
type Run struct {
	RunInfo
	FlowID      string          `json:"flowId"`
	Result      json.RawMessage `json:"result"`
	EarlyResult json.RawMessage `json:"earlyResult"`
	// CurrentJob is the run's latest execution: a run resumed after an
	// approval continues on another.
	CurrentJob string    `json:"currentJob"`
	Steps      []StepRun `json:"steps"`
	Definition *OpenFlow `json:"definition"`
}

type Parsed struct {
	Definition OpenFlow `json:"definition"`
	Problems   []string `json:"problems"`
}

type Language struct {
	Language string `json:"language"`
	Runtime  string `json:"runtime"`
}

func (m *Module) list(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	rows, err := m.DB.Query(r.Context(), `SELECT f.id,f.workspace_id,f.folder_id,f.name,f.description,f.version,f.updated_at,f.updated_by,
 j.id,CASE WHEN j.id IS NULL THEN NULL ELSE CASE WHEN fr.state<>'' THEN fr.state ELSE COALESCE(cj.state,j.state) END END,j.actor,j.created_at,CASE WHEN fr.state='waiting' THEN NULL WHEN fr.state='cancelled' THEN fr.updated_at ELSE COALESCE(cj.finished_at,j.finished_at) END,COALESCE(fr.test,false),COALESCE(fr.version,0),COALESCE(fr.skipped,false)
FROM flows f LEFT JOIN LATERAL (SELECT id,state,actor,created_at,finished_at FROM jobs WHERE kind='flow.run' AND resource='flow:'||f.id ORDER BY sequence DESC LIMIT 1) j ON true
LEFT JOIN flow_runs fr ON fr.job_id=j.id LEFT JOIN jobs cj ON cj.id=fr.current_job
WHERE $1='' OR f.workspace_id::text=$1 ORDER BY f.name`, r.URL.Query().Get("workspace"))
	if err != nil {
		platform.Error(w, 500, "Could not load flows")
		return
	}
	defer rows.Close()
	out := []Flow{}
	for rows.Next() {
		var f Flow
		var id, state, actor *string
		var created *time.Time
		var run RunInfo
		if err = rows.Scan(&f.ID, &f.WorkspaceID, &f.FolderID, &f.Name, &f.Description, &f.Version, &f.UpdatedAt, &f.UpdatedBy,
			&id, &state, &actor, &created, &run.FinishedAt, &run.Test, &run.Version, &run.Skipped); err != nil {
			platform.Error(w, 500, "Could not read flows")
			return
		}
		if id != nil {
			run.JobID, run.State, run.Actor, run.CreatedAt = *id, *state, *actor, *created
			f.LastRun = &run
		}
		out = append(out, f)
	}
	platform.JSON(w, 200, out)
}

func (m *Module) get(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	f, err := m.load(r.Context(), "", r.PathValue("id"))
	if err != nil {
		platform.Error(w, 404, "Flow not found")
		return
	}
	platform.JSON(w, 200, f)
}

func (m *Module) languages(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	out := []Language{}
	for _, l := range Languages() {
		out = append(out, Language{l, languages[l]})
	}
	platform.JSON(w, 200, out)
}

// problems turns an error into the list the editor shows.
func problems(err error) []string {
	var p *Problems
	if errors.As(err, &p) {
		return p.List
	}
	return []string{err.Error()}
}

func (m *Module) checkDefinition(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in CheckInput
	if !platform.Decode(w, r, &in) {
		return
	}
	if !m.mayEdit(w, r, &in.WorkspaceID, in.FlowID) {
		return
	}
	out := CheckResult{Problems: []string{}}
	if _, err := m.plan(r.Context(), in.WorkspaceID, in.FlowID, "check", 0, in.Definition, nil, false); err != nil {
		out.Problems = problems(err)
	}
	platform.JSON(w, 200, out)
}

func (m *Module) save(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in Input
	if !platform.Decode(w, r, &in) {
		return
	}
	in.Name, in.Description = trimName(in.Name), strings.TrimSpace(in.Description)
	switch {
	case in.Name == "" || utf8.RuneCountInString(in.Name) > 80:
		platform.Error(w, 400, "Name must contain 1–80 characters")
		return
	case utf8.RuneCountInString(in.Description) > 500:
		platform.Error(w, 400, "Description must be 500 characters or fewer")
		return
	}
	id := r.PathValue("id")
	workspace := in.WorkspaceID
	if id != "" {
		current, err := m.load(r.Context(), "", id)
		if err != nil {
			platform.Error(w, 404, "Flow not found")
			return
		}
		workspace = current.WorkspaceID
	} else if workspace == "" {
		workspace = workspaces.DefaultID
	} else if !workspaces.Exists(r.Context(), m.DB, workspace) {
		platform.Error(w, 400, "Choose an existing workspace")
		return
	}
	if _, err := m.plan(r.Context(), workspace, id, in.Name, 0, in.Definition, nil, false); err != nil {
		badDefinition(w, err)
		return
	}
	sealed, user := m.seal(in.Definition), platform.CurrentUser(r).Username
	if b, _ := json.Marshal(in.Definition); len(b) > 4<<20 {
		platform.Error(w, 400, "Keep a flow definition under 4 MiB")
		return
	}
	var err error
	if id == "" {
		id = platform.ID()
		_, err = m.DB.Exec(r.Context(), `INSERT INTO flows(id,workspace_id,name,description,definition,updated_by) VALUES($1,$2,$3,$4,$5,$6)`, id, workspace, in.Name, in.Description, sealed, user)
	} else {
		var tag pgconn.CommandTag
		tag, err = m.DB.Exec(r.Context(), `UPDATE flows SET name=$2,description=$3,definition=$4,version=version+1,updated_at=now(),updated_by=$5 WHERE id::text=$1 AND version=$6`,
			id, in.Name, in.Description, sealed, user, in.Version)
		if err == nil && tag.RowsAffected() == 0 {
			platform.Error(w, 409, "This flow changed since you opened it. Reload it before saving.")
			return
		}
	}
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "23505" {
		platform.Error(w, 409, "Another flow in this workspace has that name")
		return
	}
	if err != nil {
		platform.Error(w, 500, "Could not save the flow")
		return
	}
	action := "flow.create"
	if r.PathValue("id") != "" {
		action = "flow.update"
	}
	platform.Audit(m.DB, r, action, id, "success")
	f, err := m.load(r.Context(), "", id)
	if err != nil {
		platform.Error(w, 500, "Could not load the flow")
		return
	}
	platform.JSON(w, 200, f)
}

func (m *Module) remove(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in struct {
		Version int `json:"version"`
	}
	if !platform.Decode(w, r, &in) {
		return
	}
	user := platform.CurrentUser(r).Username
	tx, err := m.DB.Begin(r.Context())
	if err != nil {
		platform.Error(w, 503, "Flow storage unavailable")
		return
	}
	defer tx.Rollback(r.Context())
	var scheduled bool
	_ = tx.QueryRow(r.Context(), `SELECT EXISTS(SELECT 1 FROM schedules WHERE flow_id::text=$1)`, r.PathValue("id")).Scan(&scheduled)
	if scheduled {
		platform.Error(w, 409, "Schedules run this flow; delete them first")
		return
	}
	if m.Trash != nil {
		if err = m.Trash(r.Context(), tx, "flow", r.PathValue("id"), user); err != nil {
			platform.Error(w, 500, "Could not move the flow to the trash")
			return
		}
	}
	tag, err := tx.Exec(r.Context(), `DELETE FROM flows WHERE id::text=$1 AND version=$2`, r.PathValue("id"), in.Version)
	if err != nil || tag.RowsAffected() == 0 {
		platform.Error(w, 409, "The flow is missing or changed since you opened it")
		return
	}
	if tx.Commit(r.Context()) != nil {
		platform.Error(w, 500, "Could not delete the flow")
		return
	}
	platform.Audit(m.DB, r, "flow.delete", r.PathValue("id"), "success")
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

// enqueue queues a run of a plan.
func (m *Module) enqueue(r *http.Request, p plan, resource, label string) (jobs.Job, error) {
	return m.Jobs.Enqueue(r.Context(), platform.CurrentUser(r), "flow.run", resource, label, p)
}

func (m *Module) run(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in RunInput
	if !platform.Decode(w, r, &in) {
		return
	}
	f, err := m.load(r.Context(), "", r.PathValue("id"))
	if err != nil {
		platform.Error(w, 404, "Flow not found")
		return
	}
	if in.Version != f.Version {
		platform.Error(w, 409, "This flow changed since you opened it. Reload it before running.")
		return
	}
	if in.Input == nil {
		in.Input = map[string]any{}
	}
	p, err := m.plan(r.Context(), f.WorkspaceID, f.ID, f.Name, f.Version, *f.Definition, in.Input, false)
	if err != nil {
		badDefinition(w, err)
		return
	}
	j, err := m.enqueue(r, p, "flow:"+f.ID, "Flow: "+f.Name)
	jobs.Accepted(w, j, err)
}

func (m *Module) test(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in TestInput
	if !platform.Decode(w, r, &in) {
		return
	}
	if !m.mayEdit(w, r, &in.WorkspaceID, in.FlowID) {
		return
	}
	if in.FlowID != "" {
		f, err := m.load(r.Context(), "", in.FlowID)
		if err != nil {
			platform.Error(w, 404, "Flow not found")
			return
		}
		in.Name = f.Name
	}
	if in.Name = trimName(in.Name); in.Name == "" {
		in.Name = "Untitled flow"
	}
	if in.Input == nil {
		in.Input = map[string]any{}
	}
	p, err := m.plan(r.Context(), in.WorkspaceID, in.FlowID, in.Name, 0, in.Definition, in.Input, true)
	if err != nil {
		badDefinition(w, err)
		return
	}
	j, err := m.enqueue(r, p, "flow-test:"+platform.ID(), "Test: "+in.Name)
	jobs.Accepted(w, j, err)
}

// call runs a saved flow and waits for its result, or its early result.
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
	f, err := m.load(r.Context(), "", r.PathValue("id"))
	if err != nil {
		platform.Error(w, 404, "Flow not found")
		return
	}
	if in.Version != 0 && in.Version != f.Version {
		platform.Error(w, 409, "This flow changed; version "+strconv.Itoa(f.Version)+" is current")
		return
	}
	if in.Input == nil {
		in.Input = map[string]any{}
	}
	p, err := m.plan(r.Context(), f.WorkspaceID, f.ID, f.Name, f.Version, *f.Definition, in.Input, false)
	if err != nil {
		badDefinition(w, err)
		return
	}
	j, err := m.enqueue(r, p, "flow:"+f.ID, "Flow: "+f.Name)
	if err != nil {
		jobs.Accepted(w, j, err)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), time.Duration(in.TimeoutSeconds)*time.Second)
	defer cancel()
	out := CallResult{JobID: j.ID, State: j.State}
	for {
		current, err := m.Run(ctx, j.ID)
		if err == nil {
			out.State = current.State
			result, early := current.Result, current.EarlyResult
			if current.State != "pending" && current.State != "running" && current.State != "waiting" {
				if result != nil {
					out.Result = result
				}
				platform.JSON(w, 200, out)
				return
			}
			if early != nil {
				out.Result, out.Early = early, true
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

func (m *Module) runs(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	rows, err := m.DB.Query(r.Context(), `SELECT j.id,CASE WHEN fr.state<>'' THEN fr.state ELSE COALESCE(cj.state,j.state) END,j.actor,fr.test,fr.version,fr.skipped,j.created_at,CASE WHEN fr.state='waiting' THEN NULL WHEN fr.state='cancelled' THEN fr.updated_at ELSE COALESCE(cj.finished_at,j.finished_at) END
FROM flow_runs fr JOIN jobs j ON j.id=fr.job_id LEFT JOIN jobs cj ON cj.id=fr.current_job WHERE fr.flow_id::text=$1 ORDER BY j.sequence DESC LIMIT 50`, r.PathValue("id"))
	if err != nil {
		platform.Error(w, 500, "Could not load runs")
		return
	}
	defer rows.Close()
	out := []RunInfo{}
	for rows.Next() {
		var run RunInfo
		if err = rows.Scan(&run.JobID, &run.State, &run.Actor, &run.Test, &run.Version, &run.Skipped, &run.CreatedAt, &run.FinishedAt); err != nil {
			platform.Error(w, 500, "Could not read runs")
			return
		}
		out = append(out, run)
	}
	platform.JSON(w, 200, out)
}

// runDetail returns a run with its steps, for the run view.
func (m *Module) runDetail(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	run, err := m.Run(r.Context(), r.PathValue("job"))
	if errors.Is(err, pgx.ErrNoRows) {
		platform.Error(w, 404, "Run not found")
		return
	}
	if err != nil {
		platform.Error(w, 500, "Could not load the run")
		return
	}
	platform.JSON(w, 200, run)
}

// Run reads a run, for this API and for workspace members.
func (m *Module) Run(ctx context.Context, job string) (Run, error) {
	var out Run
	var sealed string
	var steps []byte
	var result, early []byte
	err := m.DB.QueryRow(ctx, `SELECT j.id,CASE WHEN fr.state<>'' THEN fr.state ELSE COALESCE(cj.state,j.state) END,j.actor,fr.test,fr.version,fr.skipped,j.created_at,CASE WHEN fr.state='waiting' THEN NULL WHEN fr.state='cancelled' THEN fr.updated_at ELSE COALESCE(cj.finished_at,j.finished_at) END,fr.flow_id,fr.result,fr.early_result,fr.steps,fr.definition,
 COALESCE(fr.current_job,fr.job_id)::text
FROM flow_runs fr JOIN jobs j ON j.id=fr.job_id LEFT JOIN jobs cj ON cj.id=fr.current_job WHERE fr.job_id::text=$1`, job).
		Scan(&out.JobID, &out.State, &out.Actor, &out.Test, &out.Version, &out.Skipped, &out.CreatedAt, &out.FinishedAt, &out.FlowID, &result, &early, &steps, &sealed, &out.CurrentJob)
	if err != nil {
		return out, err
	}
	if result != nil {
		out.Result = result
	}
	if early != nil {
		out.EarlyResult = early
	}
	out.Steps = []StepRun{}
	_ = json.Unmarshal(steps, &out.Steps)
	if def, err := m.open(sealed); err == nil {
		out.Definition = &def
	}
	return out, nil
}

// export returns a saved flow's OpenFlow document, as JSON or YAML.
func (m *Module) export(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	f, err := m.load(r.Context(), "", r.PathValue("id"))
	if err != nil {
		platform.Error(w, 404, "Flow not found")
		return
	}
	def := *f.Definition
	if def.Summary == "" {
		def.Summary = f.Name
	}
	if def.Description == "" {
		def.Description = f.Description
	}
	if r.URL.Query().Get("format") == "yaml" {
		var generic any
		b, _ := json.Marshal(def)
		_ = json.Unmarshal(b, &generic)
		out, err := yaml.Marshal(generic)
		if err != nil {
			platform.Error(w, 500, "Could not write YAML")
			return
		}
		w.Header().Set("Content-Type", "application/yaml")
		w.Header().Set("Content-Disposition", `attachment; filename="`+safeFile(f.Name)+`.flow.yaml"`)
		w.Write(out)
		return
	}
	w.Header().Set("Content-Disposition", `attachment; filename="`+safeFile(f.Name)+`.flow.json"`)
	platform.JSON(w, 200, def)
}

func safeFile(s string) string {
	return strings.Map(func(r rune) rune {
		if r == '"' || r == '\\' || r == '/' || r < 32 {
			return '_'
		}
		return r
	}, s)
}

// parse reads an OpenFlow document in JSON or YAML, for importing.
func (m *Module) parse(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in struct {
		Text string `json:"text"`
	}
	if !platform.Decode(w, r, &in) {
		return
	}
	var generic any
	if err := yaml.Unmarshal([]byte(in.Text), &generic); err != nil || generic == nil {
		platform.Error(w, 400, "Paste an OpenFlow document in JSON or YAML")
		return
	}
	b, err := json.Marshal(normalizeYAML(generic))
	if err != nil {
		platform.Error(w, 400, "The document is not JSON-compatible")
		return
	}
	var out Parsed
	if err = json.Unmarshal(b, &out.Definition); err != nil {
		platform.Error(w, 400, "This is not an OpenFlow document: "+err.Error())
		return
	}
	out.Problems = []string{}
	if err = check(&out.Definition); err != nil {
		out.Problems = problems(err)
	}
	platform.JSON(w, 200, out)
}

// normalizeYAML turns YAML's map[any]any into JSON objects.
func normalizeYAML(v any) any {
	switch x := v.(type) {
	case map[string]any:
		for k, val := range x {
			x[k] = normalizeYAML(val)
		}
		return x
	case map[any]any:
		out := map[string]any{}
		for k, val := range x {
			out[strings.TrimSpace(toString(k))] = normalizeYAML(val)
		}
		return out
	case []any:
		for i := range x {
			x[i] = normalizeYAML(x[i])
		}
	}
	return v
}

func toString(v any) string {
	b, _ := json.Marshal(v)
	return strings.Trim(string(b), `"`)
}

// mayEdit checks the caller's own access for the editor's check and test:
// the developer role in the workspace the body names, and, for a saved
// flow, in its workspace with write on the flow. A saved flow's workspace
// replaces the body's. A raised request passes RequireRole, so this is
// what keeps a developer in one workspace out of another's steps.
func (m *Module) mayEdit(w http.ResponseWriter, r *http.Request, workspace *string, flowID string) bool {
	ctx := r.Context()
	if flowID == "" {
		if *workspace == "" {
			*workspace = workspaces.DefaultID
		}
		if !workspaces.Exists(ctx, m.DB, *workspace) {
			platform.Error(w, 400, "Choose an existing workspace")
			return false
		}
		return workspaces.RequireDeveloper(w, r, m.DB, *workspace)
	}
	f, err := m.load(ctx, "", flowID)
	if err != nil {
		platform.Error(w, 404, "Flow not found")
		return false
	}
	if *workspace != "" && *workspace != f.WorkspaceID {
		platform.Error(w, 403, "The flow is in another workspace")
		return false
	}
	*workspace = f.WorkspaceID
	if !workspaces.RequireDeveloper(w, r, m.DB, f.WorkspaceID) {
		return false
	}
	if level, _ := workspaces.CallerItemLevel(ctx, m.DB, "flow", f.ID); level < 3 {
		platform.Error(w, 403, "You need write access to this flow")
		return false
	}
	return true
}

// badDefinition answers 400 with everything wrong, for the editor.
func badDefinition(w http.ResponseWriter, err error) {
	platform.JSON(w, 400, map[string]any{"error": err.Error(), "problems": problems(err)})
}
