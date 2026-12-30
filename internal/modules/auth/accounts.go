package auth

import (
	"context"
	"errors"
	"github.com/jackc/pgx/v5"
	"net/http"
	"strconv"
	"strings"
	"time"
	"wemanageit/internal/platform"
	"wemanageit/internal/platform/perfcache"
	"wemanageit/internal/platform/tenant"
)

func (m *Module) registerUser(w http.ResponseWriter, r *http.Request) {
	if m.limited(m.limitKey(r)) {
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
	// Cheap checks first: hashing is the expensive part (audit 2026-11 L-4).
	var open bool
	if err := m.DB.QueryRow(r.Context(), `SELECT registration FROM auth_settings`).Scan(&open); err != nil || !open {
		platform.Error(w, 403, "Registration is disabled")
		return
	}
	hash, err := hashPublic(r.Context(), in.Password)
	if errors.Is(err, errHashBusy) {
		platform.Error(w, 503, err.Error())
		return
	}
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

// AuthUser is an account in the Identity & access list.
type AuthUser struct {
	ID           string     `json:"id"`
	Username     string     `json:"username"`
	Role         string     `json:"role"`
	RoleSource   string     `json:"roleSource"`
	Status       string     `json:"status"`
	StatusReason string     `json:"statusReason"`
	Email        string     `json:"email"`
	Owner        string     `json:"owner"`
	OwnerID      string     `json:"ownerId"`
	LastSeen     *time.Time `json:"lastSeen"`
	ExpiresAt    *time.Time `json:"expiresAt"`
	Offboarded   *time.Time `json:"offboarded"`
	MFA          bool       `json:"mfa"`
	Emergency    bool       `json:"emergency"`
	// Kind is person or service.
	Kind string `json:"kind"`
}

func (m *Module) authUsers(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	rows, err := m.DB.Query(r.Context(), `SELECT u.id,u.username,u.role,u.role_source,u.status,u.status_reason,u.email,COALESCE(o.username,''),COALESCE(u.owner_id::text,''),u.last_seen_at,u.expires_at,u.offboarded_at,
 EXISTS(SELECT 1 FROM auth_totp t WHERE t.user_id=u.id) OR EXISTS(SELECT 1 FROM auth_passkeys p WHERE p.user_id=u.id),u.emergency,u.kind
 FROM users u LEFT JOIN users o ON o.id=u.owner_id ORDER BY u.username`)
	if err != nil {
		platform.Error(w, 500, "Could not load users")
		return
	}
	defer rows.Close()
	out := []AuthUser{}
	for rows.Next() {
		var u AuthUser
		if rows.Scan(&u.ID, &u.Username, &u.Role, &u.RoleSource, &u.Status, &u.StatusReason, &u.Email, &u.Owner, &u.OwnerID, &u.LastSeen, &u.ExpiresAt, &u.Offboarded, &u.MFA, &u.Emergency, &u.Kind) != nil {
			platform.Error(w, 500, "Could not read users")
			return
		}
		out = append(out, u)
	}
	if rows.Err() != nil {
		platform.Error(w, 500, "Could not load users")
		return
	}
	platform.JSON(w, 200, out)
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
	pluginToken := bearer && strings.HasPrefix(token, "wmip_") && m.PluginTokens != nil
	// AI keys and OAuth access tokens reach the MCP endpoint only, as their
	// person, narrowed by their tier (docs/MCP.md).
	if bearer && (strings.HasPrefix(token, "wmik_") || strings.HasPrefix(token, "wmio_")) {
		if m.AITokens == nil {
			platform.Error(w, 401, "AI keys are not served here")
			return
		}
		if r.URL.Path != "/api/mcp" {
			platform.Error(w, 403, "AI keys and AI client tokens reach the MCP endpoint (/api/mcp) only")
			return
		}
		u, p, status, message := m.AITokens(r, token)
		if status != 0 {
			platform.Error(w, status, message)
			return
		}
		ctx := platform.WithAIPrincipal(platform.WithUser(r.Context(), u), p)
		// The AI workspace is closed inside tenants: AI clients act on the
		// platform only.
		ctx = tenant.WithKey(ctx, tenant.Key{Tenant: tenant.Platform, Role: u.Role})
		next.ServeHTTP(w, r.WithContext(ctx))
		return
	}
	// A JWT from a trusted issuer acts as its service account.
	jwtToken := bearer && strings.Count(token, ".") == 2 && !strings.HasPrefix(token, "wmi")
	appToken := bearer && strings.HasPrefix(token, appTokenPrefix)
	if !runToken && !pluginToken && !jwtToken && !appToken && (!bearer || !strings.HasPrefix(token, "wmi_") || len(token) != 47) {
		platform.Error(w, 401, "Invalid API key")
		return
	}
	// API keys cannot mint credentials, modify identity settings or bypass
	// MFA. Groups and roles are open to the keys asAccessKey lets through.
	access := !runToken && !pluginToken && !jwtToken && accessKeyRoute(r)
	if !access && (strings.HasPrefix(r.URL.Path, "/api/auth") || strings.HasPrefix(r.URL.Path, "/api/users") || strings.HasPrefix(r.URL.Path, "/api/me/") || strings.HasPrefix(r.URL.Path, "/api/iam/")) {
		platform.Error(w, 403, "Use a browser session for account security")
		return
	}
	if jwtToken {
		m.protectJWT(next, w, r, token)
		return
	}
	if appToken {
		m.protectApp(next, w, r, token)
		return
	}
	if runToken {
		u, ok := m.RunTokens(r.Context(), token)
		if !ok {
			platform.Error(w, 401, "Action credentials expired with their run")
			return
		}
		// The caps travel with the request, so authorize checks them here
		// and on every call made in process on its behalf (Docs, MCP, Flow
		// nodes, the assistant), not only on this outer one.
		ctx := platform.WithUser(r.Context(), u)
		if m.RunTokenCaps != nil {
			caps := m.RunTokenCaps(r.Context(), token)
			if caps != nil && len(caps) == 0 {
				caps = nil
			}
			ctx = platform.WithRunCaps(ctx, caps)
		}
		next.ServeHTTP(w, r.WithContext(ctx))
		return
	}
	if pluginToken {
		u, status, message := m.PluginTokens(r, token)
		if status != 0 {
			platform.Error(w, status, message)
			return
		}
		ctx := platform.WithUser(r.Context(), u)
		if m.PluginContext != nil && u.ID != "" {
			ctx = m.PluginContext(ctx, token)
		}
		next.ServeHTTP(w, r.WithContext(ctx))
		return
	}
	var u platform.User
	var keyRole, id, keyAssurance, source string
	var scopes []string
	var keyTenant int64
	var keyCreated time.Time
	// The key is found by its digest as Core's own role, whatever tenant
	// made it; its tenant (auth_api_keys.tenant_id, read through to_jsonb so
	// a schema without tenancy reads the platform) goes to the tenancy gate,
	// which lets the key act in that tenant only.
	err := m.DB.QueryRow(r.Context(), `SELECT u.id,u.username,u.role,k.role,k.id,k.assurance,k.source,k.scopes,k.created_at,COALESCE((to_jsonb(k)->>'tenant_id')::bigint,1)
 FROM auth_api_keys k JOIN users u ON u.id=k.user_id WHERE k.digest=$1 AND k.expires_at>now() AND u.status='active' AND (u.expires_at IS NULL OR u.expires_at>now())`, digest(token)).Scan(&u.ID, &u.Username, &u.Role, &keyRole, &id, &keyAssurance, &source, &scopes, &keyCreated, &keyTenant)
	if err != nil {
		platform.Error(w, 401, "API key is expired or revoked")
		return
	}
	// Each key's requests a minute are counted for every Core
	// (Performance settings): one busy script cannot take Core from
	// everyone else.
	if m.Limits.Over(r.Context(), tenant.ID(keyTenant), perfcache.LimitAPIKey, id, 1) {
		w.Header().Set("Retry-After", strconv.Itoa(int(60-time.Now().Unix()%60)))
		platform.Error(w, 429, "This API key made too many requests this minute; try again shortly")
		return
	}
	// Keys exchanged from a federated JWT are capped even at their account's role.
	capped := roleRank(keyRole) < roleRank(u.Role) || federatedKey(source)
	if capped {
		u.Role = keyRole
	}
	// Keys made before a factor policy applied to their role stop working
	// until replaced from a session that meets it.
	// Keys exchanged from workload tokens prove a pipeline, not a person:
	// factor policy is for people.
	if need := m.securityPolicy(r.Context()).required(u.Role); keyAssurance != "workload" && assuranceRank[keyAssurance] < assuranceRank[need] {
		platform.Error(w, 403, "This API key was created without the factor its role now requires; create a new one")
		return
	}
	_, _ = m.DB.Exec(r.Context(), `WITH k AS (UPDATE auth_api_keys SET last_used=now() WHERE id=$1 RETURNING user_id) UPDATE users SET last_seen_at=now() WHERE id IN (SELECT user_id FROM k) AND (last_seen_at IS NULL OR last_seen_at<now()-interval '1 minute')`, id)
	ctx := platform.WithUser(r.Context(), u)
	ctx = tenant.WithKey(ctx, tenant.Key{Tenant: tenant.ID(keyTenant), Role: keyRole, SecondFactor: keyAssurance != "workload" && assuranceRank[keyAssurance] >= assuranceRank["mfa"], Created: keyCreated})
	if capped {
		// A key below its account's role stays there: permissions do not
		// raise it.
		ctx = context.WithValue(ctx, keyCapped{}, true)
	}
	if len(scopes) > 0 {
		ctx = platform.WithScopes(ctx, scopes)
	}
	r = r.WithContext(ctx)
	if access {
		var ok bool
		if r, ok = m.asAccessKey(w, r, u, keyTenant, !capped && source == ""); !ok {
			return
		}
	}
	next.ServeHTTP(w, r)
}

type keyCapped struct{}

// keyOfTenant keeps the API keys k of the tenant in parameter $n (the
// request's, tenant.Of). The column is read through to_jsonb so the auth
// module's own tests, whose schema has no tenancy, read every key as the
// platform's.
func keyOfTenant(n int) string {
	return `COALESCE((to_jsonb(k)->>'tenant_id')::bigint,1)=$` + strconv.Itoa(n)
}

func (m *Module) apiKeys(w http.ResponseWriter, r *http.Request) {
	// A person's keys of the request's tenant only: inside a tenant the
	// database confines this to the tenant's rows anyway; on the platform
	// it leaves out keys the person made in tenants.
	rows, err := m.DB.Query(r.Context(), `SELECT id,name,role,expires_at,COALESCE(last_used::text,''),scopes FROM auth_api_keys k WHERE user_id=$1 AND `+keyOfTenant(2)+` ORDER BY created_at DESC`, platform.CurrentUser(r).ID, int64(tenant.Of(r.Context())))
	if err != nil {
		platform.Error(w, 500, "Could not load API keys")
		return
	}
	defer rows.Close()
	out := []map[string]any{}
	for rows.Next() {
		var id, name, role, last string
		var expires time.Time
		var scopes []string
		if rows.Scan(&id, &name, &role, &expires, &last, &scopes) != nil {
			platform.Error(w, 500, "Could not read API keys")
			return
		}
		if scopes == nil {
			scopes = []string{}
		}
		out = append(out, map[string]any{"id": id, "name": name, "role": role, "expiresAt": expires, "lastUsed": last, "scopes": scopes})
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
		Scopes     []string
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
	if most := m.tenantKeyDays(r.Context()); most > 0 && in.Days > most {
		platform.Error(w, 400, "This tenant's security policy allows API keys of at most "+strconv.Itoa(most)+" days")
		return
	}
	scopes, ok := m.cleanScopes(in.Scopes)
	if !ok {
		platform.Error(w, 400, "Scopes are group:verb entries the API uses (see GET /api/auth/scopes), group:* or *:read; at most 50")
		return
	}
	// A key carries the assurance of the session that made it: a session
	// below what the key's role requires cannot mint a key to get around
	// the factor policy.
	var amr []string
	_ = m.DB.QueryRow(r.Context(), `SELECT amr FROM sessions WHERE token_hash=$1`, digest(cookieValue(r, "wmi_session"))).Scan(&amr)
	assurance, need := Assurance(amr), m.securityPolicy(r.Context()).required(in.Role)
	if assuranceRank[assurance] < assuranceRank[need] {
		platform.JSON(w, 403, map[string]any{"error": "Keys with this role need a session confirmed with " + map[string]string{"mfa": "a second factor", "phishing-resistant": "a passkey"}[need], "assurance": need, "stepUp": true, "operation": ""})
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
	_, err = tx.Exec(r.Context(), `INSERT INTO auth_api_keys(id,user_id,name,digest,role,expires_at,assurance,scopes) VALUES($1,$2,$3,$4,$5,$6,$7,$8)`, id, u.ID, in.Name, digest(token), in.Role, time.Now().Add(time.Duration(in.Days)*24*time.Hour), assurance, scopes)
	if err != nil {
		platform.Error(w, 500, "Could not create API key")
		return
	}
	if err = tx.Commit(r.Context()); err != nil {
		platform.Error(w, 500, "Could not create API key")
		return
	}
	auditAPIKey(m, r, "auth.api-key.create", id)
	platform.JSON(w, 201, map[string]string{"id": id, "key": token})
}
func (m *Module) removeAPIKey(w http.ResponseWriter, r *http.Request) {
	if !m.recent(w, r) {
		return
	}
	tag, err := m.DB.Exec(r.Context(), `DELETE FROM auth_api_keys k WHERE id=$1 AND user_id=$2 AND `+keyOfTenant(3), r.PathValue("id"), platform.CurrentUser(r).ID, int64(tenant.Of(r.Context())))
	if err != nil || tag.RowsAffected() == 0 {
		platform.Error(w, 404, "API key not found")
		return
	}
	auditAPIKey(m, r, "auth.api-key.revoke", r.PathValue("id"))
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

// revokeKeysSQL deletes a user's personal API keys: the keys they made
// themselves, not service-account or federated keys (audit 2026-11 M-7).
// Their logins with connected apps are made the same way and end with them.
const revokeKeysSQL = `WITH apps AS (DELETE FROM auth_app_grants WHERE user_id::text=$1) DELETE FROM auth_api_keys WHERE user_id::text=$1 AND source=''`

// revokePersonalKeys ends a user's personal API keys when their password
// is changed or reset, so a key minted from a stolen session does not
// outlive the recovery.
func revokePersonalKeys(ctx context.Context, tx pgx.Tx, id string) error {
	_, err := tx.Exec(ctx, revokeKeysSQL, id)
	return err
}

// auditAPIKey records an API key made or revoked in the platform's trail,
// with the tenant it was made in (a personal key acts only there), so the
// platform's trail says which tenant a key belongs to.
func auditAPIKey(m *Module, r *http.Request, action, id string) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(tenant.With(r.Context(), tenant.Platform)), 3*time.Second)
	defer cancel()
	_ = platform.WriteAudit(ctx, m.DB, platform.Entry(r, action, id, "success", map[string]any{"tenant": tenant.Of(r.Context()).String()}))
}
