package workspaces

import (
	"errors"
	"net/http"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"wemanageit/internal/platform"
	"wemanageit/internal/platform/perfcache"
)

// Colors are the accents a workspace can use, named after theme tokens.
var Colors = []string{"", "cyan", "magenta", "green", "amber", "blue", "violet", "red", "gray"}

type Workspace struct {
	ID          string    `json:"id"`
	Name        string    `json:"name"`
	Description string    `json:"description"`
	Color       string    `json:"color"`
	TrashDays   int       `json:"trashDays"`
	Version     int       `json:"version"`
	Default     bool      `json:"default"`
	CreatedAt   time.Time `json:"createdAt"`
	CreatedBy   string    `json:"createdBy"`
	// Role is the caller's: owner (administrators), admin, developer,
	// operator or viewer.
	Role    string `json:"role"`
	Items   int    `json:"items"`
	Members int    `json:"members"`
}

type WorkspaceInput struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	Color       string `json:"color"`
	TrashDays   int    `json:"trashDays"`
	Version     int    `json:"version"`
}

const workspaceColumns = `w.id,w.name,w.description,w.color,w.trash_days,w.version,w.created_at,w.created_by,
 (SELECT count(*) FROM actions WHERE workspace_id=w.id)+(SELECT count(*) FROM flows WHERE workspace_id=w.id)+(SELECT count(*) FROM apps WHERE workspace_id=w.id AND NOT draft)+(SELECT count(*) FROM procedures WHERE workspace_id=w.id)+(SELECT count(*) FROM schedules WHERE workspace_id=w.id)+(SELECT count(*) FROM connection_resources WHERE workspace_id=w.id)+(SELECT count(*) FROM pipelines WHERE workspace_id=w.id),
 (SELECT count(*) FROM workspace_members WHERE workspace_id=w.id)`

func scanWorkspace(row pgx.Row, role string) (Workspace, error) {
	var w Workspace
	err := row.Scan(&w.ID, &w.Name, &w.Description, &w.Color, &w.TrashDays, &w.Version, &w.CreatedAt, &w.CreatedBy, &w.Items, &w.Members)
	w.Default, w.Role = w.ID == DefaultID, role
	return w, err
}

func (in *WorkspaceInput) validate() error {
	in.Name, in.Description = strings.TrimSpace(in.Name), strings.TrimSpace(in.Description)
	if in.TrashDays == 0 {
		in.TrashDays = 30
	}
	switch {
	case in.Name == "" || utf8.RuneCountInString(in.Name) > 80 || strings.Contains(in.Name, "/"):
		return errors.New("Use a name of 1–80 characters without a slash")
	case utf8.RuneCountInString(in.Description) > 500:
		return errors.New("Use a description of up to 500 characters")
	case !slices.Contains(Colors, in.Color):
		return errors.New("Choose one of the workspace colours")
	case in.TrashDays < 1 || in.TrashDays > 365:
		return errors.New("Keep deleted items for 1–365 days")
	}
	return nil
}

// list returns the workspaces the caller can see: all of them for
// administrators, otherwise their memberships.
func (m *Module) list(w http.ResponseWriter, r *http.Request) {
	u := platform.CurrentUser(r)
	rows, err := m.DB.Query(r.Context(), `SELECT `+workspaceColumns+`,CASE WHEN $1='admin' THEN 'owner' ELSE mem.role END
 FROM workspaces w LEFT JOIN workspace_members mem ON mem.workspace_id=w.id AND mem.user_id::text=$2
 WHERE $1='admin' OR mem.user_id IS NOT NULL ORDER BY w.id<>'`+DefaultID+`',lower(w.name)`, u.Role, u.ID)
	if err != nil {
		platform.Error(w, 500, "Could not load workspaces")
		return
	}
	defer rows.Close()
	out := []Workspace{}
	for rows.Next() {
		var ws Workspace
		if err = rows.Scan(&ws.ID, &ws.Name, &ws.Description, &ws.Color, &ws.TrashDays, &ws.Version, &ws.CreatedAt, &ws.CreatedBy, &ws.Items, &ws.Members, &ws.Role); err != nil {
			platform.Error(w, 500, "Could not read workspaces")
			return
		}
		ws.Default = ws.ID == DefaultID
		out = append(out, ws)
	}
	platform.JSON(w, 200, out)
}

func (m *Module) load(r *http.Request, id, role string) (Workspace, error) {
	return scanWorkspace(m.DB.QueryRow(r.Context(), `SELECT `+workspaceColumns+` FROM workspaces w WHERE w.id::text=$1`, id), role)
}

func (m *Module) get(w http.ResponseWriter, r *http.Request) {
	a, ok := m.require(w, r, viewer)
	if !ok {
		return
	}
	ws, err := m.load(r, r.PathValue("id"), a.Role)
	if err != nil {
		platform.Error(w, 404, "Workspace not found")
		return
	}
	platform.JSON(w, 200, ws)
}

func (m *Module) create(w http.ResponseWriter, r *http.Request) {
	defer perfcache.AccessChanged(r.Context())
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in WorkspaceInput
	if !platform.Decode(w, r, &in) {
		return
	}
	// What the request leaves out comes from the instance's defaults
	// (Settings → Workspaces across the instance), with its default
	// members.
	ctx := r.Context()
	d := m.defaults(ctx, m.DB)
	if in.Color == "" {
		in.Color = d.Color
	}
	if in.TrashDays == 0 {
		in.TrashDays = d.TrashDays
	}
	if err := in.validate(); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	id, by := platform.ID(), platform.CurrentUser(r).Username
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		platform.Error(w, 503, "Workspace storage unavailable")
		return
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `INSERT INTO workspaces(id,name,description,color,trash_days,created_by) VALUES($1,$2,$3,$4,$5,$6)`,
		id, in.Name, in.Description, in.Color, in.TrashDays, by); err != nil {
		platform.Error(w, 409, "A workspace with this name already exists")
		return
	}
	if err = m.applyDefaults(ctx, tx, id, by, d); err != nil || tx.Commit(ctx) != nil {
		platform.Error(w, 500, "Could not create the workspace")
		return
	}
	platform.Audit(m.DB, r, "workspace.create", id, "success")
	ws, err := m.load(r, id, "owner")
	if err != nil {
		platform.Error(w, 500, "Could not load the workspace")
		return
	}
	platform.JSON(w, 200, ws)
}

func (m *Module) update(w http.ResponseWriter, r *http.Request) {
	a, ok := m.require(w, r, access.Manage)
	if !ok {
		return
	}
	var in WorkspaceInput
	if !platform.Decode(w, r, &in) {
		return
	}
	if err := in.validate(); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	id := r.PathValue("id")
	tag, err := m.DB.Exec(r.Context(), `UPDATE workspaces SET name=$2,description=$3,color=$4,trash_days=$5,version=version+1 WHERE id::text=$1 AND version=$6`,
		id, in.Name, in.Description, in.Color, in.TrashDays, in.Version)
	if err != nil {
		platform.Error(w, 409, "A workspace with this name already exists")
		return
	}
	if tag.RowsAffected() == 0 {
		platform.Error(w, 409, "The workspace changed since you opened it. Reload it before saving.")
		return
	}
	platform.Audit(m.DB, r, "workspace.update", id, "success")
	ws, err := m.load(r, id, a.Role)
	if err != nil {
		platform.Error(w, 500, "Could not load the workspace")
		return
	}
	platform.JSON(w, 200, ws)
}

// remove deletes an empty workspace with its folders, members,
// invitations and trash. The default workspace stays.
func (m *Module) remove(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	id := r.PathValue("id")
	if id == DefaultID {
		platform.Error(w, 409, "The default workspace cannot be deleted")
		return
	}
	var in struct {
		Version int `json:"version"`
	}
	if !platform.Decode(w, r, &in) {
		return
	}
	tx, err := m.DB.Begin(r.Context())
	if err != nil {
		platform.Error(w, 503, "Workspace storage unavailable")
		return
	}
	defer tx.Rollback(r.Context())
	var items int
	if err = tx.QueryRow(r.Context(), `SELECT (SELECT count(*) FROM actions WHERE workspace_id::text=$1)+(SELECT count(*) FROM flows WHERE workspace_id::text=$1)+(SELECT count(*) FROM apps WHERE workspace_id::text=$1 AND NOT draft)+(SELECT count(*) FROM procedures WHERE workspace_id::text=$1)+(SELECT count(*) FROM schedules WHERE workspace_id::text=$1)+(SELECT count(*) FROM connection_resources WHERE workspace_id::text=$1)+(SELECT count(*) FROM pipelines WHERE workspace_id::text=$1)`, id).Scan(&items); err != nil {
		platform.Error(w, 500, "Could not check the workspace")
		return
	}
	if items > 0 {
		platform.Error(w, 409, "Move or delete the workspace's items first")
		return
	}
	if _, err = tx.Exec(r.Context(), `DELETE FROM apps WHERE workspace_id::text=$1 AND draft`, id); err != nil {
		platform.Error(w, 500, "Could not delete the workspace's drafts")
		return
	}
	tag, err := tx.Exec(r.Context(), `DELETE FROM workspaces WHERE id::text=$1 AND version=$2`, id, in.Version)
	if err != nil || tag.RowsAffected() == 0 {
		platform.Error(w, 409, "The workspace is missing or changed since you opened it")
		return
	}
	if tx.Commit(r.Context()) != nil {
		platform.Error(w, 500, "Could not delete the workspace")
		return
	}
	platform.Audit(m.DB, r, "workspace.delete", id, "success")
	platform.JSON(w, 200, map[string]bool{"ok": true})
}
