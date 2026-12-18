package workspaces

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"
	"wemanageit/internal/platform"
	"wemanageit/internal/platform/perfcache"
)

// Instance administration: super administrators see every workspace's
// settings in one place, change them for many workspaces at once, and set
// the defaults new workspaces start with. Single workspaces keep their own
// Workspace settings.

// InstanceMember is a member every new workspace starts with.
type InstanceMember struct {
	UserID   string `json:"userId"`
	Username string `json:"username,omitempty"`
	Role     string `json:"role"`
}

// Defaults are what a new workspace starts with.
type Defaults struct {
	Color     string           `json:"color"`
	TrashDays int              `json:"trashDays"`
	Members   []InstanceMember `json:"members"`
	Version   int              `json:"version"`
}

// InstanceWorkspace is one workspace's settings, for the instance view.
type InstanceWorkspace struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Color     string `json:"color"`
	TrashDays int    `json:"trashDays"`
	Default   bool   `json:"default"`
	Items     int    `json:"items"`
	Members   int    `json:"members"`
	Admins    int    `json:"admins"`
	Version   int    `json:"version"`
}

// Instance is every workspace and the defaults; SuperAdmin says whether
// the caller may change them.
type Instance struct {
	SuperAdmin bool                `json:"superAdmin"`
	Workspaces []InstanceWorkspace `json:"workspaces"`
	Defaults   Defaults            `json:"defaults"`
}

// BulkInput changes the listed workspaces: fields left out stay as they
// are. Members are added (or their role changed) and removed in every
// workspace listed.
type BulkInput struct {
	IDs           []string         `json:"ids"`
	Color         *string          `json:"color,omitempty"`
	TrashDays     *int             `json:"trashDays,omitempty"`
	AddMembers    []InstanceMember `json:"addMembers,omitempty"`
	RemoveMembers []string         `json:"removeMembers,omitempty"`
}

// BulkResult says how many workspaces changed.
type BulkResult struct {
	Changed  int      `json:"changed"`
	Instance Instance `json:"instance"`
}

func (m *Module) registerInstance(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/instance/workspaces", m.instance)
	mux.HandleFunc("PUT /api/instance/workspaces", m.bulk)
	mux.HandleFunc("PUT /api/instance/workspace-defaults", m.putDefaults)
}

func superAdmin(ctx context.Context, q interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}, id string) bool {
	var ok bool
	_ = q.QueryRow(ctx, `SELECT super_admin AND role='admin' AND status='active' FROM users WHERE id::text=$1`, id).Scan(&ok)
	return ok
}

// defaults reads the defaults; a workspace created before any were set
// gets no colour, 30 days and no members.
func (m *Module) defaults(ctx context.Context, q interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}) Defaults {
	d := Defaults{TrashDays: 30, Members: []InstanceMember{}, Version: 0}
	var raw []byte
	if q.QueryRow(ctx, `SELECT value FROM settings WHERE key='workspace_defaults'`).Scan(&raw) == nil {
		_ = json.Unmarshal(raw, &d)
	}
	if d.Members == nil {
		d.Members = []InstanceMember{}
	}
	return d
}

func (m *Module) instanceView(ctx context.Context, u platform.User) (Instance, error) {
	out := Instance{SuperAdmin: superAdmin(ctx, m.DB, u.ID), Workspaces: []InstanceWorkspace{}, Defaults: m.defaults(ctx, m.DB)}
	for i, mem := range out.Defaults.Members {
		_ = m.DB.QueryRow(ctx, `SELECT username FROM users WHERE id::text=$1`, mem.UserID).Scan(&out.Defaults.Members[i].Username)
	}
	rows, err := m.DB.Query(ctx, `SELECT `+workspaceColumns+`,(SELECT count(*) FROM workspace_members WHERE workspace_id=w.id AND role='admin') FROM workspaces w
 ORDER BY w.id<>'`+DefaultID+`',lower(w.name)`)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		var w InstanceWorkspace
		var desc, by string
		var created any
		if err = rows.Scan(&w.ID, &w.Name, &desc, &w.Color, &w.TrashDays, &w.Version, &created, &by, &w.Items, &w.Members, &w.Admins); err != nil {
			return out, err
		}
		w.Default = w.ID == DefaultID
		out.Workspaces = append(out.Workspaces, w)
	}
	return out, rows.Err()
}

func (m *Module) instance(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	out, err := m.instanceView(r.Context(), platform.CurrentUser(r))
	if err != nil {
		platform.Error(w, 500, "Could not load the workspaces")
		return
	}
	platform.JSON(w, 200, out)
}

// requireSuper writes 403 unless the caller is a super administrator.
func (m *Module) requireSuper(w http.ResponseWriter, r *http.Request) bool {
	if !platform.RequireRole(w, r, "admin") {
		return false
	}
	if !superAdmin(r.Context(), m.DB, platform.CurrentUser(r).ID) {
		platform.Error(w, 403, "Only super administrators change settings across workspaces")
		return false
	}
	return true
}

func (m *Module) validMembers(ctx context.Context, q interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}, list []InstanceMember) error {
	seen := map[string]bool{}
	for _, mem := range list {
		if !validRole(mem.Role) {
			return errors.New("Role is admin, developer, operator or viewer")
		}
		if seen[mem.UserID] {
			return errors.New("List each person once")
		}
		seen[mem.UserID] = true
		var role string
		if q.QueryRow(ctx, `SELECT role FROM users WHERE id::text=$1 AND status='active'`, mem.UserID).Scan(&role) != nil {
			return errors.New("A member is not an active account")
		}
		// Administrators have every workspace and are never members.
		if role == "admin" {
			return errors.New("Administrators have every workspace already; add people who are not administrators")
		}
	}
	return nil
}

// bulk changes many workspaces in one transaction, with one audit record
// per workspace changed.
func (m *Module) bulk(w http.ResponseWriter, r *http.Request) {
	defer perfcache.AccessChanged(r.Context())
	if !m.requireSuper(w, r) {
		return
	}
	var in BulkInput
	if !platform.Decode(w, r, &in) {
		return
	}
	switch {
	case len(in.IDs) == 0 || len(in.IDs) > 500:
		platform.Error(w, 400, "Choose 1–500 workspaces")
		return
	case in.Color == nil && in.TrashDays == nil && len(in.AddMembers) == 0 && len(in.RemoveMembers) == 0:
		platform.Error(w, 400, "Choose something to change")
		return
	case in.Color != nil && !slices.Contains(Colors, *in.Color):
		platform.Error(w, 400, "Choose one of the workspace colours")
		return
	case in.TrashDays != nil && (*in.TrashDays < 1 || *in.TrashDays > 365):
		platform.Error(w, 400, "Keep deleted items for 1–365 days")
		return
	}
	ctx := r.Context()
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		platform.Error(w, 503, "Workspace storage unavailable")
		return
	}
	defer tx.Rollback(ctx)
	if err = m.validMembers(ctx, tx, in.AddMembers); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	actor := platform.CurrentUser(r)
	changed := 0
	for _, id := range slices.Compact(slices.Sorted(slices.Values(in.IDs))) {
		var exists bool
		if tx.QueryRow(ctx, `SELECT true FROM workspaces WHERE id::text=$1 FOR UPDATE`, id).Scan(&exists) != nil {
			platform.Error(w, 404, "Workspace not found: "+id)
			return
		}
		if in.Color != nil || in.TrashDays != nil {
			if _, err = tx.Exec(ctx, `UPDATE workspaces SET color=COALESCE($2,color),trash_days=COALESCE($3,trash_days),version=version+1 WHERE id::text=$1`, id, in.Color, in.TrashDays); err != nil {
				platform.Error(w, 500, "Could not change the workspaces")
				return
			}
		}
		for _, mem := range in.AddMembers {
			if _, err = tx.Exec(ctx, `INSERT INTO workspace_members(workspace_id,user_id,role,added_by) VALUES($1::uuid,$2::uuid,$3,$4)
 ON CONFLICT(workspace_id,user_id) DO UPDATE SET role=EXCLUDED.role`, id, mem.UserID, mem.Role, actor.Username); err != nil {
				platform.Error(w, 500, "Could not add members")
				return
			}
			// A pending invitation is settled by the membership.
			_, _ = tx.Exec(ctx, `DELETE FROM workspace_invitations WHERE workspace_id::text=$1 AND user_id::text=$2`, id, mem.UserID)
		}
		if len(in.RemoveMembers) > 0 {
			if _, err = tx.Exec(ctx, `DELETE FROM workspace_members WHERE workspace_id::text=$1 AND user_id::text=ANY($2)`, id, in.RemoveMembers); err != nil {
				platform.Error(w, 500, "Could not remove members")
				return
			}
			// As when a member leaves: they stop owning folders and leave groups.
			for _, u := range in.RemoveMembers {
				if _, err = tx.Exec(ctx, `UPDATE workspace_folders SET owners=array_remove(owners,$2::uuid) WHERE workspace_id::text=$1`, id, u); err == nil {
					_, err = tx.Exec(ctx, `UPDATE workspace_groups SET members=array_remove(members,$2::uuid) WHERE workspace_id::text=$1`, id, u)
				}
				if err != nil {
					platform.Error(w, 400, "Name people by their account ID")
					return
				}
			}
		}
		if err = platform.WriteAudit(ctx, tx, platform.Entry(r, "instance.workspaces.change", id, "success", in)); err != nil {
			platform.Error(w, 500, "Could not record the change")
			return
		}
		changed++
	}
	if err = tx.Commit(ctx); err != nil {
		platform.Error(w, 500, "Could not change the workspaces")
		return
	}
	out, err := m.instanceView(ctx, actor)
	if err != nil {
		platform.Error(w, 500, "Could not load the workspaces")
		return
	}
	platform.JSON(w, 200, BulkResult{Changed: changed, Instance: out})
}

func (m *Module) putDefaults(w http.ResponseWriter, r *http.Request) {
	if !m.requireSuper(w, r) {
		return
	}
	var in Defaults
	if !platform.Decode(w, r, &in) {
		return
	}
	if in.TrashDays == 0 {
		in.TrashDays = 30
	}
	switch {
	case !slices.Contains(Colors, in.Color):
		platform.Error(w, 400, "Choose one of the workspace colours")
		return
	case in.TrashDays < 1 || in.TrashDays > 365:
		platform.Error(w, 400, "Keep deleted items for 1–365 days")
		return
	case len(in.Members) > 100:
		platform.Error(w, 400, "Add at most 100 members by default")
		return
	}
	ctx := r.Context()
	if err := m.validMembers(ctx, m.DB, in.Members); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	expected := in.Version
	for i := range in.Members {
		in.Members[i].Username = ""
	}
	if in.Members == nil {
		in.Members = []InstanceMember{}
	}
	in.Version = expected + 1
	raw, _ := json.Marshal(in)
	var tag interface{ RowsAffected() int64 }
	var err error
	if expected == 0 {
		tag, err = m.DB.Exec(ctx, `INSERT INTO settings(key,value) VALUES('workspace_defaults',$1) ON CONFLICT DO NOTHING`, raw)
	} else {
		tag, err = m.DB.Exec(ctx, `UPDATE settings SET value=$1 WHERE key='workspace_defaults' AND (value->>'version')::int=$2`, raw, expected)
	}
	if err != nil {
		platform.Error(w, 500, "Could not save the defaults")
		return
	}
	if tag.RowsAffected() == 0 {
		platform.Error(w, 409, "The defaults changed; reload them")
		return
	}
	platform.Audit(m.DB, r, "instance.workspace_defaults", "workspaces", "success")
	out, err := m.instanceView(ctx, platform.CurrentUser(r))
	if err != nil {
		platform.Error(w, 500, "Could not load the workspaces")
		return
	}
	platform.JSON(w, 200, out)
}

// applyDefaults gives a new workspace the default members, inside the
// transaction that creates it. People who are no longer active, or who
// became administrators, are skipped.
func (m *Module) applyDefaults(ctx context.Context, tx pgx.Tx, id, by string, d Defaults) error {
	for _, mem := range d.Members {
		if _, err := tx.Exec(ctx, `INSERT INTO workspace_members(workspace_id,user_id,role,added_by)
 SELECT $1::uuid,u.id,$3,$4 FROM users u WHERE u.id::text=$2 AND u.status='active' AND u.role<>'admin' ON CONFLICT DO NOTHING`, id, mem.UserID, mem.Role, strings.TrimSpace(by)); err != nil {
			return err
		}
	}
	return nil
}
