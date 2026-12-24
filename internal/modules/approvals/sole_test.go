package approvals

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"sync"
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
		`ALTER TABLE users ADD COLUMN IF NOT EXISTS status text NOT NULL DEFAULT 'active',ADD COLUMN IF NOT EXISTS kind text NOT NULL DEFAULT 'person',ADD COLUMN IF NOT EXISTS expires_at timestamptz,ADD COLUMN IF NOT EXISTS emergency boolean NOT NULL DEFAULT false`,
		`ALTER TABLE users DROP CONSTRAINT IF EXISTS users_status_check`,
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

// soleFixture is an installation with one administrator, first.
type soleFixture struct {
	t       *testing.T
	m       *Module
	db      *pgxpool.Pool
	mux     *http.ServeMux
	first   platform.User
	recent  bool
	stepped int
	notices []Notice
	notify  error
	mail    int
}

var ctx = context.Background()

func newSole(t *testing.T) *soleFixture {
	m, db := testModule(t)
	f := &soleFixture{t: t, m: m, db: db, mux: http.NewServeMux(), recent: true, mail: 1}
	f.first = f.add("first", "admin")
	m.StepUp = func(w http.ResponseWriter, _ *http.Request) bool {
		f.stepped++
		if !f.recent {
			platform.Error(w, 403, "Confirm it's you")
		}
		return f.recent
	}
	m.Notify = func(_ context.Context, n Notice) error {
		if f.notify == nil {
			f.notices = append(f.notices, n)
		}
		return f.notify
	}
	m.Channels = func(context.Context) ([]Channel, error) {
		return []Channel{{ID: "mail", Name: "Mail", Kind: "email", Version: f.mail}, {ID: "chat", Name: "Chat", Kind: "slack", Version: 1}}, nil
	}
	m.SendTest = func(_ context.Context, id, _, _ string) error {
		if id == "chat" {
			return errors.New("refused")
		}
		return nil
	}
	m.RegisterKind("test", Kind{})
	m.Register(f.mux, http.NewServeMux())
	return f
}

func (f *soleFixture) add(name, role string) platform.User {
	f.t.Helper()
	u := platform.User{ID: platform.ID(), Username: name, Role: role}
	f.set(`INSERT INTO users(id,username,password_hash,role) VALUES($1,$2,'x',$3)`, u.ID, u.Username, u.Role)
	return u
}

func (f *soleFixture) set(sql string, args ...any) {
	f.t.Helper()
	if _, err := f.db.Exec(ctx, sql, args...); err != nil {
		f.t.Fatal(err)
	}
}

func (f *soleFixture) call(u platform.User, key bool, method, path string, body any) (int, string) {
	raw, _ := json.Marshal(body)
	r := httptest.NewRequest(method, "http://wmi.example/api/approvals"+path, bytes.NewReader(raw)).WithContext(platform.WithUser(ctx, u))
	if key {
		r.Header.Set("Authorization", "Bearer wmi_x")
	}
	w := httptest.NewRecorder()
	f.mux.ServeHTTP(w, r)
	return w.Code, w.Body.String()
}

// open asks for something as first, which only another administrator or,
// where there is none, first may approve.
func (f *soleFixture) open(change ...func(*Request)) Approval {
	f.t.Helper()
	q := Request{WorkspaceID: workspaces.DefaultID, Kind: "test", RunID: platform.ID(), Key: "gate", Title: "Change", SoleAdmin: true, Roles: []string{"admin"},
		DisallowSelf: true, RequireAuth: true, StartedBy: f.first, Timeout: time.Hour}
	for _, c := range change {
		c(&q)
	}
	a, err := f.m.Open(ctx, q)
	if err != nil {
		f.t.Fatal(err)
	}
	return a
}

var why = map[string]any{"reason": "Planned maintenance tonight"}

func (f *soleFixture) approve(a Approval) (int, string) {
	return f.call(f.first, false, "POST", "/"+a.ID+"/approve", why)
}

func (f *soleFixture) refused(what string, a Approval, says string) {
	f.t.Helper()
	if code, body := f.approve(a); code != 403 || !strings.Contains(body, says) {
		f.t.Fatalf("%s: %d %s", what, code, body)
	}
}

func (f *soleFixture) settings() Settings {
	f.t.Helper()
	s, err := f.m.readSettings(ctx, f.db, f.first.ID)
	if err != nil {
		f.t.Fatal(err)
	}
	return s
}

// save asks for settings on top of the current ones.
func (f *soleFixture) save(change func(*SettingsInput)) (int, string) {
	f.t.Helper()
	s := f.settings()
	in := SettingsInput{SoleAdministrator: s.SoleAdministrator, ChangeDays: s.ChangeDays, AlerterID: s.AlerterID, Version: s.Version, Reason: "One person runs this"}
	change(&in)
	return f.call(f.first, false, "PUT", "/settings", in)
}

func on(in *SettingsInput)  { in.SoleAdministrator, in.AlerterID = true, "mail" }
func off(in *SettingsInput) { in.SoleAdministrator = false }

func (f *soleFixture) turnOn() {
	f.t.Helper()
	if code, body := f.call(f.first, false, "POST", "/settings/test", NoticeTestInput{AlerterID: "mail"}); code != 200 {
		f.t.Fatalf("test notice: %d %s", code, body)
	}
	if code, body := f.save(on); code != 200 {
		f.t.Fatalf("turn on: %d %s", code, body)
	}
	f.notices = nil
}

// TestOnlyAdministrator: the installation's only administrator approves
// their own request where its kind and the settings allow that, in person,
// with a recent sign-in and a reason, audited and announced; while anyone
// else could answer, or could when the request was made, someone else must.
func TestOnlyAdministrator(t *testing.T) {
	f := newSole(t)
	f.add("operator", "operator")

	// Off until it is turned on, which the refusal says how to do.
	a := f.open()
	f.refused("before it is turned on", a, "Approval Settings")
	if next := f.m.OwnAnswer(ctx, a); !strings.Contains(next, "Approval Settings") {
		t.Fatalf("what comes next: %q", next)
	}
	f.turnOn()
	if next := f.m.OwnAnswer(ctx, a); !strings.Contains(next, "approve this yourself") {
		t.Fatalf("what comes next: %q", next)
	}

	// A kind that does not allow it keeps its rule.
	f.refused("a kind without the rule", f.open(func(q *Request) { q.SoleAdmin = false }), "someone else")

	if code, body := f.call(f.first, false, "GET", "/"+a.ID, nil); code != 200 || !strings.Contains(body, `"soleAdmin":true`) {
		t.Fatalf("the approval does not say so: %d %s", code, body)
	}
	if code, body := f.call(f.first, false, "POST", "/"+a.ID+"/approve", map[string]any{}); code != 400 || !strings.Contains(body, "only administrator") {
		t.Fatalf("no reason: %d %s", code, body)
	}
	if code, _ := f.call(f.first, true, "POST", "/"+a.ID+"/approve", why); code != 403 {
		t.Fatalf("an API key approved: %d", code)
	}
	f.recent, f.stepped = false, 0
	if code, _ := f.approve(a); code != 403 || f.stepped != 1 {
		t.Fatalf("no recent sign-in: %d, asked %d times", code, f.stepped)
	}
	f.recent = true
	if code, body := f.approve(a); code != 200 || !strings.Contains(body, "Planned maintenance") {
		t.Fatalf("approve: %d %s", code, body)
	}
	var audited int
	if err := f.db.QueryRow(ctx, `SELECT count(*) FROM audit WHERE action='approval.approved' AND resource=$1 AND outcome LIKE '%only administrator%' AND details::text LIKE '%Planned maintenance%'`, a.ID).Scan(&audited); err != nil || audited != 1 {
		t.Fatalf("audited %d times: %v", audited, err)
	}
	if len(f.notices) != 1 || !strings.Contains(f.notices[0].Text, "Planned maintenance") || f.notices[0].AlerterID != "mail" {
		t.Fatalf("notices %+v", f.notices)
	}

	// Anyone else who could answer makes them mandatory: a second
	// administrator, an elevated one, a workspace administrator, a holder
	// of a role it names or a member of its groups. An account that waits
	// to be let in, a service account and an emergency account do not.
	second := f.add("second", "admin")
	f.refused("with a second administrator", f.open(), "someone else")
	waiting := f.open()
	f.set(`UPDATE users SET status='pending' WHERE id=$1`, second.ID)
	f.set(`DELETE FROM approval_admin_changes`)
	f.refused("asked while there was a second administrator", waiting, "someone else")
	if !f.open().soleOpened {
		t.Fatal("an account waiting to be let in counts")
	}
	for _, s := range []string{`kind='service'`, `emergency=true`} {
		f.set(`UPDATE users SET status='active',kind='person',emergency=false WHERE id=$1`, second.ID)
		f.set(`UPDATE users SET `+s+` WHERE id=$1`, second.ID)
		f.set(`DELETE FROM approval_admin_changes`)
		if code, body := f.approve(f.open()); code != 200 {
			t.Fatalf("with an administrator of %s: %d %s", s, code, body)
		}
	}
	if s := f.settings(); len(s.EmergencyAccounts) != 1 || s.EmergencyAccounts[0] != "second" || s.OtherAdministrators {
		t.Fatalf("the emergency account does not show: %+v", s)
	}
	f.set(`UPDATE users SET emergency=false,role='operator' WHERE id=$1`, second.ID)
	mine := f.open()
	f.set(`INSERT INTO auth_elevations VALUES($1,'admin','active',now()+interval '1 hour')`, second.ID)
	f.refused("an elevated administrator came meanwhile", mine, "someone else")
	f.set(`DELETE FROM auth_elevations`)
	operators := func(q *Request) { q.Roles = []string{"admin", "operator"} }
	if !f.open(operators).soleOpened {
		t.Fatal("an operator outside the workspace counts")
	}
	f.set(`INSERT INTO workspace_members VALUES($1,$2,'viewer')`, workspaces.DefaultID, second.ID)
	f.refused("with an operator, who may answer it", f.open(operators), "someone else")
	f.set(`UPDATE workspace_members SET role='admin'`)
	f.refused("with a workspace administrator", f.open(func(q *Request) { q.Roles = nil }), "someone else")
	f.set(`INSERT INTO workspace_groups VALUES($1,'release',ARRAY[$2::uuid])`, workspaces.DefaultID, second.ID)
	f.refused("with a group member", f.open(func(q *Request) { q.Roles, q.Groups = nil, []string{"release"} }), "someone else")
}

// TestAdministratorRemoved: for the days set, removing the other
// administrator, however it is done, does not let the one left approve
// alone, nor turn that on or loosen it.
func TestAdministratorRemoved(t *testing.T) {
	f := newSole(t)
	f.turnOn()
	for what, sql := range map[string]string{
		"suspended": `UPDATE users SET status='suspended' WHERE username='other'`,
		"demoted":   `UPDATE users SET role='viewer' WHERE username='other'`,
		"deleted":   `DELETE FROM users WHERE username='other'`,
		"emergency": `UPDATE users SET emergency=true WHERE username='other'`,
		"service":   `UPDATE users SET kind='service' WHERE username='other'`,
		"expired":   `UPDATE users SET expires_at=now()-interval '1 minute' WHERE username='other'`,
	} {
		f.add("other", "admin")
		f.set(sql)
		a := f.open()
		f.refused(what, a, "other stopped being an administrator")
		if s := f.settings(); s.RecentChange == nil || s.RecentChange.Username != "other" {
			t.Fatalf("%s: the settings do not show it: %+v", what, s)
		}
		if code, body := f.save(func(in *SettingsInput) { in.ChangeDays = 1 }); code != 403 {
			t.Fatalf("%s: waited less: %d %s", what, code, body)
		}
		f.set(`UPDATE approval_admin_changes SET at=now()-interval '8 days'`)
		f.set(`UPDATE users SET expires_at=now()-interval '8 days' WHERE expires_at IS NOT NULL`)
		if code, body := f.approve(a); code != 200 {
			t.Fatalf("%s, after the wait: %d %s", what, code, body)
		}
		f.set(`DELETE FROM users WHERE username='other'`)
		f.set(`DELETE FROM approval_admin_changes`)
	}
	// Turning it off is never held back, turning it on again is.
	f.add("other", "admin")
	f.set(`DELETE FROM users WHERE username='other'`)
	if code, body := f.save(off); code != 200 {
		t.Fatalf("turn off: %d %s", code, body)
	}
	if code, body := f.save(on); code != 403 || !strings.Contains(body, "other stopped") {
		t.Fatalf("turn on: %d %s", code, body)
	}
	// Changes that remove nobody are not recorded.
	f.set(`DELETE FROM approval_admin_changes`)
	f.set(`UPDATE users SET username='renamed' WHERE id=$1`, f.first.ID)
	if s := f.settings(); s.RecentChange != nil {
		t.Fatalf("a rename counts: %+v", s.RecentChange)
	}
}

// TestSoleRecordsFirst: nothing is approved, and nothing runs, unless its
// audit entry and its notice are kept.
func TestSoleRecordsFirst(t *testing.T) {
	f := newSole(t)
	f.turnOn()
	ran := 0
	f.m.RegisterKind("test", Kind{Resolved: func(ctx context.Context, a Approval) {
		var n int
		if err := f.db.QueryRow(ctx, `SELECT count(*) FROM audit WHERE action='approval.approved' AND resource=$1`, a.ID).Scan(&n); err != nil || n != 1 || len(f.notices) == 0 {
			t.Errorf("it ran before it was recorded: %d entries, %d notices, %v", n, len(f.notices), err)
		}
		ran++
	}})
	a := f.open()
	still := func(what string) {
		t.Helper()
		code, body := f.approve(a)
		now, err := f.m.ByID(ctx, a.ID)
		if code != 503 || ran != 0 || err != nil || now.State != "waiting" {
			t.Fatalf("%s: %d %s, ran %d, %s %v", what, code, body, ran, now.State, err)
		}
	}
	f.notify = errors.New("no")
	still("without its notice")
	if code, _ := f.save(off); code != 503 || !f.settings().SoleAdministrator {
		t.Fatalf("the settings changed without a notice: %d", code)
	}
	f.notify = nil
	f.set(`ALTER TABLE audit ADD CONSTRAINT refuse CHECK(action<>'approval.approved') NOT VALID`)
	still("without its audit entry")
	if len(f.notices) != 0 {
		t.Fatalf("announced: %+v", f.notices)
	}
	f.set(`ALTER TABLE audit DROP CONSTRAINT refuse`)
	if code, body := f.approve(a); code != 200 || ran != 1 {
		t.Fatalf("%d %s, ran %d", code, body, ran)
	}
}

// TestSoleNoticeTested: the rule needs an Alerter that was tested and has
// not changed since.
func TestSoleNoticeTested(t *testing.T) {
	f := newSole(t)
	if code, body := f.save(func(in *SettingsInput) { in.SoleAdministrator = true }); code != 400 || !strings.Contains(body, "Alerter") {
		t.Fatalf("on without an Alerter: %d %s", code, body)
	}
	if code, body := f.save(on); code != 400 || !strings.Contains(body, "test notice") {
		t.Fatalf("on with an untested Alerter: %d %s", code, body)
	}
	if code, _ := f.call(f.first, false, "POST", "/settings/test", NoticeTestInput{AlerterID: "chat"}); code != 502 {
		t.Fatalf("a failed test: %d", code)
	}
	if code, _ := f.call(f.first, true, "POST", "/settings/test", NoticeTestInput{AlerterID: "mail"}); code != 403 {
		t.Fatalf("an API key tested: %d", code)
	}
	f.turnOn()
	a := f.open()
	f.mail++
	f.refused("the Alerter changed since its test", a, "test notice")
	if code, body := f.save(func(in *SettingsInput) { in.AlerterID = "chat" }); code != 400 {
		t.Fatalf("an untested Alerter: %d %s", code, body)
	}
	if code, _ := f.call(f.first, false, "POST", "/settings/test", NoticeTestInput{AlerterID: "mail"}); code != 200 {
		t.Fatalf("tested again: %d", code)
	}
	if code, body := f.approve(a); code != 200 {
		t.Fatalf("%d %s", code, body)
	}
}

// TestSoleCountHolds: an administrator who is being added while the only
// one approves is waited for, and counts.
func TestSoleCountHolds(t *testing.T) {
	f := newSole(t)
	f.turnOn()
	a := f.open()
	tx, err := f.db.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `INSERT INTO users(id,username,password_hash,role) VALUES($1,'second','x','admin')`, platform.ID()); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	var code int
	var body string
	wg.Add(1)
	go func() { defer wg.Done(); code, body = f.approve(a) }()
	for deadline := time.Now().Add(9 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		var held bool
		if err := f.db.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM pg_locks WHERE relation='users'::regclass AND mode='ShareLock' AND NOT granted)`).Scan(&held); err != nil {
			t.Fatal(err)
		}
		if held {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the approval did not wait for the account being added")
		}
	}
	if err = tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	wg.Wait()
	if code != 403 || !strings.Contains(body, "someone else") {
		t.Fatalf("approved beside a second administrator: %d %s", code, body)
	}
}

// TestApprovalSettings: the settings change at once for the only
// administrator, with a reason, and otherwise once another approves; a
// change nobody is left to approve does not hold the next one up.
func TestApprovalSettings(t *testing.T) {
	f := newSole(t)
	if s := f.settings(); s.SoleAdministrator || s.ChangeDays != 7 {
		t.Fatalf("a new installation: %+v", s)
	}
	f.turnOn()
	viewer := f.add("viewer", "viewer")
	in := SettingsInput{ChangeDays: 7, Version: 2, Reason: "Two people from now on"}
	if code, _ := f.call(viewer, false, "PUT", "/settings", in); code != 403 {
		t.Fatalf("a viewer changed the settings: %d", code)
	}
	if code, _ := f.call(f.first, true, "PUT", "/settings", in); code != 403 {
		t.Fatalf("an API key changed the settings: %d", code)
	}
	if code, _ := f.save(func(in *SettingsInput) { in.SoleAdministrator, in.Reason = false, "" }); code != 400 {
		t.Fatalf("no reason: %d", code)
	}
	if code, _ := f.save(func(in *SettingsInput) { in.ChangeDays = 0 }); code != 400 {
		t.Fatalf("no wait: %d", code)
	}
	if code, body := f.save(off); code != 200 || f.settings().SoleAdministrator || len(f.notices) != 1 || f.notices[0].AlerterID != "mail" {
		t.Fatalf("turn off: %d %s, notices %+v", code, body, f.notices)
	}

	second := f.add("second", "admin")
	code, _ := f.save(on)
	s := f.settings()
	if code != 202 || s.SoleAdministrator || s.Pending == nil || !s.Pending.Wanted.SoleAdministrator || s.Pending.NoApprover {
		t.Fatalf("turn on: %d %+v", code, s)
	}
	if code, _ := f.call(f.first, false, "POST", "/"+s.Pending.ApprovalID+"/approve", why); code != 403 {
		t.Fatalf("the requester approved the change: %d", code)
	}
	if code, _ := f.save(on); code != 409 {
		t.Fatalf("a second change beside the first: %d", code)
	}
	if code, body := f.call(second, false, "POST", "/"+s.Pending.ApprovalID+"/approve", map[string]any{}); code != 200 {
		t.Fatalf("the second administrator: %d %s", code, body)
	}
	if s = f.settings(); !s.SoleAdministrator || s.AlerterID != "mail" || s.Pending != nil {
		t.Fatalf("settings %+v", s)
	}

	// The other administrator leaves while a change waits.
	if code, body := f.save(off); code != 202 {
		t.Fatalf("turn off: %d %s", code, body)
	}
	gone := f.settings().Pending.ApprovalID
	f.set(`UPDATE users SET status='suspended' WHERE id=$1`, second.ID)
	if s = f.settings(); s.Pending == nil || !s.Pending.NoApprover {
		t.Fatalf("the change does not say nobody is left: %+v", s.Pending)
	}
	if code, body := f.save(off); code != 200 {
		t.Fatalf("held up by a change nobody can approve: %d %s", code, body)
	}
	if a, err := f.m.ByID(ctx, gone); err != nil || a.State != "cancelled" || f.settings().Pending != nil || f.settings().SoleAdministrator {
		t.Fatalf("the change that waited is %s: %v", a.State, err)
	}
}
