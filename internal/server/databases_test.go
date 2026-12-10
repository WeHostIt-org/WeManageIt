package server

import (
	"bufio"
	"bytes"
	"context"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"wemanageit/internal/modules/databases"
	"wemanageit/internal/platform"
	"wemanageit/internal/platform/valkey/valkeytest"
)

type dbInstance struct {
	ID, Name, Engine, Source, Status string
	HasLogin                         bool
	Revision                         int
	Setup                            *struct{ Commands []string }
}

type dbSample struct {
	Sample *struct {
		OK      bool
		Error   string
		Version string
		Role    string
		Gauges  map[string]float64
		Rates   map[string]*float64
	}
	Stale bool
}

// lockedBuffer collects Core's log while the test runs.
type lockedBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *lockedBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *lockedBuffer) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

// TestDatabases covers the Databases page's acceptance for DB1: an
// administrator sees Core's own PostgreSQL with a working sample, a
// PostgreSQL added by address is sampled once it has a login, the outbound
// guard applies, permissions decide who sees what, and the login's
// password never comes back in answers, the audit trail, live streams or
// the log.
func TestDatabases(t *testing.T) {
	logs := &lockedBuffer{}
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug})))
	t.Cleanup(func() { slog.SetDefault(old) })
	f := newInfraFixture(t, "databases", nil)

	var list []dbInstance
	f.decode(f.call(f.admin, "GET", "/api/databases", nil, 200), &list)
	if len(list) != 1 || list[0].ID != databases.CorePostgresID || list[0].Status != "core" || list[0].Engine != "postgres" {
		t.Fatalf("Core's own: %+v", list)
	}
	var core dbInstance
	f.decode(f.call(f.admin, "GET", "/api/databases/"+databases.CorePostgresID, nil, 200), &core)
	if core.Setup == nil || len(core.Setup.Commands) != 1 || !strings.HasPrefix(core.Setup.Commands[0], "GRANT pg_monitor TO ") {
		t.Fatalf("setup %+v", core.Setup)
	}
	var s dbSample
	s = dbSample{}
	f.decode(f.call(f.admin, "GET", "/api/databases/"+databases.CorePostgresID+"/sample", nil, 200), &s)
	if s.Stale || s.Sample == nil || !s.Sample.OK || s.Sample.Version == "" || s.Sample.Role != "primary" || s.Sample.Gauges["connections"] < 1 || s.Sample.Gauges["max_connections"] < 1 {
		t.Fatalf("Core's own sample: %+v", s.Sample)
	}

	// The test database again, added by address with a monitoring login
	// made as the setup says.
	raw, _ := url.Parse(os.Getenv("TEST_DATABASE_URL"))
	db := f.app.Audit.DB
	role := "wmi_mon_" + strings.ReplaceAll(platform.ID(), "-", "")[:12]
	password := "Monitor-" + strings.ReplaceAll(platform.ID(), "-", "")
	if _, err := db.Exec(f.ctx, `CREATE ROLE `+role+` LOGIN PASSWORD '`+password+`'`); err != nil {
		t.Skip("cannot create a login role: ", err)
	}
	t.Cleanup(func() { _, _ = db.Exec(context.Background(), `DROP ROLE IF EXISTS `+role) })
	if _, err := db.Exec(f.ctx, `GRANT pg_monitor TO `+role); err != nil {
		t.Fatal(err)
	}
	raw.User = url.UserPassword(role, password)
	port, _ := strconv.Atoi(raw.Port())
	if port == 0 {
		port = 5432
	}
	mode := raw.Query().Get("sslmode")
	if mode == "" || mode == "prefer" || mode == "allow" {
		mode = "disable"
	}
	input := map[string]any{"name": "Orders", "engine": "postgres", "host": raw.Hostname(), "port": port, "tlsMode": mode,
		"database": strings.TrimPrefix(raw.Path, "/"), "username": raw.User.Username(), "password": password}
	var saved struct {
		ID       string
		Revision int
	}
	f.decode(f.call(f.admin, "POST", "/api/databases", input, 200), &saved)
	// Private addresses need allowing: the outbound guard refuses them.
	s = dbSample{}
	f.decode(f.call(f.admin, "GET", "/api/databases/"+saved.ID+"/sample", nil, 200), &s)
	if !s.Stale || s.Sample == nil || s.Sample.OK || !strings.Contains(s.Sample.Error, "private") || len(s.Sample.Gauges) > 0 {
		t.Fatalf("guard: %+v", s.Sample)
	}
	input["allowPrivate"], input["revision"], input["password"] = true, saved.Revision, ""
	f.decode(f.call(f.admin, "PUT", "/api/databases/"+saved.ID, input, 200), &saved)
	s = dbSample{}
	f.decode(f.call(f.admin, "GET", "/api/databases/"+saved.ID+"/sample", nil, 200), &s)
	if s.Sample == nil || !s.Sample.OK || s.Sample.Gauges["connections"] < 1 {
		t.Fatalf("added: %+v", s.Sample)
	}
	// A stale revision is refused.
	f.call(f.admin, "PUT", "/api/databases/"+saved.ID, input, 409)

	// Permissions: a viewer sees nothing until granted read on one
	// instance, and never Core's own; changes stay with administrators.
	viewer := f.user("db-viewer", "viewer")
	f.call(viewer, "GET", "/api/databases", nil, 403)
	f.call(viewer, "GET", "/api/databases/"+saved.ID, nil, 403)
	var users []struct{ ID, Username string }
	f.decode(f.call(f.admin, "GET", "/api/users", nil, 200), &users)
	for _, u := range users {
		if u.Username == "db-viewer" {
			f.call(f.admin, "POST", "/api/iam/permissions", map[string]any{"principal": "user:" + u.ID, "kind": "database", "target": "*", "level": "write"}, 200)
		}
	}
	f.decode(f.call(viewer, "GET", "/api/databases", nil, 200), &list)
	if len(list) != 1 || list[0].ID != saved.ID || !list[0].HasLogin || list[0].Status != "monitored" {
		t.Fatalf("viewer's list: %+v", list)
	}
	var detail dbInstance
	f.decode(f.call(viewer, "GET", "/api/databases/"+saved.ID, nil, 200), &detail)
	if detail.Setup != nil {
		t.Fatal("setup is for administrators")
	}
	f.call(viewer, "GET", "/api/databases/"+databases.CorePostgresID, nil, 404)
	f.call(viewer, "GET", "/api/databases/"+databases.CorePostgresID+"/live", nil, 404)
	input["revision"] = saved.Revision
	f.call(viewer, "PUT", "/api/databases/"+saved.ID, input, 403)
	f.call(viewer, "DELETE", "/api/databases/"+saved.ID, nil, 403)
	f.call(viewer, "PUT", "/api/databases/settings", map[string]int{"backgroundSeconds": 30, "revision": 1}, 403)

	// The live stream opens with the recent samples, then samples.
	live := f.stream(viewer, "/api/databases/"+saved.ID+"/live?interval=1", 2)
	if !strings.Contains(live, "event: open") || !strings.Contains(live, "event: sample") || !strings.Contains(live, `"sensitive":false`) {
		t.Fatalf("live: %s", live)
	}
	f.call(viewer, "GET", "/api/databases/"+saved.ID+"/live?interval=9", nil, 400)

	// Settings and removal.
	var settings databases.Settings
	f.decode(f.call(f.admin, "GET", "/api/databases/settings", nil, 200), &settings)
	if settings.BackgroundSeconds != 15 {
		t.Fatalf("default %+v", settings)
	}
	f.call(f.admin, "PUT", "/api/databases/settings", map[string]int{"backgroundSeconds": 2, "revision": settings.Revision}, 400)
	f.call(f.admin, "PUT", "/api/databases/settings", map[string]int{"backgroundSeconds": 30, "revision": settings.Revision}, 200)
	f.call(f.admin, "DELETE", "/api/databases/"+databases.CorePostgresID, nil, 409)

	// The password never leaves Core.
	seen := map[string]string{
		"list":   string(f.call(f.admin, "GET", "/api/databases", nil, 200)),
		"detail": string(f.call(f.admin, "GET", "/api/databases/"+saved.ID, nil, 200)),
		"sample": string(f.call(f.admin, "GET", "/api/databases/"+saved.ID+"/sample", nil, 200)),
		"audit":  string(f.call(f.admin, "GET", "/api/audit", nil, 200)),
		"live":   live,
		"log":    logs.String(),
	}
	var stored string
	_ = db.QueryRow(f.ctx, `SELECT password FROM database_instances WHERE id::text=$1`, saved.ID).Scan(&stored)
	seen["stored"] = stored
	for where, text := range seen {
		if strings.Contains(text, password) {
			t.Errorf("the password appears in the %s", where)
		}
	}
	if !strings.Contains(seen["audit"], "databases.add") || !strings.Contains(seen["audit"], "databases.update") || !strings.Contains(seen["audit"], "databases.settings") {
		t.Error("changes are not audited")
	}
	f.call(f.admin, "DELETE", "/api/databases/"+saved.ID, nil, 200)
	f.call(f.admin, "GET", "/api/databases/"+saved.ID, nil, 404)
}

// TestDatabasesValkeyLive covers DB3's acceptance against the fake Valkey:
// a Valkey added by address shows commands, clients, the slow log and
// pub/sub to a watcher; a deliberately slow command appears in the slow log;
// a viewer without the sensitive right gets no arguments, addresses or
// channel names on either route; and serving them raw is audited without
// the text.
func TestDatabasesValkeyLive(t *testing.T) {
	f := newInfraFixture(t, "databases", nil)
	srv := valkeytest.Start(t, "valkey-monitor-secret-42")
	secret := "card-4111-1111-1111-1111"
	srv.Slow(120000, "10.20.30.40:5000", "billing", "SET", "customer:9:card", secret)
	host, p, _ := net.SplitHostPort(srv.Addr)
	port, _ := strconv.Atoi(p)
	var saved struct{ ID string }
	f.decode(f.call(f.admin, "POST", "/api/databases", map[string]any{"name": "Cache", "engine": "valkey", "host": host, "port": port, "tlsMode": "disable",
		"allowPrivate": true, "username": "default", "password": srv.Password}, 200), &saved)
	type valkeyView struct {
		Sample *struct {
			OK     bool
			Valkey *databases.ValkeyDetail
		}
	}
	var v valkeyView
	f.decode(f.call(f.admin, "GET", "/api/databases/"+saved.ID+"/sample", nil, 200), &v)
	if v.Sample == nil || !v.Sample.OK || v.Sample.Valkey == nil {
		t.Fatalf("sample %+v", v.Sample)
	}
	d := v.Sample.Valkey
	if len(d.SlowLog.Entries) != 1 || d.SlowLog.Entries[0].DurationMicros != 120000 || d.SlowLog.Entries[0].Args[1] != secret || d.SlowLog.Entries[0].Client != "10.20.30.40:5000" {
		t.Fatalf("slow log %+v", d.SlowLog)
	}
	if len(d.Commands) == 0 {
		t.Fatalf("detail %+v", d)
	}
	audit := string(f.call(f.admin, "GET", "/api/audit", nil, 200))
	if !strings.Contains(audit, "databases.query_text") || strings.Contains(audit, secret) {
		t.Fatal("raw arguments are not audited, or the audit holds them")
	}
	viewer := f.user("cache-viewer", "viewer")
	var users []struct{ ID, Username string }
	f.decode(f.call(f.admin, "GET", "/api/users", nil, 200), &users)
	for _, u := range users {
		if u.Username == "cache-viewer" {
			f.call(f.admin, "POST", "/api/iam/permissions", map[string]any{"principal": "user:" + u.ID, "kind": "database", "target": saved.ID, "level": "read"}, 200)
		}
	}
	body := string(f.call(viewer, "GET", "/api/databases/"+saved.ID+"/sample", nil, 200))
	live := f.stream(viewer, "/api/databases/"+saved.ID+"/live?interval=1", 1)
	for where, text := range map[string]string{"sample": body, "live": live} {
		for _, s := range []string{secret, "customer:9", "10.20.30.40", srv.Password} {
			if strings.Contains(text, s) {
				t.Errorf("%s reached a viewer without the right in the %s", s, where)
			}
		}
		if !strings.Contains(text, `"argsMasked":true`) {
			t.Errorf("the %s does not say the arguments are masked", where)
		}
	}

	// The starter alert rules are off until turned on, kept with the
	// settings, checked, and left alone by a change that leaves them out.
	var settings databases.Settings
	f.decode(f.call(f.admin, "GET", "/api/databases/settings", nil, 200), &settings)
	if r := settings.AlertRules; r == nil || r.Memory || r.Connections || r.MemoryPercent != 80 {
		t.Fatalf("default rules %+v", r)
	}
	rules := *settings.AlertRules
	rules.Memory, rules.MemoryPercent = true, 0
	f.call(f.admin, "PUT", "/api/databases/settings", map[string]any{"backgroundSeconds": 15, "alertRules": rules, "revision": settings.Revision}, 400)
	rules.MemoryPercent = 70
	f.call(viewer, "PUT", "/api/databases/settings", map[string]any{"backgroundSeconds": 15, "alertRules": rules, "revision": settings.Revision}, 403)
	f.decode(f.call(f.admin, "PUT", "/api/databases/settings", map[string]any{"backgroundSeconds": 15, "alertRules": rules, "revision": settings.Revision}, 200), &settings)
	f.decode(f.call(f.admin, "PUT", "/api/databases/settings", map[string]any{"backgroundSeconds": 20, "revision": settings.Revision}, 200), &settings)
	if r := settings.AlertRules; r == nil || !r.Memory || r.MemoryPercent != 70 || settings.BackgroundSeconds != 20 {
		t.Fatalf("saved rules %+v", settings)
	}
}

// stream reads a server-sent event stream until it has n events named
// sample, or 15 seconds pass.
func (f *infraFixture) stream(c *http.Client, path string, n int) string {
	f.t.Helper()
	ctx, cancel := context.WithTimeout(f.ctx, 15*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, "GET", f.srv.URL+path, nil)
	res, err := c.Do(req)
	if err != nil {
		f.t.Fatal(err)
	}
	defer res.Body.Close()
	if res.StatusCode != 200 || res.Header.Get("Content-Type") != "text/event-stream" {
		f.t.Fatalf("%s: %d %s", path, res.StatusCode, res.Header.Get("Content-Type"))
	}
	var out strings.Builder
	sc := bufio.NewScanner(res.Body)
	sc.Buffer(make([]byte, 1<<20), 1<<20)
	for got := 0; got < n && sc.Scan(); {
		line := sc.Text()
		out.WriteString(line + "\n")
		if line == "event: sample" {
			got++
		}
	}
	// The data line of the last sample.
	if sc.Scan() {
		out.WriteString(sc.Text() + "\n")
	}
	return out.String()
}
