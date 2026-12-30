package server

import (
	"context"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"wemanageit/internal/modules/startpage"
	"wemanageit/internal/platform"
)

// TestStartPage covers the Start page: who sees and changes which page,
// what a page shows of monitors and apps read with the viewer's rights,
// wall links that only read and stop when they expire, are removed or
// their maker stops being an administrator, the address guard, and the
// landing choice.
func TestStartPage(t *testing.T) {
	saved := incidentFixtureFor
	incidentFixtureFor = 10 * time.Minute
	defer func() { incidentFixtureFor = saved }()
	var env string
	answers := map[string]startpage.Look{"https://ok.example.com": {Reachable: true, Status: 401}, "https://gone.example.com": {Reachable: true, Status: 404}, "https://off.example.com": {Error: "no route"}}
	var guard func(*http.Request, string) (startpage.Look, error)
	f := newIncidentFixtureWith(t, func(a *App) {
		a.StartPage.Apps = func(context.Context) ([]startpage.App, error) {
			return []startpage.App{{Name: "notes", App: "Notes", URL: "https://notes.example.com", Icon: "book", EnvironmentID: env}}, nil
		}
		guard = a.StartPage.Look
		a.StartPage.Look = func(r *http.Request, address string) (startpage.Look, error) {
			if l, ok := answers[address]; ok {
				return l, nil
			}
			return guard(r, address)
		}
	})
	env = f.env
	db := f.app.Jobs.DB
	page := func(name string, shared bool, change func(map[string]any)) map[string]any {
		b := map[string]any{"name": name, "shared": shared, "everyone": shared, "definition": map[string]any{
			"density": "comfortable", "groups": []any{map[string]any{"name": "Team", "tiles": []any{map[string]any{"title": "Shop", "url": "https://shop.example.com/start"}}}}}}
		if change != nil {
			change(b)
		}
		return b
	}
	create := func(c *http.Client, b map[string]any) startpage.Page {
		t.Helper()
		var p startpage.Page
		f.decode(f.call(c, "POST", "/api/start/pages", b, 201), &p)
		return p
	}
	names := func(c *http.Client) string {
		t.Helper()
		var o startpage.Overview
		f.decode(f.call(c, "GET", "/api/start", nil, 200), &o)
		out := []string{}
		for _, p := range o.Pages {
			out = append(out, p.Name)
		}
		return strings.Join(out, ",")
	}

	// Shared pages are kept by administrators and seen by whom they apply
	// to; a person's own page is theirs alone, administrators included.
	f.call(f.viewer, "POST", "/api/start/pages", page("Mine", true, nil), 403)
	everyone := create(f.admin, page("Everyone", true, nil))
	picked := create(f.admin, page("Picked", true, func(b map[string]any) { b["everyone"], b["users"] = false, []string{f.ids["inc-operator"]} }))
	own := create(f.viewer, page("Own", false, nil))
	for who, want := range map[*http.Client]string{f.admin: "Everyone,Picked", f.operator: "Everyone,Picked", f.viewer: "Everyone,Own"} {
		if got := names(who); got != want {
			t.Errorf("pages %s, want %s", got, want)
		}
	}
	for _, part := range []string{"", "/live", "/export"} {
		f.call(f.viewer, "GET", "/api/start/pages/"+picked.ID+part, nil, 404)
		f.call(f.admin, "GET", "/api/start/pages/"+own.ID+part, nil, 404)
	}
	f.call(f.admin, "PUT", "/api/start/pages/"+own.ID, page("Taken", false, nil), 404)
	f.call(f.admin, "DELETE", "/api/start/pages/"+own.ID, nil, 404)
	f.call(f.operator, "PUT", "/api/start/pages/"+everyone.ID, page("Everyone", true, nil), 403)
	f.call(f.operator, "DELETE", "/api/start/pages/"+everyone.ID, nil, 403)
	if b := f.call(f.operator, "GET", "/api/start/pages/"+picked.ID, nil, 200); strings.Contains(string(b), f.ids["inc-operator"]) {
		t.Errorf("an operator reads who a page applies to: %s", b)
	}
	// Groups, too.
	var group struct{ ID string }
	f.decode(f.call(f.admin, "POST", "/api/iam/groups", map[string]any{"name": "Office"}, 200), &group)
	f.call(f.admin, "PUT", "/api/iam/groups/"+group.ID+"/members/"+f.ids["inc-viewer"], nil, 200)
	picked = func() (p startpage.Page) {
		f.decode(f.call(f.admin, "PUT", "/api/start/pages/"+picked.ID, page("Picked", true, func(b map[string]any) {
			b["everyone"], b["groups"], b["version"] = false, []string{group.ID}, picked.Version
		}), 200), &p)
		return
	}()
	if a, b := names(f.viewer), names(f.operator); a != "Everyone,Picked,Own" || b != "Everyone" {
		t.Errorf("after the group: %s and %s", a, b)
	}
	f.call(f.admin, "PUT", "/api/start/pages/"+picked.ID, page("Late", true, func(b map[string]any) { b["version"] = 1 }), 409)
	f.call(f.admin, "POST", "/api/start/pages", page("X", true, func(b map[string]any) { b["users"] = []string{platform.ID()} }), 400)
	f.call(f.viewer, "POST", "/api/start/pages", page("X", false, func(b map[string]any) {
		b["definition"] = map[string]any{"groups": []any{map[string]any{"tiles": []any{map[string]any{"title": "x", "url": "javascript:alert(1)"}}}}}
	}), 400)

	// What a page shows is read as the viewer: with resource permissions
	// and none given, no app of the server and no monitor.
	var monitor struct{ ID string }
	f.decode(f.call(f.admin, "POST", "/api/uptime/monitors", map[string]any{"name": "secret-shop", "type": "manual"}, 200), &monitor)
	if _, err := db.Exec(f.ctx, `INSERT INTO uptime_state(monitor_id,status,latency_ms,last_change) VALUES($1,'down',12,now()) ON CONFLICT(monitor_id) DO UPDATE SET status='down',latency_ms=12`, monitor.ID); err != nil {
		t.Fatal(err)
	}
	tile := everyone.Definition.Groups[0].Tiles[0].ID
	f.decode(f.call(f.admin, "PUT", "/api/start/pages/"+everyone.ID, page("Everyone", true, func(b map[string]any) {
		b["version"] = everyone.Version
		b["definition"] = map[string]any{"auto": true, "widgets": []any{map[string]any{"kind": "services"}, map[string]any{"kind": "alerts"}, map[string]any{"kind": "changes"}, map[string]any{"kind": "backups"}, map[string]any{"kind": "announcement", "text": "Hello"}, map[string]any{"kind": "gauges"}, map[string]any{"kind": "calendar"}, map[string]any{"kind": "news"}},
			"groups": []any{map[string]any{"name": "Team", "tiles": []any{map[string]any{"id": tile, "title": "Shop", "url": "https://shop.example.com/start", "monitorId": monitor.ID}}}}}
	}), 200), &everyone)
	see := func(c *http.Client) startpage.Live {
		t.Helper()
		var l startpage.Live
		f.decode(f.call(c, "GET", "/api/start/pages/"+everyone.ID+"/live", nil, 200), &l)
		return l
	}
	if _, err := db.Exec(f.ctx, `INSERT INTO host_metrics(environment_id,at,cpu,memory_used,memory_total,disk_used,disk_total) VALUES($1,now(),41,50,100,92,100)`, env); err != nil {
		t.Fatal(err)
	}
	f.call(f.admin, "POST", "/api/changes/freezes", map[string]any{"title": "Year end", "mode": "block", "schedule": map[string]any{"strategy": "single", "active": true, "starts": time.Now().Add(-time.Hour), "ends": time.Now().Add(time.Hour)}, "scope": map[string]any{"everything": true}}, 201)
	l := see(f.admin)
	if l.Statuses[tile].State != "down" || len(l.Auto) != 1 || l.Auto[0].Title != "Notes" || len(l.Widgets) != 8 || l.Widgets[0].Summary != "0 up, 1 down" || l.Widgets[4].Summary != "Hello" {
		t.Fatalf("%+v", l)
	}
	for _, w := range l.Widgets {
		if w.State != "ok" {
			t.Errorf("%s is %s for an administrator", w.Kind, w.State)
		}
	}
	if s := l.Widgets[5].Servers; len(s) != 1 || len(s[0].Meters) != 3 || s[0].Meters[2] != (startpage.Meter{Label: "Disk", Value: 92, Warning: 80, Critical: 90}) || l.Widgets[5].Tone != "bad" {
		t.Errorf("gauges %+v", l.Widgets[5])
	}
	if e := l.Widgets[6].Events; len(e) != 1 || !e[0].Freeze || e[0].Label != "Year end" {
		t.Errorf("calendar %+v", l.Widgets[6])
	}
	if len(l.Widgets[7].Items) == 0 {
		t.Errorf("what's new %+v", l.Widgets[7])
	}
	var hits []startpage.Hit
	f.decode(f.call(f.viewer, "GET", "/api/start/search?q=shop", nil, 200), &hits)
	if len(hits) != 1 || hits[0].Title != "Shop" {
		t.Errorf("hits %+v", hits)
	}
	var settings map[string]any
	f.decode(f.call(f.admin, "GET", "/api/iam/settings", nil, 200), &settings)
	settings["mode"] = "resources"
	f.call(f.admin, "PUT", "/api/iam/settings", settings, 200)
	l = see(f.viewer)
	if l.Statuses[tile].State != "unknown" || l.Statuses[tile].LatencyMs != nil || len(l.Auto) != 0 || len(l.Widgets[0].Items) != 0 || len(l.Widgets[5].Servers) != 0 {
		t.Errorf("a viewer without rights sees %+v", l)
	}
	found := string(f.call(f.viewer, "GET", "/api/start/discover", nil, 200))
	if strings.Contains(found, "secret-shop") || strings.Contains(found, "notes.example.com") {
		t.Errorf("a viewer without rights finds %s", found)
	}
	if found = string(f.call(f.admin, "GET", "/api/start/discover", nil, 200)); !strings.Contains(found, "notes.example.com") {
		t.Errorf("an administrator finds %s", found)
	}

	// The address guard, and the link check.
	for _, x := range []string{f.srv.URL, "http://169.254.169.254/latest/meta-data/"} {
		req, _ := http.NewRequestWithContext(f.ctx, "POST", f.srv.URL+"/api/start/look", strings.NewReader(`{"url":"`+x+`"}`))
		req.Header.Set("X-WMI-Request", "1")
		req.Header.Set("Content-Type", "application/json")
		res, err := f.viewer.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		var r startpage.LookResult
		b := make([]byte, 4096)
		n, _ := res.Body.Read(b)
		res.Body.Close()
		if res.StatusCode == 200 {
			f.decode(b[:n], &r)
		}
		if r.Reachable {
			t.Errorf("%s was opened: %s", x, b[:n])
		}
	}
	f.call(f.viewer, "POST", "/api/start/look", map[string]any{"url": "file:///etc/passwd"}, 400)
	// Only for a page the person may edit, and only so many a minute.
	look := map[string]any{"url": "https://ok.example.com"}
	look["pageId"] = everyone.ID
	f.call(f.viewer, "POST", "/api/start/look", look, 403)
	f.call(f.admin, "POST", "/api/start/look", look, 200)
	look["pageId"] = own.ID
	f.call(f.operator, "POST", "/api/start/look", look, 404)
	f.call(f.viewer, "POST", "/api/start/look", look, 200)
	if f.app.StartPage.Allow == nil {
		t.Fatal("looks are not counted")
	}
	for range 40 {
		f.app.StartPage.Allow(f.ids["inc-viewer"])
	}
	f.call(f.viewer, "POST", "/api/start/look", look, 429)
	f.call(f.viewer, "POST", "/api/start/pages/"+everyone.ID+"/check", nil, 403)
	links := create(f.admin, page("Links", true, func(b map[string]any) {
		tiles := []any{map[string]any{"title": "own", "url": "#Monitors"}}
		for x := range answers {
			tiles = append(tiles, map[string]any{"title": strings.Split(x, ".")[0][8:], "url": x})
		}
		b["definition"] = map[string]any{"groups": []any{map[string]any{"tiles": tiles}}}
	}))
	var checks []startpage.LinkCheck
	f.decode(f.call(f.admin, "POST", "/api/start/pages/"+links.ID+"/check", nil, 200), &checks)
	got := []string{}
	for _, c := range checks {
		got = append(got, c.Title+" "+c.State)
	}
	slices.Sort(got)
	if strings.Join(got, ",") != "gone failed,off failed,ok ok,own skipped" {
		t.Errorf("checks %v", got)
	}

	// Wall links: administrators, shared pages, read-only, no addresses
	// unless allowed.
	wallPath := "/api/start/pages/" + everyone.ID + "/links"
	f.call(f.operator, "GET", wallPath, nil, 403)
	f.call(f.operator, "POST", wallPath, map[string]any{"name": "Wall", "days": 1}, 403)
	f.call(f.admin, "POST", wallPath, map[string]any{"name": "Wall", "days": 91}, 400)
	mine := create(f.admin, page("Admin's own", false, nil))
	f.call(f.admin, "POST", "/api/start/pages/"+mine.ID+"/links", map[string]any{"name": "Wall", "days": 1}, 400)
	link := func(addresses bool) (startpage.Link, string) {
		t.Helper()
		var l startpage.Link
		f.decode(f.call(f.admin, "POST", wallPath, map[string]any{"name": "Wall", "days": 1, "addresses": addresses}, 201), &l)
		_, token, _ := strings.Cut(l.URL, "/#/shared/start/")
		if !strings.HasPrefix(token, "wms_") {
			t.Fatalf("link %s", l.URL)
		}
		return l, token
	}
	first, token := link(false)
	if b := f.call(f.admin, "GET", wallPath, nil, 200); strings.Contains(string(b), token) || strings.Contains(string(b), "digest") {
		t.Errorf("the token is shown again: %s", b)
	}
	nobody := &http.Client{}
	body := string(f.call(nobody, "GET", "/start-links/"+token, nil, 200)) + string(f.call(nobody, "GET", "/start-links/"+token+"/live", nil, 200))
	if !strings.Contains(body, `"down"`) || !strings.Contains(body, "Shop") || strings.Contains(body, "example.com") || strings.Contains(body, monitor.ID) || strings.Contains(body, f.env) {
		t.Errorf("the wall shows %s", body)
	}
	for _, method := range []string{"POST", "PUT", "DELETE"} {
		req, _ := http.NewRequestWithContext(f.ctx, method, f.srv.URL+"/start-links/"+token, strings.NewReader("{}"))
		req.Header.Set("X-WMI-Request", "1")
		res, err := nobody.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		if res.StatusCode < 400 {
			t.Errorf("%s on a wall link: %d", method, res.StatusCode)
		}
	}
	// The token opens nothing else.
	f.call(nobody, "GET", "/api/start/pages/"+everyone.ID, nil, 401)
	f.call(nobody, "GET", "/start-links/wms_guess", nil, 404)
	_, open := link(true)
	if b := f.call(nobody, "GET", "/start-links/"+open, nil, 200); !strings.Contains(string(b), "https://shop.example.com/start") {
		t.Errorf("the open wall shows %s", b)
	}
	// Freshness: a change shows within the five seconds a screen reads at.
	if _, err := db.Exec(f.ctx, `UPDATE uptime_state SET status='up' WHERE monitor_id=$1`, monitor.ID); err != nil {
		t.Fatal(err)
	}
	time.Sleep(4 * time.Second)
	if b := f.call(nobody, "GET", "/start-links/"+token+"/live", nil, 200); !strings.Contains(string(b), `"state":"up"`) {
		t.Errorf("the wall is late: %s", b)
	}
	// Removed, expired, or made by someone who is no longer an
	// administrator.
	f.call(f.admin, "DELETE", "/api/start/links/"+first.ID, nil, 200)
	f.call(nobody, "GET", "/start-links/"+token+"/live", nil, 404)
	for _, x := range [][2]string{{`UPDATE users SET role='operator' WHERE username='inc-admin'`, `UPDATE users SET role='admin' WHERE username='inc-admin'`},
		{`UPDATE start_links SET expires_at=now()-interval '1 second'`, ""}} {
		if _, err := db.Exec(f.ctx, x[0]); err != nil {
			t.Fatal(err)
		}
		f.call(nobody, "GET", "/start-links/"+open, nil, 404)
		f.call(nobody, "GET", "/start-links/"+open+"/live", nil, 404)
		if x[1] != "" {
			if _, err := db.Exec(f.ctx, x[1]); err != nil {
				t.Fatal(err)
			}
			f.call(nobody, "GET", "/start-links/"+open, nil, 200)
		}
	}

	// The wall is never framed by another site, and guesses are limited.
	guess := func() *http.Response {
		req, _ := http.NewRequestWithContext(f.ctx, "GET", f.srv.URL+"/start-links/wms_guess", nil)
		res, err := nobody.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		return res
	}
	res := guess()
	if res.Header.Get("X-Frame-Options") != "DENY" || !strings.Contains(res.Header.Get("Content-Security-Policy"), "frame-ancestors 'none'") {
		t.Errorf("a wall may be framed: %v", res.Header)
	}
	// A minute may end on the way, which starts the count again.
	for i := 0; i < 60 && res.StatusCode != 429; i++ {
		res = guess()
	}
	if res.StatusCode != 429 || res.Header.Get("Retry-After") == "" {
		t.Errorf("guessing a wall link goes on: %d", res.StatusCode)
	}
	// Export and import: a shared import starts with nobody seeing it.
	text := string(f.call(f.admin, "GET", "/api/start/pages/"+everyone.ID+"/export", nil, 200))
	f.call(f.viewer, "POST", "/api/start/import", map[string]any{"text": text, "shared": true}, 403)
	var imported startpage.Page
	f.decode(f.call(f.admin, "POST", "/api/start/import", map[string]any{"text": text, "shared": true}, 201), &imported)
	if imported.Everyone || len(imported.Definition.Widgets) != 8 {
		t.Errorf("imported %+v", imported)
	}
	f.call(f.viewer, "GET", "/api/start/pages/"+imported.ID, nil, 404)
	f.call(f.viewer, "POST", "/api/start/import", map[string]any{"text": "name: x\nevil: true"}, 400)

	// Landing: the instance's choice, until a person makes their own.
	landing := func(c *http.Client) string {
		t.Helper()
		var p struct{ StartPage string }
		f.decode(f.call(c, "GET", "/api/dashboards/preferences", nil, 200), &p)
		return p.StartPage
	}
	if got := landing(f.viewer); got != "overview" {
		t.Errorf("the default landing is %s", got)
	}
	f.call(f.operator, "GET", "/api/start/settings", nil, 403)
	f.call(f.operator, "PUT", "/api/start/settings", map[string]any{"landing": "start"}, 403)
	f.call(f.admin, "PUT", "/api/start/settings", map[string]any{"landing": "elsewhere"}, 400)
	f.call(f.admin, "PUT", "/api/start/settings", map[string]any{"landing": "start", "ownPages": false}, 200)
	f.call(f.operator, "PUT", "/api/dashboards/preferences", map[string]any{"startPage": "overview"}, 200)
	if a, b := landing(f.viewer), landing(f.operator); a != "start" || b != "overview" {
		t.Errorf("landing %s and %s", a, b)
	}
	f.call(f.viewer, "POST", "/api/start/pages", page("Another", false, nil), 403)
	f.call(f.operator, "POST", "/api/start/look", map[string]any{"url": "https://ok.example.com"}, 403)
	f.call(f.viewer, "DELETE", "/api/start/pages/"+own.ID, nil, 200)

	var audited int
	if err := db.QueryRow(f.ctx, `SELECT count(DISTINCT action) FROM audit WHERE action LIKE 'start.%'`).Scan(&audited); err != nil || audited != 7 {
		t.Errorf("%d kinds of audit entry: %v", audited, err)
	}
}
