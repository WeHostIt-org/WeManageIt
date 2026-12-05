package server

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"wemanageit/internal/platform"
)

// TestAppGuests covers apps that admit guests: the sign-in offer to
// anonymous visitors, admission by provider and group, refusal from
// members-only apps, and guest sessions kept out of the API.
func TestAppGuests(t *testing.T) {
	raw := os.Getenv("TEST_DATABASE_URL")
	if raw == "" {
		t.Skip("TEST_DATABASE_URL required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	rootDB, err := platform.OpenDatabase(ctx, raw)
	if err != nil {
		t.Fatal(err)
	}
	defer rootDB.Close()
	schema := "appguests_test_" + strings.ReplaceAll(platform.ID(), "-", "")
	if _, err = rootDB.Exec(ctx, "CREATE SCHEMA "+schema); err != nil {
		t.Fatal(err)
	}
	defer rootDB.Exec(context.Background(), "DROP SCHEMA "+schema+" CASCADE")
	u, _ := url.Parse(raw)
	q := u.Query()
	q.Set("search_path", schema)
	u.RawQuery = q.Encode()
	db, err := platform.OpenDatabase(ctx, u.String())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	vault, _ := platform.NewVault(bytes.Repeat([]byte{23}, 32))
	app, err := New(db, vault, "setup", t.TempDir(), false)
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	srv := httptest.NewServer(app)
	defer srv.Close()
	call := func(cookie, method, path string, body any, want int) []byte {
		t.Helper()
		var reader io.Reader
		if body != nil {
			b, _ := json.Marshal(body)
			reader = bytes.NewReader(b)
		}
		req, _ := http.NewRequestWithContext(ctx, method, srv.URL+path, reader)
		req.Header.Set("X-WMI-Request", "1")
		req.Header.Set("Content-Type", "application/json")
		if cookie != "" {
			req.AddCookie(&http.Cookie{Name: "wmi_session", Value: cookie})
		}
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		data, _ := io.ReadAll(res.Body)
		if res.StatusCode != want {
			t.Fatalf("%s %s: %d %s", method, path, res.StatusCode, data)
		}
		return data
	}
	var admin string
	{
		req, _ := http.NewRequestWithContext(ctx, "POST", srv.URL+"/api/auth/setup", strings.NewReader(`{"username":"root","password":"root-password-1","setupToken":"setup"}`))
		req.Header.Set("X-WMI-Request", "1")
		req.Header.Set("Content-Type", "application/json")
		res, err := http.DefaultClient.Do(req)
		if err != nil || res.StatusCode != 200 {
			t.Fatal("setup", err)
		}
		for _, c := range res.Cookies() {
			if c.Name == "wmi_session" {
				admin = c.Value
			}
		}
		res.Body.Close()
	}

	// A guests provider, another provider, and a guest who signed in
	// through the first as a member of "partners".
	partners, other, guest := platform.ID(), platform.ID(), platform.ID()
	for _, p := range []struct{ id, name, policy string }{{partners, "Partners", `{"guests":true}`}, {other, "Staff", `{}`}} {
		if _, err = db.Exec(ctx, `INSERT INTO auth_providers(id,name,kind,issuer,client_id,secret,enabled,policy) VALUES($1,$2,'oidc','https://idp.example.org','client','',true,$3)`, p.id, p.name, p.policy); err != nil {
			t.Fatal(err)
		}
	}
	if _, err = db.Exec(ctx, `INSERT INTO users(id,username,password_hash,role,status,role_source,kind,display_name) VALUES($1,'guest-1','','viewer','active','default','guest','Pat Partner')`, guest); err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(ctx, `INSERT INTO auth_identities(id,user_id,provider_id,subject,groups) VALUES($1,$2,$3,'pat',ARRAY['partners'])`, platform.ID(), guest, partners); err != nil {
		t.Fatal(err)
	}
	h := sha256.Sum256([]byte("guest-session"))
	if _, err = db.Exec(ctx, `INSERT INTO sessions(token_hash,user_id,expires_at,provider_id) VALUES($1,$2,now()+interval '1 hour',$3)`, hex.EncodeToString(h[:]), guest, partners); err != nil {
		t.Fatal(err)
	}

	call(admin, "POST", "/api/apps", map[string]any{"name": "Portal", "path": "portal", "framework": "react", "access": "guests"}, 400)
	call(admin, "POST", "/api/apps", map[string]any{"name": "Portal", "path": "portal", "framework": "react", "access": "guests", "runAs": "viewer", "settings": map[string]any{"guestProviders": []string{partners}}}, 400)
	call(admin, "POST", "/api/apps", map[string]any{"name": "Portal", "path": "portal", "framework": "react", "access": "guests", "settings": map[string]any{"guestProviders": []string{partners, other}}}, 200)
	call(admin, "POST", "/api/apps", map[string]any{"name": "Club", "path": "club", "framework": "react", "access": "guests", "settings": map[string]any{"guestProviders": []string{partners}, "guestGroups": []string{"club"}}}, 200)
	call(admin, "POST", "/api/apps", map[string]any{"name": "Inside", "path": "inside", "framework": "react"}, 200)

	// Visitors are offered the guests providers' sign-in only.
	var offer struct {
		GuestProviders []struct{ ID, Name string }
	}
	json.Unmarshal(call("", "GET", "/app-api/portal/info", nil, 401), &offer)
	if len(offer.GuestProviders) != 1 || offer.GuestProviders[0].ID != partners {
		t.Fatalf("offer %+v", offer)
	}
	// The guest passes the portal's gate (it has no build yet), but not
	// the club (another group) or a members app.
	if b := call("guest-session", "GET", "/app-api/portal/info", nil, 404); !strings.Contains(string(b), "not been deployed") {
		t.Fatalf("portal %s", b)
	}
	for _, p := range []string{"club", "inside"} {
		if b := call("guest-session", "GET", "/app-api/"+p+"/info", nil, 404); !strings.Contains(string(b), "No app here") {
			t.Fatalf("%s %s", p, b)
		}
	}
	// Guest sessions reach their own account and nothing else.
	call("guest-session", "GET", "/api/me", nil, 200)
	call("guest-session", "GET", "/api/apps", nil, 403)
	call("guest-session", "GET", "/api/workspaces", nil, 403)
	// Suspended guests lose their apps.
	db.Exec(ctx, `UPDATE users SET status='suspended' WHERE id=$1`, guest)
	call("guest-session", "GET", "/app-api/portal/info", nil, 401)
}
