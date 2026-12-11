package auth

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"github.com/go-webauthn/webauthn/protocol"
	wa "github.com/go-webauthn/webauthn/webauthn"
	"golang.org/x/crypto/bcrypt"
	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
)

// Authentication assurance. Every session records how it was proven (its
// AMR: pwd, otp, hwk for a passkey, rec for a recovery code, sso, and
// idp-mfa or idp-phr when a provider's trust policy accepts the provider's
// own claims). A security policy says which roles need a second factor or
// a phishing-resistant one; a session below that can only manage its own
// security until it steps up. Step-up proves the person again inside the
// app and yields a short-lived proof bound to one operation on this
// session, used once.
const assuranceSchema = `
ALTER TABLE auth_settings ADD COLUMN IF NOT EXISTS policy jsonb NOT NULL DEFAULT '{}';
ALTER TABLE sessions ADD COLUMN IF NOT EXISTS amr text[] NOT NULL DEFAULT '{}';
ALTER TABLE sessions ADD COLUMN IF NOT EXISTS provider_id uuid;
ALTER TABLE sessions ADD COLUMN IF NOT EXISTS sso_sid text NOT NULL DEFAULT '';
ALTER TABLE sessions ADD COLUMN IF NOT EXISTS privilege_epoch bigint NOT NULL DEFAULT 0;
ALTER TABLE sessions ADD COLUMN IF NOT EXISTS step_up_at timestamptz;
ALTER TABLE sessions ADD COLUMN IF NOT EXISTS previous_hash text;
ALTER TABLE sessions ADD COLUMN IF NOT EXISTS rotated_at timestamptz;
CREATE INDEX IF NOT EXISTS sessions_previous ON sessions(previous_hash) WHERE previous_hash IS NOT NULL;
ALTER TABLE users ADD COLUMN IF NOT EXISTS privilege_epoch bigint NOT NULL DEFAULT 0;
ALTER TABLE users ADD COLUMN IF NOT EXISTS emergency_verified_at timestamptz;
ALTER TABLE auth_passkeys ADD COLUMN IF NOT EXISTS passwordless boolean NOT NULL DEFAULT false;
ALTER TABLE auth_api_keys ADD COLUMN IF NOT EXISTS assurance text NOT NULL DEFAULT 'single';
ALTER TABLE auth_passkeys ADD COLUMN IF NOT EXISTS last_used timestamptz;
CREATE TABLE IF NOT EXISTS auth_logout_tokens(jti text PRIMARY KEY,provider_id uuid NOT NULL,expires_at timestamptz NOT NULL);
CREATE TABLE IF NOT EXISTS auth_devices(user_id uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,fingerprint text NOT NULL,address text NOT NULL,
 first_seen timestamptz NOT NULL DEFAULT now(),last_seen timestamptz NOT NULL DEFAULT now(),PRIMARY KEY(user_id,fingerprint,address));
`

// SecurityPolicy is the instance's assurance and session policy.
type SecurityPolicy struct {
	// SessionHours is a session's absolute lifetime (1–720, default 12);
	// IdleMinutes ends sessions idle that long (0 never, else 5–1440).
	SessionHours int `json:"sessionHours"`
	IdleMinutes  int `json:"idleMinutes"`
	// MFARoles need a second factor (or trusted provider MFA);
	// PhishingResistantRoles need a passkey (or a trusted provider's
	// phishing-resistant method).
	MFARoles               []string `json:"mfaRoles"`
	PhishingResistantRoles []string `json:"phishingResistantRoles"`
	// Passwordless allows passkeys registered for it to sign in alone.
	Passwordless bool `json:"passwordless"`
	// StepUpOperations need a step-up (or a sign-in within five minutes)
	// on browser sessions, as METHOD and catalog path.
	StepUpOperations []string `json:"stepUpOperations"`
	// TwoPersonAdmin requires two approvers for administrator elevation.
	TwoPersonAdmin bool `json:"twoPersonAdmin"`
	// MaxElevationMinutes bounds temporary elevation (15–480).
	MaxElevationMinutes int `json:"maxElevationMinutes"`
	// HistoryDays keeps policy change history (30–3650).
	HistoryDays int `json:"historyDays"`
}

// DefaultStepUp lists destructive operations that need a step-up by
// default: restores and deletion of backups.
var DefaultStepUp = []string{
	"POST /api/backup-restores/{id}/run", "POST /api/backup-repositories/{id}/restore", "DELETE /api/backup-repositories/{id}",
	"DELETE /api/backups/{name}", "DELETE /api/backup-snapshots/{id}", "POST /api/proxmox/{id}/backups/restore", "POST /api/kubernetes-protection/{plan}/restore",
	// Compliance: settings, policy deletion, running fixes, baselines and
	// privileged tool assignments (kube-bench, Lynis, OpenSCAP run as root).
	"PUT /api/compliance/settings", "DELETE /api/compliance/policies/{id}", "POST /api/compliance/plans/{id}/run", "DELETE /api/compliance/baselines/{id}",
	"POST /api/compliance/assignments", "PUT /api/compliance/assignments/{id}",
	// Vulnerabilities: deleting a remediation plan with its run history.
	"DELETE /api/vulnerabilities/plans/{id}",
}

func (p *SecurityPolicy) defaults(fresh bool) {
	if p.SessionHours == 0 {
		p.SessionHours = 12
	}
	if p.MaxElevationMinutes == 0 {
		p.MaxElevationMinutes = 240
	}
	if p.HistoryDays == 0 {
		p.HistoryDays = 400
	}
	if fresh {
		p.StepUpOperations = append([]string{}, DefaultStepUp...)
		p.TwoPersonAdmin = true
	}
	for _, list := range []*[]string{&p.MFARoles, &p.PhishingResistantRoles, &p.StepUpOperations} {
		if *list == nil {
			*list = []string{}
		}
	}
}

func (p *SecurityPolicy) validate(ops []Operation) error {
	switch {
	case p.SessionHours < 1 || p.SessionHours > 720:
		return errors.New("Sessions last 1–720 hours")
	case p.IdleMinutes != 0 && (p.IdleMinutes < 5 || p.IdleMinutes > 1440):
		return errors.New("End idle sessions after 5–1440 minutes, or never")
	case p.MaxElevationMinutes < 15 || p.MaxElevationMinutes > 480:
		return errors.New("Elevation lasts at most 15–480 minutes")
	case p.HistoryDays < 30 || p.HistoryDays > 3650:
		return errors.New("Keep policy history 30–3650 days")
	case len(p.StepUpOperations) > 200:
		return errors.New("List at most 200 step-up operations")
	}
	for _, r := range append(append([]string{}, p.MFARoles...), p.PhishingResistantRoles...) {
		if roleRank(r) == 0 {
			return errors.New("Require factors for viewer, operator or admin")
		}
	}
	for _, op := range p.StepUpOperations {
		method, path, ok := strings.Cut(op, " ")
		if !ok {
			return fmt.Errorf("%q is not METHOD /path", op)
		}
		if ops != nil {
			if _, found := findOperation(ops, method, path); !found {
				return fmt.Errorf("%q is not an API operation", op)
			}
		}
	}
	return nil
}

// securityPolicy reads the policy, with defaults for anything unset.
// Every request reads it, so it is cached for a few seconds; saving it
// clears the cache.
func (m *Module) securityPolicy(ctx context.Context) SecurityPolicy {
	// A process-wide cache of platform settings: filled as the platform, so a
	// request confined to a tenant never fills it (docs/TENANCY.md, Caches).
	ctx = tenant.AsPlatform(ctx)
	m.policyMu.Lock()
	defer m.policyMu.Unlock()
	if time.Since(m.policyAt) < 5*time.Second {
		return m.policyVal
	}
	var raw []byte
	var p SecurityPolicy
	if err := m.DB.QueryRow(ctx, `SELECT policy FROM auth_settings`).Scan(&raw); err != nil {
		// Unreadable policy never relaxes anything: keep the last one.
		if !m.policyAt.IsZero() {
			return m.policyVal
		}
	}
	fresh := len(raw) == 0 || string(raw) == "{}"
	_ = json.Unmarshal(raw, &p)
	p.defaults(fresh)
	m.policyVal, m.policyAt = p, time.Now()
	return p
}

func (m *Module) getPolicy(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	platform.JSON(w, 200, m.securityPolicy(r.Context()))
}

func (m *Module) savePolicy(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") || !m.recent(w, r) {
		return
	}
	var p SecurityPolicy
	if !platform.Decode(w, r, &p) {
		return
	}
	p.defaults(false)
	var ops []Operation
	if m.Operations != nil {
		ops = m.Operations()
	}
	if err := p.validate(ops); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	// Requiring factors for administrators nobody has enrolled would lock
	// every administrator into self-service until they enroll; allowed,
	// but only while someone can still satisfy it.
	if slices.Contains(p.PhishingResistantRoles, "admin") {
		var ok bool
		_ = m.DB.QueryRow(r.Context(), `SELECT EXISTS(SELECT 1 FROM users u JOIN auth_passkeys k ON k.user_id=u.id WHERE u.role='admin' AND u.status='active')`).Scan(&ok)
		if !ok {
			platform.Error(w, 409, "No active administrator has a passkey yet: register one before requiring passkeys for administrators")
			return
		}
	}
	before := m.securityPolicy(r.Context())
	raw, _ := json.Marshal(p)
	if _, err := m.DB.Exec(r.Context(), `UPDATE auth_settings SET policy=$1`, raw); err != nil {
		platform.Error(w, 500, "Could not save the policy")
		return
	}
	m.policyMu.Lock()
	m.policyAt = time.Time{}
	m.policyMu.Unlock()
	m.history(r, "security-policy", "instance", before, p)
	platform.Audit(m.DB, r, "auth.policy.save", "instance", "success")
	platform.JSON(w, 200, p)
}

// Assurance names how strongly a session was proven.
func Assurance(amr []string) string {
	switch {
	case slices.Contains(amr, "hwk") || slices.Contains(amr, "idp-phr"):
		return "phishing-resistant"
	case slices.Contains(amr, "otp") || slices.Contains(amr, "rec") || slices.Contains(amr, "idp-mfa"):
		return "mfa"
	}
	return "single"
}

var assuranceRank = map[string]int{"single": 0, "mfa": 1, "phishing-resistant": 2}

// required is the assurance a role needs under the policy.
func (p SecurityPolicy) required(role string) string {
	switch {
	case slices.Contains(p.PhishingResistantRoles, role):
		return "phishing-resistant"
	case slices.Contains(p.MFARoles, role):
		return "mfa"
	}
	return "single"
}

type amrKey struct{}
type stepUpOK struct{}

// withAMR adds proven methods to a sign-in in progress.
func withAMR(ctx context.Context, methods ...string) context.Context {
	have, _ := ctx.Value(amrKey{}).([]string)
	out := append([]string{}, have...)
	for _, m := range methods {
		if m != "" && !slices.Contains(out, m) {
			out = append(out, m)
		}
	}
	return context.WithValue(ctx, amrKey{}, out)
}

func amrOf(ctx context.Context) []string {
	out, _ := ctx.Value(amrKey{}).([]string)
	if out == nil {
		out = []string{}
	}
	return out
}

// providerAssurance turns a provider's claims into AMR entries, only when
// the provider's trust policy accepts them and the authentication is
// fresh enough. Missing or untrusted claims add nothing.
func providerAssurance(p ProviderPolicy, claims map[string]any) []string {
	if !p.TrustMFA {
		return nil
	}
	if p.MaxAuthAgeMinutes > 0 {
		at, ok := claims["auth_time"].(float64)
		if !ok || time.Since(time.Unix(int64(at), 0)) > time.Duration(p.MaxAuthAgeMinutes)*time.Minute {
			return nil
		}
	}
	values := []string{}
	if acr, ok := claims["acr"].(string); ok {
		values = append(values, acr)
	}
	if list, ok := claims["amr"].([]any); ok {
		for _, v := range list {
			if s, ok := v.(string); ok {
				values = append(values, s)
			}
		}
	}
	out := []string{}
	for _, v := range values {
		if slices.Contains(p.PhishingResistantValues, v) {
			out = append(out, "idp-phr", "idp-mfa")
		} else if slices.Contains(p.MFAValues, v) {
			out = append(out, "idp-mfa")
		}
	}
	return out
}

// restricted reports whether a session below the required assurance may
// still make this request: it may manage its own account security and
// step up, nothing else.
func restricted(path string) bool {
	return !(path == "/api/me" || strings.HasPrefix(path, "/api/me/") || strings.HasPrefix(path, "/api/auth/"))
}

// stepUpProof checks a step-up proof for this exact request on this
// session and consumes it.
func (m *Module) stepUpProof(r *http.Request) bool {
	token := r.Header.Get("X-WMI-Step-Up")
	if token == "" {
		return false
	}
	var proof struct{ Session, Operation string }
	if _, err := m.readChallenge(r.Context(), token, "step-up-proof", &proof, true); err != nil {
		return false
	}
	return proof.Session == digest(cookieValue(r, "wmi_session")) && proof.Operation == r.Method+" "+r.URL.Path
}

// stepUpRequired answers 403 with what the browser needs to step up.
func stepUpRequired(w http.ResponseWriter, r *http.Request, message string) {
	platform.JSON(w, 403, map[string]any{"error": message, "stepUp": true, "operation": r.Method + " " + r.URL.Path})
}

// StepUpInput begins a step-up for an operation (METHOD /path), or with no
// operation, to raise the session's assurance.
type StepUpInput struct {
	Operation string `json:"operation"`
}

type stepUpFlow struct {
	Session, Operation string
	Ceremony           *wa.SessionData `json:",omitempty"`
}

func (m *Module) beginStepUp(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("Authorization") != "" {
		platform.Error(w, 403, "Step-up needs a browser session")
		return
	}
	var in StepUpInput
	if !platform.Decode(w, r, &in) {
		return
	}
	if len(in.Operation) > 600 || (in.Operation != "" && !strings.Contains(in.Operation, " /api/")) {
		platform.Error(w, 400, "Name the operation as METHOD /api/path")
		return
	}
	u := platform.CurrentUser(r)
	// Each begin stores a challenge (and may start a passkey ceremony).
	if m.limitedFor("step-up-begin:"+u.ID, 30, 15*time.Minute) {
		platform.Error(w, 429, "Too many verifications started. Try again later.")
		return
	}
	var hasPassword, totp bool
	var passkeys int
	_ = m.DB.QueryRow(r.Context(), `SELECT password_hash<>'',EXISTS(SELECT 1 FROM auth_totp WHERE user_id=$1),(SELECT count(*) FROM auth_passkeys WHERE user_id=$1) FROM users WHERE id=$1`, u.ID).Scan(&hasPassword, &totp, &passkeys)
	flow := stepUpFlow{Session: digest(cookieValue(r, "wmi_session")), Operation: in.Operation}
	out := map[string]any{"totp": totp, "passkey": passkeys > 0, "password": hasPassword && !totp && passkeys == 0}
	if passkeys > 0 {
		if web, err := m.webAuthn(r.Context()); err == nil {
			if pu, err := m.passkeyUser(r.Context(), u.ID, web.Config.RPID); err == nil && len(pu.Credentials) > 0 {
				if options, session, err := web.BeginLogin(pu, wa.WithUserVerification(protocol.VerificationRequired)); err == nil {
					flow.Ceremony = session
					out["options"] = options
				}
			}
		}
	}
	if !totp && passkeys == 0 && !hasPassword {
		platform.Error(w, 409, "Your account has no password or second factor to step up with: sign in again with your provider instead")
		return
	}
	token, err := m.challenge(r.Context(), u.ID, "step-up", flow)
	if err != nil {
		platform.Error(w, 500, "Could not start verification")
		return
	}
	out["challenge"] = token
	platform.JSON(w, 200, out)
}

// finishStepUp verifies a code, password or passkey, rotates the session
// token, adds the method to the session, and returns a proof bound to the
// requested operation.
func (m *Module) finishStepUp(w http.ResponseWriter, r *http.Request) {
	u := platform.CurrentUser(r)
	if m.limitedFor("step-up:"+u.ID+":"+m.limitKey(r), 10, 15*time.Minute) {
		platform.Error(w, 429, "Too many attempts. Try again later.")
		return
	}
	// Failures count per account across every address and replica.
	if left := m.accountLocked(r.Context(), userSubject(u.ID), factorStepUp); left > 0 {
		lockedError(w, left)
		return
	}
	challenge := r.Header.Get("X-WMI-Challenge")
	passkey := challenge != ""
	var in struct {
		Challenge string `json:"challenge"`
		Code      string `json:"code"`
		Password  string `json:"password"`
	}
	if !passkey && !platform.Decode(w, r, &in) {
		return
	}
	if !passkey {
		challenge = in.Challenge
	}
	var flow stepUpFlow
	id, err := m.readChallenge(r.Context(), challenge, "step-up", &flow, true)
	session := digest(cookieValue(r, "wmi_session"))
	if err != nil || id != u.ID || flow.Session != session {
		platform.Error(w, 401, "Verification expired; start again")
		return
	}
	method := ""
	switch {
	case passkey:
		if flow.Ceremony == nil {
			platform.Error(w, 400, "No passkey verification was started")
			return
		}
		web, err := m.webAuthn(r.Context())
		if err != nil {
			platform.Error(w, 400, "Passkeys are unavailable")
			return
		}
		pu, err := m.passkeyUser(r.Context(), u.ID, web.Config.RPID)
		if err != nil {
			platform.Error(w, 401, "Account unavailable")
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
		cred, err := web.FinishLogin(pu, *flow.Ceremony, r)
		if err != nil || cred.Authenticator.CloneWarning {
			m.accountFailed(r.Context(), userSubject(u.ID), factorStepUp, u.ID, "Step-up for "+u.Username)
			platform.Audit(m.DB, r, "auth.step-up", u.ID, "failed")
			platform.Error(w, 401, "Passkey verification failed")
			return
		}
		raw, _ := json.Marshal(cred)
		_, _ = m.DB.Exec(r.Context(), `UPDATE auth_passkeys SET credential=$3,last_used=now() WHERE user_id=$1 AND id=$2`, u.ID, base64.RawURLEncoding.EncodeToString(cred.ID), raw)
		method = "hwk"
	case len(in.Code) == 6:
		tx, err := m.DB.Begin(r.Context())
		if err != nil {
			platform.Error(w, 500, "Verification unavailable")
			return
		}
		defer tx.Rollback(r.Context())
		var secret string
		var last int64
		if tx.QueryRow(r.Context(), `SELECT secret,last_step FROM auth_totp WHERE user_id=$1 FOR UPDATE`, u.ID).Scan(&secret, &last) == nil {
			if plain, e := m.Vault.Open(secret); e == nil {
				if step := totpStep(plain, in.Code, last); step >= 0 {
					if _, err = tx.Exec(r.Context(), `UPDATE auth_totp SET last_step=$2 WHERE user_id=$1`, u.ID, step); err == nil && tx.Commit(r.Context()) == nil {
						method = "otp"
					}
				}
			}
		}
	case in.Password != "" && len(in.Password) <= 72:
		var hash string
		var factors bool
		_ = m.DB.QueryRow(r.Context(), `SELECT password_hash,EXISTS(SELECT 1 FROM auth_totp WHERE user_id=$1) OR EXISTS(SELECT 1 FROM auth_passkeys WHERE user_id=$1) FROM users WHERE id=$1`, u.ID).Scan(&hash, &factors)
		// With a second factor enrolled, a password alone is not enough.
		if hash != "" && !factors && bcrypt.CompareHashAndPassword([]byte(hash), []byte(in.Password)) == nil {
			method = "pwd"
		}
	}
	if method == "" {
		m.accountFailed(r.Context(), userSubject(u.ID), factorStepUp, u.ID, "Step-up for "+u.Username)
		platform.Audit(m.DB, r, "auth.step-up", u.ID, "failed")
		platform.Error(w, 401, "Verification failed; start again")
		return
	}
	m.accountSucceeded(r.Context(), userSubject(u.ID), factorStepUp)
	// Rotate the session token: a proven session gets a new identifier.
	token := randomToken()
	tag, err := m.DB.Exec(r.Context(), `UPDATE sessions SET previous_hash=token_hash,rotated_at=now(),token_hash=$2,step_up_at=now(),amr=(SELECT array_agg(DISTINCT x) FROM unnest(amr||$3::text[]) x) WHERE token_hash=$1 AND user_id=$4`, session, digest(token), []string{method}, u.ID)
	if err != nil || tag.RowsAffected() != 1 {
		platform.Error(w, 401, "Session ended; sign in again")
		return
	}
	m.setSession(w, token, m.securityPolicy(r.Context()).SessionHours*3600)
	out := map[string]any{"method": method}
	if flow.Operation != "" {
		proof, err := m.challenge(r.Context(), u.ID, "step-up-proof", struct{ Session, Operation string }{digest(token), flow.Operation})
		if err != nil {
			platform.Error(w, 500, "Could not issue proof")
			return
		}
		out["proof"] = proof
	}
	var amr []string
	_ = m.DB.QueryRow(r.Context(), `SELECT amr FROM sessions WHERE token_hash=$1`, digest(token)).Scan(&amr)
	out["assurance"] = Assurance(amr)
	if u.Role != "" {
		var emergency bool
		_ = m.DB.QueryRow(r.Context(), `UPDATE users SET emergency_verified_at=CASE WHEN emergency AND $2 IN ('otp','hwk') THEN now() ELSE emergency_verified_at END WHERE id=$1 RETURNING emergency`, u.ID, method).Scan(&emergency)
	}
	platform.Audit(m.DB, r, "auth.step-up", u.ID, method+" for "+orDefault(flow.Operation, "session assurance"))
	platform.JSON(w, 200, out)
}

func orDefault(s, d string) string {
	if s == "" {
		return d
	}
	return s
}

// Passwordless sign-in with discoverable passkeys that were registered for
// it. User verification is required, so the passkey alone proves two
// factors; the policy must allow it, and provider enforcement still
// applies.
func (m *Module) beginPasswordless(w http.ResponseWriter, r *http.Request) {
	if m.limited("passkey:" + m.limitKey(r)) {
		platform.Error(w, 429, "Too many attempts. Try again in a minute.")
		return
	}
	if !m.securityPolicy(r.Context()).Passwordless {
		platform.Error(w, 403, "Passwordless sign-in is turned off")
		return
	}
	web, err := m.webAuthn(r.Context())
	if err != nil {
		platform.Error(w, 400, "Passkeys are unavailable")
		return
	}
	options, session, err := web.BeginDiscoverableLogin(wa.WithUserVerification(protocol.VerificationRequired))
	if err != nil {
		platform.Error(w, 500, "Could not start passkey sign-in")
		return
	}
	token, err := m.challenge(r.Context(), "", "passkey-primary", ceremony{Session: *session, RP: web.Config.RPID})
	if err != nil {
		platform.Error(w, 500, "Could not start passkey sign-in")
		return
	}
	platform.JSON(w, 200, map[string]any{"challenge": token, "options": options})
}

func (m *Module) finishPasswordless(w http.ResponseWriter, r *http.Request) {
	var data ceremony
	if _, err := m.readChallenge(r.Context(), r.Header.Get("X-WMI-Challenge"), "passkey-primary", &data, true); err != nil {
		platform.Error(w, 401, "Passkey sign-in expired; start again")
		return
	}
	if !m.securityPolicy(r.Context()).Passwordless {
		platform.Error(w, 403, "Passwordless sign-in is turned off")
		return
	}
	web, err := m.webAuthn(r.Context())
	if err != nil || web.Config.RPID != data.RP {
		platform.Error(w, 400, "Passkey configuration changed")
		return
	}
	var found passkeyUser
	var credentialID string
	handler := func(rawID, userHandle []byte) (wa.User, error) {
		u, err := m.passkeyUser(r.Context(), string(userHandle), data.RP)
		if err != nil {
			return nil, err
		}
		credentialID = base64.RawURLEncoding.EncodeToString(rawID)
		var ok bool
		if m.DB.QueryRow(r.Context(), `SELECT passwordless FROM auth_passkeys WHERE id=$1 AND user_id::text=$2`, credentialID, u.ID).Scan(&ok); !ok {
			return nil, errors.New("not registered for passwordless sign-in")
		}
		found = u
		return u, nil
	}
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	cred, err := web.FinishDiscoverableLogin(handler, data.Session, r)
	if err != nil || cred.Authenticator.CloneWarning || found.ID == "" {
		platform.Audit(m.DB, r, "auth.passkey.primary", "unknown", "failed")
		platform.Error(w, 401, "This passkey cannot sign in on its own here")
		return
	}
	raw, _ := json.Marshal(cred)
	if _, err = m.DB.Exec(r.Context(), `UPDATE auth_passkeys SET credential=$3,last_used=now() WHERE user_id::text=$1 AND id=$2`, found.ID, credentialID, raw); err != nil {
		platform.Error(w, 500, "Sign-in unavailable")
		return
	}
	if msg, err := m.enforced(r.Context(), found.ID, "passkey"); err != nil || msg != "" {
		platform.Audit(m.DB, r, "auth.passkey.primary", found.ID, "refused: SSO enforcement")
		platform.Error(w, 403, orDefault(msg, "Sign-in unavailable"))
		return
	}
	var epoch int64
	if err = m.DB.QueryRow(r.Context(), `SELECT auth_epoch FROM users WHERE id::text=$1`, found.ID).Scan(&epoch); err != nil {
		platform.Error(w, 401, "Account unavailable")
		return
	}
	ctx := withAMR(context.WithValue(context.WithValue(r.Context(), epochProof{}, epoch), factorProof{}, true), "hwk", "uv")
	m.complete(w, r.WithContext(ctx), found.User, false)
}

// SessionPolicyInfo is what a session and its account need, for the
// client to prompt for enrollment or step-up.
type SessionPolicyInfo struct {
	Assurance string     `json:"assurance"`
	Required  string     `json:"required"`
	AMR       []string   `json:"amr"`
	StepUpAt  *time.Time `json:"stepUpAt"`
}

func (m *Module) sessionAssurance(w http.ResponseWriter, r *http.Request) {
	var info SessionPolicyInfo
	if err := m.DB.QueryRow(r.Context(), `SELECT amr,step_up_at FROM sessions WHERE token_hash=$1`, digest(cookieValue(r, "wmi_session"))).Scan(&info.AMR, &info.StepUpAt); err != nil {
		info.AMR = []string{}
	}
	info.Assurance = Assurance(info.AMR)
	info.Required = m.securityPolicy(r.Context()).required(platform.CurrentUser(r).Role)
	platform.JSON(w, 200, info)
}

// Back-channel logout (OpenID Connect Back-Channel Logout 1.0): the
// provider posts a signed logout token when someone signs out there.
// Sessions it started for that sid, or that subject, end. Each token is
// accepted once.
func (m *Module) backchannelLogout(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	// Anyone can post here, and a token naming an unknown key makes the
	// key set refetch: limit per address and per provider.
	if m.limited("backchannel:" + m.limitKey(r)) {
		http.Error(w, "too many requests", 429)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
	if err := r.ParseForm(); err != nil {
		http.Error(w, "invalid request", 400)
		return
	}
	p, s, err := m.provider(r.Context(), r.PathValue("id"))
	if err != nil || !p.Enabled || (p.Kind != "oidc" && p.Kind != "google") {
		http.Error(w, "unknown provider", 400)
		return
	}
	if m.limitedFor("backchannel-provider:"+p.ID, 60, time.Minute) {
		http.Error(w, "too many requests", 429)
		return
	}
	_, provider, client, err := m.oauthConfig(r.Context(), p, s)
	if err != nil {
		http.Error(w, "provider unavailable", 400)
		return
	}
	defer client.CloseIdleConnections()
	ctx := oidc.ClientContext(r.Context(), client)
	token, err := provider.Verifier(&oidc.Config{ClientID: p.ClientID, SkipExpiryCheck: true}).Verify(ctx, r.PostForm.Get("logout_token"))
	if err != nil {
		http.Error(w, "invalid logout token", 400)
		return
	}
	var claims struct {
		SID    string         `json:"sid"`
		JTI    string         `json:"jti"`
		Nonce  string         `json:"nonce"`
		Events map[string]any `json:"events"`
	}
	if token.Claims(&claims) != nil || claims.Nonce != "" || claims.JTI == "" || len(claims.JTI) > 256 || (claims.SID == "" && token.Subject == "") {
		http.Error(w, "invalid logout token", 400)
		return
	}
	if _, ok := claims.Events["http://schemas.openid.net/event/backchannel-logout"]; !ok {
		http.Error(w, "invalid logout token", 400)
		return
	}
	if time.Since(token.IssuedAt) > 10*time.Minute {
		http.Error(w, "stale logout token", 400)
		return
	}
	tag, err := m.DB.Exec(r.Context(), `INSERT INTO auth_logout_tokens(jti,provider_id,expires_at) VALUES($1,$2,now()+interval '1 day') ON CONFLICT DO NOTHING`, p.ID+":"+claims.JTI, p.ID)
	if err != nil || tag.RowsAffected() == 0 {
		http.Error(w, "replayed logout token", 400)
		return
	}
	_, _ = m.DB.Exec(r.Context(), `DELETE FROM auth_logout_tokens WHERE expires_at<now()`)
	var ended int64
	if claims.SID != "" {
		tag, err = m.DB.Exec(r.Context(), `DELETE FROM sessions WHERE provider_id=$1 AND sso_sid=$2`, p.ID, claims.SID)
	} else {
		tag, err = m.DB.Exec(r.Context(), `DELETE FROM sessions WHERE provider_id=$1 AND user_id IN (SELECT user_id FROM auth_identities WHERE provider_id=$1 AND subject=$2)`, p.ID, token.Subject)
	}
	if err == nil {
		ended = tag.RowsAffected()
	}
	_, _ = m.DB.Exec(r.Context(), `INSERT INTO audit(actor,action,resource,outcome) VALUES($1,'auth.backchannel-logout',$2,$3)`, "provider:"+p.Name, p.ID, fmt.Sprintf("%d sessions ended", ended))
	w.WriteHeader(200)
}

// allSessions lists every signed-in session, for administrators.
func (m *Module) allSessions(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	rows, err := m.DB.Query(r.Context(), `SELECT s.id,s.created_at,s.last_seen,s.expires_at,s.user_agent,s.address,s.method,s.id::text=$1,s.amr,u.id,u.username
 FROM sessions s JOIN users u ON u.id=s.user_id WHERE s.expires_at>now() ORDER BY s.last_seen DESC LIMIT 500`, currentSession(r))
	if err != nil {
		platform.Error(w, 500, "Could not load sessions")
		return
	}
	defer rows.Close()
	type row struct {
		SessionInfo
		UserID   string `json:"userId"`
		Username string `json:"username"`
	}
	out := []row{}
	for rows.Next() {
		var x row
		if rows.Scan(&x.ID, &x.CreatedAt, &x.LastSeen, &x.ExpiresAt, &x.UserAgent, &x.Address, &x.Method, &x.Current, &x.AMR, &x.UserID, &x.Username) == nil {
			x.Assurance = Assurance(x.AMR)
			out = append(out, x)
		}
	}
	platform.JSON(w, 200, out)
}

func (m *Module) revokeSession(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") || !m.recent(w, r) {
		return
	}
	if !m.guardSession(w, r) {
		return
	}
	var user string
	if err := m.DB.QueryRow(r.Context(), `DELETE FROM sessions WHERE id::text=$1 AND token_hash<>$2 RETURNING user_id::text`, r.PathValue("id"), digest(cookieValue(r, "wmi_session"))).Scan(&user); err != nil {
		platform.Error(w, 404, "Session not found")
		return
	}
	platform.Audit(m.DB, r, "auth.session.revoke", user, "session "+r.PathValue("id"))
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

// currentSession is the ID of the session making the request.
func currentSession(r *http.Request) string {
	id, _ := r.Context().Value(sessionKey{}).(string)
	return id
}
