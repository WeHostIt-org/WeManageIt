package auth

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"wemanageit/internal/platform"
)

// SessionOf names the browser session r came with, or "" for a request
// without one (an API key), so a single-use ticket can be bound to it.
func SessionOf(r *http.Request) string {
	id, _ := r.Context().Value(sessionKey{}).(string)
	return id
}

// SessionAlive returns a check for a long-lived stream opened by r (Observe
// panel streams): it fails once the browser session behind r has ended
// (signed out, expired, revoked or replaced by a sign-out elsewhere), and
// marks the session active, as the requests the stream replaces did.
// Requests without a browser session (API keys) are checked only by the
// live socket registry.
func (m *Module) SessionAlive(r *http.Request) func(ctx context.Context) error {
	id, _ := r.Context().Value(sessionKey{}).(string)
	return func(ctx context.Context) error {
		if id == "" {
			return nil
		}
		var alive bool
		err := m.DB.QueryRow(ctx, `WITH s AS (SELECT s.id FROM sessions s JOIN users u ON u.id=s.user_id WHERE s.id::text=$1 AND s.expires_at>now() AND u.status='active'),
 seen AS (UPDATE sessions SET last_seen=now() WHERE id IN (SELECT id FROM s) AND last_seen<now()-interval '1 minute')
 SELECT EXISTS(SELECT 1 FROM s)`, id).Scan(&alive)
		if err != nil {
			// A database hiccup does not end a stream; the next check decides.
			return nil
		}
		if !alive {
			return errSessionEnded
		}
		return nil
	}
}

var errSessionEnded = errors.New("Your session ended; sign in again")

// authSession authenticates a browser request. It applies the session
// lifetimes, gives the session a new token after the person's access
// changed, adds an active temporary elevation to the role, holds a session
// below its role's required assurance to self-service, and asks for a
// step-up on configured sensitive operations. legacy says the token came
// in the cookie's pre-__Host- name, which only an older session may use,
// once.
func (m *Module) authSession(w http.ResponseWriter, r *http.Request, token string, legacy bool) (*http.Request, bool) {
	ctx := r.Context()
	policy := m.securityPolicy(ctx)
	var u platform.User
	var sessionID, provider string
	var amr []string
	var fresh, idle, rotate, current, hostCookie bool
	var elevated, kind string
	var expires time.Time
	// Last activity is recorded at most once a minute. Freshness for
	// step-up operations is the sign-in itself: an earlier step-up for
	// something else does not count (a proof bound to the operation does).
	err := m.DB.QueryRow(ctx, `WITH seen AS (UPDATE sessions SET last_seen=now() WHERE token_hash=$1 AND last_seen<now()-interval '1 minute' AND ($2=0 OR last_seen>now()-make_interval(mins=>$2)) RETURNING user_id),
 active AS (UPDATE users SET last_seen_at=now() WHERE id IN (SELECT user_id FROM seen))
 SELECT u.id,u.username,u.role,s.id,s.amr,s.authenticated_at>now()-interval '5 minutes',
 $2>0 AND s.last_seen<now()-make_interval(mins=>$2),s.privilege_epoch<>u.privilege_epoch,
 COALESCE((SELECT e.role FROM auth_elevations e WHERE e.user_id=u.id AND e.state='active' AND e.expires_at>now() ORDER BY e.role='admin' DESC LIMIT 1),''),s.token_hash=$1,u.kind,
 s.host_cookie,COALESCE(s.provider_id::text,''),s.expires_at
 FROM users u JOIN sessions s ON s.user_id=u.id WHERE (s.token_hash=$1 OR (s.previous_hash=$1 AND s.rotated_at>now()-interval '1 minute')) AND s.expires_at>now() AND u.status='active' AND (u.expires_at IS NULL OR u.expires_at>now())`,
		digest(token), policy.IdleMinutes).Scan(&u.ID, &u.Username, &u.Role, &sessionID, &amr, &fresh, &idle, &rotate, &elevated, &current, &kind, &hostCookie, &provider, &expires)
	if err != nil {
		platform.Error(w, 401, "Session expired. Please sign in.")
		return r, false
	}
	if legacy {
		// The old cookie name works once, for a session issued before
		// __Host- names: it moves to the new name. A session issued (or
		// already moved) under the new name never answers to the old one,
		// so a cookie planted by a sibling subdomain is useless.
		if hostCookie || !current {
			http.SetCookie(w, &http.Cookie{Name: platform.SessionCookie, Value: "", Path: "/", MaxAge: -1, HttpOnly: true, Secure: true, SameSite: http.SameSiteStrictMode})
			platform.Error(w, 401, "Session expired. Please sign in.")
			return r, false
		}
		tag, err := m.DB.Exec(ctx, `UPDATE sessions SET host_cookie=true WHERE token_hash=$1 AND NOT host_cookie`, digest(token))
		if err != nil || tag.RowsAffected() != 1 {
			platform.Error(w, 401, "Session expired. Please sign in.")
			return r, false
		}
		m.setSession(w, token, int(time.Until(expires).Seconds()))
		http.SetCookie(w, &http.Cookie{Name: platform.SessionCookie, Value: "", Path: "/", MaxAge: -1, HttpOnly: true, Secure: true, SameSite: http.SameSiteStrictMode})
	}
	// Guests reach apps and their own account only.
	if kind == "guest" {
		if !guestAllowed(r) {
			platform.Error(w, 403, "Guest accounts open apps only")
			return r, false
		}
		u.Role, elevated = "viewer", ""
	}
	// Share Users reach the File Share page and their own account only;
	// their role, rights and groups never count (File Sharing F3).
	if kind == "share" {
		if !shareAllowed(r) {
			platform.Error(w, 403, "Share Users open the File Share page only")
			return r, false
		}
		u.Role, elevated = "viewer", ""
	}
	// Customers reach the service desk portal and their own account only.
	if kind == "customer" {
		if !customerAllowed(r) {
			platform.Error(w, 403, "Customers open the support portal only")
			return r, false
		}
		u.Role, elevated = "viewer", ""
	}
	if idle && current {
		_, _ = m.DB.Exec(ctx, `DELETE FROM sessions WHERE token_hash=$1`, digest(token))
		platform.Error(w, 401, "Signed out after inactivity. Please sign in.")
		return r, false
	}
	// A request still carrying the token replaced a moment ago (parallel
	// requests from the same browser) is let through without rotating again.
	if rotate && current {
		// Access changed since this token was issued (a role change or
		// an elevation): the new access may need a provider this session
		// did not sign in with. Such a session ends.
		via := provider
		if via == "" {
			via = "session"
		}
		msg, err := m.enforced(ctx, u.ID, via)
		if err != nil {
			platform.Error(w, 503, "Could not check the sign-in policy; try again")
			return r, false
		}
		if msg != "" {
			_, _ = m.DB.Exec(ctx, `DELETE FROM sessions WHERE token_hash=$1`, digest(token))
			_ = platform.WriteAudit(ctx, m.DB, platform.AuditEntry{Actor: u.Username, ActorID: u.ID, Action: "auth.session.end", Resource: u.ID, Outcome: "refused: SSO enforcement after an access change", Address: platform.ClientIP(r)})
			m.setSession(w, "", -1)
			platform.Error(w, 401, msg)
			return r, false
		}
		// Replace the token, so one captured before the change is useless
		// afterwards.
		next := randomToken()
		tag, err := m.DB.Exec(ctx, `UPDATE sessions SET previous_hash=token_hash,rotated_at=now(),token_hash=$2,privilege_epoch=(SELECT privilege_epoch FROM users WHERE id=sessions.user_id) WHERE token_hash=$1`, digest(token), digest(next))
		if err == nil && tag.RowsAffected() == 1 {
			m.setSession(w, next, int(time.Until(expires).Seconds()))
			r.Header.Set("Cookie", replaceCookie(r.Header.Get("Cookie"), next))
		}
	}
	if elevated != "" && roleRank(elevated) > roleRank(u.Role) {
		u.Role = elevated
	}
	ctx = context.WithValue(platform.WithUser(ctx, u), sessionKey{}, sessionID)
	need := policy.required(u.Role)
	if assuranceRank[Assurance(amr)] < assuranceRank[need] && restricted(r.URL.Path) {
		words := map[string]string{"mfa": "a second factor", "phishing-resistant": "a passkey"}[need]
		platform.JSON(w, 403, map[string]any{"error": "Your role needs " + words + " for this session: verify with it, or set one up under Settings, Your Account", "assurance": need, "stepUp": true, "operation": ""})
		return r, false
	}
	// What step-up needs on calls made in process for this request (Docs,
	// MCP and the like): authorize applies the same rules to them.
	ctx = context.WithValue(ctx, sessionStepUp{}, stepUpState{fresh: fresh, session: digest(cookieValue(r, "wmi_session")), proof: r.Header.Get("X-WMI-Step-Up"), outer: r.Method + " " + r.URL.Path})
	if len(policy.StepUpOperations) > 0 && r.Method != http.MethodGet {
		if op, ok := findOperation(stepUpOps(policy.StepUpOperations), r.Method, r.URL.Path); ok {
			r = r.WithContext(ctx)
			if !fresh && !m.stepUpProof(r) {
				stepUpRequired(w, r, "Confirm it's you before "+strings.ToLower(op.Title))
				return r, false
			}
			ctx = context.WithValue(ctx, stepUpOK{}, true)
		}
	}
	return r.WithContext(ctx), true
}

type sessionKey struct{}

// sessionStepUp carries a browser request's step-up state to the calls
// made in process on its behalf.
type sessionStepUp struct{}

type stepUpState struct {
	fresh          bool
	session, proof string
	outer          string
}

// innerStepUp applies the step-up rules to a call made in process for a
// browser request (r is the inner call): an operation that needs step-up
// passes when the session signed in within five minutes, or with a proof
// for that operation sent with the outer request, which it uses up. The
// outer request itself was checked when its session was.
func (m *Module) innerStepUp(w http.ResponseWriter, r *http.Request) bool {
	st, ok := r.Context().Value(sessionStepUp{}).(stepUpState)
	if !ok || r.Method == http.MethodGet || r.Method == http.MethodHead || r.Context().Value(canProbe{}) != nil {
		return true
	}
	this := r.Method + " " + r.URL.Path
	if this == st.outer {
		return true
	}
	policy := m.securityPolicy(r.Context())
	if len(policy.StepUpOperations) == 0 {
		return true
	}
	op, ok := findOperation(stepUpOps(policy.StepUpOperations), r.Method, r.URL.Path)
	if !ok || st.fresh {
		return true
	}
	if st.proof != "" {
		var proof struct{ Session, Operation string }
		if _, err := m.readChallenge(r.Context(), st.proof, "step-up-proof", &proof, true); err == nil && proof.Session == st.session && proof.Operation == this {
			return true
		}
	}
	stepUpRequired(w, r, "Confirm it's you before "+strings.ToLower(op.Title))
	return false
}

// replaceCookie swaps the session cookie in a raw Cookie header, so
// handlers that read it after rotation see the new token.
func replaceCookie(header, token string) string {
	parts := strings.Split(header, ";")
	for i, p := range parts {
		if name, _, ok := strings.Cut(strings.TrimSpace(p), "="); ok && (name == platform.SessionCookie || name == platform.HostCookiePrefix+platform.SessionCookie) {
			parts[i] = " " + name + "=" + token
		}
	}
	return strings.TrimSpace(strings.Join(parts, ";"))
}

func stepUpOps(list []string) []Operation {
	out := make([]Operation, 0, len(list))
	for _, s := range list {
		method, path, _ := strings.Cut(s, " ")
		out = append(out, Operation{Method: method, Path: path, Title: "this " + strings.ToLower(method) + " operation"})
	}
	return out
}

// afterSignIn records the device, raises suspicious-sign-in alerts and
// alerts on every use of an emergency account.
func (m *Module) afterSignIn(ctx context.Context, u platform.User, userAgent, address string) {
	ctx = context.WithoutCancel(ctx)
	m.recordDevice(ctx, u.ID, truncate(userAgent, 200), address)
	var emergency bool
	_ = m.DB.QueryRow(ctx, `SELECT emergency FROM users WHERE id::text=$1`, u.ID).Scan(&emergency)
	if emergency {
		_, _ = m.DB.Exec(ctx, `INSERT INTO audit(actor,action,resource,outcome) VALUES($1,'auth.emergency.use',$2,$3)`, u.Username, u.ID, "signed in from "+address)
		m.notify(ctx, u.ID, "critical", "Emergency account "+u.Username+" signed in", "From "+browserFamily(userAgent)+" at "+address+". Emergency accounts are for provider outages; confirm this was expected.")
	}
}
