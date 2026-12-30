package tenancy

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"wemanageit/internal/onboarding"
	"wemanageit/internal/platform"
	"wemanageit/internal/platform/perfcache"
	"wemanageit/internal/platform/tenant"
)

// Member is a person in a tenant.
type Member struct {
	UserID      string     `json:"userId"`
	Username    string     `json:"username"`
	DisplayName string     `json:"displayName"`
	Email       string     `json:"email"`
	Role        string     `json:"role"`
	RoleName    string     `json:"roleName,omitempty"`
	MFA         bool       `json:"mfa"`
	AddedBy     string     `json:"addedBy"`
	AddedAt     time.Time  `json:"addedAt"`
	RemovedAt   *time.Time `json:"removedAt,omitempty"`
	RemovedBy   string     `json:"removedBy,omitempty"`
}

// members lists a tenant's members, removed ones last, queried by the
// tenant's ID so nothing of another tenant can appear.
func (m *Module) members(w http.ResponseWriter, r *http.Request, id tenant.ID) {
	rows, err := m.DB.Query(r.Context(), `SELECT u.id::text,u.username,u.display_name,COALESCE(u.email,''),x.role,`+roleNameSQL("x")+`,
 EXISTS(SELECT 1 FROM auth_totp a WHERE a.user_id=u.id) OR EXISTS(SELECT 1 FROM auth_passkeys p WHERE p.user_id=u.id),
 x.added_by,x.added_at,x.removed_at,x.removed_by
 FROM tenant_members x JOIN users u ON u.id=x.user_id WHERE x.tenant_id=$1 AND x.tenant_id<>1
 ORDER BY x.removed_at IS NOT NULL, array_position(ARRAY['owner','admin','operator','billing','viewer'],x.role), lower(u.username)`, int64(id))
	if err != nil {
		platform.Error(w, 500, "Could not load members")
		return
	}
	defer rows.Close()
	out := []Member{}
	for rows.Next() {
		var mb Member
		if err := rows.Scan(&mb.UserID, &mb.Username, &mb.DisplayName, &mb.Email, &mb.Role, &mb.RoleName, &mb.MFA, &mb.AddedBy, &mb.AddedAt, &mb.RemovedAt, &mb.RemovedBy); err != nil {
			platform.Error(w, 500, "Could not read members")
			return
		}
		out = append(out, mb)
	}
	if rows.Err() != nil {
		platform.Error(w, 500, "Could not load members")
		return
	}
	platform.JSON(w, 200, out)
}

// keepPlatform gives a person who is platform staff today (no membership
// rows at all) an explicit platform row before they join a tenant, so
// joining never takes their platform access away. Call it with the user's
// row locked.
func keepPlatform(ctx context.Context, tx pgx.Tx, userID string) error {
	_, err := tx.Exec(ctx, `INSERT INTO tenant_members(tenant_id,user_id,role,added_by) SELECT 1,$1::uuid,'viewer','kept on joining a tenant'
 WHERE NOT EXISTS(SELECT 1 FROM tenant_members WHERE user_id=$1::uuid) ON CONFLICT DO NOTHING`, userID)
	return err
}

// lockUser locks a person's account row, serializing changes to their
// memberships, and reports whether it exists and is active.
func lockUser(ctx context.Context, tx pgx.Tx, userID string) bool {
	var ok bool
	err := tx.QueryRow(ctx, `SELECT status='active' FROM users WHERE id=$1::uuid FOR UPDATE`, userID).Scan(&ok)
	return err == nil && ok
}

// addMember makes userID an active member of id with role (adding them
// back if they were removed).
func addMember(ctx context.Context, tx pgx.Tx, id tenant.ID, userID, role, by string) error {
	if err := tiedElsewhere(ctx, tx, id, userID); err != nil {
		return err
	}
	if err := keepPlatform(ctx, tx, userID); err != nil {
		return err
	}
	_, err := tx.Exec(ctx, `INSERT INTO tenant_members(tenant_id,user_id,role,added_by) VALUES($1,$2::uuid,$3,$4)
 ON CONFLICT(tenant_id,user_id) DO UPDATE SET role=EXCLUDED.role,added_by=EXCLUDED.added_by,added_at=now(),removed_at=NULL,removed_by='',updated_at=now()`, int64(id), userID, role, by)
	return err
}

// change is a member change by someone acting with actorRole in the tenant
// ("platform" for platform staff on the Tenants page).
type change struct {
	id        tenant.ID
	userID    string
	role      string // the new role; "" removes the member
	actorRole string
	actor     string
}

// apply changes a member under the owner rules: only owners (and platform
// staff) make, change or remove owners, and a tenant always keeps one
// owner. It answers the request on failure.
func (m *Module) apply(w http.ResponseWriter, r *http.Request, tx pgx.Tx, c change) bool {
	ctx := r.Context()
	if !uuidShape.MatchString(c.userID) {
		platform.Error(w, 404, "Member not found")
		return false
	}
	if _, err := tx.Exec(ctx, `SELECT 1 FROM tenants WHERE id=$1 FOR UPDATE`, int64(c.id)); err != nil {
		platform.Error(w, 500, "Could not change the member")
		return false
	}
	var current string
	if err := tx.QueryRow(ctx, `SELECT role FROM tenant_members WHERE tenant_id=$1 AND user_id=$2::uuid AND removed_at IS NULL`, int64(c.id), c.userID).Scan(&current); err != nil {
		platform.Error(w, 404, "Member not found")
		return false
	}
	owner := c.actorRole == "owner" || c.actorRole == "platform"
	if (current == "owner" || c.role == "owner") && !owner {
		platform.Error(w, 403, "Only a Tenant Owner can make, change or remove owners")
		return false
	}
	if current == "owner" && c.role != "owner" {
		var owners int
		if err := tx.QueryRow(ctx, `SELECT count(*) FROM tenant_members WHERE tenant_id=$1 AND role='owner' AND removed_at IS NULL`, int64(c.id)).Scan(&owners); err != nil || owners <= 1 {
			platform.Error(w, 409, "A tenant keeps at least one owner; make someone else an owner first")
			return false
		}
	}
	if c.role == "" {
		if _, err := tx.Exec(ctx, `UPDATE tenant_members SET removed_at=now(),removed_by=$3,updated_at=now() WHERE tenant_id=$1 AND user_id=$2::uuid`, int64(c.id), c.userID, c.actor); err != nil {
			platform.Error(w, 500, "Could not remove the member")
			return false
		}
		// Their groups' roles would come back with them otherwise.
		if _, err := tx.Exec(ctx, `DELETE FROM tenant_group_members x USING tenant_groups g WHERE g.id=x.group_id AND g.tenant_id=$1 AND x.user_id=$2::uuid`, int64(c.id), c.userID); err != nil {
			platform.Error(w, 500, "Could not remove the member")
			return false
		}
		// How far they were with getting started here goes with them.
		if err := onboarding.Forget(ctx, tx, onboarding.Person{ID: c.userID, Tenant: c.id}); err != nil {
			platform.Error(w, 500, "Could not remove the member")
			return false
		}
		// Their sessions leave the tenant at once; someone left with no
		// tenant and no platform access is signed out everywhere.
		if _, err := tx.Exec(ctx, `DELETE FROM tenant_sessions b USING sessions s WHERE b.session_id=s.id AND s.user_id=$2::uuid AND b.tenant_id=$1`, int64(c.id), c.userID); err != nil {
			platform.Error(w, 500, "Could not remove the member")
			return false
		}
		if _, err := tx.Exec(ctx, `DELETE FROM sessions WHERE user_id=$1::uuid AND EXISTS(SELECT 1 FROM tenant_members WHERE user_id=$1::uuid)
 AND NOT EXISTS(SELECT 1 FROM tenant_members x JOIN tenants t ON t.id=x.tenant_id WHERE x.user_id=$1::uuid AND x.removed_at IS NULL AND t.status IN ('active','suspended'))`, c.userID); err != nil {
			platform.Error(w, 500, "Could not remove the member")
			return false
		}
		return true
	}
	if ok, err := knownRole(ctx, tx, c.id, c.role); err != nil || !ok {
		platform.Error(w, 400, unknownRole)
		return false
	}
	if _, err := tx.Exec(ctx, `UPDATE tenant_members SET role=$3,updated_at=now() WHERE tenant_id=$1 AND user_id=$2::uuid`, int64(c.id), c.userID, c.role); err != nil {
		platform.Error(w, 500, "Could not change the member")
		return false
	}
	return true
}

// memberChange runs apply in a transaction with the audit entries: in the
// tenant's trail, and the platform's too when platform staff made it.
func (m *Module) memberChange(w http.ResponseWriter, r *http.Request, c change) {
	defer perfcache.AccessChanged(r.Context())
	tx, err := m.DB.Begin(r.Context())
	if err != nil {
		platform.Error(w, 503, "Database unavailable")
		return
	}
	defer tx.Rollback(r.Context())
	if !m.apply(w, r, tx, c) {
		return
	}
	var username string
	_ = tx.QueryRow(r.Context(), `SELECT username FROM users WHERE id=$1::uuid`, c.userID).Scan(&username)
	action, details := "tenancy.member.role", map[string]any{"username": username, "role": c.role}
	if c.role == "" {
		action, details = "tenancy.member.remove", map[string]any{"username": username}
	}
	e := platform.Entry(r, action, c.userID, "success", details)
	write := entry
	if c.actorRole == "platform" {
		write = both
	}
	if err := write(r.Context(), tx, c.id, e); err != nil || tx.Commit(r.Context()) != nil {
		platform.Error(w, 500, "Could not change the member")
		return
	}
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

func (m *Module) PlatformMembers(w http.ResponseWriter, r *http.Request) {
	if !m.platformStaff(w, r, "tenants.manage") {
		return
	}
	if id, ok := pathTenant(w, r); ok && m.exists(w, r, id) {
		m.members(w, r, id)
	}
}

// exists answers 404 for a tenant that does not exist.
func (m *Module) exists(w http.ResponseWriter, r *http.Request, id tenant.ID) bool {
	var ok bool
	if err := m.DB.QueryRow(r.Context(), `SELECT EXISTS(SELECT 1 FROM tenants WHERE id=$1 AND id<>1)`, int64(id)).Scan(&ok); err != nil || !ok {
		platform.Error(w, 404, "Tenant not found")
		return false
	}
	return true
}

// platformAddMember adds an existing account to a tenant by username.
// People who are platform staff keep their platform access.
func (m *Module) PlatformAddMember(w http.ResponseWriter, r *http.Request) {
	defer perfcache.AccessChanged(r.Context())
	if !m.platformStaff(w, r, "tenants.manage") || !m.stepUp(w, r, false) {
		return
	}
	id, ok := pathTenant(w, r)
	if !ok {
		return
	}
	var in struct {
		Username string `json:"username"`
		Role     string `json:"role"`
	}
	if !platform.Decode(w, r, &in) {
		return
	}
	tx, err := m.DB.Begin(r.Context())
	if err != nil {
		platform.Error(w, 503, "Database unavailable")
		return
	}
	defer tx.Rollback(r.Context())
	var status string
	if err := tx.QueryRow(r.Context(), `SELECT status FROM tenants WHERE id=$1 AND id<>1 FOR UPDATE`, int64(id)).Scan(&status); err != nil {
		platform.Error(w, 404, "Tenant not found")
		return
	}
	if status == "archived" {
		platform.Error(w, 409, "This tenant is archived")
		return
	}
	if ok, err := knownRole(r.Context(), tx, id, in.Role); err != nil || !ok {
		platform.Error(w, 400, unknownRole)
		return
	}
	var userID, username string
	if err := tx.QueryRow(r.Context(), `SELECT id::text,username FROM users WHERE lower(username)=lower($1) ORDER BY username=$1 DESC LIMIT 1`, strings.TrimSpace(in.Username)).Scan(&userID, &username); err != nil || !lockUser(r.Context(), tx, userID) {
		platform.Error(w, 404, "No active account has that username")
		return
	}
	// Adding someone who is already a member would overwrite their role
	// past the owner rules (the last owner could lose the role); a role is
	// changed through the member instead.
	var already bool
	if err := tx.QueryRow(r.Context(), `SELECT EXISTS(SELECT 1 FROM tenant_members WHERE tenant_id=$1 AND user_id=$2::uuid AND removed_at IS NULL)`, int64(id), userID).Scan(&already); err != nil || already {
		platform.Error(w, 409, "That person is already a member; change their role instead")
		return
	}
	if err := addMember(r.Context(), tx, id, userID, in.Role, platform.CurrentUser(r).Username); err != nil {
		if errors.Is(err, errElsewhere) {
			platform.Error(w, 409, err.Error())
			return
		}
		platform.Error(w, 500, "Could not add the member")
		return
	}
	if err := both(r.Context(), tx, id, platform.Entry(r, "tenancy.member.add", userID, "success", map[string]any{"username": username, "role": in.Role})); err != nil || tx.Commit(r.Context()) != nil {
		platform.Error(w, 500, "Could not add the member")
		return
	}
	platform.JSON(w, 201, map[string]bool{"ok": true})
}

func (m *Module) PlatformSetRole(w http.ResponseWriter, r *http.Request) {
	if !m.platformStaff(w, r, "tenants.manage") || !m.stepUp(w, r, false) {
		return
	}
	id, ok := pathTenant(w, r)
	if !ok {
		return
	}
	var in struct {
		Role string `json:"role"`
	}
	if !platform.Decode(w, r, &in) {
		return
	}
	if in.Role == "" {
		platform.Error(w, 400, unknownRole)
		return
	}
	m.memberChange(w, r, change{id: id, userID: r.PathValue("user"), role: in.Role, actorRole: "platform", actor: platform.CurrentUser(r).Username})
}

func (m *Module) PlatformRemoveMember(w http.ResponseWriter, r *http.Request) {
	if !m.platformStaff(w, r, "tenants.manage") || !m.stepUp(w, r, false) {
		return
	}
	if id, ok := pathTenant(w, r); ok {
		m.memberChange(w, r, change{id: id, userID: r.PathValue("user"), actorRole: "platform", actor: platform.CurrentUser(r).Username})
	}
}

func (m *Module) PlatformActivity(w http.ResponseWriter, r *http.Request) {
	if !m.platformStaff(w, r, "tenants.manage") {
		return
	}
	if id, ok := pathTenant(w, r); ok && m.exists(w, r, id) {
		m.activity(w, r, id)
	}
}

// inTenant answers 404 unless the request acts in a tenant other than the
// platform, and returns that tenant.
func inTenant(w http.ResponseWriter, r *http.Request) (Access, bool) {
	a, ok := AccessOf(r.Context())
	if !ok || a.Tenant == tenant.Platform || !a.Tenant.Valid() {
		platform.Error(w, 404, "Not found")
		return a, false
	}
	return a, true
}

// managing is inTenant for Tenant Owners and Tenant Admins (and support
// access as an admin).
func managing(w http.ResponseWriter, r *http.Request) (Access, bool) {
	a, ok := inTenant(w, r)
	if !ok {
		return a, false
	}
	if !manages(a.Role) {
		platform.Error(w, 403, "Only Tenant Owners and Tenant Admins can do this")
		return a, false
	}
	return a, true
}

// TenantView is a tenant as its own members see it.
type TenantView struct {
	Tenant  Access `json:"tenant"`
	Members int    `json:"members"`
	// StatusReason is shown to members while the tenant is suspended.
	StatusReason string `json:"statusReason"`
	Policy       Policy `json:"policy"`
	// Sections are the sections of the tenant view the person sees
	// (sections.go).
	Sections []string `json:"sections"`
	// Brand is the tenant's branding (TN6), left out when the platform
	// withheld it.
	Brand *Brand `json:"brand,omitempty"`
	// Can is what the person's own role and their groups let them do in
	// each area (roles.go).
	Can map[string]Can `json:"can"`
}

func (m *Module) OwnTenant(w http.ResponseWriter, r *http.Request) {
	a, ok := inTenant(w, r)
	if !ok {
		return
	}
	v := TenantView{Tenant: a, Policy: a.policy, Can: a.can()}
	if v.Policy.IPAllow == nil {
		v.Policy.IPAllow = []string{}
	}
	if err := m.DB.QueryRow(r.Context(), `SELECT (SELECT count(*) FROM tenant_members WHERE tenant_id=t.id AND removed_at IS NULL),CASE WHEN t.status='suspended' THEN t.status_reason ELSE '' END
 FROM tenants t WHERE t.id=$1`, int64(a.Tenant)).Scan(&v.Members, &v.StatusReason); err != nil {
		platform.Error(w, 500, "Could not load the tenant")
		return
	}
	hidden, err := roleHidden(r.Context(), m.DB, a.Tenant)
	if err != nil {
		platform.Error(w, 500, "Could not load the tenant")
		return
	}
	v.Sections = visibleSections(a, hidden[a.Role])
	if !brandWithheld(a) {
		b, err := readBrand(r.Context(), m.DB, a.Tenant)
		if err != nil {
			platform.Error(w, 500, "Could not load the tenant")
			return
		}
		b.UpdatedAt, b.UpdatedBy = nil, ""
		v.Brand = &b
	}
	platform.JSON(w, 200, v)
}

func (m *Module) OwnMembers(w http.ResponseWriter, r *http.Request) {
	if a, ok := inTenant(w, r); ok {
		m.members(w, r, a.Tenant)
	}
}

func (m *Module) OwnSetRole(w http.ResponseWriter, r *http.Request) {
	a, ok := managing(w, r)
	if !ok || !m.stepUp(w, r, true) {
		return
	}
	var in struct {
		Role string `json:"role"`
	}
	if !platform.Decode(w, r, &in) {
		return
	}
	if in.Role == "" {
		platform.Error(w, 400, unknownRole)
		return
	}
	m.memberChange(w, r, change{id: a.Tenant, userID: r.PathValue("user"), role: in.Role, actorRole: a.Role, actor: platform.CurrentUser(r).Username})
}

func (m *Module) OwnRemoveMember(w http.ResponseWriter, r *http.Request) {
	a, ok := managing(w, r)
	if !ok || !m.stepUp(w, r, true) {
		return
	}
	m.memberChange(w, r, change{id: a.Tenant, userID: r.PathValue("user"), actorRole: a.Role, actor: platform.CurrentUser(r).Username})
}

func (m *Module) OwnActivity(w http.ResponseWriter, r *http.Request) {
	if a, ok := managing(w, r); ok {
		m.activity(w, r, a.Tenant)
	}
}
