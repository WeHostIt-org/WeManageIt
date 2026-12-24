package server

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"wemanageit/internal/modules/settings"
	"wemanageit/internal/onboarding"
)

func item(s onboarding.State, key string) string {
	for _, i := range s.Checklist.Items {
		if i.Key == key {
			return i.State
		}
	}
	return "absent"
}

// Onboarding (docs/ONBOARDING.md): each person's own state, a checklist
// that follows what the instance has, and the administrator's settings.
func TestOnboarding(t *testing.T) {
	incidentFixtureFor = 12 * time.Minute
	t.Cleanup(func() { incidentFixtureFor = 4 * time.Minute })
	f := newIncidentFixture(t)
	read := func(c any) onboarding.State {
		t.Helper()
		var s onboarding.State
		switch c {
		case "admin":
			f.decode(f.call(f.admin, "GET", "/api/me/onboarding", nil, 200), &s)
		case "operator":
			f.decode(f.call(f.operator, "GET", "/api/me/onboarding", nil, 200), &s)
		default:
			f.decode(f.call(f.viewer, "GET", "/api/me/onboarding", nil, 200), &s)
		}
		return s
	}
	db := f.app.Audit.DB
	// Saves name the version read, as the settings page does.
	version := 0
	put := func(change map[string]any, status int) {
		t.Helper()
		change["version"] = version
		raw := f.call(f.admin, "PUT", "/api/onboarding/settings", change, status)
		if status == 200 {
			var s onboarding.Settings
			f.decode(raw, &s)
			if s.Version != version+1 {
				t.Fatalf("saved version %d after %d", s.Version, version)
			}
			version = s.Version
		}
	}
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := db.Exec(f.ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}

	// A new install greets its people; an account older than onboarding is
	// not greeted.
	s := read("admin")
	if !s.Enabled || !s.ShowWelcome || !s.Setup || s.ShowNews || s.Checklist.Total != 8 {
		t.Fatalf("the first administrator: %+v", s)
	}
	if v := read("viewer"); v.Setup || !v.ShowWelcome || item(v, "server") != "absent" || item(v, "invite") != "absent" || item(v, "two-factor") != "open" || item(v, "notifications") != "open" {
		t.Fatalf("a viewer: %+v", v)
	}
	if item(read("operator"), "monitor") == "absent" || item(read("operator"), "git") != "absent" {
		t.Fatal("an operator's checklist does not fit the role")
	}
	// An item whose section the person does not have is not offered, and
	// says nothing of the instance, not even to an administrator.
	exec(`INSERT INTO section_policies(scope,scope_id,section,mode) SELECT 'user',id::text,CASE username WHEN 'inc-admin' THEN 'infrastructure' ELSE 'status/monitors' END,'hidden' FROM users WHERE username IN('inc-admin','inc-operator')`)
	if a := read("admin"); item(a, "server") != "absent" || item(a, "backup") == "absent" || a.Checklist.Total != 7 {
		t.Fatalf("items of a hidden section: %+v", a.Checklist)
	}
	if o := read("operator"); item(o, "monitor") != "absent" || item(o, "two-factor") == "absent" {
		t.Fatalf("items of a hidden page: %+v", o.Checklist)
	}
	exec(`DELETE FROM section_policies`)
	// A rule for everyone is told to administrators only.
	exec(`INSERT INTO section_policies(scope,scope_id,section,mode) VALUES('instance','','observe/traces','hidden')`)
	if item(read("admin"), "sections") != "done" || item(read("viewer"), "sections") != "open" {
		t.Fatal("the sections item")
	}
	exec(`DELETE FROM section_policies`)
	exec(`UPDATE onboarding_settings SET since=now()+interval '1 hour' WHERE tenant_id=1`)
	if read("viewer").ShowWelcome {
		t.Fatal("an upgrade greets existing people")
	}
	exec(`UPDATE onboarding_settings SET since='epoch' WHERE tenant_id=1`)

	// Seen once; goals, banners and dismissal are kept, and are one's own.
	f.call(f.viewer, "PUT", "/api/me/onboarding", map[string]any{"welcomeSeen": true, "goals": []string{"backup", "backup"}, "hints": false}, 200)
	f.call(f.viewer, "PUT", "/api/me/onboarding", map[string]any{"checklistDismissed": true}, 200)
	if v := read("viewer"); v.ShowWelcome || len(v.Goals) != 1 || v.Hints || !v.Checklist.Dismissed {
		t.Fatalf("the change was not kept: %+v", v)
	}
	if o := read("operator"); !o.ShowWelcome || len(o.Goals) != 0 || !o.Hints || o.Checklist.Dismissed {
		t.Fatalf("one person's state reached another: %+v", o)
	}
	f.call(f.viewer, "PUT", "/api/me/onboarding", map[string]any{"goals": []string{"world"}}, 400)
	f.call(f.viewer, "PUT", "/api/me/onboarding/items/nothing", map[string]any{"state": "done"}, 400)
	f.call(f.viewer, "PUT", "/api/me/onboarding/items/two-factor", map[string]any{"state": "maybe"}, 400)

	// The checklist ticks itself, whoever did it; one person's mark is
	// theirs. The fixture's own server goes first, so the item is open.
	exec(`DELETE FROM environments`)
	if item(read("admin"), "server") != "open" {
		t.Fatal("the server item is done without a server")
	}
	exec(`INSERT INTO environments(id,name,endpoint) VALUES(gen_random_uuid(),'onboarding-1','agent://onboarding-1')`)
	if item(read("admin"), "server") != "done" {
		t.Fatal("adding a server did not tick the item")
	}
	before := item(read("admin"), "git")
	f.call(f.admin, "PUT", "/api/me/onboarding/items/git", map[string]any{"state": "skipped"}, 200)
	if before != "open" || item(read("admin"), "git") != "skipped" {
		t.Fatal("skipping an item")
	}
	f.call(f.admin, "PUT", "/api/me/onboarding/items/git", map[string]any{"state": "auto"}, 200)
	if item(read("admin"), "git") != "open" {
		t.Fatal("an item set back to auto")
	}

	// Tours: a finished version stays finished.
	f.call(f.viewer, "PUT", "/api/me/onboarding/tours/core", map[string]any{"version": 1, "outcome": "completed"}, 200)
	f.call(f.viewer, "PUT", "/api/me/onboarding/tours/core", map[string]any{"version": 1, "outcome": "skipped"}, 200)
	f.call(f.viewer, "PUT", "/api/me/onboarding/tours/page:flows", map[string]any{"version": 1, "outcome": "dismissed"}, 200)
	if v := read("viewer"); v.Tours["core"].Outcome != "completed" || v.Tours["page:flows"].Outcome != "dismissed" {
		t.Fatalf("tours %+v", v.Tours)
	}
	f.call(f.viewer, "PUT", "/api/me/onboarding/tours/core", map[string]any{"version": 2, "outcome": "skipped"}, 200)
	if read("viewer").Tours["core"].Version != 2 {
		t.Fatal("a newer version of a finished tour is not recorded")
	}
	f.call(f.viewer, "PUT", "/api/me/onboarding/tours/Bad%20Name", map[string]any{"version": 1, "outcome": "completed"}, 400)
	f.call(f.viewer, "PUT", "/api/me/onboarding/tours/core", map[string]any{"version": 1, "outcome": "won"}, 400)

	// What's New: once for someone whose account is older than the change.
	exec(`UPDATE users SET created_at='2020-01-01' WHERE id::text=$1`, f.ids["inc-viewer"])
	if v := read("viewer"); !v.News || !v.ShowNews {
		t.Fatal("What's New is not offered")
	}
	var news onboarding.News
	f.decode(f.call(f.viewer, "GET", "/api/me/onboarding/whats-new", nil, 200), &news)
	if len(news.Entries) == 0 || !news.Entries[0].New || news.Version == "" || news.Updated != nil {
		t.Fatalf("What's New %+v", news)
	}
	// When the instance was updated is the administrators' to know.
	var full onboarding.News
	f.decode(f.call(f.admin, "GET", "/api/me/onboarding/whats-new", nil, 200), &full)
	if full.Updated == nil || full.Updated.IsZero() {
		t.Fatalf("an administrator's What's New %+v", full)
	}
	f.call(f.viewer, "PUT", "/api/me/onboarding", map[string]any{"newsSeen": true}, 200)
	if v := read("viewer"); v.News || v.ShowNews {
		t.Fatal("What's New comes back")
	}
	f.decode(f.call(f.viewer, "GET", "/api/me/onboarding/whats-new", nil, 200), &news)
	if len(news.Entries) == 0 || news.Entries[0].New {
		t.Fatal("What's New cannot be opened again from Help")
	}

	// Administrators' routes.
	for _, c := range []string{"GET /api/onboarding/settings", "PUT /api/onboarding/settings", "POST /api/onboarding/reset", "GET /api/onboarding/health"} {
		method, path, _ := strings.Cut(c, " ")
		var body any
		if method != "GET" {
			body = map[string]any{"scope": "everyone"}
		}
		f.call(f.viewer, method, path, body, 403)
		f.call(f.operator, method, path, body, 403)
	}
	var stored onboarding.Settings
	f.decode(f.call(f.admin, "GET", "/api/onboarding/settings", nil, 200), &stored)
	version = stored.Version
	put(map[string]any{"links": []map[string]string{{"label": "x", "url": "javascript:alert(1)"}}}, 400)
	put(map[string]any{"message": "Ask in the team channel <script>", "links": []map[string]string{{"label": "Handbook", "url": "https://docs.example.com"}}, "hiddenItems": []string{"git"}, "hiddenCards": []string{"health"}, "requireTour": true}, 200)
	if a := read("admin"); a.Message != "Ask in the team channel <script>" || len(a.Links) != 1 || item(a, "git") != "absent" || !a.RequireTour || len(a.HiddenCards) != 1 || !a.Enabled {
		t.Fatalf("the settings do not reach people: %+v", a)
	}
	// Someone who read the settings before that save does not undo it, nor
	// does a save that names no version.
	f.call(f.admin, "PUT", "/api/onboarding/settings", map[string]any{"message": "older", "version": version - 1}, 409)
	f.call(f.admin, "PUT", "/api/onboarding/settings", map[string]any{"message": "older"}, 409)
	if read("admin").Message != "Ask in the team channel <script>" {
		t.Fatal("an older save went through")
	}
	// A link that reached the table another way is not shown.
	exec(`UPDATE onboarding_settings SET value=jsonb_set(value,'{links}','[{"label":"x","url":"javascript:alert(1)"}]') WHERE tenant_id=1`)
	if len(read("viewer").Links) != 0 {
		t.Fatal("an unsafe stored link is shown")
	}
	put(map[string]any{"enabled": false}, 200)
	if o := read("operator"); o.Enabled || o.ShowWelcome || o.Hints || o.RequireTour {
		t.Fatalf("turned off, onboarding still opens: %+v", o)
	}
	put(map[string]any{}, 200)

	// Resets are the administrator's and audited.
	f.call(f.admin, "POST", "/api/onboarding/reset", map[string]any{"scope": "planet"}, 400)
	f.call(f.admin, "POST", "/api/onboarding/reset", map[string]any{"scope": "user", "userId": "nobody"}, 404)
	f.call(f.admin, "POST", "/api/onboarding/reset", map[string]any{"scope": "user", "userId": f.ids["inc-viewer"]}, 200)
	if v := read("viewer"); !v.ShowWelcome || len(v.Tours) != 0 || v.Checklist.Dismissed || !v.Hints || v.News {
		t.Fatalf("after a reset: %+v", v)
	}
	f.call(f.viewer, "PUT", "/api/me/onboarding", map[string]any{"welcomeSeen": true}, 200)
	f.call(f.admin, "POST", "/api/onboarding/reset", map[string]any{"scope": "everyone"}, 200)
	if !read("viewer").ShowWelcome {
		t.Fatal("a reset for everyone missed someone")
	}
	f.call(f.viewer, "PUT", "/api/me/onboarding", map[string]any{"welcomeSeen": true}, 200)
	f.call(f.viewer, "DELETE", "/api/me/onboarding", nil, 200)
	if !read("viewer").ShowWelcome {
		t.Fatal("one's own reset")
	}
	var changed, reset int
	if err := db.QueryRow(f.ctx, `SELECT count(*) FILTER(WHERE action='settings.onboarding'),count(*) FILTER(WHERE action='settings.onboarding-reset') FROM audit`).Scan(&changed, &reset); err != nil || changed != 3 || reset != 2 {
		t.Fatalf("audit entries %d %d %v", changed, reset, err)
	}

	// The health strip reads real settings.
	health := func() map[string]string {
		var h settings.InstallHealth
		if err := json.Unmarshal(f.call(f.admin, "GET", "/api/onboarding/health", nil, 200), &h); err != nil {
			t.Fatal(err)
		}
		out := map[string]string{}
		for _, c := range h.Checks {
			out[c.Key] = c.State
		}
		return out
	}
	exec(`UPDATE auth_settings SET public_url=''`)
	exec(`UPDATE auth_mail SET host=''`)
	h := health()
	if len(h) != 6 || h["database"] != "ready" || h["address"] != "setup" || h["email"] != "setup" {
		t.Fatalf("health %v", h)
	}
	exec(`UPDATE auth_settings SET public_url='https://manage.example.com'`)
	exec(`UPDATE auth_mail SET host='mail.example.com'`)
	if h = health(); h["address"] != "ready" || h["email"] != "ready" {
		t.Fatalf("health after setting up %v", h)
	}

	// State goes with the account.
	exec(`INSERT INTO users(id,username,password_hash,role) VALUES('00000000-0000-4000-8000-00000000f00d','onboarding-gone','x','viewer')`)
	exec(`INSERT INTO onboarding_state(user_id) VALUES('00000000-0000-4000-8000-00000000f00d')`)
	exec(`DELETE FROM users WHERE id='00000000-0000-4000-8000-00000000f00d'`)
	var left int
	if err := db.QueryRow(f.ctx, `SELECT count(*) FROM onboarding_state WHERE user_id='00000000-0000-4000-8000-00000000f00d'`).Scan(&left); err != nil || left != 0 {
		t.Fatalf("state outlives the account: %d %v", left, err)
	}
}

// tenantOwnOnboarding is the part of TestTenancyOpenModules for the welcome
// page inside a tenant: each member has their own state, kept apart from
// other tenants', and only Tenant Admins change the tenant's settings.
func (f tenancyFixture) tenantOwnOnboarding(cover func(...string), clean func(string, string, []byte), ann, vera, ben *http.Client) {
	t := f.t
	cover("GET /api/tenant/my-onboarding", "PUT /api/tenant/my-onboarding", "DELETE /api/tenant/my-onboarding", "PUT /api/tenant/my-onboarding/tours/{id}",
		"GET /api/tenant/onboarding-settings", "PUT /api/tenant/onboarding-settings", "POST /api/tenant/onboarding-reset")
	read := func(c *http.Client) (s onboarding.State) {
		t.Helper()
		f.decode(f.expect(c, "GET", "/api/tenant/my-onboarding", nil, nil, 200, ""), &s)
		return s
	}
	if s := read(ann); !s.ShowWelcome || s.Setup || s.News || s.ShowNews || s.Checklist.Total != 0 {
		t.Fatalf("a tenant member's onboarding: %+v", s)
	}
	for _, c := range []*http.Client{vera} {
		f.expect(c, "GET", "/api/tenant/onboarding-settings", nil, nil, 403, "")
		f.expect(c, "PUT", "/api/tenant/onboarding-settings", map[string]any{"message": "x"}, nil, 403, "")
		f.expect(c, "POST", "/api/tenant/onboarding-reset", map[string]any{}, nil, 403, "")
	}
	f.expect(ann, "PUT", "/api/tenant/onboarding-settings", map[string]any{"message": "alpha note", "version": 1}, nil, 200, "")
	f.expect(ann, "PUT", "/api/tenant/onboarding-settings", map[string]any{"message": "older", "version": 1}, nil, 409, "The settings changed since you opened them; reload and try again")
	f.expect(ann, "PUT", "/api/tenant/onboarding-settings", map[string]any{"links": []map[string]string{{"label": "x", "url": "data:text/html,x"}}}, nil, 400, "")
	f.expect(vera, "PUT", "/api/tenant/my-onboarding", map[string]any{"welcomeSeen": true}, nil, 200, "")
	f.expect(vera, "PUT", "/api/tenant/my-onboarding/tours/tenant", map[string]any{"version": 1, "outcome": "completed"}, nil, 200, "")
	if s := read(vera); s.ShowWelcome || s.Message != "alpha note" || s.Tours["tenant"].Outcome != "completed" {
		t.Fatalf("alpha's viewer %+v", s)
	}
	if s := read(ann); !s.ShowWelcome || len(s.Tours) != 0 {
		t.Fatalf("one member's state reached another: %+v", s)
	}
	raw := f.expect(ben, "GET", "/api/tenant/my-onboarding", nil, nil, 200, "")
	clean("bravo", "my-onboarding", raw)
	if s := read(ben); !s.ShowWelcome || s.Message != "" || len(s.Tours) != 0 {
		t.Fatalf("alpha's onboarding reached bravo: %+v", s)
	}
	for _, p := range []string{"/api/me/onboarding", "/api/me/onboarding/whats-new", "/api/onboarding/health", "/api/onboarding/settings"} {
		f.expect(ann, "GET", p, nil, nil, 404, "")
	}
	// Another tenant's reset reaches only its own members.
	f.expect(ben, "POST", "/api/tenant/onboarding-reset", map[string]any{}, nil, 200, "")
	if read(vera).ShowWelcome {
		t.Fatal("bravo's reset reached alpha")
	}
	f.expect(ann, "POST", "/api/tenant/onboarding-reset", map[string]any{}, nil, 200, "")
	if !read(vera).ShowWelcome {
		t.Fatal("alpha's reset missed a member")
	}
	f.expect(vera, "DELETE", "/api/tenant/my-onboarding", nil, nil, 200, "")
	f.expect(ann, "PUT", "/api/tenant/onboarding-settings", map[string]any{"version": 2}, nil, 200, "")
}
