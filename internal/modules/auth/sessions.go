package auth

import (
	"context"
	"net/http"
	"strings"
	"time"

	"wemanageit/internal/platform"
)

// authSession authenticates a browser request. It applies the session
// lifetimes, gives the session a new token after the person's access
// changed, adds an active temporary elevation to the role, holds a session
// below its role's required assurance to self-service, and asks for a
// step-up on configured sensitive operations.
func (m *Module) authSession(w http.ResponseWriter, r *http.Request, token string) (*http.Request, bool) {
	ctx := r.Context()
	policy := m.securityPolicy(ctx)
	var u platform.User
	var sessionID string
	var amr []string
	var fresh, idle, rotate, current bool
	var elevated, kind string
	// Last activity is recorded at most once a minute.
	err := m.DB.QueryRow(ctx, `WITH seen AS (UPDATE sessions SET last_seen=now() WHERE token_hash=$1 AND last_seen<now()-interval '1 minute' AND ($2=0 OR last_seen>now()-make_interval(mins=>$2)) RETURNING user_id),
 active AS (UPDATE users SET last_seen_at=now() WHERE id IN (SELECT user_id FROM seen))
 SELECT u.id,u.username,u.role,s.id,s.amr,s.authenticated_at>now()-interval '5 minutes' OR COALESCE(s.step_up_at>now()-interval '5 minutes',false),
 $2>0 AND s.last_seen<now()-make_interval(mins=>$2),s.privilege_epoch<>u.privilege_epoch,
 COALESCE((SELECT e.role FROM auth_elevations e WHERE e.user_id=u.id AND e.state='active' AND e.expires_at>now() ORDER BY e.role='admin' DESC LIMIT 1),''),s.token_hash=$1,u.kind
 FROM users u JOIN sessions s ON s.user_id=u.id WHERE (s.token_hash=$1 OR (s.previous_hash=$1 AND s.rotated_at>now()-interval '1 minute')) AND s.expires_at>now() AND u.status='active' AND (u.expires_at IS NULL OR u.expires_at>now())`,
		digest(token), policy.IdleMinutes).Scan(&u.ID, &u.Username, &u.Role, &sessionID, &amr, &fresh, &idle, &rotate, &elevated, &current, &kind)
	if err != nil {
		platform.Error(w, 401, "Session expired. Please sign in.")
		return r, false
	}
	// Guests reach apps and their own account only.
	if kind == "guest" {
		if !guestAllowed(r) {
			platform.Error(w, 403, "Guest accounts open apps only")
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
		// Access changed since this token was issued: replace it, so a
		// token captured before the change is useless afterwards.
		next := randomToken()
		tag, err := m.DB.Exec(ctx, `UPDATE sessions SET previous_hash=token_hash,rotated_at=now(),token_hash=$2,privilege_epoch=(SELECT privilege_epoch FROM users WHERE id=sessions.user_id) WHERE token_hash=$1`, digest(token), digest(next))
		if err == nil && tag.RowsAffected() == 1 {
			var left time.Duration
			var expires time.Time
			if m.DB.QueryRow(ctx, `SELECT expires_at FROM sessions WHERE token_hash=$1`, digest(next)).Scan(&expires) == nil {
				left = time.Until(expires)
			}
			http.SetCookie(w, &http.Cookie{Name: "wmi_session", Value: next, Path: "/", HttpOnly: true, Secure: m.SecureCookie, SameSite: http.SameSiteStrictMode, MaxAge: int(left.Seconds())})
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
		platform.JSON(w, 403, map[string]any{"error": "Your role needs " + words + " for this session: verify with it, or set one up under Account & security", "assurance": need, "stepUp": true, "operation": ""})
		return r, false
	}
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

// replaceCookie swaps the session cookie in a raw Cookie header, so
// handlers that read it after rotation see the new token.
func replaceCookie(header, token string) string {
	parts := strings.Split(header, ";")
	for i, p := range parts {
		if name, _, ok := strings.Cut(strings.TrimSpace(p), "="); ok && name == "wmi_session" {
			parts[i] = " wmi_session=" + token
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
