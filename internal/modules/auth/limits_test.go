package auth

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"wemanageit/internal/platform"
)

// Each key keeps its own window: one-minute keys never wipe a 15-minute
// key, and a full table forgets its oldest key instead of refusing
// everyone.
func TestLimiterWindowsAndEviction(t *testing.T) {
	var l limiter
	now := time.Now()
	for i := 0; i < 5; i++ {
		if l.hit("reset", 5, 15*time.Minute, now) {
			t.Fatal("limited early")
		}
	}
	// Two minutes later a one-minute key is used; the reset key survives.
	later := now.Add(2 * time.Minute)
	l.hit("login", 10, time.Minute, later)
	if !l.hit("reset", 5, 15*time.Minute, later) {
		t.Fatal("a one-minute key wiped a 15-minute key")
	}
	if l.hit("reset", 5, 15*time.Minute, now.Add(16*time.Minute)) {
		t.Fatal("window did not pass")
	}

	small := limiter{capacity: 3}
	for i := 0; i < 10; i++ {
		small.hit(fmt.Sprint("flood", i), 10, time.Minute, now)
	}
	if small.order.Len() != 3 {
		t.Fatalf("capacity not kept: %d", small.order.Len())
	}
	if small.hit("newcomer", 10, time.Minute, now) {
		t.Fatal("a full table refused a new client")
	}
}

// Behind a trusted proxy each client has its own limit, and an IPv6
// client's whole /64 shares one.
func TestLimitKeyBehindTrustedProxy(t *testing.T) {
	m := &Module{}
	nets, _ := platform.ParseTrustedProxies([]string{"10.0.0.0/8"})
	platform.SetTrustedProxies(nets)
	t.Cleanup(func() { platform.SetTrustedProxies(nil) })
	m.proxyAt = time.Now() // no database here: skip the refresh
	request := func(client string) *http.Request {
		r := httptest.NewRequest("POST", "/api/auth/login", nil)
		r.RemoteAddr = "10.0.0.2:4000"
		r.Header.Set("X-Forwarded-For", client)
		return r
	}
	for i := 0; i < 10; i++ {
		if m.limited(m.limitKey(request("203.0.113.1"))) {
			t.Fatal("limited early")
		}
	}
	if !m.limited(m.limitKey(request("203.0.113.1"))) {
		t.Fatal("not limited")
	}
	if m.limited(m.limitKey(request("203.0.113.2"))) {
		t.Fatal("one client's failures limited another behind the same proxy")
	}
	for i := 0; i < 10; i++ {
		m.limited(m.limitKey(request(fmt.Sprintf("2001:db8:0:1::%x", i+1))))
	}
	if !m.limited(m.limitKey(request("2001:db8:0:1:ffff::1"))) {
		t.Fatal("an IPv6 /64 escaped its limit by changing addresses")
	}
}

func TestLockDurationGrows(t *testing.T) {
	if lockDuration(lockAfter) != lockBase || lockDuration(lockAfter+1) != 2*lockBase || lockDuration(lockAfter+40) != lockMax {
		t.Fatal(lockDuration(lockAfter), lockDuration(lockAfter+1), lockDuration(lockAfter+40))
	}
}

// Provider health keeps fixed reasons only: callbacks are anonymous.
func TestHealthReasonsAreFixed(t *testing.T) {
	cases := map[string]string{
		"Discovery failed":                                                      "Discovery failed",
		"The provider returned access_denied":                                   "The provider returned access_denied",
		"The provider returned <script>x</script>":                              "The provider returned an error",
		providerError("call 555-attacker"):                                      "The provider returned an error",
		"The SAML response did not validate: audience evil.example":             "The SAML response did not validate",
		"attribute uid has a value from the attacker":                           "Sign-in failed; the audit log has the details",
		"SAML metadata refresh failed: The metadata URL answered 404 Not Found": "SAML metadata refresh failed: The metadata URL answered 404 Not Found",
	}
	for in, want := range cases {
		if got := healthReason(in); got != want {
			t.Errorf("%q: got %q want %q", in, got, want)
		}
	}
}

func TestUsernameRules(t *testing.T) {
	for _, bad := range []string{"scim:alice", "Provider:okta", "federation-bot", "Elevation", "linked-user:7", "ad‮min", "zero​width", "line break", "tab\tname"} {
		if usernameProblem(bad) == "" {
			t.Errorf("%q accepted", bad)
		}
		if validCredentials(credentials{Username: bad, Password: testPassword}) {
			t.Errorf("%q accepted for a local account", bad)
		}
	}
	for _, good := range []string{"alice", "Kyle Handy", "jürgen", "o'brien"} {
		if p := usernameProblem(good); p != "" {
			t.Errorf("%q refused: %s", good, p)
		}
	}
	if got := sanitizeUsername("ad‮min​"); got != "admin" {
		t.Fatalf("claims keep hidden characters: %q", got)
	}
	if got := sanitizeUsername("provider:okta"); got != "" {
		t.Fatalf("claims took a reserved prefix: %q", got)
	}
}

// Metadata and key fetches never follow a redirect to http or to another
// host.
func TestMetadataClientRefusesRedirects(t *testing.T) {
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("{}")) }))
	defer other.Close()
	same := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/elsewhere":
			http.Redirect(w, r, strings.Replace(other.URL, "127.0.0.1", "localhost", 1)+"/keys", 302)
		case "/moved":
			http.Redirect(w, r, "/keys", 302)
		default:
			w.Write([]byte("{}"))
		}
	}))
	defer same.Close()
	client := metadataClient(5 * time.Second)
	if res, err := client.Get(same.URL + "/moved"); err != nil || res.StatusCode != 200 {
		t.Fatalf("same-host redirect: %v", err)
	}
	if _, err := client.Get(same.URL + "/elsewhere"); err == nil {
		t.Fatal("followed a redirect to another host")
	}
	if _, err := client.Get("http://203.0.113.1/keys"); err == nil || !strings.Contains(err.Error(), "https only") {
		t.Fatalf("plain http fetched: %v", err)
	}
	// From https, http is refused even on the same host.
	via := []*http.Request{httptest.NewRequest("GET", "https://idp.example/keys", nil)}
	if sameHostRedirect(httptest.NewRequest("GET", "http://idp.example/keys", nil), via) == nil {
		t.Fatal("https downgraded to http")
	}
	if sameHostRedirect(httptest.NewRequest("GET", "https://evil.example/keys", nil), via) == nil {
		t.Fatal("redirect to another host")
	}
}

// failLogin posts a wrong password from an address.
func (f authFixture) loginFrom(t *testing.T, name, password, client string, status int) *httptest.ResponseRecorder {
	t.Helper()
	raw, _ := json.Marshal(map[string]string{"username": name, "password": password})
	r := httptest.NewRequest("POST", "/api/auth/login", strings.NewReader(string(raw)))
	r.RemoteAddr = "10.0.0.2:4000"
	r.Header.Set("X-Forwarded-For", client)
	r.Header.Set("X-WMI-Request", "1")
	w := httptest.NewRecorder()
	f.handler.ServeHTTP(w, r)
	if w.Code != status {
		t.Fatalf("login %s from %s: got %d want %d: %s", name, client, w.Code, status, w.Body.String())
	}
	return w
}

// Behind a trusted proxy one client's failures do not lock out others;
// an account locks after repeated failures from any number of addresses,
// and an unknown name behaves the same.
func TestSignInLimitsBehindProxyAndPerAccount(t *testing.T) {
	f := fixture(t)
	seen := &alertsSeen{}
	f.m.Notify = seen.record
	f.call(t, "PUT", "/api/authentication/settings", map[string]any{"publicURL": "https://manage.example.org", "signupMode": "none", "approval": true, "trustedProxies": []string{"10.0.0.0/8"}}, f.admin, 200)
	t.Cleanup(func() { platform.SetTrustedProxies(nil) })
	// Ten bad passwords for different names from one client, through the
	// proxy: that client is limited, another is not.
	for i := 0; i < 10; i++ {
		f.loginFrom(t, fmt.Sprint("nobody", i), "wrong-password-123", "203.0.113.1", 401)
	}
	f.loginFrom(t, "administrator", testPassword, "203.0.113.1", 429)
	f.loginFrom(t, "administrator", testPassword, "203.0.113.2", 200)

	// Five failures for one account from one network lock it there, even
	// for the right password, and alert; elsewhere the right password
	// still signs in (audit 2026-11 L-1: a stray guesser cannot keep an
	// administrator out).
	f.m.limits.reset()
	for i := 0; i < lockAfter; i++ {
		f.loginFrom(t, "Administrator", "wrong-password-123", "198.51.100.7", 401)
	}
	if w := f.loginFrom(t, "administrator", testPassword, "198.51.100.7", 429); w.Header().Get("Retry-After") == "" {
		t.Fatal("no Retry-After")
	}
	if !seen.has("locked after 5 failed attempts") {
		t.Fatalf("no lock alert: %v", seen.list)
	}
	f.loginFrom(t, "administrator", testPassword, "198.51.100.8", 200)
	// Guessing from many networks locks the name everywhere, and an
	// unknown name behaves the same.
	for _, name := range []string{"administrator", "ghost"} {
		f.m.limits.reset()
		for i := 0; i < lockAccountAfter; i++ {
			f.loginFrom(t, name, "wrong-password-123", fmt.Sprintf("192.0.%d.%d", 2+i/200, 1+i%200), 401)
		}
		f.loginFrom(t, name, "wrong-password-123", "192.0.9.99", 429)
	}
	// The lock lifts; success clears the count.
	f.m.DB.Exec(context.Background(), `UPDATE auth_failures SET locked_until=now()-interval '1 second'`)
	f.loginFrom(t, "administrator", testPassword, "198.51.100.99", 200)
	var left int
	f.m.DB.QueryRow(context.Background(), `SELECT count(*) FROM auth_failures WHERE subject='name:administrator'`).Scan(&left)
	if left != 0 {
		t.Fatal("success kept the failures")
	}
	// Audit and the session list record the client, not the proxy.
	var address string
	f.m.DB.QueryRow(context.Background(), `SELECT address FROM sessions ORDER BY created_at DESC LIMIT 1`).Scan(&address)
	if address != "198.51.100.99" {
		t.Fatalf("session address %q", address)
	}
}

// A second factor and step-up lock per account across addresses; step-up
// begins are limited too.
func TestSecondFactorAndStepUpLock(t *testing.T) {
	f := fixture(t)
	if _, err := f.m.DB.Exec(context.Background(), `INSERT INTO auth_totp(user_id,secret) VALUES($1,$2)`, f.id, f.m.Vault.Seal("JBSWY3DPEHPK3PXP")); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < lockAfter; i++ {
		challenge := findCookie(t, f.login(t, "administrator", 202), "wmi_challenge")
		f.call(t, "POST", "/api/auth/factor/totp", map[string]string{"code": "000000"}, challenge, 401)
		f.m.limits.reset()
	}
	challenge := findCookie(t, f.login(t, "administrator", 202), "wmi_challenge")
	f.call(t, "POST", "/api/auth/factor/totp", map[string]string{"code": totpCode("JBSWY3DPEHPK3PXP", time.Now().Unix()/30)}, challenge, 429)

	g := fixture(t)
	for i := 0; i < lockAfter; i++ {
		begin := decode[map[string]any](t, g.call(t, "POST", "/api/me/step-up", StepUpInput{}, g.admin, 200))
		g.call(t, "POST", "/api/me/step-up/finish", map[string]string{"challenge": begin["challenge"].(string), "password": "wrong-password-123"}, g.admin, 401)
	}
	begin := decode[map[string]any](t, g.call(t, "POST", "/api/me/step-up", StepUpInput{}, g.admin, 200))
	g.call(t, "POST", "/api/me/step-up/finish", map[string]string{"challenge": begin["challenge"].(string), "password": testPassword}, g.admin, 429)
	for i := 0; i < 30; i++ {
		if g.m.limitedFor("step-up-begin:"+g.id, 30, 15*time.Minute) {
			break
		}
	}
	g.call(t, "POST", "/api/me/step-up", StepUpInput{}, g.admin, 429)
}

// SSO enforcement answers before the password is checked, so a wrong
// and a right password look the same; a session that gains an enforced
// role through an access change ends.
func TestSSOEnforcementOrderAndElevation(t *testing.T) {
	f := fixture(t)
	ctx := context.Background()
	opID, op := f.addUser(t, "olive", "operator")
	if _, err := f.m.DB.Exec(ctx, `INSERT INTO auth_providers(id,name,kind,issuer,client_id,secret,enabled,policy) VALUES($1,'Workforce','oidc','https://idp.example','x','',true,'{"enforceRoles":["operator"]}')`, platform.ID()); err != nil {
		t.Fatal(err)
	}
	right := f.call(t, "POST", "/api/auth/login", map[string]string{"username": "olive", "password": testPassword}, nil, 403)
	wrong := f.call(t, "POST", "/api/auth/login", map[string]string{"username": "olive", "password": "wrong-password-123"}, nil, 403)
	if right.Body.String() != wrong.Body.String() {
		t.Fatalf("answers differ: %s / %s", right.Body.String(), wrong.Body.String())
	}
	// olive's existing session: enforcement applies once her access changes.
	f.m.DB.Exec(ctx, `UPDATE auth_providers SET policy='{"enforceRoles":["admin"]}'`)
	f.call(t, "GET", "/api/probe", nil, op, 200)
	f.m.DB.Exec(ctx, `INSERT INTO auth_elevations(id,user_id,role,justification,minutes,state,activated_at,expires_at) VALUES($1,$2,'admin','incident response',30,'active',now(),now()+interval '30 minutes')`, platform.ID(), opID)
	f.m.DB.Exec(ctx, `UPDATE users SET privilege_epoch=privilege_epoch+1 WHERE id=$1`, opID)
	if w := f.call(t, "GET", "/api/probe", nil, op, 401); !strings.Contains(w.Body.String(), "Workforce") {
		t.Fatalf("elevated session kept: %s", w.Body.String())
	}
}

// Step-up operations need a fresh sign-in or a proof for the operation:
// a step-up done for something else does not open them.
func TestStepUpOperationsIgnoreOtherStepUps(t *testing.T) {
	f := fixture(t)
	f.policy(t, func(p *SecurityPolicy) { p.StepUpOperations = []string{"POST /api/admin-probe"} })
	f.m.policyAt = time.Time{}
	f.stale(t, f.admin)
	begin := decode[map[string]any](t, f.call(t, "POST", "/api/me/step-up", StepUpInput{}, f.admin, 200))
	done := f.call(t, "POST", "/api/me/step-up/finish", map[string]string{"challenge": begin["challenge"].(string), "password": testPassword}, f.admin, 200)
	session := renewed(done, f.admin)
	f.call(t, "POST", "/api/admin-probe", nil, session, 403)
}

// Elevation approvals count once per account, even after a rename.
func TestElevationApprovalsKeyedByUserID(t *testing.T) {
	f := fixture(t)
	ctx := context.Background()
	f.policy(t, func(p *SecurityPolicy) { p.TwoPersonAdmin = true })
	_, op := f.addUser(t, "otto", "operator")
	id := decode[map[string]any](t, f.call(t, "POST", "/api/me/elevations", ElevationInput{Role: "admin", Minutes: 30, Justification: "rotate the certificates"}, op, 201))["id"].(string)
	f.call(t, "POST", "/api/authentication/elevations/"+id+"/decision", map[string]any{"approve": true}, f.admin, 200)
	f.m.DB.Exec(ctx, `UPDATE users SET username='administrator-renamed' WHERE id=$1`, f.id)
	f.call(t, "POST", "/api/authentication/elevations/"+id+"/decision", map[string]any{"approve": true}, f.admin, 409)
}

// Usernames are unique whatever their case.
func TestUsernamesUniqueIgnoringCase(t *testing.T) {
	f := fixture(t)
	f.call(t, "POST", "/api/users", map[string]string{"username": "ADMINISTRATOR", "password": testPassword, "role": "viewer"}, f.admin, 409)
	f.call(t, "POST", "/api/users", map[string]string{"username": "scim:bob", "password": testPassword, "role": "viewer"}, f.admin, 400)
	// Sign-in matches the name in any case.
	f.login(t, "Administrator", 200)
}

// A reset request answers at once, before the lookup and the mail; the
// username wins over an email address, and a name that is one account's
// username and another's address is refused.
func TestPasswordResetAsyncAndMatching(t *testing.T) {
	f := fixture(t)
	ctx := context.Background()
	f.call(t, "PUT", "/api/authentication/settings", AuthSettings{PublicURL: "https://manage.example.org"}, f.admin, 200)
	f.m.DB.Exec(ctx, `UPDATE auth_mail SET host='smtp.example.org',sender='noreply@example.org'`)
	release := make(chan struct{})
	sent := make(chan string, 4)
	f.m.SendMail = func(ctx context.Context, _ MailServer, to, _, _ string) error {
		<-release
		sent <- to
		return nil
	}
	f.call(t, "POST", "/api/users", map[string]string{"username": "carol@example.org", "password": testPassword, "role": "viewer"}, f.admin, 201)
	f.call(t, "POST", "/api/users", map[string]string{"username": "dave", "password": testPassword, "role": "viewer"}, f.admin, 201)
	f.m.DB.Exec(ctx, `UPDATE users SET email='admin@example.org' WHERE username='administrator'`)
	f.m.DB.Exec(ctx, `UPDATE users SET email='carol@example.org' WHERE username='dave'`)
	f.m.DB.Exec(ctx, `UPDATE users SET email='carol.real@example.org' WHERE username='carol@example.org'`)

	start := time.Now()
	f.call(t, "POST", "/api/auth/password-reset", map[string]string{"account": "Administrator"}, nil, 202)
	if time.Since(start) > 5*time.Second {
		t.Fatal("the answer waited for the mail")
	}
	close(release)
	f.call(t, "POST", "/api/auth/password-reset", map[string]string{"account": "carol@example.org"}, nil, 202)
	f.m.background.Wait()
	close(sent)
	got := []string{}
	for to := range sent {
		got = append(got, to)
	}
	if strings.Join(got, ",") != "admin@example.org" {
		t.Fatalf("mail went to %v", got)
	}
	var refused int
	f.m.DB.QueryRow(ctx, `SELECT count(*) FROM audit WHERE action='auth.reset.request' AND outcome LIKE 'refused:%'`).Scan(&refused)
	if refused != 1 {
		t.Fatal("ambiguous request not refused")
	}
}

// With Secure cookies the names carry __Host-; an older session's plain
// cookie is accepted once and moved, then never again.
func TestHostCookiesAndMigration(t *testing.T) {
	f := fixture(t)
	f.m.SecureCookie = true
	hostCookies.Store(true)
	t.Cleanup(func() { hostCookies.Store(false) })
	w := f.login(t, "administrator", 200)
	session := findCookie(t, w, "__Host-wmi_session")
	if !session.Secure || session.Path != "/" || session.Domain != "" {
		t.Fatalf("cookie %+v", session)
	}
	f.call(t, "GET", "/api/probe", nil, session, 200)
	// A new session under the old name is refused.
	f.call(t, "GET", "/api/probe", nil, &http.Cookie{Name: "wmi_session", Value: session.Value}, 401)
	// An older session (issued before the change) moves once.
	old := findCookie(t, f.login(t, "administrator", 200), "__Host-wmi_session")
	f.m.DB.Exec(context.Background(), `UPDATE sessions SET host_cookie=false WHERE token_hash=$1`, digest(old.Value))
	moved := f.call(t, "GET", "/api/probe", nil, &http.Cookie{Name: "wmi_session", Value: old.Value}, 200)
	if findCookie(t, moved, "__Host-wmi_session").Value != old.Value {
		t.Fatal("not moved to the new name")
	}
	f.call(t, "GET", "/api/probe", nil, &http.Cookie{Name: "wmi_session", Value: old.Value}, 401)
	f.call(t, "GET", "/api/probe", nil, &http.Cookie{Name: "__Host-wmi_session", Value: old.Value}, 200)
	// Challenge cookies under the old name are ignored.
	if cookieValue(func() *http.Request {
		r := httptest.NewRequest("GET", "/", nil)
		r.AddCookie(&http.Cookie{Name: "wmi_challenge", Value: "planted"})
		return r
	}(), "wmi_challenge") != "" {
		t.Fatal("a plain challenge cookie was read")
	}
}
