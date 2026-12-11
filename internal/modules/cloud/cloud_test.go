package cloud

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"wemanageit/internal/modules/alerts"
	"wemanageit/internal/platform"
)

// testToken is the fake providers' token; no answer, record, log line or
// audit entry may ever contain it.
const testToken = "hz-test-token-4f9a1c7e2b8d6a30"

type fixtureT struct {
	t      *testing.T
	ctx    context.Context
	m      *Module
	fake   *fakeCloud
	mux    *http.ServeMux
	mu     sync.Mutex
	now    time.Time
	rights map[string]bool
	read   map[string]bool
	raised []alerts.Event
	stepUp bool
}

func newTest(t *testing.T) *fixtureT {
	t.Helper()
	raw := os.Getenv("TEST_DATABASE_URL")
	if raw == "" {
		t.Skip("TEST_DATABASE_URL required")
	}
	ctx := context.Background()
	root, err := platform.OpenDatabase(ctx, raw)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(root.Close)
	schema := "cloud_test_" + strings.ReplaceAll(platform.ID(), "-", "")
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
	if _, err = db.Exec(ctx, `CREATE TABLE IF NOT EXISTS module_migrations(module text NOT NULL,version integer NOT NULL,PRIMARY KEY(module,version));
CREATE TABLE IF NOT EXISTS environments(id uuid PRIMARY KEY,name text NOT NULL,endpoint text NOT NULL DEFAULT '');
CREATE TABLE IF NOT EXISTS audit(id bigserial PRIMARY KEY,at timestamptz NOT NULL DEFAULT now(),actor text,actor_id text,action text,resource text,outcome text,category text,address text,details jsonb)`); err != nil {
		t.Fatal(err)
	}
	vault, _ := platform.NewVault(bytes.Repeat([]byte{7}, 32))
	m, err := New(ctx, db, vault)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = New(ctx, db, vault); err != nil {
		t.Fatal("schema is not idempotent:", err)
	}
	f := &fixtureT{t: t, ctx: ctx, m: m, fake: newFake(t), mux: http.NewServeMux(), now: time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC),
		rights: map[string]bool{}, read: map[string]bool{}, stepUp: true}
	m.Client = f.fake.srv.Client()
	m.Now = func() time.Time { f.mu.Lock(); defer f.mu.Unlock(); return f.now }
	f.fake.clock = m.now
	m.HasRight = func(_ context.Context, _ string, right string) bool {
		f.mu.Lock()
		defer f.mu.Unlock()
		return f.rights[right]
	}
	m.CanRead = func(_ context.Context, _, kind, id string) bool {
		f.mu.Lock()
		defer f.mu.Unlock()
		return kind == "server" && f.read[id]
	}
	m.StepUp = func(w http.ResponseWriter, _ *http.Request) bool {
		if !f.stepUp {
			platform.Error(w, 403, "Sign in again to continue")
		}
		return f.stepUp
	}
	m.Raise = func(_ context.Context, e alerts.Event) error {
		f.mu.Lock()
		defer f.mu.Unlock()
		f.raised = append(f.raised, e)
		return nil
	}
	m.Resolve = func(context.Context, string, string) error { return nil }
	m.Register(f.mux)
	return f
}

func (f *fixtureT) advance(d time.Duration) {
	f.mu.Lock()
	f.now = f.now.Add(d)
	f.mu.Unlock()
}

func (f *fixtureT) call(role, method, path string, body any) (int, []byte) {
	f.t.Helper()
	var b []byte
	if body != nil {
		b, _ = json.Marshal(body)
	}
	req := httptest.NewRequest(method, path, bytes.NewReader(b))
	req = req.WithContext(platform.WithUser(f.ctx, platform.User{ID: "u-" + role, Username: "kim-" + role, Role: role}))
	w := httptest.NewRecorder()
	f.mux.ServeHTTP(w, req)
	return w.Code, w.Body.Bytes()
}

func (f *fixtureT) decode(code, want int, body []byte, out any) {
	f.t.Helper()
	if code != want {
		f.t.Fatalf("status %d, want %d: %s", code, want, body)
	}
	if out != nil {
		if err := json.Unmarshal(body, out); err != nil {
			f.t.Fatal(err, string(body))
		}
	}
}

// connect adds a connection with rails, changes on or off.
func (f *fixtureT) connect(provider string, actions bool) Connection {
	f.t.Helper()
	var c Connection
	code, body := f.call("admin", "POST", "/api/cloud/providers", ConnectionInput{Name: "Main " + provider, Provider: provider, Token: testToken,
		Actions: actions, Destroy: actions, MaxServers: 3, MaxVCPUs: 4, MaxMemoryGB: 8, MaxMonthly: "30"})
	f.decode(code, 201, body, &c)
	return c
}

func (f *fixtureT) sync(id string) {
	f.t.Helper()
	if err := f.m.syncConnection(f.ctx, id, false); err != nil {
		f.t.Fatal(err)
	}
}

// noSecret fails when the token appears in any table or audit entry.
func (f *fixtureT) noSecret(secrets ...string) {
	f.t.Helper()
	for _, table := range []string{"audit", "cloud_providers", "cloud_servers", "cloud_catalog_cache", "cloud_settings", "cloud_operations"} {
		for _, s := range secrets {
			var n int
			if err := f.m.DB.QueryRow(f.ctx, `SELECT count(*) FROM `+table+` x WHERE x::text LIKE '%' || $1 || '%'`, s).Scan(&n); err != nil {
				continue
			}
			if n > 0 {
				f.t.Errorf("%s holds a secret in %d rows", table, n)
			}
		}
	}
}

// TestConnections adds, reads, changes and archives a connection: only
// administrators change one, changes need every rail, the token is sealed
// and never returned or audited, and loosening asks for a recent sign-in.
func TestConnections(t *testing.T) {
	f := newTest(t)
	in := ConnectionInput{Name: "Main", Provider: Hetzner, Token: testToken}
	if code, _ := f.call("user", "POST", "/api/cloud/providers", in); code != 403 {
		t.Fatal("a person added a connection:", code)
	}
	in.Actions = true
	if code, body := f.call("admin", "POST", "/api/cloud/providers", in); code != 400 || !strings.Contains(string(body), "rail") {
		t.Fatal("changes went on without rails:", code, string(body))
	}
	in.Provider = "aws"
	in.Actions = false
	if code, _ := f.call("admin", "POST", "/api/cloud/providers", in); code != 400 {
		t.Fatal("an unknown provider was accepted")
	}
	// A connection cannot carry an address: a body naming one is refused,
	// and the provider's fixed endpoint is always used.
	raw := map[string]any{"name": "Main", "provider": Hetzner, "token": testToken, "endpoint": "https://attacker.example/v1", "sync": false}
	if code, _ := f.call("admin", "POST", "/api/cloud/providers", raw); code != 400 {
		t.Fatal("a connection with an address was accepted:", code)
	}
	delete(raw, "endpoint")
	var c Connection
	code, body := f.call("admin", "POST", "/api/cloud/providers", raw)
	f.decode(code, 201, body, &c)
	if strings.Contains(string(body), testToken) || strings.Contains(string(body), "attacker") || c.Actions || c.Destroy {
		t.Fatal("the answer leaks the token or address, or changes are on:", string(body))
	}
	var sealed string
	_ = f.m.DB.QueryRow(f.ctx, `SELECT token FROM cloud_providers`).Scan(&sealed)
	if sealed == "" || strings.Contains(sealed, testToken) {
		t.Fatal("the token is not sealed")
	}
	if code, _ := f.call("admin", "POST", "/api/cloud/providers", ConnectionInput{Name: "main", Provider: DigitalOcean, Token: testToken}); code != 409 {
		t.Fatal("a second connection took the same name:", code)
	}

	// Reading needs View Cloud; it never shows the token.
	if code, _ := f.call("user", "GET", "/api/cloud/providers", nil); code != 403 {
		t.Fatal("a person without View Cloud read connections")
	}
	f.rights[ReadRight] = true
	var list []Connection
	code, body = f.call("user", "GET", "/api/cloud/providers", nil)
	f.decode(code, 200, body, &list)
	if len(list) != 1 || strings.Contains(string(body), testToken) {
		t.Fatal("list:", string(body))
	}
	if code, _ := f.call("user", "PUT", "/api/cloud/providers/"+c.ID, ConnectionInput{Name: "x", Revision: c.Revision}); code != 403 {
		t.Fatal("View Cloud changed a connection")
	}

	// Turning changes on is loosening: it asks for a recent sign-in.
	on := ConnectionInput{Name: "Main", Actions: true, MaxServers: 2, MaxVCPUs: 4, MaxMemoryGB: 8, MaxMonthly: "20.50", Revision: c.Revision}
	f.stepUp = false
	if code, _ := f.call("admin", "PUT", "/api/cloud/providers/"+c.ID, on); code != 403 {
		t.Fatal("changes went on without a recent sign-in:", code)
	}
	f.stepUp = true
	code, body = f.call("admin", "PUT", "/api/cloud/providers/"+c.ID, on)
	f.decode(code, 200, body, &c)
	if !c.Actions || c.MaxMonthly != "20.50" || c.MaxServers != 2 {
		t.Fatal("saved:", string(body))
	}
	if code, _ := f.call("admin", "PUT", "/api/cloud/providers/"+c.ID, on); code != 409 {
		t.Fatal("a stale revision was saved")
	}
	// Tightening never waits for a sign-in.
	f.stepUp = false
	tight := on
	tight.Revision, tight.MaxServers = c.Revision, 1
	code, body = f.call("admin", "PUT", "/api/cloud/providers/"+c.ID, tight)
	f.decode(code, 200, body, &c)
	f.stepUp = true

	var actions []string
	rows, _ := f.m.DB.Query(f.ctx, `SELECT action FROM audit ORDER BY id`)
	for rows.Next() {
		var a string
		_ = rows.Scan(&a)
		actions = append(actions, a)
	}
	rows.Close()
	if strings.Join(actions, ",") != "cloud.provider.add,cloud.provider.change,cloud.provider.change" {
		t.Fatal("audit:", actions)
	}
	f.noSecret(testToken)

	if code, _ := f.call("admin", "POST", "/api/cloud/providers/"+c.ID+"/archive", nil); code != 204 {
		t.Fatal("archive:", code)
	}
	code, body = f.call("admin", "GET", "/api/cloud/providers", nil)
	if code != 200 || string(bytes.TrimSpace(body)) != "[]" {
		t.Fatal("an archived connection is listed, or the list is not []:", string(body))
	}
}

// TestSyncAndOwnership reads both providers through the fake APIs and
// classifies what it finds: untagged servers, another installation's,
// and ones carrying this installation's tags with no record here are never
// treated as WeManageIt's own.
func TestSyncAndOwnership(t *testing.T) {
	f := newTest(t)
	_, installation, _ := f.m.settings(f.ctx)
	hz := f.connect(Hetzner, false)
	do := f.connect(DigitalOcean, false)

	plain := f.fake.add(Hetzner, "web-1", nil)
	f.fake.add(Hetzner, "theirs", map[string]string{tagInstall: "another-installation", tagServer: platform.ID()})
	f.fake.add(Hetzner, "orphan", map[string]string{tagInstall: installation, tagServer: platform.ID()})
	f.fake.add(Hetzner, "evil‮name\x07"+strings.Repeat("x", 300), map[string]string{"k\x00": strings.Repeat("v", 600)})
	f.fake.add(DigitalOcean, "droplet-1", nil)

	f.sync(hz.ID)
	f.sync(do.ID)
	if f.fake.callCount("POST ") != 0 || f.fake.callCount("DELETE ") != 0 {
		t.Fatal("reading a connection changed something at the provider")
	}
	for _, a := range f.fake.auth {
		if a != "Bearer "+testToken {
			t.Fatal("a request went without the connection's token")
		}
	}
	list, err := f.m.servers(f.ctx, ServerFilter{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	kinds := map[string]string{}
	for _, s := range list {
		kinds[s.Name] = s.Kind
		if strings.ContainsAny(s.Name, "‮\x07") || len([]rune(s.Name)) > maxNameText {
			t.Fatal("an untrusted name is kept as sent:", s.Name)
		}
		for k, v := range s.Tags {
			if strings.ContainsRune(k, 0) || len(v) > maxTagText {
				t.Fatal("an untrusted tag is kept as sent")
			}
		}
	}
	if len(list) != 5 || kinds["web-1"] != "unmanaged" || kinds["theirs"] != "unknown" || kinds["orphan"] != "unknown" || kinds["droplet-1"] != "unmanaged" {
		t.Fatal("kinds:", kinds)
	}
	var ownership string
	_ = f.m.DB.QueryRow(f.ctx, `SELECT ownership FROM cloud_servers WHERE name='orphan'`).Scan(&ownership)
	if ownership != "claimed" {
		t.Fatal("a server with this installation's tags and no record was not marked claimed:", ownership)
	}

	// The catalog keeps sizes and per-location prices, and marks what the
	// rails allow (4 vCPUs, 8 GB).
	var cat CatalogView
	code, body := f.call("admin", "GET", "/api/cloud/providers/"+hz.ID+"/catalog", nil)
	f.decode(code, 200, body, &cat)
	allowed := map[string]bool{}
	for _, ty := range cat.Types {
		allowed[ty.ID] = ty.Allowed
	}
	if len(cat.Types) != 4 || len(cat.Locations) != 2 || len(cat.Images) != 2 || !allowed["cx22"] || !allowed["cx32"] || allowed["ccx63"] {
		t.Fatal("catalog:", string(body))
	}
	if p, _, _, ok := f.m.priceOf(f.ctx, f.m.DB, hz.ID, "cx22", "nbg1"); !ok || p != 3_790_000 {
		t.Fatal("price:", p)
	}
	if _, _, _, ok := f.m.priceOf(f.ctx, f.m.DB, hz.ID, "ccx63", "nbg1"); ok {
		t.Fatal("a price at a location the provider does not list is known")
	}
	var docat CatalogView
	code, body = f.call("admin", "GET", "/api/cloud/providers/"+do.ID+"/catalog", nil)
	f.decode(code, 200, body, &docat)
	if len(docat.Locations) != 2 || docat.Currency != "USD" {
		t.Fatal("DigitalOcean catalog:", string(body))
	}

	// A server the provider no longer lists is gone, and kept as history.
	f.fake.remove(Hetzner, plain)
	f.sync(hz.ID)
	var state string
	_ = f.m.DB.QueryRow(f.ctx, `SELECT state FROM cloud_servers WHERE name='web-1'`).Scan(&state)
	if state != "gone" {
		t.Fatal("state:", state)
	}
	var o Overview
	code, body = f.call("admin", "GET", "/api/cloud", nil)
	f.decode(code, 200, body, &o)
	if o.Kinds["unmanaged"] != 2 || o.Kinds["unknown"] != 2 || o.Monthly["EUR"] != "11.37" || o.Monthly["USD"] != "6.00" {
		t.Fatal("overview:", string(body))
	}
	f.noSecret(testToken)
}

// TestViewerScope keeps people with View Cloud to the cloud servers of
// Servers they may read, in the query, and hides the rest by ID too.
func TestViewerScope(t *testing.T) {
	f := newTest(t)
	hz := f.connect(Hetzner, false)
	f.fake.add(Hetzner, "mine", nil)
	f.fake.add(Hetzner, "other", nil)
	f.fake.add(Hetzner, "loose", nil)
	f.sync(hz.ID)
	envMine, envOther := platform.ID(), platform.ID()
	_, _ = f.m.DB.Exec(f.ctx, `INSERT INTO environments(id,name,endpoint) VALUES($1,'mine','agent://a'),($2,'other','agent://b')`, envMine, envOther)
	_, _ = f.m.DB.Exec(f.ctx, `UPDATE cloud_servers SET environment_id=e.id FROM environments e WHERE e.name=cloud_servers.name`)
	f.rights[ReadRight] = true
	f.read[envMine] = true

	var list ServerList
	code, body := f.call("user", "GET", "/api/cloud/servers", nil)
	f.decode(code, 200, body, &list)
	if len(list.Servers) != 1 || list.Servers[0].Name != "mine" || !list.Restricted {
		t.Fatal("viewer list:", string(body))
	}
	var other string
	_ = f.m.DB.QueryRow(f.ctx, `SELECT id::text FROM cloud_servers WHERE name='other'`).Scan(&other)
	if code, _ := f.call("user", "GET", "/api/cloud/servers/"+other, nil); code != 404 {
		t.Fatal("a server of an unreadable Server was shown:", code)
	}
	code, body = f.call("admin", "GET", "/api/cloud/servers", nil)
	f.decode(code, 200, body, &list)
	if len(list.Servers) != 3 {
		t.Fatal("admin list:", string(body))
	}
	f.rights[ReadRight] = false
	if code, _ := f.call("user", "GET", "/api/cloud/servers", nil); code != 403 {
		t.Fatal("a person without View Cloud read servers")
	}
	// An empty list is [].
	f.rights[ReadRight] = true
	f.read = map[string]bool{}
	code, body = f.call("user", "GET", "/api/cloud/servers", nil)
	if code != 200 || !strings.Contains(string(body), `"servers":[]`) {
		t.Fatal("empty list:", string(body))
	}
}

// TestProviderFailure keeps the token out of a failing provider's answer,
// marks the connection failing, and alerts only after an hour.
func TestProviderFailure(t *testing.T) {
	f := newTest(t)
	hz := f.connect(Hetzner, false)
	f.fake.failAll, f.fake.errorText = true, "invalid token "+testToken+" for project"
	if err := f.m.syncConnection(f.ctx, hz.ID, false); err == nil {
		t.Fatal("a failing provider read as fine")
	}
	c, _ := f.m.connection(f.ctx, hz.ID)
	if c.State != "failing" || strings.Contains(c.Message, testToken) || !strings.Contains(c.Message, "••••") {
		t.Fatal("state:", c.State, c.Message)
	}
	if len(f.raised) != 0 {
		t.Fatal("alerted before an hour of failures")
	}
	f.advance(61 * time.Minute)
	_ = f.m.syncConnection(f.ctx, hz.ID, false)
	if len(f.raised) != 1 || f.raised[0].Type != alerts.CloudProvisioning || strings.Contains(f.raised[0].Message, testToken) {
		t.Fatal("alerts:", f.raised)
	}
	f.fake.failAll = false
	f.sync(hz.ID)
	if c, _ = f.m.connection(f.ctx, hz.ID); c.State != "ok" {
		t.Fatal("recovered state:", c.State)
	}
	f.noSecret(testToken)
}

// TestEndpointsFixed checks every real provider endpoint is a fixed HTTPS
// address at the provider, and the default client refuses private
// addresses and redirects.
func TestEndpointsFixed(t *testing.T) {
	want := map[string]string{Hetzner: "https://api.hetzner.cloud/v1", DigitalOcean: "https://api.digitalocean.com/v2"}
	for k, v := range want {
		if endpoints[k] != v {
			t.Fatalf("%s endpoint is %q", k, endpoints[k])
		}
	}
	c := guardedClient()
	if c.CheckRedirect == nil {
		t.Fatal("the provider client follows redirects")
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	defer srv.Close()
	if res, err := c.Get(srv.URL); err == nil {
		res.Body.Close()
		t.Fatal("the provider client reached a loopback address")
	}
}

// TestKillSwitchSettings turns the kill switch on without a sign-in and
// off only with one, and audits both.
func TestKillSwitchSettings(t *testing.T) {
	f := newTest(t)
	var s Settings
	code, body := f.call("admin", "GET", "/api/cloud/settings", nil)
	f.decode(code, 200, body, &s)
	if s.Paused || !s.ApproveCreate || !s.ApproveDestroy || s.EnrolMinutes != 20 {
		t.Fatal("defaults:", string(body))
	}
	s.Paused, s.PauseReason = true, "Bill shock"
	f.stepUp = false
	code, body = f.call("admin", "PUT", "/api/cloud/settings", s)
	f.decode(code, 200, body, &s)
	if !s.Paused || s.PausedBy != "kim-admin" {
		t.Fatal("paused:", string(body))
	}
	s.Paused = false
	if code, _ := f.call("admin", "PUT", "/api/cloud/settings", s); code != 403 {
		t.Fatal("the kill switch went off without a recent sign-in")
	}
	f.stepUp = true
	code, body = f.call("admin", "PUT", "/api/cloud/settings", s)
	f.decode(code, 200, body, &s)
	if code, _ := f.call("user", "PUT", "/api/cloud/settings", s); code != 403 {
		t.Fatal("a person changed the settings")
	}
	var n int
	_ = f.m.DB.QueryRow(f.ctx, `SELECT count(*) FROM audit WHERE action IN ('cloud.killswitch.on','cloud.killswitch.off')`).Scan(&n)
	if n != 2 {
		t.Fatal("kill switch audits:", n)
	}
}
