package workspaces

import (
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"wemanageit/internal/platform"
	"wemanageit/internal/platform/perfcache"
)

// invitationLifetime is how long an invitation can be accepted.
const invitationLifetime = 14 * 24 * time.Hour

type Member struct {
	UserID   string    `json:"userId"`
	Username string    `json:"username"`
	Role     string    `json:"role"`
	AddedBy  string    `json:"addedBy"`
	AddedAt  time.Time `json:"addedAt"`
}

type Invitation struct {
	ID          string    `json:"id"`
	WorkspaceID string    `json:"workspaceId"`
	Workspace   string    `json:"workspace"`
	UserID      string    `json:"userId"`
	Username    string    `json:"username"`
	Role        string    `json:"role"`
	InvitedBy   string    `json:"invitedBy"`
	CreatedAt   time.Time `json:"createdAt"`
	ExpiresAt   time.Time `json:"expiresAt"`
}

type Members struct {
	Members []Member `json:"members"`
	// Invitations are listed for those who manage the workspace.
	Invitations []Invitation `json:"invitations"`
}

type InvitationInput struct {
	Username string `json:"username"`
	Role     string `json:"role"`
}

type RoleInput struct {
	Role string `json:"role"`
}

func validRole(role string) bool { return containsRole(role) }

const invitationColumns = `i.id,i.workspace_id,w.name,i.user_id,u.username,i.role,i.invited_by,i.created_at,i.expires_at`

func scanInvitations(rows pgx.Rows) ([]Invitation, error) {
	defer rows.Close()
	out := []Invitation{}
	for rows.Next() {
		var i Invitation
		if err := rows.Scan(&i.ID, &i.WorkspaceID, &i.Workspace, &i.UserID, &i.Username, &i.Role, &i.InvitedBy, &i.CreatedAt, &i.ExpiresAt); err != nil {
			return nil, err
		}
		out = append(out, i)
	}
	return out, rows.Err()
}

func (m *Module) members(w http.ResponseWriter, r *http.Request) {
	a, ok := m.require(w, r, viewer)
	if !ok {
		return
	}
	id := r.PathValue("id")
	rows, err := m.DB.Query(r.Context(), `SELECT u.id,u.username,mem.role,mem.added_by,mem.added_at FROM workspace_members mem JOIN users u ON u.id=mem.user_id
 WHERE mem.workspace_id::text=$1 ORDER BY lower(u.username)`, id)
	if err != nil {
		platform.Error(w, 500, "Could not load members")
		return
	}
	out := Members{Members: []Member{}, Invitations: []Invitation{}}
	for rows.Next() {
		var mem Member
		if err = rows.Scan(&mem.UserID, &mem.Username, &mem.Role, &mem.AddedBy, &mem.AddedAt); err != nil {
			rows.Close()
			platform.Error(w, 500, "Could not read members")
			return
		}
		out.Members = append(out.Members, mem)
	}
	rows.Close()
	if a.Manage() {
		rows, err = m.DB.Query(r.Context(), `SELECT `+invitationColumns+` FROM workspace_invitations i JOIN workspaces w ON w.id=i.workspace_id JOIN users u ON u.id=i.user_id
 WHERE i.workspace_id::text=$1 AND i.expires_at>$2 ORDER BY i.created_at DESC`, id, m.now())
		if err == nil {
			out.Invitations, err = scanInvitations(rows)
		}
		if err != nil {
			platform.Error(w, 500, "Could not load invitations")
			return
		}
	}
	platform.JSON(w, 200, out)
}

func (m *Module) setMember(w http.ResponseWriter, r *http.Request) {
	defer perfcache.AccessChanged(r.Context())
	if _, ok := m.require(w, r, access.Manage); !ok {
		return
	}
	var in RoleInput
	if !platform.Decode(w, r, &in) {
		return
	}
	if !validRole(in.Role) {
		platform.Error(w, 400, "Role is admin, developer, operator or viewer")
		return
	}
	tag, err := m.DB.Exec(r.Context(), `UPDATE workspace_members SET role=$3 WHERE workspace_id::text=$1 AND user_id::text=$2`, r.PathValue("id"), r.PathValue("user"), in.Role)
	if err != nil || tag.RowsAffected() == 0 {
		platform.Error(w, 404, "Member not found")
		return
	}
	platform.Audit(m.DB, r, "workspace.member.role", r.PathValue("id")+":"+r.PathValue("user")+":"+in.Role, "success")
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

// removeMember removes a member; members can also leave on their own.
func (m *Module) removeMember(w http.ResponseWriter, r *http.Request) {
	defer perfcache.AccessChanged(r.Context())
	self := r.PathValue("user") == platform.CurrentUser(r).ID
	if _, ok := m.require(w, r, func(a access) bool { return self || a.Manage() }); !ok {
		return
	}
	tag, err := m.DB.Exec(r.Context(), `DELETE FROM workspace_members WHERE workspace_id::text=$1 AND user_id::text=$2`, r.PathValue("id"), r.PathValue("user"))
	if err != nil || tag.RowsAffected() == 0 {
		platform.Error(w, 404, "Member not found")
		return
	}
	// Folders they owned keep their other owners.
	_, _ = m.DB.Exec(r.Context(), `UPDATE workspace_folders SET owners=array_remove(owners,$2::uuid) WHERE workspace_id::text=$1`, r.PathValue("id"), r.PathValue("user"))
	_, _ = m.DB.Exec(r.Context(), `UPDATE workspace_groups SET members=array_remove(members,$2::uuid) WHERE workspace_id::text=$1`, r.PathValue("id"), r.PathValue("user"))
	platform.Audit(m.DB, r, "workspace.member.remove", r.PathValue("id")+":"+r.PathValue("user"), "success")
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

// invite invites an existing account by its exact user name, so the
// directory cannot be browsed from here. Inviting again renews it.
func (m *Module) invite(w http.ResponseWriter, r *http.Request) {
	if _, ok := m.require(w, r, access.Manage); !ok {
		return
	}
	var in InvitationInput
	if !platform.Decode(w, r, &in) {
		return
	}
	in.Username = strings.TrimSpace(in.Username)
	if !validRole(in.Role) || in.Username == "" {
		platform.Error(w, 400, "Give a user name and a role of admin, developer, operator or viewer")
		return
	}
	id := r.PathValue("id")
	var userID, role string
	var member, guest bool
	err := m.DB.QueryRow(r.Context(), `SELECT u.id,u.role,EXISTS(SELECT 1 FROM workspace_members WHERE workspace_id::text=$2 AND user_id=u.id),u.kind='guest'
 FROM users u WHERE u.username=$1 AND u.status='active'`, in.Username, id).Scan(&userID, &role, &member, &guest)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		platform.Error(w, 404, "No active account has this user name")
		return
	case err != nil:
		platform.Error(w, 500, "Could not look up the account")
		return
	case guest:
		// Guests sign in to use the apps that admit them; membership
		// would give them the workspace's items.
		platform.Error(w, 409, "Guest accounts cannot join workspaces")
		return
	case role == "admin":
		platform.Error(w, 409, "Administrators already have every workspace")
		return
	case member:
		platform.Error(w, 409, "This account is already a member")
		return
	}
	var out Invitation
	rows, err := m.DB.Query(r.Context(), `WITH i AS (INSERT INTO workspace_invitations(id,workspace_id,user_id,role,invited_by,expires_at) VALUES($1,$2,$3,$4,$5,$6)
 ON CONFLICT(workspace_id,user_id) DO UPDATE SET role=EXCLUDED.role,invited_by=EXCLUDED.invited_by,created_at=now(),expires_at=EXCLUDED.expires_at RETURNING *)
 SELECT `+invitationColumns+` FROM i JOIN workspaces w ON w.id=i.workspace_id JOIN users u ON u.id=i.user_id`,
		platform.ID(), id, userID, in.Role, platform.CurrentUser(r).Username, m.now().Add(invitationLifetime))
	if err == nil {
		var list []Invitation
		if list, err = scanInvitations(rows); err == nil && len(list) == 1 {
			out = list[0]
		}
	}
	if err != nil || out.ID == "" {
		platform.Error(w, 500, "Could not save the invitation")
		return
	}
	platform.Audit(m.DB, r, "workspace.invite", id+":"+userID+":"+in.Role, "success")
	platform.JSON(w, 200, out)
}

func (m *Module) revoke(w http.ResponseWriter, r *http.Request) {
	if _, ok := m.require(w, r, access.Manage); !ok {
		return
	}
	tag, err := m.DB.Exec(r.Context(), `DELETE FROM workspace_invitations WHERE workspace_id::text=$1 AND id::text=$2`, r.PathValue("id"), r.PathValue("invitation"))
	if err != nil || tag.RowsAffected() == 0 {
		platform.Error(w, 404, "Invitation not found")
		return
	}
	platform.Audit(m.DB, r, "workspace.invite.revoke", r.PathValue("invitation"), "success")
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

// invitations lists the caller's pending invitations.
func (m *Module) invitations(w http.ResponseWriter, r *http.Request) {
	rows, err := m.DB.Query(r.Context(), `SELECT `+invitationColumns+` FROM workspace_invitations i JOIN workspaces w ON w.id=i.workspace_id JOIN users u ON u.id=i.user_id
 WHERE i.user_id::text=$1 AND i.expires_at>$2 ORDER BY i.created_at DESC`, platform.CurrentUser(r).ID, m.now())
	var out []Invitation
	if err == nil {
		out, err = scanInvitations(rows)
	}
	if err != nil {
		platform.Error(w, 500, "Could not load invitations")
		return
	}
	platform.JSON(w, 200, out)
}

func (m *Module) answer(w http.ResponseWriter, r *http.Request, accept bool) {
	defer perfcache.AccessChanged(r.Context())
	u := platform.CurrentUser(r)
	tx, err := m.DB.Begin(r.Context())
	if err != nil {
		platform.Error(w, 503, "Workspace storage unavailable")
		return
	}
	defer tx.Rollback(r.Context())
	var workspace, role, by string
	err = tx.QueryRow(r.Context(), `DELETE FROM workspace_invitations WHERE id::text=$1 AND user_id::text=$2 AND expires_at>$3 RETURNING workspace_id,role,invited_by`,
		r.PathValue("invitation"), u.ID, m.now()).Scan(&workspace, &role, &by)
	if err != nil {
		platform.Error(w, 404, "Invitation not found or expired")
		return
	}
	if accept && u.Role != "admin" {
		if _, err = tx.Exec(r.Context(), `INSERT INTO workspace_members(workspace_id,user_id,role,added_by) VALUES($1,$2,$3,$4) ON CONFLICT DO NOTHING`, workspace, u.ID, role, by); err != nil {
			platform.Error(w, 500, "Could not join the workspace")
			return
		}
	}
	if tx.Commit(r.Context()) != nil {
		platform.Error(w, 500, "Could not answer the invitation")
		return
	}
	action := "workspace.invite.decline"
	if accept {
		action = "workspace.invite.accept"
	}
	platform.Audit(m.DB, r, action, workspace, "success")
	platform.JSON(w, 200, map[string]string{"workspaceId": workspace})
}

func (m *Module) accept(w http.ResponseWriter, r *http.Request)  { m.answer(w, r, true) }
func (m *Module) decline(w http.ResponseWriter, r *http.Request) { m.answer(w, r, false) }
