package auth

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	jose "github.com/go-jose/go-jose/v4"
)

// send makes a request with extra headers.
func (f authFixture) send(t *testing.T, method, path string, body any, cookie *http.Cookie, headers map[string]string, status int) *httptest.ResponseRecorder {
	t.Helper()
	raw, _ := json.Marshal(body)
	r := httptest.NewRequest(method, path, bytes.NewReader(raw))
	r.RemoteAddr = "127.0.0.1:50000"
	r.Header.Set("X-WMI-Request", "1")
	for k, v := range headers {
		r.Header.Set(k, v)
	}
	if cookie != nil {
		r.AddCookie(cookie)
	}
	w := httptest.NewRecorder()
	f.handler.ServeHTTP(w, r)
	if w.Code != status {
		t.Fatalf("%s %s: got %d want %d: %s", method, path, w.Code, status, w.Body.String())
	}
	return w
}

// renewed is the session cookie a response rotated to, or the old one.
func renewed(w *httptest.ResponseRecorder, old *http.Cookie) *http.Cookie {
	for _, c := range w.Result().Cookies() {
		if c.Name == "wmi_session" && c.MaxAge > 0 {
			return c
		}
	}
	return old
}

func (f authFixture) stale(t *testing.T, c *http.Cookie) {
	t.Helper()
	f.m.DB.Exec(context.Background(), `UPDATE sessions SET authenticated_at=now()-interval '10 minutes',step_up_at=NULL WHERE token_hash=$1`, digest(c.Value))
}

func (f authFixture) policy(t *testing.T, change func(*SecurityPolicy)) {
	t.Helper()
	p := decode[SecurityPolicy](t, f.call(t, "GET", "/api/authentication/policy", nil, f.admin, 200))
	change(&p)
	f.call(t, "PUT", "/api/authentication/policy", p, f.admin, 200)
}

type alertsSeen struct {
	mu   sync.Mutex
	list []string
}

func (a *alertsSeen) record(_ context.Context, _, level, title, _ string, details map[string]string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.list = append(a.list, level+"|"+title+"|"+details["userId"])
	return nil
}

func (a *alertsSeen) has(part string) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, x := range a.list {
		if strings.Contains(x, part) {
			return true
		}
	}
	return false
}

// Step-up proofs bind to one operation on one session and work once.
func TestStepUpProofs(t *testing.T) {
	f := fixture(t)
	viewerID, _ := f.addUser(t, "victor", "viewer")
	f.stale(t, f.admin)
	w := f.call(t, "PUT", "/api/authentication/users/"+viewerID+"/role", map[string]string{"role": "operator"}, f.admin, 403)
	need := decode[map[string]any](t, w)
	op := "PUT /api/authentication/users/" + viewerID + "/role"
	if need["stepUp"] != true || need["operation"] != op {
		t.Fatalf("step-up answer %v", need)
	}
	begin := decode[map[string]any](t, f.call(t, "POST", "/api/me/step-up", StepUpInput{Operation: op}, f.admin, 200))
	if begin["password"] != true || begin["totp"] != false {
		t.Fatalf("methods %v", begin)
	}
	f.call(t, "POST", "/api/me/step-up/finish", map[string]string{"challenge": begin["challenge"].(string), "password": "wrong-password-123"}, f.admin, 401)
	begin = decode[map[string]any](t, f.call(t, "POST", "/api/me/step-up", StepUpInput{Operation: op}, f.admin, 200))
	done := f.call(t, "POST", "/api/me/step-up/finish", map[string]string{"challenge": begin["challenge"].(string), "password": testPassword}, f.admin, 200)
	proof := decode[map[string]string](t, done)["proof"]
	session := renewed(done, f.admin)
	if session.Value == f.admin.Value {
		t.Fatal("step-up did not rotate the session")
	}
	// The proof does not open another operation, nor work twice.
	f.send(t, "PUT", "/api/authentication/users/"+f.id+"/role", map[string]string{"role": "admin"}, session, map[string]string{"X-WMI-Step-Up": proof}, 403)
	begin = decode[map[string]any](t, f.call(t, "POST", "/api/me/step-up", StepUpInput{Operation: op}, session, 200))
	done = f.call(t, "POST", "/api/me/step-up/finish", map[string]string{"challenge": begin["challenge"].(string), "password": testPassword}, session, 200)
	proof, session = decode[map[string]string](t, done)["proof"], renewed(done, session)
	f.send(t, "PUT", "/api/authentication/users/"+viewerID+"/role", map[string]string{"role": "operator"}, session, map[string]string{"X-WMI-Step-Up": proof}, 200)
	f.send(t, "PUT", "/api/authentication/users/"+viewerID+"/role", map[string]string{"role": "viewer"}, session, map[string]string{"X-WMI-Step-Up": proof}, 403)
	// Another session cannot use it either.
	f.admin = findCookie(t, f.login(t, "administrator", 200), "wmi_session")
	_, other := f.addUser(t, "second", "admin")
	f.stale(t, other)
	begin = decode[map[string]any](t, f.call(t, "POST", "/api/me/step-up", StepUpInput{Operation: op}, session, 200))
	done = f.call(t, "POST", "/api/me/step-up/finish", map[string]string{"challenge": begin["challenge"].(string), "password": testPassword}, session, 200)
	f.send(t, "PUT", "/api/authentication/users/"+viewerID+"/role", map[string]string{"role": "viewer"}, other, map[string]string{"X-WMI-Step-Up": decode[map[string]string](t, done)["proof"]}, 403)
	// API keys never step up.
	f.send(t, "POST", "/api/me/step-up", StepUpInput{}, nil, map[string]string{"Authorization": "Bearer wmi_" + strings.Repeat("a", 43)}, 403)

	// Configured sensitive operations need a step-up on browser sessions.
	f.policy(t, func(p *SecurityPolicy) { p.StepUpOperations = []string{"POST /api/admin-probe"} })
	fresh := findCookie(t, f.login(t, "second", 200), "wmi_session")
	f.call(t, "POST", "/api/admin-probe", nil, fresh, 200)
	f.stale(t, fresh)
	f.call(t, "POST", "/api/admin-probe", nil, fresh, 403)
	begin = decode[map[string]any](t, f.call(t, "POST", "/api/me/step-up", StepUpInput{Operation: "POST /api/admin-probe"}, fresh, 200))
	done = f.call(t, "POST", "/api/me/step-up/finish", map[string]string{"challenge": begin["challenge"].(string), "password": testPassword}, fresh, 200)
	f.send(t, "POST", "/api/admin-probe", nil, renewed(done, fresh), map[string]string{"X-WMI-Step-Up": decode[map[string]string](t, done)["proof"]}, 200)
}

// One step-up covers every recent sign-in check in its request (an import
// of several accounts asked again for each one), and still works once.
func TestStepUpProofCoversRequest(t *testing.T) {
	f := fixture(t)
	_, other := f.addUser(t, "second", "admin")
	f.stale(t, other)
	f.stale(t, f.admin)
	op := "POST /api/recent-probe"
	f.call(t, "POST", "/api/recent-probe", nil, f.admin, 403)
	begin := decode[map[string]any](t, f.call(t, "POST", "/api/me/step-up", StepUpInput{Operation: op}, f.admin, 200))
	done := f.call(t, "POST", "/api/me/step-up/finish", map[string]string{"challenge": begin["challenge"].(string), "password": testPassword}, f.admin, 200)
	proof, session := decode[map[string]string](t, done)["proof"], renewed(done, f.admin)
	f.send(t, "POST", "/api/recent-probe", nil, session, map[string]string{"X-WMI-Step-Up": proof}, 200)
	// Not on a second request.
	f.send(t, "POST", "/api/recent-probe", nil, session, map[string]string{"X-WMI-Step-Up": proof}, 403)
	// Nor from another session.
	begin = decode[map[string]any](t, f.call(t, "POST", "/api/me/step-up", StepUpInput{Operation: op}, session, 200))
	done = f.call(t, "POST", "/api/me/step-up/finish", map[string]string{"challenge": begin["challenge"].(string), "password": testPassword}, session, 200)
	f.send(t, "POST", "/api/recent-probe", nil, other, map[string]string{"X-WMI-Step-Up": decode[map[string]string](t, done)["proof"]}, 403)
}

// Roles can require a second factor; such sessions are held to
// self-service until they step up with one.
func TestAssurancePolicyAndSessions(t *testing.T) {
	f := fixture(t)
	seen := &alertsSeen{}
	f.m.Notify = seen.record
	opID, op := f.addUser(t, "olga", "operator")
	if a := decode[SessionPolicyInfo](t, f.call(t, "GET", "/api/me/assurance", nil, op, 200)); a.Assurance != "single" || strings.Join(a.AMR, ",") != "pwd" {
		t.Fatalf("assurance %+v", a)
	}
	f.call(t, "PUT", "/api/authentication/policy", SecurityPolicy{SessionHours: 0, MFARoles: []string{"bogus"}}, f.admin, 400)
	f.policy(t, func(p *SecurityPolicy) { p.MFARoles = []string{"operator"} })
	f.m.policyAt = time.Time{}
	held := decode[map[string]any](t, f.call(t, "GET", "/api/probe", nil, op, 403))
	if held["assurance"] != "mfa" {
		t.Fatalf("held %v", held)
	}
	f.call(t, "GET", "/api/me/security", nil, op, 200)
	// Enroll an authenticator, then step up with it.
	setup := decode[map[string]string](t, f.call(t, "POST", "/api/me/totp/begin", nil, op, 200))
	step := time.Now().Unix() / 30
	f.call(t, "POST", "/api/me/totp/finish", map[string]string{"challenge": setup["challenge"], "code": totpCode(setup["secret"], step)}, op, 200)
	if !seen.has("Authenticator app added for olga|" + opID) {
		t.Fatalf("alerts %v", seen.list)
	}
	begin := decode[map[string]any](t, f.call(t, "POST", "/api/me/step-up", StepUpInput{}, op, 200))
	if begin["totp"] != true || begin["password"] != false {
		t.Fatalf("methods %v", begin)
	}
	done := f.call(t, "POST", "/api/me/step-up/finish", map[string]string{"challenge": begin["challenge"].(string), "code": totpCode(setup["secret"], step+1)}, op, 200)
	if d := decode[map[string]any](t, done); d["assurance"] != "mfa" || d["proof"] != nil {
		t.Fatalf("step-up %v", d)
	}
	op = renewed(done, op)
	f.call(t, "GET", "/api/probe", nil, op, 200)
	// Passkeys can be required for a role: then a code is not enough.
	f.call(t, "PUT", "/api/authentication/policy", func() SecurityPolicy {
		p := decode[SecurityPolicy](t, f.call(t, "GET", "/api/authentication/policy", nil, f.admin, 200))
		p.PhishingResistantRoles = []string{"admin"}
		return p
	}(), f.admin, 409)

	// Lifetimes: absolute and idle.
	f.policy(t, func(p *SecurityPolicy) { p.SessionHours, p.IdleMinutes, p.MFARoles = 2, 30, nil })
	f.m.policyAt = time.Time{}
	viewerID, viewer := f.addUser(t, "vera", "viewer")
	var expires time.Time
	f.m.DB.QueryRow(context.Background(), `SELECT expires_at FROM sessions WHERE token_hash=$1`, digest(viewer.Value)).Scan(&expires)
	if time.Until(expires) > 2*time.Hour+time.Minute || time.Until(expires) < 2*time.Hour-time.Minute {
		t.Fatalf("lifetime %v", time.Until(expires))
	}
	f.m.DB.Exec(context.Background(), `UPDATE sessions SET last_seen=now()-interval '31 minutes' WHERE token_hash=$1`, digest(viewer.Value))
	f.call(t, "GET", "/api/probe", nil, viewer, 401)

	// A role change rotates every session token at its next request; the
	// old token works for a minute, for requests already in flight.
	viewer = findCookie(t, f.login(t, "vera", 200), "wmi_session")
	f.call(t, "PUT", "/api/authentication/users/"+viewerID+"/role", map[string]string{"role": "operator"}, f.admin, 200)
	rotated := f.call(t, "GET", "/api/probe", nil, viewer, 200)
	next := renewed(rotated, viewer)
	if next.Value == viewer.Value || decode[map[string]string](t, rotated)["role"] != "operator" {
		t.Fatal("no rotation after a role change")
	}
	f.call(t, "GET", "/api/probe", nil, viewer, 200)
	f.call(t, "GET", "/api/probe", nil, next, 200)
	f.m.DB.Exec(context.Background(), `UPDATE sessions SET rotated_at=now()-interval '2 minutes' WHERE previous_hash=$1`, digest(viewer.Value))
	f.call(t, "GET", "/api/probe", nil, viewer, 401)
	if !seen.has("Role changed for vera") {
		t.Fatal("role change alert")
	}
	// Administrators see and end any session.
	all := decode[[]map[string]any](t, f.call(t, "GET", "/api/authentication/sessions", nil, f.admin, 200))
	var target string
	for _, s := range all {
		if s["username"] == "vera" {
			target = s["id"].(string)
		}
	}
	f.call(t, "DELETE", "/api/authentication/sessions/"+target, nil, f.admin, 200)
	f.call(t, "GET", "/api/probe", nil, next, 401)

	// A new browser and address raises a suspicious sign-in alert.
	r := httptest.NewRequest("POST", "/api/auth/login", strings.NewReader(`{"username":"vera","password":"`+testPassword+`"}`))
	r.RemoteAddr, r.Header["X-WMI-Request"] = "203.0.113.7:4000", []string{"1"}
	r.Header.Set("User-Agent", "Mozilla/5.0 (X11; Linux x86_64) Firefox/131.0")
	w := httptest.NewRecorder()
	f.handler.ServeHTTP(w, r)
	if w.Code != 200 || !seen.has("New sign-in for vera") {
		t.Fatalf("suspicious %d %v", w.Code, seen.list)
	}
	history := decode[[]PolicyChange](t, f.call(t, "GET", "/api/authentication/policy/history", nil, f.admin, 200))
	if len(history) < 2 || history[0].Kind != "role" {
		t.Fatalf("history %+v", history)
	}
}

// Temporary elevation: independent approval (two for administrator),
// step-up at activation, automatic expiry.
func TestElevationAndEmergencyAccess(t *testing.T) {
	f := fixture(t)
	seen := &alertsSeen{}
	f.m.Notify = seen.record
	ctx := context.Background()
	closed := map[string]bool{}
	f.m.Terminals = func(name string, close bool) int {
		if close {
			closed[name] = true
		}
		return 0
	}
	_, ops := f.addUser(t, "otto", "operator")
	_, second := f.addUser(t, "second", "admin")
	f.call(t, "POST", "/api/me/elevations", ElevationInput{Role: "admin", Minutes: 30, Justification: "short"}, ops, 400)
	f.call(t, "POST", "/api/me/elevations", ElevationInput{Role: "operator", Minutes: 30, Justification: "Already have this role"}, ops, 400)
	f.call(t, "POST", "/api/me/elevations", ElevationInput{Role: "admin", Minutes: 600, Justification: "Rotate the backup repository key"}, ops, 400)
	req := decode[map[string]any](t, f.call(t, "POST", "/api/me/elevations", ElevationInput{Role: "admin", Minutes: 30, Justification: "Rotate the backup repository key"}, ops, 201))
	id := req["id"].(string)
	if req["requiredApprovals"].(float64) != 2 || !seen.has("otto requests temporary admin") {
		t.Fatalf("request %v", req)
	}
	f.call(t, "POST", "/api/me/elevations", ElevationInput{Role: "admin", Minutes: 30, Justification: "Rotate the backup repository key"}, ops, 409)
	f.call(t, "POST", "/api/me/elevations/"+id+"/activate", nil, ops, 409)
	first := decode[map[string]any](t, f.call(t, "POST", "/api/authentication/elevations/"+id+"/decision", map[string]any{"approve": true}, f.admin, 200))
	if first["state"] != "pending" {
		t.Fatalf("first approval %v", first)
	}
	f.call(t, "POST", "/api/authentication/elevations/"+id+"/decision", map[string]any{"approve": true}, f.admin, 409)
	f.call(t, "POST", "/api/authentication/elevations/"+id+"/decision", map[string]any{"approve": true}, second, 200)
	f.call(t, "POST", "/api/admin-probe", nil, ops, 403)
	// Activation needs a step-up.
	f.stale(t, ops)
	f.call(t, "POST", "/api/me/elevations/"+id+"/activate", nil, ops, 403)
	ops = findCookie(t, f.login(t, "otto", 200), "wmi_session")
	act := f.call(t, "POST", "/api/me/elevations/"+id+"/activate", nil, ops, 200)
	ops = renewed(act, ops)
	if u := f.me(t, ops); u["role"] != "admin" {
		t.Fatalf("elevated %v", u)
	}
	f.call(t, "POST", "/api/admin-probe", nil, ops, 200)
	list := decode[[]Elevation](t, f.call(t, "GET", "/api/authentication/elevations", nil, f.admin, 200))
	if len(list) != 1 || list[0].State != "active" || len(list[0].Approvals) != 2 || len(list[0].Usage) == 0 {
		t.Fatalf("elevations %+v", list)
	}
	// Time runs out on its own.
	f.m.DB.Exec(ctx, `UPDATE auth_elevations SET expires_at=now()-interval '1 second' WHERE id=$1`, id)
	f.call(t, "POST", "/api/admin-probe", nil, ops, 403)
	f.m.expireElevations(ctx)
	if mine := decode[[]Elevation](t, f.call(t, "GET", "/api/me/elevations", nil, ops, 200)); mine[0].State != "expired" || !closed["otto"] {
		t.Fatalf("expiry %+v %v", mine, closed)
	}
	// A denied request, and self-approval.
	_, self := f.addUser(t, "selma", "admin")
	f.call(t, "PUT", "/api/authentication/users/"+decode[map[string]string](t, f.call(t, "GET", "/api/me", nil, self, 200))["id"]+"/role", map[string]string{"role": "viewer"}, f.admin, 200)
	self = findCookie(t, f.login(t, "selma", 200), "wmi_session")
	other := decode[map[string]any](t, f.call(t, "POST", "/api/me/elevations", ElevationInput{Role: "operator", Minutes: 15, Justification: "Restart the edge proxy"}, self, 201))
	f.call(t, "POST", "/api/authentication/elevations/"+other["id"].(string)+"/decision", map[string]any{"approve": false, "note": "Use the runbook"}, second, 200)
	f.call(t, "POST", "/api/me/elevations/"+other["id"].(string)+"/activate", nil, self, 409)

	// Emergency accounts: local, with a second factor; every use alerts.
	f.call(t, "PUT", "/api/authentication/users/"+f.id+"/emergency", map[string]bool{"emergency": true}, f.admin, 409)
	f.m.DB.Exec(ctx, `INSERT INTO auth_totp(user_id,secret) VALUES($1,$2)`, f.id, f.m.Vault.Seal("JBSWY3DPEHPK3PXP"))
	f.admin = findCookie(t, f.call(t, "POST", "/api/auth/factor/totp", map[string]string{"code": totpCode("JBSWY3DPEHPK3PXP", time.Now().Unix()/30)}, findCookie(t, f.login(t, "administrator", 202), "wmi_challenge"), 200), "wmi_session")
	f.call(t, "PUT", "/api/authentication/users/"+f.id+"/emergency", map[string]bool{"emergency": true}, f.admin, 200)
	f.call(t, "POST", "/api/auth/factor/totp", map[string]string{"code": totpCode("JBSWY3DPEHPK3PXP", time.Now().Unix()/30+1)}, findCookie(t, f.login(t, "administrator", 202), "wmi_challenge"), 200)
	if !seen.has("critical|Emergency account administrator signed in") {
		t.Fatalf("emergency alert %v", seen.list)
	}
	summary := decode[SecuritySummary](t, f.call(t, "GET", "/api/authentication/security-summary", nil, f.admin, 200))
	if len(summary.EmergencyAccounts) != 1 || summary.LocalAdmins != 2 || len(summary.AdminsWithoutMFA) != 1 || len(summary.Findings) == 0 {
		t.Fatalf("summary %+v", summary)
	}
}

// Providers can sign people out (back-channel logout), and their MFA
// claims count only under an explicit trust policy.
func TestBackchannelLogoutAndProviderAssurance(t *testing.T) {
	f := fixture(t)
	idp := newIdP(t, f)
	p := idp.provider(t, "Corp", ProviderPolicy{Provisioning: "jit", TrustMFA: true, MFAValues: []string{"mfa"}, PhishingResistantValues: []string{"hwk"}, MaxAuthAgeMinutes: 10}, "")
	_, untrusted := idp.signIn(t, p.ID, map[string]any{"sub": "ana", "sid": "s-1", "amr": []any{"pwd"}})
	if a := decode[SessionPolicyInfo](t, f.call(t, "GET", "/api/me/assurance", nil, untrusted, 200)); a.Assurance != "single" {
		t.Fatalf("pwd counted as MFA %+v", a)
	}
	_, old := idp.signIn(t, p.ID, map[string]any{"sub": "ana", "sid": "s-2", "amr": []any{"mfa"}, "auth_time": time.Now().Add(-time.Hour).Unix()})
	if a := decode[SessionPolicyInfo](t, f.call(t, "GET", "/api/me/assurance", nil, old, 200)); a.Assurance != "single" {
		t.Fatalf("stale MFA counted %+v", a)
	}
	_, strong := idp.signIn(t, p.ID, map[string]any{"sub": "ana", "sid": "s-3", "amr": []any{"hwk"}, "auth_time": time.Now().Unix()})
	if a := decode[SessionPolicyInfo](t, f.call(t, "GET", "/api/me/assurance", nil, strong, 200)); a.Assurance != "phishing-resistant" {
		t.Fatalf("trusted claims ignored %+v", a)
	}
	logout := func(claims map[string]any, status int) {
		t.Helper()
		base := map[string]any{"iss": idp.server.URL, "aud": "client-Corp", "iat": time.Now().Unix(), "jti": "j-" + time.Now().Format("150405.000000"), "events": map[string]any{"http://schemas.openid.net/event/backchannel-logout": map[string]any{}}}
		for k, v := range claims {
			if v == nil {
				delete(base, k)
			} else {
				base[k] = v
			}
		}
		raw, _ := json.Marshal(base)
		signed, _ := idp.signer.Sign(raw)
		jwt, _ := signed.CompactSerialize()
		r := httptest.NewRequest("POST", "/auth/backchannel/"+p.ID, strings.NewReader(url.Values{"logout_token": {jwt}}.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		w := httptest.NewRecorder()
		f.handler.ServeHTTP(w, r)
		if w.Code != status {
			t.Fatalf("logout %d want %d: %s", w.Code, status, w.Body.String())
		}
	}
	logout(map[string]any{"sid": "s-3", "events": nil}, 400)
	logout(map[string]any{"sid": "s-3", "nonce": "x"}, 400)
	logout(map[string]any{"sid": "s-3", "iat": time.Now().Add(-time.Hour).Unix()}, 400)
	logout(map[string]any{"sid": "s-3", "jti": "fixed"}, 200)
	logout(map[string]any{"sid": "s-3", "jti": "fixed"}, 400)
	f.call(t, "GET", "/api/me", nil, strong, 401)
	f.call(t, "GET", "/api/me", nil, old, 200)
	logout(map[string]any{"sub": "ana"}, 200)
	f.call(t, "GET", "/api/me", nil, old, 401)
	f.call(t, "GET", "/api/me", nil, untrusted, 401)
	_ = jose.RS256
}

func TestPasswordlessPolicy(t *testing.T) {
	f := fixture(t)
	f.call(t, "PUT", "/api/authentication/settings", AuthSettings{PublicURL: "https://manage.example.org"}, f.admin, 200)
	f.call(t, "POST", "/api/auth/passkey/begin", nil, nil, 403)
	f.policy(t, func(p *SecurityPolicy) { p.Passwordless = true })
	f.m.policyAt = time.Time{}
	begin := decode[map[string]any](t, f.call(t, "POST", "/api/auth/passkey/begin", nil, nil, 200))
	options := begin["options"].(map[string]any)["publicKey"].(map[string]any)
	if options["userVerification"] != "required" || options["allowCredentials"] != nil || options["rpId"] != "manage.example.org" {
		t.Fatalf("options %v", options)
	}
	f.send(t, "POST", "/api/auth/passkey/finish", map[string]any{"id": "x", "rawId": "x", "type": "public-key", "response": map[string]any{}}, nil, map[string]string{"X-WMI-Challenge": begin["challenge"].(string)}, 401)
	reg := decode[map[string]any](t, f.call(t, "POST", "/api/me/passkeys/begin", map[string]any{"name": "Laptop", "passwordless": true}, f.admin, 200))
	sel := reg["options"].(map[string]any)["publicKey"].(map[string]any)["authenticatorSelection"].(map[string]any)
	if sel["residentKey"] != "required" || sel["userVerification"] != "required" {
		t.Fatalf("registration %v", sel)
	}
}
