package tenancy

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"wemanageit/internal/platform"
	"wemanageit/internal/platform/perfcache"
	"wemanageit/internal/platform/tenant"
)

// Invitations. A tenant invitation is a single-use link that makes its
// holder a member of exactly one tenant with one role, until it expires (1
// to 30 days) or is revoked. Only a digest of the token is stored; the
// token is shown once, to whoever made the invitation. Accepting it either
// creates a new account that belongs to that tenant only, or (signed in)
// adds the tenant to the person's own account. The token travels in
// request bodies, never in an API path, so it stays out of request logs
// and the audit trail.

const tokenPrefix = "wmiti_"

// tokenLength is the prefix and 43 characters of base64url (32 bytes).
const tokenLength = len(tokenPrefix) + 43

func newToken() string {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return tokenPrefix + base64.RawURLEncoding.EncodeToString(b)
}

func digest(s string) string { h := sha256.Sum256([]byte(s)); return hex.EncodeToString(h[:]) }

func tokenShaped(t string) bool { return strings.HasPrefix(t, tokenPrefix) && len(t) == tokenLength }

// Invitation is a tenant invitation as its tenant's managers see it.
type Invitation struct {
	ID       string `json:"id"`
	Role     string `json:"role"`
	RoleName string `json:"roleName,omitempty"`
	Note     string `json:"note"`
	// Email is where the link was sent, "" when it was only shown.
	Email      string    `json:"email"`
	CreatedBy  string    `json:"createdBy"`
	CreatedAt  time.Time `json:"createdAt"`
	ExpiresAt  time.Time `json:"expiresAt"`
	State      string    `json:"state"` // open, accepted, revoked or expired
	AcceptedBy string    `json:"acceptedBy"`
}

// NewInvitation is an invitation just made, with its token and the path
// that accepts it, shown this once.
type NewInvitation struct {
	Invitation
	Token string `json:"token"`
	Path  string `json:"path"`
	// MailError says why the email did not go out; the link still works.
	MailError string `json:"mailError,omitempty"`
}

// invite stores a new invitation to tenant id.
func (m *Module) invite(ctx context.Context, tx pgx.Tx, id tenant.ID, role, note string, days int, by string) (NewInvitation, error) {
	token := newToken()
	inv := NewInvitation{Invitation: Invitation{ID: platform.ID(), Role: role, Note: note, CreatedBy: by, State: "open"}, Token: token, Path: "/?tenant-invite=" + token}
	err := tx.QueryRow(ctx, `INSERT INTO tenant_invitations(id,tenant_id,digest,role,note,created_by,expires_at) VALUES($1,$2,$3,$4,$5,$6,now()+make_interval(days=>$7)) RETURNING created_at,expires_at`,
		inv.ID, int64(id), digest(token), role, note, by, days).Scan(&inv.CreatedAt, &inv.ExpiresAt)
	return inv, err
}

func (m *Module) invitations(w http.ResponseWriter, r *http.Request, id tenant.ID) {
	rows, err := m.DB.Query(r.Context(), `SELECT i.id::text,i.role,`+roleNameSQL("i")+`,i.note,i.email,i.created_by,i.created_at,i.expires_at,
 CASE WHEN i.accepted_at IS NOT NULL THEN 'accepted' WHEN i.revoked_at IS NOT NULL THEN 'revoked' WHEN i.expires_at<=now() THEN 'expired' ELSE 'open' END,
 COALESCE(u.username,'') FROM tenant_invitations i LEFT JOIN users u ON u.id=i.accepted_by WHERE i.tenant_id=$1 AND i.tenant_id<>1 ORDER BY i.created_at DESC LIMIT 200`, int64(id))
	if err != nil {
		platform.Error(w, 500, "Could not load invitations")
		return
	}
	defer rows.Close()
	out := []Invitation{}
	for rows.Next() {
		var i Invitation
		if err := rows.Scan(&i.ID, &i.Role, &i.RoleName, &i.Note, &i.Email, &i.CreatedBy, &i.CreatedAt, &i.ExpiresAt, &i.State, &i.AcceptedBy); err != nil {
			platform.Error(w, 500, "Could not read invitations")
			return
		}
		out = append(out, i)
	}
	if rows.Err() != nil {
		platform.Error(w, 500, "Could not load invitations")
		return
	}
	platform.JSON(w, 200, out)
}

// InvitationInput makes an invitation.
type InvitationInput struct {
	Role string `json:"role"`
	Note string `json:"note"`
	Days int    `json:"days"`
	// Email sends the link there, in the tenant's name.
	Email string `json:"email"`
}

// createInvitation makes an invitation as someone with actorRole in the
// tenant ("platform" for platform staff); only owners and platform staff
// invite owners.
func (m *Module) createInvitation(w http.ResponseWriter, r *http.Request, id tenant.ID, actorRole string) {
	var in InvitationInput
	if !platform.Decode(w, r, &in) {
		return
	}
	if in.Role == "owner" && actorRole != "owner" && actorRole != "platform" {
		platform.Error(w, 403, "Only a Tenant Owner can invite owners")
		return
	}
	note, ok := cleanText(in.Note, 200)
	if !ok {
		platform.Error(w, 400, "Use a note of up to 200 characters on one line")
		return
	}
	if in.Days == 0 {
		in.Days = 7
	}
	if in.Days < 1 || in.Days > 30 {
		platform.Error(w, 400, "Invitations last 1 to 30 days")
		return
	}
	if in.Email != "" {
		if in.Email, ok = bareAddress(in.Email); !ok {
			platform.Error(w, 400, "Enter one email address, or none")
			return
		}
	}
	tx, err := m.DB.Begin(r.Context())
	if err != nil {
		platform.Error(w, 503, "Database unavailable")
		return
	}
	defer tx.Rollback(r.Context())
	var status string
	if err := tx.QueryRow(r.Context(), `SELECT status FROM tenants WHERE id=$1 AND id<>1 FOR SHARE`, int64(id)).Scan(&status); err != nil {
		platform.Error(w, 404, "Tenant not found")
		return
	}
	if status != "active" && status != "pending" {
		platform.Error(w, 409, "This tenant is "+status)
		return
	}
	if ok, err := knownRole(r.Context(), tx, id, in.Role); err != nil || !ok {
		platform.Error(w, 400, unknownRole)
		return
	}
	if in.Email != "" {
		if err := m.mayMailInvitation(r.Context(), tx, id); err != nil {
			var refused refusal
			if errors.As(err, &refused) {
				platform.Error(w, refused.status, refused.text)
				return
			}
			platform.Error(w, 500, "Could not create the invitation")
			return
		}
	}
	by := platform.CurrentUser(r).Username
	inv, err := m.invite(r.Context(), tx, id, in.Role, note, in.Days, by)
	if err == nil && in.Email != "" {
		inv.Email = in.Email
		_, err = tx.Exec(r.Context(), `UPDATE tenant_invitations SET email=$2 WHERE id=$1::uuid`, inv.ID, in.Email)
	}
	if err != nil {
		platform.Error(w, 500, "Could not create the invitation")
		return
	}
	write := entry
	if actorRole == "platform" {
		write = both
	}
	if err := write(r.Context(), tx, id, platform.Entry(r, "tenancy.invitation.create", inv.ID, "success", map[string]any{"role": in.Role, "days": in.Days, "note": note, "email": in.Email})); err != nil || tx.Commit(r.Context()) != nil {
		platform.Error(w, 500, "Could not create the invitation")
		return
	}
	if in.Email != "" {
		link := strings.TrimSuffix(m.PublicURL(r.Context()), "/") + inv.Path
		if err := m.mailInvitation(r.Context(), id, in.Email, by, note, link); err != nil {
			slog.Warn("tenant invitation email", "tenant", int64(id), "error", err)
			inv.MailError = "The email could not be sent: " + clipText(err.Error(), 300)
		} else {
			_, _ = m.DB.Exec(tenant.AsPlatform(r.Context()), `UPDATE tenant_invitations SET emailed_at=now() WHERE id=$1::uuid`, inv.ID)
		}
	}
	platform.JSON(w, 201, inv)
}

func (m *Module) revokeInvitation(w http.ResponseWriter, r *http.Request, id tenant.ID, actorRole string) {
	inv := r.PathValue("invitation")
	if !uuidShape.MatchString(inv) {
		platform.Error(w, 404, "Invitation not found")
		return
	}
	tx, err := m.DB.Begin(r.Context())
	if err != nil {
		platform.Error(w, 503, "Database unavailable")
		return
	}
	defer tx.Rollback(r.Context())
	var role string
	err = tx.QueryRow(r.Context(), `UPDATE tenant_invitations SET revoked_at=now(),revoked_by=$3 WHERE id=$1::uuid AND tenant_id=$2 AND accepted_at IS NULL AND revoked_at IS NULL RETURNING role`,
		inv, int64(id), platform.CurrentUser(r).Username).Scan(&role)
	if err != nil {
		platform.Error(w, 404, "No open invitation has that ID")
		return
	}
	if role == "owner" && actorRole != "owner" && actorRole != "platform" {
		platform.Error(w, 403, "Only a Tenant Owner can revoke an owner's invitation")
		return
	}
	write := entry
	if actorRole == "platform" {
		write = both
	}
	if err := write(r.Context(), tx, id, platform.Entry(r, "tenancy.invitation.revoke", inv, "success", nil)); err != nil || tx.Commit(r.Context()) != nil {
		platform.Error(w, 500, "Could not revoke the invitation")
		return
	}
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

func (m *Module) PlatformInvitations(w http.ResponseWriter, r *http.Request) {
	if !m.platformStaff(w, r, "tenants.manage") {
		return
	}
	if id, ok := pathTenant(w, r); ok && m.exists(w, r, id) {
		m.invitations(w, r, id)
	}
}

func (m *Module) PlatformInvite(w http.ResponseWriter, r *http.Request) {
	if !m.platformStaff(w, r, "tenants.manage") || !m.stepUp(w, r, false) {
		return
	}
	if id, ok := pathTenant(w, r); ok {
		m.createInvitation(w, r, id, "platform")
	}
}

func (m *Module) PlatformRevoke(w http.ResponseWriter, r *http.Request) {
	if !m.platformStaff(w, r, "tenants.manage") || !m.stepUp(w, r, false) {
		return
	}
	if id, ok := pathTenant(w, r); ok {
		m.revokeInvitation(w, r, id, "platform")
	}
}

func (m *Module) OwnInvitations(w http.ResponseWriter, r *http.Request) {
	if a, ok := managing(w, r); ok {
		m.invitations(w, r, a.Tenant)
	}
}

func (m *Module) OwnInvite(w http.ResponseWriter, r *http.Request) {
	a, ok := managing(w, r)
	if !ok {
		return
	}
	// An invitation outlives the support grant it would be made under: its
	// holder (the support person included) would keep a membership the
	// tenant never chose. Support access ends when its grant does.
	if a.Support != nil {
		platform.Error(w, 403, "Support access cannot invite members; ask a Tenant Owner or Tenant Admin")
		return
	}
	if m.stepUp(w, r, true) {
		m.createInvitation(w, r, a.Tenant, a.Role)
	}
}

func (m *Module) OwnRevoke(w http.ResponseWriter, r *http.Request) {
	a, ok := managing(w, r)
	if ok && m.stepUp(w, r, true) {
		m.revokeInvitation(w, r, a.Tenant, a.Role)
	}
}

// open is an invitation that can still be accepted.
type open struct {
	id, role, roleName, note, slug, name string
	tenant                               tenant.ID
	expires                              time.Time
}

var errClosed = errors.New("closed")

// openInvitation finds an invitation that can be accepted now: not used,
// revoked or expired, for an active tenant. With lock it is locked for the
// accepting transaction, so two people racing for one link cannot both
// have it.
func openInvitation(ctx context.Context, q interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}, token string, lock bool) (open, error) {
	var o open
	if !tokenShaped(token) {
		return o, errClosed
	}
	sql := `SELECT i.id::text,i.role,` + roleNameSQL("i") + `,i.note,t.slug,t.name,t.id,i.expires_at FROM tenant_invitations i JOIN tenants t ON t.id=i.tenant_id
 WHERE i.digest=$1 AND i.accepted_at IS NULL AND i.revoked_at IS NULL AND i.expires_at>now() AND t.status='active' AND t.id<>1`
	if lock {
		sql += ` FOR UPDATE OF i`
	}
	err := q.QueryRow(ctx, sql, digest(token)).Scan(&o.id, &o.role, &o.roleName, &o.note, &o.slug, &o.name, &o.tenant, &o.expires)
	if err != nil {
		return o, errClosed
	}
	return o, nil
}

// closedInvitation is the one answer for every invitation that cannot be
// accepted: unknown, used, revoked, expired, or for a tenant that is not
// active.
const closedInvitation = "This invitation is invalid, used, revoked or expired"

// limitPublic refuses an unauthenticated invitation request over the rate
// limit (ten a minute per address) and caps its body at 8 KB.
func (m *Module) limitPublic(w http.ResponseWriter, r *http.Request) bool {
	r.Body = http.MaxBytesReader(w, r.Body, 8<<10)
	if m.Limited == nil || m.LimitKey == nil {
		platform.Error(w, 503, "Sign-in checks are unavailable")
		return false
	}
	if m.Limited("tenant-invite:" + m.LimitKey(r)) {
		platform.Error(w, 429, "Too many attempts. Try again in a minute.")
		return false
	}
	return true
}

// Offer is what an invitation offers, for the person holding its link.
type Offer struct {
	Tenant    string    `json:"tenant"`
	Slug      string    `json:"slug"`
	Role      string    `json:"role"`
	RoleName  string    `json:"roleName,omitempty"`
	Note      string    `json:"note"`
	ExpiresAt time.Time `json:"expiresAt"`
	// Provider is the button of the tenant's own identity provider, when
	// the invitation can be accepted with it.
	Provider string `json:"provider,omitempty"`
}

func (m *Module) GetOffer(w http.ResponseWriter, r *http.Request) {
	if !m.limitPublic(w, r) {
		return
	}
	var in struct {
		Token string `json:"token"`
	}
	if !platform.Decode(w, r, &in) {
		return
	}
	o, err := openInvitation(r.Context(), m.DB, in.Token, false)
	// On a tenant's domain only that tenant's invitations open (TN6).
	if err != nil || !m.hostAllows(r, o.tenant) {
		platform.Error(w, 404, closedInvitation)
		return
	}
	out := Offer{Tenant: o.name, Slug: o.slug, Role: o.role, RoleName: o.roleName, Note: o.note, ExpiresAt: o.expires}
	// Sign-in through a provider comes back to the main address, so the
	// tenant's own domain does not offer it.
	if _, own := m.HostTenant(r); !own {
		ctx := tenant.AsPlatform(r.Context())
		_ = m.DB.QueryRow(ctx, `SELECT p.name FROM tenant_identity_providers p JOIN tenants t ON t.id=p.tenant_id WHERE t.id=$1 AND p.enabled AND `+signInOpen, int64(o.tenant)).Scan(&out.Provider)
	}
	platform.JSON(w, 200, out)
}

// accept creates a new account that belongs to the invitation's tenant
// only, and uses the invitation.
func (m *Module) Accept(w http.ResponseWriter, r *http.Request) {
	defer perfcache.AccessChanged(r.Context())
	if !m.limitPublic(w, r) {
		return
	}
	var in struct {
		Token    string `json:"token"`
		Username string `json:"username"`
		Password string `json:"password"`
	}
	if !platform.Decode(w, r, &in) {
		return
	}
	// An unknown link costs no password hash.
	if o, err := openInvitation(r.Context(), m.DB, in.Token, false); err != nil || !m.hostAllows(r, o.tenant) {
		platform.Error(w, 404, closedInvitation)
		return
	}
	// "That username is taken" tells the link's holder an account exists
	// (usernames are global). Attempts are also counted per link, so a
	// leaked link cannot list usernames faster from many addresses.
	if m.Limited("tenant-invite-link:" + digest(in.Token)) {
		platform.Error(w, 429, "Too many attempts. Try again in a minute.")
		return
	}
	username := strings.TrimSpace(in.Username)
	if m.ValidAccount == nil || m.HashPassword == nil || !m.ValidAccount(username, in.Password) {
		platform.Error(w, 400, "Use a username of 3 to 64 characters and a password of 12 to 72 bytes")
		return
	}
	if min := m.passwordRule(r.Context(), in.Token); utf8.RuneCountInString(in.Password) < min {
		platform.Error(w, 400, "This tenant asks for a password of at least "+strconv.Itoa(min)+" characters")
		return
	}
	hash, err := m.HashPassword(r.Context(), in.Password)
	if err != nil {
		platform.Error(w, 503, "Core is busy; try again in a moment")
		return
	}
	tx, err := m.DB.Begin(r.Context())
	if err != nil {
		platform.Error(w, 503, "Database unavailable")
		return
	}
	defer tx.Rollback(r.Context())
	o, err := openInvitation(r.Context(), tx, in.Token, true)
	if err != nil || !m.hostAllows(r, o.tenant) {
		platform.Error(w, 404, closedInvitation)
		return
	}
	userID := platform.ID()
	if _, err := tx.Exec(r.Context(), `INSERT INTO users(id,username,password_hash,role,status,role_source) VALUES($1,$2,$3,'viewer','active','manual')`, userID, username, hash); err != nil {
		if uniqueViolation(err) {
			platform.Error(w, 409, "That username is taken; choose another")
			return
		}
		platform.Error(w, 500, "Could not accept the invitation")
		return
	}
	// The new account's only membership is this tenant, so it is never
	// platform staff (see standing).
	if _, err := tx.Exec(r.Context(), `INSERT INTO tenant_members(tenant_id,user_id,role,added_by) VALUES($1,$2::uuid,$3,'invitation')`, int64(o.tenant), userID, o.role); err != nil {
		if refuseQuota(w, err) {
			return
		}
		platform.Error(w, 500, "Could not accept the invitation")
		return
	}
	if _, err := tx.Exec(r.Context(), `UPDATE tenant_invitations SET accepted_at=now(),accepted_by=$2::uuid WHERE id=$1::uuid`, o.id, userID); err != nil {
		platform.Error(w, 500, "Could not accept the invitation")
		return
	}
	e := platform.AuditEntry{Actor: username, ActorID: userID, Action: "tenancy.invitation.accept", Resource: o.id, Outcome: "new account", Address: platform.ClientAddress(r), Details: map[string]any{"role": o.role}}
	if err := both(r.Context(), tx, o.tenant, e); err != nil || tx.Commit(r.Context()) != nil {
		platform.Error(w, 500, "Could not accept the invitation")
		return
	}
	platform.JSON(w, 201, map[string]string{"message": "Account created. Sign in to continue.", "slug": o.slug})
}

// joinInvitation adds the invitation's tenant to the signed-in person's own
// account. Platform staff keep their platform access.
func (m *Module) JoinInvitation(w http.ResponseWriter, r *http.Request) {
	defer perfcache.AccessChanged(r.Context())
	r.Body = http.MaxBytesReader(w, r.Body, 8<<10)
	u := platform.CurrentUser(r)
	if r.Header.Get("Authorization") != "" {
		platform.Error(w, 403, "Use a browser session to accept an invitation")
		return
	}
	if m.Limited != nil && m.Limited("tenant-join:"+u.ID) {
		platform.Error(w, 429, "Too many attempts. Try again in a minute.")
		return
	}
	var in struct {
		Token string `json:"token"`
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
	if !uuidShape.MatchString(u.ID) || !lockUser(r.Context(), tx, u.ID) {
		platform.Error(w, 404, closedInvitation)
		return
	}
	o, err := openInvitation(r.Context(), tx, in.Token, true)
	if err != nil || !m.hostAllows(r, o.tenant) {
		platform.Error(w, 404, closedInvitation)
		return
	}
	var already bool
	if err := tx.QueryRow(r.Context(), `SELECT EXISTS(SELECT 1 FROM tenant_members WHERE tenant_id=$1 AND user_id=$2::uuid AND removed_at IS NULL)`, int64(o.tenant), u.ID).Scan(&already); err != nil || already {
		platform.Error(w, 409, "You are already a member of this tenant")
		return
	}
	if err := addMember(r.Context(), tx, o.tenant, u.ID, o.role, "invitation"); err != nil {
		if errors.Is(err, errElsewhere) {
			platform.Error(w, 409, err.Error())
			return
		}
		platform.Error(w, 500, "Could not accept the invitation")
		return
	}
	if _, err := tx.Exec(r.Context(), `UPDATE tenant_invitations SET accepted_at=now(),accepted_by=$2::uuid WHERE id=$1::uuid`, o.id, u.ID); err != nil {
		platform.Error(w, 500, "Could not accept the invitation")
		return
	}
	if err := both(r.Context(), tx, o.tenant, platform.Entry(r, "tenancy.invitation.accept", o.id, "existing account", map[string]any{"role": o.role})); err != nil || tx.Commit(r.Context()) != nil {
		platform.Error(w, 500, "Could not accept the invitation")
		return
	}
	platform.JSON(w, 200, map[string]string{"slug": o.slug})
}
