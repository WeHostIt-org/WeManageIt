package actions

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5/pgconn"
	"wemanageit/internal/modules/live"
	"wemanageit/internal/modules/workspaces"
	"wemanageit/internal/platform"
	"wemanageit/internal/sandbox"
)

// Sandbox templates (docs/AGENT-LIBRARY.md) are container sandboxes saved
// once per workspace and chosen by name: in a Script's settings, a Flow
// step or a Coding Agent. A run reads its template when it starts, so a
// change reaches every run that starts after it.

const libSchema = `
CREATE TABLE IF NOT EXISTS sandbox_templates (
 id uuid PRIMARY KEY, workspace_id uuid NOT NULL, name text NOT NULL, description text NOT NULL DEFAULT '',
 image text NOT NULL DEFAULT '', environment_id text NOT NULL DEFAULT '', timeout_seconds integer NOT NULL DEFAULT 0,
 profile jsonb NOT NULL, version integer NOT NULL DEFAULT 1,
 created_by text NOT NULL DEFAULT '', created_at timestamptz NOT NULL DEFAULT now(),
 updated_by text NOT NULL DEFAULT '', updated_at timestamptz NOT NULL DEFAULT now(), archived_at timestamptz
);
CREATE UNIQUE INDEX IF NOT EXISTS sandbox_templates_name ON sandbox_templates(workspace_id, lower(name)) WHERE archived_at IS NULL;
CREATE TABLE IF NOT EXISTS agent_volumes (
 id uuid PRIMARY KEY, workspace_id uuid NOT NULL, name text NOT NULL, description text NOT NULL DEFAULT '',
 environment_id text NOT NULL, limit_mb integer NOT NULL DEFAULT 0, copy_to text NOT NULL DEFAULT '',
 used_bytes bigint, copied text NOT NULL DEFAULT '', copied_at timestamptz, copy_error text NOT NULL DEFAULT '',
 job_id uuid, last_used timestamptz, version integer NOT NULL DEFAULT 1,
 created_by text NOT NULL DEFAULT '', created_at timestamptz NOT NULL DEFAULT now(),
 updated_by text NOT NULL DEFAULT '', updated_at timestamptz NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX IF NOT EXISTS agent_volumes_name ON agent_volumes(workspace_id, name);
ALTER TABLE action_results ADD COLUMN IF NOT EXISTS artifacts jsonb;
ALTER TABLE action_results ADD COLUMN IF NOT EXISTS agent_use jsonb;
ALTER TABLE action_tokens ADD COLUMN IF NOT EXISTS agent jsonb;
`

// maxTemplateTimeout is the longest run a template allows.
const maxTemplateTimeout = 24 * 3600

// SandboxTemplate is a saved container sandbox.
type SandboxTemplate struct {
	ID          string `json:"id"`
	WorkspaceID string `json:"workspaceId"`
	Name        string `json:"name"`
	Description string `json:"description"`
	// Image runs instead of the script's own runtime image; empty keeps it.
	Image string `json:"image"`
	// EnvironmentID is the Docker server; empty is the default one.
	EnvironmentID string `json:"environmentId"`
	// Environment is that server's name (read only).
	Environment string `json:"environment"`
	// TimeoutSeconds stops a run after this long; 0 leaves it to the run.
	TimeoutSeconds int             `json:"timeoutSeconds"`
	Profile        sandbox.Profile `json:"profile"`
	Version        int             `json:"version"`
	UpdatedAt      time.Time       `json:"updatedAt"`
	UpdatedBy      string          `json:"updatedBy"`
}

// SandboxTemplateInput creates or changes a template. Version is the one
// that was edited; a newer one is not overwritten.
type SandboxTemplateInput struct {
	WorkspaceID    string          `json:"workspaceId,omitempty"`
	Name           string          `json:"name"`
	Description    string          `json:"description"`
	Image          string          `json:"image"`
	EnvironmentID  string          `json:"environmentId"`
	TimeoutSeconds int             `json:"timeoutSeconds"`
	Profile        sandbox.Profile `json:"profile"`
	Version        int             `json:"version,omitempty"`
}

const (
	sandboxesPath = "/agent-library/sandboxes"
	volumesPath   = "/agent-library/volumes"
)

func (m *Module) registerLibrary(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/agent-library/sandboxes", m.listTemplates)
	mux.HandleFunc("POST /api/agent-library/sandboxes", m.createTemplate)
	mux.HandleFunc("PUT /api/agent-library/sandboxes/{id}", m.updateTemplate)
	mux.HandleFunc("POST /api/agent-library/sandboxes/{id}/archive", m.archiveTemplate)
	mux.HandleFunc("GET /api/agent-library/volumes", m.listVolumes)
	mux.HandleFunc("POST /api/agent-library/volumes", m.createVolume)
	mux.HandleFunc("PUT /api/agent-library/volumes/{id}", m.updateVolume)
	mux.HandleFunc("DELETE /api/agent-library/volumes/{id}", m.deleteVolume)
	mux.HandleFunc("GET /api/agent-library/volumes/{id}/files", m.volumeFiles)
	mux.HandleFunc("GET /api/agent-library/volumes/{id}/file", m.volumeFile)
}

func (m *Module) libraryChanged(ctx context.Context, path string) {
	_ = live.Publish(context.WithoutCancel(ctx), m.DB, path)
}

// libraryWorkspace is the workspace a list is for, when the caller is one
// of its members.
func (m *Module) libraryWorkspace(w http.ResponseWriter, r *http.Request) (string, bool) {
	if !platform.RequireRole(w, r, "admin") {
		return "", false
	}
	ws := r.URL.Query().Get("workspaceId")
	if ws == "" {
		ws = workspaces.DefaultID
	}
	if workspaces.CallerRole(r.Context(), m.DB, ws) == "" {
		platform.Error(w, 404, "Workspace not found")
		return "", false
	}
	return ws, true
}

// libraryNew checks who adds something to a workspace's library.
func (m *Module) libraryNew(w http.ResponseWriter, r *http.Request, ws string) bool {
	if ws == "" || !workspaces.Exists(r.Context(), m.DB, ws) {
		platform.Error(w, 400, "Choose an existing workspace")
		return false
	}
	return workspaces.RequireDeveloper(w, r, m.DB, ws)
}

func uniqueViolation(err error) bool {
	var e *pgconn.PgError
	return errors.As(err, &e) && e.Code == "23505"
}

const templateColumns = `t.id::text,t.workspace_id::text,t.name,t.description,t.image,t.environment_id,COALESCE((SELECT name FROM environments e WHERE e.id::text=t.environment_id),''),t.timeout_seconds,t.profile,t.version,t.updated_at,t.updated_by`

func scanTemplate(row interface{ Scan(...any) error }) (SandboxTemplate, error) {
	var t SandboxTemplate
	err := row.Scan(&t.ID, &t.WorkspaceID, &t.Name, &t.Description, &t.Image, &t.EnvironmentID, &t.Environment, &t.TimeoutSeconds, &t.Profile, &t.Version, &t.UpdatedAt, &t.UpdatedBy)
	return t, err
}

// template reads a workspace's template by ID; workspace "" reads any.
func (m *Module) template(ctx context.Context, workspace, id string) (SandboxTemplate, error) {
	t, err := scanTemplate(m.DB.QueryRow(ctx, `SELECT `+templateColumns+` FROM sandbox_templates t WHERE t.id::text=$1 AND ($2='' OR t.workspace_id::text=$2) AND t.archived_at IS NULL`, id, workspace))
	if err != nil {
		return t, errors.New("The sandbox template is not in this workspace's Agent Library any more; choose another")
	}
	return t, nil
}

func (m *Module) listTemplates(w http.ResponseWriter, r *http.Request) {
	ws, ok := m.libraryWorkspace(w, r)
	if !ok {
		return
	}
	rows, err := m.DB.Query(r.Context(), `SELECT `+templateColumns+` FROM sandbox_templates t WHERE t.workspace_id::text=$1 AND t.archived_at IS NULL ORDER BY lower(t.name) LIMIT 500`, ws)
	if err != nil {
		platform.Error(w, 500, "Could not load the sandbox templates")
		return
	}
	defer rows.Close()
	out := []SandboxTemplate{}
	for rows.Next() {
		t, err := scanTemplate(rows)
		if err != nil {
			platform.Error(w, 500, "Could not read the sandbox templates")
			return
		}
		out = append(out, t)
	}
	platform.JSON(w, 200, out)
}

// dockerServer reports whether an environment runs containers.
func (m *Module) dockerServer(ctx context.Context, id string) bool {
	var docker bool
	return m.DB.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM environments WHERE id::text=$1 AND kind<>'kubernetes')`, id).Scan(&docker) == nil && docker
}

// mayUseServer checks that someone acting through a workspace role may
// place work on a Docker server.
func (m *Module) mayUseServer(ctx context.Context, id string) error {
	if !m.dockerServer(ctx, id) {
		return errors.New("Choose a Docker server")
	}
	return m.mayBind(ctx, "", Settings{EnvironmentID: id})
}

// checkTemplate tidies a template; current is what it replaces, which a
// developer may keep but not widen.
func (m *Module) checkTemplate(ctx context.Context, in *SandboxTemplateInput, current *SandboxTemplate) error {
	in.Name, in.Description, in.Image, in.EnvironmentID = strings.TrimSpace(in.Name), strings.TrimSpace(in.Description), strings.TrimSpace(in.Image), strings.TrimSpace(in.EnvironmentID)
	switch {
	case in.Name == "" || utf8.RuneCountInString(in.Name) > 80:
		return errors.New("Name the template, in at most 80 characters")
	case utf8.RuneCountInString(in.Description) > 300:
		return errors.New("Keep the description to 300 characters")
	case in.Image != "" && !imageRef.MatchString(in.Image):
		return errors.New("Use a valid image reference")
	case in.TimeoutSeconds < 0 || in.TimeoutSeconds > maxTemplateTimeout:
		return errors.New("The time limit is 0 (none) to 24 hours")
	}
	in.Profile.Mode = "container"
	if err := in.Profile.Normalize(); err != nil {
		return err
	}
	if in.EnvironmentID != "" && (current == nil || current.EnvironmentID != in.EnvironmentID) {
		if err := m.mayUseServer(ctx, in.EnvironmentID); err != nil {
			return err
		}
	}
	if !workspaces.Delegated(ctx) || platform.ContextUser(ctx).ID == "" {
		return nil
	}
	had := map[string]bool{}
	if current != nil {
		for _, p := range current.Profile.ReadPaths {
			had["r"+p] = true
		}
		for _, p := range current.Profile.WritePaths {
			had["r"+p], had["w"+p] = true, true
		}
		// A folder an administrator shared from one server is not one of
		// another server's.
		if current.EnvironmentID != in.EnvironmentID {
			had = map[string]bool{}
		}
	}
	for _, p := range in.Profile.ReadPaths {
		if !had["r"+p] {
			return errSandboxPaths
		}
	}
	for _, p := range in.Profile.WritePaths {
		if !had["w"+p] {
			return errSandboxPaths
		}
	}
	return nil
}

func (m *Module) templateFailed(w http.ResponseWriter, err error) {
	if uniqueViolation(err) {
		platform.Error(w, 409, "A sandbox template in this workspace already has that name")
		return
	}
	platform.Error(w, 500, "Could not save the sandbox template")
}

func (m *Module) createTemplate(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in SandboxTemplateInput
	if !platform.Decode(w, r, &in) || !m.libraryNew(w, r, in.WorkspaceID) {
		return
	}
	if err := m.checkTemplate(r.Context(), &in, nil); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	id, user := platform.ID(), platform.CurrentUser(r).Username
	profile, _ := json.Marshal(in.Profile)
	if _, err := m.DB.Exec(r.Context(), `INSERT INTO sandbox_templates(id,workspace_id,name,description,image,environment_id,timeout_seconds,profile,created_by,updated_by) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$9)`,
		id, in.WorkspaceID, in.Name, in.Description, in.Image, in.EnvironmentID, in.TimeoutSeconds, profile, user); err != nil {
		m.templateFailed(w, err)
		return
	}
	platform.Audit(m.DB, r, "agent.sandbox.create", id, "success")
	m.libraryChanged(r.Context(), sandboxesPath)
	t, _ := m.template(r.Context(), "", id)
	platform.JSON(w, 201, t)
}

// templateOf reads the path's template for a developer of its workspace.
func (m *Module) templateOf(w http.ResponseWriter, r *http.Request) (SandboxTemplate, bool) {
	if !platform.RequireRole(w, r, "admin") {
		return SandboxTemplate{}, false
	}
	t, err := m.template(r.Context(), "", r.PathValue("id"))
	if err != nil || workspaces.CallerRole(r.Context(), m.DB, t.WorkspaceID) == "" {
		platform.Error(w, 404, "Sandbox template not found")
		return t, false
	}
	return t, workspaces.RequireDeveloper(w, r, m.DB, t.WorkspaceID)
}

func (m *Module) updateTemplate(w http.ResponseWriter, r *http.Request) {
	t, ok := m.templateOf(w, r)
	if !ok {
		return
	}
	var in SandboxTemplateInput
	if !platform.Decode(w, r, &in) {
		return
	}
	if err := m.checkTemplate(r.Context(), &in, &t); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	if in.Version == 0 {
		in.Version = t.Version
	}
	profile, _ := json.Marshal(in.Profile)
	tag, err := m.DB.Exec(r.Context(), `UPDATE sandbox_templates SET name=$2,description=$3,image=$4,environment_id=$5,timeout_seconds=$6,profile=$7,updated_by=$8,updated_at=now(),version=version+1 WHERE id=$1 AND version=$9 AND archived_at IS NULL`,
		t.ID, in.Name, in.Description, in.Image, in.EnvironmentID, in.TimeoutSeconds, profile, platform.CurrentUser(r).Username, in.Version)
	if err != nil {
		m.templateFailed(w, err)
		return
	}
	if tag.RowsAffected() == 0 {
		platform.Error(w, 409, "Someone saved this sandbox template meanwhile; open it again")
		return
	}
	platform.Audit(m.DB, r, "agent.sandbox.update", t.ID, "success")
	m.libraryChanged(r.Context(), sandboxesPath)
	t, _ = m.template(r.Context(), "", t.ID)
	platform.JSON(w, 200, t)
}

func (m *Module) archiveTemplate(w http.ResponseWriter, r *http.Request) {
	t, ok := m.templateOf(w, r)
	if !ok {
		return
	}
	var name string
	if m.DB.QueryRow(r.Context(), `SELECT name FROM actions WHERE workspace_id::text=$1 AND settings->>'sandboxTemplate'=$2 ORDER BY name LIMIT 1`, t.WorkspaceID, t.ID).Scan(&name) == nil {
		platform.Error(w, 409, name+" uses this template; choose another there first")
		return
	}
	if _, err := m.DB.Exec(r.Context(), `UPDATE sandbox_templates SET archived_at=now(),updated_by=$2 WHERE id=$1`, t.ID, platform.CurrentUser(r).Username); err != nil {
		platform.Error(w, 500, "Could not archive the sandbox template")
		return
	}
	platform.Audit(m.DB, r, "agent.sandbox.archive", t.ID, "success")
	m.libraryChanged(r.Context(), sandboxesPath)
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

// templateSettings checks a script that runs in a template: it always runs
// in a container, on the server the template names.
func (m *Module) templateSettings(ctx context.Context, in *Input, controls Settings) (Settings, error) {
	rt, ok := RuntimeByID(in.Runtime)
	if in.Runtime == "" {
		rt, ok = Runtimes[0], true
	}
	switch {
	case !ok:
		return controls, errors.New("Unknown runtime")
	case rt.Kind == "sql" || rt.Kind == "ssh":
		return controls, errors.New("SQL and SSH Actions run their statements and commands elsewhere; they take no sandbox")
	case controls.Placement == PlacementHost:
		return controls, errors.New("Scripts on Server hosts run without a sandbox; choose another place to run, or no template")
	case controls.Tag != "":
		return controls, errors.New("Sandbox templates run on a Docker server from Core; remove the worker tag")
	}
	ws := in.WorkspaceID
	if in.workspace != "" {
		ws = in.workspace
	}
	if ws == "" {
		ws = workspaces.DefaultID
	}
	t, err := m.template(ctx, ws, controls.Template)
	if err != nil {
		return controls, err
	}
	controls.EnvironmentID, controls.Sandbox = "", nil
	if rt.Kind == "container" {
		controls.Placement = PlacementContainer
		if controls.Image == "" && rt.ID == "container" && t.Image == "" && !in.agent {
			return controls, errors.New("Choose the image to run, or a sandbox template that has one")
		}
	}
	return controls, nil
}

// applyTemplate puts a run in its template as the template is now.
func (m *Module) applyTemplate(ctx context.Context, p *payload, out io.Writer) error {
	if p.Settings.Template == "" {
		return nil
	}
	t, err := m.template(ctx, p.Workspace, p.Settings.Template)
	if err != nil {
		return err
	}
	prof := t.Profile
	p.Settings.Sandbox = &prof
	p.Settings.EnvironmentID = t.EnvironmentID
	if p.Settings.EnvironmentID == "" {
		if p.Settings.EnvironmentID = m.defaultServer(ctx); p.Settings.EnvironmentID == "" {
			return fmt.Errorf("The sandbox template %s names no Docker server and there is no Default Docker Server for Container Runtimes; set one of them", t.Name)
		}
		if err = m.defaultServerAllowed(ctx, p.Job, p.UserID, p.Settings.EnvironmentID); err != nil {
			return err
		}
	}
	if p.Settings.Image == "" {
		p.Settings.Image = t.Image
	}
	if p.Agent != nil {
		if prof.Network == "none" {
			return fmt.Errorf("The sandbox template %s has no network, and a coding agent reaches its model through WeManageIt; choose one with a network", t.Name)
		}
		if p.Settings.Image == "" {
			p.Settings.Image = AgentImage
		}
		if prof.User == "" {
			// Claude Code does not work without asking as root.
			p.Settings.Sandbox.User = "1000:1000"
		}
	}
	if t.TimeoutSeconds > 0 && (p.TimeoutSeconds == 0 || p.TimeoutSeconds > t.TimeoutSeconds) {
		p.TimeoutSeconds = t.TimeoutSeconds
	}
	fmt.Fprintf(out, "Sandbox template: %s.\n", t.Name)
	return nil
}
