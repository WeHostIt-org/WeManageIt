package tenancy

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
)

// Record is a tenant as platform staff see it.
type Record struct {
	ID              int64      `json:"id"`
	Slug            string     `json:"slug"`
	Name            string     `json:"name"`
	Status          string     `json:"status"`
	StatusReason    string     `json:"statusReason"`
	StatusChangedAt *time.Time `json:"statusChangedAt,omitempty"`
	StatusChangedBy string     `json:"statusChangedBy"`
	OwnerContact    string     `json:"ownerContact"`
	ExternalRef     string     `json:"externalRef"`
	ArchivedAt      *time.Time `json:"archivedAt,omitempty"`
	RetainUntil     *time.Time `json:"retainUntil,omitempty"`
	Version         int        `json:"version"`
	CreatedAt       time.Time  `json:"createdAt"`
	UpdatedAt       time.Time  `json:"updatedAt"`
	CreatedBy       string     `json:"createdBy"`
	Usage           Usage      `json:"usage"`
	// Reseller names the reseller whose customer this tenant is, and
	// Resells says it is a reseller itself (resellers.go).
	Reseller string `json:"reseller"`
	Resells  bool   `json:"resells"`
	// ErasedAt is when its data was erased (erase.go).
	ErasedAt *time.Time `json:"erasedAt,omitempty"`
}

// Usage counts what a tenant has today. Quotas come with phase TN4.
type Usage struct {
	Members            int `json:"members"`
	PendingInvitations int `json:"pendingInvitations"`
	OpenSupport        int `json:"openSupport"`
	ActiveSessions     int `json:"activeSessions"`
}

const tenantColumns = `t.id,t.slug,t.name,t.status,t.status_reason,t.status_changed_at,t.status_changed_by,t.owner_contact,t.external_ref,
 t.archived_at,t.retain_until,t.version,t.created_at,t.updated_at,t.created_by,
 (SELECT count(*) FROM tenant_members x WHERE x.tenant_id=t.id AND x.removed_at IS NULL),
 (SELECT count(*) FROM tenant_invitations i WHERE i.tenant_id=t.id AND i.accepted_at IS NULL AND i.revoked_at IS NULL AND i.expires_at>now()),
 (SELECT count(*) FROM tenant_support_access s WHERE s.tenant_id=t.id AND ` + supportOpen + `),
 (SELECT count(*) FROM sessions z JOIN tenant_members x ON x.user_id=z.user_id WHERE x.tenant_id=t.id AND x.removed_at IS NULL AND z.expires_at>now()),
 COALESCE((SELECT p.name FROM tenants p WHERE p.id=t.parent_tenant_id),''),COALESCE((SELECT r.enabled FROM tenant_resellers r WHERE r.tenant_id=t.id),false),t.erased_at`

func scanTenant(row pgx.Row, t *Record) error {
	return row.Scan(&t.ID, &t.Slug, &t.Name, &t.Status, &t.StatusReason, &t.StatusChangedAt, &t.StatusChangedBy, &t.OwnerContact, &t.ExternalRef,
		&t.ArchivedAt, &t.RetainUntil, &t.Version, &t.CreatedAt, &t.UpdatedAt, &t.CreatedBy,
		&t.Usage.Members, &t.Usage.PendingInvitations, &t.Usage.OpenSupport, &t.Usage.ActiveSessions, &t.Reseller, &t.Resells, &t.ErasedAt)
}

// platformStaff answers 404 unless the request acts in the platform tenant
// for platform staff (the gate already serves these routes nowhere else;
// this is the second lock), and 403 unless the person holds right.
func (m *Module) platformStaff(w http.ResponseWriter, r *http.Request, right string) bool {
	a, ok := AccessOf(r.Context())
	if !ok || a.Tenant != tenant.Platform || !tenant.Staff(r.Context()) || Choosing(r.Context()) {
		platform.Error(w, 404, "Not found")
		return false
	}
	if m.HoldsRight == nil || !m.HoldsRight(r, right) {
		label := map[string]string{"tenants.support": "Tenant support access", "tenants.quotas": "Tenant plans and quotas",
			billingRight: "Tenant billing links"}[right]
		if label == "" {
			label = "Tenant administration"
		}
		platform.Error(w, 403, "This needs the "+label+" right")
		return false
	}
	return true
}

// pathTenant reads {id}: a tenant other than the platform. The platform
// tenant is not managed through these routes.
func pathTenant(w http.ResponseWriter, r *http.Request) (tenant.ID, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= int64(tenant.Platform) {
		platform.Error(w, 404, "Tenant not found")
		return 0, false
	}
	return tenant.ID(id), true
}

// stepUp asks a browser session for a recent sign-in or step-up. API keys
// cannot step up: sessionOnly refuses them, otherwise the key itself is
// the proof (the platform's own automation creates and suspends tenants).
func (m *Module) stepUp(w http.ResponseWriter, r *http.Request, sessionOnly bool) bool {
	if r.Header.Get("Authorization") != "" {
		if sessionOnly {
			platform.Error(w, 403, "Use a browser session for this")
			return false
		}
		return true
	}
	if m.Recent == nil {
		platform.Error(w, 503, "Sign-in checks are unavailable")
		return false
	}
	return m.Recent(w, r)
}

// cleanText trims s and reports whether it fits max characters on one line.
func cleanText(s string, max int) (string, bool) {
	s = strings.TrimSpace(s)
	return s, len([]rune(s)) <= max && strings.IndexFunc(s, unicode.IsControl) < 0
}

func uniqueViolation(err error) bool {
	var pg *pgconn.PgError
	return errors.As(err, &pg) && pg.Code == "23505"
}

// Settings is the tenancy capability switch and the application role's
// state.
type Settings struct {
	Enabled        bool   `json:"enabled"`
	AppRoleReady   bool   `json:"appRoleReady"`
	AppRoleProblem string `json:"appRoleProblem"`
	Version        int    `json:"version"`
}

func (m *Module) settings(ctx context.Context) (Settings, error) {
	var s Settings
	err := m.DB.QueryRow(ctx, `SELECT enabled,app_role_ready,app_role_problem,version FROM tenancy_settings`).Scan(&s.Enabled, &s.AppRoleReady, &s.AppRoleProblem, &s.Version)
	return s, err
}

func (m *Module) GetSettings(w http.ResponseWriter, r *http.Request) {
	if !m.platformStaff(w, r, "tenants.manage") {
		return
	}
	s, err := m.settings(r.Context())
	if err != nil {
		platform.Error(w, 500, "Could not load tenancy settings")
		return
	}
	platform.JSON(w, 200, s)
}

func (m *Module) PutSettings(w http.ResponseWriter, r *http.Request) {
	if !m.platformStaff(w, r, "tenants.manage") || !m.stepUp(w, r, true) {
		return
	}
	var in struct {
		Enabled bool `json:"enabled"`
		Version int  `json:"version"`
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
	tag, err := tx.Exec(r.Context(), `UPDATE tenancy_settings SET enabled=$1,version=version+1 WHERE version=$2`, in.Enabled, in.Version)
	if err != nil {
		platform.Error(w, 500, "Could not save tenancy settings")
		return
	}
	if tag.RowsAffected() != 1 {
		platform.Error(w, 409, "Tenancy settings changed since you opened them; reload and try again")
		return
	}
	outcome := "turned off"
	if in.Enabled {
		outcome = "turned on"
	}
	if err := entry(r.Context(), tx, tenant.Platform, platform.Entry(r, "tenancy.settings", "tenancy", outcome, nil)); err != nil || tx.Commit(r.Context()) != nil {
		platform.Error(w, 500, "Could not save tenancy settings")
		return
	}
	s, _ := m.settings(r.Context())
	platform.JSON(w, 200, s)
}

func (m *Module) ListTenants(w http.ResponseWriter, r *http.Request) {
	if !m.platformStaff(w, r, "tenants.manage") {
		return
	}
	rows, err := m.DB.Query(r.Context(), `SELECT `+tenantColumns+` FROM tenants t WHERE t.id<>1 ORDER BY t.status='archived', lower(t.name), t.id`)
	if err != nil {
		platform.Error(w, 500, "Could not load tenants")
		return
	}
	defer rows.Close()
	out := []Record{}
	for rows.Next() {
		var t Record
		if err := scanTenant(rows, &t); err != nil {
			platform.Error(w, 500, "Could not read tenants")
			return
		}
		out = append(out, t)
	}
	if rows.Err() != nil {
		platform.Error(w, 500, "Could not load tenants")
		return
	}
	platform.JSON(w, 200, out)
}

func (m *Module) tenantByID(ctx context.Context, q interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}, id tenant.ID) (Record, error) {
	var t Record
	err := scanTenant(q.QueryRow(ctx, `SELECT `+tenantColumns+` FROM tenants t WHERE t.id=$1 AND t.id<>1`, int64(id)), &t)
	return t, err
}

func (m *Module) GetTenant(w http.ResponseWriter, r *http.Request) {
	if !m.platformStaff(w, r, "tenants.manage") {
		return
	}
	id, ok := pathTenant(w, r)
	if !ok {
		return
	}
	t, err := m.tenantByID(r.Context(), m.DB, id)
	if err != nil {
		platform.Error(w, 404, "Tenant not found")
		return
	}
	platform.JSON(w, 200, t)
}

// TenantInput creates or edits a tenant.
type TenantInput struct {
	Slug         string `json:"slug"`
	Name         string `json:"name"`
	OwnerContact string `json:"ownerContact"`
	ExternalRef  string `json:"externalRef"`
	// OwnerInvitation creates an invitation for the tenant's first owner,
	// valid InvitationDays (1 to 30, 7 by default), returned once.
	OwnerInvitation bool `json:"ownerInvitation"`
	InvitationDays  int  `json:"invitationDays"`
	Version         int  `json:"version"`
}

func (in *TenantInput) clean(creating bool) string {
	var ok bool
	if in.Name, ok = cleanText(in.Name, 200); !ok || in.Name == "" {
		return "Use a name of 1 to 200 characters on one line"
	}
	if in.OwnerContact, ok = cleanText(in.OwnerContact, 200); !ok {
		return "Use an owner contact of up to 200 characters on one line"
	}
	if in.ExternalRef, ok = cleanText(in.ExternalRef, 200); !ok {
		return "Use an external reference of up to 200 characters on one line"
	}
	if creating {
		in.Slug = NormalizeSlug(in.Slug)
		if p := SlugProblem(in.Slug); p != "" {
			return p
		}
		if in.InvitationDays == 0 {
			in.InvitationDays = 7
		}
		if in.InvitationDays < 1 || in.InvitationDays > 30 {
			return "Invitations last 1 to 30 days"
		}
	}
	return ""
}

// Created is a new tenant with its owner's invitation, whose token is
// shown this once.
type Created struct {
	Tenant     Record         `json:"tenant"`
	Invitation *NewInvitation `json:"invitation,omitempty"`
}

func (m *Module) CreateTenant(w http.ResponseWriter, r *http.Request) {
	if !m.platformStaff(w, r, "tenants.manage") || !m.stepUp(w, r, false) {
		return
	}
	var in TenantInput
	if !platform.Decode(w, r, &in) {
		return
	}
	if p := in.clean(true); p != "" {
		platform.Error(w, 400, p)
		return
	}
	if !m.Enabled(r.Context()) {
		platform.Error(w, 409, "Turn tenancy on before creating tenants")
		return
	}
	tx, err := m.DB.Begin(r.Context())
	if err != nil {
		platform.Error(w, 503, "Database unavailable")
		return
	}
	defer tx.Rollback(r.Context())
	actor := platform.CurrentUser(r).Username
	var id int64
	err = tx.QueryRow(r.Context(), `INSERT INTO tenants(slug,name,owner_contact,external_ref,created_by,status_changed_at,status_changed_by) VALUES($1,$2,$3,$4,$5,now(),$5) RETURNING id`,
		in.Slug, in.Name, in.OwnerContact, in.ExternalRef, actor).Scan(&id)
	if uniqueViolation(err) {
		platform.Error(w, 409, "That slug is taken; choose another")
		return
	}
	if err != nil {
		platform.Error(w, 500, "Could not create the tenant")
		return
	}
	out := Created{}
	if in.OwnerInvitation {
		inv, err := m.invite(r.Context(), tx, tenant.ID(id), "owner", "First owner", in.InvitationDays, actor)
		if err != nil {
			platform.Error(w, 500, "Could not create the owner's invitation")
			return
		}
		out.Invitation = &inv
	}
	if err := both(r.Context(), tx, tenant.ID(id), platform.Entry(r, "tenancy.tenant.create", in.Slug, "success", map[string]any{"name": in.Name, "ownerInvitation": in.OwnerInvitation})); err != nil {
		platform.Error(w, 500, "Could not create the tenant")
		return
	}
	if out.Tenant, err = m.tenantByID(r.Context(), tx, tenant.ID(id)); err != nil || tx.Commit(r.Context()) != nil {
		platform.Error(w, 500, "Could not create the tenant")
		return
	}
	platform.JSON(w, 201, out)
}

func (m *Module) UpdateTenant(w http.ResponseWriter, r *http.Request) {
	if !m.platformStaff(w, r, "tenants.manage") || !m.stepUp(w, r, false) {
		return
	}
	id, ok := pathTenant(w, r)
	if !ok {
		return
	}
	var in TenantInput
	if !platform.Decode(w, r, &in) {
		return
	}
	if p := in.clean(false); p != "" {
		platform.Error(w, 400, p)
		return
	}
	if in.Slug != "" {
		if cur, err := m.tenantByID(r.Context(), m.DB, id); err == nil && NormalizeSlug(in.Slug) != cur.Slug {
			platform.Error(w, 400, "A tenant's slug never changes")
			return
		}
	}
	tx, err := m.DB.Begin(r.Context())
	if err != nil {
		platform.Error(w, 503, "Database unavailable")
		return
	}
	defer tx.Rollback(r.Context())
	tag, err := tx.Exec(r.Context(), `UPDATE tenants SET name=$2,owner_contact=$3,external_ref=$4,version=version+1,updated_at=now() WHERE id=$1 AND id<>1 AND version=$5 AND status<>'archived'`,
		int64(id), in.Name, in.OwnerContact, in.ExternalRef, in.Version)
	if err != nil {
		platform.Error(w, 500, "Could not save the tenant")
		return
	}
	if tag.RowsAffected() != 1 {
		m.conflict(w, r, id)
		return
	}
	if err := both(r.Context(), tx, id, platform.Entry(r, "tenancy.tenant.update", strconv.FormatInt(int64(id), 10), "success", map[string]any{"name": in.Name})); err != nil {
		platform.Error(w, 500, "Could not save the tenant")
		return
	}
	t, err := m.tenantByID(r.Context(), tx, id)
	if err != nil || tx.Commit(r.Context()) != nil {
		platform.Error(w, 500, "Could not save the tenant")
		return
	}
	platform.JSON(w, 200, t)
}

// conflict answers a change that matched no row: the tenant does not
// exist, is archived, or changed since it was read.
func (m *Module) conflict(w http.ResponseWriter, r *http.Request, id tenant.ID) {
	t, err := m.tenantByID(r.Context(), m.DB, id)
	switch {
	case err != nil:
		platform.Error(w, 404, "Tenant not found")
	case t.Status == "archived":
		platform.Error(w, 409, "This tenant is archived")
	default:
		platform.Error(w, 409, "This tenant changed since you opened it; reload and try again")
	}
}

// transition moves a tenant between statuses with the audit entry in both
// trails, inside one transaction; extra runs in it before the commit.
func (m *Module) transition(w http.ResponseWriter, r *http.Request, id tenant.ID, from, to, reason, action string, details map[string]any, extra func(tx pgx.Tx) error) {
	if t, ok := m.move(w, r, id, from, to, reason, action, details, extra); ok {
		platform.JSON(w, 200, t)
	}
}

// move is transition without the answer when it worked. A refusal extra
// returns is the answer.
func (m *Module) move(w http.ResponseWriter, r *http.Request, id tenant.ID, from, to, reason, action string, details map[string]any, extra func(tx pgx.Tx) error) (Record, bool) {
	tx, err := m.DB.Begin(r.Context())
	if err != nil {
		platform.Error(w, 503, "Database unavailable")
		return Record{}, false
	}
	defer tx.Rollback(r.Context())
	actor := platform.CurrentUser(r).Username
	tag, err := tx.Exec(r.Context(), `UPDATE tenants SET status=$3,status_reason=$4,status_changed_at=now(),status_changed_by=$5,version=version+1,updated_at=now(),
 archived_at=CASE WHEN $3='archived' THEN now() ELSE archived_at END
 WHERE id=$1 AND id<>1 AND status=ANY(string_to_array($2,','))`, int64(id), from, to, reason, actor)
	if err != nil {
		platform.Error(w, 500, "Could not change the tenant")
		return Record{}, false
	}
	if tag.RowsAffected() != 1 {
		t, err := m.tenantByID(r.Context(), m.DB, id)
		if err != nil {
			platform.Error(w, 404, "Tenant not found")
			return Record{}, false
		}
		platform.Error(w, 409, "This tenant is "+t.Status)
		return Record{}, false
	}
	if extra != nil {
		if err := extra(tx); err != nil {
			answer(w, err, "Could not change the tenant")
			return Record{}, false
		}
	}
	if details == nil {
		details = map[string]any{}
	}
	if reason != "" {
		details["reason"] = reason
	}
	if err := both(r.Context(), tx, id, platform.Entry(r, action, strconv.FormatInt(int64(id), 10), "success", details)); err != nil {
		platform.Error(w, 500, "Could not change the tenant")
		return Record{}, false
	}
	// A linked tenant's billing system hears of it (webhooks.go).
	if err := queueStatus(r.Context(), tx, id, "staff"); err != nil {
		platform.Error(w, 500, "Could not change the tenant")
		return Record{}, false
	}
	t, err := m.tenantByID(r.Context(), tx, id)
	if err != nil || tx.Commit(r.Context()) != nil {
		platform.Error(w, 500, "Could not change the tenant")
		return Record{}, false
	}
	// An archived tenant's domains stop mapping (domains.go), and its
	// containers are stopped (archive.go; its Flows no longer start).
	m.refreshDomains(r.Context())
	if to == "archived" {
		m.stopArchivedSoon(r.Context(), id)
	}
	m.deliverSoon(r.Context())
	return t, true
}

// suspendTenant makes a tenant read-only at once: every open session and
// token sees it on its next request (the gate reads the status each time),
// writes are refused, reads continue, and its servers and executions keep
// running.
func (m *Module) SuspendTenant(w http.ResponseWriter, r *http.Request) {
	if !m.platformStaff(w, r, "tenants.manage") || !m.stepUp(w, r, false) {
		return
	}
	id, ok := pathTenant(w, r)
	if !ok {
		return
	}
	var in struct {
		Reason string `json:"reason"`
	}
	if !platform.Decode(w, r, &in) {
		return
	}
	reason, okText := cleanText(in.Reason, 500)
	if !okText || len(reason) < 5 {
		platform.Error(w, 400, "Give a reason of 5 to 500 characters on one line")
		return
	}
	m.transition(w, r, id, "active", "suspended", reason, "tenancy.tenant.suspend", nil, nil)
}

func (m *Module) ResumeTenant(w http.ResponseWriter, r *http.Request) {
	if !m.platformStaff(w, r, "tenants.manage") || !m.stepUp(w, r, false) {
		return
	}
	id, ok := pathTenant(w, r)
	if !ok {
		return
	}
	var in struct{}
	if r.ContentLength != 0 && !platform.Decode(w, r, &in) {
		return
	}
	// Resuming a tenant that billing suspended is a manual override: the
	// overdue period that led to it is not acted on again (billing.go).
	m.transition(w, r, id, "suspended,pending", "active", "", "tenancy.tenant.resume", nil, func(tx pgx.Tx) error {
		if _, err := tx.Exec(r.Context(), `UPDATE tenants SET held_by_reseller=false WHERE id=$1`, int64(id)); err != nil {
			return err
		}
		return clearBillingSuspension(r.Context(), tx, id)
	})
}

// archiveTenant closes a tenant for good: nobody can enter it again, its
// invitations and support access end and its sessions are released, its
// containers are stopped and its Flows no longer run (archive.go). No
// data is deleted. The tenant row and its slug stay, so the slug is never
// given to another tenant; retainUntil records how long the operator
// promised to keep its data (purging it is a separate step, phase TN7).
// It needs a browser session with a fresh sign-in and the slug typed.
func (m *Module) ArchiveTenant(w http.ResponseWriter, r *http.Request) {
	if !m.platformStaff(w, r, "tenants.manage") || !m.stepUp(w, r, true) {
		return
	}
	id, ok := pathTenant(w, r)
	if !ok {
		return
	}
	var in struct {
		Confirm       string `json:"confirm"`
		RetentionDays int    `json:"retentionDays"`
		Reason        string `json:"reason"`
	}
	if !platform.Decode(w, r, &in) {
		return
	}
	t, err := m.tenantByID(r.Context(), m.DB, id)
	if err != nil {
		platform.Error(w, 404, "Tenant not found")
		return
	}
	if in.Confirm != t.Slug {
		platform.Error(w, 400, "Type the tenant's slug to confirm")
		return
	}
	if in.RetentionDays == 0 {
		in.RetentionDays = 90
	}
	if in.RetentionDays < 30 || in.RetentionDays > 3650 {
		platform.Error(w, 400, "Keep an archived tenant's data for 30 to 3650 days")
		return
	}
	reason, okText := cleanText(in.Reason, 500)
	if !okText {
		platform.Error(w, 400, "Use a reason of up to 500 characters on one line")
		return
	}
	m.transition(w, r, id, "active,suspended,pending", "archived", reason, "tenancy.tenant.archive", map[string]any{"retentionDays": in.RetentionDays}, func(tx pgx.Tx) error {
		return closeTenant(r.Context(), tx, id, in.RetentionDays, platform.CurrentUser(r).Username)
	})
}

// closeTenant is what archiving a tenant ends and records. A reseller with
// customers is not archived: nobody would look after them.
func closeTenant(ctx context.Context, tx pgx.Tx, id tenant.ID, days int, by string) error {
	by += " (archive)"
	var customers int
	if err := tx.QueryRow(ctx, `SELECT count(*) FROM tenants WHERE parent_tenant_id=$1 AND status<>'archived'`, int64(id)).Scan(&customers); err != nil {
		return err
	}
	if customers > 0 {
		return refusal{409, "This reseller has customers. Archive them or move them out first"}
	}
	if _, err := tx.Exec(ctx, `UPDATE tenants SET retain_until=now()+make_interval(days=>$2) WHERE id=$1`, int64(id), days); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `UPDATE tenant_invitations SET revoked_at=now(),revoked_by=$2 WHERE tenant_id=$1 AND accepted_at IS NULL AND revoked_at IS NULL`, int64(id), by); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `UPDATE tenant_support_access SET ended_at=now(),ended_by=$2 WHERE tenant_id=$1 AND ended_at IS NULL`, int64(id), by); err != nil {
		return err
	}
	_, err := tx.Exec(ctx, `DELETE FROM tenant_sessions WHERE tenant_id=$1`, int64(id))
	return err
}
