package auth

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"github.com/jackc/pgx/v5/pgxpool"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"
	"wemanageit/internal/onboarding"
	"wemanageit/internal/platform"
	"wemanageit/internal/quickaccess"
	"wemanageit/internal/sections"
)

const schema = `
ALTER TABLE users ADD COLUMN IF NOT EXISTS auth_epoch bigint NOT NULL DEFAULT 0;
ALTER TABLE sessions ADD COLUMN IF NOT EXISTS authenticated_at timestamptz NOT NULL DEFAULT now();
CREATE TABLE IF NOT EXISTS auth_settings(singleton boolean PRIMARY KEY DEFAULT true CHECK(singleton),public_url text NOT NULL DEFAULT '',registration boolean NOT NULL DEFAULT false,approval boolean NOT NULL DEFAULT true);
INSERT INTO auth_settings(singleton) VALUES(true) ON CONFLICT DO NOTHING;
CREATE TABLE IF NOT EXISTS auth_providers(id uuid PRIMARY KEY,name text NOT NULL,kind text NOT NULL,issuer text NOT NULL,client_id text NOT NULL,secret text NOT NULL,enabled boolean NOT NULL DEFAULT false,version integer NOT NULL DEFAULT 1);
ALTER TABLE auth_providers ADD COLUMN IF NOT EXISTS directory jsonb NOT NULL DEFAULT '{}';
ALTER TABLE auth_providers ADD COLUMN IF NOT EXISTS last_sync timestamptz;
ALTER TABLE auth_providers ADD COLUMN IF NOT EXISTS sync_error text NOT NULL DEFAULT '';
CREATE TABLE IF NOT EXISTS auth_directory_users(user_id uuid PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,provider_id uuid NOT NULL REFERENCES auth_providers(id),subject text NOT NULL,directory_name text NOT NULL,last_seen timestamptz NOT NULL DEFAULT now(),UNIQUE(provider_id,subject));
CREATE TABLE IF NOT EXISTS auth_identities(id uuid PRIMARY KEY,user_id uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,provider_id uuid NOT NULL REFERENCES auth_providers(id),subject text NOT NULL,UNIQUE(provider_id,subject),UNIQUE(user_id,provider_id));
CREATE TABLE IF NOT EXISTS auth_totp(user_id uuid PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,secret text NOT NULL,last_step bigint NOT NULL DEFAULT -1);
CREATE TABLE IF NOT EXISTS auth_passkeys(id text PRIMARY KEY,user_id uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,name text NOT NULL,rp_id text NOT NULL,credential jsonb NOT NULL,created_at timestamptz NOT NULL DEFAULT now());
CREATE TABLE IF NOT EXISTS auth_recovery(user_id uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,digest text NOT NULL,PRIMARY KEY(user_id,digest));
CREATE TABLE IF NOT EXISTS auth_challenges(digest text PRIMARY KEY,user_id uuid REFERENCES users(id) ON DELETE CASCADE,purpose text NOT NULL,data text NOT NULL,expires_at timestamptz NOT NULL);
CREATE INDEX IF NOT EXISTS auth_challenge_expiry ON auth_challenges(expires_at);
CREATE TABLE IF NOT EXISTS auth_api_keys(id uuid PRIMARY KEY,user_id uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,name text NOT NULL,digest text UNIQUE NOT NULL,role text NOT NULL,expires_at timestamptz NOT NULL,last_used timestamptz,created_at timestamptz NOT NULL DEFAULT now());
`

type AuthSettings struct {
	PublicURL string `json:"publicURL"`
	// SignupMode is who may create an account without an invitation: none,
	// direct (the sign-in page's form), sso (through providers that allow
	// it) or both.
	SignupMode string `json:"signupMode"`
	// Registration is direct sign-up, kept for older clients: saving it
	// without a signupMode turns direct sign-up on or off.
	Registration bool `json:"registration"`
	Approval     bool `json:"approval"`
	// TrustedProxies are the reverse proxies whose X-Forwarded-For Core
	// believes (CIDRs, addresses, "private" or "cloudflare"), so sign-in
	// limits and the audit trail see clients rather than the proxy.
	// Omitted on save, they stay as they are.
	TrustedProxies []string `json:"trustedProxies"`
	// EnvironmentProxies are the ones TRUSTED_PROXIES adds (read-only).
	EnvironmentProxies []string `json:"environmentProxies,omitempty"`
	// ProxyWarning says this request came through a reverse proxy Core
	// does not trust (read-only).
	ProxyWarning string `json:"proxyWarning,omitempty"`
}

func New(ctx context.Context, db *pgxpool.Pool, vault *platform.Vault, setupToken string, secure bool) (*Module, error) {
	tx, err := db.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext(current_schema() || ':wmi.auth.schema'))`); err != nil {
		return nil, err
	}
	if _, err = tx.Exec(ctx, schema+resetSchema+profileSchema+identitySchema+policySchema+lifecycleSchema+assuranceSchema+privilegeSchema+permissionSchema+serviceSchema+accessKeySchema+federationSchema+scimSchema+samlSchema+signupSchema+releaseSchema+limitsSchema+usernameSchema+scopesSchema+desktopSchema+connectedAppsSchema+shareSchema+sections.Schema+quickaccess.Schema+onboarding.Schema); err != nil {
		return nil, err
	}
	if err = seedRoles(ctx, tx); err != nil {
		return nil, err
	}
	if err = tx.Commit(ctx); err != nil {
		return nil, err
	}
	hostCookies.Store(secure)
	m := &Module{DB: db, Vault: vault, SetupToken: setupToken, SecureCookie: secure}
	m.refreshProxies(ctx, true)
	return m, nil
}
func randomToken() string {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return base64.RawURLEncoding.EncodeToString(b)
}
func (m *Module) settings(ctx context.Context) (s AuthSettings, err error) {
	err = m.DB.QueryRow(ctx, `SELECT public_url,signup_mode,approval,trusted_proxies FROM auth_settings`).Scan(&s.PublicURL, &s.SignupMode, &s.Approval, &s.TrustedProxies)
	s.Registration = directSignup(s.SignupMode)
	return
}
func (m *Module) recent(w http.ResponseWriter, r *http.Request) bool {
	if byAccessKey(r) {
		return true
	}
	if r.Header.Get("Authorization") != "" {
		platform.Error(w, 403, "Use a browser session for account security changes")
		return false
	}
	session := cookieValue(r, platform.SessionCookie)
	if session == "" {
		platform.Error(w, 403, "Sign in again to change account security")
		return false
	}
	if r.Context().Value(stepUpOK{}) == true {
		return true
	}
	// A proof is single-use: remember it for the rest of this request, so
	// a handler that checks more than once doesn't ask again.
	if m.stepUpProof(r) {
		*r = *r.WithContext(context.WithValue(r.Context(), stepUpOK{}, true))
		return true
	}
	var valid bool
	err := m.DB.QueryRow(r.Context(), `SELECT EXISTS(SELECT 1 FROM sessions WHERE token_hash=$1 AND user_id=$2 AND authenticated_at>now()-interval '5 minutes' AND expires_at>now())`, digest(session), platform.CurrentUser(r).ID).Scan(&valid)
	if err != nil || !valid {
		stepUpRequired(w, r, "Confirm it's you to continue: verify with your second factor or password")
		return false
	}
	return true
}
func (m *Module) challenge(ctx context.Context, user, purpose string, data any) (string, error) {
	return m.challengeFor(ctx, user, purpose, data, 5*time.Minute)
}

// challengeFor stores a challenge that expires after ttl.
func (m *Module) challengeFor(ctx context.Context, user, purpose string, data any, ttl time.Duration) (string, error) {
	raw, err := json.Marshal(data)
	if err != nil {
		return "", err
	}
	token := randomToken()
	_, err = m.DB.Exec(ctx, `INSERT INTO auth_challenges VALUES($1,NULLIF($2,'')::uuid,$3,$4,now()+make_interval(secs=>$5))`, digest(token), user, purpose, m.Vault.Seal(string(raw)), ttl.Seconds())
	_, _ = m.DB.Exec(ctx, `DELETE FROM auth_challenges WHERE expires_at<now()`)
	return token, err
}
func (m *Module) readChallenge(ctx context.Context, token, purpose string, out any, consume bool) (string, error) {
	if len(token) != 43 {
		return "", errors.New("invalid challenge")
	}
	var user, data string
	query := `SELECT COALESCE(user_id::text,''),data FROM auth_challenges WHERE digest=$1 AND purpose=$2 AND expires_at>now()`
	if consume {
		query = `DELETE FROM auth_challenges WHERE digest=$1 AND purpose=$2 AND expires_at>now() RETURNING COALESCE(user_id::text,''),data`
	}
	err := m.DB.QueryRow(ctx, query, digest(token), purpose).Scan(&user, &data)
	if err != nil {
		return "", err
	}
	plain, err := m.Vault.Open(data)
	if err != nil {
		return "", err
	}
	if out != nil {
		err = json.Unmarshal([]byte(plain), out)
	}
	return user, err
}
func (m *Module) cookie(w http.ResponseWriter, name, value string, age int, lax bool) {
	mode := http.SameSiteStrictMode
	if lax {
		mode = http.SameSiteLaxMode
	}
	m.setCookie(w, name, value, age, mode)
}
func (m *Module) currentUser(ctx context.Context, id string) (u platform.User, err error) {
	err = m.DB.QueryRow(ctx, `SELECT id,username,role FROM users WHERE id=$1 AND status='active' AND (expires_at IS NULL OR expires_at>now())`, id).Scan(&u.ID, &u.Username, &u.Role)
	return
}
func (m *Module) factors(ctx context.Context, id string) (totp, passkey bool, err error) {
	err = m.DB.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM auth_totp WHERE user_id=$1),EXISTS(SELECT 1 FROM auth_passkeys WHERE user_id=$1)`, id).Scan(&totp, &passkey)
	return
}

type epochProof struct{}
type loginProof struct {
	Epoch    int64
	AMR      []string `json:",omitempty"`
	Provider string   `json:",omitempty"`
	SID      string   `json:",omitempty"`
}

type ssoSID struct{}

// resume restores a sign-in's methods and provider for its second factor.
func (p loginProof) resume(ctx context.Context, method string) context.Context {
	ctx = context.WithValue(context.WithValue(ctx, epochProof{}, p.Epoch), factorProof{}, true)
	if p.Provider != "" {
		ctx = context.WithValue(ctx, viaProvider{}, p.Provider)
	}
	if p.SID != "" {
		ctx = context.WithValue(ctx, ssoSID{}, p.SID)
	}
	return withAMR(withAMR(ctx, p.AMR...), method)
}

func (m *Module) primary(w http.ResponseWriter, r *http.Request, u platform.User, redirect bool) {
	var proof loginProof
	var totp, passkey bool
	err := m.DB.QueryRow(r.Context(), `SELECT auth_epoch,EXISTS(SELECT 1 FROM auth_totp WHERE user_id=$1),EXISTS(SELECT 1 FROM auth_passkeys WHERE user_id=$1) FROM users WHERE id=$1 AND status='active'`, u.ID).Scan(&proof.Epoch, &totp, &passkey)
	if expected, ok := r.Context().Value(epochProof{}).(int64); ok && expected != proof.Epoch {
		platform.Error(w, 401, "Account security changed; sign in again")
		return
	}
	r = r.WithContext(context.WithValue(r.Context(), epochProof{}, proof.Epoch))
	if err != nil {
		platform.Error(w, 500, "Could not check account security")
		return
	}
	proof.AMR = amrOf(r.Context())
	proof.Provider, _ = r.Context().Value(viaProvider{}).(string)
	proof.SID, _ = r.Context().Value(ssoSID{}).(string)
	if totp || passkey {
		token, err := m.challenge(r.Context(), u.ID, "login", proof)
		if err != nil {
			platform.Error(w, 500, "Could not start second factor")
			return
		}
		m.cookie(w, "wmi_challenge", token, 300, false)
		if redirect {
			http.Redirect(w, r, "/?auth=mfa", 303)
		} else {
			platform.JSON(w, 202, map[string]bool{"mfaRequired": true, "totp": totp, "passkey": passkey})
		}
		return
	}
	m.complete(w, r, u, redirect)
}
func (m *Module) complete(w http.ResponseWriter, r *http.Request, u platform.User, redirect bool) {
	r = r.WithContext(platform.WithUser(r.Context(), u))
	m.cookie(w, "wmi_challenge", "", -1, false)
	if !m.issueSession(w, r, u) {
		return
	}
	platform.Audit(m.DB, r, "auth.login", u.ID, "success")
	if redirect {
		// A guest who signed in for an app goes back to it.
		if app, ok := r.Context().Value(appReturn{}).(string); ok && app != "" {
			http.Redirect(w, r, "/apps/"+app+"/", 303)
			return
		}
		http.Redirect(w, r, "/?auth=success", 303)
		return
	}
	platform.JSON(w, 200, u)
}
func (m *Module) RegisterSecurity(private, public *http.ServeMux) {
	m.registerDesktop(private, public)
	m.registerConnectedApps(private, public)
	public.HandleFunc("POST /api/auth/register", m.registerUser)
	public.HandleFunc("POST /api/auth/password-reset", m.requestReset)
	public.HandleFunc("POST /api/auth/password-reset/confirm", m.confirmReset)
	private.HandleFunc("GET /api/me/account", m.account)
	private.HandleFunc("PUT /api/me/email", m.setEmail)
	private.HandleFunc("PUT /api/users/{id}/email", m.setUserEmail)
	private.HandleFunc("PUT /api/users/{id}/username", m.setUsername)
	private.HandleFunc("POST /api/users/{id}/mfa/reset", m.resetMFA)
	private.HandleFunc("GET /api/authentication/mail", m.getMail)
	private.HandleFunc("PUT /api/authentication/mail", m.saveMail)
	private.HandleFunc("POST /api/authentication/mail/test", m.testMail)
	public.HandleFunc("POST /api/auth/directory/{id}/login", m.directoryLogin)
	private.HandleFunc("POST /api/authentication/providers/{id}/sync", m.syncDirectoryHTTP)
	public.HandleFunc("GET /api/auth/challenge", m.challengeStatus)
	public.HandleFunc("POST /api/auth/factor/totp", m.loginTOTP)
	public.HandleFunc("POST /api/auth/factor/passkey/begin", m.beginPasskeyLogin)
	public.HandleFunc("POST /api/auth/factor/passkey/finish", m.finishPasskeyLogin)
	public.HandleFunc("POST /api/auth/providers/{id}/start", m.startProvider)
	public.HandleFunc("GET /auth/callback/{id}", m.providerCallback)
	private.HandleFunc("GET /api/me/security", m.securityInfo)
	private.HandleFunc("POST /api/me/totp/begin", m.beginTOTP)
	private.HandleFunc("POST /api/me/totp/finish", m.finishTOTP)
	private.HandleFunc("DELETE /api/me/totp", m.removeTOTP)
	private.HandleFunc("POST /api/me/passkeys/begin", m.beginPasskey)
	private.HandleFunc("POST /api/me/passkeys/finish", m.finishPasskey)
	private.HandleFunc("DELETE /api/me/passkeys/{id}", m.removePasskey)
	private.HandleFunc("POST /api/me/recovery", m.resetRecovery)
	private.HandleFunc("GET /api/me/api-keys", m.apiKeys)
	private.HandleFunc("POST /api/me/api-keys", m.createAPIKey)
	private.HandleFunc("DELETE /api/me/api-keys/{id}", m.removeAPIKey)
	private.HandleFunc("POST /api/me/identities/{id}/link", m.linkProvider)
	private.HandleFunc("GET /api/me/identities/conflict", m.myLinkConflict)
	private.HandleFunc("POST /api/me/identities/conflict/move", m.moveMyConflict)
	private.HandleFunc("POST /api/authentication/identities/move", m.adminMoveIdentity)
	private.HandleFunc("POST /api/authentication/users/{id}/identities/{provider}/release", m.releaseIdentity)
	private.HandleFunc("POST /api/me/directory/{id}/link", m.linkDirectory)
	private.HandleFunc("DELETE /api/me/identities/{id}", m.unlinkProvider)
	private.HandleFunc("GET /api/authentication/settings", m.getSettings)
	private.HandleFunc("PUT /api/authentication/settings", m.saveSettings)
	private.HandleFunc("GET /api/authentication/providers", m.listProviders)
	private.HandleFunc("POST /api/authentication/providers", m.saveProvider)
	private.HandleFunc("PUT /api/authentication/providers/{id}", m.saveProvider)
	private.HandleFunc("GET /api/authentication/users", m.authUsers)
	private.HandleFunc("PUT /api/authentication/users/{id}", m.userStatus)
	private.HandleFunc("PUT /api/authentication/users/{id}/role", m.setRole)
	private.HandleFunc("GET /api/authentication/users/{id}/access", m.userAccess)
	private.HandleFunc("DELETE /api/authentication/users/{id}/sessions", m.revokeUserSessions)
	private.HandleFunc("GET /api/authentication/mappings", m.listMappings)
	private.HandleFunc("POST /api/authentication/mappings", m.saveMapping)
	private.HandleFunc("DELETE /api/authentication/mappings/{id}", m.removeMapping)
	private.HandleFunc("POST /api/authentication/mappings/simulate", m.simulateMappings)
	private.HandleFunc("POST /api/authentication/providers/{id}/reconcile", m.reconcileMappings)
	private.HandleFunc("GET /api/authentication/providers/{id}/access-hints", m.accessHints)
	private.HandleFunc("GET /api/authentication/providers/{id}/renames", m.renamePreview)
	private.HandleFunc("POST /api/authentication/providers/{id}/renames", m.applyRenames)
	public.HandleFunc("POST /api/auth/route", m.routeProvider)
	public.HandleFunc("GET /api/auth/invitations/{token}", m.invitationInfo)
	public.HandleFunc("POST /api/auth/invitations/{token}/accept", m.acceptInvitation)
	public.HandleFunc("POST /api/auth/invitations/{token}/start", m.startInvitation)
	private.HandleFunc("POST /api/authentication/providers/{id}/check", m.checkProvider)
	private.HandleFunc("POST /api/authentication/providers/{id}/test", m.testProvider)
	private.HandleFunc("PUT /api/authentication/providers/{id}/rotation", m.stageSecret)
	private.HandleFunc("DELETE /api/authentication/providers/{id}/rotation", m.discardSecret)
	private.HandleFunc("POST /api/authentication/providers/{id}/rotation/promote", m.promoteSecret)
	private.HandleFunc("POST /api/authentication/providers/{id}/rotation/rollback", m.rollbackSecret)
	private.HandleFunc("POST /api/authentication/providers/{id}/migrations/preview", m.previewMigration)
	private.HandleFunc("POST /api/authentication/providers/{id}/migrations", m.applyMigration)
	private.HandleFunc("GET /api/authentication/providers/{id}/migrations", m.listMigrations)
	private.HandleFunc("POST /api/authentication/migrations/{id}/rollback", m.rollbackMigration)
	private.HandleFunc("POST /api/authentication/mappings/{id}/approve", m.approveMapping)
	private.HandleFunc("GET /api/authentication/mappings/versions", m.mappingVersions)
	private.HandleFunc("POST /api/authentication/mappings/versions/{id}/restore", m.restoreMappings)
	private.HandleFunc("GET /api/authentication/invitations", m.listInvitations)
	private.HandleFunc("POST /api/authentication/invitations", m.createInvitation)
	private.HandleFunc("DELETE /api/authentication/invitations/{id}", m.revokeInvitation)
	private.HandleFunc("GET /api/authentication/access", m.resourceAccess)
	private.HandleFunc("PUT /api/authentication/users/{id}/owner", m.setOwner)
	private.HandleFunc("DELETE /api/authentication/users/{id}", m.deleteUser)
	private.HandleFunc("POST /api/authentication/offboarding/preview", m.previewOffboarding)
	private.HandleFunc("POST /api/authentication/offboarding", m.offboard)
	private.HandleFunc("GET /api/authentication/lifecycle", m.lifecycle)
	private.HandleFunc("GET /api/authentication/reviews", m.reviews)
	private.HandleFunc("POST /api/authentication/reviews", m.createReview)
	private.HandleFunc("GET /api/authentication/reviews/{id}", m.review)
	private.HandleFunc("POST /api/authentication/reviews/{id}/close", m.closeReview)
	private.HandleFunc("PUT /api/authentication/reviews/{id}/items/{user}", m.decideReview)
	private.HandleFunc("GET /api/me/reviews", m.myReviews)
	private.HandleFunc("GET /api/authentication/policy", m.getPolicy)
	private.HandleFunc("PUT /api/authentication/policy", m.savePolicy)
	private.HandleFunc("GET /api/authentication/policy/history", m.policyHistory)
	private.HandleFunc("GET /api/authentication/security-summary", m.securitySummary)
	private.HandleFunc("GET /api/authentication/sessions", m.allSessions)
	private.HandleFunc("DELETE /api/authentication/sessions/{id}", m.revokeSession)
	private.HandleFunc("PUT /api/authentication/users/{id}/emergency", m.setEmergency)
	private.HandleFunc("GET /api/authentication/elevations", m.listElevations)
	private.HandleFunc("POST /api/authentication/elevations/{id}/decision", m.decideElevation)
	private.HandleFunc("GET /api/me/elevations", m.myElevations)
	private.HandleFunc("POST /api/me/elevations", m.requestElevation)
	private.HandleFunc("POST /api/me/elevations/{id}/activate", m.activateElevation)
	private.HandleFunc("DELETE /api/me/elevations/{id}", m.endElevation)
	private.HandleFunc("GET /api/me/assurance", m.sessionAssurance)
	private.HandleFunc("POST /api/me/step-up", m.beginStepUp)
	private.HandleFunc("POST /api/me/step-up/finish", m.finishStepUp)
	public.HandleFunc("POST /api/auth/passkey/begin", m.beginPasswordless)
	public.HandleFunc("POST /api/auth/passkey/finish", m.finishPasswordless)
	public.HandleFunc("POST /auth/backchannel/{id}", m.backchannelLogout)
	private.HandleFunc("GET /api/me/sessions", m.mySessions)
	private.HandleFunc("DELETE /api/me/sessions/{id}", m.revokeMySession)
	private.HandleFunc("GET /api/iam/settings", m.getAccessSettings)
	private.HandleFunc("PUT /api/iam/settings", m.saveAccessSettings)
	private.HandleFunc("GET /api/iam/catalog", m.accessCatalog)
	private.HandleFunc("GET /api/iam/principals", m.findPrincipal)
	private.HandleFunc("GET /api/iam/groups", m.listGroups)
	private.HandleFunc("POST /api/iam/groups", m.saveGroup)
	private.HandleFunc("PUT /api/iam/groups/{id}", m.saveGroup)
	private.HandleFunc("DELETE /api/iam/groups/{id}", m.removeGroup)
	private.HandleFunc("GET /api/iam/groups/{id}/members", m.groupMembers)
	private.HandleFunc("PUT /api/iam/groups/{id}/members/{user}", m.addMember)
	private.HandleFunc("DELETE /api/iam/groups/{id}/members/{user}", m.removeMember)
	private.HandleFunc("GET /api/iam/permissions", m.listPermissions)
	private.HandleFunc("POST /api/iam/permissions", m.grantPermission)
	private.HandleFunc("DELETE /api/iam/permissions/{id}", m.revokePermission)
	private.HandleFunc("GET /api/iam/roles", m.listRoles)
	private.HandleFunc("POST /api/iam/roles", m.saveRole)
	private.HandleFunc("PUT /api/iam/roles/{id}", m.saveRole)
	private.HandleFunc("DELETE /api/iam/roles/{id}", m.removeRole)
	private.HandleFunc("POST /api/iam/roles/{id}/assignments", m.assignRole)
	private.HandleFunc("DELETE /api/iam/roles/{id}/assignments/{principal}", m.unassignRole)
	private.HandleFunc("PUT /api/iam/users/{id}/super-admin", m.setSuperAdmin)
	private.HandleFunc("PUT /api/iam/users/{id}/devops", m.setDevOps)
	private.HandleFunc("GET /api/iam/users/{id}/effective", m.effectiveAccess)
	private.HandleFunc("GET /api/iam/access", m.resourceHolders)
	private.HandleFunc("GET /api/iam/users/{id}/trace", m.accessTrace)
	private.HandleFunc("GET /api/iam/service-accounts", m.listServiceAccounts)
	private.HandleFunc("POST /api/iam/service-accounts", m.saveServiceAccount)
	private.HandleFunc("PUT /api/iam/service-accounts/{id}", m.saveServiceAccount)
	private.HandleFunc("GET /api/iam/service-accounts/{id}/keys", m.serviceKeys)
	private.HandleFunc("POST /api/iam/service-accounts/{id}/keys", m.createServiceKey)
	private.HandleFunc("POST /api/iam/service-accounts/{id}/keys/{key}/rotate", m.rotateServiceKey)
	private.HandleFunc("DELETE /api/iam/service-accounts/{id}/keys/{key}", m.revokeServiceKey)
	private.HandleFunc("GET /api/iam/jwt-issuers", m.listIssuers)
	private.HandleFunc("POST /api/iam/jwt-issuers", m.saveIssuer)
	private.HandleFunc("PUT /api/iam/jwt-issuers/{id}", m.saveIssuer)
	private.HandleFunc("DELETE /api/iam/jwt-issuers/{id}", m.removeIssuer)
	private.HandleFunc("POST /api/iam/jwt-issuers/{id}/test", m.testIssuer)
	private.HandleFunc("GET /api/iam/jwt-issuers/{id}/revocations", m.revocations)
	private.HandleFunc("POST /api/iam/jwt-issuers/{id}/revocations", m.revoke)
	public.HandleFunc("POST /api/auth/federation/token", m.exchange)
	private.HandleFunc("GET /api/iam/scim", m.listConnectors)
	private.HandleFunc("POST /api/iam/scim", m.saveConnector)
	private.HandleFunc("PUT /api/iam/scim/{id}", m.saveConnector)
	private.HandleFunc("DELETE /api/iam/scim/{id}", m.removeConnector)
	private.HandleFunc("POST /api/iam/scim/{id}/token", m.rotateConnector)
	private.HandleFunc("GET /api/iam/scim/{id}/report", m.connectorReport)
	m.RegisterSCIM(public)
	public.HandleFunc("GET /auth/saml/{id}/metadata", m.samlMetadata)
	public.HandleFunc("POST /auth/saml/{id}/acs", m.samlACS)
	public.HandleFunc("GET /auth/saml/{id}/finish", m.samlFinish)
	private.HandleFunc("POST /api/authentication/providers/{id}/saml/refresh", m.refreshSAML)
}
func validOrigin(raw string) bool {
	u, err := url.Parse(raw)
	return err == nil && u.Hostname() != "" && net.ParseIP(u.Hostname()) == nil && u.User == nil && u.RawQuery == "" && u.Fragment == "" && u.Opaque == "" && u.RawPath == "" && u.Path == "" && !strings.ContainsAny(raw, "\\ \r\n") && (u.Scheme == "https" || (u.Scheme == "http" && (u.Hostname() == "localhost" || u.Hostname() == "127.0.0.1")))
}
func (m *Module) getSettings(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	s, err := m.settings(r.Context())
	if err != nil {
		platform.Error(w, 500, "Could not load authentication settings")
		return
	}
	platform.JSON(w, 200, m.withProxyInfo(r, s))
}

// withProxyInfo adds the environment's trusted proxies and any warning
// about this request's proxy, for administrators.
func (m *Module) withProxyInfo(r *http.Request, s AuthSettings) AuthSettings {
	m.refreshProxies(r.Context(), false)
	s.EnvironmentProxies = platform.EnvTrustedProxies()
	s.ProxyWarning = platform.ProxyWarning(r)
	if err := platform.TrustedProxiesError(); err != nil {
		s.ProxyWarning = strings.TrimSpace("TRUSTED_PROXIES is ignored: " + err.Error() + ". " + s.ProxyWarning)
	}
	return s
}

// validProxies checks a trusted proxy list and returns it trimmed.
func validProxies(list []string) ([]string, error) {
	if len(list) > 100 {
		return nil, errors.New("List at most 100 trusted proxies")
	}
	out := []string{}
	for _, p := range list {
		if p = strings.TrimSpace(p); p == "" {
			continue
		}
		if len(p) > 64 {
			return nil, errors.New("Enter each trusted proxy as an address or CIDR")
		}
		out = append(out, p)
	}
	if _, err := platform.ParseTrustedProxies(out); err != nil {
		return nil, err
	}
	return out, nil
}
func (m *Module) saveSettings(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") || !m.recent(w, r) {
		return
	}
	var s AuthSettings
	if !platform.Decode(w, r, &s) {
		return
	}
	s.PublicURL = strings.TrimRight(s.PublicURL, "/")
	if s.PublicURL != "" && !validOrigin(s.PublicURL) {
		platform.Error(w, 400, "Use the exact public HTTPS origin (HTTP localhost is allowed for development)")
		return
	}
	tx, err := m.DB.Begin(r.Context())
	if err != nil {
		platform.Error(w, 500, "Could not save settings")
		return
	}
	defer tx.Rollback(r.Context())
	var old string
	var previous AuthSettings
	if err = tx.QueryRow(r.Context(), `SELECT public_url,signup_mode,approval,trusted_proxies FROM auth_settings FOR UPDATE`).Scan(&old, &previous.SignupMode, &previous.Approval, &previous.TrustedProxies); err != nil {
		platform.Error(w, 500, "Could not save settings")
		return
	}
	previous.Registration = directSignup(previous.SignupMode)
	s.EnvironmentProxies, s.ProxyWarning = nil, ""
	if s.TrustedProxies == nil {
		s.TrustedProxies = previous.TrustedProxies
	} else if s.TrustedProxies, err = validProxies(s.TrustedProxies); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	if s.SignupMode == "" {
		s.SignupMode = legacyMode(previous.SignupMode, s.Registration)
	} else if err = validSignupMode(s.SignupMode); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	s.Registration = directSignup(s.SignupMode)
	if s.PublicURL != old {
		var count int
		if err = tx.QueryRow(r.Context(), `SELECT count(*) FROM auth_passkeys`).Scan(&count); err != nil || count > 0 {
			platform.Error(w, 409, "Remove registered passkeys before changing the public origin")
			return
		}
		if _, err = tx.Exec(r.Context(), `DELETE FROM auth_challenges`); err != nil {
			platform.Error(w, 500, "Could not clear sign-in challenges")
			return
		}
	}
	if _, err = tx.Exec(r.Context(), `UPDATE auth_settings SET public_url=$1,registration=$2,approval=$3,signup_mode=$4,trusted_proxies=$5`, s.PublicURL, s.Registration, s.Approval, s.SignupMode, s.TrustedProxies); err != nil {
		platform.Error(w, 500, "Could not save settings")
		return
	}
	previous.PublicURL = old
	if err = platform.AuditTx(r.Context(), tx, r, "auth.settings", "workspace", "success", previous, s); err != nil {
		platform.Error(w, 500, "Could not save settings")
		return
	}
	if err = tx.Commit(r.Context()); err != nil {
		platform.Error(w, 500, "Could not save settings")
		return
	}
	m.refreshProxies(r.Context(), true)
	platform.JSON(w, 200, m.withProxyInfo(r, s))
}
