package server

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"net/http"
	"net/http/cgi"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"wemanageit/internal/definitions"
	"wemanageit/internal/platform"
)

// testInstance is a Core with its own schema, for tests that need two.
type testInstance struct {
	app  *App
	srv  *httptest.Server
	db   *pgxpool.Pool
	call func(c *http.Client, method, p string, body any, want int, header ...string) []byte
	ctx  context.Context
}

// startLeader starts an App's background work, made with
// StartLeaderLater, once the test has set the fields that work reads (a
// race when it starts in New); App.Close and the test's end stop it.
func startLeader(t *testing.T, app *App) {
	t.Helper()
	ctx, stop := context.WithCancel(context.Background())
	app.stopLeader = stop
	t.Cleanup(stop)
	if err := app.StartLeader(ctx); err != nil {
		t.Fatal(err)
	}
}

func newInstance(t *testing.T, ctx context.Context, raw, deno, name string, seed byte) *testInstance {
	t.Helper()
	rootDB, err := platform.OpenDatabase(ctx, raw)
	if err != nil {
		t.Fatal(err)
	}
	schema := name + "_" + strings.ReplaceAll(platform.ID(), "-", "")
	if _, err = rootDB.Exec(ctx, "CREATE SCHEMA "+schema); err != nil {
		t.Fatal(err)
	}
	u, _ := url.Parse(raw)
	q := u.Query()
	q.Set("search_path", schema)
	u.RawQuery = q.Encode()
	db, err := platform.OpenDatabase(ctx, u.String())
	if err != nil {
		t.Fatal(err)
	}
	vault, _ := platform.NewVault(bytes.Repeat([]byte{seed}, 32))
	// The background work starts once the fields below are set: it reads
	// them (the firewall's responses read Actions.APIBase).
	app, err := NewWithOptions(db, vault, "setup", t.TempDir(), false, Options{StartLeaderLater: true})
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(app)
	app.Actions.APIBase, app.Actions.Deno, app.Actions.DenoDir = srv.URL, deno, t.TempDir()
	app.Jobs.PollInterval = 50 * time.Millisecond
	app.Delivery.PushDelay = 200 * time.Millisecond
	leaderCtx, stopLeader := context.WithCancel(context.Background())
	t.Cleanup(stopLeader)
	if err := app.StartLeader(leaderCtx); err != nil {
		t.Fatal(err)
	}
	workerCtx, stop := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- app.Jobs.Run(workerCtx) }()
	t.Cleanup(func() {
		stop()
		<-done
		srv.Close()
		db.Close()
		rootDB.Exec(context.Background(), "DROP SCHEMA "+schema+" CASCADE")
		rootDB.Close()
	})
	in := &testInstance{app: app, srv: srv, db: db, ctx: ctx}
	in.call = func(c *http.Client, method, p string, body any, want int, header ...string) []byte {
		t.Helper()
		b, _ := json.Marshal(body)
		req, _ := http.NewRequestWithContext(ctx, method, srv.URL+p, bytes.NewReader(b))
		req.Header.Set("X-WMI-Request", "1")
		req.Header.Set("Content-Type", "application/json")
		for i := 0; i+1 < len(header); i += 2 {
			req.Header.Set(header[i], header[i+1])
		}
		res, err := c.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		data, _ := io.ReadAll(res.Body)
		if res.StatusCode != want {
			t.Fatalf("%s %s: %d %s", method, p, res.StatusCode, data)
		}
		return data
	}
	return in
}

func (in *testInstance) login(t *testing.T, username string) *http.Client {
	jar, _ := cookiejar.New(nil)
	c := &http.Client{Jar: jar}
	in.call(c, "POST", "/api/auth/login", map[string]string{"username": username, "password": username + "-password"}, 200)
	return c
}

func idOf(b []byte) string {
	var v struct{ ID string }
	json.Unmarshal(b, &v)
	return v.ID
}

// TestDelivery covers versions and redeploys, variable history, workspace
// definitions, protection rules, CI tests, promotion with review and
// execution identity, forks, Git synchronization, run links and
// promotion to another instance.
func TestDelivery(t *testing.T) {
	raw, deno := os.Getenv("TEST_DATABASE_URL"), os.Getenv("DENO_BIN")
	git, gitErr := exec.LookPath("git")
	if raw == "" || deno == "" || gitErr != nil {
		t.Skip("TEST_DATABASE_URL, DENO_BIN and git required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Minute)
	defer cancel()
	core := newInstance(t, ctx, raw, deno, "delivery", 31)
	call, db := core.call, core.db
	jar, _ := cookiejar.New(nil)
	admin := &http.Client{Jar: jar}
	call(admin, "POST", "/api/auth/setup", map[string]string{"username": "dev", "password": "dev-password", "setupToken": "setup"}, 200)
	for _, name := range []string{"lead", "ops"} {
		call(admin, "POST", "/api/users", map[string]string{"username": name, "password": name + "-password", "role": "admin"}, 201)
	}
	lead := core.login(t, "lead")
	var users []struct{ ID, Username string }
	json.Unmarshal(call(admin, "GET", "/api/users", nil, 200), &users)
	userID := map[string]string{}
	for _, u := range users {
		userID[u.Username] = u.ID
	}
	workspace := func(name string) string {
		return idOf(call(admin, "POST", "/api/workspaces", map[string]any{"name": name}, 200))
	}
	dev, prod := workspace("Development"), workspace("Production")
	rules := func(c *http.Client, ws string, change func(map[string]any), want int) map[string]any {
		var r map[string]any
		json.Unmarshal(call(c, "GET", "/api/workspaces/"+ws+"/delivery", nil, 200), &r)
		change(r)
		delete(r, "promotesFrom")
		delete(r, "workspaceId")
		g := r["git"].(map[string]any)
		for _, k := range []string{"commit", "status", "error", "syncedAt", "webhook"} {
			delete(g, k)
		}
		json.Unmarshal(call(c, "PUT", "/api/workspaces/"+ws+"/delivery", r, want), &r)
		return r
	}
	action := func(c *http.Client, ws, name, script, message string) string {
		return idOf(call(c, "POST", "/api/actions", map[string]any{"workspaceId": ws, "name": name, "script": script, "message": message}, 200))
	}

	// --- Versions, diffs and redeploys ---
	greet := action(admin, dev, "greet", "export function main(name: string) { return 'hello ' + name; }\n", "First greeting")
	var act struct{ Version int }
	json.Unmarshal(call(admin, "GET", "/api/actions/"+greet, nil, 200), &act)
	call(admin, "PUT", "/api/actions/"+greet, map[string]any{"name": "greet", "script": "export function main(name: string) { return 'hi ' + name; }\n", "version": act.Version, "message": "Shorter"}, 200)
	type version struct {
		ID, Kind, Name, Message, Author string
		Number                          int
		Item                            *definitions.Item
		Value                           *string
		Secret                          bool
	}
	versions := func(q string) []version {
		var v []version
		json.Unmarshal(call(admin, "GET", "/api/item-versions?"+q, nil, 200), &v)
		return v
	}
	vs := versions("kind=action&id=" + greet)
	if len(vs) != 2 || vs[0].Number != 2 || vs[0].Message != "Shorter" || vs[1].Message != "First greeting" || vs[0].Author != "dev" {
		t.Fatalf("versions %+v", vs)
	}
	var diff struct{ Diff string }
	json.Unmarshal(call(admin, "GET", "/api/item-versions/"+vs[0].ID+"/diff", nil, 200), &diff)
	if !strings.Contains(diff.Diff, "- ") || !strings.Contains(diff.Diff, "hello") || !strings.Contains(diff.Diff, "+ ") || !strings.Contains(diff.Diff, "'hi '") {
		t.Fatalf("diff %s", diff.Diff)
	}
	call(admin, "POST", "/api/item-versions/"+vs[1].ID+"/redeploy", map[string]any{}, 200)
	vs = versions("kind=action&id=" + greet)
	if len(vs) != 3 || vs[0].Message != "Redeploy version 1" {
		t.Fatalf("after redeploy %+v", vs)
	}
	var full version
	json.Unmarshal(call(admin, "GET", "/api/item-versions/"+vs[0].ID, nil, 200), &full)
	if !strings.Contains(full.Item.Spec["script"].(string), "hello") {
		t.Fatalf("redeployed %+v", full.Item)
	}
	// An unchanged save keeps no version.
	json.Unmarshal(call(admin, "GET", "/api/actions/"+greet, nil, 200), &act)
	call(admin, "PUT", "/api/actions/"+greet, map[string]any{"name": "greet", "script": "export function main(name: string) { return 'hello ' + name; }\n", "version": act.Version}, 200)
	if len(versions("kind=action&id="+greet)) != 3 {
		t.Fatal("an unchanged save kept a version")
	}

	// Variable history: secret values are never shown.
	call(admin, "PUT", "/api/stack-values/REGION", map[string]any{"value": "eu-west-1"}, 200)
	call(admin, "PUT", "/api/stack-values/REGION", map[string]any{"value": "eu-central-1", "version": 1}, 200)
	call(admin, "PUT", "/api/stack-values/API_TOKEN", map[string]any{"value": "s3cret-1", "secret": true}, 200)
	call(admin, "PUT", "/api/stack-values/API_TOKEN", map[string]any{"value": "s3cret-2", "secret": true, "version": 1}, 200)
	vs = versions("kind=variable&id=REGION")
	var latest version
	if len(vs) == 2 {
		json.Unmarshal(call(admin, "GET", "/api/item-versions/"+vs[0].ID, nil, 200), &latest)
	}
	if len(vs) != 2 || latest.Value == nil || *latest.Value != "eu-central-1" {
		t.Fatalf("variable versions %+v", vs)
	}
	vs = versions("kind=variable&id=API_TOKEN")
	latest = version{}
	if len(vs) == 2 {
		json.Unmarshal(call(admin, "GET", "/api/item-versions/"+vs[0].ID, nil, 200), &latest)
	}
	if len(vs) != 2 || latest.Value != nil || !latest.Secret {
		t.Fatalf("secret versions %+v", vs)
	}
	body := string(call(admin, "GET", "/api/item-versions/"+vs[1].ID+"/diff?against=current", nil, 200))
	if strings.Contains(body, "s3cret") || !strings.Contains(body, "fingerprint") {
		t.Fatalf("secret diff %s", body)
	}
	// A hash without a key would tell a guessed value.
	plain := sha256.Sum256([]byte("true\x00s3cret-1"))
	var hashes int
	db.QueryRow(ctx, `SELECT count(*) FROM item_versions WHERE kind='variable' AND hash<>''`).Scan(&hashes)
	if hashes != 0 || strings.Contains(body, hex.EncodeToString(plain[:])[:12]) {
		t.Fatalf("%d kept hashes; %s", hashes, body)
	}
	call(admin, "POST", "/api/item-versions/"+vs[1].ID+"/redeploy", map[string]any{}, 200)
	var sealed string
	db.QueryRow(ctx, `SELECT value FROM stack_values WHERE name='API_TOKEN'`).Scan(&sealed)
	if v, _ := core.app.Delivery.Vault.Open(sealed); v != "s3cret-1" {
		t.Fatalf("restored secret %q", v)
	}

	// --- Definitions of a workspace ---
	rules(admin, dev, func(r map[string]any) { r["promotesTo"] = prod; r["pathPrefix"] = "dev" }, 200)
	flow := idOf(call(admin, "POST", "/api/flows", map[string]any{"workspaceId": dev, "name": "welcome", "definition": map[string]any{"value": map[string]any{"modules": []any{
		map[string]any{"id": "g", "value": map[string]any{"type": "script", "path": "greet", "input_transforms": map[string]any{"name": map[string]any{"type": "static", "value": "team"}}}}}}}}, 200))
	_ = flow
	call(admin, "POST", "/api/http-routes", map[string]any{"workspaceId": dev, "name": "hello", "method": "POST", "path": "/dev/hello", "flowId": flow, "auth": "none", "enabled": true}, 200)
	var files map[string]string
	json.Unmarshal(call(admin, "GET", "/api/workspaces/"+dev+"/definitions?format=files", nil, 200), &files)
	if !strings.Contains(files["actions/greet.yaml"], "scriptFile: greet.ts") || !strings.Contains(files["actions/greet.ts"], "hello") ||
		!strings.Contains(files["routes/hello.yaml"], "flow: welcome") || !strings.Contains(files["flows/welcome.yaml"], "path: greet") ||
		!strings.Contains(files["variables.yaml"], "API_TOKEN") || strings.Contains(files["variables.yaml"], "s3cret") {
		t.Fatalf("files %v", files)
	}
	// Bad definitions are refused with their problems.
	var problems struct{ Problems []definitions.Problem }
	json.Unmarshal(call(admin, "POST", "/api/workspaces/"+dev+"/definitions", map[string]any{"files": map[string]string{"flows/x.yaml": "name: x\nbogus: 1\n"}, "dryRun": true}, 400), &problems)
	if len(problems.Problems) == 0 || problems.Problems[0].Line != 2 {
		t.Fatalf("problems %+v", problems)
	}

	// --- Protection ---
	rules(admin, prod, func(r map[string]any) {
		r["protected"], r["requireApprovals"], r["requireCi"], r["bypassUsers"] = true, 1, true, []string{"ops"}
		r["restrictForks"], r["restrictPublicApps"], r["restrictPublicLinks"] = true, true, true
	}, 200)
	call(admin, "POST", "/api/actions", map[string]any{"workspaceId": prod, "name": "direct", "script": "export function main() { return 1; }\n"}, 403)
	rules(admin, prod, func(r map[string]any) { r["protected"] = false }, 403)
	ops := core.login(t, "ops")
	hotfix := action(ops, prod, "hotfix", "export function main() { return 1; }\n", "Emergency")
	var audits int
	db.QueryRow(ctx, `SELECT count(*) FROM audit WHERE action='delivery.protection.bypass' AND actor='ops'`).Scan(&audits)
	if audits == 0 {
		t.Fatal("the bypass was not audited")
	}
	call(admin, "POST", "/api/apps", map[string]any{"workspaceId": prod, "name": "open", "path": "open-app", "framework": "vanilla", "access": "anonymous", "files": map[string]string{"index.html": "x"}}, 403)
	call(admin, "POST", "/api/workspaces/"+prod+"/fork", map[string]any{"name": "Prod copy"}, 403)

	// --- CI: a test Action names what it tests ---
	test := action(admin, dev, "greet-test", "// wmi:test action/greet\nexport function main(kind: string, name: string, version: number) {\n  if (kind !== 'action') throw new Error('wrong item');\n  return name + ' v' + version + ' ok';\n}\n", "")
	_ = test
	json.Unmarshal(call(admin, "GET", "/api/actions/"+greet, nil, 200), &act)
	call(admin, "PUT", "/api/actions/"+greet, map[string]any{"name": "greet", "script": "export function main(name: string) { return 'hello, ' + name; }\n", "version": act.Version, "message": "Comma"}, 200)
	waitCI := func(ws, kind, name string) []map[string]any {
		t.Helper()
		var out []map[string]any
		for deadline := time.Now().Add(90 * time.Second); time.Now().Before(deadline); time.Sleep(300 * time.Millisecond) {
			json.Unmarshal(call(admin, "GET", "/api/ci-results?workspace="+ws+"&kind="+kind+"&name="+name, nil, 200), &out)
			if len(out) > 0 && out[0]["state"] != "pending" && out[0]["state"] != "running" {
				return out
			}
		}
		t.Fatalf("CI of %s did not finish: %v", name, out)
		return nil
	}
	if res := waitCI(dev, "action", "greet"); res[0]["state"] != "succeeded" || res[0]["action"] != "greet-test" {
		t.Fatalf("ci %v", res)
	}

	// --- Promotion with review, CI and execution identity ---
	type promotion struct {
		ID, Status string
		Items      []struct{ Kind, Name string }
		Changes    []struct {
			Kind, Name, Op, Diff string
			Notes                []string
		}
		Tests []struct{ Kind, Name, State string }
		Gates []string
		Drift []string
	}
	var p promotion
	json.Unmarshal(call(admin, "POST", "/api/promotions/preview", map[string]any{"sourceId": dev, "items": []map[string]string{{"kind": "route", "name": "hello"}}}, 200), &p)
	if len(p.Items) != 3 || p.Items[0].Kind != "action" || p.Items[2].Kind != "route" {
		t.Fatalf("the route should bring its flow and action: %+v", p.Items)
	}
	// A promotion runs as its requester or the target's configured identity
	// (whoever saved its delivery settings), never another administrator.
	call(admin, "POST", "/api/promotions", map[string]any{"sourceId": dev, "items": []map[string]string{{"kind": "route", "name": "hello"}},
		"message": "Ship hello", "runAs": userID["ops"]}, 403)
	json.Unmarshal(call(ops, "POST", "/api/promotions", map[string]any{"sourceId": dev, "items": []map[string]string{{"kind": "route", "name": "hello"}},
		"message": "Ship hello", "runAs": userID["ops"]}, 200), &p)
	if len(p.Gates) != 1 || !strings.Contains(p.Gates[0], "approval") {
		t.Fatalf("gates %v", p.Gates)
	}
	call(admin, "POST", "/api/promotions/"+p.ID+"/apply", map[string]any{}, 409)
	// Whoever wrote the promoted changes does not review them.
	call(admin, "POST", "/api/promotions/"+p.ID+"/review", map[string]any{"approve": true}, 403)
	call(ops, "POST", "/api/promotions/"+p.ID+"/review", map[string]any{"approve": true}, 403)
	json.Unmarshal(call(lead, "POST", "/api/promotions/"+p.ID+"/review", map[string]any{"approve": true, "comment": "LGTM"}, 200), &p)
	if len(p.Gates) != 0 {
		var rv string
		db.QueryRow(ctx, `SELECT reviews::text FROM promotions WHERE id::text=$1`, p.ID).Scan(&rv)
		t.Fatalf("still gated: %v %s", p.Gates, rv)
	}
	json.Unmarshal(call(admin, "POST", "/api/promotions/"+p.ID+"/apply", map[string]any{}, 200), &p)
	if p.Status != "applied" {
		var res string
		db.QueryRow(ctx, `SELECT jsonb_path_query_array(result,'$[*].error')::text FROM promotions WHERE id::text=$1`, p.ID).Scan(&res)
		t.Fatalf("promotion %s: %.2000s", p.Status, res)
	}
	var routeOwner, routePath string
	db.QueryRow(ctx, `SELECT u.username,r.path FROM http_routes r JOIN users u ON u.id=r.owner_id WHERE r.workspace_id::text=$1`, prod).Scan(&routeOwner, &routePath)
	if routeOwner != "ops" || routePath != "/hello" {
		t.Fatalf("promoted route owner %s path %s", routeOwner, routePath)
	}
	if vs := versions("workspace=" + prod + "&kind=route"); len(vs) != 1 || vs[0].Message != "Ship hello" {
		t.Fatalf("promoted versions %+v", vs)
	}
	// A failing test blocks the next promotion; a changed target is drift.
	json.Unmarshal(call(admin, "GET", "/api/actions/"+greet, nil, 200), &act)
	call(admin, "PUT", "/api/actions/"+greet, map[string]any{"name": "greet", "script": "export function main(name: string) { return 'hey ' + name; }\n", "version": act.Version}, 200)
	call(admin, "PUT", "/api/actions/"+test, map[string]any{"name": "greet-test", "script": "// wmi:test action/greet\nexport function main() { throw new Error('broken'); }\n", "version": 1}, 200)
	json.Unmarshal(call(admin, "GET", "/api/actions/"+greet, nil, 200), &act)
	call(admin, "PUT", "/api/actions/"+greet, map[string]any{"name": "greet", "script": "export function main(name: string) { return 'hey there ' + name; }\n", "version": act.Version}, 200)
	if res := waitCI(dev, "action", "greet"); res[0]["state"] != "failed" {
		t.Fatalf("ci %v", res)
	}
	json.Unmarshal(call(admin, "POST", "/api/promotions", map[string]any{"sourceId": dev, "items": []map[string]string{{"kind": "action", "name": "greet"}}}, 200), &p)
	call(lead, "POST", "/api/promotions/"+p.ID+"/review", map[string]any{"approve": true}, 200)
	json.Unmarshal(call(admin, "GET", "/api/promotions/"+p.ID, nil, 200), &p)
	if len(p.Gates) != 1 || !strings.Contains(p.Gates[0], "failed") {
		t.Fatalf("gates %v", p.Gates)
	}
	var prodGreet struct {
		ID      string
		Version int
	}
	db.QueryRow(ctx, `SELECT id::text,version FROM actions WHERE workspace_id::text=$1 AND name='greet'`, prod).Scan(&prodGreet.ID, &prodGreet.Version)
	call(ops, "PUT", "/api/actions/"+prodGreet.ID, map[string]any{"name": "greet", "script": "export function main() { return 'patched'; }\n", "version": prodGreet.Version}, 200)
	json.Unmarshal(call(admin, "GET", "/api/promotions/"+p.ID, nil, 200), &p)
	if len(p.Drift) != 1 {
		t.Fatalf("drift %v", p.Drift)
	}
	call(ops, "POST", "/api/promotions/"+p.ID+"/apply", map[string]any{}, 409)
	json.Unmarshal(call(admin, "POST", "/api/promotions/"+p.ID+"/refresh", map[string]any{}, 200), &p)
	// Bypass users skip approvals and tests, never drift.
	json.Unmarshal(call(ops, "POST", "/api/promotions/"+p.ID+"/apply", map[string]any{}, 200), &p)
	if p.Status != "applied" {
		t.Fatalf("bypass apply %+v", p)
	}
	_ = hotfix

	// --- Run links ---
	var run struct{ ID string }
	json.Unmarshal(call(admin, "GET", "/api/actions/"+greet, nil, 200), &act)
	json.Unmarshal(call(admin, "POST", "/api/actions/"+greet+"/run", map[string]any{"version": act.Version, "arguments": map[string]any{"name": "link"}}, 202), &run)
	var link struct{ URL string }
	json.Unmarshal(call(admin, "POST", "/api/jobs/"+run.ID+"/links", map[string]any{"hours": 1}, 200), &link)
	tok := link.URL[strings.LastIndex(link.URL, "/")+1:]
	var shared struct{ State, Label string }
	for deadline := time.Now().Add(time.Minute); time.Now().Before(deadline) && shared.State != "succeeded"; time.Sleep(200 * time.Millisecond) {
		json.Unmarshal(call(http.DefaultClient, "GET", "/run-links/"+tok, nil, 200), &shared)
	}
	if shared.State != "succeeded" {
		t.Fatalf("shared run %+v", shared)
	}
	call(admin, "DELETE", "/api/jobs/"+run.ID+"/links", nil, 200)
	call(http.DefaultClient, "GET", "/run-links/"+tok, nil, 404)
	var prodRun struct{ ID string }
	json.Unmarshal(call(ops, "POST", "/api/actions/"+hotfix+"/run", map[string]any{"version": 1, "arguments": map[string]any{}}, 202), &prodRun)
	call(admin, "POST", "/api/jobs/"+prodRun.ID+"/links", map[string]any{}, 403)
	call(ops, "POST", "/api/jobs/"+prodRun.ID+"/links", map[string]any{}, 200)

	// --- Forks ---
	var forked struct {
		ID      string
		Changes []map[string]any
	}
	json.Unmarshal(call(admin, "POST", "/api/workspaces/"+dev+"/fork", map[string]any{"name": "Feature X"}, 200), &forked)
	var forkRoute struct {
		Path    string
		Enabled bool
	}
	db.QueryRow(ctx, `SELECT path,enabled FROM http_routes WHERE workspace_id::text=$1`, forked.ID).Scan(&forkRoute.Path, &forkRoute.Enabled)
	if forkRoute.Path != "/feature-x/hello" || forkRoute.Enabled {
		t.Fatalf("fork route %+v", forkRoute)
	}
	var forkGreet string
	db.QueryRow(ctx, `SELECT id::text FROM actions WHERE workspace_id::text=$1 AND name='greet'`, forked.ID).Scan(&forkGreet)
	call(admin, "PUT", "/api/actions/"+forkGreet, map[string]any{"name": "greet", "script": "export function main(name: string) { return 'fork ' + name; }\n", "version": 1}, 200)
	action(admin, dev, "parent-only", "export function main() { return 2; }\n", "")
	json.Unmarshal(call(admin, "GET", "/api/actions/"+greet, nil, 200), &act)
	var status struct {
		ParentName string
		Changes    []struct {
			Kind, Name, Fork, Parent string
			Conflict                 bool
		}
	}
	json.Unmarshal(call(admin, "GET", "/api/workspaces/"+forked.ID+"/fork", nil, 200), &status)
	byName := map[string]string{}
	for _, c := range status.Changes {
		byName[c.Name] = c.Fork + "|" + c.Parent
	}
	if status.ParentName != "Development" || byName["greet"] != "changed|" || byName["parent-only"] != "|added" {
		t.Fatalf("fork status %+v", status)
	}
	call(admin, "POST", "/api/workspaces/"+forked.ID+"/fork/update", map[string]any{}, 200)
	var n int
	db.QueryRow(ctx, `SELECT count(*) FROM actions WHERE workspace_id::text=$1 AND name='parent-only'`, forked.ID).Scan(&n)
	if n != 1 {
		t.Fatal("the fork did not get the parent's new action")
	}
	// Both change greet: a conflict, kept for the person to resolve.
	json.Unmarshal(call(admin, "GET", "/api/actions/"+greet, nil, 200), &act)
	call(admin, "PUT", "/api/actions/"+greet, map[string]any{"name": "greet", "script": "export function main(name: string) { return 'parent ' + name; }\n", "version": act.Version}, 200)
	json.Unmarshal(call(admin, "GET", "/api/workspaces/"+forked.ID+"/fork", nil, 200), &status)
	conflict := false
	for _, c := range status.Changes {
		conflict = conflict || (c.Name == "greet" && c.Conflict)
	}
	if !conflict {
		t.Fatalf("no conflict: %+v", status.Changes)
	}
	// The fork's work goes back by promotion, paired with its parent.
	json.Unmarshal(call(admin, "POST", "/api/promotions/preview", map[string]any{"sourceId": forked.ID, "items": []map[string]string{{"kind": "action", "name": "greet"}}}, 200), &p)
	if len(p.Changes) != 1 || !strings.Contains(p.Changes[0].Diff, "fork") {
		t.Fatalf("fork promotion %+v", p.Changes)
	}

	// --- Git: deployments are committed, commits are deployed ---
	root := t.TempDir()
	bare := filepath.Join(root, "defs.git")
	gitRun := func(dir string, args ...string) string {
		t.Helper()
		cmd := exec.Command(git, args...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL="+filepath.Join(root, "empty"))
		b, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v %s", args, err, b)
		}
		return strings.TrimSpace(string(b))
	}
	gitRun(root, "init", "--bare", "-b", "main", bare)
	gitRun(bare, "config", "http.receivepack", "true")
	handler := &cgi.Handler{Path: git, Args: []string{"http-backend"}, Dir: root, Env: []string{"GIT_PROJECT_ROOT=" + root, "GIT_HTTP_EXPORT_ALL=1", "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=" + filepath.Join(root, "empty")}}
	gitSrv := httptest.NewTLSServer(handler)
	defer gitSrv.Close()
	ca := string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: gitSrv.TLS.Certificates[0].Certificate[0]}))
	account := idOf(call(admin, "POST", "/api/git/accounts", map[string]any{"name": "local", "address": gitSrv.URL, "username": "", "ca": ca}, 200))
	repo := idOf(call(admin, "POST", "/api/git/repositories", map[string]any{"name": "defs", "url": gitSrv.URL + "/defs.git", "provider": "generic", "accountId": account, "branch": "main"}, 200))
	staging := workspace("Staging")
	rules(admin, staging, func(r map[string]any) {
		g := r["git"].(map[string]any)
		g["repositoryId"], g["path"], g["push"], g["pull"], g["prune"] = repo, "automation", true, true, true
	}, 200)
	action(admin, staging, "report", "export function main() { return 'v1'; }\n", "Add report")
	clone := filepath.Join(root, "clone")
	var log string
	for deadline := time.Now().Add(30 * time.Second); time.Now().Before(deadline); time.Sleep(300 * time.Millisecond) {
		if out, err := exec.Command(git, "--git-dir", bare, "log", "-1", "--format=%s").CombinedOutput(); err == nil {
			log = strings.TrimSpace(string(out))
			break
		}
	}
	if log != "action report v1: Add report" {
		t.Fatalf("commit %q", log)
	}
	gitRun(root, "clone", "-q", bare, clone)
	if b, _ := os.ReadFile(filepath.Join(clone, "automation", "actions", "report.ts")); !strings.Contains(string(b), "v1") {
		t.Fatalf("committed script %s", b)
	}
	// An edit in Git, and a new flow, arrive through the webhook.
	os.WriteFile(filepath.Join(clone, "automation", "actions", "report.ts"), []byte("export function main() { return 'v2 from git'; }\n"), 0600)
	os.WriteFile(filepath.Join(clone, "automation", "flows", "nightly.yaml"), nil, 0600)
	os.MkdirAll(filepath.Join(clone, "automation", "flows"), 0700)
	os.WriteFile(filepath.Join(clone, "automation", "flows", "nightly.yaml"), []byte("name: nightly\ndefinition:\n  value:\n    modules:\n      - id: r\n        value:\n          type: script\n          path: report\n"), 0600)
	gitRun(clone, "add", ".")
	gitRun(clone, "-c", "user.name=git", "-c", "user.email=g@x", "commit", "-q", "-m", "From the editor")
	gitRun(clone, "push", "-q", "origin", "main")
	var st map[string]any
	json.Unmarshal(call(admin, "GET", "/api/workspaces/"+staging+"/delivery", nil, 200), &st)
	hook := st["git"].(map[string]any)["webhook"].(string)
	hook = srvPath(core.srv.URL, hook)
	call(http.DefaultClient, "POST", hook, map[string]any{}, 202)
	call(http.DefaultClient, "POST", strings.Replace(hook, "secret=", "secret=x", 1), map[string]any{}, 404)
	var script string
	for deadline := time.Now().Add(30 * time.Second); time.Now().Before(deadline) && !strings.Contains(script, "v2"); time.Sleep(300 * time.Millisecond) {
		var a struct{ Script string }
		var id string
		db.QueryRow(ctx, `SELECT id::text FROM actions WHERE workspace_id::text=$1 AND name='report'`, staging).Scan(&id)
		json.Unmarshal(call(admin, "GET", "/api/actions/"+id, nil, 200), &a)
		script = a.Script
	}
	if !strings.Contains(script, "v2 from git") {
		t.Fatalf("pulled script %q", script)
	}
	db.QueryRow(ctx, `SELECT count(*) FROM flows WHERE workspace_id::text=$1 AND name='nightly'`, staging).Scan(&n)
	if n != 1 {
		t.Fatal("the flow from Git was not deployed")
	}
	if vs := versions("workspace=" + staging + "&kind=action"); len(vs) != 2 || !strings.HasPrefix(vs[0].Message, "Git ") {
		t.Fatalf("git versions %+v", vs)
	}
	// Pulled changes are not committed back.
	time.Sleep(time.Second)
	if c := gitRun(clone, "ls-remote", "origin", "main"); !strings.HasPrefix(c, gitRun(clone, "rev-parse", "HEAD")) {
		t.Fatalf("Core committed back a pull: %s", c)
	}

	// --- Promotion to another instance ---
	remote := newInstance(t, ctx, raw, deno, "delivery_remote", 32)
	rjar, _ := cookiejar.New(nil)
	radmin := &http.Client{Jar: rjar}
	remote.call(radmin, "POST", "/api/auth/setup", map[string]string{"username": "remote", "password": "remote-password", "setupToken": "setup"}, 200)
	var key struct{ Key string }
	json.Unmarshal(remote.call(radmin, "POST", "/api/me/api-keys", map[string]any{"name": "promotion", "role": "admin", "days": 1}, 201), &key)
	rws := idOf(remote.call(radmin, "POST", "/api/workspaces", map[string]any{"name": "Edge"}, 200))
	call(admin, "POST", "/api/remote-instances", map[string]any{"name": "edge", "url": remote.srv.URL, "token": "wmi_wrong" + strings.Repeat("x", 38)}, 400)
	rid := idOf(call(admin, "POST", "/api/remote-instances", map[string]any{"name": "edge", "url": remote.srv.URL, "token": key.Key, "requireApprovals": 0}, 200))
	json.Unmarshal(call(admin, "POST", "/api/promotions", map[string]any{"sourceId": staging, "remoteId": rid, "remoteWorkspace": rws,
		"items": []map[string]string{{"kind": "flow", "name": "nightly"}}}, 200), &p)
	if len(p.Items) != 2 {
		t.Fatalf("remote items %+v", p.Items)
	}
	json.Unmarshal(call(admin, "POST", "/api/promotions/"+p.ID+"/apply", map[string]any{}, 200), &p)
	if p.Status != "applied" {
		var res string
		db.QueryRow(ctx, `SELECT jsonb_path_query_array(result,'$[*].error')::text FROM promotions WHERE id::text=$1`, p.ID).Scan(&res)
		t.Fatalf("remote promotion %s: %s", p.Status, res)
	}
	remote.db.QueryRow(ctx, `SELECT count(*) FROM flows WHERE workspace_id::text=$1 AND name='nightly'`, rws).Scan(&n)
	if n != 1 {
		t.Fatal("the flow did not reach the remote instance")
	}
	if vs := (func() []version {
		var v []version
		json.Unmarshal(remote.call(radmin, "GET", "/api/item-versions?workspace="+rws, nil, 200), &v)
		return v
	})(); len(vs) != 2 {
		t.Fatalf("remote versions %+v", vs)
	}
	fmt.Fprint(io.Discard, users)
}

// srvPath turns a URL Core built from its public address into one on the
// test server.
func srvPath(base, full string) string {
	u, _ := url.Parse(full)
	return strings.TrimPrefix(base+u.RequestURI(), base)
}
