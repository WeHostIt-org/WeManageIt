package server

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/cookiejar"
	"regexp"
	"strings"
	"sync"
	"testing"
)

// mailCatcher is a plain SMTP server; its function returns the messages
// received since it was last called.
func mailCatcher(t *testing.T) (int, func() []string) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	var mu sync.Mutex
	got := []string{}
	go func() {
		for {
			conn, err := l.Accept()
			if err != nil {
				return
			}
			go func() {
				defer conn.Close()
				r := bufio.NewReader(conn)
				say := func(s string) { conn.Write([]byte(s + "\r\n")) }
				say("220 test ESMTP")
				data := false
				var message strings.Builder
				for {
					line, err := r.ReadString('\n')
					if err != nil {
						return
					}
					if data {
						if line == ".\r\n" {
							data = false
							mu.Lock()
							got = append(got, message.String())
							mu.Unlock()
							say("250 queued")
						} else {
							message.WriteString(line)
						}
						continue
					}
					cmd := strings.ToUpper(strings.TrimSpace(line))
					switch {
					case strings.HasPrefix(cmd, "EHLO"):
						say("250 test")
					case strings.HasPrefix(cmd, "RCPT"):
						message.WriteString(strings.TrimSpace(line) + "\r\n")
						say("250 ok")
					case cmd == "DATA":
						data = true
						say("354 go")
					case cmd == "QUIT":
						say("221 bye")
						return
					default:
						say("250 ok")
					}
				}
			}()
		}
	}()
	return l.Addr().(*net.TCPAddr).Port, func() []string {
		mu.Lock()
		defer mu.Unlock()
		out := got
		got = nil
		return out
	}
}

// TestPasswordReset resets a local account's password by email: set up
// mail and the public address, set email addresses, the same answer for
// unknown accounts, a single-use link that expires, every session signed
// out, and rate limits.
func TestPasswordReset(t *testing.T) {
	f := newBackupFixture(t)
	port, mails := mailCatcher(t)
	client := func() *http.Client {
		jar, _ := cookiejar.New(nil)
		return &http.Client{Jar: jar, Transport: f.admin.Transport}
	}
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
	anonymous := client()
	// Not set up yet: resets say so.
	as(anonymous, "POST", "/api/auth/password-reset", map[string]string{"account": "someone"}, 503)

	var mail struct{ Version int }
	json.Unmarshal(f.call("GET", "/api/authentication/mail", nil, 200), &mail)
	f.call("PUT", "/api/authentication/mail", map[string]any{"host": "127.0.0.1", "port": port, "security": "tls", "from": "not an address", "version": mail.Version}, 400)
	f.call("PUT", "/api/authentication/mail", map[string]any{"host": "127.0.0.1", "port": port, "security": "none", "username": "", "password": "smtp-secret", "from": "WeManageIt <noreply@example.com>", "version": mail.Version}, 200)
	if got := string(f.call("GET", "/api/authentication/mail", nil, 200)); strings.Contains(got, "smtp-secret") || !strings.Contains(got, `"hasPassword":true`) {
		t.Fatalf("mail settings %s", got)
	}
	f.call("POST", "/api/authentication/mail/test", map[string]string{"to": "ops@example.com"}, 200)
	if m := mails(); len(m) != 1 || !strings.Contains(m[0], "RCPT TO:<ops@example.com>") {
		t.Fatalf("test mail %v", m)
	}
	var settings map[string]any
	json.Unmarshal(f.call("GET", "/api/authentication/settings", nil, 200), &settings)
	settings["publicURL"] = "https://wmi.example.org"
	f.call("PUT", "/api/authentication/settings", settings, 200)

	// A local account with an email address, set by an administrator.
	user := idFrom(f.call("POST", "/api/users", map[string]string{"username": "reset-user", "password": "first-long-password", "role": "operator"}, 201))
	f.call("PUT", "/api/users/"+user+"/email", map[string]string{"email": "not-an-email"}, 400)
	f.call("PUT", "/api/users/"+user+"/email", map[string]string{"email": "reset-user@example.com"}, 200)
	session := client()
	as(session, "POST", "/api/auth/login", map[string]string{"username": "reset-user", "password": "first-long-password"}, 200)
	as(session, "PUT", "/api/me/email", map[string]string{"email": "reset@example.com", "current": "wrong"}, 403)
	as(session, "PUT", "/api/me/email", map[string]string{"email": "reset@example.com", "current": "first-long-password"}, 200)
	// WMI-1873: an address someone typed for themselves is remembered as
	// such until an administrator saves it.
	vouched := func() bool {
		var ok bool
		if err := f.db.QueryRow(context.Background(), `SELECT email<>'' AND email_self='' FROM users WHERE id::text=$1`, user).Scan(&ok); err != nil {
			t.Fatal(err)
		}
		return ok
	}
	if vouched() {
		t.Fatal("a self-typed address counts as confirmed")
	}
	f.call("PUT", "/api/users/"+user+"/email", map[string]string{"email": "reset@example.com"}, 200)
	if !vouched() {
		t.Fatal("an administrator's address does not count as confirmed")
	}
	as(session, "PUT", "/api/me/email", map[string]string{"email": "Reset@example.com", "current": "first-long-password"}, 200)
	if !vouched() {
		t.Fatal("saving the same address again took the confirmation away")
	}
	as(session, "PUT", "/api/me/email", map[string]string{"email": "reset@example.com", "current": "first-long-password"}, 200)
	var account struct {
		Email string
		Local bool
	}
	json.Unmarshal(as(session, "GET", "/api/me/account", nil, 200), &account)
	if account.Email != "reset@example.com" || !account.Local {
		t.Fatalf("account %+v", account)
	}

	// At most three links an hour per account: with three recent ones, no
	// mail, and the same answer.
	for _, d := range []string{"a", "b", "c"} {
		f.db.Exec(f.ctx, `INSERT INTO auth_password_resets(digest,user_id,expires_at,used_at) VALUES($1,$2,now(),now())`, d, user)
	}
	as(anonymous, "POST", "/api/auth/password-reset", map[string]string{"account": "reset-user"}, 202)
	// Reset mail is sent after the answer.
	f.app.Auth.Settle()
	if m := mails(); len(m) != 0 {
		t.Fatalf("a fourth link within the hour was sent: %v", m)
	}
	f.db.Exec(f.ctx, `DELETE FROM auth_password_resets`)

	// Unknown accounts get the same answer and no mail.
	unknown := as(anonymous, "POST", "/api/auth/password-reset", map[string]string{"account": "nobody"}, 202)
	known := as(anonymous, "POST", "/api/auth/password-reset", map[string]string{"account": "RESET@example.com"}, 202)
	if string(unknown) != string(known) {
		t.Fatalf("answers differ: %s / %s", unknown, known)
	}
	// Reset mail is sent after the answer.
	f.app.Auth.Settle()
	m := mails()
	if len(m) != 1 || !strings.Contains(m[0], "RCPT TO:<reset@example.com>") || !strings.Contains(m[0], "https://wmi.example.org/?reset=") {
		t.Fatalf("reset mail %v", m)
	}
	token := regexp.MustCompile(`\?reset=([A-Za-z0-9_-]+)`).FindStringSubmatch(m[0])[1]

	// The link sets a new password once and signs out every session.
	as(anonymous, "POST", "/api/auth/password-reset/confirm", map[string]string{"token": token, "password": "short"}, 400)
	as(anonymous, "POST", "/api/auth/password-reset/confirm", map[string]string{"token": "wrong", "password": "second-long-password"}, 400)
	as(session, "GET", "/api/me", nil, 200)
	as(anonymous, "POST", "/api/auth/password-reset/confirm", map[string]string{"token": token, "password": "second-long-password"}, 200)
	as(session, "GET", "/api/me", nil, 401)
	as(anonymous, "POST", "/api/auth/password-reset/confirm", map[string]string{"token": token, "password": "third-long-password"}, 400)
	as(client(), "POST", "/api/auth/login", map[string]string{"username": "reset-user", "password": "first-long-password"}, 401)
	as(client(), "POST", "/api/auth/login", map[string]string{"username": "reset-user", "password": "second-long-password"}, 200)

	// An expired link fails.
	as(anonymous, "POST", "/api/auth/password-reset", map[string]string{"account": "reset-user"}, 202)
	// Reset mail is sent after the answer.
	f.app.Auth.Settle()
	m = mails()
	expired := regexp.MustCompile(`\?reset=([A-Za-z0-9_-]+)`).FindStringSubmatch(m[len(m)-1])[1]
	f.db.Exec(f.ctx, `UPDATE auth_password_resets SET expires_at=now()-interval '1 minute'`)
	as(anonymous, "POST", "/api/auth/password-reset/confirm", map[string]string{"token": expired, "password": "fourth-long-password"}, 400)

	// Five requests per 15 minutes from one address.
	as(anonymous, "POST", "/api/auth/password-reset", map[string]string{"account": "reset-user"}, 429)
}
