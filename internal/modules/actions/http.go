package actions

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"wemanageit/internal/modules/workspaces"
	"wemanageit/internal/platform"
	"wemanageit/internal/sharedvalues"
)

func (m *Module) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/actions", m.list)
	mux.HandleFunc("GET /api/actions/runtime", m.runtime)
	mux.HandleFunc("GET /api/actions/languages", m.languages)
	m.registerLibrary(mux)
	mux.HandleFunc("POST /api/actions", m.save)
	mux.HandleFunc("GET /api/actions/{id}", m.get)
	mux.HandleFunc("PUT /api/actions/{id}", m.save)
	mux.HandleFunc("DELETE /api/actions/{id}", m.remove)
	mux.HandleFunc("POST /api/actions/{id}/run", m.run)
	mux.HandleFunc("GET /api/actions/{id}/runs", m.runs)
	mux.HandleFunc("GET /api/actions/{id}/runs/{job}/result", m.result)
	mux.HandleFunc("POST /api/actions/infer", m.infer)
	mux.HandleFunc("POST /api/actions/import/windmill", m.importWindmill)
	mux.HandleFunc("PUT /api/actions/{id}/draft", m.saveDraft)
	mux.HandleFunc("DELETE /api/actions/{id}/draft", m.discardDraft)
	mux.HandleFunc("POST /api/actions/{id}/deploy", m.deploy)
	mux.HandleFunc("POST /api/actions/{id}/test", m.test)
	mux.HandleFunc("POST /api/actions/preview", m.preview)
	mux.HandleFunc("GET /api/actions/{id}/versions", m.versions)
	mux.HandleFunc("GET /api/actions/{id}/versions/{version}", m.versionDetail)
	mux.HandleFunc("POST /api/actions/{id}/call", m.call)
	m.registerDependencies(mux)
	m.registerWorkflows(mux)
	m.registerIsolation(mux)
	m.registerPlacement(mux)
	m.registerHost(mux)
}

const runColumns = `id,state,actor,cancel_requested,created_at,started_at,finished_at`

// runDetail adds what action_results knows about a run.
const runDetail = `j.id,j.state,j.actor,j.cancel_requested,j.created_at,j.started_at,j.finished_at,
 COALESCE(r.test,false),COALESCE(r.version,0),r.result IS NOT NULL`

func scanRun(row pgx.Row) (Run, error) {
	var r Run
	err := row.Scan(&r.ID, &r.State, &r.Actor, &r.CancelRequested, &r.CreatedAt, &r.StartedAt, &r.FinishedAt)
	return r, err
}

func (m *Module) list(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	schemas := r.URL.Query().Get("schemas") == "1"
	rows, err := m.DB.Query(r.Context(), `SELECT a.id,a.workspace_id,a.folder_id,a.runtime,a.name,a.description,a.version,a.updated_at,a.updated_by,a.schema,
 j.id,j.state,j.actor,j.cancel_requested,j.created_at,j.started_at,j.finished_at
FROM actions a LEFT JOIN LATERAL (SELECT `+runColumns+` FROM jobs WHERE kind='action.run' AND resource='action:'||a.id ORDER BY sequence DESC LIMIT 1) j ON true
WHERE $1='' OR a.workspace_id::text=$1 ORDER BY a.name`, r.URL.Query().Get("workspace"))
	if err != nil {
		platform.Error(w, 500, "Could not load Actions")
		return
	}
	defer rows.Close()
	out := []Summary{}
	for rows.Next() {
		var s Summary
		var id, state, actor *string
		var cancel *bool
		var created *time.Time
		var run Run
		var schema json.RawMessage
		if err = rows.Scan(&s.ID, &s.WorkspaceID, &s.FolderID, &s.Runtime, &s.Name, &s.Description, &s.Version, &s.UpdatedAt, &s.UpdatedBy, &schema, &id, &state, &actor, &cancel, &created, &run.StartedAt, &run.FinishedAt); err != nil {
			platform.Error(w, 500, "Could not read Actions")
			return
		}
		if id != nil {
			run.ID, run.State, run.Actor, run.CancelRequested, run.CreatedAt = *id, *state, *actor, *cancel, *created
			s.LastRun = &run
		}
		if schemas {
			s.InputSchema = schema
		}
		out = append(out, s)
	}
	platform.JSON(w, 200, out)
}

func (m *Module) load(r *http.Request, id string) (Action, error) {
	var a Action
	var script string
	var arguments, draft []byte
	err := m.DB.QueryRow(r.Context(), `SELECT id,workspace_id,folder_id,runtime,settings,name,description,version,updated_at,updated_by,script,arguments,schema,draft,codebase FROM actions WHERE id::text=$1`, id).Scan(&a.ID, &a.WorkspaceID, &a.FolderID, &a.Runtime, &a.Settings, &a.Name, &a.Description, &a.Version, &a.UpdatedAt, &a.UpdatedBy, &script, &arguments, &a.Schema, &draft, &a.Codebase)
	if err != nil {
		return a, err
	}
	if a.Script, err = m.Vault.Open(script); err != nil {
		return a, err
	}
	if a.Draft, err = m.openDraft(draft); err != nil {
		return a, err
	}
	if a.Schema != nil && a.Schema.Type == "" && len(a.Schema.Properties) == 0 {
		a.Schema = nil
	}
	err = json.Unmarshal(arguments, &a.Arguments)
	return a, err
}

func (m *Module) get(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	a, err := m.load(r, r.PathValue("id"))
	if err != nil {
		platform.Error(w, 404, "Action not found")
		return
	}
	platform.JSON(w, 200, a)
}

var imageRef = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._/:@-]{0,511}$`)

// validateRuntime checks a runtime's settings and drops those it ignores.
// validateRuntime checks a runtime and its settings, keeping the routing
// settings every runtime shares.
func (m *Module) validateRuntime(ctx context.Context, in *Input) error {
	controls := in.Settings
	controls.normalize()
	if err := controls.checkControls(); err != nil {
		return err
	}
	if controls.Template != "" {
		var err error
		if controls, err = m.templateSettings(ctx, in, controls); err != nil {
			return err
		}
		in.Settings = controls
	}
	if err := m.validateRuntimeKind(ctx, in); err != nil {
		return err
	}
	in.Settings.Template = controls.Template
	if err := m.mayBind(ctx, in.WorkspaceID, in.Settings); err != nil {
		return err
	}
	if controls.Tag != "" && !Remote(in.Runtime) {
		return errors.New("SQL and SSH Actions run on Core; leave the worker tag empty")
	}
	if in.Settings.Placement == PlacementHost {
		// A host run reaches its Servers' agents from Core: no worker,
		// queue controls, volumes or isolation apply.
		if controls.Tag != "" {
			return errors.New("Scripts on Server hosts run through their agents; leave the worker tag empty")
		}
		return nil
	}
	in.Settings.Tag, in.Settings.Priority, in.Settings.DebounceSeconds = controls.Tag, controls.Priority, controls.DebounceSeconds
	if err := m.checkRunFiles(ctx, in, &controls); err != nil {
		return err
	}
	in.Settings.Volumes, in.Settings.Artifacts = controls.Volumes, controls.Artifacts
	in.Settings.Sandbox = nil
	if controls.Sandbox != nil && controls.Sandbox.Active() {
		rt, _ := RuntimeByID(in.Runtime)
		if err := checkSandbox(*controls.Sandbox, rt, in.Settings); err != nil {
			return err
		}
		if err := m.mayIsolate(ctx, in.id, *controls.Sandbox); err != nil {
			return err
		}
		in.Settings.Sandbox = controls.Sandbox
	}
	return nil
}

func (m *Module) validateRuntimeKind(ctx context.Context, in *Input) error {
	if in.Runtime == "" {
		in.Runtime = "deno"
	}
	rt, ok := RuntimeByID(in.Runtime)
	if !ok {
		return errors.New("Unknown runtime")
	}
	s := in.Settings
	s.normalize()
	switch rt.Kind {
	case "deno":
		in.Settings = Settings{}
		if s.Template != "" {
			in.Settings.Image = s.Image
			if s.Image != "" && !imageRef.MatchString(s.Image) {
				return errors.New("Use a valid image reference")
			}
			return nil
		}
		// A container sandbox runs Deno in a container on a Docker server.
		if s.Sandbox != nil && s.Sandbox.Mode == "container" {
			in.Settings = Settings{EnvironmentID: s.EnvironmentID, Image: s.Image}
			var docker bool
			if m.DB.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM environments WHERE id::text=$1 AND kind<>'kubernetes')`, s.EnvironmentID).Scan(&docker) != nil || !docker {
				return errors.New("Choose the Docker server the container sandbox runs on")
			}
			if s.Image != "" && !imageRef.MatchString(s.Image) {
				return errors.New("Use a valid image reference")
			}
		}
		return nil
	case "ssh":
		in.Settings = Settings{SSH: s.SSH, Env: s.Env}
		var exists bool
		if m.DB.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM stack_values WHERE name=$1)`, s.SSH).Scan(&exists) != nil || !exists {
			return errors.New("Choose the shared secret with the SSH host and credentials")
		}
		return sharedvalues.Validate(s.Env)
	case "sql":
		in.Settings = Settings{Connection: s.Connection, Dialect: s.Dialect}
		if !slices.Contains(Dialects, s.Dialect) {
			return errors.New("Choose the SQL database: " + strings.Join(Dialects, ", "))
		}
		if name, ok := strings.CutPrefix(s.Connection, ResourcePrefix); ok {
			workspace := in.workspace
			if workspace == "" {
				workspace = workspaces.DefaultID
			}
			if m.ResourceExists == nil || !m.ResourceExists(ctx, workspace, name) {
				return errors.New("There is no connection resource named " + name + " in this workspace")
			}
			return nil
		}
		var exists bool
		if err := sharedvalues.Validate(map[string]string{"CONNECTION": s.Connection}); err != nil || m.DB.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM stack_values WHERE name=$1)`, s.Connection).Scan(&exists) != nil || !exists {
			return errors.New("Choose an existing shared secret or connection resource ($res:name) with the connection")
		}
		return nil
	}
	where := s.Where(rt)
	if s.Placement != "" && s.Placement != PlacementCore && s.Placement != PlacementContainer && s.Placement != PlacementHost {
		return errors.New("Choose where it runs: core (WeManageIt), container (Container on a Server) or host (Server Hosts)")
	}
	if where == PlacementHost {
		return m.validateHost(ctx, in, rt, s)
	}
	in.Settings = Settings{Placement: where, Image: s.Image, Env: s.Env}
	if rt.ID == "container" {
		in.Settings.Command = s.Command
	}
	if rt.ID == "ansible" {
		in.Settings.Inventory = s.Inventory
	}
	switch {
	case s.Image != "" && !imageRef.MatchString(s.Image):
		return errors.New("Use a valid image reference")
	case rt.ID == "container" && s.Image == "" && s.Template == "":
		return errors.New("Choose the image to run")
	case len(s.Command) > 4096 || len(s.Inventory) > 64<<10:
		return errors.New("Keep the command under 4 KiB and the inventory under 64 KiB")
	}
	if s.Template != "" {
		// The template names the server.
		return sharedvalues.Validate(s.Env)
	}
	if where == PlacementContainer {
		in.Settings.EnvironmentID = s.EnvironmentID
		var docker bool
		if m.DB.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM environments WHERE id::text=$1 AND kind<>'kubernetes')`, s.EnvironmentID).Scan(&docker) != nil || !docker {
			return errors.New("Choose the Docker server this Action runs on")
		}
	} else if needsContainer(rt) && s.Tag == "" && m.defaultServer(ctx) == "" {
		// Any image and the browser need a real container: placed on
		// WeManageIt, they run on the default Docker server.
		return noRunnerError(rt)
	}
	return sharedvalues.Validate(s.Env)
}

// checkRunFiles checks a script's volumes and artifacts. In a container,
// volumes are the Agent Library's; Deno on Core keeps its own in the
// workspace's storage.
func (m *Module) checkRunFiles(ctx context.Context, in *Input, s *Settings) error {
	if len(s.Volumes) == 0 && s.Artifacts == nil {
		return nil
	}
	rt, _ := RuntimeByID(in.Runtime)
	switch {
	case rt.Kind != "deno" && rt.Kind != "container":
		return errors.New("SQL and SSH Actions keep no volumes or artifacts")
	case s.Tag != "":
		return errors.New("Volumes and artifacts are for runs on Core or in a container; leave the worker tag empty")
	}
	if rt.Kind == "container" || s.Template != "" || s.Sandbox != nil && s.Sandbox.Mode == "container" {
		if err := s.checkMounts(); err != nil {
			return err
		}
		ws := in.WorkspaceID
		if in.workspace != "" {
			ws = in.workspace
		}
		if ws == "" {
			ws = workspaces.DefaultID
		}
		for _, v := range s.Volumes {
			if _, err := m.volumeNamed(ctx, ws, v.Name); err != nil {
				return err
			}
		}
	} else if err := s.checkVolumes(); err != nil {
		return err
	}
	return s.checkArtifacts()
}

// onHosts reports a script placed on Server hosts.
func onHosts(runtime string, s Settings) bool {
	rt, ok := RuntimeByID(runtime)
	return ok && rt.Kind == "container" && s.Where(rt) == PlacementHost
}

func validate(in *Input) (string, error) {
	in.Name = strings.TrimSpace(in.Name)
	in.Description = strings.TrimSpace(in.Description)
	if in.Arguments == nil {
		in.Arguments = map[string]any{}
	}
	arguments, _ := json.Marshal(in.Arguments)
	switch {
	case in.Name == "" || utf8.RuneCountInString(in.Name) > 80:
		return "", errors.New("Name must contain 1–80 characters")
	case utf8.RuneCountInString(in.Description) > 500:
		return "", errors.New("Description must be 500 characters or fewer")
	case strings.TrimSpace(in.Script) == "" || len(in.Script) > maxScript || !utf8.ValidString(in.Script):
		return "", errors.New("Provide a script of up to 256 KiB")
	case len(arguments) > maxArguments:
		return "", errors.New("Default arguments must be 16 KiB or less")
	}
	return string(arguments), nil
}

func (m *Module) save(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in Input
	if !platform.Decode(w, r, &in) {
		return
	}
	if id := r.PathValue("id"); id != "" {
		in.WorkspaceID = m.workspaceOf(r.Context(), id)
		if m.hostPlaced(r.Context(), id) && !instanceAdmin(r.Context()) {
			platform.Error(w, 403, errHostAdmin.Error())
			return
		}
	}
	arguments, err := validate(&in)
	if err == nil && len(in.Message) > 500 {
		err = errors.New("Keep the deploy message to 500 characters")
	}
	in.workspace = in.WorkspaceID
	if id := r.PathValue("id"); id != "" {
		in.workspace = m.WorkspaceOf(r.Context(), id)
	}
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
	settings, _ := json.Marshal(in.Settings)
	schema := []byte("{}")
	if in.Schema != nil {
		schema, _ = json.Marshal(in.Schema)
	}
	user := platform.CurrentUser(r).Username
	id := r.PathValue("id")
	script := m.Vault.Seal(in.Script)
	if id == "" {
		if in.WorkspaceID == "" {
			in.WorkspaceID = workspaces.DefaultID
		} else if !workspaces.Exists(r.Context(), m.DB, in.WorkspaceID) {
			platform.Error(w, 400, "Choose an existing workspace")
			return
		}
		id = platform.ID()
		_, err = m.DB.Exec(r.Context(), `INSERT INTO actions(id,workspace_id,runtime,settings,name,description,script,arguments,updated_by,schema,codebase) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11)`, id, in.WorkspaceID, in.Runtime, settings, in.Name, in.Description, script, arguments, user, schema, in.Codebase)
	} else {
		if m.languageChanged(w, r, id, in.Runtime) {
			return
		}
		var tag interface{ RowsAffected() int64 }
		tag, err = m.DB.Exec(r.Context(), `UPDATE actions SET name=$2,description=$3,script=$4,arguments=$5,runtime=$8,settings=$9,schema=$10,codebase=$11,version=version+1,updated_at=now(),updated_by=$6 WHERE id::text=$1 AND version=$7`, id, in.Name, in.Description, script, arguments, user, in.Version, in.Runtime, settings, schema, in.Codebase)
		if err == nil && tag.RowsAffected() == 0 {
			if _, missing := m.load(r, id); missing != nil {
				platform.Error(w, 404, "Action not found")
			} else {
				platform.Error(w, 409, "This Action changed since you opened it. Reload it before saving.")
			}
			return
		}
	}
	if err != nil {
		platform.Error(w, 409, "Could not save the Action. Check that its name is unique in its workspace.")
		return
	}
	action := "action.create"
	if r.PathValue("id") != "" {
		action = "action.update"
		// Saving makes a new version: Run Without Approval turns off.
		clearHostWaiver(r.Context(), m.DB, id)
	}
	platform.Audit(m.DB, r, action, id, "success")
	m.recordVersion(r, id, strings.TrimSpace(in.Message), user)
	a, err := m.load(r, id)
	if err != nil {
		platform.Error(w, 500, "Could not load the saved Action")
		return
	}
	m.adoptLock(r.Context(), a, in.Lock)
	_, _ = m.queueLock(r.Context(), platform.CurrentUser(r), a)
	if m.Saved != nil {
		m.Saved(a.ID, a.Version, user, false)
	}
	platform.JSON(w, 200, a)
}

func (m *Module) remove(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	if m.hostPlaced(r.Context(), r.PathValue("id")) && !instanceAdmin(r.Context()) {
		platform.Error(w, 403, errHostAdmin.Error())
		return
	}
	var in struct {
		Version int `json:"version"`
	}
	if !platform.Decode(w, r, &in) {
		return
	}
	// Deleted Actions go to their workspace's trash.
	user := platform.CurrentUser(r).Username
	tx, err := m.DB.Begin(r.Context())
	if err != nil {
		platform.Error(w, 503, "Action storage unavailable")
		return
	}
	defer tx.Rollback(r.Context())
	if m.Trash != nil {
		err = m.Trash(r.Context(), tx, "action", r.PathValue("id"), user)
	}
	if err != nil {
		platform.Error(w, 500, "Could not move the Action to the trash")
		return
	}
	tag, err := tx.Exec(r.Context(), `DELETE FROM actions WHERE id::text=$1 AND version=$2`, r.PathValue("id"), in.Version)
	if err != nil {
		platform.Error(w, 500, "Could not delete the Action")
		return
	}
	if tag.RowsAffected() == 0 {
		platform.Error(w, 409, "The Action is missing or changed since you opened it")
		return
	}
	clearHostWaiver(r.Context(), tx, r.PathValue("id"))
	if tx.Commit(r.Context()) != nil {
		platform.Error(w, 500, "Could not delete the Action")
		return
	}
	platform.Audit(m.DB, r, "action.delete", r.PathValue("id"), "success")
	if m.Deleted != nil {
		m.Deleted(r.PathValue("id"), user)
	}
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

// run snapshots the current script so later edits never change an accepted run.
// runSource is where a run was started from: a dashboard panel, or a live
// block on a Docs page (docs:<page ID>).
var runSource = regexp.MustCompile(`^(dashboard:[A-Za-z0-9_-]{1,64}/panel:[A-Za-z0-9_.-]{1,64}|docs:[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12})$`)

func (m *Module) run(w http.ResponseWriter, r *http.Request) {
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
	if in.Version != a.Version {
		platform.Error(w, 409, "This Action changed since you opened it. Reload it before running.")
		return
	}
	if in.Source != "" {
		if !runSource.MatchString(in.Source) {
			platform.Error(w, 400, "source is dashboard:<id>/panel:<id> or docs:<page id>")
			return
		}
		// A dashboard panel's Action button or a Docs page's live block:
		// record which asked.
		what := "action.run.panel"
		if strings.HasPrefix(in.Source, "docs:") {
			what = "action.run.page"
		}
		platform.Audit(m.DB, r, what, a.ID+" "+in.Source, "requested")
	}
	p, err := runPayload(a.ID, a.Name, a.Runtime, a.Settings, a.Script, a.Arguments, a.Schema, in.Arguments)
	if err == nil && onHosts(a.Runtime, a.Settings) {
		// Only the deployed version runs on hosts, as a host run.
		p.UserID, p.Version, p.Caps = platform.CurrentUser(r).ID, a.Version, platform.RunCapsFrom(r.Context())
		m.startHost(w, r, a.WorkspaceID, p, "manual")
		return
	}
	if err == nil {
		p.Codebase = a.Codebase
		err = m.prepare(r.Context(), &p, a.WorkspaceID)
	}
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	p.UserID, p.Version, p.Caps = platform.CurrentUser(r).ID, a.Version, platform.RunCapsFrom(r.Context())
	m.startOrQueue(w, r, a.WorkspaceID, p, "Action: "+a.Name)
}

func (m *Module) runs(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	rows, err := m.DB.Query(r.Context(), `SELECT `+runDetail+` FROM jobs j LEFT JOIN action_results r ON r.job_id=j.id WHERE j.kind='action.run' AND j.resource='action:'||$1 ORDER BY j.sequence DESC LIMIT 50`, r.PathValue("id"))
	if err != nil {
		platform.Error(w, 500, "Could not load runs")
		return
	}
	defer rows.Close()
	out := []Run{}
	for rows.Next() {
		var run Run
		if err := rows.Scan(&run.ID, &run.State, &run.Actor, &run.CancelRequested, &run.CreatedAt, &run.StartedAt, &run.FinishedAt, &run.Test, &run.Version, &run.HasResult); err != nil {
			platform.Error(w, 500, "Could not read runs")
			return
		}
		out = append(out, run)
	}
	platform.JSON(w, 200, out)
}

func (m *Module) runtime(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	declarations, _ := m.Client()
	platform.JSON(w, 200, RuntimeInfo{Declarations: declarations, DenoVersion: m.DenoVersion(), Runtimes: Runtimes, Dialects: Dialects, Ecosystems: Ecosystems, Workflow: workflowTS})
}
