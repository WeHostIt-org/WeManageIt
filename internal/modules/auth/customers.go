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
// They come from two places: an instance administrator creates a local one
// (with a password or a set-up link, which they may send again), or a
// provider marked Customers (policy customers) turns its new sign-ins into
// customers, as far as the instance's sign-up mode and the provider's
// provisioning allow; those wait for approval unless the provider turned
// approval off.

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
	if staffNameTaken(ctx, tx, a.DisplayName) || staffNameTaken(ctx, tx, a.Username) {
		return "", errors.New("Choose another name: a member of staff goes by this one")
	}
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

// customerAccount creates the customer for a new subject of a provider with
// the customers policy, named from its claims; pending says they wait for
// an administrator's approval before they may sign in.
func customerAccount(ctx context.Context, tx pgx.Tx, p Provider, claims map[string]any, pending bool) (string, error) {
	status := "active"
	if pending {
		status = "pending"
	}
	id := platform.ID()
	prof := profileFromClaims(p, claims)
	name, err := newAccountName(ctx, tx, p, prof, id)
	if err != nil {
		return "", err
	}
	// A customer never looks like a member of staff: a name staff go by is
	// dropped (staff then see their username, marked Customer).
	if staffNameTaken(ctx, tx, prof.DisplayName) {
		prof.DisplayName = ""
	}
	email, err := freeEmail(ctx, tx, prof.Email, id)
	if err != nil {
		return "", err
	}
	if _, err = tx.Exec(ctx, `INSERT INTO users(id,username,password_hash,role,status,role_source,kind,display_name,email,provisioned_by,status_reason) VALUES($1,$2,'','viewer',$7,'default','customer',$3,$4,$5,$6)`,
		id, name, prof.DisplayName, email, p.ID, "Customer from "+p.Name, status); err == nil {
		err = platform.WriteAudit(ctx, tx, platform.AuditEntry{Actor: "customer", Action: "user.customer.create", Resource: id, Outcome: "Customer from " + p.Name, Category: "identity"})
	}
	return id, err
}

// rowQuerier is a pool or a transaction.
type rowQuerier interface {
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// staffNameTaken says whether a member of staff (any account that is not a
// customer, guest or Share User) goes by this display name or username,
// ignoring case, so a customer cannot pass for them.
func staffNameTaken(ctx context.Context, q rowQuerier, name string) bool {
	name = strings.TrimSpace(name)
	if name == "" {
		return false
	}
	taken := true
	_ = q.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM users WHERE kind NOT IN ('customer','guest','share') AND (lower(username)=lower($1) OR lower(display_name)=lower($1)))`, name).Scan(&taken)
	return taken
}

// isCustomer reports whether an account is a customer.
func (m *Module) isCustomer(ctx context.Context, userID string) bool {
	var yes bool
	_ = m.DB.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM users WHERE id::text=$1 AND kind='customer')`, userID).Scan(&yes)
	return yes
}
