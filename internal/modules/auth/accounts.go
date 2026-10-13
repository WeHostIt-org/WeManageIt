package auth

import (
	"golang.org/x/crypto/bcrypt"
	"net"
	"net/http"
	"strings"
	"time"
	"wemanageit/internal/platform"
)

func (m *Module) registerUser(w http.ResponseWriter, r *http.Request) {
	ip, _, _ := net.SplitHostPort(r.RemoteAddr)
	if m.limited(ip) {
		platform.Error(w, 429, "Too many attempts; try again later")
		return
	}
	var in credentials
	if !platform.Decode(w, r, &in) {
		return
	}
	if !validCredentials(in) {
		platform.Error(w, 400, "Use a username of 3–64 characters and password of 12–72 bytes")
		return
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(in.Password), 12)
	if err != nil {
		platform.Error(w, 500, "Registration failed")
		return
	}
	// Serialize with first-run setup and registration policy changes.
	tx, err := m.DB.Begin(r.Context())
	if err != nil {
		platform.Error(w, 500, "Registration unavailable")
		return
	}
	defer tx.Rollback(r.Context())
	var registration, approval bool
	if err = tx.QueryRow(r.Context(), `SELECT registration,approval FROM auth_settings FOR SHARE`).Scan(&registration, &approval); err != nil || !registration {
		platform.Error(w, 403, "Registration is disabled")
		return
	}
	var exists bool
	if err = tx.QueryRow(r.Context(), `SELECT EXISTS(SELECT 1 FROM users WHERE role='admin')`).Scan(&exists); err != nil || !exists {
		platform.Error(w, 403, "Workspace setup is required")
		return
	}
	status := "active"
	if approval {
		status = "pending"
	}
	if _, err = tx.Exec(r.Context(), `INSERT INTO users(id,username,password_hash,role,status,role_source) VALUES($1,$2,$3,'viewer',$4,'default')`, platform.ID(), strings.TrimSpace(in.Username), string(hash), status); err != nil {
		platform.Error(w, 409, "Registration could not be completed; try another username")
		return
	}
	if err = tx.Commit(r.Context()); err != nil {
		platform.Error(w, 500, "Registration failed")
		return
	}
	platform.Audit(m.DB, r, "auth.register", "local", status)
	platform.JSON(w, 201, map[string]any{"pending": approval, "message": "Account created"})
}
func (m *Module) authUsers(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	rows, err := m.DB.Query(r.Context(), `SELECT id,username,role,status FROM users ORDER BY username`)
	if err != nil {
		platform.Error(w, 500, "Could not load users")
		return
	}
	defer rows.Close()
	out := []map[string]string{}
	for rows.Next() {
		var id, name, role, status string
		if rows.Scan(&id, &name, &role, &status) != nil {
			platform.Error(w, 500, "Could not read users")
			return
		}
		out = append(out, map[string]string{"id": id, "username": name, "role": role, "status": status})
	}
	if rows.Err() != nil {
		platform.Error(w, 500, "Could not load users")
		return
	}
	platform.JSON(w, 200, out)
}
func (m *Module) userStatus(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") || !m.recent(w, r) {
		return
	}
	var in struct {
		Status string `json:"status"`
	}
	if !platform.Decode(w, r, &in) {
		return
	}
	if in.Status != "active" && in.Status != "disabled" {
		platform.Error(w, 400, "Choose active or disabled")
		return
	}
	id := r.PathValue("id")
	if id == platform.CurrentUser(r).ID && in.Status != "active" {
		platform.Error(w, 409, "You cannot disable your own account")
		return
	}
	tx, err := m.DB.Begin(r.Context())
	if err != nil {
		platform.Error(w, 500, "Could not update user")
		return
	}
	defer tx.Rollback(r.Context())
	if _, err = tx.Exec(r.Context(), `SELECT pg_advisory_xact_lock(hashtext(current_schema() || ':wmi.auth.users'))`); err != nil {
		platform.Error(w, 500, "Could not update user")
		return
	}
	var role string
	if err = tx.QueryRow(r.Context(), `SELECT role FROM users WHERE id=$1 FOR UPDATE`, id).Scan(&role); err != nil {
		platform.Error(w, 404, "User not found")
		return
	}
	if role == "admin" && in.Status != "active" {
		var others int
		if err = tx.QueryRow(r.Context(), `SELECT count(*) FROM users WHERE role='admin' AND status='active' AND id<>$1`, id).Scan(&others); err != nil || others == 0 {
			platform.Error(w, 409, "Keep at least one active administrator")
			return
		}
	}
	if _, err = tx.Exec(r.Context(), `UPDATE users SET status=$2,auth_epoch=auth_epoch+1 WHERE id=$1`, id, in.Status); err == nil {
		_, err = tx.Exec(r.Context(), `DELETE FROM sessions WHERE user_id=$1`, id)
	}
	if err == nil {
		_, err = tx.Exec(r.Context(), `DELETE FROM auth_challenges WHERE user_id=$1`, id)
	}
	if err == nil && in.Status == "disabled" {
		_, err = tx.Exec(r.Context(), `DELETE FROM auth_api_keys WHERE user_id=$1`, id)
	}
	if err != nil {
		platform.Error(w, 500, "Could not update user")
		return
	}
	if err = tx.Commit(r.Context()); err != nil {
		platform.Error(w, 500, "Could not update user")
		return
	}
	platform.Audit(m.DB, r, "user."+in.Status, id, "success")
	platform.JSON(w, 200, map[string]bool{"ok": true})
}
func roleRank(role string) int {
	switch role {
	case "admin":
		return 3
	case "operator":
		return 2
	case "viewer":
		return 1
	}
	return 0
}
func (m *Module) protectAPI(next http.Handler, w http.ResponseWriter, r *http.Request) {
	token := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
	bearer := strings.HasPrefix(r.Header.Get("Authorization"), "Bearer ")
	runToken := bearer && strings.HasPrefix(token, "wmia_") && m.RunTokens != nil
	if !runToken && (!bearer || !strings.HasPrefix(token, "wmi_") || len(token) != 47) {
		platform.Error(w, 401, "Invalid API key")
		return
	}
	// API keys cannot mint credentials, modify identity settings or bypass MFA.
	if strings.HasPrefix(r.URL.Path, "/api/auth") || strings.HasPrefix(r.URL.Path, "/api/users") || strings.HasPrefix(r.URL.Path, "/api/me/") {
		platform.Error(w, 403, "Use a browser session for account security")
		return
	}
	if runToken {
		u, ok := m.RunTokens(r.Context(), token)
		if !ok {
			platform.Error(w, 401, "Action credentials expired with their run")
			return
		}
		next.ServeHTTP(w, r.WithContext(platform.WithUser(r.Context(), u)))
		return
	}
	var u platform.User
	var keyRole, id string
	err := m.DB.QueryRow(r.Context(), `SELECT u.id,u.username,u.role,k.role,k.id FROM auth_api_keys k JOIN users u ON u.id=k.user_id WHERE k.digest=$1 AND k.expires_at>now() AND u.status='active' AND (u.expires_at IS NULL OR u.expires_at>now())`, digest(token)).Scan(&u.ID, &u.Username, &u.Role, &keyRole, &id)
	if err != nil {
		platform.Error(w, 401, "API key is expired or revoked")
		return
	}
	if roleRank(keyRole) < roleRank(u.Role) {
		u.Role = keyRole
	}
	_, _ = m.DB.Exec(r.Context(), `UPDATE auth_api_keys SET last_used=now() WHERE id=$1`, id)
	next.ServeHTTP(w, r.WithContext(platform.WithUser(r.Context(), u)))
}
func (m *Module) apiKeys(w http.ResponseWriter, r *http.Request) {
	rows, err := m.DB.Query(r.Context(), `SELECT id,name,role,expires_at,COALESCE(last_used::text,'') FROM auth_api_keys WHERE user_id=$1 ORDER BY created_at DESC`, platform.CurrentUser(r).ID)
	if err != nil {
		platform.Error(w, 500, "Could not load API keys")
		return
	}
	defer rows.Close()
	out := []map[string]any{}
	for rows.Next() {
		var id, name, role, last string
		var expires time.Time
		if rows.Scan(&id, &name, &role, &expires, &last) != nil {
			platform.Error(w, 500, "Could not read API keys")
			return
		}
		out = append(out, map[string]any{"id": id, "name": name, "role": role, "expiresAt": expires, "lastUsed": last})
	}
	if rows.Err() != nil {
		platform.Error(w, 500, "Could not load API keys")
		return
	}
	platform.JSON(w, 200, out)
}
func (m *Module) createAPIKey(w http.ResponseWriter, r *http.Request) {
	if !m.recent(w, r) {
		return
	}
	var in struct {
		Name, Role string
		Days       int
	}
	if !platform.Decode(w, r, &in) {
		return
	}
	u := platform.CurrentUser(r)
	in.Name = strings.TrimSpace(in.Name)
	if len(in.Name) < 1 || len(in.Name) > 80 || in.Days < 1 || in.Days > 365 || roleRank(in.Role) == 0 || roleRank(in.Role) > roleRank(u.Role) {
		platform.Error(w, 400, "Use a name, expiry of 1–365 days and a role no higher than your own")
		return
	}
	token := "wmi_" + randomToken()
	id := platform.ID()
	tx, err := m.factorTx(r)
	if err != nil {
		platform.Error(w, 403, "Sign in again to create an API key")
		return
	}
	defer tx.Rollback(r.Context())
	_, err = tx.Exec(r.Context(), `INSERT INTO auth_api_keys(id,user_id,name,digest,role,expires_at) VALUES($1,$2,$3,$4,$5,$6)`, id, u.ID, in.Name, digest(token), in.Role, time.Now().Add(time.Duration(in.Days)*24*time.Hour))
	if err != nil {
		platform.Error(w, 500, "Could not create API key")
		return
	}
	if err = tx.Commit(r.Context()); err != nil {
		platform.Error(w, 500, "Could not create API key")
		return
	}
	platform.Audit(m.DB, r, "auth.api-key.create", id, "success")
	platform.JSON(w, 201, map[string]string{"id": id, "key": token})
}
func (m *Module) removeAPIKey(w http.ResponseWriter, r *http.Request) {
	if !m.recent(w, r) {
		return
	}
	tag, err := m.DB.Exec(r.Context(), `DELETE FROM auth_api_keys WHERE id=$1 AND user_id=$2`, r.PathValue("id"), platform.CurrentUser(r).ID)
	if err != nil || tag.RowsAffected() == 0 {
		platform.Error(w, 404, "API key not found")
		return
	}
	platform.Audit(m.DB, r, "auth.api-key.revoke", r.PathValue("id"), "success")
	platform.JSON(w, 200, map[string]bool{"ok": true})
}
