package firewall

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"wemanageit/internal/agentprotocol"
	"wemanageit/internal/platform"
)

// TestTruncatedPrefix keeps /24 of IPv4 and /48 of IPv6.
func TestTruncatedPrefix(t *testing.T) {
	for in, want := range map[string]string{
		"203.0.113.77":            "203.0.113.0/24",
		"::ffff:198.51.100.9":     "198.51.100.0/24",
		"2001:db8:1234:5678::1":   "2001:db8:1234::/48",
		"203.0.113.128/25":        "203.0.113.0/24",
		"2001:db8:abcd:ff00::/56": "2001:db8:abcd::/48",
	} {
		p, err := TruncatedPrefix(in)
		if err != nil || p.String() != want {
			t.Errorf("%s: %v %v, want %s", in, p, err, want)
		}
	}
	if _, err := TruncatedPrefix("not an address"); err == nil {
		t.Error("garbage truncated")
	}
}

// TestSettingsValidate keeps the full-address period at 30 days at most and
// the mirror on HTTPS.
func TestSettingsValidate(t *testing.T) {
	s := defaultSettings()
	if err := s.validate(); err != nil {
		t.Fatal(err)
	}
	for name, change := range map[string]func(*Settings){
		"full days over 30":  func(s *Settings) { s.FullIPDays = 31 },
		"background too low": func(s *Settings) { s.BackgroundSeconds = 5 },
		"event days":         func(s *Settings) { s.EventDays = 2 },
		"budget":             func(s *Settings) { s.EventsPerMinute = 1 },
		"unknown source":     func(s *Settings) { s.Sources = map[string]bool{"nope": true} },
		"http mirror":        func(s *Settings) { s.GeoIPMirror = "http://mirror.example/geo" },
		"mirror with user":   func(s *Settings) { s.GeoIPMirror = "https://u:p@mirror.example/geo" },
	} {
		c := defaultSettings()
		change(&c)
		if c.validate() == nil {
			t.Errorf("%s accepted", name)
		}
	}
	s.Sources = map[string]bool{"crowdsec": false}
	if s.SourceOn("crowdsec") || !s.SourceOn("fail2ban") {
		t.Error("source switches")
	}
}

// TestMergeBlocks merges sources per address and de-duplicates.
func TestMergeBlocks(t *testing.T) {
	list := []Block{
		{Address: "203.0.113.5/32", Source: "host_fw", EnvironmentID: "a", Server: "web-1", Detail: "nftables input"},
		{Address: "203.0.113.5", Source: "fail2ban", EnvironmentID: "a", Server: "web-1", Detail: "jail sshd"},
		{Address: "203.0.113.5", Source: "fail2ban", EnvironmentID: "b", Server: "web-2", Detail: "jail sshd"},
		{Address: "203.0.113.5", Source: "fail2ban", EnvironmentID: "b", Server: "web-2", Detail: "jail sshd"},
		{Address: "198.51.100.0/24", Source: "crowdsec", EnvironmentID: "a", Server: "web-1", Detail: "scenario"},
	}
	m := mergeBlocks(list)
	if len(m) != 2 || m[0].Address != "203.0.113.5" || m[0].Servers != 2 || len(m[0].Places) != 3 || strings.Join(m[0].Sources, ",") != "fail2ban,host_fw" {
		t.Fatalf("merged %+v", m)
	}
	q, _ := parseQuery("198.51.100.7")
	if !covered("198.51.100.0/24", q) || covered("203.0.113.5", q) {
		t.Fatal("range search")
	}
}

// TestHostBlocks takes drop and reject rules on incoming traffic from one
// address or range, and set members, but not accepts or any-source drops.
func TestHostBlocks(t *testing.T) {
	rules := []agentprotocol.FirewallRule{
		{Engine: "nftables", Chain: "input", Direction: "in", Action: "drop", Source: "203.0.113.9"},
		{Engine: "nftables", Chain: "input", Direction: "in", Action: "drop", Set: "blocklist", Members: []string{"198.51.100.0/24", "192.0.2.1"}},
		{Engine: "nftables", Chain: "input", Direction: "in", Action: "accept", Source: "192.0.2.50"},
		{Engine: "nftables", Chain: "input", Direction: "in", Action: "drop", Source: "0.0.0.0/0"},
		{Engine: "nftables", Chain: "output", Direction: "out", Action: "reject", Source: "192.0.2.60"},
	}
	b := hostBlocks("e", "web-1", rules)
	if len(b) != 3 || b[0].Address != "203.0.113.9" || b[1].Detail != "nftables input set blocklist" {
		t.Fatalf("blocks %+v", b)
	}
}

func gz(s string) []byte {
	var b bytes.Buffer
	w := gzip.NewWriter(&b)
	w.Write([]byte(s))
	w.Close()
	return b.Bytes()
}

const countryCSV = "1.0.0.0,1.0.0.255,AU\n203.0.113.0,203.0.113.255,NL\n2001:db8::,2001:db8:ffff:ffff:ffff:ffff:ffff:ffff,DE\nbad,row,XX\n"
const asnCSV = "203.0.113.0,203.0.113.255,64500,\"Example Net, B.V.\"\n198.51.100.0,198.51.100.255,AS64501,Other\n"

// TestGeoCSV reads DB-IP's Lite CSVs, skipping rows that do not read.
func TestGeoCSV(t *testing.T) {
	c, err := gunzipCSV(gz(countryCSV), "country")
	if err != nil || len(c) != 3 {
		t.Fatalf("country %v %v", c, err)
	}
	a, err := gunzipCSV(gz(asnCSV), "asn")
	if err != nil || len(a) != 2 {
		t.Fatalf("asn %v %v", a, err)
	}
	g := &geoDB{country: c, asn: a}
	cc, asn, org := g.lookup(netip.MustParseAddr("203.0.113.40"))
	if cc != "NL" || asn != 64500 || org != "Example Net, B.V." {
		t.Fatalf("lookup %s %d %s", cc, asn, org)
	}
	if cc, _, _ := g.lookup(netip.MustParseAddr("2001:db8::1")); cc != "DE" {
		t.Fatalf("v6 %s", cc)
	}
	if cc, asn, _ := g.lookup(netip.MustParseAddr("9.9.9.9")); cc != "" || asn != 0 {
		t.Fatal("unknown address found")
	}
}

type fixture struct {
	t     *testing.T
	ctx   context.Context
	m     *Module
	mux   *http.ServeMux
	env   string
	mu    sync.Mutex
	now   time.Time
	state agentprotocol.FirewallState
	reads int
	asked []agentprotocol.FirewallStateRequest
}

func newFixture(t *testing.T) *fixture {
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
	schema := "firewall_test_" + strings.ReplaceAll(platform.ID(), "-", "")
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
CREATE TABLE IF NOT EXISTS host_management(environment_id uuid PRIMARY KEY REFERENCES environments(id) ON DELETE CASCADE,enabled boolean NOT NULL DEFAULT false,updated_at timestamptz NOT NULL DEFAULT now());
CREATE TABLE IF NOT EXISTS agents(id text PRIMARY KEY,last_seen timestamptz NOT NULL DEFAULT now(),revoked boolean NOT NULL DEFAULT false);`); err != nil {
		t.Fatal(err)
	}
	m, err := New(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = New(ctx, db); err != nil {
		t.Fatal("schema is not idempotent:", err)
	}
	f := &fixture{t: t, ctx: ctx, m: m, mux: http.NewServeMux(), env: platform.ID(), now: time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)}
	if _, err = db.Exec(ctx, `INSERT INTO environments(id,name,endpoint) VALUES($1,'web-1','agent://agent-1')`, f.env); err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(ctx, `INSERT INTO host_management(environment_id,enabled) VALUES($1,true)`, f.env); err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(ctx, `INSERT INTO agents(id) VALUES('agent-1')`); err != nil {
		t.Fatal(err)
	}
	m.Now = func() time.Time { f.mu.Lock(); defer f.mu.Unlock(); return f.now }
	m.State = func(_ context.Context, agent string, in agentprotocol.FirewallStateRequest) (agentprotocol.FirewallState, error) {
		f.mu.Lock()
		defer f.mu.Unlock()
		if agent != "agent-1" {
			t.Errorf("agent %q", agent)
		}
		f.reads++
		f.asked = append(f.asked, in)
		st := f.state
		st.CheckedAt = f.now
		return st, nil
	}
	m.Register(f.mux)
	return f
}

func (f *fixture) advance(d time.Duration) {
	f.mu.Lock()
	f.now = f.now.Add(d)
	f.mu.Unlock()
	f.m.forgetSettings()
}

func (f *fixture) call(role, method, path string, body any) (int, []byte) {
	f.t.Helper()
	var reader *bytes.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		reader = bytes.NewReader(b)
	} else {
		reader = bytes.NewReader(nil)
	}
	req := httptest.NewRequest(method, path, reader)
	req = req.WithContext(platform.WithUser(f.ctx, platform.User{ID: platform.ID(), Username: "kim", Role: role}))
	w := httptest.NewRecorder()
	f.mux.ServeHTTP(w, req)
	return w.Code, w.Body.Bytes()
}

func baseState() agentprotocol.FirewallState {
	return agentprotocol.FirewallState{State: agentprotocol.FirewallOK, Controlling: "ufw", Digest: "d1", LogCursor: "var/log/ufw.log|1|100", LogSource: "var/log/ufw.log",
		Engines: []agentprotocol.FirewallEngine{{ID: "ufw", State: "ok", Version: "0.36.2", Rules: 2}, {ID: "nftables", State: "ok", Version: "1.0.9", Rules: 4}},
		Rules: []agentprotocol.FirewallRule{
			{Engine: "ufw", Chain: "ufw-user-input", Direction: "in", Action: "accept", Proto: "tcp", Ports: "22", Expressed: true},
			{Engine: "ufw", Chain: "ufw-user-input", Direction: "in", Action: "drop", Source: "203.0.113.9", Expressed: true},
		},
		Conflicts: []string{"Docker publishes port 8080, which bypasses UFW"},
		Events: []agentprotocol.FirewallEvent{
			{At: time.Date(2026, 12, 1, 11, 59, 0, 0, time.UTC), Action: "block", Rule: "UFW BLOCK", Source: "203.0.113.77", Destination: "192.0.2.10", Port: 23, Proto: "TCP"},
		},
	}
}

// TestReadAndEvents reads a Server, keeps its rules, writes log lines as
// events, notes a ruleset change, and serves the views to the right people.
func TestReadAndEvents(t *testing.T) {
	f := newFixture(t)
	f.state = baseState()
	code, body := f.call("viewer", "POST", "/api/environments/"+f.env+"/firewall/refresh", nil)
	if code != 200 {
		t.Fatalf("refresh %d %s", code, body)
	}
	var v HostView
	json.Unmarshal(body, &v)
	if v.State != "ok" || v.Controlling != "ufw" || len(v.RuleList) != 2 || len(v.Conflicts) != 1 || len(v.Recent) != 1 || v.Recent[0].SrcIP != "203.0.113.77" {
		t.Fatalf("view %+v", v)
	}
	// The cursor goes back to the agent; log reading follows the settings.
	f.advance(10 * time.Second)
	f.state.Events, f.state.Digest = nil, "d2"
	f.call("viewer", "POST", "/api/environments/"+f.env+"/firewall/refresh", nil)
	if len(f.asked) != 2 || f.asked[1].LogCursor != "var/log/ufw.log|1|100" || !f.asked[1].Logs {
		t.Fatalf("requests %+v", f.asked)
	}
	var changes int
	f.m.DB.QueryRow(f.ctx, `SELECT count(*) FROM sec_events WHERE action='ruleset_changed'`).Scan(&changes)
	if changes != 1 {
		t.Fatalf("ruleset changes %d", changes)
	}
	// A failed read keeps the rules and says why.
	f.mu.Lock()
	f.state = agentprotocol.FirewallState{State: agentprotocol.FirewallUnavailable, Message: "The agent runs in its own network namespace"}
	f.mu.Unlock()
	f.advance(10 * time.Second)
	_, body = f.call("viewer", "POST", "/api/environments/"+f.env+"/firewall/refresh", nil)
	json.Unmarshal(body, &v)
	if v.State != "unavailable" || len(v.RuleList) != 2 || !strings.Contains(v.Message, "namespace") {
		t.Fatalf("after failure %+v", v)
	}
	// Live: a view older than max reads again; a fresh one does not.
	f.state = baseState()
	f.state.Events = nil
	f.advance(2 * time.Minute)
	before := f.reads
	code, body = f.call("viewer", "GET", "/api/environments/"+f.env+"/firewall?live=1&max=2", nil)
	if code != 200 || f.reads != before+1 {
		t.Fatalf("live read %d reads %d->%d %s", code, before, f.reads, body)
	}
	f.call("viewer", "GET", "/api/environments/"+f.env+"/firewall?live=1&max=2", nil)
	if f.reads != before+1 {
		t.Fatal("fresh data read again")
	}
	// Overview, blocks and events.
	code, body = f.call("viewer", "GET", "/api/firewall", nil)
	var o Overview
	json.Unmarshal(body, &o)
	if code != 200 || len(o.Servers) != 1 || o.Reading != 1 || o.Conflicts != 1 || o.Blocked != 1 || len(o.Hourly) != 24 || o.Events24h < 2 {
		t.Fatalf("overview %d %+v", code, o)
	}
	code, body = f.call("viewer", "GET", "/api/firewall/blocks?q=203.0.113.0/24", nil)
	var bv BlocksView
	json.Unmarshal(body, &bv)
	if code != 200 || len(bv.Blocks) != 1 || bv.Blocks[0].Address != "203.0.113.9" {
		t.Fatalf("blocks %d %s", code, body)
	}
	code, body = f.call("viewer", "GET", "/api/firewall/events?q=203.0.113.77", nil)
	var ev []Event
	json.Unmarshal(body, &ev)
	if code != 200 || len(ev) != 1 || ev[0].Server != "web-1" {
		t.Fatalf("events %d %s", code, body)
	}
	// Someone who may not read the Server sees none of it.
	f.m.CanRead = func(context.Context, string, string, string) bool { return false }
	_, body = f.call("viewer", "GET", "/api/firewall", nil)
	json.Unmarshal(body, &o)
	if len(o.Servers) != 0 || o.Blocked != 0 || len(o.Recent) != 0 {
		t.Fatalf("hidden overview %+v", o)
	}
	_, body = f.call("viewer", "GET", "/api/firewall/events", nil)
	if string(bytes.TrimSpace(body)) != "[]" {
		t.Fatalf("hidden events %s", body)
	}
	if code, _ = f.call("viewer", "GET", "/api/firewall/events?environment="+f.env, nil); code != 403 {
		t.Fatalf("hidden server's events %d", code)
	}
}

// TestFullAddressRetention keeps whole addresses for the full-address
// period (30 days), then stores them truncated: old events on ingest, and
// stored events when the period passes.
func TestFullAddressRetention(t *testing.T) {
	f := newFixture(t)
	now := f.m.now()
	n, err := f.m.Ingest(f.ctx, "crowdsec", []Event{
		{At: now.Add(-time.Hour), Action: "ban", SrcIP: "203.0.113.77", DstIP: "2001:db8:1234:5678::1", Rule: "ssh-bf", EnvironmentID: f.env, Ref: "a"},
		{At: now.Add(-31 * 24 * time.Hour), Action: "ban", SrcIP: "198.51.100.23", Rule: "old", EnvironmentID: f.env, Ref: "b"},
		{At: now.Add(-time.Hour), Action: "ban", SrcIP: "203.0.113.77", Rule: "ssh-bf", EnvironmentID: f.env, Ref: "a"},
	})
	if err != nil || n != 2 {
		t.Fatalf("ingest %d %v", n, err)
	}
	addr := func(rule string) (string, string, bool) {
		var src, dst string
		var trunc bool
		f.m.DB.QueryRow(f.ctx, `SELECT COALESCE(CASE WHEN masklen(src_ip) IN (32,128) THEN host(src_ip) ELSE src_ip::text END,''),COALESCE(CASE WHEN masklen(dst_ip) IN (32,128) THEN host(dst_ip) ELSE dst_ip::text END,''),ip_truncated FROM sec_events WHERE rule=$1`, rule).Scan(&src, &dst, &trunc)
		return src, dst, trunc
	}
	if src, dst, trunc := addr("ssh-bf"); src != "203.0.113.77" || dst != "2001:db8:1234:5678::1" || trunc {
		t.Fatalf("recent %s %s %v", src, dst, trunc)
	}
	if src, _, trunc := addr("old"); src != "198.51.100.0/24" || !trunc {
		t.Fatalf("old on ingest %s %v", src, trunc)
	}
	// 29 days later the addresses are still whole; after 30 they are not.
	f.advance(29 * 24 * time.Hour)
	s, _ := f.m.Settings(f.ctx)
	if n, _ := f.m.truncateOld(f.ctx, s); n != 0 {
		t.Fatalf("truncated %d at 29 days", n)
	}
	f.advance(2 * 24 * time.Hour)
	if n, err := f.m.truncateOld(f.ctx, s); n != 1 || err != nil {
		t.Fatalf("truncated %d %v", n, err)
	}
	if src, dst, trunc := addr("ssh-bf"); src != "203.0.113.0/24" || dst != "2001:db8:1234::/48" || !trunc {
		t.Fatalf("after 30 days %s %s %v", src, dst, trunc)
	}
	// The views show the network, and a search inside it still finds it.
	_, body := f.call("admin", "GET", "/api/firewall/events?q=203.0.113.5", nil)
	var ev []Event
	json.Unmarshal(body, &ev)
	if len(ev) != 1 || ev[0].SrcIP != "203.0.113.0/24" || !ev[0].Truncated {
		t.Fatalf("events %s", body)
	}
	// A shorter period from the settings applies too.
	s.FullIPDays = 1
	f.m.Ingest(f.ctx, "crowdsec", []Event{{At: f.m.now().Add(-2 * 24 * time.Hour), Action: "ban", SrcIP: "192.0.2.200", Rule: "short", Ref: "c"}})
	if n, err := f.m.truncateOld(f.ctx, s); n != 1 || err != nil {
		t.Fatalf("1-day period truncated %d %v", n, err)
	}
	if src, _, trunc := addr("short"); src != "192.0.2.0/24" || !trunc {
		t.Fatalf("1-day period %s %v", src, trunc)
	}
	// Retention removes events past EventDays.
	s.EventDays = 7
	if err := f.m.prune(f.ctx, s); err != nil {
		t.Fatal(err)
	}
	var left int
	f.m.DB.QueryRow(f.ctx, `SELECT count(*) FROM sec_events`).Scan(&left)
	if left != 1 {
		t.Fatalf("%d events left after retention, want the 2-day-old one", left)
	}
}

// TestSampling keeps a source within its budget, each kept event carrying
// the weight of those left out, and honours the per-source switch.
func TestSampling(t *testing.T) {
	f := newFixture(t)
	s, _ := f.m.Settings(f.ctx)
	s.EventsPerMinute = 100
	events := make([]Event, 1000)
	for i := range events {
		events[i] = Event{At: f.m.now(), Action: "block", SrcIP: "203.0.113.1", EnvironmentID: f.env}
	}
	tx, _ := f.m.DB.Begin(f.ctx)
	n, err := f.m.write(f.ctx, tx, s, "host_fw", events)
	tx.Commit(f.ctx)
	if err != nil || n != 100 {
		t.Fatalf("kept %d %v", n, err)
	}
	var total int
	f.m.DB.QueryRow(f.ctx, `SELECT sum(weight) FROM sec_events`).Scan(&total)
	if total != 1000 {
		t.Fatalf("weight %d", total)
	}
	// Saving a source off stops it.
	code, body := f.call("admin", "PUT", "/api/firewall/settings", map[string]any{"live": true, "backgroundSeconds": 60, "readLogs": true, "eventDays": 90, "fullIpDays": 30, "eventsPerMinute": 6000, "sources": map[string]bool{"crowdsec": false}, "version": 0})
	if code != 200 {
		t.Fatalf("save %d %s", code, body)
	}
	if _, err := f.m.Ingest(f.ctx, "crowdsec", events[:1]); err != ErrSourceOff {
		t.Fatalf("off source %v", err)
	}
	if _, err := f.m.Ingest(f.ctx, "elsewhere", events[:1]); err == nil {
		t.Fatal("unknown source accepted")
	}
}

// TestSettingsHTTP saves with the version, refuses a stale one and
// non-administrators, and audits.
func TestSettingsHTTP(t *testing.T) {
	f := newFixture(t)
	in := defaultSettings()
	if code, _ := f.call("operator", "PUT", "/api/firewall/settings", in); code != 403 {
		t.Fatalf("operator saved %d", code)
	}
	in.FullIPDays = 45
	if code, _ := f.call("admin", "PUT", "/api/firewall/settings", in); code != 400 {
		t.Fatalf("45 days %d", code)
	}
	in.FullIPDays, in.BackgroundSeconds = 14, 120
	code, body := f.call("admin", "PUT", "/api/firewall/settings", in)
	if code != 200 {
		t.Fatalf("save %d %s", code, body)
	}
	if code, _ = f.call("admin", "PUT", "/api/firewall/settings", in); code != 409 {
		t.Fatalf("stale version %d", code)
	}
	_, body = f.call("admin", "GET", "/api/firewall/settings", nil)
	var v SettingsView
	json.Unmarshal(body, &v)
	if v.Version != 1 || v.FullIPDays != 14 || v.BackgroundSeconds != 120 {
		t.Fatalf("settings %s", body)
	}
	var audits int
	f.m.DB.QueryRow(f.ctx, `SELECT count(*) FROM audit WHERE action='firewall.settings'`).Scan(&audits)
	if audits != 1 {
		t.Fatalf("audits %d", audits)
	}
}

// TestGeoUpdate downloads both databases (last month's when this month's
// is missing), keeps them and enriches new events.
func TestGeoUpdate(t *testing.T) {
	f := newFixture(t)
	var asked []string
	f.m.Fetch = func(_ context.Context, u string) ([]byte, error) {
		asked = append(asked, u)
		switch {
		case strings.HasSuffix(u, "dbip-country-lite-2026-12.csv.gz"):
			return nil, os.ErrNotExist
		case strings.Contains(u, "country"):
			return gz(countryCSV), nil
		}
		return gz(asnCSV), nil
	}
	if code, _ := f.call("admin", "POST", "/api/firewall/geoip/update", nil); code != 502 {
		t.Fatalf("GeoIP off %d", code)
	}
	in := defaultSettings()
	in.GeoIP, in.GeoIPMirror = true, "https://mirror.example/dbip"
	// Turning GeoIP on starts a download in the background; this test
	// downloads itself.
	f.m.DB.Exec(f.ctx, `INSERT INTO settings(key,value) VALUES('firewall',$1)`, in)
	f.m.forgetSettings()
	code, body := f.call("admin", "POST", "/api/firewall/geoip/update", nil)
	if code != 200 {
		t.Fatalf("update %d %s", code, body)
	}
	if asked[0] != "https://mirror.example/dbip/dbip-country-lite-2026-12.csv.gz" || !strings.HasSuffix(asked[1], "country-lite-2026-11.csv.gz") {
		t.Fatalf("asked %v", asked)
	}
	var st []GeoStatus
	json.Unmarshal(body, &st)
	if len(st) != 2 || st[0].Kind != "country" || st[0].Release != "2026-11" || st[0].Licence != "CC BY 4.0" {
		t.Fatalf("status %s", body)
	}
	f.m.Ingest(f.ctx, "crowdsec", []Event{{At: f.m.now(), Action: "ban", SrcIP: "203.0.113.40", Ref: "geo"}})
	var cc, org string
	var asn int64
	f.m.DB.QueryRow(f.ctx, `SELECT geo,asn,as_org FROM sec_events WHERE ref='geo'`).Scan(&cc, &asn, &org)
	if cc != "NL" || asn != 64500 || org != "Example Net, B.V." {
		t.Fatalf("enriched %s %d %s", cc, asn, org)
	}
}

// TestFail2banSource reads Fail2ban's bans and history read-only.
func TestFail2banSource(t *testing.T) {
	f := newFixture(t)
	if _, err := f.m.DB.Exec(f.ctx, `CREATE TABLE fail2ban_bans(environment_id uuid,jail text,address inet,first_seen timestamptz,banned_at timestamptz,ends_at timestamptz);
CREATE TABLE fail2ban_events(id bigserial PRIMARY KEY,environment_id uuid,jail text,address inet,kind text,at timestamptz)`); err != nil {
		t.Fatal(err)
	}
	if _, err := f.m.DB.Exec(f.ctx, `INSERT INTO fail2ban_bans VALUES($1,'sshd','203.0.113.9',now(),now(),NULL)`, f.env); err != nil {
		t.Fatal(err)
	}
	if _, err := f.m.DB.Exec(f.ctx, `INSERT INTO fail2ban_events(environment_id,jail,address,kind,at) VALUES($1,'sshd','203.0.113.9','ban',$2),($1,'sshd','203.0.113.9','gone',$2)`, f.env, f.m.now()); err != nil {
		t.Fatal(err)
	}
	f.m.AddBlockSource(Fail2banBlocks(f.m.DB))
	f.m.AddEventSource(Fail2banEvents(f.m.DB))
	f.m.pullSources(f.ctx)
	f.m.pullSources(f.ctx)
	var n int
	f.m.DB.QueryRow(f.ctx, `SELECT count(*) FROM sec_events WHERE source='fail2ban'`).Scan(&n)
	if n != 2 {
		t.Fatalf("fail2ban events %d", n)
	}
	_, body := f.call("admin", "GET", "/api/firewall/blocks", nil)
	var bv BlocksView
	json.Unmarshal(body, &bv)
	if len(bv.Blocks) != 1 || bv.Blocks[0].Sources[0] != "fail2ban" || len(bv.Sources) != 2 {
		t.Fatalf("blocks %s", body)
	}
}
