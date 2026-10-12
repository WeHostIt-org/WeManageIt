package server

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/cookiejar"
	"strings"
	"testing"
)

// TestDisplayName lets people choose the name shown for them without
// changing the username they sign in with; directory accounts take their
// name from the directory.
func TestDisplayName(t *testing.T) {
	f := newBackupFixture(t)
	type me struct{ Username, DisplayName string }
	var m me
	json.Unmarshal(f.call("GET", "/api/me", nil, 200), &m)
	if m.Username != "backup-admin" || m.DisplayName != "" {
		t.Fatalf("before %+v", m)
	}
	f.call("PUT", "/api/me/profile", map[string]string{"displayName": strings.Repeat("x", 81)}, 400)
	f.call("PUT", "/api/me/profile", map[string]string{"displayName": "Line\nbreak"}, 400)
	json.Unmarshal(f.call("PUT", "/api/me/profile", map[string]string{"displayName": "  Kyle Handy  "}, 200), &m)
	json.Unmarshal(f.call("GET", "/api/me", nil, 200), &m)
	if m.Username != "backup-admin" || m.DisplayName != "Kyle Handy" {
		t.Fatalf("after %+v", m)
	}
	// The login identity is unchanged: signing in still uses the username.
	jar, _ := cookiejar.New(nil)
	c := &http.Client{Jar: jar, Transport: f.admin.Transport}
	login := func(user string) int {
		b, _ := json.Marshal(map[string]string{"username": user, "password": "backup-long-password"})
		req, _ := http.NewRequestWithContext(f.ctx, "POST", f.srv.URL+"/api/auth/login", bytes.NewReader(b))
		req.Header.Set("X-WMI-Request", "1")
		req.Header.Set("Content-Type", "application/json")
		res, err := c.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		io.Copy(io.Discard, res.Body)
		res.Body.Close()
		return res.StatusCode
	}
	if login("Kyle Handy") != 401 || login("backup-admin") != 200 {
		t.Fatal("sign-in does not use the username")
	}
	var users []struct{ Username, DisplayName string }
	json.Unmarshal(f.call("GET", "/api/users", nil, 200), &users)
	if users[0].DisplayName != "Kyle Handy" {
		t.Fatalf("users %+v", users)
	}
	// A directory account's name comes from the directory.
	var admin string
	f.db.QueryRow(f.ctx, `SELECT id::text FROM users WHERE username='backup-admin'`).Scan(&admin)
	f.db.Exec(f.ctx, `INSERT INTO auth_providers(id,name,kind,issuer,client_id,secret) VALUES('11111111-2222-4333-8444-555555555555','corp','ldap','ldap://corp','x','x')`)
	if _, err := f.db.Exec(f.ctx, `INSERT INTO auth_directory_users(user_id,provider_id,subject,directory_name) VALUES($1,'11111111-2222-4333-8444-555555555555','cn=kyle','Kyle H. (Directory)')`, admin); err != nil {
		t.Fatal(err)
	}
	json.Unmarshal(f.call("GET", "/api/me", nil, 200), &m)
	if m.DisplayName != "Kyle H. (Directory)" {
		t.Fatalf("directory name %+v", m)
	}
	f.call("PUT", "/api/me/profile", map[string]string{"displayName": "Someone else"}, 409)
	var account struct {
		DisplayName string
		NameManaged bool
	}
	json.Unmarshal(f.call("GET", "/api/me/account", nil, 200), &account)
	if !account.NameManaged || account.DisplayName != "Kyle H. (Directory)" {
		t.Fatalf("account %+v", account)
	}
}
