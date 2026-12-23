package approvals

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"wemanageit/internal/modules/workspaces"
	"wemanageit/internal/platform"
)

func testModule(t *testing.T) (*Module, *pgxpool.Pool) {
	t.Helper()
	ctx := context.Background()
	raw := os.Getenv("TEST_DATABASE_URL")
	if raw == "" {
		t.Skip("TEST_DATABASE_URL required")
	}
	root, err := platform.OpenDatabase(ctx, raw)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(root.Close)
	schema := "approvals_test_" + strings.ReplaceAll(platform.ID(), "-", "")
	if _, err = root.Exec(ctx, "CREATE SCHEMA "+schema); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { root.Exec(context.Background(), "DROP SCHEMA "+schema+" CASCADE") })
	u, _ := url.Parse(raw)
	q := u.Query()
	q.Set("search_path", schema)
	u.RawQuery = q.Encode()
	db, err := platform.OpenDatabase(ctx, u.String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(db.Close)
	for _, s := range []string{
		`CREATE TABLE IF NOT EXISTS module_migrations(module text NOT NULL,version integer NOT NULL,PRIMARY KEY(module,version))`,
		`ALTER TABLE users ADD COLUMN IF NOT EXISTS status text NOT NULL DEFAULT 'active',ADD COLUMN IF NOT EXISTS kind text NOT NULL DEFAULT 'person',ADD COLUMN IF NOT EXISTS expires_at timestamptz`,
		`CREATE TABLE workspace_groups(workspace_id uuid,name text,members uuid[])`,
		`CREATE TABLE workspace_members(workspace_id uuid,user_id uuid,role text)`,
		`CREATE TABLE auth_elevations(user_id uuid,role text,state text,expires_at timestamptz)`,
	} {
		if _, err = db.Exec(ctx, s); err != nil {
			t.Fatal(err)
		}
	}
	vault, _ := platform.NewVault(bytes.Repeat([]byte{7}, 32))
	m, err := New(ctx, db, vault)
	if err != nil {
		t.Fatal(err)
	}
	return m, db
}

// TestOnlyAdministrator: the installation's only administrator approves
// their own request where its kind allows that, with a recent sign-in and a
// reason, audited and announced; while anyone else could answer, or could
// when the request was made, someone else must. The setting that allows it
// changes the same way.
func TestOnlyAdministrator(t *testing.T) {
	m, db := testModule(t)
	ctx := context.Background()
	add := func(name, role string) platform.User {
		t.Helper()
		u := platform.User{ID: platform.ID(), Username: name, Role: role}
		if _, err := db.Exec(ctx, `INSERT INTO users(id,username,password_hash,role) VALUES($1,$2,'x',$3)`, u.ID, u.Username, u.Role); err != nil {
			t.Fatal(err)
		}
		return u
	}
	set := func(sql string, args ...any) {
		t.Helper()
		if _, err := db.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	first := add("first", "admin")
	add("operator", "operator")
	recent, stepped := true, 0
	m.StepUp = func(w http.ResponseWriter, _ *http.Request) bool {
		stepped++
		if !recent {
			platform.Error(w, 403, "Confirm it's you")
		}
		return recent
	}
	notices := []string{}
	m.Notify = func(_ context.Context, key, _, _, message string, _ map[string]string) error {
		notices = append(notices, key+" "+message)
		return nil
	}
	m.RegisterKind("test", Kind{})
	mux := http.NewServeMux()
	m.Register(mux, http.NewServeMux())
	call := func(u platform.User, key bool, method, path string, body any) (int, string) {
		t.Helper()
		raw, _ := json.Marshal(body)
		r := httptest.NewRequest(method, "http://wmi.example/api/approvals"+path, bytes.NewReader(raw)).WithContext(platform.WithUser(ctx, u))
		if key {
			r.Header.Set("Authorization", "Bearer wmi_x")
		}
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		return w.Code, w.Body.String()
	}
	open := func(q Request) Approval {
		t.Helper()
		q.WorkspaceID, q.Kind, q.RunID, q.Key, q.Title = workspaces.DefaultID, "test", platform.ID(), "gate", "Change"
		q.DisallowSelf, q.RequireAuth, q.StartedBy, q.Timeout = true, true, first, time.Hour
		a, err := m.Open(ctx, q)
		if err != nil {
			t.Fatal(err)
		}
		return a
	}
	admins := Request{SoleAdmin: true, Roles: []string{"admin"}}
	why := map[string]any{"reason": "Planned maintenance tonight"}
	refused := func(what string, a Approval) {
		t.Helper()
		if code, body := call(first, false, "POST", "/"+a.ID+"/approve", why); code != 403 || !strings.Contains(body, "someone else") {
			t.Fatalf("%s: %d %s", what, code, body)
		}
	}

	// A kind that does not allow it keeps its rule.
	refused("a kind without the rule", open(Request{Roles: []string{"admin"}}))

	a := open(admins)
	if !m.BySelf(ctx, a) {
		t.Fatal("the request does not say its administrator may answer it")
	}
	if code, body := call(first, false, "GET", "/"+a.ID, nil); code != 200 || !strings.Contains(body, `"soleAdmin":true`) {
		t.Fatalf("the approval does not say so: %d %s", code, body)
	}
	if code, body := call(first, false, "POST", "/"+a.ID+"/approve", map[string]any{}); code != 400 || !strings.Contains(body, "only administrator") {
		t.Fatalf("no reason: %d %s", code, body)
	}
	if code, _ := call(first, true, "POST", "/"+a.ID+"/approve", why); code != 403 {
		t.Fatalf("an API key approved: %d", code)
	}
	recent = false
	if code, _ := call(first, false, "POST", "/"+a.ID+"/approve", why); code != 403 || stepped != 1 {
		t.Fatalf("no recent sign-in: %d, asked %d times", code, stepped)
	}
	recent = true
	if code, body := call(first, false, "POST", "/"+a.ID+"/approve", why); code != 200 || !strings.Contains(body, "Planned maintenance") {
		t.Fatalf("approve: %d %s", code, body)
	}
	var audited int
	if err := db.QueryRow(ctx, `SELECT count(*) FROM audit WHERE action='approval.approved' AND resource=$1 AND outcome LIKE '%only administrator%' AND details::text LIKE '%Planned maintenance%'`, a.ID).Scan(&audited); err != nil || audited != 1 {
		t.Fatalf("audited %d times: %v", audited, err)
	}
	if len(notices) != 1 || !strings.Contains(notices[0], "Planned maintenance") {
		t.Fatalf("notices %q", notices)
	}

	// Anyone else who could answer makes them mandatory: a second
	// administrator, an elevated one, a workspace administrator or a member
	// of the groups it names. A disabled or service account does not.
	second := add("second", "admin")
	refused("with a second administrator", open(admins))
	waiting := open(admins)
	set(`UPDATE users SET status='disabled' WHERE id=$1`, second.ID)
	refused("asked while there was a second administrator", waiting)
	if !open(admins).soleOpened {
		t.Fatal("a disabled administrator counts")
	}
	set(`UPDATE users SET status='active',kind='service' WHERE id=$1`, second.ID)
	if !open(admins).soleOpened {
		t.Fatal("a service account counts")
	}
	set(`UPDATE users SET kind='person',role='viewer' WHERE id=$1`, second.ID)
	second.Role = "viewer"
	mine := open(admins)
	set(`INSERT INTO auth_elevations VALUES($1,'admin','active',now()+interval '1 hour')`, second.ID)
	refused("an elevated administrator came meanwhile", mine)
	set(`DELETE FROM auth_elevations`)
	set(`INSERT INTO workspace_members VALUES($1,$2,'admin')`, workspaces.DefaultID, second.ID)
	refused("with a workspace administrator", open(Request{SoleAdmin: true}))
	set(`INSERT INTO workspace_groups VALUES($1,'release',ARRAY[$2::uuid])`, workspaces.DefaultID, second.ID)
	refused("with a group member", open(Request{SoleAdmin: true, Groups: []string{"release"}}))

	// Turning it off: at once for the only administrator, with a reason.
	off := map[string]any{"soleAdministrator": false, "version": 1, "reason": "Two people from now on"}
	if code, _ := call(second, false, "PUT", "/settings", off); code != 403 {
		t.Fatalf("a viewer changed the settings: %d", code)
	}
	if code, _ := call(first, true, "PUT", "/settings", off); code != 403 {
		t.Fatalf("an API key changed the settings: %d", code)
	}
	if code, _ := call(first, false, "PUT", "/settings", map[string]any{"soleAdministrator": false, "version": 1}); code != 400 {
		t.Fatalf("no reason: %d", code)
	}
	if code, body := call(first, false, "PUT", "/settings", off); code != 200 || !strings.Contains(body, `"soleAdministrator":false`) {
		t.Fatalf("turn off: %d %s", code, body)
	}
	if code, body := call(first, false, "POST", "/"+open(admins).ID+"/approve", why); code != 403 || !strings.Contains(body, "approval settings") {
		t.Fatalf("approved while off: %d %s", code, body)
	}

	// With a second administrator, they approve the change; the requester
	// does not.
	set(`UPDATE users SET role='admin' WHERE id=$1`, second.ID)
	second.Role = "admin"
	code, body := call(first, false, "PUT", "/settings", map[string]any{"soleAdministrator": true, "version": 2, "reason": "One person again soon"})
	var s Settings
	if json.Unmarshal([]byte(body), &s); code != 202 || s.SoleAdministrator || s.Pending == nil {
		t.Fatalf("turn on: %d %s", code, body)
	}
	if code, _ := call(first, false, "POST", "/"+s.Pending.ApprovalID+"/approve", why); code != 403 {
		t.Fatalf("the requester approved the change: %d", code)
	}
	if code, body := call(second, false, "POST", "/"+s.Pending.ApprovalID+"/approve", map[string]any{}); code != 200 {
		t.Fatalf("the second administrator: %d %s", code, body)
	}
	if s, err := m.readSettings(ctx, first.ID); err != nil || !s.SoleAdministrator || s.Pending != nil || s.Version != 3 {
		t.Fatalf("settings %+v %v", s, err)
	}
	if len(notices) != 3 {
		t.Fatalf("notices %q", notices)
	}
}
