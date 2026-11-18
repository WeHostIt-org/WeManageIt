package server

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"net/http"
	"net/http/cookiejar"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"golang.org/x/crypto/ssh"

	"wemanageit/internal/modules/api"
)

// signIn opens a session for a username and password.
func (f *fileChannelFixture) signIn(username, password string, want int) *shareClient {
	f.t.Helper()
	jar, _ := cookiejar.New(nil)
	c := *f.srv.Client()
	c.Jar = jar
	p := &shareClient{f: f, c: &c}
	p.call("POST", "/api/auth/login", map[string]string{"username": username, "password": password}, want)
	return p
}

func authorizedKey(t *testing.T) string {
	pub, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	k, err := ssh.NewPublicKey(pub)
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(string(ssh.MarshalAuthorizedKey(k))) + " test@laptop"
}

// TestShareUsers covers File Sharing F3: Share Users reach the File Share
// page and their own account only, file access secrets, suspension and
// expiry.
func TestShareUsers(t *testing.T) {
	f := newFileChannelFixture(t)
	data := filepath.Join(f.root, "srv", "partner")
	os.MkdirAll(data, 0o755)
	os.WriteFile(filepath.Join(data, "invoice.pdf"), []byte("pdf"), 0o644)
	var share struct{ ID string }
	json.Unmarshal(f.call("POST", "/api/file-shares", map[string]any{"name": "Partner Drop", "slug": "partner-drop", "source": "folder", "environmentId": f.server, "path": "/srv/partner", "protocols": []string{"web", "sftp"}}, 201), &share)

	// Validation.
	f.call("POST", "/api/share-users", map[string]any{"source": "local", "username": "kestrel", "passwordMode": "none"}, 400)
	f.call("POST", "/api/share-users", map[string]any{"source": "local", "username": "kestrel", "passwordMode": "set", "password": "short"}, 400)
	f.call("POST", "/api/share-users", map[string]any{"source": "local", "username": "kestrel", "passwordMode": "generate", "grants": []map[string]any{{"shareId": share.ID, "level": "manage"}}}, 400)
	f.call("POST", "/api/share-users", map[string]any{"source": "local", "username": "kestrel", "passwordMode": "generate", "sshKeys": []map[string]any{{"publicKey": "-----BEGIN OPENSSH PRIVATE KEY-----"}}}, 400)
	f.call("POST", "/api/share-users", map[string]any{"source": "other", "username": "kestrel"}, 400)

	// A local Share User with a generated password, a key and a first grant.
	key := authorizedKey(t)
	var created struct {
		User struct {
			ID, Username, Source, State string
			SSHKeys                     int
			Shares                      []string
		}
		Password string
	}
	json.Unmarshal(f.call("POST", "/api/share-users", map[string]any{"source": "local", "username": "kestrel", "displayName": "Kestrel Billing", "email": "billing@kestrel.example",
		"passwordMode": "generate", "sshKeys": []map[string]any{{"publicKey": key, "name": "Billing server"}},
		"grants": []map[string]any{{"shareId": share.ID, "level": "upload"}}}, 201), &created)
	if created.Password == "" || len(created.Password) != 29 || created.User.Source != "local" || created.User.SSHKeys != 1 || len(created.User.Shares) != 1 {
		t.Fatalf("created %+v", created.User)
	}
	f.call("POST", "/api/share-users", map[string]any{"source": "local", "username": "KESTREL", "passwordMode": "generate"}, 400)
	// The same key cannot belong to a second account.
	f.call("POST", "/api/share-users", map[string]any{"source": "local", "username": "kestrel-2", "passwordMode": "none", "sshKeys": []map[string]any{{"publicKey": key}}}, 409)
	// The answer never holds a hash or a key's secret.
	list := string(f.call("GET", "/api/share-users", nil, 200))
	if !strings.Contains(list, "kestrel") || strings.Contains(list, "$2a$") || strings.Contains(list, created.Password) {
		t.Fatalf("list %s", list)
	}

	// The Share User signs in; their home is the File Share page.
	su := f.signIn("kestrel", created.Password, 200)
	var me struct{ Kind, Home, Role string }
	json.Unmarshal(su.call("GET", "/api/me", nil, 200), &me)
	if me.Kind != "share" || me.Home != "/files/" || me.Role != "viewer" {
		t.Fatalf("me %+v", me)
	}
	var portal struct {
		User   struct{ Kind string }
		Shares []struct{ Slug, Level string }
		Manage bool
	}
	json.Unmarshal(su.call("GET", "/files-api/me", nil, 200), &portal)
	if portal.User.Kind != "share" || len(portal.Shares) != 1 || portal.Shares[0].Level != "upload" || portal.Manage {
		t.Fatalf("portal %+v", portal)
	}

	// Every catalog route outside the allowlist answers 403 to them.
	allowed := regexp.MustCompile(`^(GET /api/me|GET /api/me/(account|security|assurance|sessions)|POST /api/me/password|PUT /api/me/profile|POST /api/me/(totp/begin|totp/finish|passkeys/begin|passkeys/finish|recovery|step-up|step-up/finish)|DELETE /api/me/(totp|sessions/\{id\}|passkeys/\{id\})|(GET|POST) /api/me/file-access|POST /api/me/file-access/\{secret\}/revoke)$`)
	param := regexp.MustCompile(`\{[^}]+\}`)
	checked := 0
	for _, op := range api.AuthOperations() {
		if op.Access == "public" || !strings.HasPrefix(op.Path, "/api/") || allowed.MatchString(op.Method+" "+op.Path) {
			continue
		}
		path := param.ReplaceAllString(op.Path, "00000000-0000-4000-8000-000000000000")
		status, body := su.send(op.Method, path, strings.NewReader("{}"), map[string]string{"X-WMI-Request": "1", "Content-Type": "application/json"})
		if status != http.StatusForbidden || !strings.Contains(string(body), "Share Users open the File Share page only") {
			t.Errorf("%s %s as a Share User: %d %.120s", op.Method, op.Path, status, body)
		}
		checked++
	}
	if checked < 500 {
		t.Fatalf("walked only %d routes", checked)
	}
	// Making them an administrator changes nothing.
	f.call("PUT", "/api/authentication/users/"+created.User.ID+"/role", map[string]string{"role": "admin"}, 400)
	f.app.Audit.DB.Exec(f.ctx, `UPDATE users SET role='admin' WHERE id::text=$1`, created.User.ID)
	su.call("GET", "/api/file-shares", nil, 403)
	su.call("GET", "/api/users", nil, 403)

	// My Access: a fresh sign-in may add secrets.
	var access struct {
		Secrets         []struct{ ID, Kind, Fingerprint string }
		SelfService     bool
		AccountPassword bool
	}
	json.Unmarshal(su.call("GET", "/files-api/access", nil, 200), &access)
	if !access.SelfService || !access.AccountPassword || len(access.Secrets) != 1 || access.Secrets[0].Kind != "ssh-key" || !strings.HasPrefix(access.Secrets[0].Fingerprint, "SHA256:") {
		t.Fatalf("access %+v", access)
	}
	var secret struct {
		Secret   struct{ ID, Kind string }
		Password string
	}
	json.Unmarshal(su.call("POST", "/files-api/access", map[string]any{"kind": "password", "generate": true}, 201), &secret)
	if secret.Password == "" || secret.Secret.Kind != "password" {
		t.Fatalf("secret %+v", secret)
	}
	su.call("POST", "/files-api/access", map[string]any{"kind": "password", "password": "too-short"}, 400)
	su.call("POST", "/files-api/access", map[string]any{"kind": "ssh-key", "publicKey": key}, 409)
	// A second password replaces the first: one active at a time.
	su.call("POST", "/api/me/file-access", map[string]any{"kind": "password", "password": "a-chosen-file-password"}, 201)
	json.Unmarshal(su.call("GET", "/api/me/file-access", nil, 200), &access)
	active := 0
	for _, s := range access.Secrets {
		if s.Kind == "password" {
			active++
		}
	}
	if active != 2 { // the replaced one is listed as revoked
		t.Fatalf("secrets %+v", access.Secrets)
	}
	su.call("POST", "/files-api/access/"+secret.Secret.ID+"/revoke", nil, 404)
	// Another account's secret is not theirs to revoke.
	_, regular := f.person("files-regular", "viewer")
	regular.call("GET", "/api/me/file-access", nil, 403)
	regular.call("POST", "/files-api/access/"+access.Secrets[0].ID+"/revoke", nil, 403)
	// Self-service off: they read, but cannot add.
	f.call("PUT", "/api/share-users/"+created.User.ID, map[string]any{"displayName": "Kestrel Billing", "email": "billing@kestrel.example", "selfService": false}, 200)
	su.call("POST", "/files-api/access", map[string]any{"kind": "password", "generate": true}, 403)
	// Administrators manage their secrets.
	var userSecrets []struct{ ID, Kind string }
	json.Unmarshal(f.call("GET", "/api/share-users/"+created.User.ID+"/secrets", nil, 200), &userSecrets)
	f.call("POST", "/api/share-users/"+created.User.ID+"/secrets/"+userSecrets[0].ID+"/revoke", nil, 200)
	regular.call("GET", "/api/share-users", nil, 403)
	regular.call("POST", "/api/share-users/"+created.User.ID+"/suspend", nil, 403)

	// A new password ends their sessions.
	var pw struct{ Password string }
	json.Unmarshal(f.call("POST", "/api/share-users/"+created.User.ID+"/password", map[string]any{"generate": true}, 200), &pw)
	su.call("GET", "/files-api/me", nil, 401)
	f.signIn("kestrel", created.Password, 401)
	su = f.signIn("kestrel", pw.Password, 200)

	// Suspending ends the session; resuming lets them sign in again.
	f.call("POST", "/api/share-users/"+created.User.ID+"/suspend", nil, 200)
	su.call("GET", "/files-api/me", nil, 401)
	f.signIn("kestrel", pw.Password, 401)
	f.call("POST", "/api/share-users/"+created.User.ID+"/resume", nil, 200)
	su = f.signIn("kestrel", pw.Password, 200)

	// Expiry suspends them (never removes them).
	f.app.Audit.DB.Exec(f.ctx, `UPDATE users SET expires_at=now()-interval '1 minute' WHERE id::text=$1`, created.User.ID)
	f.app.FileShare.ExpireShareUsers(f.ctx)
	var status, reason string
	f.app.Audit.DB.QueryRow(f.ctx, `SELECT status,status_reason FROM users WHERE id::text=$1`, created.User.ID).Scan(&status, &reason)
	if status != "suspended" || reason != "Expired" {
		t.Fatalf("after expiry %s %s", status, reason)
	}
	f.call("POST", "/api/share-users/"+created.User.ID+"/resume", nil, 409)
	var expired []struct{ State string }
	json.Unmarshal(f.call("GET", "/api/share-users?state=expired", nil, 200), &expired)
	if len(expired) != 1 {
		t.Fatalf("expired %+v", expired)
	}

	// Audit of administrator changes.
	var n int
	f.app.Audit.DB.QueryRow(f.ctx, `SELECT count(*) FROM audit WHERE action IN ('fileshare.user.create','fileshare.user.suspend','fileshare.user.resume','fileshare.user.password','fileshare.user.expire','fileshare.secret.create','fileshare.secret.revoke')`).Scan(&n)
	if n < 8 {
		t.Fatalf("audit entries %d", n)
	}
}
