package server

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"wemanageit/internal/modules/apps"
	"wemanageit/internal/platform"
	"wemanageit/internal/probe"
)

// TestVisualApps builds a drag-and-drop app that runs a script and a Flow,
// uses it as a member, makes it what the workspace opens with, and draws
// and sends a report of it, with a real browser when there is one.
func TestVisualApps(t *testing.T) {
	deno := os.Getenv("DENO_BIN")
	if deno == "" {
		t.Skip("DENO_BIN required")
	}
	f := newAppsFixture(t, deno)
	call := f.call
	decode := func(raw []byte, v any) {
		t.Helper()
		if err := json.Unmarshal(raw, v); err != nil {
			t.Fatalf("%s: %v", raw, err)
		}
	}
	type row struct {
		ID      string `json:"id"`
		Version int    `json:"version"`
		Role    string `json:"role"`
	}
	var spaces []row
	decode(call(f.admin, "GET", "/api/workspaces", nil, 200), &spaces)
	ws := spaces[0].ID
	var script, flow row
	decode(call(f.admin, "POST", "/api/actions", map[string]any{"workspaceId": ws, "name": "Get Orders",
		"script": "export function main(status = \"\") { return [{id:1,status:\"Open\"},{id:2,status:\"Shipped\"}].filter((o) => !status || o.status === status); }"}, 201), &script)
	decode(call(f.admin, "POST", "/api/flows", map[string]any{"workspaceId": ws, "name": "Greet",
		"definition": map[string]any{"value": map[string]any{"modules": []any{map[string]any{"id": "a", "value": map[string]any{"type": "rawscript", "language": "deno",
			"content": "export function main(x) { return \"Hello \" + x; }", "input_transforms": map[string]any{"x": map[string]any{"type": "javascript", "expr": "flow_input.name"}}}}}},
			"schema": map[string]any{"type": "object", "properties": map[string]any{"name": map[string]any{"type": "string"}}}}}, 201), &flow)

	var app struct {
		ID, Path string
		Version  int
		Files    map[string]string
	}
	decode(call(f.admin, "POST", "/api/apps", map[string]any{"workspaceId": ws, "name": "Orders", "path": "orders", "framework": "visual"}, 201), &app)
	if app.Files["page.json"] == "" || app.Files["package.json"] != "" {
		t.Fatalf("a drag-and-drop app starts from page.json alone: %v", app.Files)
	}
	save := func(def string, want int) []byte {
		t.Helper()
		files := map[string]string{"page.json": def, "app.css": app.Files["app.css"]}
		raw := call(f.admin, "PUT", "/api/apps/"+app.ID, map[string]any{"name": "Orders", "path": "orders", "files": files, "access": "members", "runAs": "publisher",
			"settings": map[string]any{}, "tables": []any{}, "version": app.Version}, want)
		if want == 200 {
			decode(raw, &app)
		}
		return raw
	}
	save(`{"version":1,"components":[{"id":"a","type":"text","x":0,"y":0,"w":6,"h":1},{"id":"a","type":"text","x":0,"y":2,"w":6,"h":1}],"queries":[],"state":{}}`, 400)
	def := `{"version":1,"state":{},"components":[{"id":"title","type":"text","x":0,"y":0,"w":6,"h":1,"props":{"text":{"expr":"greet.result"}}},
{"id":"orders","type":"table","x":0,"y":1,"w":8,"h":8,"props":{"rows":{"expr":"getOrders.result"}}}],
"queries":[{"id":"getOrders","kind":"script","target":"` + script.ID + `","args":{"status":{"expr":"url.query.status"}},"onLoad":true},
{"id":"greet","kind":"flow","target":"` + flow.ID + `","args":{"name":{"expr":"user.username"}},"onLoad":true}]}`
	save(def, 200)

	build := func(path string, body any, fails string) {
		t.Helper()
		res, raw := f.send(f.admin, "POST", path, body)
		if res.StatusCode >= 300 {
			t.Fatalf("%s: %d %s", path, res.StatusCode, raw)
		}
		id := res.Header.Get("X-WMI-Build")
		for deadline := time.Now().Add(time.Minute); time.Now().Before(deadline); time.Sleep(100 * time.Millisecond) {
			var list []struct{ ID, State, Error string }
			decode(call(f.admin, "GET", "/api/apps/"+app.ID+"/builds", nil, 200), &list)
			for _, b := range list {
				if b.ID != id || b.State == "building" {
					continue
				}
				if (b.State == "failed") != (fails != "") || !strings.Contains(b.Error, fails) {
					t.Fatalf("the build: %s %s", b.State, b.Error)
				}
				return
			}
		}
		t.Fatal("the build did not finish")
	}
	// A query that names a script of nowhere does not build.
	bad := strings.Replace(def, script.ID, platform.ID(), 1)
	build("/api/apps/"+app.ID+"/preview", map[string]any{"files": map[string]string{"page.json": bad}}, "query getOrders")
	type result struct {
		Result json.RawMessage
		Error  string
	}
	// The editor runs what it shows, saved or not.
	var tried result
	decode(call(f.admin, "POST", "/api/apps/"+app.ID+"/query", map[string]any{"kind": "script", "target": script.ID, "args": map[string]any{"status": "Open"}}, 200), &tried)
	if string(tried.Result) != `[{"id":1,"status":"Open"}]` {
		t.Fatalf("trying a query: %s", tried.Result)
	}
	call(f.admin, "POST", "/api/apps/"+app.ID+"/query", map[string]any{"kind": "script", "target": flow.ID}, 404)
	call(f.admin, "POST", "/api/apps/"+app.ID+"/query", map[string]any{"kind": "sql", "target": script.ID}, 404)

	build("/api/apps/"+app.ID+"/deploy", map[string]any{"version": app.Version}, "")

	// A member runs the app's queries, by name only, as its publisher.
	member := f.member("visual-member", ws, "viewer")
	stranger := f.person("visual-stranger")
	var out result
	decode(call(member, "POST", "/app-api/orders/queries/getOrders", map[string]any{"args": map[string]any{"status": "Shipped"}}, 200), &out)
	if string(out.Result) != `[{"id":2,"status":"Shipped"}]` {
		t.Fatalf("a member's query: %s", out.Result)
	}
	decode(call(member, "POST", "/app-api/orders/queries/greet", map[string]any{"args": map[string]any{"name": "Ada"}}, 200), &out)
	if string(out.Result) != `"Hello Ada"` {
		t.Fatalf("a member's Flow: %s %s", out.Result, out.Error)
	}
	call(member, "POST", "/app-api/orders/queries/other", map[string]any{}, 404)
	call(member, "POST", "/api/apps/"+app.ID+"/query", map[string]any{"kind": "script", "target": script.ID}, 403)
	call(stranger, "POST", "/app-api/orders/queries/getOrders", map[string]any{}, 404)

	// The app the workspace opens with: one, for its members.
	if raw := call(member, "GET", "/api/apps/default?workspace="+ws, nil, 200); strings.TrimSpace(string(raw)) != "null" {
		t.Fatalf("no default yet: %s", raw)
	}
	call(member, "PUT", "/api/apps/"+app.ID+"/default", map[string]bool{"default": true}, 403)
	call(f.admin, "PUT", "/api/apps/"+app.ID+"/default", map[string]bool{"default": true}, 200)
	var second struct{ ID string }
	decode(call(f.admin, "POST", "/api/apps", map[string]any{"workspaceId": ws, "name": "Stock", "path": "stock", "framework": "visual"}, 201), &second)
	call(f.admin, "PUT", "/api/apps/"+second.ID+"/default", map[string]bool{"default": true}, 200)
	call(f.admin, "PUT", "/api/apps/"+app.ID+"/default", map[string]bool{"default": true}, 200)
	var start apps.DefaultApp
	decode(call(member, "GET", "/api/apps/default?workspace="+ws, nil, 200), &start)
	if start.Path != "orders" || !start.Deployed {
		t.Fatalf("the default app: %+v", start)
	}
	call(stranger, "GET", "/api/apps/default?workspace="+ws, nil, 404)

	// A report goes to a webhook, drawn as whoever saved it.
	type sent struct{ body []byte }
	hook := make(chan sent, 4)
	receiver := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		hook <- sent{b}
	}))
	defer receiver.Close()
	var alerter row
	decode(call(f.admin, "POST", "/api/alerters", map[string]any{"name": "Shop", "kind": "webhook", "enabled": true, "minLevel": "info", "destination": map[string]any{"url": receiver.URL}}, 201), &alerter)
	reports := "/api/apps/" + app.ID + "/reports"
	input := map[string]any{"name": "Morning orders", "format": "png", "width": 900, "query": "status=Open", "schedule": "0 7 * * *", "timezone": "America/Toronto", "recipients": []string{alerter.ID}, "enabled": true}
	with := func(k string, v any) map[string]any {
		next := map[string]any{}
		for a, b := range input {
			next[a] = b
		}
		next[k] = v
		return next
	}
	call(f.admin, "POST", reports, with("format", "gif"), 400)
	call(f.admin, "POST", reports, with("schedule", "often"), 400)
	call(f.admin, "POST", reports, with("recipients", []string{platform.ID()}), 400)
	call(member, "POST", reports, input, 403)
	call(stranger, "GET", reports, nil, 403)
	var report apps.Report
	decode(call(f.admin, "POST", reports, input, 200), &report)
	if report.NextRun == nil || report.RunAs == "" {
		t.Fatalf("a report's next time: %+v", report)
	}
	call(f.admin, "PUT", reports+"/"+report.ID, with("version", 7), 409)
	call(member, "POST", reports+"/"+report.ID+"/send", nil, 403)
	browser := startBrowser(t)
	f.app.Apps.Draw = func(ctx context.Context, d apps.Drawing) ([]byte, error) {
		// The page is only for the browser that has the drawing's credential.
		if res, _ := http.Get(f.url + d.Path); res.StatusCode != 404 {
			t.Errorf("the report's page without its credential: %d", res.StatusCode)
		}
		if browser == "" {
			t.Log("no browser here: the page is read, not drawn")
			req, _ := http.NewRequestWithContext(ctx, "GET", f.url+d.Path, nil)
			req.Header.Set(d.Header, d.HeaderValue)
			res, err := http.DefaultClient.Do(req)
			if err != nil {
				return nil, err
			}
			defer res.Body.Close()
			raw, _ := io.ReadAll(res.Body)
			if !strings.Contains(string(raw), "status") {
				t.Errorf("the report's page: %s", raw)
			}
			return []byte("\x89PNG"), nil
		}
		data, err := probe.Render(ctx, &probe.Env{}, probe.RenderOptions{Browser: browser, PageURL: f.url + d.Path, CoreOrigin: f.url, Header: d.Header, HeaderValue: d.HeaderValue,
			Format: d.Format, Width: d.Width, Height: d.Height, MaxBytes: 5 << 20, ReadyExpression: d.Ready, HeightExpression: d.HeightWhenSet})
		if out := os.Getenv("WMI_TEST_OUT"); out != "" {
			_ = os.WriteFile(out+"/report."+d.Format, data, 0o644)
		}
		return data, err
	}
	call(f.admin, "POST", reports+"/"+report.ID+"/send", nil, 200)
	if err := f.app.Alerts.Deliver(f.ctx); err != nil {
		t.Fatal(err)
	}
	select {
	case s := <-hook:
		if !strings.Contains(string(s.body), "Morning orders") {
			t.Fatalf("the report as sent: %.400s", s.body)
		}
	case <-time.After(20 * time.Second):
		t.Fatal("the report was not sent")
	}
	files := make(chan string, 8)
	f.app.Apps.Send = func(_ context.Context, r apps.ReportFile) error {
		files <- r.FileName
		if r.FileName != "Morning-orders."+map[bool]string{true: "pdf", false: "png"}[browser != ""] || (browser != "" && !bytes.HasPrefix(r.Data, []byte("%PDF"))) {
			t.Errorf("the file: %s %.10q", r.FileName, r.Data)
		}
		return nil
	}
	if browser != "" {
		pdf := with("format", "pdf")
		pdf["version"] = report.Version
		decode(call(f.admin, "PUT", reports+"/"+report.ID, pdf, 200), &report)
	}
	// It goes out by itself when it is due, and only once.
	if _, err := f.db.Exec(f.ctx, `UPDATE app_reports SET next_run=now()-interval '1 minute'`); err != nil {
		t.Fatal(err)
	}
	select {
	case <-files:
	case <-time.After(50 * time.Second):
		t.Fatal("a due report was not sent")
	}
	f.app.Apps.Due(f.ctx)
	if len(files) != 0 {
		t.Fatal("a report was sent twice")
	}
	var list []apps.Report
	decode(call(f.admin, "GET", reports, nil, 200), &list)
	if len(list) != 1 || list[0].LastError != "" || list[0].LastRun == nil || !list[0].NextRun.After(time.Now()) {
		t.Fatalf("a report after it was sent: %+v", list)
	}
	call(f.admin, "DELETE", reports+"/"+report.ID, nil, 200)
}

// startBrowser starts a headless Chrome and gives its DevTools address, or
// nothing where there is none.
func startBrowser(t *testing.T) string {
	t.Helper()
	path := os.Getenv("WMI_BROWSER_EXECUTABLE")
	for _, name := range []string{"google-chrome", "chromium", "chromium-browser"} {
		if path == "" {
			path, _ = exec.LookPath(name)
		}
	}
	if path == "" {
		return ""
	}
	cmd := exec.Command(path, "--headless=new", "--no-sandbox", "--disable-gpu", "--remote-debugging-port=0", "--user-data-dir="+t.TempDir(), "about:blank")
	stderr, err := cmd.StderrPipe()
	if err != nil || cmd.Start() != nil {
		return ""
	}
	t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait() })
	found := make(chan string, 1)
	go func() {
		lines := bufio.NewScanner(stderr)
		for lines.Scan() {
			if _, at, ok := strings.Cut(lines.Text(), "DevTools listening on "); ok {
				found <- strings.TrimSpace(at)
			}
		}
	}()
	select {
	case at := <-found:
		return at
	case <-time.After(20 * time.Second):
		return ""
	}
}

// appsFixture is Core with Deno, its jobs running, an administrator and
// workspace members.
type appsFixture struct {
	t     *testing.T
	ctx   context.Context
	app   *App
	db    *pgxpool.Pool
	url   string
	admin *http.Client
}

func newAppsFixture(t *testing.T, deno string) *appsFixture {
	t.Helper()
	raw := os.Getenv("TEST_DATABASE_URL")
	if raw == "" {
		t.Skip("TEST_DATABASE_URL required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	t.Cleanup(cancel)
	root, err := platform.OpenDatabase(ctx, raw)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(root.Close)
	schema := "visual_test_" + strings.ReplaceAll(platform.ID(), "-", "")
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
	vault, _ := platform.NewVault(bytes.Repeat([]byte{19}, 32))
	app, err := NewWithOptions(db, vault, "setup", t.TempDir(), false, Options{StartLeaderLater: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { app.Close() })
	srv := httptest.NewServer(app)
	t.Cleanup(srv.Close)
	app.Actions.APIBase, app.Actions.Deno, app.Actions.DenoDir = srv.URL, deno, t.TempDir()
	app.Jobs.PollInterval = 50 * time.Millisecond
	startLeader(t, app)
	run, stop := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- app.Jobs.Run(run) }()
	t.Cleanup(func() { stop(); <-done })
	f := &appsFixture{t: t, ctx: ctx, app: app, db: db, url: srv.URL}
	f.admin = f.client()
	f.call(f.admin, "POST", "/api/auth/setup", map[string]string{"username": "visual-admin", "password": "visual-admin-password", "setupToken": "setup"}, 200)
	return f
}

func (f *appsFixture) client() *http.Client {
	jar, _ := cookiejar.New(nil)
	return &http.Client{Jar: jar}
}

func (f *appsFixture) send(c *http.Client, method, path string, body any) (*http.Response, []byte) {
	f.t.Helper()
	var reader io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		reader = bytes.NewReader(b)
	}
	req, _ := http.NewRequestWithContext(f.ctx, method, f.url+path, reader)
	req.Header.Set("X-WMI-Request", "1")
	req.Header.Set("Content-Type", "application/json")
	res, err := c.Do(req)
	if err != nil {
		f.t.Fatal(err)
	}
	defer res.Body.Close()
	data, _ := io.ReadAll(res.Body)
	return res, data
}

func (f *appsFixture) call(c *http.Client, method, path string, body any, want int) []byte {
	f.t.Helper()
	res, data := f.send(c, method, path, body)
	if res.StatusCode != want && (want >= 300 || res.StatusCode/100 != 2) {
		f.t.Fatalf("%s %s: %d %s", method, path, res.StatusCode, data)
	}
	return data
}

// person is someone with an account and no workspace.
func (f *appsFixture) person(name string) *http.Client {
	f.t.Helper()
	f.call(f.admin, "POST", "/api/users", map[string]string{"username": name, "password": name + "-password", "role": "operator"}, 201)
	c := f.client()
	f.call(c, "POST", "/api/auth/login", map[string]string{"username": name, "password": name + "-password"}, 200)
	return c
}

// member is someone in a workspace.
func (f *appsFixture) member(name, workspace, role string) *http.Client {
	f.t.Helper()
	c := f.person(name)
	f.call(f.admin, "POST", "/api/workspaces/"+workspace+"/invitations", map[string]string{"username": name, "role": role}, 201)
	var invites []struct{ ID string }
	_ = json.Unmarshal(f.call(c, "GET", "/api/invitations", nil, 200), &invites)
	if len(invites) != 1 {
		f.t.Fatalf("%s has %d invitations", name, len(invites))
	}
	f.call(c, "POST", "/api/invitations/"+invites[0].ID+"/accept", nil, 200)
	return c
}
