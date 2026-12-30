package auth

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"wemanageit/internal/platform"
)

// Group is a team of people. Memberships say where they come from:
// manual (an administrator or the group's managers), provider:<id> (role
// mappings at sign-in and synchronization) or scim:<id> (a SCIM client);
// each source changes only its own memberships. A group's instance role
// raises its members to at least that role, owned as group:<id> like
// provider-granted roles, so it is withdrawn when they leave.
type Group struct {
	ID          string    `json:"id"`
	Name        string    `json:"name"`
	Description string    `json:"description"`
	Role        string    `json:"role"`
	Everyone    bool      `json:"everyone"`
	Source      string    `json:"source"`
	ExternalID  string    `json:"externalId"`
	Managers    []UserRef `json:"managers"`
	Members     int       `json:"members"`
	Version     int       `json:"version"`
	CreatedBy   string    `json:"createdBy"`
	CreatedAt   time.Time `json:"createdAt"`
	// CanManage reports whether the caller may change its members.
	CanManage bool `json:"canManage"`
}

// UserRef names a person.
type UserRef struct {
	ID       string `json:"id"`
	Username string `json:"username"`
}

// GroupInput creates or changes a group. Managers may add and remove
// manual members without being administrators.
type GroupInput struct {
	Name        string   `json:"name"`
	Description string   `json:"description"`
	Role        string   `json:"role"`
	Managers    []string `json:"managers"`
	Version     int      `json:"version"`
}

// Member is a person in a group and where the membership comes from.
type Member struct {
	UserID   string    `json:"userId"`
	Username string    `json:"username"`
	Status   string    `json:"status"`
	Source   string    `json:"source"`
	Via      string    `json:"via"`
	AddedBy  string    `json:"addedBy"`
	AddedAt  time.Time `json:"addedAt"`
}

const groupColumns = `g.id,g.name,g.description,g.role,g.everyone,g.source,g.external_id,g.version,g.created_by,g.created_at,
 CASE WHEN g.everyone THEN (SELECT count(*) FROM users) ELSE (SELECT count(*) FROM iam_group_members m WHERE m.group_id=g.id) END,
 COALESCE((SELECT json_agg(json_build_object('id',u.id,'username',u.username) ORDER BY lower(u.username)) FROM users u WHERE u.id=ANY(g.managers)),'[]')`

func scanGroupRow(row pgx.Row) (Group, error) {
	var g Group
	err := row.Scan(&g.ID, &g.Name, &g.Description, &g.Role, &g.Everyone, &g.Source, &g.ExternalID, &g.Version, &g.CreatedBy, &g.CreatedAt, &g.Members, &g.Managers)
	return g, err
}

func (m *Module) isSuperAdmin(ctx context.Context, userID string) bool {
	var ok bool
	_ = m.DB.QueryRow(ctx, `SELECT super_admin AND role='admin' AND status='active' FROM users WHERE id::text=$1`, userID).Scan(&ok)
	return ok
}

// realAdmin reports whether the caller is an administrator by their own
// role, not through a delegated right.
func realAdmin(r *http.Request) bool {
	return platform.CurrentUser(r).Role == "admin" && !delegated(r)
}

func (m *Module) listGroups(w http.ResponseWriter, r *http.Request) {
	u := platform.CurrentUser(r)
	admin := u.Role == "admin"
	rows, err := m.DB.Query(r.Context(), `SELECT `+groupColumns+` FROM iam_groups g WHERE $1 OR $2::uuid=ANY(g.managers) ORDER BY NOT g.everyone,lower(g.name)`, admin, u.ID)
	if err != nil {
		platform.Error(w, 500, "Could not load groups")
		return
	}
	defer rows.Close()
	out := []Group{}
	for rows.Next() {
		g, err := scanGroupRow(rows)
		if err != nil {
			platform.Error(w, 500, "Could not read groups")
			return
		}
		g.CanManage = !g.Everyone && (admin || slices.ContainsFunc(g.Managers, func(m UserRef) bool { return m.ID == u.ID }))
		out = append(out, g)
	}
	platform.JSON(w, 200, out)
}

func (in *GroupInput) validate() error {
	in.Name, in.Description = strings.TrimSpace(in.Name), strings.TrimSpace(in.Description)
	if in.Managers == nil {
		in.Managers = []string{}
	}
	slices.Sort(in.Managers)
	in.Managers = slices.Compact(in.Managers)
	switch {
	case in.Name == "" || utf8.RuneCountInString(in.Name) > 80:
		return errors.New("Use a name of 1–80 characters")
	case utf8.RuneCountInString(in.Description) > 500:
		return errors.New("Keep the description to 500 characters")
	case in.Role != "" && roleRank(in.Role) == 0:
		return errors.New("A group's role is viewer, operator, admin or none")
	case len(in.Managers) > 20:
		return errors.New("Name at most 20 managers")
	}
	for _, id := range in.Managers {
		if !uuidText.MatchString(id) {
			return errors.New("Managers are account IDs")
		}
	}
	return nil
}

func (m *Module) saveGroup(w http.ResponseWriter, r *http.Request) {
	defer m.accessChanged(r.Context())
	if !platform.RequireRole(w, r, "admin") || !m.recent(w, r) {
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
	ctx := r.Context()
	actor := platform.CurrentUser(r)
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		platform.Error(w, 500, "Could not save the group")
		return
	}
	defer tx.Rollback(ctx)
	var managers int
	if err = tx.QueryRow(ctx, `SELECT count(*) FROM users WHERE id::text=ANY($1)`, in.Managers).Scan(&managers); err != nil || managers != len(in.Managers) {
		platform.Error(w, 400, "Every manager must be an account")
		return
	}
	id := r.PathValue("id")
	var before *Group
	if id == "" {
		if in.Role == "admin" && !m.isSuperAdmin(ctx, actor.ID) {
			platform.Error(w, 403, "Only super administrators can create a group that grants administrator")
			return
		}
		if err = m.groupWithin(ctx, tx, r, "", in.Role); err != nil {
			platform.Error(w, 403, err.Error())
			return
		}
		id = platform.ID()
		_, err = tx.Exec(ctx, `INSERT INTO iam_groups(id,name,description,role,managers,created_by) VALUES($1,$2,$3,$4,$5,$6)`, id, in.Name, in.Description, in.Role, in.Managers, actor.Username)
	} else {
		var old Group
		old, err = scanGroupRow(tx.QueryRow(ctx, `SELECT `+groupColumns+` FROM iam_groups g WHERE g.id::text=$1 FOR UPDATE`, id))
		if errors.Is(err, pgx.ErrNoRows) {
			platform.Error(w, 404, "Group not found")
			return
		}
		switch {
		case err != nil:
		case old.Version != in.Version:
			platform.Error(w, 409, "The group changed; reload and try again")
			return
		case old.Everyone && (in.Role != "" || in.Name != old.Name):
			platform.Error(w, 400, "Everyone keeps its name and grants no role; give it permissions instead")
			return
		case old.Source != "manual" && (in.Name != old.Name):
			platform.Error(w, 409, "This group's name comes from "+sourceLabel(old.Source)+"; rename it there")
			return
		case (old.Role == "admin") != (in.Role == "admin") && !m.isSuperAdmin(ctx, actor.ID):
			platform.Error(w, 403, "Only super administrators can change whether a group grants administrator")
			return
		}
		// Raising a group, or naming who else may add people to it, hands
		// out what the group gives.
		if err == nil && (roleRank(in.Role) > roleRank(old.Role) || slices.ContainsFunc(in.Managers, func(id string) bool {
			return !slices.ContainsFunc(old.Managers, func(u UserRef) bool { return u.ID == id })
		})) {
			if err = m.groupWithin(ctx, tx, r, id, in.Role); err != nil {
				platform.Error(w, 403, err.Error())
				return
			}
		}
		if err == nil {
			before = &old
			_, err = tx.Exec(ctx, `UPDATE iam_groups SET name=$2,description=$3,role=$4,managers=$5,version=version+1 WHERE id::text=$1`, id, in.Name, in.Description, in.Role, in.Managers)
		}
		if err == nil && old.Role != in.Role {
			err = m.recomputeMembers(ctx, tx, id)
		}
	}
	if err != nil {
		if errors.Is(err, errLastAdmin) {
			platform.Error(w, 409, err.Error())
			return
		}
		if strings.Contains(err.Error(), "iam_groups_name") {
			platform.Error(w, 409, "Another group has that name")
			return
		}
		platform.Error(w, 500, "Could not save the group")
		return
	}
	g, err := scanGroupRow(tx.QueryRow(ctx, `SELECT `+groupColumns+` FROM iam_groups g WHERE g.id::text=$1`, id))
	if err == nil {
		var b any
		if before != nil {
			b = before
		}
		err = platform.AuditTx(ctx, tx, r, "iam.group.save", id, "success", b, g)
	}
	if err != nil || tx.Commit(ctx) != nil {
		platform.Error(w, 500, "Could not save the group")
		return
	}
	m.bumpPrincipal(ctx, "group:"+id, actor.ID)
	g.CanManage = !g.Everyone
	platform.JSON(w, 200, g)
}

func sourceLabel(source string) string {
	switch {
	case strings.HasPrefix(source, "scim:"):
		return "a SCIM client"
	case strings.HasPrefix(source, "provider:"):
		return "a sign-in provider's role mappings"
	}
	return source
}

func (m *Module) removeGroup(w http.ResponseWriter, r *http.Request) {
	defer m.accessChanged(r.Context())
	if !platform.RequireRole(w, r, "admin") || !m.recent(w, r) {
		return
	}
	ctx := r.Context()
	id := r.PathValue("id")
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		platform.Error(w, 500, "Could not remove the group")
		return
	}
	defer tx.Rollback(ctx)
	g, err := scanGroupRow(tx.QueryRow(ctx, `SELECT `+groupColumns+` FROM iam_groups g WHERE g.id::text=$1 FOR UPDATE`, id))
	if err != nil {
		platform.Error(w, 404, "Group not found")
		return
	}
	switch {
	case g.Everyone:
		platform.Error(w, 409, "Everyone cannot be removed")
		return
	case g.Source != "manual":
		platform.Error(w, 409, "This group comes from "+sourceLabel(g.Source)+"; remove it there")
		return
	case g.Role == "admin" && !m.isSuperAdmin(ctx, platform.CurrentUser(r).ID):
		platform.Error(w, 403, "Only super administrators can remove a group that grants administrator")
		return
	}
	members := []string{}
	rows, err := tx.Query(ctx, `SELECT user_id::text FROM iam_group_members WHERE group_id::text=$1`, id)
	if err == nil {
		for rows.Next() {
			var u string
			if rows.Scan(&u) == nil {
				members = append(members, u)
			}
		}
		rows.Close()
	}
	steps := []string{
		`UPDATE users SET privilege_epoch=privilege_epoch+1 WHERE id IN (SELECT user_id FROM iam_group_members WHERE group_id::text=$1)`,
		`DELETE FROM iam_permissions WHERE principal='group:'||$1`,
		`DELETE FROM iam_role_assignments WHERE principal='group:'||$1`,
		`DELETE FROM auth_role_mappings WHERE target='group:'||$1`,
		`DELETE FROM iam_groups WHERE id::text=$1`,
	}
	for _, q := range steps {
		if _, err = tx.Exec(ctx, q, id); err != nil {
			platform.Error(w, 500, "Could not remove the group")
			return
		}
	}
	for _, u := range members {
		if err = m.recomputeGroupRole(ctx, tx, u); err != nil {
			if errors.Is(err, errLastAdmin) {
				platform.Error(w, 409, err.Error())
				return
			}
			platform.Error(w, 500, "Could not remove the group")
			return
		}
	}
	if err = platform.AuditTx(ctx, tx, r, "iam.group.remove", id, "success", g, nil); err != nil || tx.Commit(ctx) != nil {
		platform.Error(w, 500, "Could not remove the group")
		return
	}
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

// groupAccess loads a group and whether the caller may change its manual
// members: administrators, and the group's managers.
func (m *Module) groupAccess(w http.ResponseWriter, r *http.Request, q querier, lock bool) (Group, bool) {
	query := `SELECT ` + groupColumns + ` FROM iam_groups g WHERE g.id::text=$1`
	if lock {
		query += ` FOR UPDATE`
	}
	g, err := scanGroupRow(q.QueryRow(r.Context(), query, r.PathValue("id")))
	u := platform.CurrentUser(r)
	manager := slices.ContainsFunc(g.Managers, func(m UserRef) bool { return m.ID == u.ID })
	if err != nil || (u.Role != "admin" && !manager) {
		platform.Error(w, 404, "Group not found")
		return g, false
	}
	g.CanManage = !g.Everyone && (u.Role == "admin" || manager)
	return g, true
}

func (m *Module) groupMembers(w http.ResponseWriter, r *http.Request) {
	g, ok := m.groupAccess(w, r, m.DB, false)
	if !ok {
		return
	}
	query := `SELECT u.id,u.username,u.status,m.source,m.added_by,m.added_at FROM iam_group_members m JOIN users u ON u.id=m.user_id WHERE m.group_id::text=$1 ORDER BY lower(u.username)`
	if g.Everyone {
		query = `SELECT u.id,u.username,u.status,'everyone','system',u.created_at FROM users u WHERE $1<>'' ORDER BY lower(u.username)`
	}
	rows, err := m.DB.Query(r.Context(), query, g.ID)
	if err != nil {
		platform.Error(w, 500, "Could not load members")
		return
	}
	defer rows.Close()
	out := []Member{}
	for rows.Next() {
		var mem Member
		if rows.Scan(&mem.UserID, &mem.Username, &mem.Status, &mem.Source, &mem.AddedBy, &mem.AddedAt) != nil {
			platform.Error(w, 500, "Could not read members")
			return
		}
		mem.Via = membershipVia(r.Context(), m.DB, mem.Source)
		out = append(out, mem)
	}
	platform.JSON(w, 200, out)
}

// membershipVia says, in words, where a membership comes from.
func membershipVia(ctx context.Context, q querier, source string) string {
	kind, id, _ := strings.Cut(source, ":")
	switch kind {
	case "manual":
		return "Added by hand"
	case "everyone":
		return "Every account"
	case "provider":
		var name string
		_ = q.QueryRow(ctx, `SELECT name FROM auth_providers WHERE id::text=$1`, id).Scan(&name)
		return "Role mappings of " + orDefault(name, "a removed provider")
	case "scim":
		var name string
		_ = q.QueryRow(ctx, `SELECT name FROM auth_providers WHERE id::text=$1`, id).Scan(&name)
		return "SCIM from " + orDefault(name, "a removed provider")
	}
	return source
}

func (m *Module) addMember(w http.ResponseWriter, r *http.Request) {
	m.changeMember(w, r, true)
}

func (m *Module) removeMember(w http.ResponseWriter, r *http.Request) {
	m.changeMember(w, r, false)
}

// changeMember adds or removes a manual membership. Managers manage only
// manual memberships of groups that do not grant administrator, and never
// their own.
func (m *Module) changeMember(w http.ResponseWriter, r *http.Request, add bool) {
	defer m.accessChanged(r.Context())
	if !m.recent(w, r) {
		return
	}
	ctx := r.Context()
	actor := platform.CurrentUser(r)
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		platform.Error(w, 500, "Could not change the membership")
		return
	}
	defer tx.Rollback(ctx)
	g, ok := m.groupAccess(w, r, tx, true)
	if !ok {
		return
	}
	user := r.PathValue("user")
	super := m.isSuperAdmin(ctx, actor.ID)
	switch {
	case g.Everyone:
		platform.Error(w, 409, "Every account is in Everyone")
		return
	case g.Role == "admin" && !super:
		platform.Error(w, 403, "Only super administrators change the members of a group that grants administrator")
		return
	case user == actor.ID && !super && (!realAdmin(r) || roleRank(g.Role) > roleRank(actor.Role) || groupHasSeparated(ctx, tx, g.ID)):
		platform.Error(w, 403, errSelf.Error())
		return
	}
	if add && !managesGroup(r, g) {
		if err = m.groupWithin(ctx, tx, r, g.ID, g.Role); err != nil {
			platform.Error(w, 403, err.Error())
			return
		}
	}
	var username, status string
	if err = tx.QueryRow(ctx, `SELECT username,status FROM users WHERE id::text=$1`, user).Scan(&username, &status); err != nil {
		platform.Error(w, 404, "Person not found")
		return
	}
	var source string
	_ = tx.QueryRow(ctx, `SELECT source FROM iam_group_members WHERE group_id::text=$1 AND user_id::text=$2`, g.ID, user).Scan(&source)
	if source != "" && source != "manual" {
		platform.Error(w, 409, username+"'s membership comes from "+sourceLabel(source)+"; change it there")
		return
	}
	action := "iam.group.member.add"
	if add {
		if source == "manual" {
			platform.Error(w, 409, username+" is already a member")
			return
		}
		_, err = tx.Exec(ctx, `INSERT INTO iam_group_members(group_id,user_id,source,added_by) VALUES($1,$2,'manual',$3)`, g.ID, user, actor.Username)
	} else {
		if source == "" {
			platform.Error(w, 404, username+" is not a member")
			return
		}
		action = "iam.group.member.remove"
		_, err = tx.Exec(ctx, `DELETE FROM iam_group_members WHERE group_id=$1 AND user_id::text=$2`, g.ID, user)
	}
	if err == nil {
		err = m.recomputeGroupRole(ctx, tx, user)
	}
	if err == nil {
		// Rotate the member's session tokens, unless they made the change.
		_, err = tx.Exec(ctx, `UPDATE users SET privilege_epoch=privilege_epoch+1 WHERE id::text=$1 AND id::text<>$2`, user, actor.ID)
	}
	if err == nil {
		err = platform.AuditTx(ctx, tx, r, action, g.ID, "success", nil, map[string]string{"group": g.Name, "user": username})
	}
	if err != nil {
		if errors.Is(err, errLastAdmin) {
			platform.Error(w, 409, err.Error())
			return
		}
		platform.Error(w, 500, "Could not change the membership")
		return
	}
	if err = tx.Commit(ctx); err != nil {
		platform.Error(w, 500, "Could not change the membership")
		return
	}
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

var errLastAdmin = errors.New("That would remove the last active administrator")

// groupHasSeparated reports whether a group holds a role template with
// rights separated from administration.
func groupHasSeparated(ctx context.Context, q querier, groupID string) bool {
	rows, err := q.Query(ctx, `SELECT r.rights FROM iam_role_assignments a JOIN iam_roles r ON r.id=a.role_id WHERE a.principal='group:'||$1`, groupID)
	if err != nil {
		return true
	}
	defer rows.Close()
	for rows.Next() {
		var rights []string
		if rows.Scan(&rights) == nil && hasSeparated(rights) {
			return true
		}
	}
	return false
}

// recomputeMembers recomputes the role of every member of a group.
func (m *Module) recomputeMembers(ctx context.Context, tx pgx.Tx, groupID string) error {
	rows, err := tx.Query(ctx, `SELECT user_id::text FROM iam_group_members WHERE group_id::text=$1`, groupID)
	if err != nil {
		return err
	}
	ids := []string{}
	for rows.Next() {
		var id string
		if rows.Scan(&id) == nil {
			ids = append(ids, id)
		}
	}
	rows.Close()
	for _, id := range ids {
		if err = m.recomputeGroupRole(ctx, tx, id); err != nil {
			return err
		}
	}
	return nil
}

// recomputeGroupRole brings a person's role in line with their groups'
// roles. Group roles own the role they set (role_source group:<id>), like
// provider mappings: they raise a lower role, and when the person leaves,
// a role a group set falls back to the next group's role or viewer.
// Roles set by hand or by providers are never lowered here, and the last
// active administrator is kept.
func (m *Module) recomputeGroupRole(ctx context.Context, tx pgx.Tx, userID string) error {
	var role, source, kind string
	if err := tx.QueryRow(ctx, `SELECT role,role_source,kind FROM users WHERE id::text=$1 FOR UPDATE`, userID).Scan(&role, &source, &kind); err != nil {
		return err
	}
	if limitedKind(kind) {
		return nil // guests and Share Users keep the viewer role
	}
	var groupRole, groupID string
	_ = tx.QueryRow(ctx, `SELECT g.role,g.id::text FROM iam_group_members mem JOIN iam_groups g ON g.id=mem.group_id WHERE mem.user_id::text=$1 AND g.role<>''
 ORDER BY CASE g.role WHEN 'admin' THEN 3 WHEN 'operator' THEN 2 ELSE 1 END DESC,g.created_at LIMIT 1`, userID).Scan(&groupRole, &groupID)
	owned := strings.HasPrefix(source, "group:")
	next, nextSource := role, source
	switch {
	case groupRole != "" && (owned || roleRank(groupRole) > roleRank(role)):
		next, nextSource = groupRole, "group:"+groupID
	case groupRole == "" && owned:
		next, nextSource = "viewer", "default"
	}
	if next == role && nextSource == source {
		return nil
	}
	if role == "admin" && next != "admin" {
		var others bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM users WHERE role='admin' AND status='active' AND id::text<>$1)`, userID).Scan(&others); err != nil {
			return err
		}
		if !others {
			return errLastAdmin
		}
	}
	if _, err := tx.Exec(ctx, `UPDATE users SET role=$2,role_source=$3,super_admin=super_admin AND $2='admin',privilege_epoch=privilege_epoch+1 WHERE id::text=$1`, userID, next, nextSource); err != nil {
		return err
	}
	if err := capKeys(ctx, tx, userID, next); err != nil {
		return err
	}
	_, err := tx.Exec(ctx, `INSERT INTO audit(actor,action,resource,outcome,category) VALUES('groups','auth.role.group',$1,$2,'identity')`, userID, fmt.Sprintf("%s → %s (%s)", role, next, nextSource))
	return err
}

// SuperAdminInput sets or clears super administrator.
type SuperAdminInput struct {
	SuperAdmin bool `json:"superAdmin"`
}

// setSuperAdmin is for super administrators only. Super administrators
// are administrators; at least one active one always remains.
func (m *Module) setSuperAdmin(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") || !m.recent(w, r) {
		return
	}
	var in SuperAdminInput
	if !platform.Decode(w, r, &in) {
		return
	}
	ctx := r.Context()
	actor := platform.CurrentUser(r)
	if delegated(r) || !m.isSuperAdmin(ctx, actor.ID) {
		platform.Error(w, 403, "Only super administrators can change who is a super administrator")
		return
	}
	id := r.PathValue("id")
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		platform.Error(w, 500, "Could not change super administrator")
		return
	}
	defer tx.Rollback(ctx)
	var role, status, name string
	var was bool
	if err = tx.QueryRow(ctx, `SELECT username,role,status,super_admin FROM users WHERE id::text=$1 FOR UPDATE`, id).Scan(&name, &role, &status, &was); err != nil {
		platform.Error(w, 404, "Person not found")
		return
	}
	if in.SuperAdmin && (role != "admin" || status != "active") {
		platform.Error(w, 409, "Only active administrators can be super administrators")
		return
	}
	if was && !in.SuperAdmin {
		var others bool
		_ = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM users WHERE super_admin AND role='admin' AND status='active' AND id::text<>$1)`, id).Scan(&others)
		if !others {
			platform.Error(w, 409, "Keep at least one super administrator")
			return
		}
	}
	if _, err = tx.Exec(ctx, `UPDATE users SET super_admin=$2,privilege_epoch=privilege_epoch+1 WHERE id::text=$1`, id, in.SuperAdmin); err == nil {
		err = platform.AuditTx(ctx, tx, r, "iam.super-admin", id, "success", map[string]bool{"superAdmin": was}, map[string]any{"superAdmin": in.SuperAdmin, "user": name})
	}
	if err != nil || tx.Commit(ctx) != nil {
		platform.Error(w, 500, "Could not change super administrator")
		return
	}
	if was != in.SuperAdmin {
		word := "removed from"
		if in.SuperAdmin {
			word = "made one of"
		}
		m.notifyUser(ctx, id, "warning", "{user} "+word+" the super administrators", actor.Username+" made the change.")
	}
	platform.JSON(w, 200, in)
}

// DevOpsInput gives or takes the built-in DevOps role template.
type DevOpsInput struct {
	DevOps bool `json:"devops"`
}

func (m *Module) setDevOps(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") || !m.recent(w, r) {
		return
	}
	var in DevOpsInput
	if !platform.Decode(w, r, &in) {
		return
	}
	in2 := AssignmentInput{Principal: "user:" + r.PathValue("id")}
	m.assign(w, r, DevOpsRoleID, in2, in.DevOps)
}

// guardAdministrators refuses, unless the caller is a super
// administrator, changes that make someone an administrator or change
// another administrator's role, status, factors or account.
func (m *Module) guardAdministrators(w http.ResponseWriter, r *http.Request, targetID string, makesAdmin bool) bool {
	ctx := r.Context()
	actor := platform.CurrentUser(r)
	var targetAdmin bool
	_ = m.DB.QueryRow(ctx, `SELECT role='admin' FROM users WHERE id::text=$1`, targetID).Scan(&targetAdmin)
	if !makesAdmin && (!targetAdmin || targetID == actor.ID) {
		return true
	}
	if !delegated(r) && m.isSuperAdmin(ctx, actor.ID) {
		return true
	}
	if makesAdmin && !targetAdmin {
		platform.Error(w, 403, "Only super administrators can make someone an administrator")
	} else {
		platform.Error(w, 403, "Only super administrators can change another administrator")
	}
	return false
}

// guardSuperAdmin lets only a super administrator acting as themselves
// (not through a delegated right) continue.
func (m *Module) guardSuperAdmin(w http.ResponseWriter, r *http.Request, message string) bool {
	if !delegated(r) && m.isSuperAdmin(r.Context(), platform.CurrentUser(r).ID) {
		return true
	}
	platform.Error(w, 403, message)
	return false
}

// guardProvider protects a sign-in provider that signs in administrators:
// changing it, its rules, or running its sync, renames or migrations can
// hand an administrator account to someone else, so only super
// administrators do it.
func (m *Module) guardProvider(w http.ResponseWriter, r *http.Request, providerID string) bool {
	var reaches bool
	if err := m.DB.QueryRow(r.Context(), `SELECT EXISTS(SELECT 1 FROM auth_identities i JOIN users u ON u.id=i.user_id WHERE i.provider_id::text=$1 AND (u.role='admin' OR u.super_admin))`, providerID).Scan(&reaches); err == nil && !reaches {
		return true
	}
	return m.guardSuperAdmin(w, r, "This provider signs in administrators; only super administrators change it or apply its rules")
}

// guardConnector protects a SCIM connector that provisions administrators
// or groups granting administrator: its token and settings control them.
func (m *Module) guardConnector(w http.ResponseWriter, r *http.Request, connectorID string) bool {
	var reaches bool
	if err := m.DB.QueryRow(r.Context(), `SELECT EXISTS(SELECT 1 FROM auth_scim_users s JOIN users u ON u.id=s.user_id WHERE s.connector_id::text=$1 AND (u.role='admin' OR u.super_admin))
 OR EXISTS(SELECT 1 FROM iam_groups WHERE source='scim:'||$1 AND role='admin')`, connectorID).Scan(&reaches); err == nil && !reaches {
		return true
	}
	return m.guardSuperAdmin(w, r, "This connector provisions administrators; only super administrators change it or its token")
}
