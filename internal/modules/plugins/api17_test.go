package plugins

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"wemanageit/internal/pluginkit"
)

// TestFormLogin (plugin API 17): Core signs in with the login form itself,
// keeps only the named session cookie, sends it with requests to the
// connection's host, reuses it until a 401 and then signs in again. A
// refused sign-in names the HTTP status only, never what the service said.
// Review fixes: one sign-in at a time; a new session refused at once
// pauses signing in (5 minutes, growing); only a 2xx counts unless the
// manifest's success check says otherwise; an expired cookie is not kept;
// the login form uses the host's certificate pin.
func TestFormLogin(t *testing.T) {
	m, _ := testModule(t)
	var logins atomic.Int32
	var loginStatus, apiStatus atomic.Int32
	loginStatus.Store(200)
	apiStatus.Store(200)
	var expired, sameCookie atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/api/users":
			w.WriteHeader(int(apiStatus.Load()))
			return
		case r.URL.Path != "/admin":
			t.Errorf("login at %s", r.URL.Path)
		case r.Method == "GET":
			http.SetCookie(w, &http.Cookie{Name: "VW_ADMIN", Value: "anonymous"})
			return
		}
		_ = r.ParseForm()
		if r.PostForm.Get("token") != "s3cret" {
			w.WriteHeader(401)
			w.Write([]byte("wrong token s3cret-echo"))
			return
		}
		n := logins.Add(1)
		c := &http.Cookie{Name: "VW_ADMIN", Value: "session-" + strconv.Itoa(int(n)), MaxAge: 1200}
		if expired.Load() {
			c = &http.Cookie{Name: "VW_ADMIN", Value: "deleted", Expires: time.Now().Add(-time.Hour)}
		}
		if sameCookie.Load() {
			c.Value = "anonymous"
		}
		http.SetCookie(w, c)
		http.SetCookie(w, &http.Cookie{Name: "tracking", Value: "x"})
		w.WriteHeader(int(loginStatus.Load()))
	}))
	defer srv.Close()
	var mf pluginkit.Manifest
	raw := strings.Replace(api17FormManifest, `"type":"url","required":true}`, `"type":"url","required":true,"private":"internal"},{"id":"internal","label":"Internal","type":"boolean"}`, 1)
	if err := json.Unmarshal([]byte(raw), &mf); err != nil {
		t.Fatal(err)
	}
	if p := mf.Problems(map[string]bool{"main.ts": true}); len(p) != 0 {
		t.Fatalf("fixture: %v", p)
	}
	// Kept sessions belong to an installed plugin.
	if _, err := m.DB.Exec(context.Background(), `INSERT INTO plugins(id,version,tier,source,source_name,manifest,digest,bundle,sha256,installed_by) VALUES($1,'1.0.0','community','test','Test',$2,'d',''::bytea,'s','admin')`, mf.ID, raw); err != nil {
		t.Fatal(err)
	}
	values := map[string]string{"url": srv.URL, "internal": "true", "token": "s3cret"}
	e := &egressFor{Plugin: &Installed{ID: mf.ID, Manifest: mf}, Connection: "c1", Values: values, Private: true}
	key := formKey(e, 0)
	// forget drops the kept session and what this Core remembers of signing
	// in, as if time had passed.
	forget := func() {
		m.DB.Exec(context.Background(), `DELETE FROM plugin_sessions WHERE plugin=$1`, mf.ID)
		formLogins.mu.Lock()
		delete(formLogins.last, key)
		delete(formLogins.failed, key)
		formLogins.mu.Unlock()
	}
	send := func(fresh bool) (*http.Request, error) {
		u, _ := url.Parse(srv.URL + "/api/users")
		req := &http.Request{Method: "GET", URL: u, Header: http.Header{}}
		renew, err := m.authorizeRequest(context.Background(), e, req, fresh)
		if err == nil && !renew {
			t.Error("a form login is renewed after a 401")
		}
		return req, err
	}
	req, err := send(false)
	if err != nil {
		t.Fatal(err)
	}
	if c, _ := req.Cookie("VW_ADMIN"); c == nil || c.Value != "session-1" {
		t.Fatalf("cookie %v", req.Header)
	}
	if _, err := req.Cookie("tracking"); err == nil {
		t.Error("a cookie the manifest does not name was kept")
	}
	if req, _ = send(false); logins.Load() != 1 || req.Header.Get("Cookie") != "VW_ADMIN=session-1" {
		t.Fatalf("the kept session is reused: %d logins, %q", logins.Load(), req.Header.Get("Cookie"))
	}
	// A session made a moment ago is not replaced at once.
	if req, _ = send(true); logins.Load() != 1 {
		t.Fatalf("a session just made is reused: %d logins", logins.Load())
	}
	formLogins.mu.Lock()
	delete(formLogins.last, key)
	formLogins.mu.Unlock()
	if req, _ = send(true); logins.Load() != 2 || req.Header.Get("Cookie") != "VW_ADMIN=session-2" {
		t.Fatalf("after a 401 it signs in again: %d logins, %q", logins.Load(), req.Header.Get("Cookie"))
	}
	// Many requests at once sign in once.
	forget()
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() { send(false) })
	}
	wg.Wait()
	if logins.Load() != 3 {
		t.Fatalf("eight requests at once signed in %d times", logins.Load()-2)
	}
	// A new session refused at once pauses signing in.
	forget()
	apiStatus.Store(401)
	res, err := m.coreRequest(context.Background(), e, "", "GET", srv.URL+"/api/users", nil, nil)
	if err == nil {
		res.Body.Close()
	}
	before := logins.Load()
	if _, err = m.coreRequest(context.Background(), e, "", "GET", srv.URL+"/api/users", nil, nil); err == nil || !strings.Contains(err.Error(), "Signing in failed") || logins.Load() != before {
		t.Fatalf("after a refused session: %v, %d new logins", err, logins.Load()-before)
	}
	formLogins.mu.Lock()
	wait := formLogins.failed[key].wait
	formLogins.failed[key] = formFailure{until: time.Now().Add(-time.Second), wait: wait}
	formLogins.mu.Unlock()
	if res, err = m.coreRequest(context.Background(), e, "", "GET", srv.URL+"/api/users", nil, nil); err == nil {
		res.Body.Close()
	}
	formLogins.mu.Lock()
	again := formLogins.failed[key].wait
	formLogins.mu.Unlock()
	if wait != formBackoffFirst || again != 2*formBackoffFirst {
		t.Fatalf("pauses %v then %v", wait, again)
	}
	apiStatus.Store(200)
	forget()
	// A refused sign-in names only its status.
	e.Values = map[string]string{"url": srv.URL, "internal": "true", "token": "wrong"}
	_, err = send(true)
	if err == nil || !strings.Contains(err.Error(), "HTTP 401") || strings.Contains(err.Error(), "echo") {
		t.Fatalf("a refused sign-in: %v", err)
	}
	e.Values = values
	// A redirect that sets the cookie is not a sign-in by default.
	forget()
	loginStatus.Store(302)
	if _, err = send(false); err == nil || !strings.Contains(err.Error(), "HTTP 302") {
		t.Fatalf("a 302 counted as signed in: %v", err)
	}
	// With a success check it is, when the cookie changed from before.
	mf.Connection.Auth[0].Form.Success = &pluginkit.FormSuccess{Status: []int{302}, Cookie: "VW_ADMIN"}
	forget()
	if req, err = send(false); err != nil || !strings.HasPrefix(req.Header.Get("Cookie"), "VW_ADMIN=session-") {
		t.Fatalf("a 302 with the success check: %v %q", err, req.Header.Get("Cookie"))
	}
	sameCookie.Store(true)
	forget()
	if _, err = send(false); err == nil {
		t.Fatal("a cookie that kept its value from before signing in counted as signed in")
	}
	sameCookie.Store(false)
	mf.Connection.Auth[0].Form.Success = nil
	loginStatus.Store(200)
	// A cookie that already expired is the service clearing it.
	expired.Store(true)
	forget()
	if _, err = send(false); err == nil {
		t.Fatal("an expired cookie was kept as the session")
	}
	expired.Store(false)
	// The login form uses the host's certificate pin.
	pinned := *e
	pm := mf
	pm.Egress = []string{"{url} pin {fingerprint}"}
	pm.Connection.Fields = append(slices.Clone(pm.Connection.Fields), pluginkit.Field{ID: "fingerprint", Label: "Fingerprint", Type: "text"})
	pinned.Plugin = &Installed{ID: mf.ID, Manifest: pm}
	pinned.Values = map[string]string{"url": srv.URL, "internal": "true", "token": "s3cret", "fingerprint": strings.Repeat("ab", 32)}
	u, _ := url.Parse(srv.URL + "/admin")
	if pin := loginPin(&pinned, u); pin == "" {
		t.Fatal("the login form ignores the host's pin")
	}
	if _, err := m.formSignIn(context.Background(), &pinned, &pm.Connection.Auth[0], pinned.Values); err == nil || !strings.Contains(err.Error(), "pinned") {
		t.Fatalf("a pinned host over http: %v", err)
	}
	// Without the private network switch, this machine is not reached.
	forget()
	e.Values, e.Private = values, false
	if _, err = send(true); err == nil {
		t.Fatal("a form login reached a private address without the switch")
	}
}

const api17FormManifest = `{"id":"dev.example.vault","name":"Vault","version":"1.0.0","publisher":"Example","summary":"API 17 fixture","category":"other","license":"MIT","api":17,
 "connection":{"fields":[{"id":"url","label":"Address","type":"url","required":true},
   {"id":"token","label":"Admin Token","type":"secret","required":true}],
  "auth":[{"host":"{url}","type":"form-login","ttl":"20m","form":{"url":"{url}/admin","body":{"token":"{token}"},"cookies":["VW_ADMIN"]}}]},
 "egress":["{url}"],
 "handlers":{"list":{"file":"main.ts","export":"list","mode":"read"}}}`

// TestBackupStateHost (plugin API 17): ctx.backups.state needs host
// backups.read and API 17, refuses a workspace's connection and a caller
// who is not an administrator, takes at most 200 servers, and passes the
// servers named to Core. Without a caller only positively background runs
// (schedule, poll, job, Core's own) may read it: hooks, runs for nobody,
// Work forms, event webhooks, logins, consoles and contributions may not.
func TestBackupStateHost(t *testing.T) {
	var asked []string
	m := &Module{Host: Host{BackupState: func(_ context.Context, servers []string) (any, error) {
		asked = servers
		return map[string]any{"servers": []any{}}, nil
	}}}
	mf := &pluginkit.Manifest{ID: "dev.example.panel", API: 17, Host: []string{"backups.read"}}
	call := func(inv invocation, args ...any) error {
		c := hostCall{Fn: "backupState.read"}
		for _, a := range args {
			raw, _ := json.Marshal(a)
			c.Args = append(c.Args, raw)
		}
		if inv.Plugin == nil {
			inv.Plugin = mf
		}
		need := func(fn string) error {
			if !inv.Plugin.HostAllowed(fn) {
				return errors.New("not allowed")
			}
			return nil
		}
		if err := inv.allowed(c.Fn); err != nil {
			return err
		}
		_, err := m.backupState(context.Background(), inv, c, need)
		return err
	}
	for _, bg := range []invocation{{Background: "schedule"}, {Background: "poll"}, {Background: "job"}, {ForCore: true}} {
		if err := call(bg, []string{"s1", "s2"}); err != nil || strings.Join(asked, ",") != "s1,s2" {
			t.Fatalf("background run %+v: %v %v", bg, err, asked)
		}
	}
	if err := call(invocation{Caller: &Caller{ID: "u1", Role: "admin"}}); err != nil {
		t.Fatalf("an administrator: %v", err)
	}
	many := make([]string, 201)
	for name, c := range map[string]struct {
		inv  invocation
		args []any
	}{
		"operator":       {invocation{Caller: &Caller{ID: "u2", Role: "operator"}}, nil},
		"workspace":      {invocation{Owner: "ws-1"}, nil},
		"no host":        {invocation{Plugin: &pluginkit.Manifest{ID: "x", API: 17}}, nil},
		"api 16":         {invocation{Plugin: &pluginkit.Manifest{ID: "x", API: 16, Host: []string{"backups.read"}}}, nil},
		"too many":       {invocation{Background: "job"}, []any{many}},
		"not a list":     {invocation{Background: "job"}, []any{"s1"}},
		"hook not asked": {invocation{Hook: &pluginkit.Hook{ID: "site"}}, nil},
		"hook asking":    {invocation{Hook: &pluginkit.Hook{ID: "site", Host: []string{"backupState"}}}, nil},
		"event webhook":  {invocation{Connection: "c1"}, nil},
		"nobody":         {invocation{Nobody: true, Background: "job"}, nil},
		"work form":      {invocation{Purpose: "work"}, nil},
		"login":          {invocation{Login: true, ForCore: true, Purpose: "session"}, nil},
		"console":        {invocation{Console: true}, nil},
		"contribution":   {invocation{Contribution: "publish", ForCore: true}, nil},
		"hook as admin":  {invocation{Hook: &pluginkit.Hook{ID: "site"}, Caller: &Caller{ID: "u1", Role: "admin"}}, nil},
	} {
		if err := call(c.inv, c.args...); err == nil {
			t.Errorf("%s: allowed", name)
		}
	}
}

// TestAppBackupsHost (plugin API 24): ctx.backups.apps answers for the
// plugin's own contributed apps, under the rules of ctx.backups.state.
func TestAppBackupsHost(t *testing.T) {
	var asked []pluginkit.App
	m := &Module{Host: Host{AppBackups: func(_ context.Context, apps []pluginkit.App) (any, error) {
		asked = apps
		return []any{}, nil
	}}}
	apps := &pluginkit.Contributes{Apps: []pluginkit.App{{ID: "vault", Images: []string{"vault/*"}}}}
	call := func(mf pluginkit.Manifest, inv invocation) error {
		inv.Plugin = &mf
		_, err := m.backupState(context.Background(), inv, hostCall{Fn: "backupState.apps"}, func(string) error { return nil })
		return err
	}
	admin := invocation{Caller: &Caller{ID: "u1", Role: "admin"}}
	if err := call(pluginkit.Manifest{API: 24, Contributes: apps}, admin); err != nil || len(asked) != 1 || asked[0].ID != "vault" {
		t.Fatal(err, asked)
	}
	if call(pluginkit.Manifest{API: 23, Contributes: apps}, admin) == nil || call(pluginkit.Manifest{API: 24}, admin) == nil ||
		call(pluginkit.Manifest{API: 24, Contributes: apps}, invocation{Caller: &Caller{ID: "u2", Role: "operator"}}) == nil ||
		call(pluginkit.Manifest{API: 24, Contributes: apps}, invocation{Owner: "ws-1", Background: "job"}) == nil {
		t.Fatal("allowed")
	}
}
