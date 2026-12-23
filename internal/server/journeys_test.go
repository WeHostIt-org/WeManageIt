package server

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"wemanageit/internal/modules/uptime"
	"wemanageit/internal/platform"
)

// TestJourneys runs journeys through the API: steps that hand values on,
// secrets of the monitor and from Credentials, the guard on hosts and on
// kept secrets, what a run stores and who may read it, trying a draft, and
// a journey as a service level and on a status page.
func TestJourneys(t *testing.T) {
	incidentFixtureFor = 12 * time.Minute
	t.Cleanup(func() { incidentFixtureFor = 4 * time.Minute })
	f := newIncidentFixture(t)
	db, ctx := f.app.Incidents.DB, f.ctx
	idOf := func(b []byte) string {
		var v struct{ ID string }
		f.decode(b, &v)
		return v.ID
	}
	const password, pin, token = "hunter-journey-pass", "pin-journey-4711", "token-journey-abcdef"

	var broken, other atomic.Bool
	shop := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/login":
			var in struct{ Password, Pin string }
			_ = json.NewDecoder(r.Body).Decode(&in)
			if in.Password != password || in.Pin != pin {
				http.Error(w, "wrong", 401)
				return
			}
			http.SetCookie(w, &http.Cookie{Name: "sid", Value: "cookie-journey-1", Path: "/"})
			fmt.Fprintf(w, `{"token":%q}`, token)
		case "/order":
			c, _ := r.Cookie("sid")
			if c == nil || r.Header.Get("Authorization") != "Bearer "+token {
				http.Error(w, "who are you", 403)
				return
			}
			if broken.Load() {
				// A service that repeats what it was sent.
				http.Error(w, "broken for "+token+" "+password, 500)
				return
			}
			w.Write([]byte(`{"data":{"state":"open"}}`))
		case "/away":
			http.Redirect(w, r, "http://metadata.example.org/latest", 302)
		}
	}))
	defer shop.Close()
	elsewhere := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { other.Store(true) }))
	defer elsewhere.Close()

	ws := idOf(f.call(f.admin, "POST", "/api/workspaces", map[string]any{"name": "Checks"}, 200))
	cred := idOf(f.call(f.admin, "POST", "/api/connection-resources", map[string]any{"workspaceId": ws, "name": "shop-check", "type": "basic_auth",
		"value": map[string]any{"user": "check", "password": pin, "allowedHosts": "127.0.0.1"}}, 200))

	steps := func(base string) []any {
		return []any{
			map[string]any{"name": "Sign in", "method": "POST", "url": base + "/login", "body": `{"password":"{{PASSWORD}}","pin":"{{PIN}}"}`,
				"save": []any{map[string]any{"name": "session", "from": "json", "expr": "token"}}},
			map[string]any{"name": "Read the order", "url": base + "/order", "headers": map[string]any{"Authorization": "Bearer {{session}}"},
				"expects": []any{map[string]any{"from": "json", "expr": "data.state", "operator": "==", "value": "open"}}},
		}
	}
	journey := func(base, secret string) map[string]any {
		return map[string]any{"steps": steps(base), "secrets": map[string]any{"PASSWORD": secret},
			"credentials": []any{map[string]any{"name": "PIN", "workspaceId": ws, "credentialId": cred, "field": "password"}}}
	}
	monitor := func(j map[string]any) map[string]any {
		return map[string]any{"name": "Checkout", "type": "journey", "intervalSeconds": 3600, "retryIntervalSeconds": 60, "spec": map[string]any{"journey": j}}
	}
	monitors := "/api/uptime/monitors"
	message := func(c *http.Client, method, path string, body any, want int, text string) {
		t.Helper()
		if b := f.call(c, method, path, body, want); !strings.Contains(string(b), text) {
			t.Fatalf("%s %s: %s lacks %q", method, path, b, text)
		}
	}

	// What a journey is refused for.
	in := monitor(journey(shop.URL, password))
	in["intervalSeconds"] = 30
	message(f.admin, "POST", monitors, in, 400, "every 1 minute or less often")
	bare := journey(shop.URL, password)
	bare["steps"].([]any)[1].(map[string]any)["headers"] = map[string]any{"Authorization": "Bearer abc"}
	message(f.admin, "POST", monitors, monitor(bare), 400, "put it in a secret")
	f.call(f.viewer, "POST", monitors, monitor(journey(shop.URL, password)), 403)
	browser := monitor(map[string]any{"steps": []any{map[string]any{"name": "Open", "action": "open", "url": "https://shop.example.com"}}})
	browser["type"], browser["vantage"] = "browser-journey", map[string]any{"where": "agents", "any": 1, "quorum": "majority"}
	message(f.admin, "POST", monitors, browser, 400, "enter its address")

	// The review names the secrets and the hosts, and keeps the values.
	review := string(f.call(f.admin, "POST", monitors+"/review", monitor(journey(shop.URL, password)), 200))
	for _, want := range []string{"2 steps on 127.0.0.1", "Secret PASSWORD", "Secret PIN"} {
		if !strings.Contains(review, want) {
			t.Errorf("the review lacks %q: %s", want, review)
		}
	}
	if strings.Contains(review, password) || strings.Contains(review, pin) {
		t.Error("the review shows a secret")
	}

	raw := f.call(f.admin, "POST", monitors, monitor(journey(shop.URL, password)), 200)
	id := idOf(raw)
	one := monitors + "/" + id
	for _, secret := range []string{password, pin} {
		if strings.Contains(string(raw), secret) || strings.Contains(string(f.call(f.admin, "GET", one, nil, 200)), secret) {
			t.Fatal("the monitor shows a secret")
		}
	}
	if !strings.Contains(string(raw), "journey.secrets.PASSWORD") {
		t.Fatalf("the stored secret is not named: %s", raw)
	}

	check := func() uptime.JourneyRuns {
		t.Helper()
		if err := f.app.Uptime.CheckOnce(ctx, id); err != nil {
			t.Fatal(err)
		}
		var runs uptime.JourneyRuns
		body := f.call(f.viewer, "GET", one+"/journey-runs", nil, 200)
		for _, secret := range []string{password, pin, token, "cookie-journey-1"} {
			if strings.Contains(string(body), secret) {
				t.Fatalf("the runs show a secret: %s", body)
			}
		}
		f.decode(body, &runs)
		if len(runs.Latest) != 1 || len(runs.Runs) == 0 || runs.Runs[0].VantageName != "WeManageIt" {
			t.Fatalf("runs %+v", runs)
		}
		return runs
	}
	if run := check().Runs[0]; !run.Up || len(run.Steps) != 2 || run.Steps[1].State != "passed" || run.Steps[1].Status != 200 {
		t.Fatalf("a journey that works: %+v", run)
	}
	broken.Store(true)
	run := check().Runs[0]
	if run.Up || run.Steps[0].State != "passed" || run.Steps[1].State != "failed" || !strings.Contains(run.Message, "Read the order") {
		t.Fatalf("a journey that breaks: %+v", run)
	}
	broken.Store(false)
	var failed uptime.JourneyRuns
	if f.decode(f.call(f.viewer, "GET", one+"/journey-runs?state=failed&limit=5", nil, 200), &failed); len(failed.Runs) == 0 {
		t.Fatal("no failed runs")
	}
	for _, r := range failed.Runs {
		if r.Up {
			t.Fatalf("a passed run among the failed: %+v", r)
		}
	}
	f.call(f.viewer, "GET", one+"/journey-runs?state=odd", nil, 400)
	f.call(f.viewer, "GET", one+"/journey-runs?before=yesterday", nil, 400)
	f.call(f.viewer, "GET", one+"/journey-runs/"+run.ID, nil, 200)
	f.call(f.viewer, "GET", one+"/journey-runs/"+platform.ID(), nil, 404)

	// A stored secret stays with the hosts it was entered for.
	edit := func(m map[string]any) map[string]any {
		t.Helper()
		var now struct{ Version int }
		f.decode(f.call(f.admin, "GET", one, nil, 200), &now)
		m["version"] = now.Version
		return m
	}
	message(f.admin, "PUT", one, edit(monitor(journey(elsewhere.URL, ""))), 400, "PASSWORD")
	message(f.admin, "POST", "/api/uptime/journeys/test", map[string]any{"monitorId": id, "type": "journey", "spec": map[string]any{"journey": journey(elsewhere.URL, "")}}, 400, "PASSWORD")
	if other.Load() {
		t.Fatal("another host was reached")
	}
	same := monitor(journey(shop.URL, ""))
	same["name"] = "Checkout works"
	f.call(f.admin, "PUT", one, edit(same), 200)
	if run := check().Runs[0]; !run.Up {
		t.Fatalf("the kept secret was lost: %+v", run)
	}

	// Trying a draft stores nothing, stays on the listed hosts and shows
	// no secret; only administrators may.
	count := func() (n int) {
		t.Helper()
		if err := db.QueryRow(ctx, `SELECT count(*) FROM uptime_journey_runs`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	runs := count()
	draft := map[string]any{"monitorId": id, "type": "journey", "spec": map[string]any{"journey": journey(shop.URL, "")}}
	var tried uptime.JourneyTestResult
	body := f.call(f.admin, "POST", "/api/uptime/journeys/test", draft, 200)
	if f.decode(body, &tried); !tried.Up || len(tried.Steps) != 2 || strings.Contains(string(body), pin) {
		t.Fatalf("the draft: %s", body)
	}
	f.call(f.operator, "POST", "/api/uptime/journeys/test", draft, 403)
	f.call(f.admin, "POST", "/api/uptime/journeys/test", map[string]any{"type": "http", "spec": map[string]any{"url": shop.URL}}, 400)
	away := map[string]any{"type": "journey", "spec": map[string]any{"journey": map[string]any{"steps": []any{map[string]any{"name": "Follow", "url": shop.URL + "/away"}}}}}
	if f.decode(f.call(f.admin, "POST", "/api/uptime/journeys/test", away, 200), &tried); tried.Up || !strings.Contains(tried.Message, "not among the hosts") {
		t.Fatalf("a redirect left the listed hosts: %+v", tried)
	}
	if n := count(); n != runs {
		t.Fatalf("a test stored runs: %d, then %d", runs, n)
	}

	// A picture is sealed, for people who may change the monitor, on
	// record, and gone when its time is up.
	picture := func(until time.Time) string {
		t.Helper()
		shot := platform.ID()
		if _, err := db.Exec(ctx, `INSERT INTO uptime_journey_runs(id,monitor_id,at,up,detail,screenshot,screenshot_until) VALUES($1,$2,now(),false,'{"steps":[]}',$3,$4)`,
			shot, id, f.app.Uptime.Vault.Seal("jpeg-bytes"), until); err != nil {
			t.Fatal(err)
		}
		return one + "/journey-runs/" + shot + "/screenshot"
	}
	shot := picture(time.Now().Add(time.Hour))
	f.call(f.viewer, "GET", shot, nil, 403)
	f.call(f.operator, "GET", shot, nil, 403)
	if b := f.call(f.admin, "GET", shot, nil, 200); string(b) != "jpeg-bytes" {
		t.Fatalf("picture %q", b)
	}
	f.call(f.admin, "GET", picture(time.Now().Add(-time.Hour)), nil, 404)
	for _, action := range []string{"uptime.journey.screenshot", "uptime.journey.test"} {
		var n int
		if err := db.QueryRow(ctx, `SELECT count(*) FROM audit WHERE action=$1`, action).Scan(&n); err != nil || n == 0 {
			t.Fatalf("%s is not on record: %d %v", action, n, err)
		}
	}
	var leaked int
	if err := db.QueryRow(ctx, `SELECT count(*) FROM audit a WHERE a::text LIKE '%'||$1||'%' OR a::text LIKE '%'||$2||'%'`, password, pin).Scan(&leaked); err != nil || leaked != 0 {
		t.Fatalf("the audit trail holds a secret: %d %v", leaked, err)
	}

	// The Credential is read for every run: without it the journey says so.
	f.call(f.admin, "DELETE", "/api/connection-resources/"+cred, nil, 200)
	if run := check().Runs[0]; run.Up && len(run.Steps) > 0 {
		t.Fatalf("ran without its Credential: %+v", run)
	}

	// A journey is a service level source and a status page component.
	f.call(f.admin, "POST", "/api/observe/slos", map[string]any{"name": "Checkout works", "sli": map[string]any{"type": "uptime", "ref": id}, "target": 0.99, "windowDays": 7}, 201)
	f.call(f.admin, "POST", "/api/uptime/pages", map[string]any{"title": "Acme status", "slug": "acme", "published": true,
		"groups": []map[string]any{{"name": "Shop", "monitors": []map[string]any{{"monitorId": id}}}}}, 200)
	res, err := http.Get(f.srv.URL + "/status/acme")
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	page, _ := io.ReadAll(res.Body)
	if !strings.Contains(string(page), "Checkout works") || strings.Contains(string(page), "127.0.0.1") {
		t.Fatalf("the status page: %s", page)
	}

	// In resource mode a viewer needs read on the monitor.
	var settings map[string]any
	f.decode(f.call(f.admin, "GET", "/api/iam/settings", nil, 200), &settings)
	settings["mode"] = "resources"
	f.call(f.admin, "PUT", "/api/iam/settings", settings, 200)
	f.call(f.viewer, "GET", one+"/journey-runs", nil, 403)
	f.call(f.viewer, "GET", one+"/journey-runs/"+run.ID, nil, 403)

	// Clearing the history takes the runs along.
	f.call(f.admin, "DELETE", one, nil, 200)
	if n := count(); n != 0 {
		t.Fatalf("%d runs outlived their monitor", n)
	}
}
