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

// TestAdminMFAReset lets an administrator who signed in recently remove
// another person's second factors with a recorded reason, signing them out
// everywhere; nobody else can, and not for themselves.
func TestAdminMFAReset(t *testing.T) {
	f := newBackupFixture(t)
	user := idFrom(f.call("POST", "/api/users", map[string]string{"username": "lost-phone", "password": "lost-phone-password", "role": "operator"}, 201))
	jar, _ := cookiejar.New(nil)
	session := &http.Client{Jar: jar, Transport: f.admin.Transport}
	as := func(c *http.Client, method, path string, body any, want int) []byte {
		t.Helper()
		b, _ := json.Marshal(body)
		req, _ := http.NewRequestWithContext(f.ctx, method, f.srv.URL+path, bytes.NewReader(b))
		req.Header.Set("X-WMI-Request", "1")
		req.Header.Set("Content-Type", "application/json")
		res, err := c.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		out, _ := io.ReadAll(res.Body)
		if res.StatusCode != want {
			t.Fatalf("%s %s: %d %s", method, path, res.StatusCode, out)
		}
		return out
	}
	as(session, "POST", "/api/auth/login", map[string]string{"username": "lost-phone", "password": "lost-phone-password"}, 200)
	// The person has an authenticator and recovery codes.
	f.db.Exec(f.ctx, `INSERT INTO auth_totp(user_id,secret) VALUES($1,'sealed')`, user)
	f.db.Exec(f.ctx, `INSERT INTO auth_recovery VALUES($1,'a'),($1,'b')`, user)
	type listed struct {
		Username string
		MFA      bool
	}
	mfa := func() bool {
		var users []listed
		json.Unmarshal(f.call("GET", "/api/users", nil, 200), &users)
		for _, u := range users {
			if u.Username == "lost-phone" {
				return u.MFA
			}
		}
		t.Fatal("user not listed")
		return false
	}
	if !mfa() {
		t.Fatal("MFA not shown")
	}
	reset := "/api/users/" + user + "/mfa/reset"
	// An operator cannot; an administrator needs a reason; not for oneself.
	as(session, "POST", reset, map[string]string{"reason": "lost my phone"}, 403)
	f.call("POST", reset, map[string]string{"reason": "no"}, 400)
	var admin string
	f.db.QueryRow(f.ctx, `SELECT id::text FROM users WHERE username='backup-admin'`).Scan(&admin)
	f.call("POST", "/api/users/"+admin+"/mfa/reset", map[string]string{"reason": "testing self reset"}, 400)
	var out struct {
		Username string
		Removed  int
	}
	json.Unmarshal(f.call("POST", reset, map[string]string{"reason": "Phone lost; identity confirmed by video call"}, 200), &out)
	if out.Username != "lost-phone" || out.Removed != 3 || mfa() {
		t.Fatalf("reset %+v", out)
	}
	// Signed out everywhere, and recorded with the reason.
	as(session, "GET", "/api/me", nil, 401)
	var outcome string
	f.db.QueryRow(f.ctx, `SELECT outcome FROM audit WHERE action='user.mfa.reset' AND resource=$1`, user).Scan(&outcome)
	if !strings.Contains(outcome, "identity confirmed by video call") {
		t.Fatalf("audit %q", outcome)
	}
	f.call("POST", "/api/users/00000000-0000-4000-8000-000000000000/mfa/reset", map[string]string{"reason": "nobody at all"}, 404)
	// The person signs in with the password alone and can set up again.
	as(session, "POST", "/api/auth/login", map[string]string{"username": "lost-phone", "password": "lost-phone-password"}, 200)
}
