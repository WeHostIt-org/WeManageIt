package apps

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"
	"wemanageit/internal/appbuild"
	"wemanageit/internal/modules/workspaces"
	"wemanageit/internal/platform"
)

// Drag-and-drop apps (framework visual) name saved scripts and Flows in
// their queries. A build keeps those, so a deployed app runs what was
// deployed with it, always the script's or Flow's current saved version.

// Starter starts a prepared run and returns its execution and a reference
// to follow it by.
type Starter = func(ctx context.Context, tx pgx.Tx, u platform.User, unique bool) (job, ref string, err error)

// schemaVisual (version 4) keeps a build's queries, the workspace's default
// app and scheduled reports.
const schemaVisual = `
ALTER TABLE app_builds ADD COLUMN queries jsonb NOT NULL DEFAULT '[]';
ALTER TABLE apps ADD COLUMN is_default boolean NOT NULL DEFAULT false;
CREATE UNIQUE INDEX apps_default ON apps(workspace_id) WHERE is_default;
CREATE TABLE app_reports(id uuid PRIMARY KEY,app_id uuid NOT NULL REFERENCES apps(id) ON DELETE CASCADE,name text NOT NULL,
 format text NOT NULL CHECK(format IN ('png','pdf')),width integer NOT NULL DEFAULT 1280,query text NOT NULL DEFAULT '',
 schedule text NOT NULL,timezone text NOT NULL DEFAULT 'UTC',recipients jsonb NOT NULL DEFAULT '[]',enabled boolean NOT NULL DEFAULT true,
 run_as uuid NOT NULL,next_run timestamptz,last_run timestamptz,last_error text NOT NULL DEFAULT '',version integer NOT NULL DEFAULT 1);
CREATE INDEX app_reports_app ON app_reports(app_id);
CREATE INDEX app_reports_due ON app_reports(next_run) WHERE enabled;
INSERT INTO module_migrations VALUES('apps',4);`

// QueryInput runs a query from the editor: what it names, saved or not.
type QueryInput struct {
	Kind   string         `json:"kind"`
	Target string         `json:"target"`
	Args   map[string]any `json:"args"`
}

func (m *Module) components(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	platform.JSON(w, 200, appbuild.Components())
}

// target finds a script or Flow in the app's workspace.
func (m *Module) target(ctx context.Context, workspaceID, kind, id string) (string, error) {
	table := map[string]string{"script": "actions", "flow": "flows"}[kind]
	if table == "" {
		return "", errors.New("A query runs a script or a Flow")
	}
	var name string
	if id == "" || m.DB.QueryRow(ctx, `SELECT name FROM `+table+` WHERE id::text=$1 AND workspace_id::text=$2`, id, workspaceID).Scan(&name) != nil {
		return "", fmt.Errorf("This %s is not in the app's workspace any more", kind)
	}
	return name, nil
}

// checkTargets refuses a build whose queries name what is not there.
func (m *Module) checkTargets(ctx context.Context, workspaceID string, files Files) ([]appbuild.VisualQuery, error) {
	queries, err := appbuild.VisualQueries(files)
	if err != nil {
		return nil, err
	}
	backends := map[string]bool{}
	for _, b := range appbuild.Backends(files) {
		backends[b.Name] = true
	}
	for _, q := range queries {
		switch q.Kind {
		case "script", "flow":
			if _, err := m.target(ctx, workspaceID, q.Kind, q.Target); err != nil {
				return nil, fmt.Errorf("query %s: %w", q.ID, err)
			}
		case "backend":
			if !backends[q.Target] {
				return nil, fmt.Errorf("query %s: this app has no backend named %q", q.ID, q.Target)
			}
		}
	}
	return queries, nil
}

// callQuery runs a script or Flow a deployed app's query names.
func (m *Module) callQuery(w http.ResponseWriter, r *http.Request) {
	a, u, ok := m.access(w, r)
	if !ok {
		return
	}
	var in CallInput
	if !platform.Decode(w, r, &in) {
		return
	}
	b, _, err := m.chosenBuild(r, a, u, in.Preview)
	if err != nil {
		platform.Error(w, 404, err.Error())
		return
	}
	var raw []byte
	var queries []appbuild.VisualQuery
	if err = m.DB.QueryRow(r.Context(), `SELECT queries FROM app_builds WHERE id::text=$1`, b.ID).Scan(&raw); err == nil {
		err = json.Unmarshal(raw, &queries)
	}
	i := slices.IndexFunc(queries, func(q appbuild.VisualQuery) bool { return q.ID == r.PathValue("name") })
	if err != nil || i < 0 {
		platform.JSON(w, 404, CallResult{Error: "This app has no query named " + r.PathValue("name")})
		return
	}
	actor, r, status, err := m.actor(r, a, u, in.Preview)
	if err != nil {
		platform.Error(w, status, err.Error())
		return
	}
	m.start(w, r, a, actor, queries[i].Kind, queries[i].Target, in.Args)
}

// tryQuery runs a query of the app being edited as whoever edits it.
func (m *Module) tryQuery(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in QueryInput
	if !platform.Decode(w, r, &in) {
		return
	}
	a, err := scan(m.DB.QueryRow(r.Context(), `SELECT `+columns+from+` WHERE a.id::text=$1`, r.PathValue("id")))
	if err != nil {
		platform.Error(w, 404, "App not found")
		return
	}
	m.start(w, r, a, platform.CurrentUser(r), in.Kind, in.Target, in.Args)
}

// start runs a script or Flow for an app and answers with its result.
func (m *Module) start(w http.ResponseWriter, r *http.Request, a App, actor platform.User, kind, id string, args map[string]any) {
	fail := func(status int, err error) { platform.JSON(w, status, CallResult{Error: err.Error()}) }
	if _, err := m.target(r.Context(), a.WorkspaceID, kind, id); err != nil {
		fail(404, err)
		return
	}
	prepare := m.PrepareScript
	if kind == "flow" {
		prepare = m.PrepareFlow
	}
	if prepare == nil || m.Outcome == nil {
		fail(503, errors.New("Scripts and Flows are not available"))
		return
	}
	if args == nil {
		args = map[string]any{}
	}
	begin, _, err := prepare(r.Context(), id, args, false)
	if err != nil {
		fail(400, err)
		return
	}
	tx, err := m.DB.Begin(r.Context())
	if err != nil {
		fail(503, errors.New("App storage unavailable"))
		return
	}
	defer tx.Rollback(r.Context())
	job, ref, err := begin(r.Context(), tx, actor, true)
	if err == nil {
		err = tx.Commit(r.Context())
	}
	if err != nil {
		fail(400, err)
		return
	}
	timeout := a.Settings.TimeoutSeconds
	if timeout == 0 {
		timeout = 60
	}
	ctx, cancel := context.WithTimeout(r.Context(), time.Duration(timeout)*time.Second)
	defer cancel()
	for {
		switch state, message, result := m.Outcome(ctx, ref); {
		case ctx.Err() != nil:
		case state == "succeeded":
			if result == nil {
				result = json.RawMessage("null")
			}
			platform.JSON(w, 200, CallResult{Result: result, JobID: job})
			return
		case state != "":
			platform.JSON(w, 500, CallResult{Error: message, JobID: job})
			return
		}
		select {
		case <-ctx.Done():
			platform.JSON(w, 504, CallResult{Error: "It is still running; its result comes too late for this page", JobID: job})
			return
		case <-time.After(150 * time.Millisecond):
		}
	}
}

// viewerGroups names the groups someone is in.
func (m *Module) viewerGroups(ctx context.Context, u platform.User) []string {
	out := []string{}
	if u.ID == "" {
		return out
	}
	rows, err := m.DB.Query(ctx, `SELECT g.name FROM iam_groups g JOIN iam_group_members m ON m.group_id=g.id WHERE m.user_id::text=$1 AND NOT g.everyone ORDER BY g.name LIMIT 200`, u.ID)
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var name string
		if rows.Scan(&name) == nil {
			out = append(out, name)
		}
	}
	return out
}

// DefaultApp is the app a workspace opens with.
type DefaultApp struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Path string `json:"path"`
	// Deployed is false until it is deployed; then nothing opens.
	Deployed bool `json:"deployed"`
}

// defaultApp answers the app a workspace opens with, for its members; null
// without one.
func (m *Module) defaultApp(w http.ResponseWriter, r *http.Request) {
	id := r.URL.Query().Get("workspace")
	if workspaces.Role(r.Context(), m.DB, id, platform.CurrentUser(r)) == "" {
		platform.Error(w, 404, "Workspace not found")
		return
	}
	var d DefaultApp
	err := m.DB.QueryRow(r.Context(), `SELECT id,name,path,deployed_build IS NOT NULL FROM apps WHERE workspace_id::text=$1 AND is_default AND NOT draft`, id).Scan(&d.ID, &d.Name, &d.Path, &d.Deployed)
	if errors.Is(err, pgx.ErrNoRows) {
		platform.JSON(w, 200, nil)
		return
	}
	if err != nil {
		platform.Error(w, 500, "Could not load the default app")
		return
	}
	platform.JSON(w, 200, d)
}

// DefaultInput makes an app its workspace's default, or not.
type DefaultInput struct {
	Default bool `json:"default"`
}

func (m *Module) setDefault(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in DefaultInput
	if !platform.Decode(w, r, &in) {
		return
	}
	tx, err := m.DB.Begin(r.Context())
	if err != nil {
		platform.Error(w, 503, "App storage unavailable")
		return
	}
	defer tx.Rollback(r.Context())
	id := r.PathValue("id")
	if in.Default {
		_, err = tx.Exec(r.Context(), `UPDATE apps SET is_default=false WHERE is_default AND workspace_id=(SELECT workspace_id FROM apps WHERE id::text=$1)`, id)
	}
	var ok bool
	if err == nil {
		err = tx.QueryRow(r.Context(), `UPDATE apps SET is_default=$2 WHERE id::text=$1 AND NOT draft RETURNING true`, id, in.Default).Scan(&ok)
	}
	if errors.Is(err, pgx.ErrNoRows) {
		platform.Error(w, 404, "App not found")
		return
	}
	if err == nil {
		err = tx.Commit(r.Context())
	}
	if err != nil {
		platform.Error(w, 409, "Another default app was chosen at the same time; try again")
		return
	}
	platform.Audit(m.DB, r, "app.default", id, "success")
	platform.JSON(w, 200, in)
}
