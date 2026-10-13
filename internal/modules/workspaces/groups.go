package workspaces

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"wemanageit/internal/platform"
)

// schemaGroups adds groups of a workspace's members (version 3).
const schemaGroups = `
CREATE TABLE workspace_groups(id uuid PRIMARY KEY,workspace_id uuid NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,name text NOT NULL,
 description text NOT NULL DEFAULT '',members uuid[] NOT NULL DEFAULT '{}',version integer NOT NULL DEFAULT 1,
 created_at timestamptz NOT NULL DEFAULT now(),created_by text NOT NULL DEFAULT '');
CREATE UNIQUE INDEX workspace_groups_name ON workspace_groups(workspace_id,lower(name));
INSERT INTO module_migrations VALUES('workspaces',3);`

// schemaScheduleActions (version 4) adds the foreign keys of Schedules
// that run Actions, check with them or hand failures to them.
const schemaScheduleActions = `
ALTER TABLE schedules ADD CONSTRAINT schedules_action FOREIGN KEY(action_id) REFERENCES actions(id),
 ADD CONSTRAINT schedules_check FOREIGN KEY(check_action_id) REFERENCES actions(id) ON DELETE SET NULL,
 ADD CONSTRAINT schedules_error_handler FOREIGN KEY(error_handler_id) REFERENCES actions(id) ON DELETE SET NULL,
 ADD CONSTRAINT schedules_recovery_handler FOREIGN KEY(recovery_handler_id) REFERENCES actions(id) ON DELETE SET NULL;
INSERT INTO module_migrations VALUES('workspaces',4);`

// Group names members of a workspace, for approvals that only they may
// give.
type Group struct {
	ID          string        `json:"id"`
	WorkspaceID string        `json:"workspaceId"`
	Name        string        `json:"name"`
	Description string        `json:"description"`
	Members     []FolderOwner `json:"members"`
	Version     int           `json:"version"`
	CreatedAt   time.Time     `json:"createdAt"`
	CreatedBy   string        `json:"createdBy"`
}

type GroupInput struct {
	Name        string   `json:"name"`
	Description string   `json:"description"`
	Members     []string `json:"members"`
	Version     int      `json:"version"`
}

const groupColumns = `g.id,g.workspace_id,g.name,g.description,g.version,g.created_at,g.created_by,
 COALESCE((SELECT json_agg(json_build_object('id',u.id,'username',u.username) ORDER BY lower(u.username)) FROM users u WHERE u.id=ANY(g.members)),'[]')`

func scanGroup(row pgx.Row) (Group, error) {
	var g Group
	err := row.Scan(&g.ID, &g.WorkspaceID, &g.Name, &g.Description, &g.Version, &g.CreatedAt, &g.CreatedBy, &g.Members)
	return g, err
}

func (m *Module) groups(w http.ResponseWriter, r *http.Request) {
	if _, ok := m.require(w, r, viewer); !ok {
		return
	}
	rows, err := m.DB.Query(r.Context(), `SELECT `+groupColumns+` FROM workspace_groups g WHERE g.workspace_id::text=$1 ORDER BY lower(g.name)`, r.PathValue("id"))
	if err != nil {
		platform.Error(w, 500, "Could not load groups")
		return
	}
	defer rows.Close()
	out := []Group{}
	for rows.Next() {
		g, err := scanGroup(rows)
		if err != nil {
			platform.Error(w, 500, "Could not read groups")
			return
		}
		out = append(out, g)
	}
	platform.JSON(w, 200, out)
}

func (in *GroupInput) validate() error {
	in.Name, in.Description = strings.TrimSpace(in.Name), strings.TrimSpace(in.Description)
	if in.Members == nil {
		in.Members = []string{}
	}
	slices.Sort(in.Members)
	in.Members = slices.Compact(in.Members)
	switch {
	case in.Name == "" || utf8.RuneCountInString(in.Name) > 80 || strings.ContainsAny(in.Name, "/,"):
		return errors.New("Use a group name of 1–80 characters without a slash or comma")
	case utf8.RuneCountInString(in.Description) > 500:
		return errors.New("Use a description of up to 500 characters")
	case len(in.Members) > 500:
		return errors.New("A group can have up to 500 members")
	}
	return nil
}

func (m *Module) saveGroup(w http.ResponseWriter, r *http.Request) {
	if _, ok := m.require(w, r, access.Manage); !ok {
		return
	}
	var in GroupInput
	if !platform.Decode(w, r, &in) {
		return
	}
	if err := in.validate(); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	workspace, group := r.PathValue("id"), r.PathValue("group")
	var members int
	if err := m.DB.QueryRow(r.Context(), `SELECT count(*) FROM workspace_members WHERE workspace_id::text=$1 AND user_id::text=ANY($2)`, workspace, in.Members).Scan(&members); err != nil || members != len(in.Members) {
		platform.Error(w, 400, "Group members must be members of the workspace")
		return
	}
	var err error
	if group == "" {
		group = platform.ID()
		_, err = m.DB.Exec(r.Context(), `INSERT INTO workspace_groups(id,workspace_id,name,description,members,created_by) VALUES($1,$2,$3,$4,$5::uuid[],$6)`,
			group, workspace, in.Name, in.Description, in.Members, platform.CurrentUser(r).Username)
	} else {
		var tag interface{ RowsAffected() int64 }
		tag, err = m.DB.Exec(r.Context(), `UPDATE workspace_groups SET name=$3,description=$4,members=$5::uuid[],version=version+1 WHERE id::text=$1 AND workspace_id::text=$2 AND version=$6`,
			group, workspace, in.Name, in.Description, in.Members, in.Version)
		if err == nil && tag.RowsAffected() == 0 {
			platform.Error(w, 409, "The group is missing or changed since you opened it")
			return
		}
	}
	if err != nil {
		platform.Error(w, 409, "A group with this name already exists in the workspace")
		return
	}
	platform.Audit(m.DB, r, "workspace.group.save", group, "success")
	g, err := scanGroup(m.DB.QueryRow(r.Context(), `SELECT `+groupColumns+` FROM workspace_groups g WHERE g.id::text=$1`, group))
	if err != nil {
		platform.Error(w, 500, "Could not load the group")
		return
	}
	platform.JSON(w, 200, g)
}

func (m *Module) removeGroup(w http.ResponseWriter, r *http.Request) {
	if _, ok := m.require(w, r, access.Manage); !ok {
		return
	}
	var in struct {
		Version int `json:"version"`
	}
	if !platform.Decode(w, r, &in) {
		return
	}
	group := r.PathValue("group")
	tag, err := m.DB.Exec(r.Context(), `DELETE FROM workspace_groups WHERE id::text=$1 AND workspace_id::text=$2 AND version=$3`, group, r.PathValue("id"), in.Version)
	if err != nil || tag.RowsAffected() == 0 {
		platform.Error(w, 409, "The group is missing or changed since you opened it")
		return
	}
	platform.Audit(m.DB, r, "workspace.group.delete", group, "success")
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

type querier interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}

// Role is a user's role in a workspace: owner for administrators, admin,
// developer, operator or viewer for members, and "" for everyone else.
func Role(ctx context.Context, db querier, workspaceID string, u platform.User) string {
	if u.Role == "admin" {
		return "owner"
	}
	var role string
	_ = db.QueryRow(ctx, `SELECT role FROM workspace_members WHERE workspace_id::text=$1 AND user_id::text=$2`, workspaceID, u.ID).Scan(&role)
	return role
}

// InGroups reports whether a user belongs to any of a workspace's groups,
// named by name.
func InGroups(ctx context.Context, db querier, workspaceID, userID string, groups []string) bool {
	var ok bool
	_ = db.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM workspace_groups WHERE workspace_id::text=$1 AND lower(name)=ANY($2) AND $3::uuid=ANY(members))`,
		workspaceID, lower(groups), userID).Scan(&ok)
	return ok
}

// GroupsExist reports which of the named groups a workspace lacks.
func GroupsExist(ctx context.Context, db querier, workspaceID string, groups []string) []string {
	missing := []string{}
	for _, g := range groups {
		var ok bool
		_ = db.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM workspace_groups WHERE workspace_id::text=$1 AND lower(name)=lower($2))`, workspaceID, g).Scan(&ok)
		if !ok {
			missing = append(missing, g)
		}
	}
	return missing
}

func lower(in []string) []string {
	out := make([]string, len(in))
	for i, s := range in {
		out[i] = strings.ToLower(strings.TrimSpace(s))
	}
	return out
}
