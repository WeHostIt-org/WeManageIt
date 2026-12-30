package observability

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"wemanageit/internal/platform"
	"wemanageit/internal/telemetry/promql"
)

const pubDash = "33333333-3333-3333-3333-333333333333"

// pubWorld stubs the dashboards and auth modules for public links.
type pubWorld struct {
	mu sync.Mutex
	// access is each user's level on the dashboard ("" for none).
	access map[string]string
	// active users; reach of each.
	active map[string]bool
	reach  map[string]platform.Reach
}

func (p *pubWorld) set(f func()) { p.mu.Lock(); f(); p.mu.Unlock() }

func pubDashboard(access string) json.RawMessage {
	d := map[string]any{
		"id": pubDash, "uid": "ops", "name": "Ops", "columns": 12, "access": access,
		"variables": []map[string]any{
			{"name": "inst", "type": "custom", "current": map[string]any{"value": "1111"},
				"options": []map[string]any{{"value": "1111"}, {"value": "2222"}, {"value": "9999"}}},
			{"name": "secret", "type": "textbox", "current": map[string]any{"value": "x"}},
		},
		"widgets": []map[string]any{
			{"id": "p1", "type": "obs.timeseries", "title": "Load", "config": map[string]any{
				"datasource": map[string]string{"uid": "wmi-metrics"},
				"targets":    []map[string]any{{"refId": "A", "expr": `node_load1`}},
				"options":    map[string]any{"legend": map[string]any{"showLegend": true}, "links": []map[string]string{{"url": "https://internal.example/"}}},
				"fieldConfig": map[string]any{"defaults": map[string]any{"unit": "short",
					"links": []map[string]string{{"url": "https://internal.example/"}}, "actions": []map[string]any{{"action": "run", "title": "Restart"}}}},
			}},
			{"id": "p2", "type": "obs.custom", "title": "Custom", "config": map[string]any{"code": "fetch('/x')",
				"targets": []map[string]any{{"refId": "A", "expr": "node_load1"}}}},
			{"id": "p3", "type": "obs.stat", "title": "Errors", "config": map[string]any{
				"targets": []map[string]any{{"refId": "A", "datasource": map[string]string{"uid": "wmi-logs"}, "expr": `count_over_time({app="kernel"}[5m])`}},
				"actions": []map[string]any{{"action": "run", "title": "Fix"}}}},
		},
		"layouts": map[string]any{"lg": []map[string]any{{"i": "p1", "x": 0, "y": 0, "w": 6, "h": 4}, {"i": "p2", "x": 6, "y": 0, "w": 6, "h": 4}, {"i": "p3", "x": 0, "y": 4, "w": 6, "h": 4}}},
	}
	b, _ := json.Marshal(d)
	return b
}

func publicSetup(t *testing.T) (*Module, *http.ServeMux, *http.ServeMux, *pubWorld) {
	t.Helper()
	m, db := testModule(t)
	seed(t, m, db)
	if _, err := db.Exec(context.Background(), `CREATE TABLE audit(id bigserial PRIMARY KEY, at timestamptz DEFAULT now(), actor text, actor_id text,
		action text, resource text, outcome text, category text, address text, details jsonb)`); err != nil {
		t.Fatal(err)
	}
	w := &pubWorld{
		access: map[string]string{adminUser.ID: "admin", viewerUser.ID: "admin", operatorUser.ID: "view"},
		active: map[string]bool{adminUser.ID: true, viewerUser.ID: true, operatorUser.ID: true},
		reach:  map[string]platform.Reach{adminUser.ID: func(string, string) bool { return true }, viewerUser.ID: onlyA, operatorUser.ID: onlyA},
	}
	users := map[string]platform.User{adminUser.ID: adminUser, viewerUser.ID: viewerUser, operatorUser.ID: operatorUser}
	m.Dashboard = func(_ context.Context, id, as string) (json.RawMessage, string, error) {
		w.mu.Lock()
		defer w.mu.Unlock()
		if id != pubDash || w.access[as] == "" {
			return nil, "", errors.New("not found")
		}
		return pubDashboard(w.access[as]), "Ops", nil
	}
	reachAt := func(_ context.Context, id, _ string) (platform.Reach, platform.User, error) {
		w.mu.Lock()
		defer w.mu.Unlock()
		if !w.active[id] {
			return nil, platform.User{}, errors.New("disabled")
		}
		return w.reach[id], users[id], nil
	}
	m.ReachAt = reachAt
	m.ReachOf = func(ctx context.Context, id string) (platform.Reach, platform.User, error) {
		return reachAt(ctx, id, "read")
	}
	setSharing(t, m, true)
	private, public := mux(m)
	return m, private, public, w
}

func setSharing(t *testing.T, m *Module, on bool) {
	t.Helper()
	s := m.Current()
	s.Sharing = &SharingSettings{PublicDashboards: on}
	if err := m.saveSettings(context.Background(), s, s.Version); err != nil {
		t.Fatal(err)
	}
}

func makeLink(t *testing.T, private http.Handler, u platform.User, reach platform.Reach, extra map[string]any) (string, string) {
	t.Helper()
	in := map[string]any{"dashboardId": pubDash, "acknowledgePublic": true, "maxRangeSeconds": 6 * 3600, "defaultRangeSeconds": 3600,
		"variables": map[string][]string{"inst": {"1111", "2222"}}}
	for k, v := range extra {
		in[k] = v
	}
	w := call(t, private, "POST", "/api/observe/public-dashboards", in, u, reach)
	if w.Code != 201 {
		t.Fatalf("create link: %d %s", w.Code, w.Body)
	}
	var out struct{ ID, Key string }
	_ = json.Unmarshal(w.Body.Bytes(), &out)
	return out.ID, out.Key
}

// visit calls a public route as an anonymous visitor from addr, or with
// the given cookie and signed-in user to show they change nothing.
func visit(h http.Handler, path, addr string, as *platform.User) *httptest.ResponseRecorder {
	r := httptest.NewRequest("GET", path, nil)
	r.RemoteAddr = addr + ":5555"
	if as != nil {
		r.Header.Set("Cookie", "wmi_session=admin-session")
		r.Header.Set("Authorization", "Bearer admin-token")
		ctx := platform.WithUser(r.Context(), *as)
		ctx = platform.WithReacher(ctx, func(*http.Request, string) platform.Reach { return func(string, string) bool { return true } })
		r = r.WithContext(ctx)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

func series(t *testing.T, w *httptest.ResponseRecorder, panel string) (int, string) {
	t.Helper()
	if w.Code != 200 {
		t.Fatalf("data: %d %s", w.Code, w.Body)
	}
	var d PublicData
	_ = json.Unmarshal(w.Body.Bytes(), &d)
	res := d.Panels[panel]["A"]
	n := 0
	for _, f := range res.Frames {
		if len(f.Fields) > 0 { // no data is one frame without fields
			n++
		}
	}
	return n, res.Error
}

func TestPublicDashboardOffByDefault(t *testing.T) {
	if DefaultSettings().sharing().PublicDashboards || DefaultSettings().sharing().Rendering {
		t.Fatal("public dashboards and rendering must be off by default")
	}
	m, private, public, _ := publicSetup(t)
	_, key := makeLink(t, private, adminUser, nil, nil)
	setSharing(t, m, false)
	if w := visit(public, "/public/api/dashboards/"+key, "10.0.0.1", nil); w.Code != 404 {
		t.Fatalf("setting off: %d", w.Code)
	}
	w := call(t, private, "POST", "/api/observe/public-dashboards", map[string]any{"dashboardId": pubDash, "acknowledgePublic": true}, adminUser, nil)
	if w.Code != 403 {
		t.Fatalf("create while off: %d", w.Code)
	}
}

func TestPublicDashboardCreateRules(t *testing.T) {
	m, private, _, _ := publicSetup(t)
	// Only the dashboard's administrators make links.
	w := call(t, private, "POST", "/api/observe/public-dashboards", map[string]any{"dashboardId": pubDash, "acknowledgePublic": true}, operatorUser, onlyA)
	if w.Code != 403 {
		t.Fatalf("view-level user made a link: %d", w.Code)
	}
	for _, bad := range []map[string]any{
		{"dashboardId": pubDash}, // not acknowledged
		{"dashboardId": pubDash, "acknowledgePublic": true, "maxRangeSeconds": 12345}, // range not offered
		{"dashboardId": pubDash, "acknowledgePublic": true, "refreshSeconds": 5},      // refresh faster than 30 s
		{"dashboardId": pubDash, "acknowledgePublic": true, "variables": map[string][]string{"nope": {"a"}}},
		{"dashboardId": pubDash, "acknowledgePublic": true, "expiresHours": 9000},
	} {
		if w := call(t, private, "POST", "/api/observe/public-dashboards", bad, adminUser, nil); w.Code != 400 {
			t.Fatalf("%v: %d %s", bad, w.Code, w.Body)
		}
	}
	// The request body is limited before it is read.
	big := map[string]any{"dashboardId": pubDash, "acknowledgePublic": true, "pad": strings.Repeat("x", publicBodyLimit+10)}
	if w := call(t, private, "POST", "/api/observe/public-dashboards", big, adminUser, nil); w.Code < 400 || w.Code == 201 {
		t.Fatalf("oversized body: %d", w.Code)
	}
	id, key := makeLink(t, private, adminUser, nil, nil)
	// The key is stored only as a digest.
	var stored []byte
	_ = m.DB.QueryRow(context.Background(), `SELECT key_digest FROM obs_public_dashboards WHERE id::text=$1`, id).Scan(&stored)
	if string(stored) == key || len(stored) != 32 {
		t.Fatalf("key not stored as a digest")
	}
	var n int
	_ = m.DB.QueryRow(context.Background(), `SELECT count(*) FROM audit WHERE action='observability.public_dashboard.create'`).Scan(&n)
	if n != 1 {
		t.Fatalf("create audited %d times", n)
	}
}

func TestPublicDashboardRevokeAndExpiry(t *testing.T) {
	m, private, public, _ := publicSetup(t)
	id, key := makeLink(t, private, adminUser, nil, nil)
	if w := visit(public, "/public/api/dashboards/"+key, "10.0.0.2", nil); w.Code != 200 {
		t.Fatalf("live link: %d %s", w.Code, w.Body)
	}
	if w := call(t, private, "POST", "/api/observe/public-dashboards/"+id+"/revoke", nil, adminUser, nil); w.Code != 200 {
		t.Fatalf("revoke: %d", w.Code)
	}
	for _, p := range []string{"/public/api/dashboards/" + key, "/public/api/dashboards/" + key + "/data"} {
		w := visit(public, p, "10.0.0.2", nil)
		if w.Code != 404 || strings.TrimSpace(w.Body.String()) != `{"error":"Not found"}` {
			t.Fatalf("revoked %s: %d %s", p, w.Code, w.Body)
		}
	}
	var n int
	_ = m.DB.QueryRow(context.Background(), `SELECT count(*) FROM audit WHERE action='observability.public_dashboard.revoke'`).Scan(&n)
	if n != 1 {
		t.Fatalf("revoke audited %d times", n)
	}
	id2, key2 := makeLink(t, private, adminUser, nil, map[string]any{"expiresHours": 1})
	_, _ = m.DB.Exec(context.Background(), `UPDATE obs_public_dashboards SET expires_at=now()-interval '1 second' WHERE id::text=$1`, id2)
	w := visit(public, "/public/api/dashboards/"+key2+"/data", "10.0.0.3", nil)
	if w.Code != 404 || strings.TrimSpace(w.Body.String()) != `{"error":"Not found"}` {
		t.Fatalf("expired: %d %s", w.Code, w.Body)
	}
	// A key that never existed reads the same.
	if w := visit(public, "/public/api/dashboards/nothing-here", "10.0.0.3", nil); w.Code != 404 || strings.TrimSpace(w.Body.String()) != `{"error":"Not found"}` {
		t.Fatalf("unknown key: %d %s", w.Code, w.Body)
	}
}

func TestPublicDashboardSanitized(t *testing.T) {
	m, private, public, _ := publicSetup(t)
	id, key := makeLink(t, private, adminUser, nil, nil)
	w := visit(public, "/public/api/dashboards/"+key, "10.0.0.4", nil)
	if w.Code != 200 {
		t.Fatalf("open: %d %s", w.Code, w.Body)
	}
	body := w.Body.String()
	for _, leak := range []string{"node_load1", "wmi-metrics", "targets", "datasource", "internal.example", `"actions"`, "Restart", "fetch(", "secret"} {
		if strings.Contains(body, leak) {
			t.Fatalf("public dashboard leaks %q: %s", leak, body)
		}
	}
	var d PublicDashboard
	_ = json.Unmarshal(w.Body.Bytes(), &d)
	hidden := map[string]bool{}
	for _, p := range d.Panels {
		hidden[p.ID] = p.Hidden != ""
	}
	if hidden["p1"] || !hidden["p2"] || hidden["p3"] {
		t.Fatalf("custom panel must be hidden, others drawn: %+v", hidden)
	}
	if len(d.Variables) != 1 || d.Variables[0].Name != "inst" || len(d.Variables[0].Values) != 2 {
		t.Fatalf("variables: %+v", d.Variables)
	}
	for _, r := range d.Ranges {
		if r > 6*3600 {
			t.Fatalf("range %d beyond the link's longest", r)
		}
	}
	// Opening counts a view; data requests do not.
	_ = visit(public, "/public/api/dashboards/"+key+"/data", "10.0.0.4", nil)
	var views int
	_ = m.DB.QueryRow(context.Background(), `SELECT views FROM obs_public_dashboards WHERE id::text=$1`, id).Scan(&views)
	if views != 1 {
		t.Fatalf("views = %d, want 1", views)
	}
}

func TestPublicDashboardVisitorChoices(t *testing.T) {
	_, private, public, _ := publicSetup(t)
	_, key := makeLink(t, private, adminUser, nil, nil)
	base := "/public/api/dashboards/" + key + "/data"
	for _, q := range []string{
		"?expr=up", "?query=node_load1", "?datasource=wmi-logs", "?from=0&to=now",
		"?range=86400",         // longer than the link allows
		"?range=1234",          // not an offered range
		"?var-inst=9999",       // a value the owner did not allow
		"?var-secret=anything", // a variable the owner did not open
		"?var-inst=1111&x=1",   // anything else
		"?var-inst=.%2A",       // a regular expression
	} {
		w := visit(public, base+q, "10.0.1.1", nil)
		if w.Code != 400 {
			t.Fatalf("%s: %d %s", q, w.Code, w.Body)
		}
	}
	if n, msg := series(t, visit(public, base+"?range=3600&var-inst=2222", "10.0.1.2", nil), "p1"); n != 2 || msg != "" {
		t.Fatalf("allowed choice: %d series %q", n, msg)
	}
	// The custom panel's query never runs.
	var d PublicData
	_ = json.Unmarshal(visit(public, base, "10.0.1.3", nil).Body.Bytes(), &d)
	if _, ok := d.Panels["p2"]; ok {
		t.Fatal("custom panel's query ran on a public page")
	}
}

func TestPublicDashboardScopeAndSharer(t *testing.T) {
	_, private, public, w := publicSetup(t)
	// The viewer reaches server A only; their link shows only A.
	_, key := makeLink(t, private, viewerUser, onlyA, nil)
	data := "/public/api/dashboards/" + key + "/data"
	if n, _ := series(t, visit(public, data, "10.0.2.1", nil), "p1"); n != 1 {
		t.Fatalf("viewer's link shows %d series, want 1 (server A)", n)
	}
	// Reaching more later does not widen the link: the reach is frozen.
	w.set(func() { w.reach[viewerUser.ID] = func(string, string) bool { return true } })
	if n, _ := series(t, visit(public, data+"?range=900", "10.0.2.2", nil), "p1"); n != 1 {
		t.Fatalf("after widening, link shows %d series, want 1", n)
	}
	// Reaching less narrows it.
	w.set(func() { w.reach[viewerUser.ID] = func(string, string) bool { return false } })
	if n, _ := series(t, visit(public, data+"?range=300", "10.0.2.3", nil), "p1"); n != 0 {
		t.Fatalf("after narrowing, link shows %d series, want 0", n)
	}
	// Losing the dashboard stops the link.
	w.set(func() { w.access[viewerUser.ID] = "" })
	if c := visit(public, "/public/api/dashboards/"+key, "10.0.2.4", nil).Code; c != 404 {
		t.Fatalf("sharer lost the dashboard: %d", c)
	}
	// So does being disabled.
	w.set(func() { w.access[viewerUser.ID] = "admin"; w.active[viewerUser.ID] = false })
	if c := visit(public, "/public/api/dashboards/"+key, "10.0.2.5", nil).Code; c != 404 {
		t.Fatalf("sharer disabled: %d", c)
	}
}

func TestPublicDashboardIgnoresSession(t *testing.T) {
	_, private, public, _ := publicSetup(t)
	_, key := makeLink(t, private, viewerUser, onlyA, nil)
	data := "/public/api/dashboards/" + key + "/data"
	anon, _ := series(t, visit(public, data, "10.0.3.1", nil), "p1")
	// An administrator's cookie, token and session give nothing more.
	admin, _ := series(t, visit(public, data+"?range=900", "10.0.3.2", &adminUser), "p1")
	if anon != 1 || admin != anon {
		t.Fatalf("anonymous %d series, with an admin session %d; want 1 and 1", anon, admin)
	}
	// Nor can a signed-in visitor ask for what the link does not offer.
	if c := visit(public, data+"?var-inst=9999", "10.0.3.3", &adminUser).Code; c != 400 {
		t.Fatalf("admin session widened the variables: %d", c)
	}
	// The scope logic: the intersection of the frozen and current scopes.
	got := intersectScope(promql.Scope{Environments: []string{envA, envB}, Tenants: []string{""}}, promql.Scope{All: true, Instance: true})
	if got.All || got.Instance || len(got.Environments) != 2 || len(got.Tenants) != 1 {
		t.Fatalf("intersect: %+v", got)
	}
}

func TestPublicDashboardRateLimits(t *testing.T) {
	_, private, public, _ := publicSetup(t)
	_, key := makeLink(t, private, adminUser, nil, nil)
	path := "/public/api/dashboards/" + key
	limited := false
	for i := 0; i < publicAddrPerMinute+5; i++ {
		if visit(public, path, "10.9.9.9", nil).Code == 429 {
			limited = true
			break
		}
	}
	if !limited {
		t.Fatal("one address was never limited")
	}
	// Per link: many addresses together hit the link's limit.
	limited = false
	for i := 0; i < publicLinkPerMinute+5; i++ {
		if visit(public, path, "10.8."+itoa(i/200)+"."+itoa(i%200), nil).Code == 429 {
			limited = true
			break
		}
	}
	if !limited {
		t.Fatal("the link was never limited")
	}
}

func itoa(i int) string { return strconv.Itoa(i) }

func TestPublicDashboardCache(t *testing.T) {
	m, private, public, _ := publicSetup(t)
	_, key := makeLink(t, private, adminUser, nil, nil)
	data := "/public/api/dashboards/" + key + "/data"
	first := visit(public, data, "10.0.4.1", nil).Body.String()
	// The answer is kept for the link's refresh window (at least 30 s), so
	// a visitor cannot make Core read faster than that: "to" stays put.
	time.Sleep(5 * time.Millisecond)
	second := visit(public, data, "10.0.4.2", nil).Body.String()
	if first != second {
		t.Fatal("data answer was not reused within the refresh window")
	}
	_ = m
}

func TestPublicPage(t *testing.T) {
	m, private, _, _ := publicSetup(t)
	_, key := makeLink(t, private, adminUser, nil, nil)
	dir := t.TempDir()
	file := filepath.Join(dir, "public-dashboard.html")
	_ = os.WriteFile(file, []byte("<!doctype html><title>Dashboard</title>"), 0o600)
	h := http.NewServeMux()
	h.HandleFunc("GET /public/dashboards/{key}", m.PublicPage(file))
	w := visit(h, "/public/dashboards/"+key, "10.0.5.1", nil)
	if w.Code != 200 {
		t.Fatalf("page: %d %s", w.Code, w.Body)
	}
	csp := w.Header().Get("Content-Security-Policy")
	for _, want := range []string{"default-src 'none'", "frame-src 'none'", "frame-ancestors 'none'", "script-src 'self'", "connect-src 'self'", "form-action 'none'"} {
		if !strings.Contains(csp, want) {
			t.Fatalf("policy lacks %q: %s", want, csp)
		}
	}
	if w.Header().Get("Cache-Control") != "no-store" || !strings.Contains(w.Header().Get("X-Robots-Tag"), "noindex") {
		t.Fatalf("headers: %v", w.Header())
	}
	if c := visit(h, "/public/dashboards/not-a-key", "10.0.5.2", nil).Code; c != 404 {
		t.Fatalf("unknown key page: %d", c)
	}
}
