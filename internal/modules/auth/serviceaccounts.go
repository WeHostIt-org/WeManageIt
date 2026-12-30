package auth

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"wemanageit/internal/platform"
)

// Service accounts are automation identities: they never sign in
// interactively (no password, provider, factor or session), act only
// through their API keys, trusted JWTs and federated CI tokens, and each
// has an accountable owner, a purpose and an optional expiry. They are
// accounts like any other for roles, groups, permissions and the audit
// trail, marked kind service.

const serviceSchema = `
ALTER TABLE users ADD COLUMN IF NOT EXISTS kind text NOT NULL DEFAULT 'person';
ALTER TABLE users ADD COLUMN IF NOT EXISTS purpose text NOT NULL DEFAULT '';
ALTER TABLE auth_api_keys ADD COLUMN IF NOT EXISTS created_by text NOT NULL DEFAULT '';
ALTER TABLE auth_api_keys ADD COLUMN IF NOT EXISTS source text NOT NULL DEFAULT '';
ALTER TABLE auth_api_keys ADD COLUMN IF NOT EXISTS rotated_from uuid;
`

// ServiceAccount is an automation identity.
type ServiceAccount struct {
	ID         string     `json:"id"`
	Name       string     `json:"name"`
	Purpose    string     `json:"purpose"`
	Role       string     `json:"role"`
	RoleSource string     `json:"roleSource"`
	Status     string     `json:"status"`
	OwnerID    string     `json:"ownerId"`
	Owner      string     `json:"owner"`
	ExpiresAt  *time.Time `json:"expiresAt"`
	LastUsed   *time.Time `json:"lastUsed"`
	CreatedAt  time.Time  `json:"createdAt"`
	Keys       int        `json:"keys"`
	// ManageAccess lets its keys change groups, permissions and role
	// templates, within what the account holds (see accesskeys.go).
	ManageAccess bool `json:"manageAccess"`
}

// ServiceAccountInput creates or changes a service account. Status is
// active or suspended; suspending stops its keys and tokens at once
// without removing them. ManageAccess is a super administrator's to set.
type ServiceAccountInput struct {
	Name      string     `json:"name"`
	Purpose   string     `json:"purpose"`
	Role      string     `json:"role"`
	OwnerID   string     `json:"ownerId"`
	ExpiresAt *time.Time `json:"expiresAt"`
	Status    string     `json:"status"`

	ManageAccess bool `json:"manageAccess"`
}

// ServiceKey is a service account's API key.
type ServiceKey struct {
	ID        string     `json:"id"`
	Name      string     `json:"name"`
	Role      string     `json:"role"`
	ExpiresAt time.Time  `json:"expiresAt"`
	LastUsed  *time.Time `json:"lastUsed"`
	CreatedAt time.Time  `json:"createdAt"`
	CreatedBy string     `json:"createdBy"`
	// Source is empty for keys made here, or federation:<issuer> for keys
	// exchanged from a CI token.
	Source      string  `json:"source"`
	RotatedFrom *string `json:"rotatedFrom"`
}

// ServiceKeyInput makes a key, valid for 1–365 days.
type ServiceKeyInput struct {
	Name string `json:"name"`
	Role string `json:"role"`
	Days int    `json:"days"`
}

// RotationInput replaces a key. The old key keeps working for
// overlapHours (0–168) so deployments can switch; then it expires.
type RotationInput struct {
	OverlapHours int `json:"overlapHours"`
}

// NewServiceKey is a key, shown once.
type NewServiceKey struct {
	ID        string    `json:"id"`
	Key       string    `json:"key"`
	ExpiresAt time.Time `json:"expiresAt"`
	// OldExpiresAt is when a rotated key stops working.
	OldExpiresAt *time.Time `json:"oldExpiresAt,omitempty"`
}

const serviceColumns = `u.id,u.username,u.purpose,u.role,u.role_source,u.status,COALESCE(u.owner_id::text,''),COALESCE(o.username,''),u.expires_at,u.last_seen_at,u.created_at,
 (SELECT count(*) FROM auth_api_keys k WHERE k.user_id=u.id AND k.expires_at>now()),u.manage_access`

func scanService(row pgx.Row) (ServiceAccount, error) {
	var s ServiceAccount
	err := row.Scan(&s.ID, &s.Name, &s.Purpose, &s.Role, &s.RoleSource, &s.Status, &s.OwnerID, &s.Owner, &s.ExpiresAt, &s.LastUsed, &s.CreatedAt, &s.Keys, &s.ManageAccess)
	return s, err
}

func (m *Module) serviceAccount(ctx context.Context, q querier, id string) (ServiceAccount, error) {
	return scanService(q.QueryRow(ctx, `SELECT `+serviceColumns+` FROM users u LEFT JOIN users o ON o.id=u.owner_id WHERE u.id::text=$1 AND u.kind='service'`, id))
}

func (m *Module) listServiceAccounts(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	rows, err := m.DB.Query(r.Context(), `SELECT `+serviceColumns+` FROM users u LEFT JOIN users o ON o.id=u.owner_id WHERE u.kind='service' ORDER BY lower(u.username)`)
	if err != nil {
		platform.Error(w, 500, "Could not load service accounts")
		return
	}
	defer rows.Close()
	out := []ServiceAccount{}
	for rows.Next() {
		s, err := scanService(rows)
		if err != nil {
			platform.Error(w, 500, "Could not read service accounts")
			return
		}
		out = append(out, s)
	}
	platform.JSON(w, 200, out)
}

func (in *ServiceAccountInput) validate(create bool) error {
	in.Name, in.Purpose = strings.TrimSpace(in.Name), strings.TrimSpace(in.Purpose)
	if in.Status == "" {
		in.Status = "active"
	}
	switch {
	case create && (len(in.Name) < 3 || len(in.Name) > 64 || strings.ContainsAny(in.Name, " \r\n\t")):
		return errors.New("Use a name of 3–64 characters without spaces")
	case utf8.RuneCountInString(in.Purpose) < 5 || utf8.RuneCountInString(in.Purpose) > 500:
		return errors.New("Say what it is for (5–500 characters)")
	case roleRank(in.Role) == 0:
		return errors.New("Choose viewer, operator or admin")
	case !uuidText.MatchString(in.OwnerID):
		return errors.New("Name the person accountable for it")
	case in.ExpiresAt != nil && !in.ExpiresAt.After(time.Now()):
		return errors.New("Choose an expiry in the future")
	case in.Status != "active" && in.Status != "suspended":
		return errors.New("Status is active or suspended")
	}
	return nil
}

func (m *Module) saveServiceAccount(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") || !m.recent(w, r) {
		return
	}
	var in ServiceAccountInput
	if !platform.Decode(w, r, &in) {
		return
	}
	id := r.PathValue("id")
	if err := in.validate(id == ""); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	ctx := r.Context()
	var ownerOK bool
	_ = m.DB.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM users WHERE id::text=$1 AND kind='person' AND status='active')`, in.OwnerID).Scan(&ownerOK)
	if !ownerOK {
		platform.Error(w, 400, "The owner must be an active person, not a service account")
		return
	}
	if id != "" {
		old, err := m.serviceAccount(ctx, m.DB, id)
		if err != nil {
			platform.Error(w, 404, "Service account not found")
			return
		}
		if !m.guardAccessManager(w, r, old.ManageAccess) {
			return
		}
	}
	if !m.guardAccessManager(w, r, in.ManageAccess) {
		return
	}
	if !m.guardAdministrators(w, r, id, in.Role == "admin") {
		return
	}
	if err := m.accountWithin(ctx, r, id, in.Role); err != nil {
		platform.Error(w, 403, err.Error())
		return
	}
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		platform.Error(w, 500, "Could not save the service account")
		return
	}
	defer tx.Rollback(ctx)
	action := "iam.service.update"
	var before any
	if id == "" {
		id, action = platform.ID(), "iam.service.create"
		_, err = tx.Exec(ctx, `INSERT INTO users(id,username,password_hash,role,status,kind,purpose,owner_id,expires_at,role_source,status_reason,manage_access) VALUES($1,$2,'',$3,$4,'service',$5,$6,$7,'manual','',$8)`,
			id, in.Name, in.Role, in.Status, in.Purpose, in.OwnerID, in.ExpiresAt, in.ManageAccess)
		if err != nil {
			platform.Error(w, 409, "That name is taken")
			return
		}
	} else {
		var old ServiceAccount
		old, err = m.serviceAccount(ctx, tx, id)
		if err == nil {
			before = old
			// Suspending, reactivating or changing the role ends anything
			// issued under the old access.
			bump := old.Status != in.Status || old.Role != in.Role
			_, err = tx.Exec(ctx, `UPDATE users SET purpose=$2,role=$3,role_source='manual',status=$4,owner_id=$5,expires_at=$6,status_changed_at=CASE WHEN status<>$4 THEN now() ELSE status_changed_at END,
 privilege_epoch=privilege_epoch+CASE WHEN $7 THEN 1 ELSE 0 END,manage_access=$8 WHERE id::text=$1`, id, in.Purpose, in.Role, in.Status, in.OwnerID, in.ExpiresAt, bump, in.ManageAccess)
		}
		if err == nil {
			err = capKeys(ctx, tx, id, in.Role)
		}
		if err == nil && roleRank(in.Role) > roleRank(old.Role) {
			err = pinIssuerRules(ctx, tx, id, old.Role)
		}
	}
	var after ServiceAccount
	if err == nil {
		after, err = m.serviceAccount(ctx, tx, id)
	}
	if err == nil {
		err = platform.AuditTx(ctx, tx, r, action, id, "success", before, after)
	}
	if err != nil || tx.Commit(ctx) != nil {
		platform.Error(w, 500, "Could not save the service account")
		return
	}
	platform.JSON(w, 200, after)
}

// pinIssuerRules caps the trusted-issuer rules that map to a service
// account without a role cap at role, before the account is raised: a rule
// saved for a lesser account must not start handing out the new role.
func pinIssuerRules(ctx context.Context, tx pgx.Tx, accountID, role string) error {
	rows, err := tx.Query(ctx, `SELECT id::text,rules FROM auth_jwt_issuers FOR UPDATE`)
	if err != nil {
		return err
	}
	type issuer struct {
		id    string
		rules []JWTRule
	}
	changed := []issuer{}
	for rows.Next() {
		var i issuer
		var raw []byte
		if err = rows.Scan(&i.id, &raw); err != nil {
			rows.Close()
			return err
		}
		if json.Unmarshal(raw, &i.rules) != nil {
			continue
		}
		pinned := false
		for n := range i.rules {
			if i.rules[n].ServiceAccountID == accountID && i.rules[n].Role == "" {
				i.rules[n].Role, pinned = role, true
			}
		}
		if pinned {
			changed = append(changed, i)
		}
	}
	rows.Close()
	if err = rows.Err(); err != nil {
		return err
	}
	for _, i := range changed {
		raw, _ := json.Marshal(i.rules)
		if _, err = tx.Exec(ctx, `UPDATE auth_jwt_issuers SET rules=$2,version=version+1 WHERE id::text=$1`, i.id, raw); err != nil {
			return err
		}
	}
	return nil
}

func (m *Module) serviceKeys(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	if _, err := m.serviceAccount(r.Context(), m.DB, r.PathValue("id")); err != nil {
		platform.Error(w, 404, "Service account not found")
		return
	}
	rows, err := m.DB.Query(r.Context(), `SELECT id,name,role,expires_at,last_used,created_at,created_by,source,rotated_from::text FROM auth_api_keys WHERE user_id::text=$1 AND expires_at>now()-interval '30 days' ORDER BY created_at DESC`, r.PathValue("id"))
	if err != nil {
		platform.Error(w, 500, "Could not load keys")
		return
	}
	defer rows.Close()
	out := []ServiceKey{}
	for rows.Next() {
		var k ServiceKey
		if rows.Scan(&k.ID, &k.Name, &k.Role, &k.ExpiresAt, &k.LastUsed, &k.CreatedAt, &k.CreatedBy, &k.Source, &k.RotatedFrom) == nil {
			out = append(out, k)
		}
	}
	platform.JSON(w, 200, out)
}

// keyAssurance is the assurance a key made from this request carries: the
// session's, so a weak session cannot mint a key around the factor
// policy.
func (m *Module) keyAssurance(w http.ResponseWriter, r *http.Request, role string) (string, bool) {
	var amr []string
	_ = m.DB.QueryRow(r.Context(), `SELECT amr FROM sessions WHERE token_hash=$1`, digest(cookieValue(r, "wmi_session"))).Scan(&amr)
	assurance, need := Assurance(amr), m.securityPolicy(r.Context()).required(role)
	if assuranceRank[assurance] < assuranceRank[need] {
		platform.JSON(w, 403, map[string]any{"error": "Keys with this role need a session confirmed with " + map[string]string{"mfa": "a second factor", "phishing-resistant": "a passkey"}[need], "assurance": need, "stepUp": true, "operation": ""})
		return "", false
	}
	return assurance, true
}

func (m *Module) createServiceKey(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") || !m.recent(w, r) {
		return
	}
	var in ServiceKeyInput
	if !platform.Decode(w, r, &in) {
		return
	}
	ctx := r.Context()
	s, err := m.serviceAccount(ctx, m.DB, r.PathValue("id"))
	if err != nil {
		platform.Error(w, 404, "Service account not found")
		return
	}
	// A key acts as the account: minting one for an administrator account
	// is changing an administrator.
	if !m.guardAdministrators(w, r, s.ID, false) || !m.guardAccessManager(w, r, s.ManageAccess) {
		return
	}
	if err = m.accountWithin(ctx, r, s.ID, s.Role); err != nil {
		platform.Error(w, 403, err.Error())
		return
	}
	in.Name = strings.TrimSpace(in.Name)
	if in.Role == "" {
		in.Role = s.Role
	}
	if len(in.Name) < 1 || len(in.Name) > 80 || in.Days < 1 || in.Days > 365 || roleRank(in.Role) == 0 || roleRank(in.Role) > roleRank(s.Role) {
		platform.Error(w, 400, "Use a name, an expiry of 1–365 days and a role no higher than the account's")
		return
	}
	assurance, ok := m.keyAssurance(w, r, in.Role)
	if !ok {
		return
	}
	expires := time.Now().Add(time.Duration(in.Days) * 24 * time.Hour)
	if s.ExpiresAt != nil && s.ExpiresAt.Before(expires) {
		expires = *s.ExpiresAt
	}
	out, err := m.issueKey(ctx, r, s.ID, in.Name, in.Role, assurance, "", expires, nil)
	if err != nil {
		platform.Error(w, 500, "Could not create the key")
		return
	}
	platform.JSON(w, 201, out)
}

// issueKey stores a new key and audits it.
func (m *Module) issueKey(ctx context.Context, r *http.Request, userID, name, role, assurance, source string, expires time.Time, rotated *string) (NewServiceKey, error) {
	token := "wmi_" + randomToken()
	id := platform.ID()
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		return NewServiceKey{}, err
	}
	defer tx.Rollback(ctx)
	creator := "federation"
	if r != nil {
		creator = platform.CurrentUser(r).Username
	}
	if _, err = tx.Exec(ctx, `INSERT INTO auth_api_keys(id,user_id,name,digest,role,expires_at,assurance,created_by,source,rotated_from) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)`,
		id, userID, name, digest(token), role, expires, assurance, creator, source, rotated); err != nil {
		return NewServiceKey{}, err
	}
	entry := platform.AuditEntry{Actor: creator, Action: "iam.service.key.create", Resource: userID, Outcome: "success", Details: map[string]any{"key": id, "name": name, "role": role, "expiresAt": expires, "source": source}}
	if r != nil {
		entry = platform.Entry(r, "iam.service.key.create", userID, "success", entry.Details)
	}
	if err = platform.WriteAudit(ctx, tx, entry); err != nil {
		return NewServiceKey{}, err
	}
	return NewServiceKey{ID: id, Key: token, ExpiresAt: expires}, tx.Commit(ctx)
}

// rotateServiceKey replaces a key with a new one of the same name and
// role; the old one keeps working for the overlap, at most a week.
func (m *Module) rotateServiceKey(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") || !m.recent(w, r) {
		return
	}
	var in RotationInput
	if !platform.Decode(w, r, &in) {
		return
	}
	if in.OverlapHours < 0 || in.OverlapHours > 168 {
		platform.Error(w, 400, "Overlap is 0–168 hours")
		return
	}
	ctx := r.Context()
	s, err := m.serviceAccount(ctx, m.DB, r.PathValue("id"))
	if err != nil {
		platform.Error(w, 404, "Service account not found")
		return
	}
	if !m.guardAdministrators(w, r, s.ID, false) || !m.guardAccessManager(w, r, s.ManageAccess) {
		return
	}
	if err = m.accountWithin(ctx, r, s.ID, s.Role); err != nil {
		platform.Error(w, 403, err.Error())
		return
	}
	var name, role string
	var expires time.Time
	if err = m.DB.QueryRow(ctx, `SELECT name,role,expires_at FROM auth_api_keys WHERE id::text=$1 AND user_id::text=$2 AND expires_at>now()`, r.PathValue("key"), s.ID).Scan(&name, &role, &expires); err != nil {
		platform.Error(w, 404, "Key not found or expired")
		return
	}
	assurance, ok := m.keyAssurance(w, r, role)
	if !ok {
		return
	}
	// The new key lasts as long as the old one was meant to, at least a
	// day.
	next := expires
	if time.Until(next) < 24*time.Hour {
		next = time.Now().Add(24 * time.Hour)
	}
	if s.ExpiresAt != nil && s.ExpiresAt.Before(next) {
		next = *s.ExpiresAt
	}
	old := r.PathValue("key")
	out, err := m.issueKey(ctx, r, s.ID, name, role, assurance, "", next, &old)
	if err != nil {
		platform.Error(w, 500, "Could not rotate the key")
		return
	}
	until := time.Now().Add(time.Duration(in.OverlapHours) * time.Hour)
	if until.After(expires) {
		until = expires
	}
	if _, err = m.DB.Exec(ctx, `UPDATE auth_api_keys SET expires_at=$2 WHERE id::text=$1`, old, until); err != nil {
		platform.Error(w, 500, "Could not shorten the old key")
		return
	}
	platform.Audit(m.DB, r, "iam.service.key.rotate", s.ID, "old key "+old+" ends "+until.UTC().Format(time.RFC3339))
	out.OldExpiresAt = &until
	platform.JSON(w, 201, out)
}

func (m *Module) revokeServiceKey(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") || !m.recent(w, r) || !m.guardAdministrators(w, r, r.PathValue("id"), false) {
		return
	}
	tag, err := m.DB.Exec(r.Context(), `DELETE FROM auth_api_keys WHERE id::text=$1 AND user_id IN (SELECT id FROM users WHERE id::text=$2 AND kind='service')`, r.PathValue("key"), r.PathValue("id"))
	if err != nil || tag.RowsAffected() == 0 {
		platform.Error(w, 404, "Key not found")
		return
	}
	platform.Audit(m.DB, r, "iam.service.key.revoke", r.PathValue("id"), "key "+r.PathValue("key"))
	platform.JSON(w, 200, map[string]bool{"ok": true})
}
