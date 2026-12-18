package auth

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/go-ldap/ldap/v3"
	"github.com/jackc/pgx/v5"
	"golang.org/x/crypto/bcrypt"
	"wemanageit/internal/platform"
)

// Share Users (File Sharing F3) are accounts of kind share: people who reach
// the shares granted to them, on the File Share page (/files/) and over the
// file protocols, and nothing else. Like guests their stored role is viewer
// only because the column needs one; it never counts. A Share User session
// passes shareAllowed or is refused, whatever its role, rights or groups.
//
// They come from three places: an administrator or a File sharing manager
// creates a local one (password, a set-up link, or SSH keys only) or links a
// directory account; an invitation of kind share is accepted through a
// single sign-on provider; or a provider marked Share Users (policy
// shareUsers) turns its new sign-ins into Share Users.

const shareSchema = `
ALTER TABLE auth_invitations ADD COLUMN IF NOT EXISTS kind text NOT NULL DEFAULT 'person';
ALTER TABLE auth_password_resets ADD COLUMN IF NOT EXISTS purpose text NOT NULL DEFAULT 'reset';
`

// ShareLifetime caps a Share User's session (design §10.3).
const ShareLifetime = 12 * time.Hour

// shareExact are the main-API routes a Share User session may use besides
// /files-api/: their own account, sessions, password and second factors.
var shareExact = map[string]bool{
	"GET /api/me": true, "GET /api/me/account": true, "GET /api/me/security": true, "GET /api/me/assurance": true,
	"GET /api/me/sessions": true, "POST /api/me/password": true, "PUT /api/me/profile": true,
	"POST /api/me/totp/begin": true, "POST /api/me/totp/finish": true, "DELETE /api/me/totp": true,
	"POST /api/me/passkeys/begin": true, "POST /api/me/passkeys/finish": true, "POST /api/me/recovery": true,
	"POST /api/me/step-up": true, "POST /api/me/step-up/finish": true,
	"GET /api/me/file-access": true, "POST /api/me/file-access": true,
}

// shareAllowed reports whether a Share User may make this request.
func shareAllowed(r *http.Request) bool {
	p := r.URL.Path
	if strings.HasPrefix(p, "/files-api/") {
		return true
	}
	if shareExact[r.Method+" "+p] {
		return true
	}
	switch r.Method {
	case http.MethodDelete:
		return strings.HasPrefix(p, "/api/me/sessions/") || strings.HasPrefix(p, "/api/me/passkeys/")
	case http.MethodPost:
		return strings.HasPrefix(p, "/api/me/file-access/") && strings.HasSuffix(p, "/revoke")
	}
	return false
}

// ShareAccount is a Share User to create.
type ShareAccount struct {
	Username    string
	DisplayName string
	Email       string
	// Password is set now; empty leaves the account without one (a set-up
	// link or SSH keys only).
	Password  string
	ExpiresAt *time.Time
	// Directory links an LDAP or AD account found with FindDirectoryAccount.
	Directory *DirectoryAccount
}

// DirectoryAccount is one directory entry, found by its username.
type DirectoryAccount struct {
	ProviderID string `json:"providerId"`
	Provider   string `json:"provider"`
	Subject    string `json:"-"`
	Name       string `json:"name"`
	DN         string `json:"dn"`
	Disabled   bool   `json:"disabled"`
}

// ValidSharePassword says why a password cannot be a Share User's or a file
// access password, or "": the account password rule (12–72 bytes).
func ValidSharePassword(p string) string {
	if len(p) < 12 || len(p) > 72 {
		return "Use a password of 12–72 bytes"
	}
	return ""
}

// CreateShareAccount creates a Share User's account in tx and returns its ID.
// The caller checks the right to do so and writes the audit entry.
func (m *Module) CreateShareAccount(ctx context.Context, tx pgx.Tx, a ShareAccount) (string, error) {
	a.Username = strings.TrimSpace(a.Username)
	if len(a.Username) < 3 || len(a.Username) > 64 {
		return "", errors.New("Use a username of 3–64 characters")
	}
	if p := usernameProblem(a.Username); p != "" {
		return "", errors.New(p)
	}
	hash := ""
	if a.Password != "" {
		if p := ValidSharePassword(a.Password); p != "" {
			return "", errors.New(p)
		}
		b, err := bcrypt.GenerateFromPassword([]byte(a.Password), PasswordCost)
		if err != nil {
			return "", err
		}
		hash = string(b)
	}
	if a.Email != "" {
		email, err := validEmail(a.Email)
		if err != nil {
			return "", err
		}
		a.Email = email
	}
	var taken bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM users WHERE lower(username)=lower($1))`, a.Username).Scan(&taken); err != nil {
		return "", err
	}
	if taken {
		return "", errors.New("That username is taken; choose another")
	}
	id := platform.ID()
	if _, err := tx.Exec(ctx, `INSERT INTO users(id,username,password_hash,role,status,role_source,kind,display_name,email,expires_at,status_reason) VALUES($1,$2,$3,'viewer','active','default','share',$4,$5,$6,'Share User')`,
		id, a.Username, hash, truncate(strings.TrimSpace(a.DisplayName), 80), a.Email, a.ExpiresAt); err != nil {
		return "", err
	}
	if d := a.Directory; d != nil {
		var held bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM auth_identities WHERE provider_id::text=$1 AND subject=$2)`, d.ProviderID, d.Subject).Scan(&held); err != nil {
			return "", err
		}
		if held {
			return "", errors.New("That directory account already has a WeManageIt account")
		}
		if _, err := tx.Exec(ctx, `INSERT INTO auth_identities VALUES($1,$2,$3,$4)`, platform.ID(), id, d.ProviderID, d.Subject); err != nil {
			return "", err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO auth_directory_users(user_id,provider_id,subject,directory_name) VALUES($1,$2,$3,$4)`, id, d.ProviderID, d.Subject, d.Name); err != nil {
			return "", err
		}
	}
	return id, nil
}

// SetSharePassword replaces a Share User's account password and ends their
// sessions. It refuses accounts of any other kind.
func (m *Module) SetSharePassword(ctx context.Context, tx pgx.Tx, userID, password string) error {
	return setLocalPassword(ctx, tx, "share", userID, password)
}

// setLocalPassword sets a local account's password if it is of kind.
func setLocalPassword(ctx context.Context, tx pgx.Tx, kind, userID, password string) error {
	if p := ValidSharePassword(password); p != "" {
		return errors.New(p)
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(password), PasswordCost)
	if err != nil {
		return err
	}
	tag, err := tx.Exec(ctx, `UPDATE users SET password_hash=$2,auth_epoch=auth_epoch+1 WHERE id::text=$1 AND kind=$3 AND NOT EXISTS(SELECT 1 FROM auth_directory_users d WHERE d.user_id=users.id)`, userID, string(hash), kind)
	if err == nil && tag.RowsAffected() != 1 {
		err = errors.New("Only local accounts of this kind have a password here")
	}
	if err == nil {
		_, err = tx.Exec(ctx, `DELETE FROM sessions WHERE user_id::text=$1`, userID)
	}
	return err
}

// SendShareSetup mails a local Share User a single-use link, valid for 72
// hours, to choose their password. It works without a password set (unlike
// a reset). The link opens the sign-in page's reset form.
func (m *Module) SendShareSetup(ctx context.Context, userID, ip string) error {
	settings, err := m.settings(ctx)
	if err != nil {
		return err
	}
	mailer, err := m.mailServer(ctx)
	if settings.PublicURL == "" || err != nil || !mailer.Configured || m.SendMail == nil {
		return errors.New("Email is not set up: set the public URL and mail server, or set a password now")
	}
	var username, email string
	if err = m.DB.QueryRow(ctx, `SELECT username,email FROM users WHERE id::text=$1 AND kind='share' AND status='active' AND NOT EXISTS(SELECT 1 FROM auth_directory_users d WHERE d.user_id=users.id)`, userID).Scan(&username, &email); err != nil {
		return errors.New("Only active local Share Users get a set-up link")
	}
	if email == "" {
		return errors.New("Add an email address first")
	}
	token := randomToken()
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `UPDATE auth_password_resets SET used_at=now() WHERE user_id::text=$1 AND used_at IS NULL`, userID); err == nil {
		_, err = tx.Exec(ctx, `INSERT INTO auth_password_resets(digest,user_id,expires_at,ip,purpose) VALUES($1,$2,now()+interval '72 hours',$3,'setup')`, digest(token), userID, ip)
	}
	if err == nil {
		err = tx.Commit(ctx)
	}
	if err != nil {
		return err
	}
	link := strings.TrimRight(settings.PublicURL, "/") + "/?reset=" + token
	body := "You have been given access to shared files as " + username + ".\n\nTo choose your password, open this link within 72 hours. It works once:\n\n" + link +
		"\n\nAfterwards sign in at " + strings.TrimRight(settings.PublicURL, "/") + "/files/ to see your shares."
	return m.send(ctx, mailer, email, "Your file sharing account", body)
}

// ShareInvitation creates an invitation of kind share bound to a single
// sign-on provider: the account is created, as a Share User, when the person
// first signs in with it. It returns the invitation's ID and link.
func (m *Module) ShareInvitation(ctx context.Context, providerID, email, actor string, days int) (string, string, error) {
	p, _, err := m.provider(ctx, providerID)
	if err != nil || !p.Enabled || p.Kind == "ldap" || p.Kind == "ad" {
		return "", "", errors.New("Choose an enabled single sign-on provider")
	}
	if p.Policy.Provisioning == "off" {
		return "", "", errors.New(p.Name + " does not provision accounts; change its provisioning policy first")
	}
	if email != "" {
		if email, err = validEmail(email); err != nil {
			return "", "", err
		}
	}
	token := "wmiinv_" + randomToken()
	id := platform.ID()
	if _, err = m.DB.Exec(ctx, `INSERT INTO auth_invitations(id,digest,email,note,provider_id,role,created_by,expires_at,workspaces,account_days,kind) VALUES($1,$2,$3,'Share User',$4,'viewer',$5,now()+make_interval(days=>$6),'[]',0,'share')`,
		id, digest(token), email, p.ID, actor, days); err != nil {
		return "", "", err
	}
	link := ""
	if s, err := m.settings(ctx); err == nil && s.PublicURL != "" {
		link = s.PublicURL + "/?invite=" + token
	}
	return id, link, nil
}

// FindDirectoryAccount looks one account up in an LDAP or AD provider by its
// username, with the provider's search bind (no password of theirs).
func (m *Module) FindDirectoryAccount(ctx context.Context, providerID, username string) (DirectoryAccount, error) {
	username = strings.TrimSpace(username)
	if username == "" || len(username) > 256 {
		return DirectoryAccount{}, errors.New("Enter the directory username")
	}
	p, s, err := m.provider(ctx, providerID)
	if err != nil || !p.Enabled || (p.Kind != "ldap" && p.Kind != "ad") {
		return DirectoryAccount{}, errors.New("Choose an enabled LDAP or AD provider")
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	conn, closeConn, err := directoryConn(ctx, p, s)
	if err != nil {
		return DirectoryAccount{}, errors.New("The directory could not be reached")
	}
	defer closeConn()
	filter := "(&" + p.Directory.Filter + "(" + p.Directory.UserAttribute + "=" + ldap.EscapeFilter(username) + "))"
	result, err := conn.Search(ldap.NewSearchRequest(p.Directory.BaseDN, ldap.ScopeWholeSubtree, ldap.NeverDerefAliases, 2, 15, false, filter, directoryAttributes(p), nil))
	if err != nil || len(result.Entries) != 1 {
		return DirectoryAccount{}, errors.New("No single directory account has that username")
	}
	e, err := parseDirectoryEntry(p, result.Entries[0])
	if err != nil {
		return DirectoryAccount{}, err
	}
	return DirectoryAccount{ProviderID: p.ID, Provider: p.Name, Subject: e.Subject, Name: e.Name, DN: result.Entries[0].DN, Disabled: e.Disabled}, nil
}

// shareAccount creates the Share User for a new subject of a provider with
// the shareUsers policy, named from its claims.
func shareAccount(ctx context.Context, tx pgx.Tx, p Provider, claims map[string]any) (string, error) {
	id := platform.ID()
	prof := profileFromClaims(p, claims)
	name, err := newAccountName(ctx, tx, p, prof, id)
	if err != nil {
		return "", err
	}
	email, err := freeEmail(ctx, tx, prof.Email, id)
	if err != nil {
		return "", err
	}
	if _, err = tx.Exec(ctx, `INSERT INTO users(id,username,password_hash,role,status,role_source,kind,display_name,email,provisioned_by,status_reason) VALUES($1,$2,'','viewer','active','default','share',$3,$4,$5,$6)`,
		id, name, prof.DisplayName, email, p.ID, "Share User from "+p.Name); err == nil {
		err = platform.WriteAudit(ctx, tx, platform.AuditEntry{Actor: "share", Action: "user.share.create", Resource: id, Outcome: "Share User from " + p.Name, Category: "identity"})
	}
	return id, err
}

// IsShareUser reports whether an account is a Share User.
func (m *Module) IsShareUser(ctx context.Context, userID string) bool {
	var yes bool
	_ = m.DB.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM users WHERE id::text=$1 AND kind='share')`, userID).Scan(&yes)
	return yes
}
