package work

// Project roles (docs/WORK.md, Project Roles): a role such as Developer has
// one name for every project, and its own people in each. Rules give rights
// to roles, so projects share their rules and differ in who holds them.

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/platform"
)

// schemaV41 adds project roles, who holds them, and rules for a role, the
// reporter and the assignee.
const schemaV41 = `
CREATE TABLE IF NOT EXISTS work_roles(
 id uuid PRIMARY KEY,
 name text NOT NULL CHECK(length(name) BETWEEN 1 AND 60),
 description text NOT NULL DEFAULT '' CHECK(length(description)<=500),
 created_at timestamptz NOT NULL DEFAULT now());
CREATE TABLE IF NOT EXISTS work_role_members(
 id uuid PRIMARY KEY,
 project_id uuid NOT NULL REFERENCES work_projects(id) ON DELETE CASCADE,
 role_id uuid NOT NULL REFERENCES work_roles(id) ON DELETE CASCADE,
 kind text NOT NULL CHECK(kind IN ('user','group')),
 principal_id text NOT NULL CHECK(principal_id<>''),
 principal_name text NOT NULL DEFAULT '');
CREATE UNIQUE INDEX IF NOT EXISTS work_role_members_one ON work_role_members(project_id,role_id,kind,principal_id);
ALTER TABLE work_project_rules DROP CONSTRAINT IF EXISTS work_project_rules_principal_kind_check;
ALTER TABLE work_project_rules DROP CONSTRAINT IF EXISTS work_project_rules_check;
ALTER TABLE work_project_rules ADD CONSTRAINT work_project_rules_principal_kind_check CHECK(principal_kind IN ('everyone','group','user','role','reporter','assignee'));
ALTER TABLE work_project_rules ADD CONSTRAINT work_project_rules_check CHECK((principal_kind IN ('everyone','reporter','assignee'))=(principal_id=''));
INSERT INTO module_migrations VALUES('work',41) ON CONFLICT DO NOTHING;`

const (
	maxRoles       = 50
	maxRoleMembers = 500
)

// Role is a project role.
type Role struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description"`
	// Projects counts the projects whose rules or people name the role.
	Projects int `json:"projects"`
}

// RoleInput creates or changes a role.
type RoleInput struct {
	Name        string `json:"name"`
	Description string `json:"description"`
}

// RoleMember is a person or group that holds a role in a project.
type RoleMember struct {
	Kind string `json:"kind"`
	ID   string `json:"id"`
	Name string `json:"name"`
}

func (x RoleMember) includes(v Viewer) bool {
	if x.Kind == "group" {
		return v.Groups[x.ID]
	}
	return x.ID != "" && x.ID == v.UserID
}

// ProjectRole is a role with who holds it in a project.
type ProjectRole struct {
	Role
	Members []RoleMember `json:"members"`
}

// RoleMembersInput sets who holds a role in a project. Was is the list as it
// was read: the change is refused when someone else changed it since.
type RoleMembersInput struct {
	Members []RoleMember `json:"members"`
	Was     []RoleMember `json:"was"`
}

func (m *Module) roles(ctx context.Context) ([]Role, error) {
	rows, err := m.DB.Query(ctx, `SELECT o.id::text,o.name,o.description,
 (SELECT count(*) FROM (SELECT project_id FROM work_role_members x WHERE x.tenant_id=o.tenant_id AND x.role_id=o.id
  UNION SELECT project_id FROM work_project_rules y WHERE y.tenant_id=o.tenant_id AND y.principal_kind='role' AND y.principal_id=o.id::text) z)
 FROM work_roles o WHERE o.tenant_id=$1 ORDER BY lower(o.name),o.id`, tenantOf(ctx))
	if err != nil {
		return nil, err
	}
	list, err := pgx.CollectRows(rows, pgx.RowToStructByPos[Role])
	if list == nil {
		list = []Role{}
	}
	return list, err
}

// roleMembers reads who holds roles in one project, or in every project, by
// project and role.
func (m *Module) roleMembers(ctx context.Context, q interface {
	Query(context.Context, string, ...any) (pgx.Rows, error)
}, projectID string) (map[string]map[string][]RoleMember, error) {
	rows, err := q.Query(ctx, `SELECT project_id::text,role_id::text,kind,principal_id,principal_name FROM work_role_members WHERE tenant_id=$1 AND ($2='' OR project_id::text=$2) ORDER BY kind,lower(principal_name),principal_id`, tenantOf(ctx), projectID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]map[string][]RoleMember{}
	for rows.Next() {
		var pid, role string
		var x RoleMember
		if err := rows.Scan(&pid, &role, &x.Kind, &x.ID, &x.Name); err != nil {
			return nil, err
		}
		if out[pid] == nil {
			out[pid] = map[string][]RoleMember{}
		}
		out[pid][role] = append(out[pid][role], x)
	}
	return out, rows.Err()
}

// listRoles lists the roles. Their names are no secret: anyone who may use
// Work may read them.
func (m *Module) listRoles(w http.ResponseWriter, r *http.Request) {
	if m.viewer(r).Limited {
		fail(w, errNotFound, "Roles")
		return
	}
	list, err := m.roles(r.Context())
	if err != nil {
		fail(w, err, "Roles")
		return
	}
	platform.JSON(w, 200, list)
}

func roleInput(in RoleInput) (RoleInput, error) {
	var err error
	if in.Name, err = line(in.Name, 60, "Name"); err != nil {
		return in, err
	}
	if in.Name == "" {
		return in, refuse(400, "Name the role")
	}
	in.Description, err = clean(in.Description, 500, "Description")
	return in, err
}

// freeName refuses a second role with a name.
func freeName(ctx context.Context, tx pgx.Tx, id, name string) error {
	var taken bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM work_roles WHERE tenant_id=$1 AND lower(name)=lower($3) AND id::text<>$2)`, tenantOf(ctx), id, name).Scan(&taken); err != nil {
		return err
	}
	if taken {
		return refuse(409, "Another project role has this name")
	}
	return nil
}

func (m *Module) createRole(w http.ResponseWriter, r *http.Request) {
	m.saveConfig(w, r, "Project role", func(ctx context.Context, tx pgx.Tx, id string) (any, error) {
		var in RoleInput
		if err := decodeInto(r, &in); err != nil {
			return nil, err
		}
		in, err := roleInput(in)
		if err != nil {
			return nil, err
		}
		if err := freeName(ctx, tx, id, in.Name); err != nil {
			return nil, err
		}
		var n int
		if err := tx.QueryRow(ctx, `SELECT count(*) FROM work_roles WHERE tenant_id=$1`, tenantOf(ctx)).Scan(&n); err != nil {
			return nil, err
		}
		if n >= maxRoles {
			return nil, refuse(409, "At most 50 project roles")
		}
		_, err = tx.Exec(ctx, `INSERT INTO work_roles(tenant_id,id,name,description) VALUES($1,$2,$3,$4)`, tenantOf(ctx), id, in.Name, in.Description)
		return in, err
	}, "work.role.create")
}

func (m *Module) updateRole(w http.ResponseWriter, r *http.Request) {
	m.saveConfig(w, r, "Project role", func(ctx context.Context, tx pgx.Tx, id string) (any, error) {
		var in RoleInput
		if err := decodeInto(r, &in); err != nil {
			return nil, err
		}
		in, err := roleInput(in)
		if err != nil {
			return nil, err
		}
		if err := freeName(ctx, tx, id, in.Name); err != nil {
			return nil, err
		}
		tag, err := tx.Exec(ctx, `UPDATE work_roles SET name=$3,description=$4 WHERE tenant_id=$1 AND id::text=$2`, tenantOf(ctx), id, in.Name, in.Description)
		if err != nil {
			return nil, err
		}
		if tag.RowsAffected() == 0 {
			return nil, errNotFound
		}
		_, err = tx.Exec(ctx, `UPDATE work_project_rules SET principal_name=$3 WHERE tenant_id=$1 AND principal_kind='role' AND principal_id=$2`, tenantOf(ctx), id, in.Name)
		return in, err
	}, "work.role.update")
}

// deleteRole removes a role no project uses: a rule would otherwise stop
// giving, or denying, what it does.
func (m *Module) deleteRole(w http.ResponseWriter, r *http.Request) {
	ctx, id := r.Context(), r.PathValue("id")
	if platform.CurrentUser(r).Role != "admin" {
		platform.Error(w, 403, "Only administrators change project roles")
		return
	}
	err := pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		var name string
		if err := tx.QueryRow(ctx, `SELECT name FROM work_roles WHERE tenant_id=$1 AND id::text=$2 FOR UPDATE`, tenantOf(ctx), id).Scan(&name); err != nil {
			return errNotFound
		}
		var used bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM work_project_rules WHERE tenant_id=$1 AND principal_kind='role' AND principal_id=$2)`, tenantOf(ctx), id).Scan(&used); err != nil {
			return err
		}
		if used {
			return refuse(409, "Projects' rules name this role; remove those rules first")
		}
		if _, err := tx.Exec(ctx, `DELETE FROM work_roles WHERE tenant_id=$1 AND id::text=$2`, tenantOf(ctx), id); err != nil {
			return err
		}
		return platform.AuditTx(ctx, tx, r, "work.role.delete", name, "success", nil, nil)
	})
	if err != nil {
		fail(w, err, "Project role")
		return
	}
	w.WriteHeader(204)
}

// projectRoles lists the roles with who holds them in a project, for its
// administrators.
func (m *Module) projectRoles(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	p, can, err := m.project(ctx, m.viewer(r), r.PathValue("project"))
	if err != nil {
		fail(w, err, "Project")
		return
	}
	if !can["administer"] {
		platform.Error(w, 403, "Only project administrators read who holds its roles")
		return
	}
	list, err := m.roles(ctx)
	if err != nil {
		fail(w, err, "Roles")
		return
	}
	members, err := m.roleMembers(ctx, m.DB, p.ID)
	if err != nil {
		fail(w, err, "Roles")
		return
	}
	out := make([]ProjectRole, 0, len(list))
	for _, x := range list {
		held := members[p.ID][x.ID]
		if held == nil {
			held = []RoleMember{}
		}
		out = append(out, ProjectRole{Role: x, Members: held})
	}
	platform.JSON(w, 200, out)
}

// putRoleMembers sets who holds a role in a project.
func (m *Module) putRoleMembers(w http.ResponseWriter, r *http.Request) {
	ctx, t := r.Context(), tenantOf(r.Context())
	p, can, err := m.project(ctx, m.viewer(r), r.PathValue("project"))
	if err != nil {
		fail(w, err, "Project")
		return
	}
	if !can["administer"] {
		platform.Error(w, 403, "Only project administrators choose who holds its roles")
		return
	}
	var in RoleMembersInput
	if !platform.Decode(w, r, &in) {
		return
	}
	if len(in.Members) > maxRoleMembers {
		platform.Error(w, 400, "At most 500 people and groups hold a role in a project")
		return
	}
	role, seen := r.PathValue("role"), map[string]bool{}
	if !uuidPattern.MatchString(role) {
		fail(w, errNotFound, "Project role")
		return
	}
	for i := range in.Members {
		x := &in.Members[i]
		ok := false
		switch x.Kind {
		case "user":
			x.Name, ok = m.person(ctx, x.ID)
		case "group":
			ok = uuidPattern.MatchString(x.ID) && m.DB.QueryRow(ctx, `SELECT name FROM iam_groups WHERE tenant_id=$1 AND id::text=$2`, t, x.ID).Scan(&x.Name) == nil
		}
		if !ok || seen[x.Kind+x.ID] {
			platform.Error(w, 400, "Each member is a person or a group here, once")
			return
		}
		seen[x.Kind+x.ID] = true
	}
	same := func(a, b []RoleMember) bool {
		ids := func(l []RoleMember) []string {
			out := []string{}
			for _, x := range l {
				out = append(out, x.Kind+x.ID)
			}
			slices.Sort(out)
			return out
		}
		return slices.Equal(ids(a), ids(b))
	}
	err = pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `SELECT 1 FROM work_projects WHERE tenant_id=$1 AND id=$2 FOR UPDATE`, t, p.ID); err != nil {
			return err
		}
		var name string
		if err := tx.QueryRow(ctx, `SELECT name FROM work_roles WHERE tenant_id=$1 AND id::text=$2`, t, role).Scan(&name); err != nil {
			return errNotFound
		}
		all, err := m.roleMembers(ctx, tx, p.ID)
		if err != nil {
			return err
		}
		now := all[p.ID][role]
		if !same(now, in.Was) {
			return refuse(409, "Someone changed who holds this role; reload it and try again")
		}
		if _, err := tx.Exec(ctx, `DELETE FROM work_role_members WHERE tenant_id=$1 AND project_id=$2 AND role_id::text=$3`, t, p.ID, role); err != nil {
			return err
		}
		for _, x := range in.Members {
			if _, err := tx.Exec(ctx, `INSERT INTO work_role_members(tenant_id,id,project_id,role_id,kind,principal_id,principal_name) VALUES($1,$2,$3,$4,$5,$6,$7)`, t, platform.ID(), p.ID, role, x.Kind, x.ID, x.Name); err != nil {
				return err
			}
		}
		was, _ := json.Marshal(now)
		return platform.AuditTx(ctx, tx, r, "work.project.role", p.Key+"/"+name, "success", json.RawMessage(was), in.Members)
	})
	if err != nil {
		fail(w, err, "Project role")
		return
	}
	m.projectRoles(w, r)
}
