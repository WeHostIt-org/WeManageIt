package plugins

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"testing/fstest"

	"wemanageit/internal/platform"
	"wemanageit/internal/pluginkit"
)

func TestPathMatches(t *testing.T) {
	for _, c := range []struct {
		pattern, path string
		want          bool
	}{
		{"/api/environments", "/api/environments", true},
		{"/api/environments/{id}", "/api/environments/abc", true},
		{"/api/environments/{id}", "/api/environments/", false},
		{"/api/environments/{id}", "/api/environments/abc/host", false},
		{"/api/environments", "/api/environments/abc", false},
		{"/api/files/{path...}", "/api/files/a/b/c", true},
	} {
		if got := pathMatches(c.pattern, c.path); got != c.want {
			t.Errorf("%s vs %s: %v", c.pattern, c.path, got)
		}
	}
}

type fakeRelay struct {
	mu    sync.Mutex
	calls []string
}

func (f *fakeRelay) Relay(_ context.Context, id, method, target string, header http.Header, body []byte) (*http.Response, error) {
	f.mu.Lock()
	f.calls = append(f.calls, id+" "+method+" "+target+" "+header.Get("X-Key")+" "+string(body))
	f.mu.Unlock()
	return &http.Response{StatusCode: 207, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(`{"from":"` + id + `"}`))}, nil
}

func coreBundle(t *testing.T, operations, handler string) *pluginkit.Bundle {
	t.Helper()
	manifest := `{"id":"dev.example.core","name":"Core","version":"1.0.0","publisher":"Example","summary":"Reaches Core","category":"other","license":"MIT","api":2,
	 "connection":{"fields":[{"id":"url","label":"Address","type":"url","required":true},{"id":"server","label":"Server","type":"agent"}]},
	 "egress":["{url} via {server}"],
	 "permissions":{"operations":[` + operations + `]},
	 "handlers":{"run":{"file":"main.ts","export":"run","mode":"read"}}}`
	b, err := pluginkit.Load(fstest.MapFS{"plugin.json": {Data: []byte(manifest)}, "main.ts": {Data: []byte(handler)}})
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// TestCoreAccess covers plugins reaching WeManageIt: declared operations
// only, as the calling administrator, and hosts relayed through an agent.
func TestCoreAccess(t *testing.T) {
	m, db := testModule(t)
	ctx := context.Background()
	agentEnv, dockerEnv := platform.ID(), platform.ID()
	if _, err := db.Exec(ctx, `INSERT INTO users(id,username,role,password_hash) VALUES($1,'admin','admin','')`, admin.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(ctx, `INSERT INTO environments(id,name,endpoint) VALUES($1,'edge','agent://agent-1'),($2,'local','tcp://127.0.0.1:2375')`, agentEnv, dockerEnv); err != nil {
		t.Fatal(err)
	}
	m.Operations = func() []Operation {
		return []Operation{
			{Name: "listEnvironments", Method: "GET", Path: "/api/environments", Title: "List environments", Access: "viewer"},
			{Name: "createEnvironment", Method: "POST", Path: "/api/environments", Title: "Add an environment", Access: "admin"},
			{Name: "listPlugins", Method: "GET", Path: "/api/plugins", Title: "List plugins", Access: "admin"},
		}
	}
	relay := &fakeRelay{}
	m.Agents = relay
	// A stand-in Core: plugin tokens are checked as protectAPI does.
	var seen []string
	var seenMu sync.Mutex
	core := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		token := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
		u, status, message := m.VerifyToken(r, token)
		if status != 0 {
			platform.Error(w, status, message)
			return
		}
		seenMu.Lock()
		seen = append(seen, u.Username+" "+r.Method+" "+r.URL.RequestURI())
		seenMu.Unlock()
		r = r.WithContext(platform.WithUser(r.Context(), u))
		if r.URL.Path == relayPath {
			m.relayCall(w, r)
			return
		}
		platform.JSON(w, 200, []map[string]string{{"name": "edge"}})
	}))
	defer core.Close()
	m.APIBase = func() string { return core.URL }

	// Operations this WeManageIt does not offer plugins are refused at install.
	for _, ops := range []string{`"listPlugins"`, `"noSuchThing"`} {
		packed, _ := coreBundle(t, ops, "export const run = () => 1;").Pack()
		w := serve(t, m.upload, "POST", "/", packed, nil)
		var up Upload
		json.Unmarshal(w.Body.Bytes(), &up)
		if len(up.Operations) != 1 || up.Operations[0].Access != "unavailable" {
			t.Fatalf("%s: review must flag it: %s", ops, w.Body)
		}
		in := InstallInput{Source: up.Source, ID: up.Manifest.ID, Version: up.Manifest.Version, Digest: up.Digest}
		if w := serve(t, m.install, "POST", "/", in, nil); w.Code != 409 {
			t.Fatalf("%s: install must be refused: %d %s", ops, w.Code, w.Body)
		}
	}

	b := coreBundle(t, `"listEnvironments"`, `export const run = async (args, ctx) => {
  const envs = await ctx.wmi.listEnvironments({ tag: "edge" });
  const res = await fetch(ctx.connection.url + "/status", { method: "POST", headers: { "X-Key": "k1" }, body: "ping" });
  return { envs, status: res.status, relayed: await res.json(), undeclared: typeof ctx.wmi.createEnvironment };
};`)
	p := installBundle(t, m, b)
	if len(p.Operations) != 1 || p.Operations[0].Title != "List environments" {
		t.Fatalf("installed operations: %+v", p.Operations)
	}
	values := map[string]string{"url": "https://mail.internal", "server": dockerEnv}
	if w := serve(t, m.saveConnection, "PUT", "/", ConnectionInput{Values: values, Revision: p.Revision}, map[string]string{"id": p.ID}); w.Code != 400 || !strings.Contains(w.Body.String(), "not managed by an agent") {
		t.Fatalf("a server without an agent: %d %s", w.Code, w.Body)
	}
	values["server"] = agentEnv
	if w := serve(t, m.saveConnection, "PUT", "/", ConnectionInput{Values: values, Revision: p.Revision}, map[string]string{"id": p.ID}); w.Code != 200 {
		t.Fatalf("connection: %d %s", w.Code, w.Body)
	}

	// The token allows declared operations and the relay, and ends with its call.
	g, err := m.grantCall(platform.WithUser(ctx, admin), p.ID, b.Manifest, values)
	if err != nil {
		t.Fatal(err)
	}
	token := g.Core["token"].(string)
	check := func(method, path string) int {
		r := httptest.NewRequest(method, path, nil)
		_, status, _ := m.VerifyToken(r, token)
		return status
	}
	if check("GET", "/api/environments") != 0 || check("POST", relayPath) != 0 || check("POST", "/api/environments") != 403 || check("GET", "/api/plugins") != 403 {
		t.Fatal("the token must allow only declared operations and the relay")
	}
	if len(g.Direct) != 0 || g.Host == "" {
		t.Fatalf("a relayed host must not be reachable directly: %+v", g)
	}
	g.revoke()
	if check("GET", "/api/environments") != 401 {
		t.Fatal("a revoked token must stop working")
	}
	if _, err := m.grantCall(ctx, p.ID, b.Manifest, values); err == nil {
		t.Fatal("without an administrator, a plugin that acts in WeManageIt must not run")
	}

	// The handler, end to end in Deno.
	path := deno(t)
	m.Deno = func() string { return path }
	res, err := m.Run(platform.WithUser(ctx, admin), p.ID, "run", nil)
	if err != nil || res.Error != "" {
		t.Fatalf("run: %+v %v", res, err)
	}
	var out map[string]any
	json.Unmarshal(res.Result, &out)
	if out["status"] != float64(207) || out["undeclared"] != "undefined" || !strings.Contains(string(res.Result), `"from":"agent-1"`) || !strings.Contains(string(res.Result), `"name":"edge"`) {
		t.Fatalf("result: %s", res.Result)
	}
	if len(relay.calls) != 1 || relay.calls[0] != "agent-1 POST https://mail.internal/status k1 ping" {
		t.Fatalf("relayed: %v", relay.calls)
	}
	if len(seen) != 2 || seen[0] != "admin GET /api/environments?tag=edge" {
		t.Fatalf("core saw: %v", seen)
	}
	var left int
	db.QueryRow(ctx, `SELECT count(*) FROM plugin_tokens`).Scan(&left)
	if left != 0 {
		t.Fatalf("tokens must be revoked after the call: %d", left)
	}
}
