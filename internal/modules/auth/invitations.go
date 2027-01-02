package auth

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"wemanageit/internal/platform"
)

// Invitations admit one person with access an administrator chose in
// advance. A token is shown once; only its digest is stored. An invitation
// bound to a provider can only be accepted by signing in with that
// provider, which proves the identity; otherwise the invitee may also set
// a local password. Invitations never grant administrator.

// Invitation is an invitation without its token.
type Invitation struct {
	ID         string     `json:"id"`
	Email      string     `json:"email"`
	Note       string     `json:"note"`
	ProviderID string     `json:"providerId"`
	Provider   string     `json:"provider"`
	Role       string     `json:"role"`
	CreatedBy  string     `json:"createdBy"`
	CreatedAt  time.Time  `json:"createdAt"`
	ExpiresAt  time.Time  `json:"expiresAt"`
	AcceptedAt *time.Time `json:"acceptedAt"`
	AcceptedBy string     `json:"acceptedBy"`
	RevokedAt  *time.Time `json:"revokedAt"`
	State      string     `json:"state"`
	// Workspaces and AccountDays come with lifecycle invitations.
	Workspaces  []InviteWorkspace `json:"workspaces"`
	AccountDays int               `json:"accountDays"`
}

// InviteWorkspace is an automation workspace role an invitation grants.
type InviteWorkspace struct {
	ID   string `json:"id"`
	Role string `json:"role"`
}

// InvitationInput creates an invitation.
type InvitationInput struct {
	Email      string            `json:"email"`
	Note       string            `json:"note"`
	ProviderID string            `json:"providerId"`
	Role       string            `json:"role"`
	Days       int               `json:"days"`
	Workspaces []InviteWorkspace `json:"workspaces"`
	// AccountDays makes the account expire that many days after it is
	// accepted, for contractors; 0 never expires it.
	AccountDays int `json:"accountDays"`
}

func invitationState(i Invitation, now time.Time) string {
	switch {
	case i.RevokedAt != nil:
		return "revoked"
	case i.AcceptedAt != nil:
		return "accepted"
	case now.After(i.ExpiresAt):
		return "expired"
	}
	return "open"
}

func (m *Module) listInvitations(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	rows, err := m.DB.Query(r.Context(), `SELECT i.id,i.email,i.note,COALESCE(i.provider_id::text,''),COALESCE(p.name,''),i.role,i.created_by,i.created_at,i.expires_at,i.accepted_at,COALESCE(u.username,''),i.revoked_at,i.workspaces,i.account_days
 FROM auth_invitations i LEFT JOIN auth_providers p ON p.id=i.provider_id LEFT JOIN users u ON u.id=i.accepted_by ORDER BY i.created_at DESC LIMIT 200`)
	if err != nil {
		platform.Error(w, 500, "Could not load invitations")
		return
	}
	defer rows.Close()
	out := []Invitation{}
	now := time.Now()
	for rows.Next() {
		var i Invitation
		if err = rows.Scan(&i.ID, &i.Email, &i.Note, &i.ProviderID, &i.Provider, &i.Role, &i.CreatedBy, &i.CreatedAt, &i.ExpiresAt, &i.AcceptedAt, &i.AcceptedBy, &i.RevokedAt, &i.Workspaces, &i.AccountDays); err != nil {
			platform.Error(w, 500, "Could not read invitations")
			return
		}
		i.State = invitationState(i, now)
		out = append(out, i)
	}
	platform.JSON(w, 200, out)
}

func (m *Module) createInvitation(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") || !m.recent(w, r) {
		return
	}
	var in InvitationInput
	if !platform.Decode(w, r, &in) {
		return
	}
	in.Email, in.Note = strings.TrimSpace(in.Email), strings.TrimSpace(in.Note)
	if in.Email != "" {
		email, err := validEmail(in.Email)
		if err != nil {
			platform.Error(w, 400, err.Error())
			return
		}
		in.Email = email
	}
	switch {
	case in.Role != "viewer" && in.Role != "operator":
		platform.Error(w, 400, "Invite as viewer or operator; grant administrator afterwards")
		return
	case in.Days < 1 || in.Days > 30:
		platform.Error(w, 400, "Invitations expire after 1–30 days")
		return
	case in.AccountDays < 0 || in.AccountDays > 365:
		platform.Error(w, 400, "Expire the account after 0–365 days")
		return
	case len(in.Note) > 300 || len(in.Workspaces) > 20:
		platform.Error(w, 400, "Keep the note to 300 characters and at most 20 workspaces")
		return
	}
	for _, ws := range in.Workspaces {
		if !uuidText.MatchString(ws.ID) || (ws.Role != "viewer" && ws.Role != "admin") {
			platform.Error(w, 400, "Grant workspace viewer or admin by workspace ID")
			return
		}
		if !hasTable(r.Context(), m.DB, "workspaces") {
			platform.Error(w, 400, "Workspaces are unavailable")
			return
		}
		var ok bool
		if m.DB.QueryRow(r.Context(), `SELECT EXISTS(SELECT 1 FROM workspaces WHERE id::text=$1)`, ws.ID).Scan(&ok); !ok {
			platform.Error(w, 400, "Workspace not found")
			return
		}
	}
	var provider any
	if in.ProviderID != "" {
		p, _, err := m.provider(r.Context(), in.ProviderID)
		if err != nil || !p.Enabled {
			platform.Error(w, 400, "Choose an enabled provider")
			return
		}
		if p.Policy.Provisioning == "off" {
			platform.Error(w, 409, p.Name+" does not provision accounts; change its provisioning policy first")
			return
		}
		provider = p.ID
	}
	if in.Workspaces == nil {
		in.Workspaces = []InviteWorkspace{}
	}
	token := "wmiinv_" + randomToken()
	id := platform.ID()
	if _, err := m.DB.Exec(r.Context(), `INSERT INTO auth_invitations(id,digest,email,note,provider_id,role,created_by,expires_at,workspaces,account_days) VALUES($1,$2,$3,$4,$5,$6,$7,now()+make_interval(days=>$8),$9,$10)`,
		id, digest(token), in.Email, in.Note, provider, in.Role, platform.CurrentUser(r).Username, in.Days, in.Workspaces, in.AccountDays); err != nil {
		platform.Error(w, 500, "Could not create the invitation")
		return
	}
	platform.Audit(m.DB, r, "auth.invitation.create", id, in.Role)
	link := ""
	if s, err := m.settings(r.Context()); err == nil && s.PublicURL != "" {
		link = s.PublicURL + "/?invite=" + token
	}
	platform.JSON(w, 201, map[string]string{"id": id, "token": token, "link": link})
}

func (m *Module) revokeInvitation(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") || !m.recent(w, r) {
		return
	}
	tag, err := m.DB.Exec(r.Context(), `UPDATE auth_invitations SET revoked_at=now() WHERE id::text=$1 AND accepted_at IS NULL AND revoked_at IS NULL`, r.PathValue("id"))
	if err != nil || tag.RowsAffected() == 0 {
		platform.Error(w, 404, "No open invitation with that ID")
		return
	}
	platform.Audit(m.DB, r, "auth.invitation.revoke", r.PathValue("id"), "success")
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

// openInvitation loads an open invitation by token, locking it when a
// transaction is given.
func openInvitation(ctx context.Context, q interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}, token string, lock bool) (Invitation, error) {
	var i Invitation
	if !strings.HasPrefix(token, "wmiinv_") || len(token) != 50 {
		return i, errors.New("invalid invitation")
	}
	query := `SELECT i.id,i.email,i.note,COALESCE(i.provider_id::text,''),COALESCE(p.name,''),i.role,i.expires_at,i.workspaces,i.account_days FROM auth_invitations i LEFT JOIN auth_providers p ON p.id=i.provider_id
 WHERE i.digest=$1 AND i.accepted_at IS NULL AND i.revoked_at IS NULL AND i.expires_at>now()`
	if lock {
		query += ` FOR UPDATE OF i`
	}
	err := q.QueryRow(ctx, query, digest(token)).Scan(&i.ID, &i.Email, &i.Note, &i.ProviderID, &i.Provider, &i.Role, &i.ExpiresAt, &i.Workspaces, &i.AccountDays)
	i.State = "open"
	return i, err
}

// invitationInfo tells an invitee what the invitation offers, and how to
// accept it.
func (m *Module) invitationInfo(w http.ResponseWriter, r *http.Request) {
	if m.limited("invite:" + m.limitKey(r)) {
		platform.Error(w, 429, "Too many attempts. Try again in a minute.")
		return
	}
	i, err := openInvitation(r.Context(), m.DB, r.PathValue("token"), false)
	if err != nil {
		platform.Error(w, 404, "This invitation is invalid, used, revoked or expired")
		return
	}
	platform.JSON(w, 200, map[string]any{"role": i.Role, "providerId": i.ProviderID, "provider": i.Provider, "expiresAt": i.ExpiresAt, "note": i.Note, "workspaces": len(i.Workspaces), "accountDays": i.AccountDays})
}

// acceptInvitation creates a local account from an invitation that is not
// bound to a provider.
func (m *Module) acceptInvitation(w http.ResponseWriter, r *http.Request) {
	defer m.accessChanged(r.Context())
	if m.limited("invite:" + m.limitKey(r)) {
		platform.Error(w, 429, "Too many attempts. Try again in a minute.")
		return
	}
	var in credentials
	if !platform.Decode(w, r, &in) {
		return
	}
	if !validCredentials(in) {
		platform.Error(w, 400, "Use a username of 3–64 characters and a password of 12–72 bytes")
		return
	}
	var known bool
	if err := m.DB.QueryRow(r.Context(), `SELECT EXISTS(SELECT 1 FROM auth_invitations WHERE digest=$1)`, digest(r.PathValue("token"))).Scan(&known); err == nil && !known {
		platform.Error(w, 404, "This invitation is invalid, used, revoked or expired")
		return
	}
	hash, err := hashPublic(r.Context(), in.Password)
	if errors.Is(err, errHashBusy) {
		platform.Error(w, 503, err.Error())
		return
	}
	if err != nil {
		platform.Error(w, 500, "Could not secure password")
		return
	}
	tx, err := m.DB.Begin(r.Context())
	if err != nil {
		platform.Error(w, 500, "Could not accept the invitation")
		return
	}
	defer tx.Rollback(r.Context())
	i, err := openInvitation(r.Context(), tx, r.PathValue("token"), true)
	if err != nil {
		platform.Error(w, 404, "This invitation is invalid, used, revoked or expired")
		return
	}
	if i.ProviderID != "" {
		platform.Error(w, 409, "Accept this invitation by signing in with "+i.Provider)
		return
	}
	id := platform.ID()
	if _, err = tx.Exec(r.Context(), `INSERT INTO users(id,username,password_hash,role,status,role_source,email,email_vouched) VALUES($1,$2,$3,$4,'active','manual',$5,$5)`, id, strings.TrimSpace(in.Username), string(hash), i.Role, i.Email); err != nil {
		platform.Error(w, 409, "That username is taken; choose another")
		return
	}
	if err = m.consumeInvitation(r.Context(), tx, i, id); err != nil {
		platform.Error(w, 500, "Could not accept the invitation")
		return
	}
	if err = tx.Commit(r.Context()); err != nil {
		platform.Error(w, 500, "Could not accept the invitation")
		return
	}
	r = r.WithContext(platform.WithUser(r.Context(), platform.User{ID: id, Username: strings.TrimSpace(in.Username)}))
	platform.Audit(m.DB, r, "auth.invitation.accept", i.ID, "local account")
	platform.JSON(w, 201, map[string]string{"message": "Account created; sign in"})
}

// consumeInvitation marks an invitation used and applies what it grants.
func (m *Module) consumeInvitation(ctx context.Context, tx pgx.Tx, i Invitation, userID string) error {
	if _, err := tx.Exec(ctx, `UPDATE auth_invitations SET accepted_at=now(),accepted_by=$2 WHERE id=$1`, i.ID, userID); err != nil {
		return err
	}
	// A Share User invitation makes the account a Share User.
	if _, err := tx.Exec(ctx, `UPDATE users SET kind='share',role='viewer',role_source='default',status_reason='Share User' WHERE id::text=$1 AND EXISTS(SELECT 1 FROM auth_invitations WHERE id::text=$2 AND kind='share')`, userID, i.ID); err != nil {
		return err
	}
	// A customer invitation makes the account a customer (Work WK6).
	if _, err := tx.Exec(ctx, `UPDATE users SET kind='customer',role='viewer',role_source='default',status_reason='Customer' WHERE id::text=$1 AND EXISTS(SELECT 1 FROM auth_invitations WHERE id::text=$2 AND kind='customer')`, userID, i.ID); err != nil {
		return err
	}
	if i.AccountDays > 0 {
		if _, err := tx.Exec(ctx, `UPDATE users SET expires_at=now()+make_interval(days=>$2) WHERE id=$1`, userID, i.AccountDays); err != nil {
			return err
		}
	}
	if len(i.Workspaces) > 0 && hasTable(ctx, tx, "workspace_members") {
		for _, ws := range i.Workspaces {
			if _, err := tx.Exec(ctx, `INSERT INTO workspace_members(workspace_id,user_id,role,added_by) SELECT id,$2,$3,'invitation' FROM workspaces WHERE id::text=$1 ON CONFLICT DO NOTHING`, ws.ID, userID, ws.Role); err != nil {
				return err
			}
		}
	}
	return nil
}

// startInvitation begins single sign-on for an invitation; the account is
// created when the provider proves the identity.
func (m *Module) startInvitation(w http.ResponseWriter, r *http.Request) {
	var in struct {
		ProviderID string `json:"providerId"`
	}
	if !platform.Decode(w, r, &in) {
		return
	}
	i, err := openInvitation(r.Context(), m.DB, r.PathValue("token"), false)
	if err != nil {
		platform.Error(w, 404, "This invitation is invalid, used, revoked or expired")
		return
	}
	if i.ProviderID != "" {
		in.ProviderID = i.ProviderID
	}
	r.SetPathValue("id", in.ProviderID)
	m.providerFlow(w, r, "", digest(r.PathValue("token")))
}
