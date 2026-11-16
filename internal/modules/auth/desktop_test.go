package auth

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
)

const desktopVerifier = "desktop-test-verifier-0123456789-abcdefghijklmnopqrstuvwxyz"
const desktopReturn = "http://127.0.0.1:49152/callback"

func desktopChallenge(verifier string) string {
	sum := sha256.Sum256([]byte(verifier))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

// approveDesktop allows the app from the browser session and returns the
// code from the loopback address.
func (f authFixture) approveDesktop(t *testing.T, browser *http.Cookie, status int) string {
	t.Helper()
	w := f.call(t, "POST", "/api/auth/desktop/approve", DesktopApproval{RedirectURI: desktopReturn, CodeChallenge: desktopChallenge(desktopVerifier), CodeChallengeMethod: "S256", State: "state-1", Device: "KYLE-PC", OS: "windows"}, browser, status)
	if status != 200 {
		return ""
	}
	to, err := url.Parse(decode[DesktopRedirect](t, w).Redirect)
	if err != nil || to.Scheme+"://"+to.Host+to.Path != desktopReturn || to.Query().Get("state") != "state-1" || to.Query().Get("code") == "" {
		t.Fatalf("redirect %v", to)
	}
	return to.Query().Get("code")
}

func TestDesktopSignIn(t *testing.T) {
	f := fixture(t)
	status := decode[map[string]any](t, f.call(t, "GET", "/api/auth/status", nil, nil, 200))
	if status["apiLevel"] != float64(1) || status["desktop"] == nil {
		t.Fatalf("status %v", status)
	}

	// A wrong verifier fails, and the code is gone afterwards.
	code := f.approveDesktop(t, f.admin, 200)
	f.call(t, "POST", "/api/auth/desktop/token", DesktopTokenInput{Code: code, CodeVerifier: desktopVerifier + "x", RedirectURI: desktopReturn}, nil, 400)
	f.call(t, "POST", "/api/auth/desktop/token", DesktopTokenInput{Code: code, CodeVerifier: desktopVerifier, RedirectURI: desktopReturn}, nil, 400)
	// So does another return address.
	code = f.approveDesktop(t, f.admin, 200)
	f.call(t, "POST", "/api/auth/desktop/token", DesktopTokenInput{Code: code, CodeVerifier: desktopVerifier, RedirectURI: "http://127.0.0.1:49153/callback"}, nil, 400)

	code = f.approveDesktop(t, f.admin, 200)
	got := decode[DesktopSession](t, f.call(t, "POST", "/api/auth/desktop/token", DesktopTokenInput{Code: code, CodeVerifier: desktopVerifier, RedirectURI: desktopReturn}, nil, 200))
	if got.Token == "" || got.Cookie != "wmi_session" || got.User.ID != f.id || got.ExpiresAt.IsZero() {
		t.Fatalf("session %+v", got)
	}
	// The code works once.
	f.call(t, "POST", "/api/auth/desktop/token", DesktopTokenInput{Code: code, CodeVerifier: desktopVerifier, RedirectURI: desktopReturn}, nil, 400)

	desktop := &http.Cookie{Name: got.Cookie, Value: got.Token}
	f.call(t, "GET", "/api/probe", nil, desktop, 200)
	var found bool
	for _, s := range decode[[]SessionInfo](t, f.call(t, "GET", "/api/me/sessions", nil, f.admin, 200)) {
		if s.Client == "desktop" {
			found = true
			if s.Device != "KYLE-PC (Windows)" || s.Method != "Desktop app" {
				t.Fatalf("desktop session %+v", s)
			}
		}
	}
	if !found {
		t.Fatal("desktop session not listed")
	}
	// Only a browser may allow an app.
	f.approveDesktop(t, desktop, 403)
	// /api/me reports the server version to signed-in clients.
	if me := decode[map[string]any](t, f.call(t, "GET", "/api/me", nil, desktop, 200)); me["serverVersion"] == "" || me["serverVersion"] == nil {
		t.Fatalf("me %v", me)
	}
}

func TestDesktopApproveChecks(t *testing.T) {
	f := fixture(t)
	for _, bad := range []string{"https://127.0.0.1:49152/callback", "http://example.org:49152/callback", "http://127.0.0.1:80/callback", "http://127.0.0.1:49152/other", "http://127.0.0.1:49152/callback?x=1", "http://localhost:49152/callback"} {
		f.call(t, "POST", "/api/auth/desktop/approve", DesktopApproval{RedirectURI: bad, CodeChallenge: desktopChallenge(desktopVerifier), CodeChallengeMethod: "S256", State: "s"}, f.admin, 400)
	}
	f.call(t, "POST", "/api/auth/desktop/approve", DesktopApproval{RedirectURI: desktopReturn, CodeChallenge: desktopChallenge(desktopVerifier), CodeChallengeMethod: "plain", State: "s"}, f.admin, 400)
	// IPv6 loopback is fine.
	f.call(t, "POST", "/api/auth/desktop/approve", DesktopApproval{RedirectURI: "http://[::1]:49152/callback", CodeChallenge: desktopChallenge(desktopVerifier), CodeChallengeMethod: "S256", State: "s"}, f.admin, 200)

	// A browser that signed in a while ago confirms it's the person first.
	if _, err := f.m.DB.Exec(context.Background(), `UPDATE sessions SET authenticated_at=now()-interval '1 hour'`); err != nil {
		t.Fatal(err)
	}
	w := f.call(t, "POST", "/api/auth/desktop/approve", DesktopApproval{RedirectURI: desktopReturn, CodeChallenge: desktopChallenge(desktopVerifier), CodeChallengeMethod: "S256", State: "s"}, f.admin, 403)
	if decode[map[string]any](t, w)["stepUp"] != true {
		t.Fatal(w.Body.String())
	}
	// The desktop session keeps the browser's sign-in time: it is never
	// fresher than the sign-in behind it.
	if _, err := f.m.DB.Exec(context.Background(), `UPDATE sessions SET authenticated_at=now()-interval '2 minutes'`); err != nil {
		t.Fatal(err)
	}
	code := f.approveDesktop(t, f.admin, 200)
	f.call(t, "POST", "/api/auth/desktop/token", DesktopTokenInput{Code: code, CodeVerifier: desktopVerifier, RedirectURI: desktopReturn}, nil, 200)
	var same bool
	if err := f.m.DB.QueryRow(context.Background(), `SELECT (SELECT authenticated_at FROM sessions WHERE client='desktop')=(SELECT authenticated_at FROM sessions WHERE client='' LIMIT 1)`).Scan(&same); err != nil || !same {
		t.Fatalf("desktop session sign-in time differs: %v %v", same, err)
	}
}

func TestDesktopStepUpHandoff(t *testing.T) {
	f := fixture(t)
	code := f.approveDesktop(t, f.admin, 200)
	got := decode[DesktopSession](t, f.call(t, "POST", "/api/auth/desktop/token", DesktopTokenInput{Code: code, CodeVerifier: desktopVerifier, RedirectURI: desktopReturn}, nil, 200))
	desktop := &http.Cookie{Name: got.Cookie, Value: got.Token}
	if _, err := f.m.DB.Exec(context.Background(), `UPDATE sessions SET authenticated_at=now()-interval '1 hour' WHERE client='desktop'`); err != nil {
		t.Fatal(err)
	}

	begin := decode[DesktopHandoff](t, f.call(t, "POST", "/api/auth/desktop/step-up", DesktopStepUpInput{Operation: "POST /api/recent-probe", RedirectURI: desktopReturn, State: "state-2"}, desktop, 200))
	if begin.Handoff == "" || begin.Path == "" {
		t.Fatalf("begin %+v", begin)
	}
	// Someone else's browser cannot confirm it.
	f.call(t, "POST", "/api/users", map[string]string{"username": "other-person", "password": testPassword, "role": "viewer"}, f.admin, 201)
	other := findCookie(t, f.login(t, "other-person", 200), "wmi_session")
	f.call(t, "POST", "/api/auth/desktop/step-up/approve", DesktopHandoffApproval{Handoff: begin.Handoff}, other, 400)

	w := f.call(t, "POST", "/api/auth/desktop/step-up/approve", DesktopHandoffApproval{Handoff: begin.Handoff}, f.admin, 200)
	to, _ := url.Parse(decode[DesktopRedirect](t, w).Redirect)
	if to.Query().Get("state") != "state-2" {
		t.Fatalf("redirect %v", to)
	}
	stepCode := to.Query().Get("code")
	// Only the desktop session that asked may use the code.
	f.call(t, "POST", "/api/auth/desktop/step-up/finish", map[string]string{"code": stepCode}, f.admin, 401)
	w = f.call(t, "POST", "/api/auth/desktop/step-up/approve", DesktopHandoffApproval{Handoff: begin.Handoff}, f.admin, 400)
	_ = w

	// A fresh hand-off, used by the right session.
	begin = decode[DesktopHandoff](t, f.call(t, "POST", "/api/auth/desktop/step-up", DesktopStepUpInput{Operation: "POST /api/recent-probe", RedirectURI: desktopReturn, State: "state-3"}, desktop, 200))
	to, _ = url.Parse(decode[DesktopRedirect](t, f.call(t, "POST", "/api/auth/desktop/step-up/approve", DesktopHandoffApproval{Handoff: begin.Handoff}, f.admin, 200)).Redirect)
	result := decode[DesktopStepUpResult](t, f.call(t, "POST", "/api/auth/desktop/step-up/finish", map[string]string{"code": to.Query().Get("code")}, desktop, 200))
	if result.Token == "" || result.Token == got.Token || result.Proof == "" {
		t.Fatalf("result %+v", result)
	}
	rotated := &http.Cookie{Name: got.Cookie, Value: result.Token}
	// The proof lets the desktop session make that one request.
	raw, _ := json.Marshal(nil)
	r := httptest.NewRequest("POST", "/api/recent-probe", bytes.NewReader(raw))
	r.RemoteAddr = "127.0.0.1:50000"
	r.Header.Set("X-WMI-Request", "1")
	r.Header.Set("X-WMI-Step-Up", result.Proof)
	r.AddCookie(rotated)
	rec := httptest.NewRecorder()
	f.handler.ServeHTTP(rec, r)
	if rec.Code != 200 {
		t.Fatalf("with proof: %d %s", rec.Code, rec.Body.String())
	}
}
