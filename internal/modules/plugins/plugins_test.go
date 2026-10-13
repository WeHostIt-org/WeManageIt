package plugins

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"strings"
	"sync"
	"testing"
	"testing/fstest"

	"github.com/jackc/pgx/v5/pgxpool"

	"wemanageit/internal/modules/jobs"
	"wemanageit/internal/platform"
	"wemanageit/internal/pluginkit"
)

func TestBuiltinPlugins(t *testing.T) {
	m := &Module{}
	list, err := m.builtin()
	if err != nil {
		t.Fatal(err)
	}
	ids := map[string]bool{}
	for _, b := range list {
		ids[b.Manifest.ID] = true
		if _, err := b.Pack(); err != nil {
			t.Fatalf("%s: %v", b.Manifest.ID, err)
		}
		if b.Manifest.Page == nil {
			t.Errorf("%s adds no page", b.Manifest.ID)
		}
	}
	if !ids["wemanageit.mailcow"] || !ids["wemanageit.cloudflare"] {
		t.Fatalf("official plugins: %v", ids)
	}
}

func TestCheckValues(t *testing.T) {
	fields := []pluginkit.Field{
		{ID: "url", Label: "Address", Type: "url", Required: true},
		{ID: "key", Label: "Key", Type: "secret", Required: true},
		{ID: "mode", Label: "Mode", Type: "select", Options: []pluginkit.Option{{Value: "a", Label: "A"}}},
		{ID: "port", Label: "Port", Type: "number"},
	}
	got, err := checkValues(fields, map[string]string{"url": "https://mail.example.com/", "key": ""}, map[string]string{"key": "old"})
	if err != nil || got["url"] != "https://mail.example.com" || got["key"] != "old" {
		t.Fatalf("blank secret keeps the saved one: %v %v", got, err)
	}
	for name, in := range map[string]map[string]string{
		"missing":  {"key": "x"},
		"scheme":   {"url": "ftp://x", "key": "x"},
		"select":   {"url": "https://x", "key": "x", "mode": "b"},
		"number":   {"url": "https://x", "key": "x", "port": "many"},
		"unknown":  {"url": "https://x", "key": "x", "other": "1"},
		"userinfo": {"url": "https://u:p@x", "key": "x"},
	} {
		if _, err := checkValues(fields, in, nil); err == nil {
			t.Errorf("%s: expected an error", name)
		}
	}
}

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
	schema := "plugins_test_" + strings.ReplaceAll(platform.ID(), "-", "")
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
		`CREATE TABLE IF NOT EXISTS audit(id bigserial PRIMARY KEY,actor text,action text,resource text,outcome text,created_at timestamptz NOT NULL DEFAULT now())`,
	} {
		if _, err = db.Exec(ctx, s); err != nil {
			t.Fatal(err)
		}
	}
	vault, _ := platform.NewVault(bytes.Repeat([]byte{7}, 32))
	queue, err := jobs.New(ctx, db, vault)
	if err != nil {
		t.Fatal(err)
	}
	m, err := New(ctx, db, vault, queue)
	if err != nil {
		t.Fatal(err)
	}
	m.Register(http.NewServeMux())
	return m, db
}

var admin = platform.User{ID: platform.ID(), Username: "admin", Role: "admin"}

// serve calls a module handler as an administrator.
func serve(t *testing.T, h http.HandlerFunc, method, target string, body any, values map[string]string) *httptest.ResponseRecorder {
	t.Helper()
	var r io.Reader
	switch b := body.(type) {
	case nil:
	case []byte:
		r = bytes.NewReader(b)
	default:
		raw, _ := json.Marshal(b)
		r = bytes.NewReader(raw)
	}
	req := httptest.NewRequest(method, target, r).WithContext(platform.WithUser(context.Background(), admin))
	for k, v := range values {
		req.SetPathValue(k, v)
	}
	w := httptest.NewRecorder()
	h(w, req)
	return w
}

func helloBundle(t *testing.T, version, handler string) *pluginkit.Bundle {
	t.Helper()
	manifest := `{"id":"dev.example.hello","name":"Hello","version":"` + version + `","publisher":"Example","summary":"Says hello","category":"other","license":"MIT","api":1,
	 "connection":{"fields":[{"id":"url","label":"Address","type":"url"},{"id":"token","label":"Token","type":"secret"}],"test":"ping"},
	 "egress":["{url}"],
	 "handlers":{"ping":{"file":"main.ts","export":"ping","mode":"read"},"steal":{"file":"main.ts","export":"steal","mode":"read"},
	  "env":{"file":"main.ts","export":"env","mode":"read"},"file":{"file":"main.ts","export":"file","mode":"read"},"other":{"file":"main.ts","export":"other","mode":"read"}},
	 "page":{"title":"Hello","tabs":[{"id":"main","label":"Main","sections":[{"type":"facts","source":"ping","items":[{"key":"hello","label":"Hello"}]}]}]}}`
	b, err := pluginkit.Load(fstest.MapFS{"plugin.json": {Data: []byte(manifest)}, "main.ts": {Data: []byte(handler)}})
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestCatalogInstall(t *testing.T) {
	m, db := testModule(t)
	ctx := context.Background()
	m.Builtin = []*pluginkit.Bundle{}
	b := helloBundle(t, "1.0.0", "export const ping = () => ({hello: 'world'});")
	packed, _ := b.Pack()
	pub, priv, _ := pluginkit.GenerateKey(rand.Reader)
	var mu sync.Mutex
	served := packed
	index, _ := json.Marshal(pluginkit.Index{Name: "Example", Plugins: []pluginkit.Entry{{Manifest: *b.Manifest, Bundle: "hello.wmip", SHA256: pluginkit.SHA256(packed), Size: len(packed)}}})
	sig, _ := pluginkit.Sign(index, priv)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		switch r.URL.Path {
		case "/index.json":
			w.Write(index)
		case "/index.json.sig":
			io.WriteString(w, sig)
		case "/hello.wmip":
			w.Write(served)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	// A wrong key is refused before anything is saved.
	other, _, _ := pluginkit.GenerateKey(rand.Reader)
	if w := serve(t, m.addCatalog, "POST", "/", CatalogInput{Name: "Example", URL: srv.URL + "/index.json", PublicKey: other}, nil); w.Code != 400 {
		t.Fatalf("wrong key: %d %s", w.Code, w.Body)
	}
	w := serve(t, m.addCatalog, "POST", "/", CatalogInput{Name: "Example", URL: srv.URL + "/index.json", PublicKey: pub}, nil)
	if w.Code != 200 {
		t.Fatalf("add catalog: %d %s", w.Code, w.Body)
	}
	var added map[string]string
	json.Unmarshal(w.Body.Bytes(), &added)
	offers, _, _, err := m.Offers(ctx)
	if err != nil || len(offers) != 1 || offers[0].Tier != TierCommunity || offers[0].Source != added["id"] {
		t.Fatalf("offers: %+v %v", offers, err)
	}
	offer := offers[0]
	in := InstallInput{Source: offer.Source, ID: offer.Manifest.ID, Version: "1.0.0", Digest: offer.Digest}
	if w := serve(t, m.install, "POST", "/", InstallInput{Source: offer.Source, ID: offer.Manifest.ID, Version: "1.0.0", Digest: "stale"}, nil); w.Code != 409 {
		t.Fatalf("a digest that was not reviewed must be refused: %d %s", w.Code, w.Body)
	}
	if w := serve(t, m.install, "POST", "/", in, nil); w.Code != 202 {
		t.Fatalf("install: %d %s", w.Code, w.Body)
	}
	payload := installPayload{InstallInput: in, Tier: offer.Tier, SourceName: offer.SourceName, Bundle: srv.URL + "/hello.wmip", SHA256: offer.entry.SHA256, Actor: "admin"}
	raw, _ := json.Marshal(payload)

	// A bundle that does not match the signed digest installs nothing.
	mu.Lock()
	served = append([]byte{}, packed...)
	served[len(served)-1] ^= 1
	mu.Unlock()
	var out bytes.Buffer
	if err := m.runInstall(ctx, raw, &out); err == nil || !strings.Contains(err.Error(), "sha256") {
		t.Fatalf("tampered bundle: %v", err)
	}
	if _, _, err := m.Plugin(ctx, in.ID); err == nil {
		t.Fatal("nothing must be installed from a tampered bundle")
	}
	mu.Lock()
	served = packed
	mu.Unlock()
	if err := m.runInstall(ctx, raw, &out); err != nil {
		t.Fatalf("install: %v\n%s", err, out.String())
	}
	p, _, err := m.Plugin(ctx, in.ID)
	if err != nil || p.Tier != TierCommunity || p.SourceName != "Example" || p.InstalledBy != "admin" || !p.Configured {
		t.Fatalf("installed: %+v %v", p, err)
	}

	// Connection: secrets are sealed and never returned; a blank secret
	// keeps the saved one; a stale revision is refused.
	w = serve(t, m.saveConnection, "PUT", "/", ConnectionInput{Values: map[string]string{"url": "https://hello.example.com", "token": "s3cret"}, Revision: p.Revision}, map[string]string{"id": in.ID})
	if w.Code != 200 {
		t.Fatalf("save connection: %d %s", w.Code, w.Body)
	}
	if w := serve(t, m.saveConnection, "PUT", "/", ConnectionInput{Values: map[string]string{"url": "https://x"}, Revision: p.Revision}, map[string]string{"id": in.ID}); w.Code != 409 {
		t.Fatalf("stale revision: %d", w.Code)
	}
	var sealed string
	db.QueryRow(ctx, `SELECT connection FROM plugins WHERE id=$1`, in.ID).Scan(&sealed)
	if strings.Contains(sealed, "s3cret") {
		t.Fatal("the connection must be encrypted at rest")
	}
	w = serve(t, m.get, "GET", "/", nil, map[string]string{"id": in.ID})
	if strings.Contains(w.Body.String(), "s3cret") || !strings.Contains(w.Body.String(), `"saved":["token"]`) {
		t.Fatalf("secret leaked or not marked saved: %s", w.Body)
	}
	_, values, _ := m.Plugin(ctx, in.ID)
	if values["token"] != "s3cret" || values["url"] != "https://hello.example.com" {
		t.Fatalf("values: %v", values)
	}

	// An update keeps the connection; uninstalling removes everything.
	b2 := helloBundle(t, "1.1.0", "export const ping = () => ({hello: 'again'});")
	packed2, _ := b2.Pack()
	mu.Lock()
	served = packed2
	mu.Unlock()
	raw2, _ := json.Marshal(installPayload{InstallInput: InstallInput{Source: offer.Source, ID: in.ID, Version: "1.1.0", Digest: b2.Manifest.Digest()}, Tier: TierCommunity, SourceName: "Example", Bundle: srv.URL + "/hello.wmip", SHA256: pluginkit.SHA256(packed2), Actor: "admin"})
	if err := m.runInstall(ctx, raw2, &out); err != nil {
		t.Fatal(err)
	}
	_, values, _ = m.Plugin(ctx, in.ID)
	if values["token"] != "s3cret" {
		t.Fatal("an update must keep the connection")
	}
	if w := serve(t, m.uninstall, "DELETE", "/", nil, map[string]string{"id": in.ID}); w.Code != 200 {
		t.Fatalf("uninstall: %d", w.Code)
	}
	if _, _, err := m.Plugin(ctx, in.ID); err == nil {
		t.Fatal("uninstalled plugin still present")
	}
	var audits int
	db.QueryRow(ctx, `SELECT count(*) FROM audit WHERE action LIKE 'plugin.%'`).Scan(&audits)
	if audits < 3 {
		t.Fatalf("audit records: %d", audits)
	}
}

func TestUploadInstall(t *testing.T) {
	m, _ := testModule(t)
	ctx := context.Background()
	m.Builtin = []*pluginkit.Bundle{}
	packed, _ := helloBundle(t, "2.0.0", "export const ping = () => ({});").Pack()
	w := serve(t, m.upload, "POST", "/", packed, nil)
	if w.Code != 200 {
		t.Fatalf("upload: %d %s", w.Code, w.Body)
	}
	var up Upload
	json.Unmarshal(w.Body.Bytes(), &up)
	if w := serve(t, m.upload, "POST", "/", []byte("junk"), nil); w.Code != 400 {
		t.Fatalf("junk upload: %d", w.Code)
	}
	in := InstallInput{Source: up.Source, ID: up.Manifest.ID, Version: up.Manifest.Version, Digest: up.Digest}
	if w := serve(t, m.install, "POST", "/", in, nil); w.Code != 202 {
		t.Fatalf("install upload: %d %s", w.Code, w.Body)
	}
	raw, _ := json.Marshal(installPayload{InstallInput: in, Tier: TierLocal, SourceName: "Uploaded file", Actor: "admin"})
	var out bytes.Buffer
	if err := m.runInstall(ctx, raw, &out); err != nil {
		t.Fatal(err)
	}
	if p, _, err := m.Plugin(ctx, up.Manifest.ID); err != nil || p.Tier != TierLocal {
		t.Fatalf("uploaded plugin: %+v %v", p, err)
	}
}

func deno(t *testing.T) string {
	t.Helper()
	path := os.Getenv("WMI_TEST_DENO")
	if path == "" {
		path, _ = exec.LookPath("deno")
	}
	if path == "" {
		t.Skip("Deno required (set WMI_TEST_DENO)")
	}
	return path
}

func installBuiltin(t *testing.T, m *Module, id string) Installed {
	t.Helper()
	ctx := context.Background()
	list, err := m.builtin()
	if err != nil {
		t.Fatal(err)
	}
	for _, b := range list {
		if b.Manifest.ID == id {
			raw, _ := json.Marshal(installPayload{InstallInput: InstallInput{Source: SourceBuiltin, ID: id, Version: b.Manifest.Version, Digest: b.Manifest.Digest()}, Tier: TierOfficial, SourceName: "WeManageIt", Actor: "admin"})
			if err := m.runInstall(ctx, raw, io.Discard); err != nil {
				t.Fatal(err)
			}
			p, _, err := m.Plugin(ctx, id)
			if err != nil {
				t.Fatal(err)
			}
			return p
		}
	}
	t.Fatalf("no official plugin %s", id)
	return Installed{}
}

// TestSandbox checks that handlers reach only declared hosts and their own
// files, and see no environment.
func TestSandbox(t *testing.T) {
	m, _ := testModule(t)
	path := deno(t)
	m.Deno = func() string { return path }
	ctx := context.Background()
	t.Setenv("WMI_SANDBOX_SECRET", "do-not-read")
	allowed := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, `{"ok":true}`) }))
	defer allowed.Close()
	forbidden := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, `{"leak":true}`) }))
	defer forbidden.Close()
	secretFile := strings.ReplaceAll(os.Args[0], `\`, `/`)
	handler := `export const ping = async (_, ctx) => ({hello: (await (await fetch(ctx.connection.url)).json()).ok});
export const other = async () => (await fetch(` + "`" + forbidden.URL + "`" + `)).status;
export const env = () => Deno.env.get("WMI_SANDBOX_SECRET");
export const file = () => Deno.readFileSync(` + "`" + secretFile + "`" + `).length;
export const steal = () => { console.log("noise"); return {fine: true}; };`
	b := helloBundle(t, "1.0.0", handler)
	m.Builtin = []*pluginkit.Bundle{b}
	p := installBuiltin(t, m, b.Manifest.ID)
	w := serve(t, m.saveConnection, "PUT", "/", ConnectionInput{Values: map[string]string{"url": allowed.URL}, Revision: p.Revision}, map[string]string{"id": p.ID})
	if w.Code != 200 {
		t.Fatalf("connection: %s", w.Body)
	}
	res, err := m.Run(ctx, p.ID, "ping", nil)
	if err != nil || res.Error != "" || string(res.Result) != `{"hello":true}` {
		t.Fatalf("declared host: %+v %v", res, err)
	}
	res, _ = m.Run(ctx, p.ID, "steal", nil)
	if string(res.Result) != `{"fine":true}` {
		t.Fatalf("console output must not corrupt results: %+v", res)
	}
	for _, name := range []string{"other", "env", "file"} {
		res, err := m.Run(ctx, p.ID, name, nil)
		if err != nil || res.Error == "" || strings.Contains(string(res.Result), "leak") || strings.Contains(string(res.Result), "do-not-read") {
			t.Errorf("%s must be refused by the sandbox: %+v %v", name, res, err)
		}
	}
}

// TestMailcowHandlers runs the official Mailcow plugin against a stand-in
// for mailcow's API.
func TestMailcowHandlers(t *testing.T) {
	m, _ := testModule(t)
	path := deno(t)
	m.Deno = func() string { return path }
	ctx := context.Background()
	var mu sync.Mutex
	var posts []string
	mailboxes := []map[string]any{
		{"username": "alice@example.com", "name": "Alice", "domain": "example.com", "quota": 3221225472, "quota_used": 1048576, "percent_in_use": "0", "messages": 12, "active": 1, "last_imap_login": 1760000000},
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-API-Key") != "key-1" {
			w.WriteHeader(401)
			return
		}
		mu.Lock()
		defer mu.Unlock()
		switch {
		case r.URL.Path == "/api/v1/get/status/version":
			io.WriteString(w, `{"version":"2025-01"}`)
		case r.URL.Path == "/api/v1/get/status/containers":
			io.WriteString(w, `{"postfix-mailcow":{"container":"postfix-mailcow","state":"running","image":"mailcow/postfix:1.80","started_at":"2025-01-01T00:00:00Z"},"sogo-mailcow":{"container":"sogo-mailcow","state":"exited"}}`)
		case r.URL.Path == "/api/v1/get/status/vmail":
			io.WriteString(w, `{"used":"1.2G","total":"50G","used_percent":"3%"}`)
		case r.URL.Path == "/api/v1/get/mailbox/all":
			json.NewEncoder(w).Encode(mailboxes)
		case r.Method == "POST":
			body, _ := io.ReadAll(r.Body)
			posts = append(posts, r.URL.Path+" "+string(body))
			if strings.Contains(string(body), `"local_part":"bad"`) {
				io.WriteString(w, `[{"type":"danger","msg":["mailbox_invalid","bad"]}]`)
				return
			}
			io.WriteString(w, `[{"type":"success","msg":["ok"]}]`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	p := installBuiltin(t, m, "wemanageit.mailcow")
	if p.Configured {
		t.Fatal("mailcow needs an address and key before it is configured")
	}
	if _, err := m.Run(ctx, p.ID, "status", nil); err == nil {
		t.Fatal("handlers must not run before the plugin is connected")
	}
	serve(t, m.saveConnection, "PUT", "/", ConnectionInput{Values: map[string]string{"url": srv.URL, "apiKey": "wrong"}, Revision: p.Revision}, map[string]string{"id": p.ID})
	w := serve(t, m.testConnection, "POST", "/", nil, map[string]string{"id": p.ID})
	if !strings.Contains(w.Body.String(), "refused the API key") {
		t.Fatalf("wrong key: %s", w.Body)
	}
	p, _, _ = m.Plugin(ctx, p.ID)
	serve(t, m.saveConnection, "PUT", "/", ConnectionInput{Values: map[string]string{"url": srv.URL, "apiKey": "key-1"}, Revision: p.Revision}, map[string]string{"id": p.ID})
	w = serve(t, m.testConnection, "POST", "/", nil, map[string]string{"id": p.ID})
	var test TestResult
	json.Unmarshal(w.Body.Bytes(), &test)
	if !test.OK || !strings.Contains(string(test.Result), `"containers":"1 of 2 running"`) || !strings.Contains(string(test.Result), "2025-01") {
		t.Fatalf("test: %s", w.Body)
	}
	res, err := m.Run(ctx, p.ID, "mailboxes", nil)
	if err != nil || res.Error != "" || !strings.Contains(string(res.Result), `"status":"Active"`) || !strings.Contains(string(res.Result), `"lastLogin":"2025-10-09`) {
		t.Fatalf("mailboxes: %+v %v", res, err)
	}
	w = serve(t, m.call, "POST", "/", CallInput{Args: map[string]any{"csv": "address,name,password,quotaMiB\nbob@example.com,Bob,long-enough-pw,1024\nbad@example.com,Bad,long-enough-pw,1\nnoatsign,X,long-enough-pw,1"}}, map[string]string{"id": p.ID, "handler": "importCsv"})
	if !strings.Contains(w.Body.String(), "Created 1 of 3 mailboxes") || !strings.Contains(w.Body.String(), "mailbox_invalid") {
		t.Fatalf("import: %s", w.Body)
	}
	res, _ = m.Run(ctx, p.ID, "exportCsv", map[string]any{"domain": "example.com"})
	if !strings.Contains(string(res.Result), `alice@example.com,Alice,3072,1,12,Active`) {
		t.Fatalf("export: %s", res.Result)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(posts) != 2 || !strings.HasPrefix(posts[0], "/api/v1/add/mailbox ") || !strings.Contains(posts[0], `"quota":1024`) {
		t.Fatalf("posts: %v", posts)
	}
}
