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
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"wemanageit/internal/modules/jobs"
	"wemanageit/internal/platform"
	"wemanageit/internal/pluginkit"
)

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
	if w := serve(t, m.saveConnection, "PUT", "/", ConnectionInput{Values: map[string]string{"url": "https://hello.example.com/x"}, Revision: p.Revision}, map[string]string{"id": in.ID}); w.Code != 409 {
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

// deno is the Deno tests run handlers with, once it has said what it can
// do: on a busy machine that alone may outlast a handler's time.
func deno(t *testing.T) string {
	t.Helper()
	path := os.Getenv("WMI_TEST_DENO")
	if path == "" {
		path, _ = exec.LookPath("deno")
	}
	if path == "" {
		t.Skip("Deno required (set WMI_TEST_DENO)")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	for ctx.Err() == nil {
		if ranges, _ := probeDeno(ctx, path); ranges != unsure {
			break
		}
		time.Sleep(probeRetry)
	}
	return path
}

// installBundle installs a plugin the way an uploaded bundle is.
func installBundle(t *testing.T, m *Module, b *pluginkit.Bundle) Installed {
	t.Helper()
	ctx := context.Background()
	packed, err := b.Pack()
	if err != nil {
		t.Fatal(err)
	}
	w := serve(t, m.upload, "POST", "/", packed, nil)
	var up Upload
	if err := json.Unmarshal(w.Body.Bytes(), &up); err != nil || w.Code != 200 {
		t.Fatalf("upload: %d %s", w.Code, w.Body)
	}
	raw, _ := json.Marshal(installPayload{InstallInput: InstallInput{Source: up.Source, ID: up.Manifest.ID, Version: up.Manifest.Version, Digest: up.Digest}, Tier: TierLocal, SourceName: "Uploaded file", Actor: "admin"})
	if err := m.runInstall(ctx, raw, io.Discard); err != nil {
		t.Fatal(err)
	}
	p, _, err := m.Plugin(ctx, up.Manifest.ID)
	if err != nil {
		t.Fatal(err)
	}
	return p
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
	p := installBundle(t, m, b)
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

// TestOfficialCatalog covers the catalog every installation has: it needs
// this build's key and a read token, sends the token only to its own host,
// cannot be removed, and reserves its plugins' IDs.
func TestOfficialCatalog(t *testing.T) {
	m, _ := testModule(t)
	ctx := context.Background()
	b := helloBundle(t, "1.0.0", "export const ping = () => ({hello: 'official'});")
	packed, _ := b.Pack()
	pub, priv, _ := pluginkit.GenerateKey(rand.Reader)
	index, _ := json.Marshal(pluginkit.Index{Name: "WeManageIt", Channel: "v2", Serial: 1, Expires: later, Plugins: []pluginkit.Entry{{Manifest: *b.Manifest, Bundle: "hello.wmip", SHA256: pluginkit.SHA256(packed), Size: len(packed)}}})
	sig, _ := pluginkit.Sign(index, priv)
	var mu sync.Mutex
	seen := map[string]string{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		seen[r.URL.Path] = r.Header.Get("Deploy-Token")
		mu.Unlock()
		if r.Header.Get("Deploy-Token") != "read-token" {
			w.WriteHeader(401)
			return
		}
		switch r.URL.Path {
		case "/catalog/index.json":
			w.Write(index)
		case "/catalog/index.json.sig":
			io.WriteString(w, sig)
		case "/catalog/hello.wmip":
			w.Write(packed)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	// Without this build's key, the catalog explains itself.
	m.OfficialURL, m.OfficialKey = srv.URL+"/catalog/index.json", ""
	_, cats, notes, err := m.Offers(ctx)
	if err != nil || len(cats) != 1 || !cats[0].Official || cats[0].Tier != TierOfficial || len(notes) != 1 || !strings.Contains(notes[0], "WMI_OFFICIAL_CATALOG_KEY") {
		t.Fatalf("official catalog without a key: %+v %v %v", cats, notes, err)
	}
	m.OfficialKey = pub
	if _, _, notes, _ = m.Offers(ctx); len(notes) != 1 || !strings.Contains(notes[0], "not been loaded yet") {
		t.Fatalf("an unread catalog says so: %v", notes)
	}
	// The Marketplace tries once without a token and records the refusal.
	w := serve(t, m.marketplace, "GET", "/", nil, nil)
	if !strings.Contains(w.Body.String(), "needs an access token") {
		t.Fatalf("refusal recorded: %s", w.Body)
	}
	if w := serve(t, m.saveToken, "PUT", "/", TokenInput{Token: "wrong", TokenType: "deploy"}, map[string]string{"id": OfficialID}); w.Code != 400 {
		t.Fatalf("a wrong token: %d %s", w.Code, w.Body)
	}
	if w := serve(t, m.saveToken, "PUT", "/", TokenInput{Token: "read-token", TokenType: "deploy"}, map[string]string{"id": OfficialID}); w.Code != 200 {
		t.Fatalf("save token: %d %s", w.Code, w.Body)
	}
	if w := serve(t, m.listCatalogs, "GET", "/", nil, nil); strings.Contains(w.Body.String(), "read-token") || !strings.Contains(w.Body.String(), `"tokenSaved":true`) {
		t.Fatalf("the token must never be returned: %s", w.Body)
	}
	offers, _, notes, err := m.Offers(ctx)
	if err != nil || len(offers) != 1 || offers[0].Tier != TierOfficial || offers[0].Source != OfficialID || len(notes) != 0 {
		t.Fatalf("official offers: %+v %v %v", offers, notes, err)
	}

	// Install downloads with the token; the catalog stays put.
	raw, _ := json.Marshal(installPayload{InstallInput: InstallInput{Source: OfficialID, ID: b.Manifest.ID, Version: "1.0.0", Digest: offers[0].Digest}, Tier: TierOfficial, SourceName: OfficialName, Bundle: srv.URL + "/catalog/hello.wmip", SHA256: offers[0].entry.SHA256, Actor: "admin"})
	if err := m.runInstall(ctx, raw, io.Discard); err != nil {
		t.Fatal(err)
	}
	if p, _, err := m.Plugin(ctx, b.Manifest.ID); err != nil || p.Tier != TierOfficial {
		t.Fatalf("installed official plugin: %+v %v", p, err)
	}
	if w := serve(t, m.removeCatalog, "DELETE", "/", nil, map[string]string{"id": OfficialID}); w.Code != 400 {
		t.Fatalf("the official catalog cannot be removed: %d", w.Code)
	}
	if w := serve(t, m.upload, "POST", "/", packed, nil); w.Code != 400 || !strings.Contains(w.Body.String(), "official plugin") {
		t.Fatalf("an upload may not reuse an official ID: %d %s", w.Code, w.Body)
	}
	if w := serve(t, m.addCatalog, "POST", "/", CatalogInput{Name: "Copy", URL: m.OfficialURL, PublicKey: pub}, nil); w.Code != 400 {
		t.Fatalf("the official address cannot be added again: %d", w.Code)
	}

	// The token never leaves the catalog's host.
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Deploy-Token") != "" {
			t.Error("the token was sent to another host")
		}
		w.WriteHeader(404)
	}))
	defer other.Close()
	if _, err := m.fetch(ctx, other.URL+"/x", 10, access{m.OfficialURL, "read-token", "deploy"}); err == nil {
		t.Fatal("expected a 404")
	}
	mu.Lock()
	defer mu.Unlock()
	if seen["/catalog/hello.wmip"] != "read-token" {
		t.Fatalf("bundle fetched without the token: %v", seen)
	}
}
