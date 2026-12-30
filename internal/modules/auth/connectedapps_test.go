package auth

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"testing"

	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
)

const botReturn = "https://bot.example.org/wemanageit/callback"

// appFixture is a fixture with a small catalog, so scopes mean something:
// /api/probe is probe:read and /api/admin-probe admin-probe:write.
type appFixture struct {
	authFixture
	t   *testing.T
	app ConnectedAppSecret
}

func newAppFixture(t *testing.T) *appFixture {
	f := &appFixture{authFixture: fixture(t), t: t}
	f.m.Operations = func() []Operation {
		return []Operation{{Method: "GET", Path: "/api/probe", Access: "user"}, {Method: "POST", Path: "/api/admin-probe", Access: "user"}, {Method: "GET", Path: "/api/me/api-keys", Access: "session"}}
	}
	f.m.ScopeOf = func(method, path string) string {
		verb := "write"
		if method == "GET" {
			verb = "read"
		}
		return strings.Split(path, "/")[2] + ":" + verb
	}
	f.m.ExplicitScopes = []string{"probe:reveal"}
	f.m.ValidScope = func(s string) bool { return strings.Contains(s, ":") }
	f.app = decode[ConnectedAppSecret](t, f.call(t, "POST", "/api/iam/connected-apps", f.input(), f.admin, 201))
	return f
}

func (f *appFixture) input() ConnectedAppInput {
	return ConnectedAppInput{Name: "Team Bot", Description: "Tasks from chat", RedirectURI: botReturn, Scopes: []string{"probe:read", "admin-probe:write"}, Enabled: true}
}

func (f *appFixture) request() ConnectedAppRequest {
	return ConnectedAppRequest{ResponseType: "code", ClientID: f.app.ClientID, RedirectURI: botReturn, Scope: "probe:read", State: "state-1", CodeChallenge: desktopChallenge(desktopVerifier), CodeChallengeMethod: "S256"}
}

func (f *appFixture) approve(cookie *http.Cookie, in ConnectedAppRequest) string {
	f.t.Helper()
	to, err := url.Parse(decode[ConnectedAppRedirect](f.t, f.call(f.t, "POST", "/api/me/connected-apps/approve", in, cookie, 200)).Redirect)
	if err != nil || to.Scheme+"://"+to.Host+to.Path != botReturn || to.Query().Get("state") != "state-1" || to.Query().Get("code") == "" {
		f.t.Fatalf("redirect %v", to)
	}
	return to.Query().Get("code")
}

func (f *appFixture) form(path string, v url.Values, status int) *httptest.ResponseRecorder {
	f.t.Helper()
	if !v.Has("client_id") {
		v.Set("client_id", f.app.ClientID)
		v.Set("client_secret", f.app.Secret)
	}
	r := httptest.NewRequest("POST", path, strings.NewReader(v.Encode()))
	r.RemoteAddr = "127.0.0.1:50000"
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	w := httptest.NewRecorder()
	f.handler.ServeHTTP(w, r)
	if w.Code != status {
		f.t.Fatalf("POST %s: got %d want %d: %s", path, w.Code, status, w.Body.String())
	}
	return w
}

type appTokens struct {
	Access  string `json:"access_token"`
	Refresh string `json:"refresh_token"`
	Scope   string `json:"scope"`
	Expires int    `json:"expires_in"`
}

func codeForm(code string) url.Values {
	return url.Values{"grant_type": {"authorization_code"}, "code": {code}, "redirect_uri": {botReturn}, "code_verifier": {desktopVerifier}}
}

func refreshForm(token string) url.Values {
	return url.Values{"grant_type": {"refresh_token"}, "refresh_token": {token}}
}

func (f *appFixture) connect(cookie *http.Cookie) appTokens {
	f.t.Helper()
	return decode[appTokens](f.t, f.form("/oauth/apps/token", codeForm(f.approve(cookie, f.request())), 200))
}

func (f *appFixture) bearer(token, method, path string, status int) *httptest.ResponseRecorder {
	f.t.Helper()
	r := httptest.NewRequest(method, path, nil)
	r.RemoteAddr = "127.0.0.1:50000"
	r.Header.Set("Authorization", "Bearer "+token)
	r.Header.Set("X-WMI-Request", "1")
	w := httptest.NewRecorder()
	f.handler.ServeHTTP(w, r)
	if w.Code != status {
		f.t.Fatalf("%s %s: got %d want %d: %s", method, path, w.Code, status, w.Body.String())
	}
	return w
}

func (f *appFixture) exec(sql string, args ...any) {
	f.t.Helper()
	if _, err := f.m.DB.Exec(context.Background(), sql, args...); err != nil {
		f.t.Fatal(err)
	}
}

func TestConnectedAppLogin(t *testing.T) {
	f := newAppFixture(t)
	review := decode[ConnectedAppReview](t, f.call(t, "POST", "/api/me/connected-apps/review", f.request(), f.admin, 200))
	if review.Name != "Team Bot" || review.ReturnTo != "https://bot.example.org" || !slices.Equal(review.Scopes, []string{"probe:read"}) || review.Username != "administrator" {
		t.Fatalf("review %+v", review)
	}
	got := f.connect(f.admin)
	if !strings.HasPrefix(got.Access, "wmiu_") || got.Refresh == "" || got.Scope != "probe:read" || got.Expires != 3600 {
		t.Fatalf("tokens %+v", got)
	}

	// It acts as the person, as a viewer though they are an administrator.
	u := decode[platform.User](t, f.bearer(got.Access, "GET", "/api/probe", 200))
	if u.ID != f.id || u.Role != "viewer" {
		t.Fatalf("acts as %+v", u)
	}
	// Outside the approved scopes, uncatalogued, or account security: no.
	f.bearer(got.Access, "POST", "/api/admin-probe", 403)
	f.bearer(got.Access, "POST", "/api/recent-probe", 403)
	f.bearer(got.Access, "GET", "/api/me/api-keys", 403)
	f.bearer(got.Access, "GET", "/api/me/connected-apps", 403)
	f.bearer(got.Access, "GET", "/api/iam/connected-apps", 403)
	// A refresh token opens nothing itself.
	f.bearer(got.Refresh, "GET", "/api/probe", 401)

	mine := decode[[]AppConnection](t, f.call(t, "GET", "/api/me/connected-apps", nil, f.admin, 200))
	if len(mine) != 1 || mine[0].Name != "Team Bot" || mine[0].LastUsed == nil {
		t.Fatalf("mine %+v", mine)
	}
	if apps := decode[[]ConnectedApp](t, f.call(t, "GET", "/api/iam/connected-apps", nil, f.admin, 200)); len(apps) != 1 || apps[0].People != 1 {
		t.Fatalf("apps %+v", apps)
	}
	f.call(t, "DELETE", "/api/me/connected-apps/"+mine[0].ID, nil, f.admin, 200)
	f.bearer(got.Access, "GET", "/api/probe", 401)
	f.form("/oauth/apps/token", refreshForm(got.Refresh), 400)

	// Nothing given out is stored as it is.
	var leaked bool
	f.m.DB.QueryRow(context.Background(), `SELECT EXISTS(SELECT 1 FROM auth_connected_apps WHERE secret_digest=$1) OR EXISTS(SELECT 1 FROM auth_app_tokens WHERE digest LIKE 'wmi%')`, f.app.Secret).Scan(&leaked)
	if leaked {
		t.Fatal("a secret is stored in the clear")
	}
}

// Scopes never widen a login past the viewer role, even when it holds one
// for something only administrators do.
func TestConnectedAppRoleStaysViewer(t *testing.T) {
	f := newAppFixture(t)
	in := f.request()
	in.Scope = ""
	got := decode[appTokens](t, f.form("/oauth/apps/token", codeForm(f.approve(f.admin, in)), 200))
	if got.Scope != "admin-probe:write probe:read" {
		t.Fatalf("scope %q", got.Scope)
	}
	if w := f.bearer(got.Access, "POST", "/api/admin-probe", 403); strings.Contains(w.Body.String(), `"scope"`) {
		t.Fatalf("refused for its scope, not its role: %s", w.Body)
	}
}

func TestConnectedAppRequestChecks(t *testing.T) {
	f := newAppFixture(t)
	for name, change := range map[string]func(*ConnectedAppRequest){
		"unknown app":     func(r *ConnectedAppRequest) { r.ClientID = "app_nope" },
		"longer return":   func(r *ConnectedAppRequest) { r.RedirectURI += "/more" },
		"query in return": func(r *ConnectedAppRequest) { r.RedirectURI += "?x=1" },
		"other host":      func(r *ConnectedAppRequest) { r.RedirectURI = "https://evil.example.org/wemanageit/callback" },
		"implicit":        func(r *ConnectedAppRequest) { r.ResponseType = "token" },
		"plain PKCE":      func(r *ConnectedAppRequest) { r.CodeChallengeMethod = "plain" },
		"no PKCE":         func(r *ConnectedAppRequest) { r.CodeChallenge = "" },
		"no state":        func(r *ConnectedAppRequest) { r.State = "" },
		"extra scope":     func(r *ConnectedAppRequest) { r.Scope = "probe:read secrets:read" },
		"wildcard scope":  func(r *ConnectedAppRequest) { r.Scope = "*:read" },
	} {
		t.Run(name, func(t *testing.T) {
			in := f.request()
			change(&in)
			want := 400
			if name == "unknown app" {
				want = 404
			}
			for _, path := range []string{"review", "approve", "decline"} {
				if w := f.call(t, "POST", "/api/me/connected-apps/"+path, in, f.admin, want); strings.Contains(w.Body.String(), "redirect\"") {
					t.Fatalf("%s sends the browser away: %s", path, w.Body)
				}
			}
		})
	}
	to, _ := url.Parse(decode[ConnectedAppRedirect](t, f.call(t, "POST", "/api/me/connected-apps/decline", f.request(), f.admin, 200)).Redirect)
	if to.Query().Get("error") != "access_denied" || to.Query().Get("state") != "state-1" || to.Query().Has("code") {
		t.Fatalf("decline %v", to)
	}
	f.call(t, "POST", "/api/me/connected-apps/approve", f.request(), nil, 401)
	// An old sign-in must be confirmed; a desktop session cannot approve.
	f.exec(`UPDATE sessions SET authenticated_at=now()-interval '1 hour'`)
	if w := f.call(t, "POST", "/api/me/connected-apps/approve", f.request(), f.admin, 403); !strings.Contains(w.Body.String(), "stepUp") {
		t.Fatalf("no step-up: %s", w.Body)
	}
	f.exec(`UPDATE sessions SET authenticated_at=now(),client='desktop'`)
	f.call(t, "POST", "/api/me/connected-apps/approve", f.request(), f.admin, 403)
}

func TestConnectedAppCodes(t *testing.T) {
	f := newAppFixture(t)
	for name, change := range map[string]func(url.Values){
		"verifier": func(v url.Values) { v.Set("code_verifier", desktopVerifier+"x") },
		"return":   func(v url.Values) { v.Set("redirect_uri", botReturn+"/") },
	} {
		t.Run(name, func(t *testing.T) {
			v := codeForm(f.approve(f.admin, f.request()))
			good := url.Values{}
			for k := range v {
				good.Set(k, v.Get(k))
			}
			change(v)
			f.form("/oauth/apps/token", v, 400)
			// The code is gone afterwards.
			f.form("/oauth/apps/token", good, 400)
		})
	}

	code := f.approve(f.admin, f.request())
	f.exec(`UPDATE auth_app_tokens SET expires_at=now()-interval '1 second' WHERE digest=$1`, digest(code))
	f.form("/oauth/apps/token", codeForm(code), 400)

	// A code used twice ends the login it made.
	code = f.approve(f.admin, f.request())
	got := decode[appTokens](t, f.form("/oauth/apps/token", codeForm(code), 200))
	f.bearer(got.Access, "GET", "/api/probe", 200)
	f.form("/oauth/apps/token", codeForm(code), 400)
	f.bearer(got.Access, "GET", "/api/probe", 401)

	// Another app cannot use a code or a refresh token, nor end the login.
	in := f.input()
	in.Name = "Other"
	other := decode[ConnectedAppSecret](t, f.call(t, "POST", "/api/iam/connected-apps", in, f.admin, 201))
	as := func(v url.Values) url.Values {
		v.Set("client_id", other.ClientID)
		v.Set("client_secret", other.Secret)
		return v
	}
	code = f.approve(f.admin, f.request())
	f.form("/oauth/apps/token", as(codeForm(code)), 400)
	got = decode[appTokens](t, f.form("/oauth/apps/token", codeForm(code), 200))
	f.form("/oauth/apps/token", as(refreshForm(got.Refresh)), 400)
	f.form("/oauth/apps/revoke", as(url.Values{"token": {got.Refresh}}), 200)
	f.bearer(got.Access, "GET", "/api/probe", 200)

	// The app must prove itself, and a refused app spends nothing.
	wrong := refreshForm(got.Refresh)
	wrong.Set("client_id", f.app.ClientID)
	wrong.Set("client_secret", other.Secret)
	f.form("/oauth/apps/token", wrong, 401)
	f.form("/oauth/apps/token", url.Values{"grant_type": {"client_credentials"}}, 400)
	got = decode[appTokens](t, f.form("/oauth/apps/token", refreshForm(got.Refresh), 200))
	f.form("/oauth/apps/revoke", url.Values{"token": {got.Access}}, 200)
	f.form("/oauth/apps/token", refreshForm(got.Refresh), 400)
	f.form("/oauth/apps/revoke", url.Values{"token": {"unknown"}}, 200)
}

func TestConnectedAppRefresh(t *testing.T) {
	f := newAppFixture(t)
	first := f.connect(f.admin)
	f.exec(`UPDATE auth_app_tokens SET expires_at=now()-interval '1 second' WHERE kind='access'`)
	f.bearer(first.Access, "GET", "/api/probe", 401)
	second := decode[appTokens](t, f.form("/oauth/apps/token", refreshForm(first.Refresh), 200))
	f.bearer(second.Access, "GET", "/api/probe", 200)
	// The first refresh token again means a copy: everything ends.
	f.form("/oauth/apps/token", refreshForm(first.Refresh), 400)
	f.bearer(second.Access, "GET", "/api/probe", 401)
	f.form("/oauth/apps/token", refreshForm(second.Refresh), 400)
	if n := countRows(context.Background(), f.m.DB, `SELECT count(*) FROM audit WHERE action='auth.connected-app.disconnect' AND outcome='failed: refresh used twice'`); n != 1 {
		t.Fatalf("%d audit entries", n)
	}
	// Unused for 90 days.
	idle := f.connect(f.admin)
	f.exec(`UPDATE auth_app_tokens SET expires_at=now()-interval '1 second' WHERE kind='refresh'`)
	f.form("/oauth/apps/token", refreshForm(idle.Refresh), 400)
}

func TestConnectedAppAdministration(t *testing.T) {
	f := newAppFixture(t)
	for name, change := range map[string]func(*ConnectedAppInput){
		"http":            func(i *ConnectedAppInput) { i.RedirectURI = "http://bot.example.org/cb" },
		"script":          func(i *ConnectedAppInput) { i.RedirectURI = "javascript:alert(1)" },
		"credentials":     func(i *ConnectedAppInput) { i.RedirectURI = "https://a@bot.example.org/cb" },
		"fragment":        func(i *ConnectedAppInput) { i.RedirectURI = botReturn + "#x" },
		"query":           func(i *ConnectedAppInput) { i.RedirectURI = botReturn + "?x=1" },
		"no scopes":       func(i *ConnectedAppInput) { i.Scopes = nil },
		"wildcard":        func(i *ConnectedAppInput) { i.Scopes = []string{"*:read"} },
		"group wildcard":  func(i *ConnectedAppInput) { i.Scopes = []string{"probe:*"} },
		"explicit":        func(i *ConnectedAppInput) { i.Scopes = []string{"probe:reveal"} },
		"no name":         func(i *ConnectedAppInput) { i.Name = " " },
		"name taken":      func(i *ConnectedAppInput) { i.Name = "team bot" },
		"long decription": func(i *ConnectedAppInput) { i.Description = strings.Repeat("x", 301) },
	} {
		t.Run(name, func(t *testing.T) {
			in := f.input()
			in.Name = "Another"
			change(&in)
			want := 400
			if name == "name taken" {
				want = 409
			}
			f.call(t, "POST", "/api/iam/connected-apps", in, f.admin, want)
		})
	}
	path := "/api/iam/connected-apps/" + f.app.ID
	in := f.request()
	in.Scope = ""
	got := decode[appTokens](t, f.form("/oauth/apps/token", codeForm(f.approve(f.admin, in)), 200))

	// Turned off, nothing works; turned on, the login goes on.
	app := f.input()
	app.Enabled = false
	f.call(t, "PUT", path, app, f.admin, 200)
	f.bearer(got.Access, "GET", "/api/probe", 401)
	f.form("/oauth/apps/token", refreshForm(got.Refresh), 401)
	f.call(t, "POST", "/api/me/connected-apps/approve", f.request(), f.admin, 404)
	app.Enabled = true
	f.call(t, "PUT", path, app, f.admin, 200)
	f.bearer(got.Access, "GET", "/api/probe", 200)

	// A scope taken from the app leaves every login at once; with none
	// left, the login is refused rather than unlimited.
	app.Scopes = []string{"admin-probe:write"}
	f.call(t, "PUT", path, app, f.admin, 200)
	f.bearer(got.Access, "GET", "/api/probe", 403)
	app.Scopes = []string{"other:read"}
	f.call(t, "PUT", path, app, f.admin, 200)
	f.bearer(got.Access, "GET", "/api/probe", 403)
	f.bearer(got.Access, "POST", "/api/admin-probe", 403)
	f.call(t, "PUT", path, f.input(), f.admin, 200)

	// A new secret replaces the old one and keeps people connected.
	old := f.app
	f.app = decode[ConnectedAppSecret](t, f.call(t, "POST", path+"/secret", nil, f.admin, 200))
	if f.app.ClientID != old.ClientID || f.app.Secret == old.Secret {
		t.Fatalf("secret %+v", f.app)
	}
	stale := refreshForm(got.Refresh)
	stale.Set("client_id", old.ClientID)
	stale.Set("client_secret", old.Secret)
	f.form("/oauth/apps/token", stale, 401)
	got = decode[appTokens](t, f.form("/oauth/apps/token", refreshForm(got.Refresh), 200))

	f.call(t, "DELETE", path+"/connections", nil, f.admin, 200)
	f.bearer(got.Access, "GET", "/api/probe", 401)
	got = f.connect(f.admin)
	f.call(t, "DELETE", path, nil, f.admin, 200)
	f.bearer(got.Access, "GET", "/api/probe", 401)
	f.call(t, "DELETE", path, nil, f.admin, 404)
}

// A login ends with the account's keys, and people see and end only
// their own.
func TestConnectedAppAccounts(t *testing.T) {
	f := newAppFixture(t)
	u := decode[platform.User](t, f.call(t, "POST", "/api/users", map[string]string{"username": "worker", "password": testPassword, "role": "operator"}, f.admin, 201))
	worker := findCookie(t, f.login(t, "worker", 200), "wmi_session")
	f.call(t, "GET", "/api/iam/connected-apps", nil, worker, 403)
	f.call(t, "POST", "/api/iam/connected-apps", f.input(), worker, 403)

	got := f.connect(worker)
	mine := decode[[]AppConnection](t, f.call(t, "GET", "/api/me/connected-apps", nil, worker, 200))
	f.call(t, "DELETE", "/api/me/connected-apps/"+mine[0].ID, nil, f.admin, 404)
	if list := decode[[]AppConnection](t, f.call(t, "GET", "/api/me/connected-apps", nil, f.admin, 200)); len(list) != 0 {
		t.Fatalf("sees another person's: %+v", list)
	}

	// Signing them out everywhere ends it, as it does their API keys.
	f.call(t, "DELETE", "/api/authentication/users/"+u.ID+"/sessions", nil, f.admin, 200)
	f.bearer(got.Access, "GET", "/api/probe", 401)

	worker = findCookie(t, f.login(t, "worker", 200), "wmi_session")
	got = f.connect(worker)
	f.call(t, "PUT", "/api/authentication/users/"+u.ID, map[string]string{"status": "disabled"}, f.admin, 200)
	f.bearer(got.Access, "GET", "/api/probe", 401)
	f.form("/oauth/apps/token", refreshForm(got.Refresh), 400)
	f.call(t, "PUT", "/api/authentication/users/"+u.ID, map[string]string{"status": "active"}, f.admin, 200)
	f.bearer(got.Access, "GET", "/api/probe", 401)
}

// Logins act on the platform; tenants have no connected apps.
func TestConnectedAppsClosedInTenants(t *testing.T) {
	w := httptest.NewRecorder()
	r := httptest.NewRequest("GET", "/api/me/connected-apps", nil)
	if !appsClosed(w, r.WithContext(tenant.With(r.Context(), tenant.ID(7)))) || w.Code != 403 {
		t.Fatal("open inside a tenant")
	}
	if appsClosed(httptest.NewRecorder(), r) {
		t.Fatal("closed on the platform")
	}
}
