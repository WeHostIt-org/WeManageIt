package workspaces

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"wemanageit/internal/platform"
)

// Workspace roles, highest first:
//
//   - admin manages the workspace: members, folders, permissions and
//     every item;
//   - developer creates, edits, tests, deploys and runs items;
//   - operator runs items and reads their runs, without editing them;
//   - viewer reads items and runs.
//
// Folders and items add permissions (read, run, write) for members and
// workspace groups. A restricted folder hides its items from members who
// are not workspace admins, its owners or named in its permissions.
// Instance administrators keep every workspace.

// schemaRoles (version 6) adds the developer and operator roles, folder
// restriction and folder and item permissions.
const schemaRoles = `
ALTER TABLE workspace_members DROP CONSTRAINT IF EXISTS workspace_members_role_check;
ALTER TABLE workspace_members ADD CONSTRAINT workspace_members_role_check CHECK(role IN ('admin','developer','operator','viewer'));
ALTER TABLE workspace_invitations DROP CONSTRAINT IF EXISTS workspace_invitations_role_check;
ALTER TABLE workspace_invitations ADD CONSTRAINT workspace_invitations_role_check CHECK(role IN ('admin','developer','operator','viewer'));
ALTER TABLE workspace_folders ADD COLUMN restricted boolean NOT NULL DEFAULT false;
CREATE TABLE workspace_permissions(id uuid PRIMARY KEY,workspace_id uuid NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,target_kind text NOT NULL,target_id uuid NOT NULL,
 principal text NOT NULL,level text NOT NULL CHECK(level IN ('read','run','write')),created_by text NOT NULL,created_at timestamptz NOT NULL DEFAULT now(),UNIQUE(target_kind,target_id,principal));
CREATE INDEX workspace_permissions_target ON workspace_permissions(target_id);
INSERT INTO module_migrations VALUES('workspaces',6);`

// Roles lists the workspace roles, lowest first.
var Roles = []string{"viewer", "operator", "developer", "admin"}

// roleLevel is what a role gives on items: 1 read, 2 run, 3 write.
func roleLevel(role string) int {
	switch role {
	case "admin", "developer", "owner":
		return 3
	case "operator":
		return 2
	case "viewer":
		return 1
	}
	return 0
}

func permissionLevel(level string) int {
	switch level {
	case "read":
		return 1
	case "run":
		return 2
	case "write":
		return 3
	}
	return 0
}

// ItemLevel is what a person may do with a workspace item: 0 nothing,
// 1 read, 2 run, 3 write. Instance administrators may do everything;
// members get their role's level, raised by folder ownership and folder
// and item permissions, and lowered to their permissions in restricted
// folders unless they administer the workspace. found is false when the
// item does not exist.
func ItemLevel(ctx context.Context, q querier, u platform.User, kind, id string) (level int, found bool) {
	info, ok := kinds[kind]
	if !ok {
		return 0, false
	}
	var workspace string
	var folder *string
	if err := q.QueryRow(ctx, `SELECT workspace_id::text,folder_id::text FROM `+info.table+` WHERE id::text=$1`, id).Scan(&workspace, &folder); err != nil {
		return 0, false
	}
	if u.Role == "admin" {
		return 3, true
	}
	var role string
	_ = q.QueryRow(ctx, `SELECT role FROM workspace_members WHERE workspace_id::text=$1 AND user_id::text=$2`, workspace, u.ID).Scan(&role)
	if role == "" {
		return 0, true
	}
	level = roleLevel(role)
	targets := []string{id}
	if folder != nil {
		var restricted, owner bool
		_ = q.QueryRow(ctx, `SELECT restricted,$2::uuid=ANY(owners) FROM workspace_folders WHERE id::text=$1`, *folder, u.ID).Scan(&restricted, &owner)
		switch {
		case owner:
			level = 3
		case restricted && role != "admin":
			level = 0
		}
		targets = append(targets, *folder)
	}
	var granted int
	_ = q.QueryRow(ctx, `SELECT COALESCE(max(CASE level WHEN 'write' THEN 3 WHEN 'run' THEN 2 ELSE 1 END),0) FROM workspace_permissions p
 WHERE p.target_id::text=ANY($1) AND (p.principal='user:'||$2 OR p.principal IN (SELECT 'group:'||g.id::text FROM workspace_groups g WHERE g.workspace_id::text=$3 AND $2::uuid=ANY(g.members)))`,
		targets, u.ID, workspace).Scan(&granted)
	return max(level, granted), true
}

// DeveloperAnywhere reports whether someone develops in any workspace.
func DeveloperAnywhere(ctx context.Context, q querier, userID string) bool {
	var ok bool
	_ = q.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM workspace_members WHERE user_id::text=$1 AND role IN ('admin','developer'))`, userID).Scan(&ok)
	return ok
}

// MemberAnywhere reports whether someone belongs to any workspace.
func MemberAnywhere(ctx context.Context, q querier, userID string) bool {
	var ok bool
	_ = q.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM workspace_members WHERE user_id::text=$1)`, userID).Scan(&ok)
	return ok
}

// visible keeps the items a member may read.
func (m *Module) visible(r *http.Request, items []Item) []Item {
	u := platform.CurrentUser(r)
	if u.Role == "admin" {
		return items
	}
	out := items[:0]
	for _, it := range items {
		if level, _ := ItemLevel(r.Context(), m.DB, u, it.Kind, it.ID); level > 0 {
			out = append(out, it)
		}
	}
	return out
}

// ItemPermission is a folder or item permission.
type ItemPermission struct {
	ID            string    `json:"id"`
	TargetKind    string    `json:"targetKind"`
	TargetID      string    `json:"targetId"`
	TargetName    string    `json:"targetName"`
	Principal     string    `json:"principal"`
	PrincipalName string    `json:"principalName"`
	Level         string    `json:"level"`
	CreatedBy     string    `json:"createdBy"`
	CreatedAt     time.Time `json:"createdAt"`
}

// ItemPermissionInput gives a member (user:<id>) or a workspace group
// (group:<id>) read, run or write on a folder or an item.
type ItemPermissionInput struct {
	TargetKind string `json:"targetKind"`
	TargetID   string `json:"targetId"`
	Principal  string `json:"principal"`
	Level      string `json:"level"`
}

const permissionColumns = `p.id,p.target_kind,p.target_id,p.principal,p.level,p.created_by,p.created_at,
 COALESCE((SELECT u.username FROM users u WHERE 'user:'||u.id::text=p.principal),(SELECT g.name FROM workspace_groups g WHERE 'group:'||g.id::text=p.principal),p.principal)`

// targetName names a folder or item in a workspace, or "" when it is not
// there.
func (m *Module) targetName(ctx context.Context, workspace, kind, id string) string {
	table := "workspace_folders"
	if kind != "folder" {
		info, ok := kinds[kind]
		if !ok {
			return ""
		}
		table = info.table
	}
	var name string
	_ = m.DB.QueryRow(ctx, `SELECT name FROM `+table+` WHERE id::text=$1 AND workspace_id::text=$2`, id, workspace).Scan(&name)
	return name
}

// canShare reports whether the caller may change a folder's or item's
// permissions: workspace admins, and owners of the folder (or of the
// item's folder).
func (m *Module) canShare(r *http.Request, a access, kind, id string) bool {
	if a.Manage() {
		return true
	}
	folder := id
	if kind != "folder" {
		info, ok := kinds[kind]
		if !ok {
			return false
		}
		_ = m.DB.QueryRow(r.Context(), `SELECT COALESCE(folder_id::text,'') FROM `+info.table+` WHERE id::text=$1`, id).Scan(&folder)
	}
	return folder != "" && m.owns(r, folder)
}

func (m *Module) permissions(w http.ResponseWriter, r *http.Request) {
	_, ok := m.require(w, r, viewer)
	if !ok {
		return
	}
	q := r.URL.Query()
	rows, err := m.DB.Query(r.Context(), `SELECT `+permissionColumns+` FROM workspace_permissions p WHERE p.workspace_id::text=$1 AND ($2='' OR p.target_id::text=$2) ORDER BY p.created_at`, r.PathValue("id"), q.Get("target"))
	if err != nil {
		platform.Error(w, 500, "Could not load permissions")
		return
	}
	defer rows.Close()
	out := []ItemPermission{}
	for rows.Next() {
		var p ItemPermission
		if rows.Scan(&p.ID, &p.TargetKind, &p.TargetID, &p.Principal, &p.Level, &p.CreatedBy, &p.CreatedAt, &p.PrincipalName) != nil {
			platform.Error(w, 500, "Could not read permissions")
			return
		}
		out = append(out, p)
	}
	rows.Close()
	for i := range out {
		out[i].TargetName = m.targetName(r.Context(), r.PathValue("id"), out[i].TargetKind, out[i].TargetID)
	}
	platform.JSON(w, 200, out)
}

func (m *Module) grant(w http.ResponseWriter, r *http.Request) {
	a, ok := m.require(w, r, viewer)
	if !ok {
		return
	}
	var in ItemPermissionInput
	if !platform.Decode(w, r, &in) {
		return
	}
	workspace := r.PathValue("id")
	if permissionLevel(in.Level) == 0 {
		platform.Error(w, 400, "Level is read, run or write")
		return
	}
	if _, ok := kinds[in.TargetKind]; !ok && in.TargetKind != "folder" {
		platform.Error(w, 400, "Share a folder or an item")
		return
	}
	if m.targetName(r.Context(), workspace, in.TargetKind, in.TargetID) == "" {
		platform.Error(w, 404, "Folder or item not found")
		return
	}
	if !m.canShare(r, a, in.TargetKind, in.TargetID) {
		platform.Error(w, 403, "Workspace admins and folder owners share folders and items")
		return
	}
	kind, id, _ := strings.Cut(in.Principal, ":")
	var exists bool
	switch kind {
	case "user":
		_ = m.DB.QueryRow(r.Context(), `SELECT EXISTS(SELECT 1 FROM workspace_members WHERE workspace_id::text=$1 AND user_id::text=$2)`, workspace, id).Scan(&exists)
	case "group":
		_ = m.DB.QueryRow(r.Context(), `SELECT EXISTS(SELECT 1 FROM workspace_groups WHERE workspace_id::text=$1 AND id::text=$2)`, workspace, id).Scan(&exists)
	}
	if !exists {
		platform.Error(w, 400, "Share with a member (user:<id>) or a group of this workspace (group:<id>)")
		return
	}
	if id == platform.CurrentUser(r).ID && !a.Manage() {
		platform.Error(w, 403, "You cannot change your own access; ask a workspace admin")
		return
	}
	pid := platform.ID()
	_, err := m.DB.Exec(r.Context(), `INSERT INTO workspace_permissions(id,workspace_id,target_kind,target_id,principal,level,created_by) VALUES($1,$2,$3,$4,$5,$6,$7)
 ON CONFLICT(target_kind,target_id,principal) DO UPDATE SET level=$6,created_by=$7,created_at=now()`, pid, workspace, in.TargetKind, in.TargetID, in.Principal, in.Level, platform.CurrentUser(r).Username)
	if err != nil {
		platform.Error(w, 500, "Could not save the permission")
		return
	}
	platform.Audit(m.DB, r, "workspace.permission.grant", in.TargetID, in.Principal+" "+in.Level)
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

func (m *Module) revokePermission(w http.ResponseWriter, r *http.Request) {
	a, ok := m.require(w, r, viewer)
	if !ok {
		return
	}
	var p ItemPermission
	err := m.DB.QueryRow(r.Context(), `SELECT `+permissionColumns+` FROM workspace_permissions p WHERE p.id::text=$1 AND p.workspace_id::text=$2`, r.PathValue("permission"), r.PathValue("id")).
		Scan(&p.ID, &p.TargetKind, &p.TargetID, &p.Principal, &p.Level, &p.CreatedBy, &p.CreatedAt, &p.PrincipalName)
	if errors.Is(err, pgx.ErrNoRows) {
		platform.Error(w, 404, "Permission not found")
		return
	}
	if err != nil {
		platform.Error(w, 500, "Could not load the permission")
		return
	}
	if !m.canShare(r, a, p.TargetKind, p.TargetID) {
		platform.Error(w, 403, "Workspace admins and folder owners share folders and items")
		return
	}
	if _, err = m.DB.Exec(r.Context(), `DELETE FROM workspace_permissions WHERE id::text=$1`, p.ID); err != nil {
		platform.Error(w, 500, "Could not remove the permission")
		return
	}
	platform.Audit(m.DB, r, "workspace.permission.revoke", p.TargetID, p.Principal+" "+p.Level)
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

// levelOf is the caller's level on an item.
func (m *Module) levelOf(r *http.Request, kind, id string) int {
	level, _ := ItemLevel(r.Context(), m.DB, platform.CurrentUser(r), kind, id)
	return level
}

func containsRole(role string) bool { return slices.Contains(Roles, role) }
