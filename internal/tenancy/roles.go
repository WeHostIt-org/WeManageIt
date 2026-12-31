package tenancy

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"reflect"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"
	"wemanageit/internal/platform"
	"wemanageit/internal/platform/perfcache"
	"wemanageit/internal/platform/tenant"
)

// A tenant's own roles and its groups (docs/TENANTS.md, "Roles" and
// "Groups").
//
// A role of the tenant's own starts from Operator or Viewer and says, for
// each area, whether it changes, sees or does not open it. It can only take
// away: an area a role changes gives what the role it is based on gives
// there. A new area stays closed in the roles made before it.
//
// A group gives its members a role beside their own, on every server or on
// some of them only. What a person may do is then the sum of their grants:
// their own role's and each group's. The gate decides every request from
// them (Access.decide), so handlers keep asking for the built-in roles: they
// see the strongest one the person's grants give for that route, and the
// servers it holds for (tenant.Servers).

const roleTables = `
CREATE TABLE IF NOT EXISTS tenant_roles(
 id uuid PRIMARY KEY,
 tenant_id bigint NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
 name text NOT NULL,
 base text NOT NULL CHECK(base IN ('operator','viewer')),
 areas jsonb NOT NULL,
 version integer NOT NULL DEFAULT 1,
 updated_by text NOT NULL DEFAULT '',
 updated_at timestamptz NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX IF NOT EXISTS tenant_roles_name ON tenant_roles(tenant_id,lower(name));
CREATE TABLE IF NOT EXISTS tenant_groups(
 id uuid PRIMARY KEY,
 tenant_id bigint NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
 name text NOT NULL,
 role text NOT NULL,
 servers uuid[],
 provider_group text NOT NULL DEFAULT '',
 version integer NOT NULL DEFAULT 1,
 updated_by text NOT NULL DEFAULT '',
 updated_at timestamptz NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX IF NOT EXISTS tenant_groups_name ON tenant_groups(tenant_id,lower(name));
CREATE TABLE IF NOT EXISTS tenant_group_members(
 group_id uuid NOT NULL REFERENCES tenant_groups(id) ON DELETE CASCADE,
 user_id uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
 PRIMARY KEY(group_id,user_id)
);
CREATE INDEX IF NOT EXISTS tenant_group_members_user ON tenant_group_members(user_id);
-- A role is a built-in one or one of the tenant's own (custom-<id>).
ALTER TABLE tenant_members DROP CONSTRAINT IF EXISTS tenant_members_role_check;
ALTER TABLE tenant_invitations DROP CONSTRAINT IF EXISTS tenant_invitations_role_check;
DO $$ BEGIN
 IF NOT EXISTS(SELECT 1 FROM pg_constraint WHERE conname='tenant_members_role_known') THEN
  ALTER TABLE tenant_members ADD CONSTRAINT tenant_members_role_known CHECK(role IN ('owner','admin','operator','billing','viewer') OR role ~ '^custom-[0-9a-f-]{36}$');
 END IF;
 IF NOT EXISTS(SELECT 1 FROM pg_constraint WHERE conname='tenant_invitations_role_known') THEN
  ALTER TABLE tenant_invitations ADD CONSTRAINT tenant_invitations_role_known CHECK(role IN ('owner','admin','operator','billing','viewer') OR role ~ '^custom-[0-9a-f-]{36}$');
 END IF;
END $$;`

const (
	customPrefix = "custom-"
	maxRoles     = 50
	maxGroups    = 100
	maxInGroup   = 1000
)

// Area is a part of a tenant a role of its own opens or closes: the
// sections of one kind of work.
type Area struct {
	Key   string `json:"key"`
	Label string `json:"label"`
	// Change says what changing it means, "" when there is nothing an
	// Operator changes there.
	Change   string   `json:"change"`
	Sections []string `json:"sections"`
	// Servers areas belong to a server, so a group limited to some servers
	// gives its role there; in the other areas such a group gives nothing.
	Servers bool `json:"servers"`
}

// Areas are the catalog, in the order the Roles page lists them.
var Areas = []Area{
	{Key: "servers", Label: "Servers and Stacks", Change: "Start, Stop and Update", Sections: []string{"tenant/servers", "tenant/stacks"}, Servers: true},
	{Key: "telemetry", Label: "Logs and Metrics", Sections: []string{"tenant/logs"}, Servers: true},
	{Key: "secrets", Label: "Secrets", Sections: []string{"tenant/secrets"}},
	{Key: "analytics", Label: "Web Analytics", Sections: []string{"tenant/web-analytics"}},
	{Key: "advertising", Label: "Advertising", Sections: []string{"tenant/advertising"}},
	{Key: "errors", Label: "Errors", Change: "Resolve and Merge", Sections: []string{"tenant/errors"}},
	{Key: "network", Label: "Network", Change: "Edit", Sections: []string{"tenant/network"}},
	{Key: "docs", Label: "Docs", Change: "Create Spaces", Sections: []string{"tenant/docs"}},
	{Key: "oncall", Label: "On-Call", Change: "Open and Handle Incidents, Page People", Sections: []string{"tenant/oncall"}},
	{Key: "status-page", Label: "Status Page", Change: "Add Services, Post Updates", Sections: []string{"tenant/status-page"}},
	{Key: "runbooks", Label: "Runbooks", Change: "Write and Run", Sections: []string{"tenant/runbooks"}},
	{Key: "flows", Label: "Flows", Change: "Write and Run", Sections: []string{"tenant/flows"}},
	{Key: "plugins", Label: "Plugins", Change: "Use What Changes Things", Sections: []string{"tenant/plugins"}},
	{Key: "knowledge", Label: "AI Knowledge", Sections: []string{"tenant/knowledge"}},
}

// areaOf is the area of a section, nil for the tenant's own pages, which
// every member's role opens as it is.
func areaOf(section string) *Area {
	for i := range Areas {
		if slices.Contains(Areas[i].Sections, section) {
			return &Areas[i]
		}
	}
	return nil
}

// grant is one role a person has in a tenant.
type grant struct {
	role string
	// areas are what a role of the tenant's own opens, nil for a built-in
	// role: "see" or "change", nothing for an area that is closed.
	areas map[string]string
	// limited grants hold on servers only.
	limited bool
	servers []string
}

// in is the built-in role the grant gives in an area (nil for the tenant's
// own pages), "" for none.
func (g grant) in(a *Area) string {
	switch {
	case a == nil:
		return g.role
	case g.limited && !a.Servers:
		return ""
	case g.areas == nil:
		return g.role
	}
	switch g.areas[a.Key] {
	case "change":
		return g.role
	case "see":
		return "viewer"
	}
	return ""
}

// decide is the strongest role the person's grants give for a route of
// section that needs min, and the servers it holds for (nil for all).
// ok is false when none of them opens it.
func (a Access) decide(section, min string) (role string, servers []string, ok bool) {
	area := areaOf(section)
	everywhere := false
	for _, g := range a.grants {
		r := g.in(area)
		if r == "" || !roleAllows(r, min) {
			continue
		}
		ok = true
		if roleRank(r) > roleRank(role) {
			role = r
		}
		if g.limited {
			servers = append(servers, g.servers...)
		} else {
			everywhere = true
		}
	}
	if area == nil || !area.Servers || everywhere {
		return role, nil, ok
	}
	if servers == nil {
		servers = []string{}
	}
	return role, servers, ok
}

// sees reports whether any grant opens a section.
func (a Access) sees(section string) bool {
	_, _, ok := a.decide(section, "viewer")
	return ok
}

// lower replaces every grant's role, as a key and support access do.
func (a *Access) lower(to func(string) string) {
	a.grants = slices.Clone(a.grants)
	for i := range a.grants {
		a.grants[i].role = to(a.grants[i].role)
	}
	a.Role = to(a.Role)
}

// sameGrants reports whether two standings give the same.
func (a Access) sameGrants(b Access) bool { return reflect.DeepEqual(a.grants, b.grants) }

// Can is what a person may do in an area, for the pages.
type Can struct {
	See    bool `json:"see"`
	Change bool `json:"change"`
}

func (a Access) can() map[string]Can {
	out := map[string]Can{}
	for _, area := range Areas {
		_, _, see := a.decide(area.Sections[0], "viewer")
		_, _, change := a.decide(area.Sections[0], "operator")
		out[area.Key] = Can{See: see, Change: change && a.Support == nil}
	}
	return out
}

// customRole is a role of a tenant's own as the gate reads it.
type customRole struct {
	name, base string
	areas      map[string]string
}

// readRoles queues what a person's roles and groups give, and settles each
// of their tenants once the batch is read.
func readRoles(b *pgx.Batch, userID string) func([]Access) {
	const mine = `(SELECT tenant_id FROM tenant_members WHERE user_id=$1::uuid AND removed_at IS NULL)`
	roles := map[string]customRole{}
	type group struct {
		tenant  tenant.ID
		role    string
		servers []string
	}
	groups := []group{}
	b.Queue(`SELECT tenant_id::text||'/`+customPrefix+`'||id::text,name,base,areas FROM tenant_roles WHERE tenant_id IN `+mine, userID).Query(func(rows pgx.Rows) error {
		for rows.Next() {
			var key string
			var c customRole
			if err := rows.Scan(&key, &c.name, &c.base, &c.areas); err != nil {
				return err
			}
			if c.areas == nil {
				c.areas = map[string]string{}
			}
			roles[key] = c
		}
		return rows.Err()
	})
	b.Queue(`SELECT g.tenant_id,g.role,g.servers::text[] FROM tenant_groups g WHERE g.tenant_id IN `+mine+` AND (EXISTS(SELECT 1 FROM tenant_group_members x WHERE x.group_id=g.id AND x.user_id=$1::uuid)
 OR g.provider_group<>'' AND EXISTS(SELECT 1 FROM tenant_identities i WHERE i.tenant_id=g.tenant_id AND i.user_id=$1::uuid AND g.provider_group=ANY(i.groups))) ORDER BY g.id`, userID).Query(func(rows pgx.Rows) error {
		for rows.Next() {
			var g group
			if err := rows.Scan(&g.tenant, &g.role, &g.servers); err != nil {
				return err
			}
			groups = append(groups, g)
		}
		return rows.Err()
	})
	return func(options []Access) {
		resolve := func(t tenant.ID, role string) (grant, string) {
			if !strings.HasPrefix(role, customPrefix) {
				return grant{role: role}, ""
			}
			// A role that is gone gives nothing.
			c, ok := roles[t.String()+"/"+role]
			if !ok {
				return grant{}, ""
			}
			return grant{role: c.base, areas: c.areas}, c.name
		}
		for i := range options {
			a := &options[i]
			own, name := resolve(a.Tenant, a.Role)
			a.grants, a.RoleName = []grant{own}, name
			if a.Support == nil {
				for _, g := range groups {
					if g.tenant != a.Tenant {
						continue
					}
					more, _ := resolve(a.Tenant, g.role)
					more.limited, more.servers = g.servers != nil, g.servers
					if more.role != "" {
						a.grants = append(a.grants, more)
					}
				}
			}
			// On the tenant's own pages the person is the strongest of them.
			a.Role, _, _ = a.decide("", "viewer")
		}
	}
}

// knownRole reports whether role can be given in tenant id: a built-in one,
// or one of its own. Call it with the tenant's row locked, so that the role
// is not removed meanwhile.
func knownRole(ctx context.Context, q interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}, id tenant.ID, role string) (bool, error) {
	if validRole(role) {
		return true, nil
	}
	own, custom := strings.CutPrefix(role, customPrefix)
	if !custom || !uuidShape.MatchString(own) {
		return false, nil
	}
	var ok bool
	err := q.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM tenant_roles WHERE tenant_id=$1 AND id=$2::uuid)`, int64(id), own).Scan(&ok)
	return ok, err
}

// roleNameSQL is the name of the tenant's own role in a row's role column,
// "" for a built-in one.
func roleNameSQL(row string) string {
	return `COALESCE((SELECT o.name FROM tenant_roles o WHERE o.tenant_id=` + row + `.tenant_id AND ` + row + `.role='` + customPrefix + `'||o.id::text),'')`
}

const unknownRole = "Choose a role of owner, admin, operator, billing or viewer, or one of the tenant's own"

// TenantRole is a role of the tenant's own.
type TenantRole struct {
	// ID is what members, groups and invitations name it by.
	ID      string            `json:"id"`
	Name    string            `json:"name"`
	Base    string            `json:"base"`
	Areas   map[string]string `json:"areas"`
	Version int               `json:"version"`
	// Members have it as their own role; Uses counts the groups, open
	// invitations and mappings that name it.
	Members int `json:"members"`
	Uses    int `json:"uses"`
}

// TenantRoles is the Roles page.
type TenantRoles struct {
	Roles []TenantRole `json:"roles"`
	Areas []Area       `json:"areas"`
	// BuiltIn counts the members of each built-in role.
	BuiltIn map[string]int `json:"builtIn"`
}

const roleUses = `(SELECT count(*) FROM tenant_groups g WHERE g.tenant_id=$1 AND g.role='custom-'||o.id::text)
 +(SELECT count(*) FROM tenant_group_mappings g WHERE g.tenant_id=$1 AND g.role='custom-'||o.id::text)
 +(SELECT count(*) FROM tenant_invitations g WHERE g.tenant_id=$1 AND g.role='custom-'||o.id::text AND g.accepted_at IS NULL AND g.revoked_at IS NULL AND g.expires_at>now())`

// OwnRoles lists the tenant's roles: its Owners and Admins.
func (m *Module) OwnRoles(w http.ResponseWriter, r *http.Request) {
	a, ok := managing(w, r)
	if !ok {
		return
	}
	out, err := m.roles(r.Context(), a.Tenant)
	if err != nil {
		platform.Error(w, 500, "Could not load the roles")
		return
	}
	platform.JSON(w, 200, out)
}

func (m *Module) roles(ctx context.Context, id tenant.ID) (TenantRoles, error) {
	out := TenantRoles{Roles: []TenantRole{}, Areas: Areas, BuiltIn: map[string]int{}}
	for _, r := range Roles {
		out.BuiltIn[r] = 0
	}
	rows, err := m.DB.Query(ctx, `SELECT 'custom-'||o.id::text,o.name,o.base,o.areas,o.version,
 (SELECT count(*) FROM tenant_members x WHERE x.tenant_id=$1 AND x.removed_at IS NULL AND x.role='custom-'||o.id::text),`+roleUses+`
 FROM tenant_roles o WHERE o.tenant_id=$1 ORDER BY lower(o.name)`, int64(id))
	if err != nil {
		return out, err
	}
	if out.Roles, err = pgx.CollectRows(rows, pgx.RowToStructByPos[TenantRole]); err != nil {
		return out, err
	}
	rows, err = m.DB.Query(ctx, `SELECT role,count(*) FROM tenant_members WHERE tenant_id=$1 AND removed_at IS NULL GROUP BY role`, int64(id))
	if err != nil {
		return out, err
	}
	var role string
	var n int
	_, err = pgx.ForEachRow(rows, []any{&role, &n}, func() error {
		if _, builtIn := out.BuiltIn[role]; builtIn {
			out.BuiltIn[role] = n
		}
		return nil
	})
	return out, err
}

// RoleInput makes or changes a role of the tenant's own.
type RoleInput struct {
	Name  string            `json:"name"`
	Base  string            `json:"base"`
	Areas map[string]string `json:"areas"`
	// Version is the one that was read, 0 for a new role.
	Version int `json:"version"`
}

// roleWriter is a change of roles and groups: an Owner or Admin with a
// recent sign-in, never through support access.
func (m *Module) roleWriter(w http.ResponseWriter, r *http.Request) (Access, bool) {
	a, ok := managing(w, r)
	if !ok {
		return a, false
	}
	if a.Support != nil {
		platform.Error(w, 403, "Support access is read-only")
		return a, false
	}
	return a, m.stepUp(w, r, true)
}

// accessChange runs a change of who may do what, with its entry in the
// tenant's trail, while the tenant's row is locked.
func (m *Module) accessChange(w http.ResponseWriter, r *http.Request, a Access, action, resource string, details any, change func(tx pgx.Tx) error) bool {
	ctx := r.Context()
	defer perfcache.AccessChanged(ctx)
	const failed = "Could not save the change"
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		platform.Error(w, 503, "Database unavailable")
		return false
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, `SELECT 1 FROM tenants WHERE id=$1 FOR UPDATE`, int64(a.Tenant)); err != nil {
		platform.Error(w, 500, failed)
		return false
	}
	if err := change(tx); err != nil {
		var refused refusal
		switch {
		case errors.As(err, &refused):
			platform.Error(w, refused.status, refused.text)
		case uniqueViolation(err):
			platform.Error(w, 409, "That name is taken")
		default:
			platform.Error(w, 500, failed)
		}
		return false
	}
	if err := entry(ctx, tx, a.Tenant, platform.Entry(r, action, resource, "success", details)); err != nil || tx.Commit(ctx) != nil {
		platform.Error(w, 500, failed)
		return false
	}
	return true
}

const changedMeanwhile = "This changed since you opened it; reload and try again"

// SaveRole makes a role (POST) or changes one (PUT …/{role}).
func (m *Module) SaveRole(w http.ResponseWriter, r *http.Request) {
	a, ok := m.roleWriter(w, r)
	if !ok {
		return
	}
	var in RoleInput
	if !platform.Decode(w, r, &in) {
		return
	}
	name, clean := cleanText(in.Name, 60)
	if !clean || name == "" {
		platform.Error(w, 400, "Give the role a name of 1 to 60 characters")
		return
	}
	if in.Base != "operator" && in.Base != "viewer" {
		platform.Error(w, 400, "Base the role on operator or viewer")
		return
	}
	areas := map[string]string{}
	for key, level := range in.Areas {
		at := slices.IndexFunc(Areas, func(a Area) bool { return a.Key == key })
		switch {
		case at < 0:
			platform.Error(w, 400, "There is no area "+truncate(key, 40))
			return
		case level == "none":
		case level == "see", level == "change" && in.Base == "operator" && Areas[at].Change != "":
			areas[key] = level
		default:
			platform.Error(w, 400, "A role cannot do more in "+Areas[at].Label+" than the one it is based on")
			return
		}
	}
	id := strings.TrimPrefix(r.PathValue("role"), customPrefix)
	fresh := id == ""
	if fresh {
		id = platform.ID()
	} else if !uuidShape.MatchString(id) {
		platform.Error(w, 404, "Role not found")
		return
	}
	raw, _ := json.Marshal(areas)
	ctx, by := r.Context(), platform.CurrentUser(r).Username
	action := map[bool]string{true: "tenancy.role.create", false: "tenancy.role.update"}[fresh]
	if !m.accessChange(w, r, a, action, customPrefix+id, map[string]any{"name": name, "base": in.Base, "areas": areas}, func(tx pgx.Tx) error {
		if fresh {
			var n int
			if err := tx.QueryRow(ctx, `SELECT count(*) FROM tenant_roles WHERE tenant_id=$1`, int64(a.Tenant)).Scan(&n); err != nil {
				return err
			}
			if n >= maxRoles {
				return refusal{409, "A tenant has at most 50 roles of its own"}
			}
			_, err := tx.Exec(ctx, `INSERT INTO tenant_roles(id,tenant_id,name,base,areas,updated_by) VALUES($1::uuid,$2,$3,$4,$5::jsonb,$6)`, id, int64(a.Tenant), name, in.Base, string(raw), by)
			return err
		}
		tag, err := tx.Exec(ctx, `UPDATE tenant_roles SET name=$3,base=$4,areas=$5::jsonb,updated_by=$6,updated_at=now(),version=version+1 WHERE id=$1::uuid AND tenant_id=$2 AND version=$7`, id, int64(a.Tenant), name, in.Base, string(raw), by, in.Version)
		if err == nil && tag.RowsAffected() == 0 {
			return refusal{409, changedMeanwhile}
		}
		return err
	}) {
		return
	}
	m.OwnRoles(w, r)
}

// RemoveRole removes a role nobody and nothing has.
func (m *Module) RemoveRole(w http.ResponseWriter, r *http.Request) {
	a, ok := m.roleWriter(w, r)
	if !ok {
		return
	}
	id := strings.TrimPrefix(r.PathValue("role"), customPrefix)
	if !uuidShape.MatchString(id) {
		platform.Error(w, 404, "Role not found")
		return
	}
	ctx := r.Context()
	if !m.accessChange(w, r, a, "tenancy.role.remove", customPrefix+id, nil, func(tx pgx.Tx) error {
		var used int
		err := tx.QueryRow(ctx, `SELECT (SELECT count(*) FROM tenant_members x WHERE x.tenant_id=$1 AND x.removed_at IS NULL AND x.role='custom-'||o.id::text)+`+roleUses+` FROM tenant_roles o WHERE o.tenant_id=$1 AND o.id=$2::uuid`, int64(a.Tenant), id).Scan(&used)
		if errors.Is(err, pgx.ErrNoRows) {
			return refusal{404, "Role not found"}
		}
		if err != nil {
			return err
		}
		if used > 0 {
			return refusal{409, "Members, groups, invitations or provider groups still use this role; give them another one first"}
		}
		_, err = tx.Exec(ctx, `DELETE FROM tenant_roles WHERE id=$1::uuid AND tenant_id=$2`, id, int64(a.Tenant))
		return err
	}) {
		return
	}
	m.OwnRoles(w, r)
}

// TenantGroup is a group of a tenant's members.
type TenantGroup struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Role     string `json:"role"`
	RoleName string `json:"roleName"`
	// Servers are the servers the role holds for, null for all.
	Servers []string `json:"servers"`
	// ProviderGroup makes the people the tenant's identity provider lists
	// in it members as well.
	ProviderGroup string `json:"providerGroup"`
	Version       int    `json:"version"`
	// Members were added here; FromProvider counts those the provider
	// names.
	Members      []string `json:"members"`
	FromProvider int      `json:"fromProvider"`
}

const activeIn = `EXISTS(SELECT 1 FROM tenant_members a WHERE a.tenant_id=g.tenant_id AND a.user_id=x.user_id AND a.removed_at IS NULL)`

// OwnGroups lists the tenant's groups: its Owners and Admins.
func (m *Module) OwnGroups(w http.ResponseWriter, r *http.Request) {
	a, ok := managing(w, r)
	if !ok {
		return
	}
	rows, err := m.DB.Query(r.Context(), `SELECT g.id::text,g.name,g.role,`+roleNameSQL("g")+`,g.servers::text[],g.provider_group,g.version,
 ARRAY(SELECT x.user_id::text FROM tenant_group_members x WHERE x.group_id=g.id AND `+activeIn+` ORDER BY 1),
 (SELECT count(*) FROM tenant_identities x WHERE g.provider_group<>'' AND x.tenant_id=g.tenant_id AND g.provider_group=ANY(x.groups) AND `+activeIn+`)
 FROM tenant_groups g WHERE g.tenant_id=$1 ORDER BY lower(g.name)`, int64(a.Tenant))
	if err == nil {
		var out []TenantGroup
		if out, err = pgx.CollectRows(rows, pgx.RowToStructByPos[TenantGroup]); err == nil {
			platform.JSON(w, 200, out)
			return
		}
	}
	platform.Error(w, 500, "Could not load the groups")
}

// GroupInput makes or changes a group.
type GroupInput struct {
	Name          string   `json:"name"`
	Role          string   `json:"role"`
	Servers       []string `json:"servers"`
	ProviderGroup string   `json:"providerGroup"`
	Members       []string `json:"members"`
	Version       int      `json:"version"`
}

// SaveGroup makes a group (POST) or changes one (PUT …/{group}).
func (m *Module) SaveGroup(w http.ResponseWriter, r *http.Request) {
	a, ok := m.roleWriter(w, r)
	if !ok {
		return
	}
	var in GroupInput
	if !platform.Decode(w, r, &in) {
		return
	}
	name, clean := cleanText(in.Name, 60)
	from, cleanFrom := cleanText(in.ProviderGroup, 256)
	id := r.PathValue("group")
	fresh := id == ""
	if fresh {
		id = platform.ID()
	}
	bad := func(ids []string) bool {
		return slices.ContainsFunc(ids, func(s string) bool { return !uuidShape.MatchString(s) })
	}
	switch {
	case !uuidShape.MatchString(id):
		platform.Error(w, 404, "Group not found")
		return
	case !clean || name == "":
		platform.Error(w, 400, "Give the group a name of 1 to 60 characters")
		return
	case !cleanFrom:
		platform.Error(w, 400, "Give the provider group's exact name")
		return
	case in.Role == "owner" || in.Role == "admin":
		platform.Error(w, 400, "A group cannot make people Owners or Admins; change the member's own role instead")
		return
	case bad(in.Members) || bad(in.Servers) || len(in.Members) > maxInGroup || len(in.Servers) > maxInGroup:
		platform.Error(w, 400, "Choose the group's members and servers from the tenant's own")
		return
	case in.Servers != nil && len(in.Servers) == 0:
		platform.Error(w, 400, "Choose at least one server, or all of them")
		return
	case in.Servers != nil && in.Role == "billing":
		platform.Error(w, 400, "Billing does not belong to a server; let the group apply to all servers")
		return
	}
	ctx, by := r.Context(), platform.CurrentUser(r).Username
	members := in.Members
	if members == nil {
		members = []string{}
	}
	action := map[bool]string{true: "tenancy.group.create", false: "tenancy.group.update"}[fresh]
	if !m.accessChange(w, r, a, action, id, map[string]any{"name": name, "role": in.Role, "servers": in.Servers, "providerGroup": from, "members": len(members)}, func(tx pgx.Tx) error {
		if ok, err := knownRole(ctx, tx, a.Tenant, in.Role); err != nil || !ok {
			if err == nil {
				err = refusal{400, unknownRole}
			}
			return err
		}
		// Servers the tenant is offered, and its active members, only.
		var servers, people int
		if err := tx.QueryRow(ctx, `SELECT (SELECT count(*) FROM tenant_nodes n WHERE n.environment_id=ANY($2::uuid[]) AND (n.mode='shared' OR n.mode='dedicated' AND n.tenant_id=$1)),
 (SELECT count(*) FROM tenant_members x WHERE x.tenant_id=$1 AND x.removed_at IS NULL AND x.user_id=ANY($3::uuid[]))`, int64(a.Tenant), in.Servers, members).Scan(&servers, &people); err != nil {
			return err
		}
		if fresh {
			var n int
			if err := tx.QueryRow(ctx, `SELECT count(*) FROM tenant_groups WHERE tenant_id=$1`, int64(a.Tenant)).Scan(&n); err != nil {
				return err
			}
			if n >= maxGroups {
				return refusal{409, "A tenant has at most 100 groups"}
			}
		}
		if servers != len(distinct(in.Servers)) {
			return refusal{404, errServerNotFound.Error()}
		}
		if people != len(distinct(members)) {
			return refusal{404, "Member not found"}
		}
		if fresh {
			if _, err := tx.Exec(ctx, `INSERT INTO tenant_groups(id,tenant_id,name,role,servers,provider_group,updated_by) VALUES($1::uuid,$2,$3,$4,$5::uuid[],$6,$7)`, id, int64(a.Tenant), name, in.Role, in.Servers, from, by); err != nil {
				return err
			}
		} else {
			tag, err := tx.Exec(ctx, `UPDATE tenant_groups SET name=$3,role=$4,servers=$5::uuid[],provider_group=$6,updated_by=$7,updated_at=now(),version=version+1 WHERE id=$1::uuid AND tenant_id=$2 AND version=$8`, id, int64(a.Tenant), name, in.Role, in.Servers, from, by, in.Version)
			if err != nil {
				return err
			}
			if tag.RowsAffected() == 0 {
				return refusal{409, changedMeanwhile}
			}
			if _, err := tx.Exec(ctx, `DELETE FROM tenant_group_members WHERE group_id=$1::uuid AND NOT user_id=ANY($2::uuid[])`, id, members); err != nil {
				return err
			}
		}
		_, err := tx.Exec(ctx, `INSERT INTO tenant_group_members(group_id,user_id) SELECT $1::uuid,unnest($2::uuid[]) ON CONFLICT DO NOTHING`, id, members)
		return err
	}) {
		return
	}
	m.OwnGroups(w, r)
}

func distinct(ids []string) map[string]bool {
	out := map[string]bool{}
	for _, s := range ids {
		out[s] = true
	}
	return out
}

// RemoveGroup removes a group; its members keep their own roles.
func (m *Module) RemoveGroup(w http.ResponseWriter, r *http.Request) {
	a, ok := m.roleWriter(w, r)
	if !ok {
		return
	}
	id := r.PathValue("group")
	if !uuidShape.MatchString(id) {
		platform.Error(w, 404, "Group not found")
		return
	}
	if !m.accessChange(w, r, a, "tenancy.group.remove", id, nil, func(tx pgx.Tx) error {
		tag, err := tx.Exec(r.Context(), `DELETE FROM tenant_groups WHERE id=$1::uuid AND tenant_id=$2`, id, int64(a.Tenant))
		if err == nil && tag.RowsAffected() == 0 {
			return refusal{404, "Group not found"}
		}
		return err
	}) {
		return
	}
	m.OwnGroups(w, r)
}
