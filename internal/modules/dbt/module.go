// Package dbt keeps a workspace's dbt projects: their files, the graph of
// their models, and the runs that build them on workers or Docker servers.
package dbt

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"wemanageit/internal/modules/actions"
	"wemanageit/internal/modules/git"
	"wemanageit/internal/modules/schedules"
	"wemanageit/internal/modules/workspaces"
	"wemanageit/internal/platform"
)

//go:embed run.py
var runner string

const schema = `
CREATE TABLE IF NOT EXISTS dbt_projects (
 id uuid PRIMARY KEY, workspace_id uuid NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
 name text NOT NULL, description text NOT NULL DEFAULT '',
 url text NOT NULL DEFAULT '', branch text NOT NULL DEFAULT '', folder text NOT NULL DEFAULT '',
 git_user text NOT NULL DEFAULT '', git_token text NOT NULL DEFAULT '', private boolean NOT NULL DEFAULT false,
 commit text NOT NULL DEFAULT '', pulled_at timestamptz,
 files jsonb NOT NULL DEFAULT '{}', edits jsonb NOT NULL DEFAULT '{}',
 connection text NOT NULL, db_schema text NOT NULL, threads integer NOT NULL DEFAULT 4, timeout_minutes integer NOT NULL DEFAULT 60,
 settings jsonb NOT NULL DEFAULT '{}',
 schedule text NOT NULL DEFAULT '', timezone text NOT NULL DEFAULT 'UTC', schedule_select text NOT NULL DEFAULT '', pull_first boolean NOT NULL DEFAULT true,
 next_run timestamptz, schedule_error text NOT NULL DEFAULT '',
 graph jsonb, graph_at timestamptz, graph_error text NOT NULL DEFAULT '', graph_files text NOT NULL DEFAULT '',
 owner_id uuid NOT NULL, owner_name text NOT NULL, version integer NOT NULL DEFAULT 1,
 updated_at timestamptz NOT NULL DEFAULT now(), updated_by text NOT NULL DEFAULT '',
 UNIQUE(workspace_id, name)
);
CREATE TABLE IF NOT EXISTS dbt_runs (
 id uuid PRIMARY KEY, sequence bigserial UNIQUE NOT NULL, project_id uuid NOT NULL REFERENCES dbt_projects(id) ON DELETE CASCADE,
 command text NOT NULL, selection text NOT NULL DEFAULT '', full_refresh boolean NOT NULL DEFAULT false,
 reason text NOT NULL, actor text NOT NULL, commit text NOT NULL DEFAULT '', edited integer NOT NULL DEFAULT 0, files text NOT NULL DEFAULT '',
 job_id uuid, state text NOT NULL DEFAULT 'pending', error text NOT NULL DEFAULT '', results jsonb NOT NULL DEFAULT '[]',
 created_at timestamptz NOT NULL DEFAULT now(), started_at timestamptz, finished_at timestamptz
);
CREATE INDEX IF NOT EXISTS dbt_runs_project ON dbt_runs(project_id, sequence DESC);
CREATE INDEX IF NOT EXISTS dbt_runs_open ON dbt_runs(job_id) WHERE state IN ('pending','running');
INSERT INTO module_migrations(module,version) VALUES('dbt',1) ON CONFLICT DO NOTHING;
`

type Module struct {
	DB      *pgxpool.Pool
	Vault   *platform.Vault
	Actions *actions.Module
	// ResourceType is the type of a workspace's connection resource, or "".
	ResourceType func(ctx context.Context, workspace, name string) string
	// Read fetches a repository's branch for read. Its branch reaches a
	// private address only when private.
	Read func(ctx context.Context, address, branch, user, token string, private bool, read func(Repository) error) error
}

// Repository is one fetched commit (a *git.Tree).
type Repository interface {
	Commit() string
	Sizes(dir string) (map[string]int64, error)
	ReadBytes(file string, limit int) ([]byte, error)
}

func New(ctx context.Context, db *pgxpool.Pool, vault *platform.Vault, scripts *actions.Module) (*Module, error) {
	tx, err := db.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext(current_schema() || ':wmi.dbt.schema'))`); err != nil {
		return nil, err
	}
	var exists bool
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM module_migrations WHERE module='dbt' AND version=1)`).Scan(&exists); err != nil {
		return nil, err
	}
	if !exists {
		if _, err = tx.Exec(ctx, schema); err != nil {
			return nil, err
		}
	}
	return &Module{DB: db, Vault: vault, Actions: scripts}, tx.Commit(ctx)
}

func (m *Module) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/workspaces/{id}/dbt-projects", m.list)
	mux.HandleFunc("POST /api/workspaces/{id}/dbt-projects", m.create)
	mux.HandleFunc("GET /api/workspaces/{id}/dbt-projects/{project}", m.get)
	mux.HandleFunc("PUT /api/workspaces/{id}/dbt-projects/{project}", m.update)
	mux.HandleFunc("DELETE /api/workspaces/{id}/dbt-projects/{project}", m.remove)
	mux.HandleFunc("POST /api/workspaces/{id}/dbt-projects/{project}/pull", m.pull)
	mux.HandleFunc("GET /api/workspaces/{id}/dbt-projects/{project}/file", m.readFile)
	mux.HandleFunc("PUT /api/workspaces/{id}/dbt-projects/{project}/file", m.writeFile)
	mux.HandleFunc("POST /api/workspaces/{id}/dbt-projects/{project}/runs", m.start)
	mux.HandleFunc("GET /api/workspaces/{id}/dbt-projects/{project}/runs/{run}", m.readRun)
	mux.HandleFunc("POST /api/workspaces/{id}/dbt-projects/{project}/runs/{run}/cancel", m.cancel)
}

// Settings are how a project is built.
type Settings struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	// URL is the project's https:// repository; empty for uploaded files.
	URL    string `json:"url"`
	Branch string `json:"branch"`
	// Folder holds dbt_project.yml, "" for the repository's top.
	Folder  string `json:"folder"`
	GitUser string `json:"gitUser"`
	// Connection names the workspace's PostgreSQL resource it builds in,
	// and Schema the schema dbt writes to.
	Connection string `json:"connection"`
	Schema     string `json:"schema"`
	Threads    int    `json:"threads"`
	// TimeoutMinutes stops a run that takes longer.
	TimeoutMinutes int `json:"timeoutMinutes"`
	// Tag names the workers runs use; EnvironmentID a Docker server instead.
	Tag           string `json:"tag"`
	EnvironmentID string `json:"environmentId"`
	// Schedule is a cron expression in Timezone; "" builds by hand only.
	Schedule       string `json:"schedule"`
	Timezone       string `json:"timezone"`
	ScheduleSelect string `json:"scheduleSelect"`
	// PullFirst pulls the repository before a scheduled build.
	PullFirst bool `json:"pullFirst"`
}

// Input creates or updates a project.
type Input struct {
	Settings
	// GitToken replaces the repository's token; empty keeps it, and "-"
	// removes it.
	GitToken string `json:"gitToken,omitempty"`
	// Files replace the files of a project that has no repository.
	Files   map[string]string `json:"files,omitempty"`
	Version int               `json:"version"`
}

// Project is one dbt project.
type Project struct {
	ID          string `json:"id"`
	WorkspaceID string `json:"workspaceId"`
	Settings
	HasGitToken   bool       `json:"hasGitToken"`
	Commit        string     `json:"commit"`
	PulledAt      *time.Time `json:"pulledAt"`
	NextRun       *time.Time `json:"nextRun"`
	ScheduleError string     `json:"scheduleError"`
	Owner         string     `json:"owner"`
	Version       int        `json:"version"`
	UpdatedAt     time.Time  `json:"updatedAt"`
	UpdatedBy     string     `json:"updatedBy"`
	// Models counts the project's models once its graph is read.
	Models int `json:"models"`
	// LastRun is the newest run that built or tested something.
	LastRun *Run `json:"lastRun"`
}

// File is one of a project's files; Change is "edited", "added" or
// "removed" for a change made here since the last pull.
type File struct {
	Path   string `json:"path"`
	Size   int    `json:"size"`
	Change string `json:"change"`
}

// NodeState is a node with what the newest runs did with it.
type NodeState struct {
	Node
	// Last is its newest result, and TestResults its tests' newest.
	Last        *Result    `json:"last"`
	LastAt      *time.Time `json:"lastAt"`
	TestResults []Result   `json:"testResults"`
}

// Detail is a project with its files, graph and recent runs.
type Detail struct {
	Project
	Files []File `json:"files"`
	// Graph is empty until dbt has read the project; GraphStale says the
	// files changed since.
	Graph      []NodeState `json:"graph"`
	GraphAt    *time.Time  `json:"graphAt"`
	GraphError string      `json:"graphError"`
	GraphStale bool        `json:"graphStale"`
	// Reading is the run that is reading the graph now.
	Reading string `json:"reading"`
	Runs    []Run  `json:"runs"`
}

const columns = `p.id::text,p.workspace_id::text,p.name,p.description,p.url,p.branch,p.folder,p.git_user,p.connection,p.db_schema,p.threads,p.timeout_minutes,p.settings,
 p.schedule,p.timezone,p.schedule_select,p.pull_first,p.git_token<>'',p.commit,p.pulled_at,p.next_run,p.schedule_error,p.owner_name,p.version,p.updated_at,p.updated_by,
 (SELECT count(*) FROM jsonb_array_elements(COALESCE(p.graph,'[]')) n WHERE n->>'kind'='model')`

func scan(row pgx.Row) (Project, error) {
	var p Project
	var settings []byte
	err := row.Scan(&p.ID, &p.WorkspaceID, &p.Name, &p.Description, &p.URL, &p.Branch, &p.Folder, &p.GitUser, &p.Connection, &p.Schema, &p.Threads, &p.TimeoutMinutes, &settings,
		&p.Schedule, &p.Timezone, &p.ScheduleSelect, &p.PullFirst, &p.HasGitToken, &p.Commit, &p.PulledAt, &p.NextRun, &p.ScheduleError, &p.Owner, &p.Version, &p.UpdatedAt, &p.UpdatedBy, &p.Models)
	if err == nil {
		var s actions.Settings
		_ = json.Unmarshal(settings, &s)
		p.Tag, p.EnvironmentID = s.Tag, s.EnvironmentID
	}
	return p, err
}

func rank(role string) int {
	return map[string]int{"viewer": 1, "operator": 2, "developer": 3, "admin": 4, "owner": 5}[role]
}

func (m *Module) caller(w http.ResponseWriter, r *http.Request, need string) bool {
	role := ""
	if workspaces.Exists(r.Context(), m.DB, r.PathValue("id")) {
		role = workspaces.Role(r.Context(), m.DB, r.PathValue("id"), workspaces.Caller(r.Context()))
	}
	switch {
	case role == "":
		platform.Error(w, 404, "Workspace not found")
		return false
	case rank(role) < rank(need):
		platform.Error(w, 403, "You do not have permission for this operation")
		return false
	}
	return true
}

func (m *Module) project(ctx context.Context, workspace, id string) (Project, error) {
	return scan(m.DB.QueryRow(ctx, `SELECT `+columns+` FROM dbt_projects p WHERE p.workspace_id::text=$1 AND p.id::text=$2`, workspace, id))
}

// load reads the path's project for a caller with at least need.
func (m *Module) load(w http.ResponseWriter, r *http.Request, need string) (Project, bool) {
	if !m.caller(w, r, need) {
		return Project{}, false
	}
	p, err := m.project(r.Context(), r.PathValue("id"), r.PathValue("project"))
	if err != nil {
		platform.Error(w, 404, "dbt project not found")
		return p, false
	}
	return p, true
}

func (m *Module) list(w http.ResponseWriter, r *http.Request) {
	if !m.caller(w, r, "viewer") {
		return
	}
	ctx := r.Context()
	m.Settle(ctx)
	rows, err := m.DB.Query(ctx, `SELECT `+columns+` FROM dbt_projects p WHERE p.workspace_id::text=$1 ORDER BY p.name`, r.PathValue("id"))
	if err != nil {
		platform.Error(w, 500, "Could not load the dbt projects")
		return
	}
	out := []Project{}
	for rows.Next() {
		if p, err := scan(rows); err == nil {
			out = append(out, p)
		}
	}
	rows.Close()
	for i := range out {
		if runs := m.runs(ctx, out[i].ID, 1); len(runs) > 0 {
			out[i].LastRun = &runs[0]
		}
	}
	platform.JSON(w, 200, out)
}

var (
	projectName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9 _.-]{0,79}$`)
	schemaName  = regexp.MustCompile(`^[a-z_][a-z0-9_]{0,62}$`)
)

// check fills in defaults and refuses settings a run cannot use.
func (m *Module) check(ctx context.Context, workspace string, s *Settings) (next *time.Time, err error) {
	s.Name, s.URL, s.Branch, s.Connection, s.Schema = strings.TrimSpace(s.Name), strings.TrimSpace(s.URL), strings.TrimSpace(s.Branch), strings.TrimSpace(s.Connection), strings.TrimSpace(s.Schema)
	s.Folder, s.Schedule, s.Tag = strings.Trim(strings.TrimSpace(s.Folder), "/"), strings.TrimSpace(s.Schedule), strings.TrimSpace(s.Tag)
	if s.Threads == 0 {
		s.Threads = 4
	}
	if s.TimeoutMinutes == 0 {
		s.TimeoutMinutes = 60
	}
	if s.Timezone == "" {
		s.Timezone = "UTC"
	}
	if s.URL == "" {
		s.Branch, s.Folder, s.GitUser = "", "", ""
	} else if s.Branch == "" {
		s.Branch = "main"
	}
	switch {
	case !projectName.MatchString(s.Name):
		return nil, errors.New("Name the project with 1–80 letters, digits, spaces, dots, dashes and underscores")
	case utf8.RuneCountInString(s.Description) > 500:
		return nil, errors.New("Keep the description to 500 characters")
	case s.URL != "" && !strings.HasPrefix(s.URL, "https://"):
		return nil, errors.New("Use the repository's https:// address")
	case s.URL != "" && !git.ValidBranch(s.Branch):
		return nil, errors.New("Give the branch's name")
	case s.Folder != "" && !validPath(s.Folder):
		return nil, errors.New("Give the folder that holds dbt_project.yml, such as analytics/dbt")
	case s.Threads < 1 || s.Threads > 16:
		return nil, errors.New("Use 1 to 16 threads")
	case s.TimeoutMinutes < 1 || s.TimeoutMinutes > 720:
		return nil, errors.New("Stop a run after 1 to 720 minutes")
	case !schemaName.MatchString(s.Schema):
		return nil, errors.New("Name the schema dbt writes to with small letters, digits and underscores")
	case s.Tag != "" && s.EnvironmentID != "":
		return nil, errors.New("Choose workers or a Docker server, not both")
	}
	if kind := m.ResourceType(ctx, workspace, s.Connection); kind != "postgresql" {
		return nil, errors.New("Choose a PostgreSQL connection of this workspace")
	}
	if s.ScheduleSelect, err = checkSelect(s.ScheduleSelect); err != nil {
		return nil, err
	}
	if s.Schedule != "" {
		at, err := schedules.Next(s.Schedule, s.Timezone, time.Now())
		if err != nil {
			return nil, err
		}
		next = &at
	}
	_, err = m.snapshot(m.raised(ctx, workspace), workspace, *s, nil)
	return next, err
}

// raised marks ctx as a request a workspace role was raised for, so what
// the settings name is checked against the caller's own access.
func (m *Module) raised(ctx context.Context, workspace string) context.Context {
	u := workspaces.Caller(ctx)
	if u.Role == "admin" {
		return ctx
	}
	return platform.WithDelegation(ctx, platform.Delegation{Grant: "workspace:" + workspace + ":developer", Role: u.Role})
}

func runtimeSettings(s Settings) actions.Settings {
	return actions.Settings{Tag: s.Tag, EnvironmentID: s.EnvironmentID}
}

// snapshot is the script a run of the project executes.
func (m *Module) snapshot(ctx context.Context, workspace string, s Settings, files map[string]string) (actions.Snapshot, error) {
	set := runtimeSettings(s)
	if set.EnvironmentID != "" {
		set.Placement = actions.PlacementContainer
	}
	snap, err := m.Actions.SnapshotScript(ctx, workspace, "", "dbt "+s.Name, "python", set, runner)
	if err != nil {
		return snap, err
	}
	snap.Files = make(map[string]string, len(files))
	for name, body := range files {
		snap.Files["dbt/"+name] = body
	}
	return snap, nil
}

// fetch reads the project's files from its repository.
func (m *Module) fetch(ctx context.Context, s Settings, token string, private bool) (commit string, files map[string]string, err error) {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	err = m.Read(ctx, s.URL, s.Branch, s.GitUser, token, private, func(t Repository) error {
		sizes, err := t.Sizes(s.Folder)
		if err != nil {
			return err
		}
		found, total := map[string]string{}, int64(0)
		for name, size := range sizes {
			rel := name
			if s.Folder != "" {
				var in bool
				if rel, in = strings.CutPrefix(name, s.Folder+"/"); !in {
					continue
				}
			}
			if skip(rel) {
				continue
			}
			if total += size; total > 4*maxTotal || len(found) >= maxFiles {
				return errors.New("There are too many files here for a dbt project; choose the folder that holds dbt_project.yml")
			}
			body, err := t.ReadBytes(name, maxFile)
			if err != nil {
				return errors.New("Could not read " + name + ": " + err.Error())
			}
			found[rel] = string(body)
		}
		commit = t.Commit()
		files, err = tidy(found)
		return err
	})
	return commit, files, err
}

func (m *Module) sealed(id, token string) string {
	if token == "" {
		return ""
	}
	return m.Vault.SealFor("dbt.git", id, token)
}

func (m *Module) create(w http.ResponseWriter, r *http.Request) {
	var in Input
	if !m.caller(w, r, "developer") || !platform.DecodeLimit(w, r, &in, 3*maxTotal) {
		return
	}
	ctx, ws, u := r.Context(), r.PathValue("id"), workspaces.Caller(r.Context())
	next, err := m.check(ctx, ws, &in.Settings)
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	if in.GitToken == "-" || in.URL == "" {
		in.GitToken = ""
	}
	commit, files := "", in.Files
	if in.URL != "" {
		commit, files, err = m.fetch(ctx, in.Settings, in.GitToken, u.Role == "admin")
	} else {
		files, err = tidy(files)
	}
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	id := platform.ID()
	body, _ := json.Marshal(files)
	settings, _ := json.Marshal(runtimeSettings(in.Settings))
	_, err = m.DB.Exec(ctx, `INSERT INTO dbt_projects(id,workspace_id,name,description,url,branch,folder,git_user,git_token,private,commit,pulled_at,files,connection,db_schema,threads,timeout_minutes,settings,
 schedule,timezone,schedule_select,pull_first,next_run,owner_id,owner_name,updated_by)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,CASE WHEN $5='' THEN NULL ELSE now() END,$12,$13,$14,$15,$16,$17,$18,$19,$20,$21,$22,$23,$24,$24)`,
		id, ws, in.Name, in.Description, in.URL, in.Branch, in.Folder, in.GitUser, m.sealed(id, in.GitToken), u.Role == "admin", commit, body, in.Connection, in.Schema, in.Threads, in.TimeoutMinutes, settings,
		in.Schedule, in.Timezone, in.ScheduleSelect, in.PullFirst, next, u.ID, u.Username)
	if !saved(w, err, in.Name) {
		return
	}
	platform.Audit(m.DB, r, "dbt.create", id, "success")
	p, err := m.project(ctx, ws, id)
	if err != nil {
		platform.Error(w, 500, "Could not load the dbt project")
		return
	}
	// The graph is read at once; a project whose graph cannot be read yet
	// (no worker is online, say) is imported all the same.
	if _, err = m.queue(ctx, p, u, "import", "parse", "", false); err != nil {
		_, _ = m.DB.Exec(ctx, `UPDATE dbt_projects SET graph_error=$2 WHERE id::text=$1`, id, err.Error())
	}
	platform.JSON(w, 200, m.detail(ctx, p))
}

func saved(w http.ResponseWriter, err error, name string) bool {
	var pgErr *pgconn.PgError
	switch {
	case errors.As(err, &pgErr) && pgErr.Code == "23505":
		platform.Error(w, 409, "A dbt project named "+name+" already exists in this workspace")
		return false
	case err != nil:
		platform.Error(w, 500, "Could not save the dbt project")
		return false
	}
	return true
}

func (m *Module) update(w http.ResponseWriter, r *http.Request) {
	p, ok := m.load(w, r, "developer")
	if !ok {
		return
	}
	var in Input
	if !platform.DecodeLimit(w, r, &in, 3*maxTotal) {
		return
	}
	ctx, u := r.Context(), workspaces.Caller(r.Context())
	next, err := m.check(ctx, p.WorkspaceID, &in.Settings)
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	token, private, err := m.credential(ctx, p.ID)
	if err != nil {
		platform.Error(w, 500, err.Error())
		return
	}
	moved := in.URL != p.URL
	switch {
	case in.GitToken == "-" || in.URL == "":
		token = ""
	case in.GitToken != "":
		token = in.GitToken
	case moved && token != "":
		// A saved token never goes to an address it was not given for.
		platform.Error(w, 400, "Enter the token again for the new repository address")
		return
	}
	// Whoever saves decides, with their own reach, whether a private
	// address may be read.
	if moved || in.GitToken != "" {
		private = u.Role == "admin"
	}
	commit, files := p.Commit, []byte(nil)
	if in.URL != "" && (moved || in.Branch != p.Branch || in.Folder != p.Folder) {
		var found map[string]string
		if commit, found, err = m.fetch(ctx, in.Settings, token, private); err == nil {
			files, _ = json.Marshal(found)
		}
	} else if in.URL == "" && len(in.Files) > 0 {
		var found map[string]string
		if found, err = tidy(in.Files); err == nil {
			files, _ = json.Marshal(found)
		}
	}
	if in.URL == "" {
		commit = ""
	}
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	settings, _ := json.Marshal(runtimeSettings(in.Settings))
	// Scheduled builds act as whoever saved the project last.
	tag, err := m.DB.Exec(ctx, `UPDATE dbt_projects SET name=$2,description=$3,url=$4,branch=$5,folder=$6,git_user=$7,git_token=$8,private=$9,commit=$10,
 files=COALESCE($11::jsonb,files),pulled_at=CASE WHEN $11::jsonb IS NULL THEN pulled_at ELSE now() END,connection=$12,db_schema=$13,threads=$14,timeout_minutes=$15,settings=$16,
 schedule=$17,timezone=$18,schedule_select=$19,pull_first=$20,next_run=$21,schedule_error='',owner_id=$22,owner_name=$23,updated_by=$23,updated_at=now(),version=version+1
 WHERE id::text=$1 AND version=$24`, p.ID, in.Name, in.Description, in.URL, in.Branch, in.Folder, in.GitUser, m.sealed(p.ID, token), private, commit,
		files, in.Connection, in.Schema, in.Threads, in.TimeoutMinutes, settings, in.Schedule, in.Timezone, in.ScheduleSelect, in.PullFirst, next, u.ID, u.Username, in.Version)
	if err == nil && tag.RowsAffected() == 0 {
		platform.Error(w, 409, "Someone changed this project; reload it")
		return
	}
	if !saved(w, err, in.Name) {
		return
	}
	platform.Audit(m.DB, r, "dbt.update", p.ID, "success")
	if p, err = m.project(ctx, p.WorkspaceID, p.ID); err != nil {
		platform.Error(w, 500, "Could not load the dbt project")
		return
	}
	platform.JSON(w, 200, m.detail(ctx, p))
}

func (m *Module) remove(w http.ResponseWriter, r *http.Request) {
	p, ok := m.load(w, r, "developer")
	if !ok {
		return
	}
	if _, err := m.DB.Exec(r.Context(), `DELETE FROM dbt_projects WHERE id::text=$1`, p.ID); err != nil {
		platform.Error(w, 500, "Could not delete the dbt project")
		return
	}
	platform.Audit(m.DB, r, "dbt.delete", p.ID, "success")
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

func (m *Module) credential(ctx context.Context, id string) (token string, private bool, err error) {
	var sealed string
	if err = m.DB.QueryRow(ctx, `SELECT git_token,private FROM dbt_projects WHERE id::text=$1`, id).Scan(&sealed, &private); err != nil || sealed == "" {
		return "", private, err
	}
	token, err = m.Vault.OpenBound("dbt.git", id, sealed)
	if err != nil {
		err = errors.New("Could not open the repository's token; enter it again")
	}
	return token, private, err
}

// refetch replaces the project's files with its branch's newest. Changes
// made here stay on top.
func (m *Module) refetch(ctx context.Context, p Project) error {
	if p.URL == "" {
		return errors.New("This project has no repository; upload its files again instead")
	}
	token, private, err := m.credential(ctx, p.ID)
	if err != nil {
		return err
	}
	commit, files, err := m.fetch(ctx, p.Settings, token, private)
	if err != nil {
		return err
	}
	body, _ := json.Marshal(files)
	_, err = m.DB.Exec(ctx, `UPDATE dbt_projects SET files=$2,commit=$3,pulled_at=now() WHERE id::text=$1`, p.ID, body, commit)
	if err == nil {
		err = m.dropSame(ctx, p.ID)
	}
	return err
}

// dropSame forgets changes the repository has now too.
func (m *Module) dropSame(ctx context.Context, id string) error {
	_, err := m.DB.Exec(ctx, `UPDATE dbt_projects p SET edits=COALESCE((SELECT jsonb_object_agg(e.key,e.value) FROM jsonb_each(p.edits) e
 WHERE CASE WHEN e.value='null'::jsonb THEN p.files ? e.key ELSE p.files->e.key IS DISTINCT FROM e.value END),'{}') WHERE id::text=$1`, id)
	return err
}

func (m *Module) pull(w http.ResponseWriter, r *http.Request) {
	p, ok := m.load(w, r, "developer")
	if !ok {
		return
	}
	ctx := r.Context()
	if err := m.refetch(ctx, p); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	platform.Audit(m.DB, r, "dbt.pull", p.ID, "success")
	p, err := m.project(ctx, p.WorkspaceID, p.ID)
	if err != nil {
		platform.Error(w, 500, "Could not load the dbt project")
		return
	}
	_, _ = m.queue(ctx, p, workspaces.Caller(ctx), "pull", "parse", "", false)
	platform.JSON(w, 200, m.detail(ctx, p))
}

// contents are the project's files as pulled, and the changes made here.
func (m *Module) contents(ctx context.Context, id string) (files map[string]string, edits map[string]*string, err error) {
	var a, b []byte
	if err = m.DB.QueryRow(ctx, `SELECT files,edits FROM dbt_projects WHERE id::text=$1`, id).Scan(&a, &b); err != nil {
		return nil, nil, err
	}
	if err = json.Unmarshal(a, &files); err == nil {
		err = json.Unmarshal(b, &edits)
	}
	return files, edits, err
}

// FileBody is a file's text; Saved is what the last pull or upload had
// ("" and Change "added" for a file made here).
type FileBody struct {
	Path   string `json:"path"`
	Body   string `json:"body"`
	Saved  string `json:"saved"`
	Change string `json:"change"`
}

func change(files map[string]string, edits map[string]*string, name string) string {
	edit, edited := edits[name]
	_, had := files[name]
	switch {
	case !edited:
		return ""
	case edit == nil:
		return "removed"
	case had:
		return "edited"
	}
	return "added"
}

func (m *Module) readFile(w http.ResponseWriter, r *http.Request) {
	p, ok := m.load(w, r, "viewer")
	if !ok {
		return
	}
	files, edits, err := m.contents(r.Context(), p.ID)
	if err != nil {
		platform.Error(w, 500, "Could not read the project's files")
		return
	}
	name := r.URL.Query().Get("path")
	body, there := merged(files, edits)[name]
	if !there && change(files, edits, name) != "removed" {
		platform.Error(w, 404, "The project has no file "+name)
		return
	}
	platform.JSON(w, 200, FileBody{Path: name, Body: body, Saved: files[name], Change: change(files, edits, name)})
}

// FileInput changes one file.
type FileInput struct {
	Path string `json:"path"`
	Body string `json:"body"`
	// Remove deletes the file, and Discard undoes the change made here.
	Remove  bool `json:"remove,omitempty"`
	Discard bool `json:"discard,omitempty"`
}

func (m *Module) writeFile(w http.ResponseWriter, r *http.Request) {
	p, ok := m.load(w, r, "developer")
	if !ok {
		return
	}
	var in FileInput
	if !platform.DecodeLimit(w, r, &in, 2*maxFile) {
		return
	}
	if !validPath(in.Path) || skip(in.Path) {
		platform.Error(w, 400, "Name a file of the project, such as models/orders.sql")
		return
	}
	ctx := r.Context()
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		platform.Error(w, 500, "Could not save the file")
		return
	}
	defer tx.Rollback(ctx)
	var a, b []byte
	files, edits := map[string]string{}, map[string]*string{}
	if err = tx.QueryRow(ctx, `SELECT files,edits FROM dbt_projects WHERE id::text=$1 FOR UPDATE`, p.ID).Scan(&a, &b); err == nil {
		if err = json.Unmarshal(a, &files); err == nil {
			err = json.Unmarshal(b, &edits)
		}
	}
	if err != nil {
		platform.Error(w, 500, "Could not save the file")
		return
	}
	original, had := files[in.Path]
	switch {
	case in.Discard, in.Remove && !had, !in.Remove && had && original == in.Body:
		delete(edits, in.Path)
	case in.Remove:
		edits[in.Path] = nil
	default:
		if !text(in.Body) {
			platform.Error(w, 400, "Project files are text")
			return
		}
		edits[in.Path] = &in.Body
	}
	if _, err = tidy(merged(files, edits)); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	b, _ = json.Marshal(edits)
	if _, err = tx.Exec(ctx, `UPDATE dbt_projects SET edits=$2 WHERE id::text=$1`, p.ID, b); err == nil {
		err = tx.Commit(ctx)
	}
	if err != nil {
		platform.Error(w, 500, "Could not save the file")
		return
	}
	platform.Audit(m.DB, r, "dbt.file", p.ID, "success")
	platform.JSON(w, 200, FileBody{Path: in.Path, Body: merged(files, edits)[in.Path], Saved: original, Change: change(files, edits, in.Path)})
}

func (m *Module) get(w http.ResponseWriter, r *http.Request) {
	p, ok := m.load(w, r, "viewer")
	if !ok {
		return
	}
	m.Settle(r.Context())
	if fresh, err := m.project(r.Context(), p.WorkspaceID, p.ID); err == nil {
		p = fresh
	}
	platform.JSON(w, 200, m.detail(r.Context(), p))
}

func (m *Module) detail(ctx context.Context, p Project) Detail {
	d := Detail{Project: p, Files: []File{}, Graph: []NodeState{}, Runs: m.runs(ctx, p.ID, 30)}
	if len(d.Runs) > 0 {
		d.LastRun = &d.Runs[0]
	}
	files, edits, err := m.contents(ctx, p.ID)
	if err != nil {
		return d
	}
	all := merged(files, edits)
	for name, body := range all {
		d.Files = append(d.Files, File{Path: name, Size: len(body), Change: change(files, edits, name)})
	}
	for name, edit := range edits {
		if edit == nil {
			d.Files = append(d.Files, File{Path: name, Change: "removed"})
		}
	}
	slices.SortFunc(d.Files, func(a, b File) int { return strings.Compare(a.Path, b.Path) })
	var graph []byte
	var from string
	if m.DB.QueryRow(ctx, `SELECT graph,graph_at,graph_error,graph_files FROM dbt_projects WHERE id::text=$1`, p.ID).Scan(&graph, &d.GraphAt, &d.GraphError, &from) != nil {
		return d
	}
	_ = m.DB.QueryRow(ctx, `SELECT id::text FROM dbt_runs WHERE project_id::text=$1 AND state IN ('pending','running') ORDER BY sequence DESC LIMIT 1`, p.ID).Scan(&d.Reading)
	d.GraphStale = from != digest(all)
	var nodes []Node
	_ = json.Unmarshal(graph, &nodes)
	last, at := map[string]Result{}, map[string]*time.Time{}
	for _, run := range d.Runs {
		for _, res := range run.Results {
			if _, seen := last[res.ID]; !seen {
				last[res.ID], at[res.ID] = res, run.FinishedAt
			}
		}
	}
	for _, n := range nodes {
		s := NodeState{Node: n, TestResults: []Result{}}
		if res, ok := last[n.ID]; ok {
			s.Last, s.LastAt = &res, at[n.ID]
		}
		for _, t := range n.Tests {
			if res, ok := last[t.ID]; ok {
				s.TestResults = append(s.TestResults, res)
			}
		}
		d.Graph = append(d.Graph, s)
	}
	// The list of runs says how each went; a run's page has its results.
	for i := range d.Runs {
		d.Runs[i].Results = []Result{}
	}
	return d
}
