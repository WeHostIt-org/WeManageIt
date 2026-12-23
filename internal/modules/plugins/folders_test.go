package plugins

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"testing/fstest"

	"wemanageit/internal/hostinfo"
	"wemanageit/internal/platform"
	"wemanageit/internal/pluginkit"
)

// memoryFiles stands in for a server's files.
type memoryFiles struct {
	files  map[string]string
	writes []string
	err    error
}

func (f *memoryFiles) PluginList(_ context.Context, server, dir string) ([]hostinfo.Entry, error) {
	out := []hostinfo.Entry{}
	for k := range f.files {
		if name, ok := strings.CutPrefix(k, server+":"+dir+"/"); ok {
			out = append(out, hostinfo.Entry{Name: name, Type: "file"})
		}
	}
	return out, nil
}

func (f *memoryFiles) PluginRead(_ context.Context, server, path string) ([]byte, string, error) {
	c, ok := f.files[server+":"+path]
	if !ok {
		return nil, "", &hostinfo.Error{Status: 404, Message: "Path not found"}
	}
	return []byte(c), strings.Repeat("a", 64), nil
}

func (f *memoryFiles) PluginWrite(_ context.Context, server, path string, content []byte, expect, mode, backup string) error {
	if f.err != nil {
		return f.err
	}
	f.files[server+":"+path] = string(content)
	f.writes = append(f.writes, server+":"+path+" "+mode+" "+backup)
	return nil
}

func foldersBundle(t *testing.T) *pluginkit.Bundle {
	t.Helper()
	b, err := pluginkit.Load(fstest.MapFS{"main.ts": {Data: []byte(`export async function list(a: any) { return { url: a.url ?? "" } }
export async function apply() { return {} }`)},
		"plugin.json": {Data: []byte(`{"id":"dev.example.proxy","name":"Proxy","version":"1.0.0","publisher":"Example","summary":"Folders","category":"other","license":"MIT","api":20,
 "host":["files"],"rights":[{"id":"write","label":"Change","description":"Change the proxy."}],
 "connection":{"fields":[{"id":"server","label":"Server","type":"agent","guards":["apply"]},{"id":"folder","label":"Folder","type":"text","guards":["apply"]},{"id":"allow","label":"Allow Changes","type":"boolean"}],
  "folders":[{"id":"dynamic","label":"Folder","server":"server","path":"folder","extensions":[".yml"],"write":"write","prefix":"wemanageit"}]},
 "egress":[],
 "handlers":{"list":{"file":"main.ts","export":"list","mode":"read"},"apply":{"file":"main.ts","export":"apply","mode":"write","label":"Apply","right":"write","enabledBy":"allow","change":true}},
 "page":{"title":"Proxy","tabs":[{"id":"main","label":"Main","sections":[{"type":"facts","source":"list","items":[{"key":"a","label":"A"}]}]}]},
 "contributes":{"tools":[{"id":"explain","label":"Explain","description":"Says which route answers.","handler":"list","inputs":[{"id":"url","label":"Address","type":"text","required":true}]}]}}`)}})
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// TestFolderFilesHost: ctx.files works on the folder an administrator
// typed, for administrators and background work; a write needs a guarded
// action, the folder's right and the plugin's own file names, and Core
// records it with digests and never the content.
func TestFolderFilesHost(t *testing.T) {
	m, db := testModule(t)
	ctx := context.Background()
	if _, err := db.Exec(ctx, `ALTER TABLE audit ADD COLUMN IF NOT EXISTS actor_id text, ADD COLUMN IF NOT EXISTS category text, ADD COLUMN IF NOT EXISTS address text, ADD COLUMN IF NOT EXISTS details jsonb`); err != nil {
		t.Fatal(err)
	}
	p := installBundle(t, m, foldersBundle(t))
	raw, _ := json.Marshal(map[string]string{"server": "s1", "folder": "/srv/proxy/dynamic", "allow": "true"})
	if _, err := db.Exec(ctx, `UPDATE plugins SET connection=$2 WHERE id=$1`, p.ID, m.Vault.Seal(string(raw))); err != nil {
		t.Fatal(err)
	}
	fs := &memoryFiles{files: map[string]string{"s1:/srv/proxy/dynamic/people.yml": "http: {}", "s1:/srv/proxy/dynamic/notes.txt": "x", "s1:/srv/proxy/dynamic/wemanageit.yml": "# ours"}}
	m.Host.Files = fs
	holds := true
	m.Host.HoldsRight = func(_ context.Context, user, right string) bool {
		return holds && user == "u1" && right == "plugin:dev.example.proxy:write"
	}
	call := func(inv invocation, fn string, args ...any) (any, error) {
		if inv.Plugin == nil {
			inv.Plugin = &p.Manifest
		}
		c := hostCall{Fn: fn}
		for _, a := range args {
			b, _ := json.Marshal(a)
			c.Args = append(c.Args, b)
		}
		return m.serveHost(ctx, inv, c, nil)
	}
	boss := invocation{Mode: "write", Holds: true, Guarded: true, Caller: &Caller{ID: "u1", Username: "alex", Role: "admin"}}

	list, err := call(boss, "files.list", "dynamic")
	if err != nil || len(list.([]FolderFile)) != 2 {
		t.Fatalf("list: %v %v", list, err)
	}
	got, err := call(invocation{Background: "schedule", Mode: "read"}, "files.read", "dynamic", "people.yml")
	if err != nil || got.(map[string]any)["content"] != "http: {}" {
		t.Fatalf("background read: %v %v", got, err)
	}
	if got, err = call(boss, "files.read", "dynamic", "gone.yml"); err != nil || got != nil {
		t.Fatalf("a missing file is null: %v %v", got, err)
	}
	if _, err = call(boss, "files.write", "dynamic", "wemanageit.yml", "token: s3cret", map[string]any{"expect": strings.Repeat("a", 64), "backup": true}); err != nil {
		t.Fatal(err)
	}
	if len(fs.writes) != 1 || fs.writes[0] != "s1:/srv/proxy/dynamic/wemanageit.yml 0640 /srv/proxy/dynamic/wemanageit.yml.wmi-backup" {
		t.Fatalf("writes %v", fs.writes)
	}
	audited := func() (string, string, string) {
		var actor, outcome, all string
		if err := db.QueryRow(ctx, `SELECT actor,outcome,row_to_json(a)::text FROM audit a WHERE action='plugin.dev.example.proxy.files.write' ORDER BY id DESC LIMIT 1`).Scan(&actor, &outcome, &all); err != nil {
			t.Fatal(err)
		}
		return actor, outcome, all
	}
	if actor, outcome, all := audited(); actor != "alex" || outcome != "success" || strings.Contains(all, "s3cret") || !strings.Contains(all, "/srv/proxy/dynamic/wemanageit.yml") {
		t.Fatalf("audit: %s %s %s", actor, outcome, all)
	}
	fs.err = errors.New("disk full")
	if _, err = call(boss, "files.write", "dynamic", "wemanageit.yml", "x"); err == nil {
		t.Fatal("a failed write succeeded")
	}
	if _, outcome, _ := audited(); !strings.HasPrefix(outcome, "failure: disk full") {
		t.Fatalf("a failed write is recorded: %s", outcome)
	}
	fs.err = nil

	old := p.Manifest
	old.API = 17
	noHost := p.Manifest
	noHost.Host = nil
	with := func(edit func(*invocation)) invocation { i := boss; edit(&i); return i }
	for name, c := range map[string]struct {
		inv  invocation
		fn   string
		args []any
	}{
		"older api":         {with(func(i *invocation) { i.Plugin = &old }), "files.list", []any{"dynamic"}},
		"no host":           {with(func(i *invocation) { i.Plugin = &noHost }), "files.list", []any{"dynamic"}},
		"unknown folder":    {boss, "files.list", []any{"other"}},
		"operator":          {with(func(i *invocation) { i.Caller = &Caller{ID: "u1", Role: "operator"} }), "files.read", []any{"dynamic", "people.yml"}},
		"scope":             {with(func(i *invocation) { i.Scope = &Scope{} }), "files.read", []any{"dynamic", "people.yml"}},
		"workspace":         {with(func(i *invocation) { i.Owner = "w1" }), "files.read", []any{"dynamic", "people.yml"}},
		"nobody":            {invocation{Nobody: true, ForCore: true}, "files.read", []any{"dynamic", "people.yml"}},
		"plain background":  {invocation{}, "files.read", []any{"dynamic", "people.yml"}},
		"login":             {invocation{Login: true, ForCore: true}, "files.read", []any{"dynamic", "people.yml"}},
		"tool":              {with(func(i *invocation) { i.Tool, i.Mode = true, "read" }), "files.read", []any{"dynamic", "people.yml"}},
		"tool list":         {with(func(i *invocation) { i.Tool, i.Mode = true, "read" }), "files.list", []any{"dynamic"}},
		"traversal":         {boss, "files.read", []any{"dynamic", "../../../etc/shadow.yml"}},
		"not ours":          {boss, "files.write", []any{"dynamic", "people.yml", "x"}},
		"unguarded":         {with(func(i *invocation) { i.Holds = false }), "files.write", []any{"dynamic", "wemanageit-b.yml", "x"}},
		"read handler":      {with(func(i *invocation) { i.Mode = "read" }), "files.write", []any{"dynamic", "wemanageit-b.yml", "x"}},
		"background write":  {invocation{Background: "schedule", Mode: "write", Holds: true}, "files.write", []any{"dynamic", "wemanageit-b.yml", "x"}},
		"no content":        {boss, "files.write", []any{"dynamic", "wemanageit-b.yml"}},
		"bad expect":        {boss, "files.write", []any{"dynamic", "wemanageit-b.yml", "x", map[string]any{"expect": "x"}}},
		"executable":        {boss, "files.write", []any{"dynamic", "wemanageit-b.yml", "x", map[string]any{"mode": "0755"}}},
		"someone else's id": {with(func(i *invocation) { i.Caller = &Caller{ID: "u2", Role: "admin"} }), "files.write", []any{"dynamic", "wemanageit-b.yml", "x"}},
	} {
		if out, err := call(c.inv, c.fn, c.args...); err == nil {
			t.Errorf("%s: allowed, %v", name, out)
		}
	}
	if len(fs.writes) != 1 {
		t.Fatalf("a refused write wrote: %v", fs.writes)
	}
	// A path no plugin may have is refused when saved.
	if _, err := m.checkConnectionValues(ctx, &p, map[string]string{"folder": "/etc/ssh"}, nil, "", false); err == nil {
		t.Error("saved a system folder")
	}
}

// TestPluginTools: tools are listed and run for administrators, with only
// their declared inputs.
func TestPluginTools(t *testing.T) {
	m, _ := testModule(t)
	m.Deno = func() string { return deno(t) }
	p := installBundle(t, m, foldersBundle(t))
	w := serve(t, m.listTools, "GET", "/api/plugins/tools", nil, nil)
	var list []PluginTool
	if err := json.Unmarshal(w.Body.Bytes(), &list); err != nil || len(list) != 1 || list[0].ID != "explain" || list[0].Plugin != p.ID {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	run := func(tool string, args map[string]any) (int, string) {
		w := serve(t, m.runTool, "POST", "/api/plugins/"+p.ID+"/tools/"+tool, ToolInput{Args: args}, map[string]string{"id": p.ID, "tool": tool})
		return w.Code, w.Body.String()
	}
	if code, body := run("explain", map[string]any{"url": "https://app.example.com"}); code != 200 || !strings.Contains(body, "https://app.example.com") {
		t.Fatalf("%d %s", code, body)
	}
	if code, _ := run("explain", map[string]any{"url": "x", "extra": "y"}); code != 400 {
		t.Errorf("an undeclared input: %d", code)
	}
	if code, _ := run("apply", nil); code != 404 {
		t.Errorf("a handler that is not a tool: %d", code)
	}
}

// TestToolsOnlyRead: a tool's requests go through Core, which sends GET and
// HEAD only, also when the plugin asks the relay itself; the same handler on
// the plugin's page is not held to that.
func TestToolsOnlyRead(t *testing.T) {
	m, db := testModule(t)
	path := deno(t)
	m.Deno = func() string { return path }
	if _, err := db.Exec(context.Background(), `INSERT INTO users(id,username,role,password_hash) VALUES($1,'admin','admin','')`, admin.ID); err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	got := []string{}
	service := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		got = append(got, r.Method+" "+r.URL.Path)
		mu.Unlock()
		w.Write([]byte("pong"))
	}))
	defer service.Close()
	core := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u, status, message := m.VerifyToken(r, strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer "))
		if status != 0 {
			platform.Error(w, status, message)
			return
		}
		m.relayCall(w, r.WithContext(platform.WithUser(r.Context(), u)))
	}))
	defer core.Close()
	m.APIBase = func() string { return core.URL }
	b, err := pluginkit.Load(fstest.MapFS{"main.ts": {Data: []byte(`export async function ask(a: any, ctx: any) {
  if (a.method === "big") return { said: "x".repeat(2 << 20) };
  if (a.method === "token") return { said: "key " + a.key };
  if (a.method === "fail") throw new Error("refused " + a.key);
  const headers: Record<string, string> = a.override ? { "X-HTTP-Method-Override": "DELETE" } : {};
  try { const r = await fetch(ctx.connection.url + "/" + a.method + (a.query ?? ""), { method: a.method, headers }); return { said: r.status + " " + await r.text() } }
  catch (e) { return { refused: String((e as Error).message) } }
}`)}, "plugin.json": {Data: []byte(`{"id":"dev.example.ask","name":"Ask","version":"1.0.0","publisher":"Example","summary":"Asks","category":"other","license":"MIT","api":20,
 "connection":{"fields":[{"id":"url","label":"Address","type":"url","required":true}]},"egress":["{url}"],
 "handlers":{"ask":{"file":"main.ts","export":"ask","mode":"read"}},
 "page":{"title":"Ask","tabs":[{"id":"main","label":"Main","sections":[{"type":"facts","source":"ask","items":[{"key":"said","label":"Said"}]}]}]},
 "contributes":{"tools":[{"id":"ask","label":"Ask","description":"Asks the service.","handler":"ask","inputs":[{"id":"method","label":"Method","type":"text"},{"id":"override","label":"Override","type":"boolean"},{"id":"query","label":"Query","type":"text"},{"id":"key","label":"Key","type":"text"}]}]}}`)}})
	if err != nil {
		t.Fatal(err)
	}
	p := installBundle(t, m, b)
	if w := serve(t, m.saveConnection, "PUT", "/", ConnectionInput{Values: map[string]string{"url": service.URL}, Revision: p.Revision}, map[string]string{"id": p.ID}); w.Code != 200 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	tool := func(args map[string]any) string {
		return serve(t, m.runTool, "POST", "/api/plugins/"+p.ID+"/tools/ask", ToolInput{Args: args}, map[string]string{"id": p.ID, "tool": "ask"}).Body.String()
	}
	if out := tool(map[string]any{"method": "GET"}); !strings.Contains(out, "200 pong") {
		t.Fatalf("a read: %s", out)
	}
	for _, args := range []map[string]any{{"method": "POST"}, {"method": "PUT"}, {"method": "DELETE"}, {"method": "GET", "override": true}, {"method": "GET", "query": "?page=2&_method=DELETE"},
		{"method": "GET", "query": "?%5FMETHOD[]=PUT"}, {"method": "GET", "query": "?X-HTTP-Method-Override=DELETE"}, {"method": "GET", "query": "?a=1;_method=PUT"}} {
		if out := tool(args); !strings.Contains(out, "only reads") {
			t.Errorf("%v: %s", args, out)
		}
	}
	if out := tool(map[string]any{"method": "big"}); !strings.Contains(out, "more than 1 MiB") {
		t.Errorf("a large answer: %.200s", out)
	}
	key := "ghp_" + strings.Repeat("a1B2", 9)
	for method, says := range map[string]string{"token": "key ", "fail": "refused "} {
		if out := tool(map[string]any{"method": method, "key": key}); strings.Contains(out, key) || !strings.Contains(out, says) {
			t.Errorf("%s: a secret is not masked: %s", method, out)
		}
	}
	// The runs any Core counted in the last minute hold here too, from the
	// first of them and not from the turn of the minute.
	if _, err := db.Exec(context.Background(), `DELETE FROM plugin_tool_runs; INSERT INTO plugin_tool_runs(user_id,at) SELECT '`+admin.ID+`',now()-interval '50 seconds' FROM generate_series(1,59)`); err != nil {
		t.Fatal(err)
	}
	if ok, err := m.allowTool(context.Background(), admin.ID); err != nil || !ok {
		t.Fatalf("the 60th run: %v %v", ok, err)
	}
	if ok, err := m.allowTool(context.Background(), "someone else"); err != nil || !ok {
		t.Fatalf("another person's run: %v %v", ok, err)
	}
	if out := tool(map[string]any{"method": "GET"}); !strings.Contains(out, "60 tool runs") {
		t.Errorf("past the limit: %s", out)
	}
	if len(got) != 1 || got[0] != "GET /GET" {
		t.Fatalf("the service got %v", got)
	}
	if _, err := db.Exec(context.Background(), `UPDATE plugin_tool_runs SET at=at-interval '11 seconds'`); err != nil {
		t.Fatal(err)
	}
	if ok, err := m.allowTool(context.Background(), admin.ID); err != nil || !ok {
		t.Fatalf("once the first runs are a minute old: %v %v", ok, err)
	}
	if w := serve(t, m.call, "POST", "/", CallInput{Args: map[string]any{"method": "POST"}}, map[string]string{"id": p.ID, "handler": "ask"}); !strings.Contains(w.Body.String(), "200 pong") {
		t.Fatalf("the page's own call: %s", w.Body)
	}
}

// TestToolReads says which relayed requests are plain reads.
func TestToolReads(t *testing.T) {
	for in, want := range map[string]bool{
		"https://a.example/x?method=GET&page=2": true,
		"https://a.example/x":                   true,
		"https://a.example/x?_method=put":       false,
		"https://a.example/x?%zz":               false,
	} {
		if readsOnly(RelayInput{Method: "GET", URL: in}) != want {
			t.Errorf("%s: %v", in, !want)
		}
	}
	for _, h := range []string{"X-HTTP-Method-Override", "x_http_method_override", "X-Method-Override", "X-HTTP-Method", "X-Original-Method"} {
		if readsOnly(RelayInput{Method: "GET", URL: "https://a.example", Headers: [][]string{{h, "DELETE"}}}) {
			t.Errorf("%s passes", h)
		}
	}
	if !readsOnly(RelayInput{Method: "GET", URL: "https://a.example", Headers: [][]string{{"Accept", "text/html"}}}) {
		t.Error("an ordinary header is refused")
	}
}

// TestToolPrivateNetwork: Core sends a tool's requests, and holds them to
// the connection's private network switch: an address on this machine is
// not reached while it is off.
func TestToolPrivateNetwork(t *testing.T) {
	reached := false
	service := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { reached = true }))
	defer service.Close()
	address := strings.Replace(service.URL, "127.0.0.1", "localhost", 1)
	m, _ := testModule(t)
	b, err := pluginkit.Load(fstest.MapFS{"plugin.json": {Data: []byte(api10Manifest)}, "main.ts": {Data: []byte(api10Handlers)}})
	if err != nil {
		t.Fatal(err)
	}
	p := installBundle(t, m, b)
	inst, _, err := m.Plugin(context.Background(), p.ID)
	if err != nil {
		t.Fatal(err)
	}
	for internal, want := range map[string]bool{"false": false, "true": true} {
		reached = false
		e := &egressFor{Plugin: &inst, Private: true, Values: map[string]string{"url": address, "internal": internal}}
		res, err := m.coreRequest(context.Background(), e, "", "GET", address+"/other", http.Header{}, nil)
		if err == nil {
			res.Body.Close()
		}
		if reached != want || (err == nil) != want {
			t.Errorf("switch %s: reached %v, %v", internal, reached, err)
		}
	}
}
