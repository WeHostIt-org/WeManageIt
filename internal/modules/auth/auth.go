package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"github.com/jackc/pgx/v5/pgxpool"
	"golang.org/x/crypto/bcrypt"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"
	"wemanageit/internal/platform"
)

type Module struct {
	DB           *pgxpool.Pool
	Vault        *platform.Vault
	SetupToken   string
	SecureCookie bool
	// RunTokens verifies short-lived "wmia_" bearer tokens issued to running Actions.
	RunTokens func(ctx context.Context, token string) (platform.User, bool)
	// SendMail sends account email, such as password resets, through the
	// configured SMTP server.
	SendMail func(ctx context.Context, server MailServer, to, subject, body string) error
	// Operations lists the API's operations and the access each needs, to
	// explain what a role can do.
	Operations func() []Operation
	// Terminals counts the live terminal sessions a user started, and
	// ends them when close is set.
	Terminals func(username string, close bool) int
	mu        sync.Mutex
	attempts  map[string][]time.Time
}
type credentials struct {
	Username   string `json:"username"`
	Password   string `json:"password"`
	SetupToken string `json:"setupToken"`
}

func (m *Module) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/auth/status", m.status)
	mux.HandleFunc("POST /api/auth/setup", m.setup)
	mux.HandleFunc("POST /api/auth/login", m.login)
	mux.HandleFunc("POST /api/auth/logout", m.logout)
}
func (m *Module) status(w http.ResponseWriter, r *http.Request) {
	var n int
	if err := m.DB.QueryRow(r.Context(), "SELECT count(*) FROM users").Scan(&n); err != nil {
		platform.Error(w, 503, "Database unavailable")
		return
	}
	settings, err := m.settings(r.Context())
	if err != nil {
		platform.Error(w, 500, "Authentication configuration unavailable")
		return
	}
	providers, err := m.publicProviders(r.Context())
	if err != nil {
		platform.Error(w, 500, "Authentication providers unavailable")
		return
	}
	platform.JSON(w, 200, map[string]any{"setupRequired": n == 0, "registration": settings.Registration && n > 0, "providers": providers})
}
func (m *Module) setup(w http.ResponseWriter, r *http.Request) {
	var c credentials
	if !platform.Decode(w, r, &c) {
		return
	}
	if subtle.ConstantTimeCompare([]byte(c.SetupToken), []byte(m.SetupToken)) != 1 {
		platform.Error(w, 403, "Invalid setup token. Check the server startup log.")
		return
	}
	if !validCredentials(c) {
		platform.Error(w, 400, "Use a username of 3–64 characters and a password of 12–72 bytes")
		return
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(c.Password), 12)
	if err != nil {
		platform.Error(w, 500, "Could not secure password")
		return
	}
	tx, err := m.DB.Begin(r.Context())
	if err != nil {
		platform.Error(w, 503, "Database unavailable")
		return
	}
	defer tx.Rollback(r.Context())
	if _, err = tx.Exec(r.Context(), "LOCK TABLE users IN EXCLUSIVE MODE"); err != nil {
		platform.Error(w, 500, "Setup failed")
		return
	}
	var n int
	if err = tx.QueryRow(r.Context(), "SELECT count(*) FROM users").Scan(&n); err != nil || n != 0 {
		platform.Error(w, 409, "Setup has already been completed")
		return
	}
	u := platform.User{ID: platform.ID(), Username: strings.TrimSpace(c.Username), Role: "admin"}
	_, err = tx.Exec(r.Context(), "INSERT INTO users(id,username,password_hash,role) VALUES($1,$2,$3,'admin')", u.ID, u.Username, string(hash))
	if err != nil {
		platform.Error(w, 500, "Setup failed")
		return
	}
	if err = tx.Commit(r.Context()); err != nil {
		platform.Error(w, 500, "Setup failed")
		return
	}
	r = r.WithContext(platform.WithUser(r.Context(), u))
	platform.Audit(m.DB, r, "auth.setup", u.ID, "success")
	m.session(w, r, u)
}
func validCredentials(c credentials) bool {
	return len(strings.TrimSpace(c.Username)) >= 3 && len(c.Username) <= 64 && len(c.Password) >= 12 && len(c.Password) <= 72
}
func (m *Module) limited(ip string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.attempts == nil {
		m.attempts = map[string][]time.Time{}
	}
	now := time.Now()
	for k, a := range m.attempts {
		if len(a) == 0 || now.Sub(a[len(a)-1]) > time.Minute {
			delete(m.attempts, k)
		}
	}
	a := m.attempts[ip]
	j := 0
	for _, t := range a {
		if now.Sub(t) < time.Minute {
			a[j] = t
			j++
		}
	}
	a = a[:j]
	if len(a) >= 10 {
		return true
	}
	if len(m.attempts) > 10000 {
		return true
	}
	m.attempts[ip] = append(a, now)
	return false
}
func (m *Module) login(w http.ResponseWriter, r *http.Request) {
	ip, _, _ := net.SplitHostPort(r.RemoteAddr)
	if m.limited(ip) {
		platform.Error(w, 429, "Too many attempts. Try again in a minute.")
		return
	}
	var c credentials
	if !platform.Decode(w, r, &c) {
		return
	}
	if len(c.Password) > 72 {
		platform.Error(w, 401, "Invalid username or password")
		return
	}
	var u platform.User
	var hash string
	var epoch int64
	err := m.DB.QueryRow(r.Context(), "SELECT id,username,password_hash,role,auth_epoch FROM users WHERE username=$1 AND status='active' AND (expires_at IS NULL OR expires_at>now())", strings.TrimSpace(c.Username)).Scan(&u.ID, &u.Username, &hash, &u.Role, &epoch)
	found := err == nil && hash != ""
	if !found {
		hash = "$2a$12$9klj1r1hQnKPXGLRUBQNweJZnIwwlc6fJSJKGiGlGEPmqlhbwfVj2"
	}
	if bcrypt.CompareHashAndPassword([]byte(hash), []byte(c.Password)) != nil || !found {
		platform.Audit(m.DB, r, "auth.login", "local", "failed")
		platform.Error(w, 401, "Invalid username or password")
		return
	}
	if msg, err := m.enforced(r.Context(), u.ID, "password"); err != nil || msg != "" {
		platform.Audit(m.DB, r, "auth.login", u.ID, "refused: SSO enforcement")
		if msg == "" {
			msg = "Sign-in unavailable"
		}
		platform.Error(w, 403, msg)
		return
	}
	r = r.WithContext(platform.WithUser(r.Context(), u))
	m.primary(w, r.WithContext(context.WithValue(r.Context(), epochProof{}, epoch)), u, false)
}
func truncate(s string, n int) string {
	if len(s) > n {
		return s[:n]
	}
	return s
}

// clientAddress is the connecting address, for the session list.
func clientAddress(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return ""
	}
	return host
}

// signInMethod names how a session began, from the sign-in route.
func signInMethod(r *http.Request) string {
	switch p := r.URL.Path; {
	case strings.Contains(p, "/factor/"):
		return "Second factor"
	case strings.HasPrefix(p, "/auth/callback/"):
		return "Single sign-on"
	case strings.Contains(p, "/directory/"):
		return "Directory"
	case strings.HasSuffix(p, "/login"):
		return "Password"
	}
	return "Account setup"
}
func digest(s string) string { h := sha256.Sum256([]byte(s)); return hex.EncodeToString(h[:]) }
func (m *Module) session(w http.ResponseWriter, r *http.Request, u platform.User) {
	if m.issueSession(w, r, u) {
		platform.JSON(w, 200, u)
	}
}
func (m *Module) issueSession(w http.ResponseWriter, r *http.Request, u platform.User) bool {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		platform.Error(w, 500, "Session creation failed")
		return false
	}
	token := hex.EncodeToString(b)
	tx, err := m.DB.Begin(r.Context())
	if err != nil {
		platform.Error(w, 500, "Session creation failed")
		return false
	}
	defer tx.Rollback(r.Context())
	var activeID string
	var epoch int64
	if err = tx.QueryRow(r.Context(), "SELECT id,auth_epoch FROM users WHERE id=$1 AND status='active' FOR SHARE", u.ID).Scan(&activeID, &epoch); err != nil {
		platform.Error(w, 401, "Account unavailable")
		return false
	}
	expected, _ := r.Context().Value(epochProof{}).(int64)
	if expected != epoch {
		platform.Error(w, 401, "Account security changed; sign in again")
		return false
	}
	var factors bool
	if err = tx.QueryRow(r.Context(), "SELECT EXISTS(SELECT 1 FROM auth_totp WHERE user_id=$1) OR EXISTS(SELECT 1 FROM auth_passkeys WHERE user_id=$1)", u.ID).Scan(&factors); err != nil {
		platform.Error(w, 500, "Session creation failed")
		return false
	}
	if factors && r.Context().Value(factorProof{}) != true {
		platform.Error(w, 401, "Account security changed; sign in again")
		return false
	}
	_, err = tx.Exec(r.Context(), "INSERT INTO sessions(token_hash,user_id,expires_at,user_agent,address,method) VALUES($1,$2,$3,$4,$5,$6)", digest(token), u.ID, time.Now().Add(12*time.Hour), truncate(r.UserAgent(), 200), clientAddress(r), signInMethod(r))
	if err != nil {
		platform.Error(w, 500, "Session creation failed")
		return false
	}
	if err = tx.Commit(r.Context()); err != nil {
		platform.Error(w, 500, "Session creation failed")
		return false
	}
	_, _ = m.DB.Exec(r.Context(), "UPDATE users SET last_seen_at=now() WHERE id=$1", u.ID)
	_, _ = m.DB.Exec(r.Context(), "DELETE FROM sessions WHERE expires_at < now()")
	http.SetCookie(w, &http.Cookie{Name: "wmi_session", Value: token, Path: "/", HttpOnly: true, Secure: m.SecureCookie, SameSite: http.SameSiteStrictMode, MaxAge: 43200})
	return true
}
func (m *Module) logout(w http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie("wmi_session"); err == nil {
		_, _ = m.DB.Exec(r.Context(), "DELETE FROM sessions WHERE token_hash=$1", digest(c.Value))
	}
	http.SetCookie(w, &http.Cookie{Name: "wmi_session", Value: "", Path: "/", MaxAge: -1, HttpOnly: true, Secure: m.SecureCookie, SameSite: http.SameSiteStrictMode})
	platform.JSON(w, 200, map[string]bool{"ok": true})
}
func (m *Module) Protect(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if authorization := r.Header.Get("Authorization"); authorization != "" {
			m.protectAPI(next, w, r)
			return
		}
		c, err := r.Cookie("wmi_session")
		if err != nil {
			platform.Error(w, 401, "Please sign in")
			return
		}
		var u platform.User
		// Last activity is recorded at most once a minute.
		err = m.DB.QueryRow(r.Context(), "WITH seen AS (UPDATE sessions SET last_seen=now() WHERE token_hash=$1 AND last_seen<now()-interval '1 minute' RETURNING user_id), active AS (UPDATE users SET last_seen_at=now() WHERE id IN (SELECT user_id FROM seen)) SELECT u.id,u.username,u.role FROM users u JOIN sessions s ON s.user_id=u.id WHERE s.token_hash=$1 AND s.expires_at>now() AND u.status='active' AND (u.expires_at IS NULL OR u.expires_at>now())", digest(c.Value)).Scan(&u.ID, &u.Username, &u.Role)
		if err != nil {
			platform.Error(w, 401, "Session expired. Please sign in.")
			return
		}
		next.ServeHTTP(w, r.WithContext(platform.WithUser(r.Context(), u)))
	})
}
