package auth

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"github.com/jackc/pgx/v5"
	"wemanageit/internal/platform"
)

// Customers (Work WK6) are accounts of kind customer: people who use the
// service desk portal (/support/) and their own account, and nothing else.
// Like Share Users their stored role is viewer only because the column needs
// one; it never counts. A customer session passes customerAllowed or is
// refused, whatever its role, rights or groups.
//
// They come from three places: a project administrator creates a local one
// (with a password or a set-up link); an invitation of kind customer is
// accepted through a single sign-on provider; or a provider marked Customers
// (policy customers) turns its new sign-ins into customers.

// customerExact are the main-API routes a customer session may use besides
// /portal-api/: their own account, sessions, password and second factors.
var customerExact = map[string]bool{
	"GET /api/me": true, "GET /api/me/account": true, "GET /api/me/security": true, "GET /api/me/assurance": true,
	"GET /api/me/sessions": true, "POST /api/me/password": true, "PUT /api/me/profile": true,
	"POST /api/me/totp/begin": true, "POST /api/me/totp/finish": true, "DELETE /api/me/totp": true,
	"POST /api/me/passkeys/begin": true, "POST /api/me/passkeys/finish": true, "POST /api/me/recovery": true,
	"POST /api/me/step-up": true, "POST /api/me/step-up/finish": true,
	"GET /api/me/notification-preferences": true, "PUT /api/me/notification-preferences": true,
}

// customerAllowed reports whether a customer may make this request.
func customerAllowed(r *http.Request) bool {
	p := r.URL.Path
	if strings.HasPrefix(p, "/portal-api/") {
		return true
	}
	if customerExact[r.Method+" "+p] {
		return true
	}
	if r.Method == http.MethodDelete {
		return strings.HasPrefix(p, "/api/me/sessions/") || strings.HasPrefix(p, "/api/me/passkeys/")
	}
	return false
}

// limitedKind says whether an account kind is confined to its own surface
// (guests to apps, Share Users to files, customers to the portal): its
// role, rights and groups never count.
func limitedKind(kind string) bool {
	return kind == "guest" || kind == "share" || kind == "customer"
}

// CreateCustomerAccount creates a customer's account in tx and returns its
// ID. The caller checks the right to do so and writes the audit entry.
func (m *Module) CreateCustomerAccount(ctx context.Context, tx pgx.Tx, a ShareAccount) (string, error) {
	a.Directory = nil
	id, err := m.CreateShareAccount(ctx, tx, a)
	if err != nil {
		return "", err
	}
	_, err = tx.Exec(ctx, `UPDATE users SET kind='customer',status_reason='Customer' WHERE id=$1`, id)
	return id, err
}

// SetCustomerPassword replaces a local customer's password and ends their
// sessions. It refuses accounts of any other kind.
func (m *Module) SetCustomerPassword(ctx context.Context, tx pgx.Tx, userID, password string) error {
	return setLocalPassword(ctx, tx, "customer", userID, password)
}

// SendCustomerSetup mails a local customer a single-use link, valid for 72
// hours, to choose their password; afterwards they sign in at /support/.
func (m *Module) SendCustomerSetup(ctx context.Context, userID, ip, portalName string) error {
	settings, err := m.settings(ctx)
	if err != nil {
		return err
	}
	mailer, err := m.mailServer(ctx)
	if settings.PublicURL == "" || err != nil || !mailer.Configured || m.SendMail == nil {
		return errors.New("Email is not set up: set the public URL and mail server, or set a password now")
	}
	var username, email string
	if err = m.DB.QueryRow(ctx, `SELECT username,email FROM users WHERE id::text=$1 AND kind='customer' AND status='active' AND NOT EXISTS(SELECT 1 FROM auth_directory_users d WHERE d.user_id=users.id)`, userID).Scan(&username, &email); err != nil {
		return errors.New("Only active local customers get a set-up link")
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
	base := strings.TrimRight(settings.PublicURL, "/")
	if portalName == "" {
		portalName = "the support portal"
	}
	body := "You have an account on " + portalName + " as " + username + ".\n\nTo choose your password, open this link within 72 hours. It works once:\n\n" + base + "/?reset=" + token +
		"\n\nAfterwards sign in at " + base + "/support/ to see your requests."
	return m.send(ctx, mailer, email, "Your support account", body)
}

// CustomerInvitation creates an invitation of kind customer bound to a
// single sign-on provider: the account is created, as a customer, when the
// person first signs in with it. It returns the invitation's ID and link.
func (m *Module) CustomerInvitation(ctx context.Context, providerID, email, actor string, days int) (string, string, error) {
	id, link, err := m.ShareInvitation(ctx, providerID, email, actor, days)
	if err != nil {
		return "", "", err
	}
	_, err = m.DB.Exec(ctx, `UPDATE auth_invitations SET kind='customer',note='Customer' WHERE id::text=$1`, id)
	return id, link, err
}

// customerAccount creates the customer for a new subject of a provider with
// the customers policy, named from its claims.
func customerAccount(ctx context.Context, tx pgx.Tx, p Provider, claims map[string]any) (string, error) {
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
	if _, err = tx.Exec(ctx, `INSERT INTO users(id,username,password_hash,role,status,role_source,kind,display_name,email,provisioned_by,status_reason) VALUES($1,$2,'','viewer','active','default','customer',$3,$4,$5,$6)`,
		id, name, prof.DisplayName, email, p.ID, "Customer from "+p.Name); err == nil {
		err = platform.WriteAudit(ctx, tx, platform.AuditEntry{Actor: "customer", Action: "user.customer.create", Resource: id, Outcome: "Customer from " + p.Name, Category: "identity"})
	}
	return id, err
}

// IsCustomer reports whether an account is a customer.
func (m *Module) IsCustomer(ctx context.Context, userID string) bool {
	return m.isKind(ctx, userID, "customer")
}

func (m *Module) isKind(ctx context.Context, userID, kind string) bool {
	var yes bool
	_ = m.DB.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM users WHERE id::text=$1 AND kind=$2)`, userID, kind).Scan(&yes)
	return yes
}
