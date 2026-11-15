package auth

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"

	"wemanageit/internal/platform"
)

// WeManageIt Desktop signs in through the system browser, as RFC 8252
// describes for native apps. The app listens on a loopback port and opens
// /desktop/authorize; the person signs in there as usual (SSO, passkey,
// password and second factor), confirms it's them, and allows the app. The
// browser then goes to the loopback address with a short-lived, single-use
// code, which the app exchanges, with its PKCE verifier, for a session of
// its own. That session is a normal session: the same cookie, role checks,
// step-up and lifetimes apply, and it is listed under the person's sessions.
//
// The same hand-off lets the app confirm it's the person (step-up) in the
// browser, for people whose only factor lives there (a passkey, SSO).

const desktopSchema = `
ALTER TABLE sessions ADD COLUMN IF NOT EXISTS client text NOT NULL DEFAULT '';
ALTER TABLE sessions ADD COLUMN IF NOT EXISTS device text NOT NULL DEFAULT '';
`

// desktopCodeLife is how long a code handed to the app's loopback address
// stays valid.
const desktopCodeLife = 2 * time.Minute

// DesktopApproval is the browser allowing the desktop app to sign in.
type DesktopApproval struct {
	// RedirectURI is the app's loopback address,
	// http://127.0.0.1:<port>/callback (or [::1]).
	RedirectURI string `json:"redirectUri"`
	// CodeChallenge is the base64url SHA-256 of the app's PKCE verifier;
	// CodeChallengeMethod must be S256.
	CodeChallenge       string `json:"codeChallenge"`
	CodeChallengeMethod string `json:"codeChallengeMethod"`
	// State is returned to the app unchanged.
	State string `json:"state"`
	// Device names the computer the app runs on, as the app reported it.
	Device string `json:"device"`
	// OS is windows, macos or linux.
	OS string `json:"os"`
}

// DesktopRedirect is where the browser goes next: the app's loopback
// address with the code and state.
type DesktopRedirect struct {
	Redirect string `json:"redirect"`
}

// DesktopTokenInput exchanges a code for a session.
type DesktopTokenInput struct {
	Code         string `json:"code"`
	CodeVerifier string `json:"codeVerifier"`
	RedirectURI  string `json:"redirectUri"`
}

// DesktopSession is a new desktop session. The app sends Token as the
// cookie named Cookie, keeps it in the OS keychain, and replaces it when a
// response sets that cookie (Core rotates tokens after access changes).
type DesktopSession struct {
	Token     string        `json:"token"`
	Cookie    string        `json:"cookie"`
	ExpiresAt time.Time     `json:"expiresAt"`
	User      platform.User `json:"user"`
}

// DesktopStepUpInput begins confirming it's the person in the browser, for
// one operation (METHOD /api/path), or with none to raise the session's
// assurance.
type DesktopStepUpInput struct {
	Operation   string `json:"operation"`
	RedirectURI string `json:"redirectUri"`
	State       string `json:"state"`
}

// DesktopHandoff names a pending step-up for the browser page.
type DesktopHandoff struct {
	Handoff string `json:"handoff"`
	// Path is the page to open on this server, with the hand-off.
	Path string `json:"path"`
}

// DesktopHandoffApproval is the browser confirming a desktop step-up.
type DesktopHandoffApproval struct {
	Handoff string `json:"handoff"`
}

// DesktopStepUpResult is a confirmed step-up: the session's new token, and
// a proof for the operation when one was named.
type DesktopStepUpResult struct {
	Token string `json:"token"`
	Proof string `json:"proof,omitempty"`
}

// desktopGrant is what an approval code carries to the exchange.
type desktopGrant struct {
	Epoch           int64
	AMR             []string
	Provider, SID   string
	AuthenticatedAt time.Time
	Challenge       string
	RedirectURI     string
	Device, OS      string
}

type desktopStepUp struct {
	Session, Operation, RedirectURI, State string
	AMR                                    []string `json:",omitempty"`
}

var pkceValue = regexp.MustCompile(`^[A-Za-z0-9\-._~]{43,128}$`)

// loopbackRedirect accepts only http://127.0.0.1:<port>/callback or
// http://[::1]:<port>/callback, so a code can reach nothing but an app on
// this computer.
func loopbackRedirect(raw string) (*url.URL, bool) {
	if len(raw) > 200 {
		return nil, false
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "http" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || u.Path != "/callback" {
		return nil, false
	}
	if host := u.Hostname(); host != "127.0.0.1" && host != "::1" {
		return nil, false
	}
	port, err := strconv.Atoi(u.Port())
	if err != nil || port < 1024 || port > 65535 {
		return nil, false
	}
	return u, true
}

// pkceMatches checks a PKCE verifier against an S256 challenge.
func pkceMatches(verifier, challenge string) bool {
	if !pkceValue.MatchString(verifier) {
		return false
	}
	sum := sha256.Sum256([]byte(verifier))
	return subtle.ConstantTimeCompare([]byte(base64.RawURLEncoding.EncodeToString(sum[:])), []byte(challenge)) == 1
}

// deviceLabel keeps a device name short and on one line.
func deviceLabel(s string) string {
	s = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, strings.TrimSpace(s))
	if r := []rune(s); len(r) > 80 {
		s = string(r[:80])
	}
	return s
}

func (m *Module) registerDesktop(private, public *http.ServeMux) {
	private.HandleFunc("POST /api/auth/desktop/approve", m.approveDesktop)
	public.HandleFunc("POST /api/auth/desktop/token", m.desktopToken)
	private.HandleFunc("POST /api/auth/desktop/step-up", m.beginDesktopStepUp)
	private.HandleFunc("POST /api/auth/desktop/step-up/approve", m.approveDesktopStepUp)
	private.HandleFunc("POST /api/auth/desktop/step-up/finish", m.finishDesktopStepUp)
}

// browserSession reads the request's own session: how it was proven, its
// provider, and when the person last signed in. Desktop sessions are
// refused, so only a browser can allow an app.
func (m *Module) browserSession(w http.ResponseWriter, r *http.Request) (g desktopGrant, ok bool) {
	u := platform.CurrentUser(r)
	id, _ := r.Context().Value(sessionKey{}).(string)
	var client string
	err := m.DB.QueryRow(r.Context(), `SELECT s.amr,COALESCE(s.provider_id::text,''),COALESCE(s.sso_sid,''),s.authenticated_at,s.client,u.auth_epoch
 FROM sessions s JOIN users u ON u.id=s.user_id WHERE s.id::text=$1 AND s.user_id::text=$2 AND s.expires_at>now()`, id, u.ID).Scan(&g.AMR, &g.Provider, &g.SID, &g.AuthenticatedAt, &client, &g.Epoch)
	if err != nil {
		platform.Error(w, 401, "Session expired. Please sign in.")
		return g, false
	}
	if client != "" {
		platform.Error(w, 403, "Allow the app from a browser")
		return g, false
	}
	return g, true
}

// approveDesktop is the browser's "Allow" on /desktop/authorize. It needs a
// recent sign-in or a step-up, like other account security changes.
func (m *Module) approveDesktop(w http.ResponseWriter, r *http.Request) {
	var in DesktopApproval
	if !platform.Decode(w, r, &in) {
		return
	}
	redirect, ok := loopbackRedirect(in.RedirectURI)
	switch {
	case !ok:
		platform.Error(w, 400, "The app's return address must be http://127.0.0.1:<port>/callback")
		return
	case in.CodeChallengeMethod != "S256" || len(in.CodeChallenge) != 43 || !pkceValue.MatchString(in.CodeChallenge):
		platform.Error(w, 400, "The app sent an invalid code challenge; start again from the app")
		return
	case in.State == "" || len(in.State) > 200:
		platform.Error(w, 400, "The app sent an invalid state; start again from the app")
		return
	}
	if !m.recent(w, r) {
		return
	}
	g, ok := m.browserSession(w, r)
	if !ok {
		return
	}
	g.Challenge, g.RedirectURI, g.Device = in.CodeChallenge, redirect.String(), deviceLabel(in.Device)
	switch in.OS {
	case "windows", "macos", "linux":
		g.OS = in.OS
	}
	u := platform.CurrentUser(r)
	code, err := m.challengeFor(r.Context(), u.ID, "desktop-code", g, desktopCodeLife)
	if err != nil {
		platform.Error(w, 500, "Could not allow the app")
		return
	}
	platform.Audit(m.DB, r, "auth.desktop.approve", u.ID, "success")
	q := url.Values{"code": {code}, "state": {in.State}}
	redirect.RawQuery = q.Encode()
	platform.JSON(w, 200, DesktopRedirect{Redirect: redirect.String()})
}

// desktopToken exchanges an approval code and its PKCE verifier for a
// desktop session. A code works once, whatever the outcome.
func (m *Module) desktopToken(w http.ResponseWriter, r *http.Request) {
	if m.limitedFor("desktop-token:"+m.limitKey(r), 10, time.Minute) {
		platform.Error(w, 429, "Too many attempts. Try again in a minute.")
		return
	}
	var in DesktopTokenInput
	if !platform.Decode(w, r, &in) {
		return
	}
	const expired = "This sign-in has expired or was already used. Start again from the app."
	var g desktopGrant
	userID, err := m.readChallenge(r.Context(), in.Code, "desktop-code", &g, true)
	if err != nil {
		platform.Error(w, 400, expired)
		return
	}
	if !pkceMatches(in.CodeVerifier, g.Challenge) || in.RedirectURI != g.RedirectURI {
		_ = platform.WriteAudit(r.Context(), m.DB, platform.AuditEntry{ActorID: userID, Action: "auth.desktop.token", Resource: userID, Outcome: "failed: verifier or return address did not match", Address: platform.ClientIP(r)})
		platform.Error(w, 400, expired)
		return
	}
	u, err := m.currentUser(r.Context(), userID)
	if err != nil {
		platform.Error(w, 401, "Account unavailable")
		return
	}
	// The new session stands on the browser sign-in that allowed it: its
	// methods, provider and sign-in time, checked against the account's
	// security epoch at that moment.
	ctx := context.WithValue(context.WithValue(platform.WithUser(r.Context(), u), epochProof{}, g.Epoch), factorProof{}, true)
	if g.Provider != "" {
		ctx = context.WithValue(ctx, viaProvider{}, g.Provider)
	}
	if g.SID != "" {
		ctx = context.WithValue(ctx, ssoSID{}, g.SID)
	}
	r = r.WithContext(withAMR(ctx, g.AMR...))
	device := g.Device
	if g.OS != "" {
		device = strings.TrimSpace(device + " (" + map[string]string{"windows": "Windows", "macos": "macOS", "linux": "Linux"}[g.OS] + ")")
	}
	token, life, ok := m.createSession(w, r, u, sessionOptions{Client: "desktop", Device: device, Method: "Desktop app", AuthenticatedAt: g.AuthenticatedAt})
	if !ok {
		return
	}
	m.afterSignIn(r.Context(), u, r.UserAgent(), clientAddress(r))
	platform.Audit(m.DB, r, "auth.login", u.ID, "success: desktop app")
	platform.JSON(w, 200, DesktopSession{Token: token, Cookie: m.cookieName(platform.SessionCookie), ExpiresAt: time.Now().Add(life).UTC(), User: u})
}

// beginDesktopStepUp starts confirming it's the person in the browser, for
// the desktop session making this request.
func (m *Module) beginDesktopStepUp(w http.ResponseWriter, r *http.Request) {
	var in DesktopStepUpInput
	if !platform.Decode(w, r, &in) {
		return
	}
	if len(in.Operation) > 600 || (in.Operation != "" && !strings.Contains(in.Operation, " /api/")) {
		platform.Error(w, 400, "Name the operation as METHOD /api/path")
		return
	}
	if _, ok := loopbackRedirect(in.RedirectURI); !ok {
		platform.Error(w, 400, "The app's return address must be http://127.0.0.1:<port>/callback")
		return
	}
	if in.State == "" || len(in.State) > 200 {
		platform.Error(w, 400, "The app sent an invalid state; start again from the app")
		return
	}
	token := cookieValue(r, platform.SessionCookie)
	if r.Header.Get("Authorization") != "" || token == "" {
		platform.Error(w, 403, "Step-up needs a session")
		return
	}
	u := platform.CurrentUser(r)
	if m.limitedFor("step-up-begin:"+u.ID, 30, 15*time.Minute) {
		platform.Error(w, 429, "Too many verifications started. Try again later.")
		return
	}
	handoff, err := m.challenge(r.Context(), u.ID, "desktop-step-up", desktopStepUp{Session: digest(token), Operation: in.Operation, RedirectURI: in.RedirectURI, State: in.State})
	if err != nil {
		platform.Error(w, 500, "Could not start verification")
		return
	}
	platform.JSON(w, 200, DesktopHandoff{Handoff: handoff, Path: "/desktop/authorize?" + url.Values{"purpose": {"step-up"}, "handoff": {handoff}}.Encode()})
}

// approveDesktopStepUp is the browser confirming it's the person for the
// app. The browser itself must have just signed in or stepped up.
func (m *Module) approveDesktopStepUp(w http.ResponseWriter, r *http.Request) {
	var in DesktopHandoffApproval
	if !platform.Decode(w, r, &in) {
		return
	}
	u := platform.CurrentUser(r)
	var flow desktopStepUp
	// Read without consuming first, so a step-up in between can retry.
	if id, err := m.readChallenge(r.Context(), in.Handoff, "desktop-step-up", &flow, false); err != nil || id != u.ID {
		platform.Error(w, 400, "This confirmation has expired or belongs to someone else. Start again from the app.")
		return
	}
	if !m.recent(w, r) {
		return
	}
	g, ok := m.browserSession(w, r)
	if !ok {
		return
	}
	if id, err := m.readChallenge(r.Context(), in.Handoff, "desktop-step-up", &flow, true); err != nil || id != u.ID {
		platform.Error(w, 400, "This confirmation has expired. Start again from the app.")
		return
	}
	redirect, ok := loopbackRedirect(flow.RedirectURI)
	if !ok {
		platform.Error(w, 400, "The app's return address is invalid")
		return
	}
	flow.AMR, flow.RedirectURI = g.AMR, ""
	code, err := m.challengeFor(r.Context(), u.ID, "desktop-step-up-code", flow, desktopCodeLife)
	if err != nil {
		platform.Error(w, 500, "Could not confirm")
		return
	}
	platform.Audit(m.DB, r, "auth.desktop.step-up", u.ID, "success")
	redirect.RawQuery = url.Values{"code": {code}, "state": {flow.State}}.Encode()
	platform.JSON(w, 200, DesktopRedirect{Redirect: redirect.String()})
}

// finishDesktopStepUp applies a browser confirmation to the desktop
// session that asked for it: the session gets a new token and the
// browser's methods, and a proof when an operation was named.
func (m *Module) finishDesktopStepUp(w http.ResponseWriter, r *http.Request) {
	u := platform.CurrentUser(r)
	if m.limitedFor("step-up:"+u.ID+":"+m.limitKey(r), 10, 15*time.Minute) {
		platform.Error(w, 429, "Too many attempts. Try again later.")
		return
	}
	var in struct {
		Code string `json:"code"`
	}
	if !platform.Decode(w, r, &in) {
		return
	}
	var flow desktopStepUp
	session := digest(cookieValue(r, platform.SessionCookie))
	id, err := m.readChallenge(r.Context(), in.Code, "desktop-step-up-code", &flow, true)
	if err != nil || id != u.ID || flow.Session != session {
		platform.Error(w, 401, "Verification expired; start again")
		return
	}
	token := randomToken()
	tag, err := m.DB.Exec(r.Context(), `UPDATE sessions SET previous_hash=token_hash,rotated_at=now(),token_hash=$2,step_up_at=now(),amr=(SELECT array_agg(DISTINCT x) FROM unnest(amr||$3::text[]) x) WHERE token_hash=$1 AND user_id=$4`, session, digest(token), flow.AMR, u.ID)
	if err != nil || tag.RowsAffected() != 1 {
		platform.Error(w, 401, "Session ended; sign in again")
		return
	}
	m.setSession(w, token, m.securityPolicy(r.Context()).SessionHours*3600)
	out := DesktopStepUpResult{Token: token}
	if flow.Operation != "" {
		proof, err := m.challenge(r.Context(), u.ID, "step-up-proof", struct{ Session, Operation string }{digest(token), flow.Operation})
		if err != nil {
			platform.Error(w, 500, "Could not issue proof")
			return
		}
		out.Proof = proof
	}
	platform.Audit(m.DB, r, "auth.step-up", u.ID, "success: desktop hand-off")
	platform.JSON(w, 200, out)
}
