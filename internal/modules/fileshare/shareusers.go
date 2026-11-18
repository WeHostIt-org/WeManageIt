package fileshare

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"math/big"
	"net/http"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/modules/auth"
	"wemanageit/internal/platform"
)

// Share Users (phase F3, design §9) are accounts of kind share. The account
// itself (username, email, expiry, password, sessions) lives in users and
// the auth module; share_users holds what File Sharing adds: where they sign
// in, self-service and the sponsor. Accounts a provider made (policy
// shareUsers, or a Share User invitation) have no row until an
// administrator changes them; their source is read from their identities.

// Accounts is what File Sharing needs from the auth module (auth.Module).
type Accounts interface {
	CreateShareAccount(ctx context.Context, tx pgx.Tx, a auth.ShareAccount) (string, error)
	SetSharePassword(ctx context.Context, tx pgx.Tx, userID, password string) error
	SendShareSetup(ctx context.Context, userID, ip string) error
	ShareInvitation(ctx context.Context, providerID, email, actor string, days int) (string, string, error)
	FindDirectoryAccount(ctx context.Context, providerID, username string) (auth.DirectoryAccount, error)
	// MailUser emails an account (link notifications).
	MailUser(ctx context.Context, userID, subject, body string) error
}

// ShareUser is a Share User as File Sharing → Share Users lists them.
type ShareUser struct {
	ID          string `json:"id"`
	Username    string `json:"username"`
	DisplayName string `json:"displayName"`
	Email       string `json:"email"`
	// Source is local, ldap or sso; ProviderID and Provider name the
	// directory or single sign-on provider.
	Source        string     `json:"source"`
	ProviderID    string     `json:"providerId"`
	Provider      string     `json:"provider"`
	DirectoryName string     `json:"directoryName"`
	State         string     `json:"state"`
	StatusReason  string     `json:"statusReason"`
	ExpiresAt     *time.Time `json:"expiresAt"`
	SelfService   bool       `json:"selfService"`
	Sponsor       string     `json:"sponsor"`
	Note          string     `json:"note"`
	HasPassword   bool       `json:"hasPassword"`
	TwoFactor     bool       `json:"twoFactor"`
	// FileAccessPassword and SSHKeys count their active secrets.
	FileAccessPassword bool       `json:"fileAccessPassword"`
	SSHKeys            int        `json:"sshKeys"`
	Shares             []string   `json:"shares"`
	LastUsed           *time.Time `json:"lastUsed"`
	LastProtocol       string     `json:"lastProtocol"`
	CreatedAt          time.Time  `json:"createdAt"`
}

const shareUserColumns = `u.id::text,u.username,u.display_name,u.email,
 COALESCE(su.source,CASE WHEN d.user_id IS NOT NULL THEN 'ldap' WHEN u.provisioned_by<>'' OR EXISTS(SELECT 1 FROM auth_identities i WHERE i.user_id=u.id) THEN 'sso' ELSE 'local' END),
 COALESCE(p.id::text,''),COALESCE(p.name,''),COALESCE(d.directory_name,''),
 CASE WHEN u.status='active' AND (u.expires_at IS NULL OR u.expires_at>now()) THEN 'active'
  WHEN u.expires_at IS NOT NULL AND u.expires_at<=now() THEN 'expired' WHEN u.status='pending' THEN 'pending' ELSE 'suspended' END,
 u.status_reason,u.expires_at,COALESCE(su.self_service,true),COALESCE(sp.username,''),COALESCE(su.note,''),u.password_hash<>'',
 EXISTS(SELECT 1 FROM auth_totp t WHERE t.user_id=u.id) OR EXISTS(SELECT 1 FROM auth_passkeys k WHERE k.user_id=u.id),
 EXISTS(SELECT 1 FROM file_access_secrets f WHERE f.user_id=u.id AND f.kind='password' AND f.revoked_at IS NULL AND (f.expires_at IS NULL OR f.expires_at>now())),
 (SELECT count(*) FROM file_access_secrets f WHERE f.user_id=u.id AND f.kind='ssh-key' AND f.revoked_at IS NULL AND (f.expires_at IS NULL OR f.expires_at>now())),
 ARRAY(SELECT DISTINCT sh.name FROM file_share_grants g JOIN file_shares sh ON sh.id=g.share_id AND sh.state='active'
  WHERE (g.expires_at IS NULL OR g.expires_at>now()) AND ` + "%MATCH%" + ` ORDER BY 1),
 lt.at,COALESCE(lt.protocol,''),u.created_at
 FROM users u LEFT JOIN share_users su ON su.user_id=u.id LEFT JOIN auth_directory_users d ON d.user_id=u.id
 LEFT JOIN auth_providers p ON p.id::text=COALESCE(su.provider_id::text,d.provider_id::text,NULLIF(u.provisioned_by,''),(SELECT i.provider_id::text FROM auth_identities i WHERE i.user_id=u.id LIMIT 1))
 LEFT JOIN users sp ON sp.id=su.sponsor_id
 LEFT JOIN LATERAL (SELECT t.at,t.protocol FROM file_transfers t WHERE t.user_id=u.id ORDER BY t.id DESC LIMIT 1) lt ON true
 WHERE u.kind='share' AND u.status<>'deleted'`

func shareUserQuery() string {
	return strings.Replace(shareUserColumns, "%MATCH%", principalMatch("g", "u.id::text"), 1)
}

func scanShareUser(row pgx.Row) (ShareUser, error) {
	var s ShareUser
	err := row.Scan(&s.ID, &s.Username, &s.DisplayName, &s.Email, &s.Source, &s.ProviderID, &s.Provider, &s.DirectoryName, &s.State, &s.StatusReason, &s.ExpiresAt,
		&s.SelfService, &s.Sponsor, &s.Note, &s.HasPassword, &s.TwoFactor, &s.FileAccessPassword, &s.SSHKeys, &s.Shares, &s.LastUsed, &s.LastProtocol, &s.CreatedAt)
	if s.Shares == nil {
		s.Shares = []string{}
	}
	return s, err
}

// GetShareUser reads one Share User.
func (m *Module) GetShareUser(ctx context.Context, id string) (ShareUser, error) {
	s, err := scanShareUser(m.DB.QueryRow(ctx, `SELECT `+shareUserQuery()+` AND u.id::text=$1`, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return s, notFound("Share User not found")
	}
	return s, err
}

func notFound(msg string) error { return &httpError{404, msg} }

type httpError struct {
	status int
	msg    string
}

func (e *httpError) Error() string { return e.msg }

func failUser(w http.ResponseWriter, err error) {
	var h *httpError
	if errors.As(err, &h) {
		platform.Error(w, h.status, h.msg)
		return
	}
	fail(w, err)
}

// requireManager refuses callers without File sharing management.
func (m *Module) requireManager(w http.ResponseWriter, r *http.Request) bool {
	if !m.manager(r) {
		platform.Error(w, 403, "File sharing management needed")
		return false
	}
	return true
}

func (m *Module) listShareUsers(w http.ResponseWriter, r *http.Request) {
	if !m.requireManager(w, r) {
		return
	}
	ctx := r.Context()
	m.applyPending(ctx)
	q := r.URL.Query()
	rows, err := m.DB.Query(ctx, `SELECT * FROM (SELECT `+shareUserQuery()+`) x(id,username,display_name,email,source,provider_id,provider,directory_name,state,status_reason,expires_at,self_service,sponsor,note,has_password,two_factor,fap,keys,shares,last_at,last_protocol,created_at)
 WHERE ($1='' OR username ILIKE '%'||$1||'%' OR display_name ILIKE '%'||$1||'%' OR email ILIKE '%'||$1||'%') AND ($2='' OR state=$2) AND ($3='' OR source=$3)
 ORDER BY lower(coalesce(NULLIF(display_name,''),username)) LIMIT 1000`, strings.TrimSpace(q.Get("q")), q.Get("state"), q.Get("source"))
	if err != nil {
		fail(w, err)
		return
	}
	list, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (ShareUser, error) { return scanShareUser(row) })
	if err != nil {
		fail(w, err)
		return
	}
	if list == nil {
		list = []ShareUser{}
	}
	platform.JSON(w, 200, list)
}

func (m *Module) getShareUser(w http.ResponseWriter, r *http.Request) {
	if !m.requireManager(w, r) {
		return
	}
	s, err := m.GetShareUser(r.Context(), r.PathValue("id"))
	if err != nil {
		failUser(w, err)
		return
	}
	platform.JSON(w, 200, s)
}

// ShareUserInput creates or changes a Share User.
type ShareUserInput struct {
	Source      string     `json:"source"`
	Username    string     `json:"username"`
	DisplayName string     `json:"displayName"`
	Email       string     `json:"email"`
	ExpiresAt   *time.Time `json:"expiresAt"`
	SelfService *bool      `json:"selfService"`
	Note        string     `json:"note"`
	// Password is invite (a 72-hour set-up link by email), generate (shown
	// once in the answer), set (Password given) or none (SSH keys only).
	PasswordMode string     `json:"passwordMode"`
	Password     string     `json:"password"`
	SSHKeys      []KeyInput `json:"sshKeys"`
	// ProviderID and DirectoryUsername are for ldap and sso.
	ProviderID        string `json:"providerId"`
	DirectoryUsername string `json:"directoryUsername"`
	// Grants are the first grants (Initial Access).
	Grants []InitialGrant `json:"grants"`
}

// KeyInput adds an SSH key.
type KeyInput struct {
	PublicKey string     `json:"publicKey"`
	Name      string     `json:"name"`
	ExpiresAt *time.Time `json:"expiresAt"`
}

// InitialGrant is a grant made with a new Share User.
type InitialGrant struct {
	ShareID    string   `json:"shareId"`
	Level      string   `json:"level"`
	AllowCIDRs []string `json:"allowCidrs"`
}

// ShareUserCreated is a new Share User; Password is the generated password,
// shown this once. An SSO Share User is an invitation until they first sign
// in: Invitation and Link say so, and there is no account yet.
type ShareUserCreated struct {
	User       *ShareUser `json:"user"`
	Password   string     `json:"password,omitempty"`
	Invitation string     `json:"invitation,omitempty"`
	Link       string     `json:"link,omitempty"`
	Mailed     bool       `json:"mailed"`
	Warning    string     `json:"warning,omitempty"`
}

func (m *Module) createShareUser(w http.ResponseWriter, r *http.Request) {
	if !m.requireManager(w, r) {
		return
	}
	if m.Accounts == nil {
		platform.Error(w, 503, "Accounts are unavailable")
		return
	}
	var in ShareUserInput
	if !platform.Decode(w, r, &in) {
		return
	}
	ctx := r.Context()
	actor := platform.CurrentUser(r)
	if in.ExpiresAt != nil && !in.ExpiresAt.After(time.Now()) {
		platform.Error(w, 400, "Choose an expiry in the future")
		return
	}
	if len(in.SSHKeys) > 20 || len(in.Grants) > 20 || len(in.Note) > 500 {
		platform.Error(w, 400, "Add at most 20 keys and 20 grants, and a note of up to 500 characters")
		return
	}
	for i := range in.Grants {
		g := &in.Grants[i]
		if g.Level != "read" && g.Level != "upload" && g.Level != "write" {
			platform.Error(w, 400, "First grants are Read, Upload Only or Read And Write; add Manage on the share")
			return
		}
		cidrs, err := cleanCIDRs(g.AllowCIDRs)
		if err != nil {
			platform.Error(w, 400, err.Error())
			return
		}
		g.AllowCIDRs = cidrs
		if s, err := m.Get(ctx, g.ShareID); err != nil || s.State != "active" {
			platform.Error(w, 400, "Choose an active share for each grant")
			return
		} else if g.Level != "read" && !s.Writable {
			platform.Error(w, 400, "Only Read can be granted on "+s.Name+" now: "+s.WritesUnavailable)
			return
		}
	}
	selfService := in.SelfService == nil || *in.SelfService
	switch in.Source {
	case "sso":
		m.inviteSSO(w, r, in, selfService)
		return
	case "local", "ldap":
	default:
		platform.Error(w, 400, "Choose local, ldap or sso")
		return
	}
	account := auth.ShareAccount{Username: in.Username, DisplayName: in.DisplayName, Email: strings.TrimSpace(in.Email), ExpiresAt: in.ExpiresAt}
	out := ShareUserCreated{}
	if in.Source == "ldap" {
		d, err := m.Accounts.FindDirectoryAccount(ctx, in.ProviderID, in.DirectoryUsername)
		if err != nil {
			platform.Error(w, 400, err.Error())
			return
		}
		if d.Disabled {
			platform.Error(w, 400, "That directory account is disabled")
			return
		}
		account.Directory = &d
		if strings.TrimSpace(account.Username) == "" {
			account.Username = in.DirectoryUsername
		}
		if account.DisplayName == "" {
			account.DisplayName = d.Name
		}
		in.PasswordMode = "none"
	} else {
		switch in.PasswordMode {
		case "set":
			account.Password = in.Password
		case "generate":
			account.Password = GeneratePassword()
			out.Password = account.Password
		case "invite":
			if account.Email == "" {
				platform.Error(w, 400, "Add an email address to send the invitation to")
				return
			}
		case "none":
			if len(in.SSHKeys) == 0 {
				platform.Error(w, 400, "Without a password, add at least one SSH key")
				return
			}
		default:
			platform.Error(w, 400, "Choose invite, generate, set or none for the password")
			return
		}
	}
	keys := make([]parsedKey, 0, len(in.SSHKeys))
	for _, k := range in.SSHKeys {
		pk, err := parseKey(k)
		if err != nil {
			platform.Error(w, 400, err.Error())
			return
		}
		keys = append(keys, pk)
	}
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		fail(w, err)
		return
	}
	defer tx.Rollback(ctx)
	id, err := m.Accounts.CreateShareAccount(ctx, tx, account)
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	var provider any
	if account.Directory != nil {
		provider = account.Directory.ProviderID
	}
	if _, err = tx.Exec(ctx, `INSERT INTO share_users(user_id,source,provider_id,self_service,sponsor_id,note,created_by) VALUES($1,$2,$3,$4,$5,$6,$5)`,
		id, in.Source, provider, selfService, actor.ID, strings.TrimSpace(in.Note)); err != nil {
		fail(w, err)
		return
	}
	for _, k := range keys {
		if err = m.insertKey(ctx, tx, id, actor.ID, k); err != nil {
			failUser(w, err)
			return
		}
	}
	for _, g := range in.Grants {
		if _, err = tx.Exec(ctx, `INSERT INTO file_share_grants(id,share_id,principal,user_id,level,allow_cidrs,created_by) VALUES($1,$2,'user',$3,$4,$5::cidr[],$6)`,
			platform.ID(), g.ShareID, id, g.Level, g.AllowCIDRs, actor.ID); err != nil {
			fail(w, err)
			return
		}
	}
	if err = platform.WriteAudit(ctx, tx, platform.AuditEntry{Actor: actor.Username, ActorID: actor.ID, Action: "fileshare.user.create", Resource: id,
		Outcome: "success: " + in.Source + ", " + strings.TrimSpace(account.Username), Address: platform.ClientIP(r), Category: "identity"}); err != nil {
		fail(w, err)
		return
	}
	if err = tx.Commit(ctx); err != nil {
		fail(w, err)
		return
	}
	m.grantsChanged()
	if in.PasswordMode == "invite" {
		if err := m.Accounts.SendShareSetup(ctx, id, platform.ClientIP(r)); err != nil {
			out.Warning = "The account was created, but the invitation was not sent: " + err.Error()
		} else {
			out.Mailed = true
		}
	}
	u, err := m.GetShareUser(ctx, id)
	if err != nil {
		fail(w, err)
		return
	}
	out.User = &u
	platform.JSON(w, 201, out)
}

// inviteSSO creates an SSO Share User: an invitation of kind share. Their
// first grants wait in file_share_pending until the account exists.
func (m *Module) inviteSSO(w http.ResponseWriter, r *http.Request, in ShareUserInput, selfService bool) {
	ctx := r.Context()
	actor := platform.CurrentUser(r)
	days := 7
	id, link, err := m.Accounts.ShareInvitation(ctx, in.ProviderID, strings.TrimSpace(in.Email), actor.Username, days)
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	pending, _ := json.Marshal(pendingUser{Grants: in.Grants, SelfService: selfService, Note: strings.TrimSpace(in.Note), ExpiresAt: in.ExpiresAt, DisplayName: in.DisplayName})
	if _, err = m.DB.Exec(ctx, `INSERT INTO file_share_pending(invitation_id,detail,created_by) VALUES($1,$2,$3)`, id, pending, actor.ID); err != nil {
		fail(w, err)
		return
	}
	platform.Audit(m.DB, r, "fileshare.user.invite", id, "sso")
	platform.JSON(w, 201, ShareUserCreated{Invitation: id, Link: link})
}

type pendingUser struct {
	Grants      []InitialGrant `json:"grants"`
	SelfService bool           `json:"selfService"`
	Note        string         `json:"note"`
	ExpiresAt   *time.Time     `json:"expiresAt"`
	DisplayName string         `json:"displayName"`
}

// applyPending turns accepted SSO Share User invitations into their
// share_users rows and first grants. It runs when Share Users are listed
// and when anyone opens the File Share page, so it is idempotent.
func (m *Module) applyPending(ctx context.Context) {
	rows, err := m.DB.Query(ctx, `SELECT p.invitation_id::text,i.accepted_by::text,p.detail,coalesce(p.created_by::text,'') FROM file_share_pending p
 JOIN auth_invitations i ON i.id=p.invitation_id JOIN users u ON u.id=i.accepted_by AND u.kind='share' WHERE p.applied_at IS NULL LIMIT 50`)
	if err != nil {
		return
	}
	type item struct {
		invitation, user, by string
		detail               pendingUser
	}
	var items []item
	for rows.Next() {
		var it item
		var raw []byte
		if rows.Scan(&it.invitation, &it.user, &raw, &it.by) == nil && json.Unmarshal(raw, &it.detail) == nil {
			items = append(items, it)
		}
	}
	rows.Close()
	for _, it := range items {
		_ = pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
			tag, err := tx.Exec(ctx, `UPDATE file_share_pending SET applied_at=now() WHERE invitation_id::text=$1 AND applied_at IS NULL`, it.invitation)
			if err != nil || tag.RowsAffected() != 1 {
				return errors.New("applied")
			}
			var by any
			if it.by != "" {
				by = it.by
			}
			if _, err = tx.Exec(ctx, `INSERT INTO share_users(user_id,source,provider_id,self_service,sponsor_id,note,created_by)
 SELECT $1,'sso',NULLIF(u.provisioned_by,'')::uuid,$2,$3,$4,$3 FROM users u WHERE u.id::text=$1 ON CONFLICT DO NOTHING`, it.user, it.detail.SelfService, by, it.detail.Note); err != nil {
				return err
			}
			if it.detail.ExpiresAt != nil {
				if _, err = tx.Exec(ctx, `UPDATE users SET expires_at=$2 WHERE id::text=$1`, it.user, it.detail.ExpiresAt); err != nil {
					return err
				}
			}
			if it.detail.DisplayName != "" {
				if _, err = tx.Exec(ctx, `UPDATE users SET display_name=$2 WHERE id::text=$1 AND display_name=''`, it.user, it.detail.DisplayName); err != nil {
					return err
				}
			}
			for _, g := range it.detail.Grants {
				if _, err = tx.Exec(ctx, `INSERT INTO file_share_grants(id,share_id,principal,user_id,level,allow_cidrs,created_by)
 SELECT $1,s.id,'user',$3,$4,$5::cidr[],$6 FROM file_shares s WHERE s.id::text=$2 AND s.state='active' ON CONFLICT DO NOTHING`, platform.ID(), g.ShareID, it.user, g.Level, g.AllowCIDRs, by); err != nil {
					return err
				}
			}
			return platform.WriteAudit(ctx, tx, platform.AuditEntry{Actor: "fileshare", Action: "fileshare.user.create", Resource: it.user, Outcome: "success: sso invitation accepted", Category: "identity"})
		})
	}
	if len(items) > 0 {
		m.grantsChanged()
	}
}

// changeShareUser changes a Share User's details.
func (m *Module) changeShareUser(w http.ResponseWriter, r *http.Request) {
	if !m.requireManager(w, r) {
		return
	}
	var in ShareUserInput
	if !platform.Decode(w, r, &in) {
		return
	}
	ctx := r.Context()
	u, err := m.GetShareUser(ctx, r.PathValue("id"))
	if err != nil {
		failUser(w, err)
		return
	}
	if len(in.Note) > 500 || len([]rune(in.DisplayName)) > 80 {
		platform.Error(w, 400, "Use a display name of up to 80 characters and a note of up to 500")
		return
	}
	email := strings.TrimSpace(in.Email)
	if email != "" && (!strings.Contains(email, "@") || len(email) > 254 || strings.ContainsAny(email, " \r\n<>")) {
		platform.Error(w, 400, "Enter a valid email address")
		return
	}
	selfService := in.SelfService == nil || *in.SelfService
	actor := platform.CurrentUser(r)
	err = pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `UPDATE users SET display_name=$2,email=$3,expires_at=$4 WHERE id::text=$1 AND kind='share'`, u.ID, strings.TrimSpace(in.DisplayName), email, in.ExpiresAt); err != nil {
			return err
		}
		var provider any
		if u.ProviderID != "" {
			provider = u.ProviderID
		}
		if _, err := tx.Exec(ctx, `INSERT INTO share_users(user_id,source,provider_id,self_service,note,sponsor_id,created_by) VALUES($1,$2,$3,$4,$5,$6,$6)
 ON CONFLICT(user_id) DO UPDATE SET self_service=EXCLUDED.self_service,note=EXCLUDED.note`, u.ID, u.Source, provider, selfService, strings.TrimSpace(in.Note), actor.ID); err != nil {
			return err
		}
		return platform.WriteAudit(ctx, tx, platform.AuditEntry{Actor: actor.Username, ActorID: actor.ID, Action: "fileshare.user.update", Resource: u.ID, Outcome: "success", Address: platform.ClientIP(r), Category: "identity"})
	})
	if err != nil {
		var pg interface{ SQLState() string }
		if errors.As(err, &pg) && pg.SQLState() == "23505" {
			platform.Error(w, 409, "Another account uses that email address")
			return
		}
		fail(w, err)
		return
	}
	u, _ = m.GetShareUser(ctx, u.ID)
	platform.JSON(w, 200, u)
}

// setShareUserState suspends or resumes a Share User. Suspending ends their
// sessions at once and their open file sessions within a minute.
func (m *Module) setShareUserState(suspend bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !m.requireManager(w, r) {
			return
		}
		ctx := r.Context()
		u, err := m.GetShareUser(ctx, r.PathValue("id"))
		if err != nil {
			failUser(w, err)
			return
		}
		actor := platform.CurrentUser(r)
		err = pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
			action := "fileshare.user.resume"
			if suspend {
				action = "fileshare.user.suspend"
				if _, err := tx.Exec(ctx, `UPDATE users SET status='suspended',status_reason='Suspended by '||$2,status_changed_at=now(),auth_epoch=auth_epoch+1 WHERE id::text=$1 AND kind='share'`, u.ID, actor.Username); err != nil {
					return err
				}
				if _, err := tx.Exec(ctx, `DELETE FROM sessions WHERE user_id::text=$1`, u.ID); err != nil {
					return err
				}
			} else {
				if u.ExpiresAt != nil && !u.ExpiresAt.After(time.Now()) {
					return &httpError{409, "This Share User has expired: change the expiry first"}
				}
				if _, err := tx.Exec(ctx, `UPDATE users SET status='active',status_reason='Share User',status_changed_at=now() WHERE id::text=$1 AND kind='share' AND status IN ('suspended','disabled')`, u.ID); err != nil {
					return err
				}
			}
			return platform.WriteAudit(ctx, tx, platform.AuditEntry{Actor: actor.Username, ActorID: actor.ID, Action: action, Resource: u.ID, Outcome: "success", Address: platform.ClientIP(r), Category: "identity"})
		})
		if err != nil {
			failUser(w, err)
			return
		}
		m.grantsChanged()
		u, _ = m.GetShareUser(ctx, u.ID)
		platform.JSON(w, 200, u)
	}
}

// inviteShareUser mails a local Share User a new set-up link.
func (m *Module) inviteShareUser(w http.ResponseWriter, r *http.Request) {
	if !m.requireManager(w, r) {
		return
	}
	u, err := m.GetShareUser(r.Context(), r.PathValue("id"))
	if err != nil {
		failUser(w, err)
		return
	}
	if u.Source != "local" {
		platform.Error(w, 409, "Only local Share Users get a set-up link")
		return
	}
	if err = m.Accounts.SendShareSetup(r.Context(), u.ID, platform.ClientIP(r)); err != nil {
		platform.Error(w, 409, err.Error())
		return
	}
	platform.Audit(m.DB, r, "fileshare.user.invite", u.ID, "success")
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

// setShareUserPassword sets or generates a local Share User's password.
func (m *Module) setShareUserPassword(w http.ResponseWriter, r *http.Request) {
	if !m.requireManager(w, r) {
		return
	}
	var in struct {
		Generate bool   `json:"generate"`
		Password string `json:"password"`
	}
	if !platform.Decode(w, r, &in) {
		return
	}
	ctx := r.Context()
	u, err := m.GetShareUser(ctx, r.PathValue("id"))
	if err != nil {
		failUser(w, err)
		return
	}
	password := in.Password
	if in.Generate {
		password = GeneratePassword()
	}
	err = pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		if err := m.Accounts.SetSharePassword(ctx, tx, u.ID, password); err != nil {
			return &httpError{400, err.Error()}
		}
		actor := platform.CurrentUser(r)
		return platform.WriteAudit(ctx, tx, platform.AuditEntry{Actor: actor.Username, ActorID: actor.ID, Action: "fileshare.user.password", Resource: u.ID, Outcome: "success", Address: platform.ClientIP(r), Category: "identity"})
	})
	if err != nil {
		failUser(w, err)
		return
	}
	out := map[string]string{}
	if in.Generate {
		out["password"] = password
	}
	platform.JSON(w, 200, out)
}

// findDirectoryAccount looks a directory account up for New Share User.
func (m *Module) findDirectoryAccount(w http.ResponseWriter, r *http.Request) {
	if !m.requireManager(w, r) {
		return
	}
	d, err := m.Accounts.FindDirectoryAccount(r.Context(), r.URL.Query().Get("provider"), r.URL.Query().Get("username"))
	if err != nil {
		platform.Error(w, 404, err.Error())
		return
	}
	platform.JSON(w, 200, d)
}

// SignInProvider is a provider a Share User can come from.
type SignInProvider struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	Kind       string `json:"kind"`
	ShareUsers bool   `json:"shareUsers"`
}

// shareProviders lists enabled providers for New Share User.
func (m *Module) shareProviders(w http.ResponseWriter, r *http.Request) {
	if !m.requireManager(w, r) {
		return
	}
	rows, err := m.DB.Query(r.Context(), `SELECT id::text,name,kind,COALESCE((policy->>'shareUsers')::boolean,false) FROM auth_providers WHERE enabled ORDER BY name`)
	if err != nil {
		fail(w, err)
		return
	}
	list, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (SignInProvider, error) {
		var p SignInProvider
		err := row.Scan(&p.ID, &p.Name, &p.Kind, &p.ShareUsers)
		return p, err
	})
	if err != nil {
		fail(w, err)
		return
	}
	if list == nil {
		list = []SignInProvider{}
	}
	platform.JSON(w, 200, list)
}

// ExpireShareUsers suspends Share Users whose expiry passed (never removes
// them) and ends their sessions.
func (m *Module) ExpireShareUsers(ctx context.Context) {
	rows, err := m.DB.Query(ctx, `UPDATE users SET status='suspended',status_reason='Expired',status_changed_at=now(),auth_epoch=auth_epoch+1
 WHERE kind='share' AND status='active' AND expires_at IS NOT NULL AND expires_at<=now() RETURNING id::text`)
	if err != nil {
		return
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil || len(ids) == 0 {
		return
	}
	_, _ = m.DB.Exec(ctx, `DELETE FROM sessions WHERE user_id::text=ANY($1)`, ids)
	for _, id := range ids {
		_ = platform.WriteAudit(ctx, m.DB, platform.AuditEntry{Actor: "fileshare", Action: "fileshare.user.expire", Resource: id, Outcome: "suspended", Category: "identity"})
	}
	m.grantsChanged()
}

// passwordAlphabet leaves out look-alike characters.
const passwordAlphabet = "abcdefghijkmnpqrstuvwxyzABCDEFGHJKLMNPQRSTUVWXYZ23456789"

// GeneratePassword makes a 24-character password in groups of four
// (about 139 bits), for people to copy once.
func GeneratePassword() string {
	var b strings.Builder
	max := big.NewInt(int64(len(passwordAlphabet)))
	for i := 0; i < 24; i++ {
		if i > 0 && i%4 == 0 {
			b.WriteByte('-')
		}
		n, err := rand.Int(rand.Reader, max)
		if err != nil {
			panic(err)
		}
		b.WriteByte(passwordAlphabet[n.Int64()])
	}
	return b.String()
}
