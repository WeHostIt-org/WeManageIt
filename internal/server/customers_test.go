package server

import (
	"encoding/json"
	"net/http"
	"net/http/cookiejar"
	"regexp"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/modules/api"
)

// TestCustomerAccounts covers WK6's customer accounts: an instance
// administrator makes one, it signs in, reaches the portal and its own
// account, and every other API route answers 403.
func TestCustomerAccounts(t *testing.T) {
	f := newIncidentFixture(t)
	f.call(f.operator, "POST", "/api/work/customers", map[string]any{"username": "cara"}, 403)
	var created struct{ ID string }
	f.decode(f.call(f.admin, "POST", "/api/work/customers", map[string]any{"username": "cara", "displayName": "Cara Example", "email": "cara@example.com"}, 201), &created)
	err := pgx.BeginFunc(f.ctx, f.app.Audit.DB, func(tx pgx.Tx) error {
		return f.app.Auth.SetCustomerPassword(f.ctx, tx, created.ID, "cara-portal-password")
	})
	if err != nil {
		t.Fatal(err)
	}
	jar, _ := cookiejar.New(nil)
	cara := &http.Client{Jar: jar}
	f.call(cara, "POST", "/api/auth/login", map[string]string{"username": "cara", "password": "cara-portal-password"}, 200)
	var me struct{ Kind, Home string }
	f.decode(f.call(cara, "GET", "/api/me", nil, 200), &me)
	if me.Kind != "customer" || me.Home != "/support/" {
		t.Fatalf("a customer's account: %+v", me)
	}
	var home struct {
		Customer bool
		Desks    []json.RawMessage
	}
	f.decode(f.call(cara, "GET", "/portal-api/me", nil, 200), &home)
	if !home.Customer || len(home.Desks) != 0 {
		t.Fatalf("a customer's portal: %+v", home)
	}
	// The portal takes signed-in sessions only: an API key is refused,
	// whoever holds it.
	var key struct{ Key string }
	f.decode(f.call(f.admin, "POST", "/api/me/api-keys", map[string]any{"name": "portal", "role": "admin", "days": 1}, 201), &key)
	preq, _ := http.NewRequest("GET", f.srv.URL+"/portal-api/me", nil)
	preq.Header.Set("Authorization", "Bearer "+key.Key)
	pres, err := http.DefaultClient.Do(preq)
	if err != nil {
		t.Fatal(err)
	}
	pres.Body.Close()
	if pres.StatusCode != http.StatusForbidden {
		t.Fatalf("an API key on the portal: %d", pres.StatusCode)
	}
	// A customer never goes by a member of staff's name.
	var staff struct{ Username string }
	f.decode(f.call(f.admin, "GET", "/api/me", nil, 200), &staff)
	f.call(cara, "PUT", "/api/me/profile", map[string]string{"displayName": strings.ToUpper(staff.Username)}, 409)
	f.call(cara, "PUT", "/api/me/profile", map[string]string{"displayName": "Cara Example"}, 200)
	f.call(f.admin, "POST", "/api/work/customers", map[string]any{"username": "cara2", "displayName": staff.Username}, 409)
	allowed := regexp.MustCompile(`^(GET /api/me|GET /api/me/(account|security|assurance|sessions|notification-preferences)|PUT /api/me/notification-preferences|POST /api/me/password|PUT /api/me/profile|POST /api/me/(totp/begin|totp/finish|passkeys/begin|passkeys/finish|recovery|step-up|step-up/finish)|DELETE /api/me/(totp|sessions/\{id\}|passkeys/\{id\}))$`)
	param := regexp.MustCompile(`\{[^}]+\}`)
	checked := 0
	for _, op := range api.AuthOperations() {
		if op.Access == "public" || !strings.HasPrefix(op.Path, "/api/") || allowed.MatchString(op.Method+" "+op.Path) {
			continue
		}
		path := param.ReplaceAllString(op.Path, "00000000-0000-4000-8000-000000000000")
		req, _ := http.NewRequest(op.Method, f.srv.URL+path, strings.NewReader("{}"))
		req.Header.Set("X-WMI-Request", "1")
		req.Header.Set("Content-Type", "application/json")
		res, err := cara.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		var body struct{ Error string }
		_ = json.NewDecoder(res.Body).Decode(&body)
		res.Body.Close()
		if res.StatusCode != http.StatusForbidden || body.Error != "Customers open the support portal only" {
			t.Errorf("%s %s as a customer: %d %s", op.Method, op.Path, res.StatusCode, body.Error)
		}
		checked++
	}
	if checked < 500 {
		t.Fatalf("walked only %d routes", checked)
	}
}
