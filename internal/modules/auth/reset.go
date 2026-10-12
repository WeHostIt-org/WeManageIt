package auth

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/mail"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"golang.org/x/crypto/bcrypt"

	"wemanageit/internal/platform"
)

const resetSchema = `
ALTER TABLE users ADD COLUMN IF NOT EXISTS email text NOT NULL DEFAULT '';
CREATE UNIQUE INDEX IF NOT EXISTS users_email ON users(lower(email)) WHERE email<>'';
CREATE TABLE IF NOT EXISTS auth_mail(singleton boolean PRIMARY KEY DEFAULT true CHECK(singleton),host text NOT NULL DEFAULT '',port integer NOT NULL DEFAULT 587,
 security text NOT NULL DEFAULT 'starttls',username text NOT NULL DEFAULT '',password text NOT NULL DEFAULT '',sender text NOT NULL DEFAULT '',version integer NOT NULL DEFAULT 1);
INSERT INTO auth_mail(singleton) VALUES(true) ON CONFLICT DO NOTHING;
CREATE TABLE IF NOT EXISTS auth_password_resets(digest text PRIMARY KEY,user_id uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
 created_at timestamptz NOT NULL DEFAULT now(),expires_at timestamptz NOT NULL,used_at timestamptz,ip text NOT NULL DEFAULT '');
CREATE INDEX IF NOT EXISTS auth_password_resets_user ON auth_password_resets(user_id,created_at DESC);
`

// ResetLifetime is how long a password reset link works.
const ResetLifetime = 30 * time.Minute

// MailServer is the SMTP server Core sends account email through, such as
// password resets. Its password is write-only.
type MailServer struct {
	Host     string `json:"host"`
	Port     int    `json:"port"`
	Security string `json:"security"`
	Username string `json:"username"`
	Password string `json:"password,omitempty"`
	From     string `json:"from"`
	// HasPassword says a password is stored; Configured that mail can be
	// sent.
	HasPassword bool `json:"hasPassword"`
	Configured  bool `json:"configured"`
	Version     int  `json:"version"`
}

func (m *Module) mailServer(ctx context.Context) (MailServer, error) {
	var s MailServer
	var sealed string
	err := m.DB.QueryRow(ctx, `SELECT host,port,security,username,password,sender,version FROM auth_mail`).Scan(&s.Host, &s.Port, &s.Security, &s.Username, &sealed, &s.From, &s.Version)
	if err != nil {
		return s, err
	}
	s.HasPassword = sealed != ""
	if sealed != "" {
		if s.Password, err = m.Vault.Open(sealed); err != nil {
			return s, errors.New("Could not decrypt the mail password")
		}
	}
	s.Configured = s.Host != "" && s.From != ""
	return s, nil
}

func (m *Module) getMail(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	s, err := m.mailServer(r.Context())
	if err != nil {
		platform.Error(w, 500, err.Error())
		return
	}
	s.Password = ""
	platform.JSON(w, 200, s)
}

func (m *Module) saveMail(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") || !m.recent(w, r) {
		return
	}
	var in struct {
		MailServer
		ClearPassword bool `json:"clearPassword"`
	}
	if !platform.Decode(w, r, &in) {
		return
	}
	in.Host = strings.TrimSpace(in.Host)
	if in.Host != "" {
		if strings.ContainsAny(in.Host, " /:@") || len(in.Host) > 253 || in.Port < 1 || in.Port > 65535 || (in.Security != "starttls" && in.Security != "tls" && in.Security != "none") {
			platform.Error(w, 400, "Enter the SMTP host, a port, and starttls, tls or none")
			return
		}
		if _, err := mail.ParseAddress(in.From); err != nil {
			platform.Error(w, 400, "Enter the sender address, such as WeManageIt <noreply@example.com>")
			return
		}
	}
	sealed := ""
	if in.Password != "" {
		sealed = m.Vault.Seal(in.Password)
	}
	tag, err := m.DB.Exec(r.Context(), `UPDATE auth_mail SET host=$1,port=$2,security=$3,username=$4,password=CASE WHEN $5<>'' THEN $5 WHEN $6 THEN '' ELSE password END,sender=$7,version=version+1 WHERE version=$8`,
		in.Host, in.Port, in.Security, strings.TrimSpace(in.Username), sealed, in.ClearPassword, strings.TrimSpace(in.From), in.Version)
	if err != nil {
		platform.Error(w, 500, "Could not save the mail server")
		return
	}
	if tag.RowsAffected() == 0 {
		platform.Error(w, 409, "The mail settings changed; reload them")
		return
	}
	platform.Audit(m.DB, r, "auth.mail.save", "mail", "success")
	m.getMail(w, r)
}

// testMail sends a test message to an address.
func (m *Module) testMail(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in struct {
		To string `json:"to"`
	}
	if !platform.Decode(w, r, &in) {
		return
	}
	if _, err := mail.ParseAddress(in.To); err != nil {
		platform.Error(w, 400, "Enter an email address")
		return
	}
	s, err := m.mailServer(r.Context())
	if err == nil && !s.Configured {
		err = errors.New("Set the mail server first")
	}
	if err == nil {
		err = m.send(r.Context(), s, in.To, "WeManageIt test message", "This is a test message from WeManageIt's account email settings.")
	}
	if err != nil {
		platform.Error(w, 502, "Sending failed: "+err.Error())
		return
	}
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

func (m *Module) send(ctx context.Context, s MailServer, to, subject, body string) error {
	if m.SendMail == nil {
		return errors.New("Mail is unavailable")
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	return m.SendMail(ctx, s, to, subject, body)
}

// limitedFor allows max attempts per key within window.
func (m *Module) limitedFor(key string, max int, window time.Duration) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.attempts == nil {
		m.attempts = map[string][]time.Time{}
	}
	now := time.Now()
	kept := m.attempts[key][:0]
	for _, t := range m.attempts[key] {
		if now.Sub(t) < window {
			kept = append(kept, t)
		}
	}
	if len(kept) >= max || len(m.attempts) > 10000 {
		m.attempts[key] = kept
		return true
	}
	m.attempts[key] = append(kept, now)
	return false
}

const resetAnswer = "If an account with a local password matches, a reset link is on its way to its email address."

// requestReset emails a single-use reset link to a local account found by
// username or email. The answer is the same whether or not one matched.
func (m *Module) requestReset(w http.ResponseWriter, r *http.Request) {
	ip, _, _ := net.SplitHostPort(r.RemoteAddr)
	if m.limitedFor("reset-request:"+ip, 5, 15*time.Minute) {
		platform.Error(w, 429, "Too many reset requests. Try again in 15 minutes.")
		return
	}
	var in struct {
		Account string `json:"account"`
	}
	if !platform.Decode(w, r, &in) {
		return
	}
	ctx := r.Context()
	in.Account = strings.TrimSpace(in.Account)
	if in.Account == "" || len(in.Account) > 254 {
		platform.Error(w, 400, "Enter your username or email address")
		return
	}
	settings, err := m.settings(ctx)
	if err != nil {
		platform.Error(w, 500, "Password reset is unavailable")
		return
	}
	mailer, merr := m.mailServer(ctx)
	if settings.PublicURL == "" || merr != nil || !mailer.Configured || m.SendMail == nil {
		platform.Error(w, 503, "Password reset by email is not set up. Ask an administrator to reset your password.")
		return
	}
	var id, username, email string
	err = m.DB.QueryRow(ctx, `SELECT u.id::text,u.username,u.email FROM users u WHERE (u.username=$1 OR (u.email<>'' AND lower(u.email)=lower($1)))
 AND u.status='active' AND u.password_hash<>'' AND u.email<>'' AND NOT EXISTS(SELECT 1 FROM auth_directory_users d WHERE d.user_id=u.id)`, in.Account).Scan(&id, &username, &email)
	if err == nil {
		// At most three links an hour per account.
		var recent int
		_ = m.DB.QueryRow(ctx, `SELECT count(*) FROM auth_password_resets WHERE user_id::text=$1 AND created_at>now()-interval '1 hour'`, id).Scan(&recent)
		if recent < 3 {
			token := randomToken()
			tx, terr := m.DB.Begin(ctx)
			if terr == nil {
				defer tx.Rollback(ctx)
				// A new link replaces the account's earlier ones.
				_, terr = tx.Exec(ctx, `UPDATE auth_password_resets SET used_at=now() WHERE user_id::text=$1 AND used_at IS NULL`, id)
				if terr == nil {
					_, terr = tx.Exec(ctx, `INSERT INTO auth_password_resets(digest,user_id,expires_at,ip) VALUES($1,$2,now()+$3::interval,$4)`, digest(token), id, "30 minutes", ip)
				}
				if terr == nil {
					terr = tx.Commit(ctx)
				}
			}
			if terr == nil {
				link := strings.TrimRight(settings.PublicURL, "/") + "/?reset=" + token
				body := "Someone asked to reset the WeManageIt password of " + username + ".\n\nTo choose a new password, open this link within 30 minutes. It works once:\n\n" + link +
					"\n\nResetting signs out every session of the account. If you did not ask for this, ignore this message; your password stays the same."
				if serr := m.send(context.WithoutCancel(ctx), mailer, email, "Reset your WeManageIt password", body); serr != nil {
					platform.Audit(m.DB, r, "auth.reset.request", id, "failed")
				} else {
					platform.Audit(m.DB, r, "auth.reset.request", id, "success")
				}
			}
		}
	}
	platform.JSON(w, 202, map[string]string{"message": resetAnswer})
}

// confirmReset sets a new password with a reset link's token, once, and
// signs out every session of the account.
func (m *Module) confirmReset(w http.ResponseWriter, r *http.Request) {
	ip, _, _ := net.SplitHostPort(r.RemoteAddr)
	if m.limitedFor("reset-confirm:"+ip, 10, 15*time.Minute) {
		platform.Error(w, 429, "Too many attempts. Try again in 15 minutes.")
		return
	}
	var in struct {
		Token    string `json:"token"`
		Password string `json:"password"`
	}
	if !platform.Decode(w, r, &in) {
		return
	}
	if len(in.Password) < 12 || len(in.Password) > 72 {
		platform.Error(w, 400, "Password must contain 12–72 bytes")
		return
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(in.Password), 12)
	if err != nil {
		platform.Error(w, 500, "Could not secure password")
		return
	}
	ctx := r.Context()
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		platform.Error(w, 500, "Could not reset the password")
		return
	}
	defer tx.Rollback(ctx)
	var id string
	err = tx.QueryRow(ctx, `UPDATE auth_password_resets p SET used_at=now() FROM users u WHERE p.digest=$1 AND p.used_at IS NULL AND p.expires_at>now()
 AND u.id=p.user_id AND u.status='active' AND u.password_hash<>'' RETURNING u.id::text`, digest(in.Token)).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		platform.Audit(m.DB, r, "auth.reset.confirm", "", "failed")
		platform.Error(w, 400, "This reset link is invalid, used or expired. Ask for a new one.")
		return
	}
	if err == nil {
		_, err = tx.Exec(ctx, `UPDATE users SET password_hash=$1,auth_epoch=auth_epoch+1 WHERE id::text=$2`, string(hash), id)
	}
	if err == nil {
		_, err = tx.Exec(ctx, `DELETE FROM sessions WHERE user_id::text=$1`, id)
	}
	if err == nil {
		_, err = tx.Exec(ctx, `DELETE FROM auth_challenges WHERE user_id::text=$1`, id)
	}
	if err == nil {
		_, err = tx.Exec(ctx, `UPDATE auth_password_resets SET used_at=now() WHERE user_id::text=$1 AND used_at IS NULL`, id)
	}
	if err == nil {
		err = tx.Commit(ctx)
	}
	if err != nil {
		platform.Error(w, 500, "Could not reset the password")
		return
	}
	platform.Audit(m.DB, r, "auth.reset.confirm", id, "success")
	platform.JSON(w, 200, map[string]string{"message": "Your password is changed and every session is signed out. Sign in with the new password."})
}

// Account is the signed-in person's own account details.
type Account struct {
	Username string `json:"username"`
	// DisplayName is the name to show; NameManaged says a directory sets it.
	DisplayName string `json:"displayName"`
	NameManaged bool   `json:"nameManaged"`
	Email       string `json:"email"`
	Role        string `json:"role"`
	// Local says the account signs in with a password WeManageIt keeps,
	// which a reset email can replace.
	Local bool `json:"local"`
}

func (m *Module) account(w http.ResponseWriter, r *http.Request) {
	u := platform.CurrentUser(r)
	var a Account
	if err := m.DB.QueryRow(r.Context(), `SELECT u.username,u.email,u.role,u.password_hash<>'' AND NOT EXISTS(SELECT 1 FROM auth_directory_users d WHERE d.user_id=u.id) FROM users u WHERE u.id::text=$1`, u.ID).
		Scan(&a.Username, &a.Email, &a.Role, &a.Local); err != nil {
		platform.Error(w, 404, "Account not found")
		return
	}
	a.DisplayName, a.NameManaged = m.displayName(r, u.ID)
	platform.JSON(w, 200, a)
}

func validEmail(email string) (string, error) {
	email = strings.TrimSpace(email)
	if email == "" {
		return "", nil
	}
	a, err := mail.ParseAddress(email)
	if err != nil || a.Address != email || len(email) > 254 {
		return "", errors.New("Enter an email address, such as you@example.com")
	}
	return email, nil
}

// setEmail changes the signed-in person's email, after a recent sign-in
// and with their current password.
func (m *Module) setEmail(w http.ResponseWriter, r *http.Request) {
	if !m.recent(w, r) {
		return
	}
	var in struct {
		Email   string `json:"email"`
		Current string `json:"current"`
	}
	if !platform.Decode(w, r, &in) {
		return
	}
	email, err := validEmail(in.Email)
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	u := platform.CurrentUser(r)
	var hash string
	if err := m.DB.QueryRow(r.Context(), "SELECT password_hash FROM users WHERE id=$1", u.ID).Scan(&hash); err != nil || (hash != "" && bcrypt.CompareHashAndPassword([]byte(hash), []byte(in.Current)) != nil) {
		platform.Error(w, 403, "Current password is incorrect")
		return
	}
	m.storeEmail(w, r, u.ID, email, "user.email")
}

// setUserEmail lets an administrator set anyone's email.
func (m *Module) setUserEmail(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") || !m.recent(w, r) {
		return
	}
	var in struct {
		Email string `json:"email"`
	}
	if !platform.Decode(w, r, &in) {
		return
	}
	email, err := validEmail(in.Email)
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	m.storeEmail(w, r, r.PathValue("id"), email, "user.email.admin")
}

func (m *Module) storeEmail(w http.ResponseWriter, r *http.Request, id, email, action string) {
	tag, err := m.DB.Exec(r.Context(), `UPDATE users SET email=$2 WHERE id::text=$1`, id, email)
	if err != nil {
		platform.Error(w, 409, "Another account uses this email address")
		return
	}
	if tag.RowsAffected() == 0 {
		platform.Error(w, 404, "User not found")
		return
	}
	// A changed address voids reset links sent to the old one.
	_, _ = m.DB.Exec(r.Context(), `UPDATE auth_password_resets SET used_at=now() WHERE user_id::text=$1 AND used_at IS NULL`, id)
	platform.Audit(m.DB, r, action, id, "success")
	platform.JSON(w, 200, map[string]string{"email": email})
}
