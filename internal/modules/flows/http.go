package flows

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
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
	"wemanageit/internal/platform/tenant"
)

func (m *Module) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/flows", m.opened(m.list))
	mux.HandleFunc("POST /api/flows", m.opened(m.save))
	mux.HandleFunc("GET /api/flows/languages", m.languages)
	mux.HandleFunc("GET /api/flows/insights", m.insights)
	mux.HandleFunc("PUT /api/flows/{id}/insights", m.setSaved)
	mux.HandleFunc("POST /api/flows/check", m.opened(m.checkDefinition))
	mux.HandleFunc("POST /api/flows/test", m.opened(m.test))
	mux.HandleFunc("POST /api/flows/openflow", m.parse)
	mux.HandleFunc("GET /api/flows/{id}", m.opened(m.get))
	mux.HandleFunc("PUT /api/flows/{id}", m.opened(m.save))
	mux.HandleFunc("DELETE /api/flows/{id}", m.opened(m.remove))
	mux.HandleFunc("GET /api/flows/{id}/openflow", m.export)
	mux.HandleFunc("POST /api/flows/{id}/run", m.opened(m.run))
	mux.HandleFunc("POST /api/flows/{id}/call", m.call)
	mux.HandleFunc("GET /api/flows/{id}/runs", m.opened(m.runs))
	mux.HandleFunc("GET /api/flow-runs/{job}", m.opened(m.runDetail))
	mux.HandleFunc("POST /api/flow-runs/{job}/cancel", m.opened(m.cancelRun))
	mux.HandleFunc("POST /api/flow-runs/{job}/restart", m.opened(m.restart))
	mux.HandleFunc("POST /api/flow-runs/{job}/cancel-retry", m.opened(m.cancelRetry))
	m.registerGraph(mux)
	m.registerExpressions(mux)
	m.registerAI(mux)
	m.registerTemplates(mux)
	mux.HandleFunc("GET /api/flows/work-rules", m.workRules)
	m.registerBinary(mux)
	m.registerEvals(mux)
	m.registerAgentConfigs(mux)
	m.registerBuild(mux)
	m.registerDev(mux)
	m.registerRAG(mux)
}

// Input saves a flow: an OpenFlow definition, or with kind graph a graph.
type Input struct {
	WorkspaceID string   `json:"workspaceId"`
	Name        string   `json:"name"`
	Description string   `json:"description"`
	Kind        string   `json:"kind,omitempty"`
	Definition  OpenFlow `json:"definition"`
	Graph       *Graph   `json:"graph,omitempty"`
	Version     int      `json:"version"`
	// Note is kept with the version saved, such as "Built with AI: …".
	Note string `json:"note,omitempty"`
}

// CheckInput checks a definition without saving it.
type CheckInput struct {
	WorkspaceID string   `json:"workspaceId"`
	FlowID      string   `json:"flowId"`
	Kind        string   `json:"kind,omitempty"`
	Definition  OpenFlow `json:"definition"`
	Graph       *Graph   `json:"graph,omitempty"`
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
	Kind        string         `json:"kind,omitempty"`
	Definition  OpenFlow       `json:"definition"`
	Graph       *Graph         `json:"graph,omitempty"`
	Input       map[string]any `json:"input"`
	// Destination runs a graph test only up to this node; Reuse, an
	// earlier run of the same Flow, gives the nodes before it their
	// results from that run, so only the ones without one, the ones that
	// changed since (changed.go) and the ones after those run again.
	Destination string `json:"destination,omitempty"`
	Reuse       string `json:"reuse,omitempty"`
	// ChangedOnly, with Reuse and no Destination, runs the whole Flow
	// again, but only the nodes that changed since that run and the ones
	// after them; the others keep their results.
	ChangedOnly bool `json:"changedOnly,omitempty"`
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
	Kind       string    `json:"kind"`
	Steps      []StepRun `json:"steps"`
	// Nodes are a graph run's node records; its OpenFlow sub-Flows' steps
	// are in Steps.
	Nodes      []NodeRun `json:"nodes,omitempty"`
	Definition *OpenFlow `json:"definition"`
	Graph      *Graph    `json:"graph,omitempty"`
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
	rows, err := m.DB.Query(r.Context(), `SELECT f.id,f.workspace_id,f.folder_id,f.name,f.description,f.version,f.updated_at,f.updated_by,f.saved_seconds,
 j.id,CASE WHEN j.id IS NULL THEN NULL ELSE CASE WHEN fr.state<>'' THEN fr.state ELSE COALESCE(cj.state,j.state) END END,j.actor,j.created_at,CASE WHEN fr.state='waiting' THEN NULL WHEN fr.state='cancelled' THEN fr.updated_at ELSE COALESCE(cj.finished_at,j.finished_at) END,COALESCE(fr.test,false),COALESCE(fr.version,0),COALESCE(fr.skipped,false)
FROM flows f LEFT JOIN LATERAL (SELECT id,state,actor,created_at,finished_at FROM jobs WHERE kind='flow.run' AND resource=ANY(`+RunResources("f")+`) AND NOT (state='pending' AND COALESCE(run_after,created_at)>now()) ORDER BY sequence DESC LIMIT 1) j ON true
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
		var saved *int
		if err = rows.Scan(&f.ID, &f.WorkspaceID, &f.FolderID, &f.Name, &f.Description, &f.Version, &f.UpdatedAt, &f.UpdatedBy, &saved,
			&id, &state, &actor, &created, &run.FinishedAt, &run.Test, &run.Version, &run.Skipped); err != nil {
			platform.Error(w, 500, "Could not read flows")
			return
		}
		if id != nil {
			run.JobID, run.State, run.Actor, run.CreatedAt = *id, *state, *actor, *created
			f.LastRun = &run
		}
		f.SavedMinutes = savedMinutes(saved)
		out = append(out, f)
	}
	rows.Close()
	for i := range out {
		out[i].Access = m.callerAccess(r.Context(), out[i].ID)
	}
	if r.URL.Query().Get("schemas") == "1" {
		m.withSchemas(r.Context(), out)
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
	f.Access = m.callerAccess(r.Context(), f.ID)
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
	if _, err := m.planInput(r.Context(), in.WorkspaceID, in.FlowID, "check", in.Kind, in.Definition, in.Graph, nil, false); err != nil {
		out.Problems = problems(err)
	}
	platform.JSON(w, 200, out)
}

// planInput plans a definition from a request, of either kind.
func (m *Module) planInput(ctx context.Context, workspaceID, flowID, name, kind string, def OpenFlow, g *Graph, input map[string]any, test bool) (plan, error) {
	switch kind {
	case "", KindOpenFlow:
		return m.plan(ctx, workspaceID, flowID, name, 0, def, input, test)
	case KindGraph:
		if g == nil {
			return plan{}, &Problems{List: []string{"A graph Flow needs its graph"}}
		}
		return m.planGraph(ctx, workspaceID, flowID, name, 0, *g, input, test)
	}
	return plan{}, &Problems{List: []string{"A Flow is openflow or graph"}}
}

func (m *Module) save(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in Input
	if !platform.Decode(w, r, &in) {
		return
	}
	id := r.PathValue("id")
	if !m.unattendedStepUp(w, r, id, in.Graph) {
		return
	}
	f, err := m.saveFlow(r.Context(), in, id, platform.CurrentUser(r))
	var se *SaveError
	switch {
	case errors.As(err, &se):
		platform.Error(w, se.Status, se.Message)
		return
	case err != nil:
		badDefinition(w, err)
		return
	}
	action := "flow.create"
	if id != "" {
		action = "flow.update"
	}
	platform.Audit(m.DB, r, action, f.ID, "success")
	platform.JSON(w, 200, f)
}

// saveFlow checks and saves a Flow (a new one when id is empty) as u. A
// *SaveError carries the status to answer; other errors are problems with
// the definition.
func (m *Module) saveFlow(ctx context.Context, in Input, id string, u platform.User) (Flow, error) {
	in.Name, in.Description = trimName(in.Name), strings.TrimSpace(in.Description)
	switch {
	case in.Name == "" || utf8.RuneCountInString(in.Name) > 80:
		return Flow{}, &SaveError{400, "Name must contain 1–80 characters"}
	case utf8.RuneCountInString(in.Description) > 500:
		return Flow{}, &SaveError{400, "Description must be 500 characters or fewer"}
	}
	workspace := in.WorkspaceID
	if id != "" {
		current, err := m.load(ctx, "", id)
		if err != nil {
			return Flow{}, &SaveError{404, "Flow not found"}
		}
		workspace = current.WorkspaceID
	} else if inTenant(ctx) {
		workspace = tenantWorkspace(tenant.Of(ctx))
	} else if workspace == "" {
		workspace = workspaces.DefaultID
	} else if !workspaces.Exists(ctx, m.DB, workspace) {
		return Flow{}, &SaveError{400, "Choose an existing workspace"}
	}
	if _, err := m.planInput(ctx, workspace, id, in.Name, in.Kind, in.Definition, in.Graph, nil, false); err != nil {
		return Flow{}, err
	}
	if in.Kind == KindGraph {
		if err := m.checkErrorFlow(ctx, workspace, id, in.Graph); err != nil {
			return Flow{}, &SaveError{400, err.Error()}
		}
	}
	saved := Flow{ID: id, Kind: KindOpenFlow, Definition: &in.Definition}
	var def any = in.Definition
	if in.Kind == KindGraph {
		saved, def = Flow{ID: id, Kind: KindGraph, Graph: in.Graph}, in.Graph
	}
	sealed, user := m.seal(def), u.Username
	if b, _ := json.Marshal(def); len(b) > 4<<20 {
		return Flow{}, &SaveError{400, "Keep a flow definition under 4 MiB"}
	}
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		return Flow{}, &SaveError{503, "Flow storage unavailable"}
	}
	defer tx.Rollback(ctx)
	existing := id != ""
	if !existing {
		id = platform.ID()
		_, err = tx.Exec(ctx, `INSERT INTO flows(id,workspace_id,name,description,definition,updated_by,kind,slots) VALUES($1,$2,$3,$4,$5,$6,$7,$8)`,
			id, workspace, in.Name, in.Description, sealed, user, saved.Kind, saved.slots())
	} else {
		var tag pgconn.CommandTag
		if err = keepVersion(ctx, tx, id, ""); err != nil {
			return Flow{}, &SaveError{500, "Could not save the flow"}
		}
		tag, err = tx.Exec(ctx, `UPDATE flows SET name=$2,description=$3,definition=$4,version=version+1,updated_at=now(),updated_by=$5,kind=$7,slots=$8 WHERE id::text=$1 AND version=$6`,
			id, in.Name, in.Description, sealed, user, in.Version, saved.Kind, saved.slots())
		if err == nil && tag.RowsAffected() == 0 {
			return Flow{}, &SaveError{409, "This flow changed since you opened it. Reload it before saving."}
		}
	}
	if err == nil {
		err = keepVersion(ctx, tx, id, clipNote(in.Note))
	}
	if err == nil {
		synced := Flow{ID: id, WorkspaceID: workspace, Name: in.Name, Kind: saved.Kind, Graph: saved.Graph}
		if err = m.syncRoutes(ctx, tx, synced, u.ID); err != nil {
			return Flow{}, err
		}
		err = m.grantUnattended(ctx, tx, id, saved.Graph, u)
		var refused *SaveError
		if errors.As(err, &refused) {
			return Flow{}, err
		}
	}
	if err == nil {
		err = tx.Commit(ctx)
	}
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "23505" {
		return Flow{}, &SaveError{409, "Another flow in this workspace has that name"}
	}
	if err != nil {
		return Flow{}, &SaveError{500, "Could not save the flow"}
	}
	if in.Kind == KindGraph && in.Graph != nil {
		// Files in pinned data stay while the Flow does.
		for _, items := range in.Graph.PinData {
			m.referBinary(ctx, workspace, "", id, binaryIDs([][]Item{items}))
		}
	}
	f, err := m.load(ctx, "", id)
	if err != nil {
		return Flow{}, &SaveError{500, "Could not load the flow"}
	}
	if m.Saved != nil && existing {
		m.Saved(id, f.Version, user)
	}
	return f, nil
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
	// Its own Schedule nodes' Schedules go with it; others must go first.
	_ = tx.QueryRow(r.Context(), `SELECT EXISTS(SELECT 1 FROM schedules WHERE flow_id::text=$1 AND node_id='')`, r.PathValue("id")).Scan(&scheduled)
	if scheduled {
		platform.Error(w, 409, "Schedules run this flow; delete them first")
		return
	}
	// A tenant has no trash: the page asks before it deletes.
	if m.Trash != nil && !inTenant(r.Context()) {
		if err = m.Trash(r.Context(), tx, "flow", r.PathValue("id"), user); err != nil {
			platform.Error(w, 500, "Could not move the flow to the trash")
			return
		}
	}
	// The routes of its Webhook and Form nodes go with it; restored, the
	// Flow serves them again once saved.
	if m.Routes != nil {
		if err = m.Routes.RemoveManaged(r.Context(), tx, r.PathValue("id")); err != nil {
			platform.Error(w, 500, "Could not remove the Flow's routes")
			return
		}
	}
	if m.Schedules != nil {
		if err = m.Schedules.RemoveManaged(r.Context(), tx, r.PathValue("id")); err != nil {
			platform.Error(w, 500, "Could not remove the Flow's Schedules")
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
	if m.Deleted != nil {
		m.Deleted(r.PathValue("id"), user)
	}
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

// enqueue queues a run of a plan.
func (m *Module) enqueue(r *http.Request, p plan, resource, label string) (jobs.Job, error) {
	p.Caps = append(p.Caps, platform.RunCapsFrom(r.Context())...)
	return m.Jobs.Enqueue(asTenantsWork(r.Context()), platform.CurrentUser(r), "flow.run", resource, label, p)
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
	p, err := m.planFlow(r.Context(), f, in.Input, false)
	if err != nil {
		badDefinition(w, err)
		return
	}
	p.Source = "run"
	// A run started in process by another module (a Work transition)
	// continues the chain of Flows that led to it; no request from
	// outside carries one.
	if chain := chainOf(r.Context()); len(chain) > 0 {
		if len(chain) >= maxEventChain || slices.Contains(chain, f.ID) {
			platform.Error(w, 409, "This Flow led to the change that would start it, or too many Flows did")
			return
		}
		p.Chain = slices.Clone(chain)
	}
	j, err := m.enqueueRun(r.Context(), nil, platform.CurrentUser(r), f, p, "Flow: "+f.Name)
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
	p, err := m.planInput(r.Context(), in.WorkspaceID, in.FlowID, in.Name, in.Kind, in.Definition, in.Graph, in.Input, true)
	if err != nil {
		badDefinition(w, err)
		return
	}
	label := "Test: " + in.Name
	if in.ChangedOnly && (in.Reuse == "" || in.Destination != "") {
		platform.Error(w, 400, "Run changed nodes reuses an earlier run of this Flow, with no node to run to")
		return
	}
	if in.Destination != "" || (in.Reuse != "" && !in.ChangedOnly) {
		n := (*Node)(nil)
		if p.Kind == KindGraph {
			n = p.Graph.node(in.Destination)
		}
		if n == nil {
			platform.Error(w, 400, "Choose one of the Flow's nodes to run to")
			return
		}
		p.Destination = n.ID
		label = "Test: " + in.Name + " (to " + n.Name + ")"
	}
	var changed *ChangedNodes
	if in.Reuse != "" {
		var flowID, sealed string
		err := m.DB.QueryRow(r.Context(), `SELECT COALESCE(flow_id::text,''),definition FROM flow_runs WHERE job_id::text=$1 AND kind=$2`, in.Reuse, KindGraph).Scan(&flowID, &sealed)
		if err != nil || in.FlowID == "" || flowID != in.FlowID || p.Kind != KindGraph {
			platform.Error(w, 400, "Reuse a run of this Flow")
			return
		}
		// Only the nodes that changed since that run, and the ones after
		// them, run again; the others keep that run's results.
		before, err := m.openGraph(sealed)
		if err != nil {
			platform.Error(w, 409, "That run's graph is not available; test the Flow again")
			return
		}
		c := changedNodes(&before, p.Graph)
		changed = &c
		p.RestartOf, p.From, p.Again = in.Reuse, p.Destination, c.IDs()
		if in.ChangedOnly {
			label = "Test: " + in.Name + " (changed nodes)"
		}
	}
	j, err := m.enqueue(r, p, "flow-test:"+platform.ID(), label)
	if err == nil {
		platform.Audit(m.DB, r, "flow.test", orName(in.FlowID, j.ID), "success")
	}
	if err == nil && changed != nil {
		// The Builder checks its own markers against what the server runs.
		w.Header().Set("Location", "/api/jobs/"+j.ID)
		platform.JSON(w, 202, TestAccepted{Job: j, Changed: changed.Changed, Stale: changed.Stale})
		return
	}
	jobs.Accepted(w, j, err)
}

// TestAccepted is a queued partial test run, with the nodes that run
// again because they changed since the reused run or come after one.
type TestAccepted struct {
	jobs.Job
	Changed []string `json:"changed"`
	Stale   []string `json:"stale"`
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
	p, err := m.planFlow(r.Context(), f, in.Input, false)
	if err != nil {
		badDefinition(w, err)
		return
	}
	p.Source = "call"
	j, err := m.enqueueRun(r.Context(), nil, platform.CurrentUser(r), f, p, "Flow: "+f.Name)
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
	err := m.DB.QueryRow(ctx, `SELECT `+runColumns+`,fr.flow_id,fr.result,fr.early_result,fr.steps,fr.definition,COALESCE(fr.current_job,fr.job_id)::text,fr.kind`+runFrom+` WHERE fr.job_id::text=$1`, job).
		Scan(append(out.targets(), &out.FlowID, &result, &early, &steps, &sealed, &out.CurrentJob, &out.Kind)...)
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
	if out.Kind == KindGraph {
		if g, err := m.openGraph(sealed); err == nil {
			g = g.asDrawn()
			out.Graph = &g
		}
		out.Nodes = m.nodeRuns(ctx, out.JobID)
		return out, nil
	}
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
	if f.Kind == KindGraph {
		platform.Error(w, 409, "This is a graph Flow; export it from /api/flows/"+f.ID+"/graph")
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
	if inTenant(ctx) {
		// The gate let only those who may change Flows here.
		*workspace = tenantWorkspace(tenant.Of(ctx))
		if flowID == "" {
			return true
		}
		if _, err := m.load(ctx, "", flowID); err != nil {
			platform.Error(w, 404, "Flow not found")
			return false
		}
		return true
	}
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

// clipNote is a version note at most 200 characters long.
func clipNote(s string) string {
	s = strings.TrimSpace(s)
	if r := []rune(s); len(r) > 200 {
		return string(r[:199]) + "…"
	}
	return s
}

// withSchemas adds each Flow's input schema (its definition's or graph's),
// read in one query, for lists that need them (MCP tools).
func (m *Module) withSchemas(ctx context.Context, list []Flow) {
	ids := make([]string, 0, len(list))
	at := map[string]int{}
	for i, f := range list {
		ids = append(ids, f.ID)
		at[f.ID] = i
	}
	rows, err := m.DB.Query(ctx, `SELECT id::text,kind,definition FROM flows WHERE id::text=ANY($1)`, ids)
	if err != nil {
		return
	}
	defer rows.Close()
	for rows.Next() {
		var f Flow
		var sealed string
		if rows.Scan(&f.ID, &f.Kind, &sealed) != nil || m.openFlow(&f, sealed) != nil {
			continue
		}
		i := at[f.ID]
		switch {
		case f.Graph != nil:
			list[i].InputSchema = f.Graph.Schema
		case f.Definition != nil:
			list[i].InputSchema = f.Definition.Schema
		}
	}
}
