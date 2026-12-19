package plugins

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"

	"wemanageit/internal/pluginkit"
)

// TestFormLogin (plugin API 17): Core signs in with the login form itself,
// keeps only the named session cookie, sends it with requests to the
// connection's host, reuses it until a 401 and then signs in again. A
// refused sign-in names the HTTP status only, never what the service said.
func TestFormLogin(t *testing.T) {
	m, _ := testModule(t)
	var logins atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/admin" {
			t.Errorf("login at %s", r.URL.Path)
		}
		_ = r.ParseForm()
		if r.PostForm.Get("token") != "s3cret" {
			w.WriteHeader(401)
			w.Write([]byte("wrong token s3cret-echo"))
			return
		}
		n := logins.Add(1)
		http.SetCookie(w, &http.Cookie{Name: "VW_ADMIN", Value: "session-" + string(rune('0'+n)), MaxAge: 1200})
		http.SetCookie(w, &http.Cookie{Name: "tracking", Value: "x"})
		w.WriteHeader(302)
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
	if req, _ = send(true); logins.Load() != 2 || req.Header.Get("Cookie") != "VW_ADMIN=session-2" {
		t.Fatalf("after a 401 it signs in again: %d logins, %q", logins.Load(), req.Header.Get("Cookie"))
	}
	e.Values = map[string]string{"url": srv.URL, "internal": "true", "token": "wrong"}
	_, err = send(true)
	if err == nil || !strings.Contains(err.Error(), "HTTP 401") || strings.Contains(err.Error(), "echo") {
		t.Fatalf("a refused sign-in: %v", err)
	}
	// Without the private network switch, this machine is not reached.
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
// servers named to Core; a hook must ask for the backupState group.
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
	if err := call(invocation{}, []string{"s1", "s2"}); err != nil || strings.Join(asked, ",") != "s1,s2" {
		t.Fatalf("background run: %v %v", err, asked)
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
		"too many":       {invocation{}, []any{many}},
		"not a list":     {invocation{}, []any{"s1"}},
		"hook not asked": {invocation{Hook: &pluginkit.Hook{ID: "site"}}, nil},
	} {
		if err := call(c.inv, c.args...); err == nil {
			t.Errorf("%s: allowed", name)
		}
	}
	if err := call(invocation{Hook: &pluginkit.Hook{ID: "site", Host: []string{"backupState"}}}, []string{"s1"}); err != nil {
		t.Fatalf("a hook that asks: %v", err)
	}
}
