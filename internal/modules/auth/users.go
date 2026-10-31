package auth

import (
	"context"
	"errors"
	"golang.org/x/crypto/bcrypt"
	"net/http"
	"strings"
	"wemanageit/internal/platform"
)

func (m *Module) RegisterUsers(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/me", m.me)
	mux.HandleFunc("PUT /api/me/profile", m.setProfile)
	mux.HandleFunc("GET /api/users", m.users)
	mux.HandleFunc("POST /api/users", m.createUser)
	mux.HandleFunc("POST /api/me/password", m.password)
}
func (m *Module) users(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	rows, err := m.DB.Query(r.Context(), `SELECT u.id,u.username,u.role,u.email,COALESCE((SELECT d.directory_name FROM auth_directory_users d WHERE d.user_id=u.id),u.display_name),EXISTS(SELECT 1 FROM auth_totp t WHERE t.user_id=u.id) OR EXISTS(SELECT 1 FROM auth_passkeys p WHERE p.user_id=u.id) FROM users u ORDER BY u.username`)
	if err != nil {
		platform.Error(w, 500, "Could not load users")
		return
	}
	defer rows.Close()
	type listed struct {
		platform.User
		Email       string `json:"email"`
		DisplayName string `json:"displayName"`
		// MFA says the person has an authenticator or passkey.
		MFA bool `json:"mfa"`
	}
	out := []listed{}
	for rows.Next() {
		var u listed
		if rows.Scan(&u.ID, &u.Username, &u.Role, &u.Email, &u.DisplayName, &u.MFA) != nil {
			platform.Error(w, 500, "Could not read users")
			return
		}
		out = append(out, u)
	}
	platform.JSON(w, 200, out)
}
func (m *Module) createUser(w http.ResponseWriter, r *http.Request) {
	if !m.recent(w, r) {
		return
	}
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in struct {
		Username string `json:"username"`
		Password string `json:"password"`
		Role     string `json:"role"`
	}
	if !platform.Decode(w, r, &in) {
		return
	}
	if !validCredentials(credentials{Username: in.Username, Password: in.Password}) || (in.Role != "admin" && in.Role != "operator" && in.Role != "viewer") {
		platform.Error(w, 400, "Use a username of 3–64 characters, password of 12–72 bytes, and a valid role")
		return
	}
	if !m.guardAdministrators(w, r, "", in.Role == "admin") {
		return
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(in.Password), PasswordCost)
	if err != nil {
		platform.Error(w, 500, "Could not secure password")
		return
	}
	u := platform.User{ID: platform.ID(), Username: strings.TrimSpace(in.Username), Role: in.Role}
	_, err = m.DB.Exec(r.Context(), "INSERT INTO users(id,username,password_hash,role) VALUES($1,$2,$3,$4)", u.ID, u.Username, string(hash), u.Role)
	if err != nil {
		platform.Error(w, 409, "Could not create user. Username may already exist.")
		return
	}
	platform.Audit(m.DB, r, "user.create", u.ID, "success")
	platform.JSON(w, 201, u)
}
func (m *Module) password(w http.ResponseWriter, r *http.Request) {
	if !m.recent(w, r) {
		return
	}
	var in struct {
		Current  string `json:"current"`
		Password string `json:"password"`
	}
	if !platform.Decode(w, r, &in) {
		return
	}
	if len(in.Password) < 12 || len(in.Password) > 72 {
		platform.Error(w, 400, "Password must contain 12–72 bytes")
		return
	}
	u := platform.CurrentUser(r)
	if scimManaged(r.Context(), m.DB, u.ID) {
		platform.Error(w, 403, ErrSCIMManaged.Error())
		return
	}
	var hash string
	if err := m.DB.QueryRow(r.Context(), "SELECT password_hash FROM users WHERE id=$1", u.ID).Scan(&hash); err != nil || (hash != "" && bcrypt.CompareHashAndPassword([]byte(hash), []byte(in.Current)) != nil) {
		platform.Error(w, 403, "Current password is incorrect")
		return
	}
	b, err := bcrypt.GenerateFromPassword([]byte(in.Password), PasswordCost)
	if err != nil {
		platform.Error(w, 500, "Could not secure password")
		return
	}
	tx, err := m.factorTx(r)
	if err != nil {
		platform.Error(w, 500, "Could not update password")
		return
	}
	defer tx.Rollback(r.Context())
	if _, err = tx.Exec(r.Context(), "UPDATE users SET password_hash=$1,auth_epoch=auth_epoch+1 WHERE id=$2", string(b), u.ID); err == nil {
		_, err = tx.Exec(r.Context(), "DELETE FROM sessions WHERE user_id=$1", u.ID)
	}
	if err != nil {
		platform.Error(w, 500, "Could not update password")
		return
	}
	if err == nil {
		_, err = tx.Exec(r.Context(), `DELETE FROM auth_challenges WHERE user_id=$1`, u.ID)
	}
	if err != nil {
		platform.Error(w, 500, "Could not revoke sign-in challenges")
		return
	}
	if err = tx.Commit(r.Context()); err != nil {
		platform.Error(w, 500, "Could not update password")
		return
	}
	platform.Audit(m.DB, r, "user.password", u.ID, "success")
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

// Recent reports whether the request comes from a browser session that
// signed in within the last five minutes, answering 403 when it does not.
// Imports that create accounts use the same rule as creating a user.
func (m *Module) Recent(w http.ResponseWriter, r *http.Request) bool { return m.recent(w, r) }

// ImportUser creates a disabled account for an imported user. Its password
// is random and never shown: an administrator sets one (or links single
// sign-on) and enables the account. It returns the new account's ID.
func (m *Module) ImportUser(ctx context.Context, actor platform.User, username, role string) (string, error) {
	username = strings.TrimSpace(username)
	if len(username) < 3 || len(username) > 64 || strings.ContainsAny(username, "\r\n\x00") {
		return "", errors.New("Usernames need 3–64 characters")
	}
	if role != "admin" && role != "operator" && role != "viewer" {
		return "", errors.New("Invalid role")
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(randomToken()), PasswordCost)
	if err != nil {
		return "", err
	}
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		return "", err
	}
	defer tx.Rollback(ctx)
	id := platform.ID()
	if _, err = tx.Exec(ctx, `INSERT INTO users(id,username,password_hash,role,status) VALUES($1,$2,$3,$4,'disabled')`, id, username, string(hash), role); err != nil {
		return "", errors.New("A user with that name already exists")
	}
	if _, err = tx.Exec(ctx, `INSERT INTO audit(actor,action,resource,outcome) VALUES($1,'user.import',$2,'success')`, actor.Username, id); err != nil {
		return "", err
	}
	return id, tx.Commit(ctx)
}
