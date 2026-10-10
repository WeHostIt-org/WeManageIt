package actions

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"wemanageit/internal/modules/jobs"
	"wemanageit/internal/modules/workspaces"
	"wemanageit/internal/platform"
)

func (m *Module) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/actions", m.list)
	mux.HandleFunc("GET /api/actions/runtime", m.runtime)
	mux.HandleFunc("POST /api/actions", m.save)
	mux.HandleFunc("GET /api/actions/{id}", m.get)
	mux.HandleFunc("PUT /api/actions/{id}", m.save)
	mux.HandleFunc("DELETE /api/actions/{id}", m.remove)
	mux.HandleFunc("POST /api/actions/{id}/run", m.run)
	mux.HandleFunc("GET /api/actions/{id}/runs", m.runs)
}

const runColumns = `id,state,actor,cancel_requested,created_at,started_at,finished_at`

func scanRun(row pgx.Row) (Run, error) {
	var r Run
	err := row.Scan(&r.ID, &r.State, &r.Actor, &r.CancelRequested, &r.CreatedAt, &r.StartedAt, &r.FinishedAt)
	return r, err
}

func (m *Module) list(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	rows, err := m.DB.Query(r.Context(), `SELECT a.id,a.workspace_id,a.folder_id,a.name,a.description,a.version,a.updated_at,a.updated_by,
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
		if err = rows.Scan(&s.ID, &s.WorkspaceID, &s.FolderID, &s.Name, &s.Description, &s.Version, &s.UpdatedAt, &s.UpdatedBy, &id, &state, &actor, &cancel, &created, &run.StartedAt, &run.FinishedAt); err != nil {
			platform.Error(w, 500, "Could not read Actions")
			return
		}
		if id != nil {
			run.ID, run.State, run.Actor, run.CancelRequested, run.CreatedAt = *id, *state, *actor, *cancel, *created
			s.LastRun = &run
		}
		out = append(out, s)
	}
	platform.JSON(w, 200, out)
}

func (m *Module) load(r *http.Request, id string) (Action, error) {
	var a Action
	var script string
	var arguments []byte
	err := m.DB.QueryRow(r.Context(), `SELECT id,workspace_id,folder_id,name,description,version,updated_at,updated_by,script,arguments FROM actions WHERE id::text=$1`, id).Scan(&a.ID, &a.WorkspaceID, &a.FolderID, &a.Name, &a.Description, &a.Version, &a.UpdatedAt, &a.UpdatedBy, &script, &arguments)
	if err != nil {
		return a, err
	}
	if a.Script, err = m.Vault.Open(script); err != nil {
		return a, err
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
	arguments, err := validate(&in)
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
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
		_, err = m.DB.Exec(r.Context(), `INSERT INTO actions(id,workspace_id,name,description,script,arguments,updated_by) VALUES($1,$2,$3,$4,$5,$6,$7)`, id, in.WorkspaceID, in.Name, in.Description, script, arguments, user)
	} else {
		var tag interface{ RowsAffected() int64 }
		tag, err = m.DB.Exec(r.Context(), `UPDATE actions SET name=$2,description=$3,script=$4,arguments=$5,version=version+1,updated_at=now(),updated_by=$6 WHERE id::text=$1 AND version=$7`, id, in.Name, in.Description, script, arguments, user, in.Version)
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
	}
	platform.Audit(m.DB, r, action, id, "success")
	a, err := m.load(r, id)
	if err != nil {
		platform.Error(w, 500, "Could not load the saved Action")
		return
	}
	if m.Saved != nil {
		m.Saved(a.ID, a.Version, user)
	}
	platform.JSON(w, 200, a)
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
	merged := map[string]any{}
	for k, v := range a.Arguments {
		merged[k] = v
	}
	for k, v := range in.Arguments {
		merged[k] = v
	}
	if b, _ := json.Marshal(merged); len(b) > maxArguments {
		platform.Error(w, 400, "Arguments must be 16 KiB or less")
		return
	}
	u := platform.CurrentUser(r)
	j, err := m.Jobs.Enqueue(r.Context(), u, "action.run", "action:"+a.ID, "Action: "+a.Name, payload{ActionID: a.ID, Name: a.Name, Script: a.Script, Arguments: merged, UserID: u.ID})
	jobs.Accepted(w, j, err)
}

func (m *Module) runs(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	rows, err := m.DB.Query(r.Context(), `SELECT `+runColumns+` FROM jobs WHERE kind='action.run' AND resource='action:'||$1 ORDER BY sequence DESC LIMIT 50`, r.PathValue("id"))
	if err != nil {
		platform.Error(w, 500, "Could not load runs")
		return
	}
	defer rows.Close()
	out := []Run{}
	for rows.Next() {
		run, err := scanRun(rows)
		if err != nil {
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
	platform.JSON(w, 200, Runtime{Declarations: declarations, DenoVersion: m.DenoVersion()})
}
