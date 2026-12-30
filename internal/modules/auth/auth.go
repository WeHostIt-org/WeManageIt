package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"golang.org/x/crypto/bcrypt"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"wemanageit/internal/edition"
	"wemanageit/internal/platform"
	"wemanageit/internal/platform/perfcache"
	"wemanageit/internal/version"
)

type Module struct {
	DB           *pgxpool.Pool
	Vault        *platform.Vault
	SetupToken   string
	SecureCookie bool
	// Perf, when set, keeps people's permissions (groups, rights, role
	// assignments, resource permissions) for a few seconds, replaced by
	// every change to them (docs/PERFORMANCE.md). Sessions, account state,
	// elevations and step-up are always read from PostgreSQL.
	// Limits counts API key requests for every Core (docs/PERFORMANCE.md);
	// nil counts nothing.
	Limits *perfcache.Limiter
	Perf   *perfcache.Layer
	// Edition is the edition Core runs, which GET /api/auth/status names
	// before sign-in (the zero value is the full edition).
	Edition edition.Edition
	// Visitor, when set, says who every API request acts as, before any
	// cookie or key is looked at: a demo's visitors all share one account
	// and never sign in (internal/demo, the only one to set it). Demo is
	// what GET /api/auth/status says about the demo.
	Visitor func(r *http.Request) (platform.User, bool)
	Demo    any
	// RunTokens verifies short-lived "wmia_" bearer tokens issued to running Actions.
	RunTokens func(ctx context.Context, token string) (platform.User, bool)
	// RunTokenCaps are the people a run token's requests must also be
	// allowed for (the code's other authors; see capRunToken).
	RunTokenCaps func(ctx context.Context, token string) []string
	// PluginTokens verifies short-lived "wmip_" bearer tokens issued to a
	// running plugin handler, for this request: a status of 0 lets it
	// through as the user, otherwise the status and message are returned.
	PluginTokens func(r *http.Request, token string) (u platform.User, status int, message string)
	// PluginContext, when set, gives such a request the tenant its
	// handler runs for.
	PluginContext func(ctx context.Context, token string) context.Context
	// AITokens verifies AI keys ("wmik_") and OAuth access tokens
	// ("wmio_") of AI clients (docs/MCP.md). They reach the MCP endpoint
	// only; a status of 0 lets the request through as the person with the
	// client recorded, otherwise the status and message are returned.
	AITokens func(r *http.Request, token string) (u platform.User, p platform.AIPrincipal, status int, message string)
	// SendMail sends account email, such as password resets, through the
	// configured SMTP server.
	SendMail func(ctx context.Context, server MailServer, to, subject, body string) error
	// Operations lists the API's operations and the access each needs, to
	// explain what a role can do.
	Operations func() []Operation
	// ScopeOf is a catalog route's API key scope; ExplicitScopes are only
	// allowed by their exact scope; ValidScope checks a key's scope entry.
	ScopeOf        func(method, path string) string
	ExplicitScopes []string
	ValidScope     func(entry string) bool
	// Terminals counts the live terminal sessions a user started, and
	// ends them when close is set.
	Terminals func(username string, close bool) int
	// SignedOut is told which sessions someone ended on purpose (signing
	// out, revoking one), so what those browsers signed up for ends too. A
	// session that merely ran out is not told.
	SignedOut func(ctx context.Context, sessions []string)
	// OnDelete removes what other modules keep only for a person (such as
	// their sealed AI keys) when their account is deleted, inside the
	// deletion's transaction.
	OnDelete []func(ctx context.Context, tx pgx.Tx, userID string) error
	// Notify raises an identity alert through the shared alert pipeline.
	Notify func(ctx context.Context, key, level, title, message string, details map[string]string) error
	// Terminal finds an open terminal's server and owner's user ID, for
	// terminal and attach permissions.
	Terminal func(id string) (environmentID, ownerID string, ok bool)
	// ExtraLevel adds a level another module grants on one resource, such
	// as read on a Kubernetes cluster for people given access to it there.
	// It counts for requests and lists but not for ResourceLevel.
	ExtraLevel func(ctx context.Context, userID, kind, id string) (level int, specific []string)
	// PluginRights lists the rights installed plugins declare (plugin API
	// 11), for the catalog and so role templates name only declared ones.
	PluginRights func(ctx context.Context) []Right
	accessMu     sync.Mutex
	accessAt     time.Time
	accessVal    AccessSettings
	opsOnce      sync.Once
	opsList      []Operation
	jwks         keyCache
	policyMu     sync.Mutex
	policyAt     time.Time
	policyVal    SecurityPolicy
	limits       limiter
	proxyMu      sync.Mutex
	proxyAt      time.Time
	proxyWarned  atomic.Bool
	oidcCache    providerCache
	// background tracks work finished after answering, such as reset mail.
	background sync.WaitGroup
	// tenantGate and tenantSignIn are the tenancy module's (see
	// tenancyhooks.go), set once it exists.
	tenantGate   atomic.Pointer[TenantGate]
	tenantSignIn atomic.Pointer[TenantSignIn]
	tenantDomain atomic.Pointer[TenantDomain]
	// tenantSession binds a session issued on a tenant's domain (TN6).
	tenantSession   atomic.Pointer[TenantSession]
	tenantRules     atomic.Pointer[TenantRules]
	tenantProviders atomic.Pointer[TenantProviders]
	tenantStaff     atomic.Pointer[TenantStaff]
}

// Settle waits for the work finished after answering a request, such as
// sending reset mail.
func (m *Module) Settle() { m.background.Wait() }

type credentials struct {
	Username   string `json:"username"`
	Password   string `json:"password"`
	SetupToken string `json:"setupToken"`
	// Tenant is the slug of a tenant's own sign-in address (/t/<slug>),
	// for a password sign-in there (docs/TENANCY.md).
	Tenant string `json:"tenant,omitempty"`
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
	providers, err := m.publicProviders(r.Context(), settings.SignupMode)
	if err != nil {
		platform.Error(w, 500, "Authentication providers unavailable")
		return
	}
	// apiLevel and the desktop app's minimum version let a client check it
	// can talk to this server before signing in; the server's own version
	// is only for signed-in people (/api/me). The edition's ID, product name,
	// family and modules let the setup screen and clients show the right
	// product before sign-in; they say nothing else about this server.
	ed := m.Edition.Manifest()
	out := map[string]any{"setupRequired": n == 0, "registration": settings.Registration && n > 0, "providers": providers, "passwordless": n > 0 && m.securityPolicy(r.Context()).Passwordless, "apiLevel": version.APILevel, "desktop": map[string]string{"minVersion": version.DesktopMinVersion},
		"edition": ed.Edition, "product": ed.Product, "family": ed.Family, "modules": ed.Modules}
	byEmail := len(providers) > 0
	if o := m.ofTenants(); !byEmail && o != nil {
		byEmail = o.SignInRoutes(r.Context())
	}
	out["emailSignIn"] = byEmail
	if m.Demo != nil {
		out["demo"] = m.Demo
	}
	platform.JSON(w, 200, out)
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
	hash, err := bcrypt.GenerateFromPassword([]byte(c.Password), PasswordCost)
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
	_, err = tx.Exec(r.Context(), "INSERT INTO users(id,username,password_hash,role,super_admin) VALUES($1,$2,$3,'admin',true)", u.ID, u.Username, string(hash))
	if err != nil {
		platform.Error(w, 500, "Setup failed")
		return
	}
	if err = tx.Commit(r.Context()); err != nil {
		platform.Error(w, 500, "Setup failed")
		return
	}
	r = r.WithContext(withAMR(platform.WithUser(r.Context(), u), "pwd"))
	platform.Audit(m.DB, r, "auth.setup", u.ID, "success")
	m.session(w, r, u)
}
func validCredentials(c credentials) bool {
	return len(strings.TrimSpace(c.Username)) >= 3 && len(c.Username) <= 64 && len(c.Password) >= 12 && len(c.Password) <= 72 && usernameProblem(strings.TrimSpace(c.Username)) == ""
}

// PasswordCost is the bcrypt cost of every stored password. Tests lower it
// to bcrypt.MinCost in TestMain, before any password is hashed.
var PasswordCost = 12

// dummyHash keeps a sign-in for an unknown or SSO-only account as slow as
// a real password check, so it is made at PasswordCost on first use.
var dummyHash = sync.OnceValue(func() string {
	hash, err := bcrypt.GenerateFromPassword([]byte(randomToken()), PasswordCost)
	if err != nil {
		panic(err)
	}
	return string(hash)
})

func (m *Module) login(w http.ResponseWriter, r *http.Request) {
	if m.limited(m.limitKey(r)) {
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
	// On a tenant's own domain every sign-in is at that tenant's address
	// (TN6), whatever tenant the request names.
	if slug := m.domainTenant(r); slug != "" {
		c.Tenant = slug
	}
	// Failures are counted per name as typed, from this network and across
	// every network and replica: a known name and an unknown one lock
	// alike. A few failures lock the name from this network only; many
	// from many networks lock it everywhere.
	subject := passwordSubject(c.Username)
	local := networkSubject(c.Username, m.limitKey(r))
	left := max(m.accountLocked(r.Context(), subject, factorPassword), m.accountLocked(r.Context(), local, factorPassword))
	if left > 0 {
		platform.Audit(m.DB, r, "auth.login", "local", "refused: account locked")
		lockedError(w, left)
		return
	}
	var u platform.User
	var hash string
	var epoch int64
	err := m.DB.QueryRow(r.Context(), "SELECT id,username,password_hash,role,auth_epoch FROM users WHERE lower(username)=lower($1) AND status='active' AND (expires_at IS NULL OR expires_at>now()) ORDER BY username=$1 DESC LIMIT 1", strings.TrimSpace(c.Username)).Scan(&u.ID, &u.Username, &hash, &u.Role, &epoch)
	found := err == nil && hash != ""
	// SSO enforcement is decided before the password is checked, so the
	// answer never says whether the password was right.
	if found {
		if msg, err := m.enforced(r.Context(), u.ID, "password"); err != nil || msg != "" {
			_ = bcrypt.CompareHashAndPassword([]byte(dummyHash()), []byte(c.Password))
			platform.Audit(m.DB, r, "auth.login", u.ID, "refused: SSO enforcement")
			if msg == "" {
				msg = "Sign-in unavailable"
			}
			platform.Error(w, 403, msg)
			return
		}
	}
	if !found {
		hash = dummyHash()
	}
	passwordOK := bcrypt.CompareHashAndPassword([]byte(hash), []byte(c.Password)) == nil && found
	// At a tenant's own sign-in address the person must belong to that
	// tenant. Someone who does not, an unknown address and a wrong password
	// all get the same answer, counted the same way, so the address says
	// nothing about which tenants or accounts exist.
	// The membership is looked up whatever the password, so a wrong
	// password and a wrong tenant take the same time.
	tenantOK := true
	if c.Tenant != "" {
		member := m.tenantMember(r.Context(), u.ID, c.Tenant)
		tenantOK = passwordOK && member
	}
	if !passwordOK || !tenantOK {
		label := "Password sign-in for " + truncate(strings.TrimSpace(c.Username), 64)
		m.accountFailed(r.Context(), local, factorPassword, u.ID, label+" from "+m.limitKey(r))
		m.accountFailedAt(r.Context(), subject, factorPassword, u.ID, label, lockAccountAfter)
		outcome := "failed"
		if passwordOK {
			outcome = "refused: not a member of the tenant at this sign-in address"
		}
		platform.Audit(m.DB, r, "auth.login", "local", outcome)
		platform.Error(w, 401, "Invalid username or password")
		return
	}
	m.accountSucceeded(r.Context(), subject, factorPassword)
	m.accountSucceeded(r.Context(), local, factorPassword)
	m.tenantPasswordUsed(r.Context(), u.ID, c.Password)
	r = r.WithContext(platform.WithUser(r.Context(), u))
	m.primary(w, r.WithContext(withAMR(context.WithValue(r.Context(), epochProof{}, epoch), "pwd")), u, false)
}
func truncate(s string, n int) string {
	if len(s) > n {
		return s[:n]
	}
	return s
}

// clientAddress is the client's address behind trusted proxies, for the
// session list.
func clientAddress(r *http.Request) string {
	return platform.ClientIP(r)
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
	token, life, ok := m.createSession(w, r, u, sessionOptions{})
	if !ok {
		return false
	}
	m.setSession(w, token, int(life.Seconds()))
	m.afterSignIn(r.Context(), u, r.UserAgent(), clientAddress(r))
	return true
}

// sessionOptions describe a session that is not a browser's own sign-in.
type sessionOptions struct {
	// Client is "desktop" for the desktop app; empty for a browser.
	Client string
	// Device is the name the client gave for the computer it runs on.
	Device string
	// Method replaces the method read from the sign-in route.
	Method string
	// AuthenticatedAt is when the person last proved who they are; zero
	// is now. A session handed to another client keeps its source's, so
	// it is never fresher than the sign-in behind it.
	AuthenticatedAt time.Time
}

// createSession stores a new session for u and returns its token and
// lifetime. It does not set a cookie.
func (m *Module) createSession(w http.ResponseWriter, r *http.Request, u platform.User, opts sessionOptions) (string, time.Duration, bool) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		platform.Error(w, 500, "Session creation failed")
		return "", 0, false
	}
	token := hex.EncodeToString(b)
	tx, err := m.DB.Begin(r.Context())
	if err != nil {
		platform.Error(w, 500, "Session creation failed")
		return "", 0, false
	}
	defer tx.Rollback(r.Context())
	var activeID, kind string
	var epoch int64
	if err = tx.QueryRow(r.Context(), "SELECT id,auth_epoch,kind FROM users WHERE id=$1 AND status='active' FOR SHARE", u.ID).Scan(&activeID, &epoch, &kind); err != nil {
		platform.Error(w, 401, "Account unavailable")
		return "", 0, false
	}
	expected, _ := r.Context().Value(epochProof{}).(int64)
	if expected != epoch {
		platform.Error(w, 401, "Account security changed; sign in again")
		return "", 0, false
	}
	var factors bool
	if err = tx.QueryRow(r.Context(), "SELECT EXISTS(SELECT 1 FROM auth_totp WHERE user_id=$1) OR EXISTS(SELECT 1 FROM auth_passkeys WHERE user_id=$1)", u.ID).Scan(&factors); err != nil {
		platform.Error(w, 500, "Session creation failed")
		return "", 0, false
	}
	if factors && r.Context().Value(factorProof{}) != true {
		platform.Error(w, 401, "Account security changed; sign in again")
		return "", 0, false
	}
	policy := m.securityPolicy(r.Context())
	life := time.Duration(policy.SessionHours) * time.Hour
	if (kind == "share" || kind == "customer") && life > ShareLifetime {
		life = ShareLifetime
	}
	provider, _ := r.Context().Value(viaProvider{}).(string)
	sid, _ := r.Context().Value(ssoSID{}).(string)
	var providerArg any
	if provider != "" {
		providerArg = provider
		if pol, err := providerPolicy(r.Context(), tx, provider); err == nil && pol.ReauthHours > 0 && time.Duration(pol.ReauthHours)*time.Hour < life {
			life = time.Duration(pol.ReauthHours) * time.Hour
		}
	}
	method := opts.Method
	if method == "" {
		method = signInMethod(r)
	}
	var authenticated any
	if !opts.AuthenticatedAt.IsZero() {
		authenticated = opts.AuthenticatedAt
	}
	var sessionID string
	err = tx.QueryRow(r.Context(), "INSERT INTO sessions(token_hash,user_id,expires_at,user_agent,address,method,amr,provider_id,sso_sid,privilege_epoch,host_cookie,client,device,authenticated_at) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,(SELECT privilege_epoch FROM users WHERE id=$2),$10,$11,$12,COALESCE($13::timestamptz,now())) RETURNING id::text", digest(token), u.ID, time.Now().Add(life), truncate(r.UserAgent(), 200), clientAddress(r), method, amrOf(r.Context()), providerArg, truncate(sid, 256), m.SecureCookie, opts.Client, truncate(opts.Device, 100), authenticated).Scan(&sessionID)
	// A session issued on a tenant's own domain is that domain's only (TN6).
	if err == nil {
		err = m.bindSession(r.Context(), tx, sessionID, r)
	}
	// The hook can refuse with words for the person (a tenant's limit).
	var refused interface{ SessionRefused() string }
	if errors.As(err, &refused) {
		platform.Error(w, 403, refused.SessionRefused())
		return "", 0, false
	}
	if err != nil {
		slog.ErrorContext(r.Context(), "A session could not be created", "error", err)
		platform.Error(w, 500, "Session creation failed")
		return "", 0, false
	}
	if err = tx.Commit(r.Context()); err != nil {
		platform.Error(w, 500, "Session creation failed")
		return "", 0, false
	}
	_, _ = m.DB.Exec(r.Context(), "UPDATE users SET last_seen_at=now() WHERE id=$1", u.ID)
	_, _ = m.DB.Exec(r.Context(), "DELETE FROM sessions WHERE expires_at < now()")
	return token, life, true
}
func (m *Module) logout(w http.ResponseWriter, r *http.Request) {
	// The session is ended by the token it has now or by the one it had
	// until a moment ago: authSession accepts a replaced token for a minute
	// after a rotation (an access change or a step-up), so a sign-out sent
	// with it, or racing the rotation's new cookie, must end the session too.
	if token := cookieValue(r, platform.SessionCookie); token != "" {
		_, _ = m.endSessions(r.Context(), `token_hash=$1 OR (previous_hash=$1 AND rotated_at>now()-interval '1 minute')`, digest(token))
	}
	m.setSession(w, "", -1)
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

// endSessions deletes the sessions where matches and tells SignedOut.
func (m *Module) endSessions(ctx context.Context, where string, args ...any) (int, error) {
	rows, err := m.DB.Query(ctx, `DELETE FROM sessions WHERE `+where+` RETURNING id::text`, args...)
	if err != nil {
		return 0, err
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err == nil && len(ids) > 0 && m.SignedOut != nil {
		m.SignedOut(ctx, ids)
	}
	return len(ids), err
}
func (m *Module) Protect(next http.Handler) http.Handler {
	next = m.tenantGated(m.Authorized(next))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if m.Visitor != nil {
			u, ok := m.Visitor(r)
			if !ok {
				platform.Error(w, 401, "Please sign in")
				return
			}
			next.ServeHTTP(w, r.WithContext(platform.WithUser(r.Context(), u)))
			return
		}
		if authorization := r.Header.Get("Authorization"); authorization != "" {
			m.protectAPI(next, w, r)
			return
		}
		token, legacy := platform.CookieValue(r, platform.SessionCookie)
		if token == "" {
			platform.Error(w, 401, "Please sign in")
			return
		}
		r, ok := m.authSession(w, r, token, legacy && m.SecureCookie)
		if !ok {
			return
		}
		next.ServeHTTP(w, r)
	})
}
