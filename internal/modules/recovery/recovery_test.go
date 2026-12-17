package recovery

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"wemanageit/internal/modules/alerts"
	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
)

type fixture struct {
	t      *testing.T
	ctx    context.Context
	db     *pgxpool.Pool
	m      *Module
	mux    *http.ServeMux
	rights map[string]map[string]bool // user ID -> rights
	hidden map[string]bool            // service keys hidden from non-admins
	raised map[string]alerts.Event
	open   map[string]bool
	hosts  int
	hostFn func() ([]HostData, error)
}

const (
	srvA = "00000000-0000-0000-0000-00000000000a"
	srvB = "00000000-0000-0000-0000-00000000000b"
	srvC = "00000000-0000-0000-0000-00000000000c"
)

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
	schema := "recovery_test_" + strings.ReplaceAll(platform.ID(), "-", "")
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
	for _, sql := range []string{
		`CREATE TABLE IF NOT EXISTS module_migrations(module text NOT NULL,version integer NOT NULL,PRIMARY KEY(module,version))`,
		`CREATE TABLE IF NOT EXISTS environments(id uuid PRIMARY KEY,name text NOT NULL,endpoint text NOT NULL DEFAULT '',kind text NOT NULL DEFAULT 'docker')`,
		`ALTER TABLE environments ADD COLUMN IF NOT EXISTS tenant_id bigint NOT NULL DEFAULT 1`,
		`CREATE TABLE IF NOT EXISTS audit(id bigserial PRIMARY KEY,at timestamptz NOT NULL DEFAULT now(),actor text,actor_id text,action text,resource text,outcome text,category text,address text,details jsonb)`,
		`INSERT INTO environments(id,name,endpoint) VALUES('` + srvA + `','alpha','agent://a'),('` + srvB + `','bravo','agent://b'),('` + srvC + `','charlie','tcp://c:2376')`,
		`INSERT INTO environments(id,name,endpoint,tenant_id) VALUES('00000000-0000-0000-0000-0000000000dd','other tenant','agent://d',2)`,
	} {
		if _, err := db.Exec(ctx, sql); err != nil {
			t.Fatal(err)
		}
	}
	m, err := New(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := New(ctx, db); err != nil {
		t.Fatal("migrations are not idempotent:", err)
	}
	f := &fixture{t: t, ctx: ctx, db: db, m: m, mux: http.NewServeMux(), rights: map[string]map[string]bool{}, hidden: map[string]bool{},
		raised: map[string]alerts.Event{}, open: map[string]bool{}}
	now := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)
	m.now = func() time.Time { return now }
	m.HasRight = func(_ context.Context, userID, right string) bool { return f.rights[userID][right] }
	m.Viewer = func(_ context.Context, u platform.User) Seer {
		admin := u.Role == "admin"
		return Seer{Admin: admin,
			Service:   func(s ServiceFacts) bool { return admin || !f.hidden[s.Key] },
			Protector: func(kind, id string) bool { return admin }}
	}
	m.Raise = func(_ context.Context, e alerts.Event) error { f.raised[e.Key] = e; f.open[e.Key] = true; return nil }
	m.Resolve = func(_ context.Context, key, _ string) error { delete(f.open, key); return nil }
	m.OpenAlerts = func(_ context.Context, prefix string) ([]string, error) {
		out := []string{}
		for k := range f.open {
			if strings.HasPrefix(k, prefix) {
				out = append(out, k)
			}
		}
		return out, nil
	}
	f.hostFn = func() ([]HostData, error) {
		copyAt := func(d time.Duration) []CopyFacts {
			return []CopyFacts{{Location: "r1", Name: "offsite", Kind: "s3", At: now.Add(-d)}}
		}
		tested := now.Add(-24 * time.Hour)
		return []HostData{
			{ServerID: srvA, Files: []PartFacts{{Name: "etc", Streams: []StreamFacts{{Source: "policy", ID: "00000000-0000-0000-0000-0000000000a1", Name: "Nightly", PermKind: "backup-policy", PermID: "00000000-0000-0000-0000-0000000000a1", LastVerified: &tested, Copies: copyAt(time.Hour)}}}}},
			{ServerID: srvB, Files: []PartFacts{{Name: "etc", Streams: []StreamFacts{{Source: "policy", ID: "00000000-0000-0000-0000-0000000000b2", Name: "Secret policy", PermKind: "backup-policy", PermID: "00000000-0000-0000-0000-0000000000b2", Copies: copyAt(10 * time.Hour)}}}}},
		}, nil
	}
	m.Hosts = func(context.Context, int) ([]HostData, error) { f.hosts++; return f.hostFn() }
	m.Register(f.mux)
	return f
}

// as runs a request as a person; role "viewer+right:x" raises the request
// as authorize does when a right covers the route.
func (f *fixture) as(id, role, method, path string, body any, tenantID tenant.ID) *httptest.ResponseRecorder {
	f.t.Helper()
	var buf bytes.Buffer
	if body != nil {
		json.NewEncoder(&buf).Encode(body)
	}
	r := httptest.NewRequest(method, path, &buf)
	ctx := tenant.With(r.Context(), tenantID)
	u := platform.User{ID: id, Username: id, Role: role}
	if real, grant, ok := strings.Cut(role, "+"); ok {
		// A right raised the request to the route's role.
		ctx = platform.WithDelegation(ctx, platform.Delegation{Grant: grant, Role: real})
		u.Role = "admin"
	}
	r = r.WithContext(platform.WithUser(ctx, u))
	w := httptest.NewRecorder()
	f.mux.ServeHTTP(w, r)
	return w
}

func decode[T any](t *testing.T, w *httptest.ResponseRecorder) T {
	t.Helper()
	var v T
	if err := json.Unmarshal(w.Body.Bytes(), &v); err != nil {
		t.Fatalf("%d %s: %v", w.Code, w.Body.String(), err)
	}
	return v
}

func (f *fixture) evaluate() {
	f.t.Helper()
	if w := f.as("admin", "admin", "POST", "/api/recovery/evaluate", nil, tenant.Platform); w.Code != 200 {
		f.t.Fatalf("evaluate: %d %s", w.Code, w.Body.String())
	}
}

func TestRightsOnEveryRoute(t *testing.T) {
	f := newFixture(t)
	f.evaluate()
	f.rights["viewer"] = map[string]bool{RightView: true}
	f.rights["manager"] = map[string]bool{RightManage: true}
	cases := []struct {
		who, role, method, path string
		body                    any
		want                    int
	}{
		{"nobody", "operator", "GET", "/api/recovery/overview", nil, 403},
		{"nobody", "operator", "GET", "/api/recovery/services", nil, 403},
		{"nobody", "operator", "POST", "/api/recovery/evaluate", nil, 403},
		{"nobody", "operator", "GET", "/api/recovery/settings", nil, 403},
		{"viewer", "viewer+right:recovery.view", "GET", "/api/recovery/overview", nil, 200},
		{"viewer", "viewer+right:recovery.view", "GET", "/api/recovery/services", nil, 200},
		{"viewer", "viewer+right:recovery.view", "PUT", "/api/recovery/objectives", ObjectivesInput{Items: []ObjectiveInput{{ServiceKey: "server:" + srvA, RPOMinutes: 60}}}, 403},
		{"viewer", "viewer+right:recovery.view", "POST", "/api/recovery/evaluate", nil, 403},
		// A right raises the request to the route's role, but the settings
		// stay with administrators in their own right.
		{"manager", "operator+right:recovery.manage", "GET", "/api/recovery/settings", nil, 403},
		{"manager", "operator+right:recovery.manage", "PUT", "/api/recovery/settings", defaultSettings(), 403},
	}
	for _, c := range cases {
		if w := f.as(c.who, c.role, c.method, c.path, c.body, tenant.Platform); w.Code != c.want {
			t.Errorf("%s %s as %s: %d, want %d (%s)", c.method, c.path, c.role, w.Code, c.want, w.Body.String())
		}
	}
}

func TestReadPathsShowOnlyWhatThePersonMaySee(t *testing.T) {
	f := newFixture(t)
	f.evaluate()
	f.rights["viewer"] = map[string]bool{RightView: true, RightManage: true}
	f.hidden["server:"+srvB] = true
	admin := decode[Overview](t, f.as("admin", "admin", "GET", "/api/recovery/overview", nil, tenant.Platform))
	mine := decode[Overview](t, f.as("viewer", "viewer+right:recovery.manage", "GET", "/api/recovery/overview", nil, tenant.Platform))
	if admin.Counts.Services != 3 || mine.Counts.Services != 2 {
		t.Fatalf("counts: admin %d, viewer %d; want 3 and 2", admin.Counts.Services, mine.Counts.Services)
	}
	if mine.CanConfigure {
		t.Fatal("a right holder cannot configure")
	}
	list := decode[ServiceList](t, f.as("viewer", "viewer+right:recovery.manage", "GET", "/api/recovery/services", nil, tenant.Platform))
	body := f.as("viewer", "viewer+right:recovery.manage", "GET", "/api/recovery/services", nil, tenant.Platform).Body.String()
	for _, s := range list.Services {
		if s.Key == "server:"+srvB {
			t.Fatal("a hidden service is listed")
		}
	}
	if strings.Contains(body, "bravo") || strings.Contains(body, "Secret policy") {
		t.Fatal("the name of a hidden service or of a policy the person may not open leaks")
	}
	for _, s := range list.Services {
		for _, p := range s.Protectors {
			if !p.Hidden || p.Name != "" {
				t.Fatalf("a policy the person may not open is named: %+v", p)
			}
		}
	}
	// No existence leak: a hidden service and one that does not exist answer
	// alike.
	hidden := f.as("viewer", "viewer+right:recovery.manage", "PUT", "/api/recovery/objectives", ObjectivesInput{Items: []ObjectiveInput{{ServiceKey: "server:" + srvB, RPOMinutes: 60}}}, tenant.Platform)
	missing := f.as("viewer", "viewer+right:recovery.manage", "PUT", "/api/recovery/objectives", ObjectivesInput{Items: []ObjectiveInput{{ServiceKey: "server:00000000-0000-0000-0000-0000000000ff", RPOMinutes: 60}}}, tenant.Platform)
	if hidden.Code != 404 || missing.Code != 404 || hidden.Body.String() != missing.Body.String() {
		t.Fatalf("hidden %d %s, missing %d %s", hidden.Code, hidden.Body.String(), missing.Code, missing.Body.String())
	}
	// The same person edits what they may see.
	if w := f.as("viewer", "viewer+right:recovery.manage", "PUT", "/api/recovery/objectives", ObjectivesInput{Items: []ObjectiveInput{{ServiceKey: "server:" + srvA, RPOMinutes: 60}}}, tenant.Platform); w.Code != 200 {
		t.Fatalf("edit a visible service: %d %s", w.Code, w.Body.String())
	}
}

func TestObjectivesAreVersionedAndAllOrNothing(t *testing.T) {
	f := newFixture(t)
	f.evaluate()
	put := func(items ...ObjectiveInput) *httptest.ResponseRecorder {
		return f.as("admin", "admin", "PUT", "/api/recovery/objectives", ObjectivesInput{Items: items}, tenant.Platform)
	}
	a, b := "server:"+srvA, "server:"+srvB
	if w := put(ObjectiveInput{ServiceKey: a, RPOMinutes: 60, RTOMinutes: 120}); w.Code != 200 {
		t.Fatalf("create: %d %s", w.Code, w.Body.String())
	}
	if w := put(ObjectiveInput{ServiceKey: a, RPOMinutes: 30}); w.Code != 409 {
		t.Fatalf("a second create is a conflict, got %d", w.Code)
	}
	if w := put(ObjectiveInput{ServiceKey: a, RPOMinutes: 30, Version: 1}); w.Code != 200 {
		t.Fatalf("update: %d %s", w.Code, w.Body.String())
	}
	if w := put(ObjectiveInput{ServiceKey: a, RPOMinutes: 15, Version: 1}); w.Code != 409 {
		t.Fatalf("a stale version is a conflict, got %d", w.Code)
	}
	// One stale item: nothing is saved.
	if w := put(ObjectiveInput{ServiceKey: b, RPOMinutes: 15}, ObjectiveInput{ServiceKey: a, RPOMinutes: 15, Version: 1}); w.Code != 409 {
		t.Fatalf("batch with a stale item: %d", w.Code)
	}
	var n int
	f.db.QueryRow(f.ctx, `SELECT count(*) FROM recovery_objectives WHERE service_key=$1`, b).Scan(&n)
	if n != 0 {
		t.Fatal("a failed batch saved part of its changes")
	}
	if w := put(ObjectiveInput{ServiceKey: a, RPOMinutes: 60}, ObjectiveInput{ServiceKey: a, RPOMinutes: 60}); w.Code != 400 {
		t.Fatalf("a service twice: %d", w.Code)
	}
	if w := put(ObjectiveInput{ServiceKey: a, RPOMinutes: -1, Version: 2}); w.Code != 400 {
		t.Fatalf("a negative RPO: %d", w.Code)
	}
	var audits int
	f.db.QueryRow(f.ctx, `SELECT count(*) FROM audit WHERE action='recovery.objectives.update'`).Scan(&audits)
	if audits != 2 {
		t.Fatalf("each saved change is audited once, got %d", audits)
	}
}

func TestSettingsAreVersioned(t *testing.T) {
	f := newFixture(t)
	s := defaultSettings()
	s.TestDays = 30
	w := f.as("admin", "admin", "PUT", "/api/recovery/settings", s, tenant.Platform)
	if w.Code != 200 {
		t.Fatalf("save: %d %s", w.Code, w.Body.String())
	}
	if got := decode[Settings](t, w); got.Version != 1 || got.TestDays != 30 {
		t.Fatalf("saved %+v", got)
	}
	if w := f.as("admin", "admin", "PUT", "/api/recovery/settings", s, tenant.Platform); w.Code != 409 {
		t.Fatalf("a stale version is a conflict, got %d", w.Code)
	}
	s.Version, s.Kinds = 1, []string{"server", "nonsense"}
	if w := f.as("admin", "admin", "PUT", "/api/recovery/settings", s, tenant.Platform); w.Code != 400 {
		t.Fatalf("an unknown kind is refused, got %d", w.Code)
	}
}

func TestTenantsAreKeptApart(t *testing.T) {
	f := newFixture(t)
	f.evaluate()
	if w := f.as("admin", "admin", "PUT", "/api/recovery/objectives", ObjectivesInput{Items: []ObjectiveInput{{ServiceKey: "server:" + srvA, RPOMinutes: 60}}}, tenant.Platform); w.Code != 200 {
		t.Fatal(w.Body.String())
	}
	// Another tenant has neither the platform's facts nor its objectives.
	other := decode[ServiceList](t, f.as("admin", "admin", "GET", "/api/recovery/services", nil, 2))
	if len(other.Services) != 0 {
		t.Fatalf("another tenant sees %d services", len(other.Services))
	}
	if w := f.as("admin", "admin", "PUT", "/api/recovery/objectives", ObjectivesInput{Items: []ObjectiveInput{{ServiceKey: "server:" + srvA, RPOMinutes: 60}}}, 2); w.Code != 404 {
		t.Fatalf("another tenant edits the platform's service: %d", w.Code)
	}
	// Collecting for tenant 2 reads only its Servers.
	if _, err := f.m.run(tenant.With(f.ctx, 2), 2); err != nil {
		t.Fatal(err)
	}
	fs, _, _ := f.m.loadFacts(f.ctx, 2)
	for _, s := range fs.Services {
		if s.Key != "server:00000000-0000-0000-0000-0000000000dd" {
			t.Fatalf("tenant 2 collected %s", s.Key)
		}
	}
	// The same service key in two tenants does not collide.
	if _, err := f.db.Exec(f.ctx, `INSERT INTO recovery_objectives(id,tenant_id,service_key,rpo_minutes) VALUES($1,2,$2,5)`, platform.ID(), "server:"+srvA); err != nil {
		t.Fatalf("unique keys hold the tenant: %v", err)
	}
}

func TestCollectionIsHonestAndLinear(t *testing.T) {
	f := newFixture(t)
	good := f.hostFn
	f.evaluate()
	if f.hosts != 1 {
		t.Fatalf("coverage read %d times for one collection", f.hosts)
	}
	list := decode[ServiceList](t, f.as("admin", "admin", "GET", "/api/recovery/services", nil, tenant.Platform))
	by := map[string]Judged{}
	for _, s := range list.Services {
		by[s.Key] = s
	}
	if by["server:"+srvC].Protection != "none" {
		t.Fatalf("a Server without the agent has no backup, got %q", by["server:"+srvC].Protection)
	}
	if by["server:"+srvA].Protection != "protected" || by["server:"+srvA].TestStatus != "tested" {
		t.Fatalf("alpha: %+v", by["server:"+srvA])
	}
	// Coverage that cannot be read makes every Server unknown, never fine.
	f.hostFn = func() ([]HostData, error) { return nil, errors.New("down") }
	f.evaluate()
	list = decode[ServiceList](t, f.as("admin", "admin", "GET", "/api/recovery/services", nil, tenant.Platform))
	for _, s := range list.Services {
		if s.Protection != Unknown || s.Score != 0 {
			t.Fatalf("%s reads %q with score %d while coverage is unreadable", s.Key, s.Protection, s.Score)
		}
	}
	o := decode[Overview](t, f.as("admin", "admin", "GET", "/api/recovery/overview", nil, tenant.Platform))
	if o.Readiness.Score == nil || *o.Readiness.Score != 0 || len(o.Problems) == 0 {
		t.Fatalf("overview while unknown: %+v", o)
	}
	// Facts older than three intervals read as unknown.
	f.hostFn = good
	f.evaluate()
	later := f.m.now().Add(2 * time.Hour)
	f.m.now = func() time.Time { return later }
	o = decode[Overview](t, f.as("admin", "admin", "GET", "/api/recovery/overview", nil, tenant.Platform))
	if !o.Stale || o.Counts.Unknown != o.Counts.Services {
		t.Fatalf("stale facts: %+v", o.Counts)
	}
}

func TestAlertsFollowTheFacts(t *testing.T) {
	f := newFixture(t)
	f.evaluate()
	a, b := "server:"+srvA, "server:"+srvB
	if w := f.as("admin", "admin", "PUT", "/api/recovery/objectives", ObjectivesInput{Items: []ObjectiveInput{
		{ServiceKey: a, RPOMinutes: 240}, {ServiceKey: b, RPOMinutes: 240},
	}}, tenant.Platform); w.Code != 200 {
		t.Fatal(w.Body.String())
	}
	f.evaluate()
	if !f.open[alerts.RecoveryRPOBreach+":"+b] || f.open[alerts.RecoveryRPOBreach+":"+a] {
		t.Fatalf("bravo's copy is 10 h old against 4 h: open %v", f.open)
	}
	if !f.open[alerts.RecoveryUntested+":"+b] || f.open[alerts.RecoveryUntested+":"+a] {
		t.Fatalf("bravo was never restore-tested: open %v", f.open)
	}
	if e := f.raised[alerts.RecoveryRPOBreach+":"+b]; e.EnvironmentID != srvB || e.ResourceKind != "environment" {
		t.Fatalf("a Server's alert is scoped to it: %+v", e)
	}
	// Unknown keeps alerts open.
	good := f.hostFn
	f.hostFn = func() ([]HostData, error) { return nil, errors.New("down") }
	f.evaluate()
	if !f.open[alerts.RecoveryRPOBreach+":"+b] {
		t.Fatal("an unknown service resolved its alert")
	}
	// Fixed: resolved.
	f.hostFn = func() ([]HostData, error) {
		list, _ := good()
		for i := range list {
			list[i] = HostData{ServerID: list[i].ServerID, Files: list[0].Files}
		}
		return list, nil
	}
	f.evaluate()
	if f.open[alerts.RecoveryRPOBreach+":"+b] || f.open[alerts.RecoveryUntested+":"+b] {
		t.Fatalf("cleared conditions stay open: %v", f.open)
	}
	// Turned off: nothing raised.
	s := defaultSettings()
	s.AlertRPO, s.AlertUntested = false, false
	f.as("admin", "admin", "PUT", "/api/recovery/settings", s, tenant.Platform)
	f.hostFn = good
	f.evaluate()
	if len(f.open) != 0 {
		t.Fatalf("alerts raised while turned off: %v", f.open)
	}
}
