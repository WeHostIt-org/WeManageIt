package observability

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"wemanageit/internal/platform"
	"wemanageit/internal/telemetry/ingest"
	"wemanageit/internal/telemetry/model"
)

// testModule builds the module on a database of its own.
func testModule(t *testing.T) (*Module, *pgxpool.Pool) {
	t.Helper()
	raw := os.Getenv("TEST_DATABASE_URL")
	if raw == "" {
		t.Skip("TEST_DATABASE_URL required")
	}
	ctx := context.Background()
	admin, err := pgxpool.New(ctx, raw)
	if err != nil {
		t.Fatal(err)
	}
	name := fmt.Sprintf("obsmod_test_%d", time.Now().UnixNano())
	if _, err := admin.Exec(ctx, `CREATE DATABASE `+name); err != nil {
		t.Fatal(err)
	}
	u, _ := url.Parse(raw)
	u.Path = "/" + name
	db, err := pgxpool.New(ctx, u.String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		db.Close()
		_, _ = admin.Exec(context.Background(), `DROP DATABASE IF EXISTS `+name+` WITH (FORCE)`)
		admin.Close()
	})
	for _, sql := range []string{
		`CREATE TABLE module_migrations(module text NOT NULL,version integer NOT NULL,PRIMARY KEY(module,version))`,
		`CREATE TABLE environments(id uuid PRIMARY KEY, name text NOT NULL)`,
		`CREATE TABLE workspace_members(workspace_id uuid NOT NULL, user_id uuid NOT NULL, role text NOT NULL DEFAULT 'member')`,
		`CREATE TABLE iam_group_members(group_id uuid NOT NULL, user_id uuid NOT NULL)`,
		`CREATE TABLE audit_events(id bigserial PRIMARY KEY, at timestamptz DEFAULT now(), actor text, action text, resource text, outcome text, details jsonb)`,
	} {
		if _, err := db.Exec(ctx, sql); err != nil {
			t.Fatal(err)
		}
	}
	vault, _ := platform.NewVault(bytes.Repeat([]byte{7}, 32))
	m, err := New(ctx, db, vault)
	if err != nil {
		t.Fatal(err)
	}
	return m, db
}

func call(t *testing.T, h http.Handler, method, path string, body any, u platform.User, reach platform.Reach) *httptest.ResponseRecorder {
	t.Helper()
	var b []byte
	if body != nil {
		b, _ = json.Marshal(body)
	}
	r := httptest.NewRequest(method, path, bytes.NewReader(b))
	r.Header.Set("Content-Type", "application/json")
	ctx := platform.WithUser(r.Context(), u)
	if reach != nil {
		ctx = platform.WithReacher(ctx, func(*http.Request, string) platform.Reach { return reach })
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r.WithContext(ctx))
	return w
}

func mux(m *Module) (*http.ServeMux, *http.ServeMux) {
	private, public := http.NewServeMux(), http.NewServeMux()
	m.Register(private, public)
	return private, public
}

var (
	adminUser  = platform.User{ID: "00000000-0000-0000-0000-0000000000a1", Username: "admin", Role: "admin"}
	viewerUser = platform.User{ID: "00000000-0000-0000-0000-0000000000b1", Username: "viewer", Role: "viewer"}
	envA       = "11111111-1111-1111-1111-111111111111"
	envB       = "22222222-2222-2222-2222-222222222222"
)

// onlyA reaches server A only (resource mode).
func onlyA(kind, id string) bool { return kind == "server" && id == envA }

func seed(t *testing.T, m *Module, db *pgxpool.Pool) {
	t.Helper()
	ctx := context.Background()
	for id, name := range map[string]string{envA: "web-a", envB: "db-b"} {
		if _, err := db.Exec(ctx, `INSERT INTO environments VALUES($1,$2)`, id, name); err != nil {
			t.Fatal(err)
		}
	}
	now := time.Now()
	for _, env := range []string{envA, envB} {
		s := model.Series{Labels: model.FromMap(map[string]string{"__name__": "node_load1", "instance": env[:4]})}
		for i := 0; i < 20; i++ {
			s.Samples = append(s.Samples, model.Sample{T: now.Add(-time.Duration(20-i) * 15 * time.Second).UnixMilli(), V: float64(i)})
		}
		lines := []model.LogLine{{T: now.Add(-time.Minute).UnixNano(), Severity: "error", Body: "disk failure on " + env[:4], Labels: model.FromMap(map[string]string{"app": "kernel"})}}
		if err := m.write(ctx, ingest.Sender{Environment: env, Source: "agent", Agent: env}, ingest.Batch{Series: []model.Series{s}, Logs: lines}); err != nil {
			t.Fatal(err)
		}
	}
	if err := m.Store.Flush(ctx); err != nil {
		t.Fatal(err)
	}
}

func TestQueryScope(t *testing.T) {
	m, db := testModule(t)
	seed(t, m, db)
	private, _ := mux(m)
	body := map[string]any{"from": "now-15m", "to": "now", "queries": []map[string]any{
		{"refId": "A", "datasource": map[string]string{"uid": "wmi-metrics"}, "expr": `node_load1`},
		{"refId": "B", "datasource": map[string]string{"uid": "wmi-logs"}, "expr": `{app="kernel"} |= "disk"`},
		{"refId": "C", "datasource": map[string]string{"uid": "wmi-metrics"}, "expr": `label_replace(node_load1, "wmi_environment", "x", "", "")`},
	}}
	count := func(u platform.User, reach platform.Reach) (int, int, string) {
		w := call(t, private, "POST", "/api/observe/query", body, u, reach)
		if w.Code != 200 {
			t.Fatalf("query: %d %s", w.Code, w.Body)
		}
		var res QueryResult
		_ = json.Unmarshal(w.Body.Bytes(), &res)
		// No data is one frame without fields, which says what was asked.
		metrics := 0
		for _, f := range res.Results["A"].Frames {
			if len(f.Fields) > 0 {
				metrics++
			}
		}
		lines := 0
		for _, f := range res.Results["B"].Frames {
			lines += f.Len()
			for _, v := range f.Fields[1].Values {
				if s, _ := v.(string); u.Role != "admin" && strings.Contains(s, envB[:4]) {
					t.Fatalf("log line of another server leaked: %s", s)
				}
			}
		}
		return metrics, lines, res.Results["C"].Error
	}
	if mt, lg, errC := count(adminUser, nil); mt != 2 || lg != 2 || errC == "" {
		t.Fatalf("admin sees %d series, %d lines, reserved rewrite error %q", mt, lg, errC)
	}
	if mt, lg, _ := count(viewerUser, onlyA); mt != 1 || lg != 1 {
		t.Fatalf("resource-mode viewer sees %d series, %d lines; want 1 and 1", mt, lg)
	}
	none := func(string, string) bool { return false }
	if mt, lg, _ := count(viewerUser, none); mt != 0 || lg != 0 {
		t.Fatalf("viewer with no servers sees %d series, %d lines", mt, lg)
	}
}

func TestDatasourceSecretsNeverReturned(t *testing.T) {
	m, _ := testModule(t)
	private, _ := mux(m)
	secret := "s3cr3t-value-for-test"
	in := map[string]any{"name": "Prom", "kind": "prometheus", "url": "https://prom.example.com", "secrets": map[string]string{"token": secret}}
	w := call(t, private, "POST", "/api/observe/datasources", in, adminUser, nil)
	if w.Code != 201 {
		t.Fatalf("create: %d %s", w.Code, w.Body)
	}
	if strings.Contains(w.Body.String(), secret) {
		t.Fatal("secret returned on create")
	}
	var ds Datasource
	_ = json.Unmarshal(w.Body.Bytes(), &ds)
	if !ds.Secrets["token"] {
		t.Fatalf("secret flag missing: %+v", ds.Secrets)
	}
	for _, path := range []string{"/api/observe/datasources", "/api/observe/datasources/" + ds.UID} {
		w = call(t, private, "GET", path, nil, adminUser, nil)
		if strings.Contains(w.Body.String(), secret) {
			t.Fatalf("%s returned the secret", path)
		}
	}
	// Viewers cannot create, and do not see where a source points.
	if w := call(t, private, "POST", "/api/observe/datasources", in, viewerUser, nil); w.Code != 403 {
		t.Fatalf("viewer create: %d", w.Code)
	}
	w = call(t, private, "GET", "/api/observe/datasources/"+ds.UID, nil, viewerUser, nil)
	if strings.Contains(w.Body.String(), "prom.example.com") {
		t.Fatal("viewer saw the source URL")
	}
	// Metadata addresses are refused at save.
	bad := map[string]any{"name": "Meta", "kind": "prometheus", "url": "http://169.254.169.254/"}
	if w := call(t, private, "POST", "/api/observe/datasources", bad, adminUser, nil); w.Code != 400 {
		t.Fatalf("metadata URL accepted: %d", w.Code)
	}
}

func TestIngestTokens(t *testing.T) {
	m, db := testModule(t)
	_, _ = db.Exec(context.Background(), `INSERT INTO environments VALUES($1,'web-a')`, envA)
	private, public := mux(m)
	w := call(t, private, "POST", "/api/observe/ingest-tokens", map[string]any{"name": "otel", "signals": []string{"metrics"}, "environmentId": envA}, adminUser, nil)
	if w.Code != 201 {
		t.Fatalf("token: %d %s", w.Code, w.Body)
	}
	var created struct{ ID, Token string }
	_ = json.Unmarshal(w.Body.Bytes(), &created)
	text := "# TYPE up gauge\nup{job=\"x\",wmi_environment=\"" + envB + "\"} 1\n"
	send := func(tok, path, body string) int {
		r := httptest.NewRequest("POST", path, strings.NewReader(body))
		r.Header.Set("Authorization", "Bearer "+tok)
		rec := httptest.NewRecorder()
		public.ServeHTTP(rec, r)
		return rec.Code
	}
	if c := send("wmi_ingest_nope", "/ingest/v1/import/prometheus", text); c != 401 {
		t.Fatalf("bad token: %d", c)
	}
	if c := send(created.Token, "/otlp/v1/logs", `{}`); c != 403 {
		t.Fatalf("token used for a signal it may not send: %d", c)
	}
	if c := send(created.Token, "/ingest/v1/import/prometheus", text); c != 200 {
		t.Fatalf("import: %d", c)
	}
	_ = m.Store.Flush(context.Background())
	// The payload's wmi_environment was replaced by the token's.
	var env string
	if err := m.Store.DB.QueryRow(context.Background(), `SELECT environment_id FROM obs_series WHERE metric='up'`).Scan(&env); err != nil || env != envA {
		t.Fatalf("series environment %q (%v), want the token's", env, err)
	}
	if w := call(t, private, "DELETE", "/api/observe/ingest-tokens/"+created.ID, nil, adminUser, nil); w.Code != 200 {
		t.Fatalf("revoke: %d", w.Code)
	}
	if c := send(created.Token, "/ingest/v1/import/prometheus", text); c != 401 {
		t.Fatalf("revoked token accepted: %d", c)
	}
}

func TestSnapshotsNeedAcknowledgement(t *testing.T) {
	m, _ := testModule(t)
	private, _ := mux(m)
	in := map[string]any{"name": "Wall", "panels": map[string]any{"p1": []any{}}}
	if w := call(t, private, "POST", "/api/observe/snapshots", in, viewerUser, nil); w.Code != 400 {
		t.Fatalf("snapshot without acknowledgement: %d", w.Code)
	}
	in["acknowledgeDataSharing"] = true
	w := call(t, private, "POST", "/api/observe/snapshots", in, viewerUser, nil)
	if w.Code != 201 {
		t.Fatalf("snapshot: %d %s", w.Code, w.Body)
	}
	var out struct{ Key string }
	_ = json.Unmarshal(w.Body.Bytes(), &out)
	if w := call(t, private, "GET", "/api/observe/snapshots/"+out.Key, nil, adminUser, nil); w.Code != 200 {
		t.Fatalf("read snapshot: %d", w.Code)
	}
	if w := call(t, private, "GET", "/api/observe/snapshots/wrong", nil, adminUser, nil); w.Code != 404 {
		t.Fatalf("wrong key: %d", w.Code)
	}
}

func TestParseTime(t *testing.T) {
	now := time.Date(2026, 10, 22, 15, 30, 0, 0, time.UTC)
	for in, want := range map[string]time.Time{
		"now":           now,
		"now-6h":        now.Add(-6 * time.Hour),
		"now-1d/d":      time.Date(2026, 10, 21, 0, 0, 0, 0, time.UTC),
		"now/w":         time.Date(2026, 10, 19, 0, 0, 0, 0, time.UTC),
		"1700000000000": time.UnixMilli(1700000000000),
	} {
		got, err := ParseTime(in, now, false)
		if err != nil || !got.Equal(want) {
			t.Errorf("%s: %v %v, want %v", in, got, err, want)
		}
	}
	if _, err := ParseTime("yesterday", now, false); err == nil {
		t.Error("nonsense time accepted")
	}
}

func TestAgentPaths(t *testing.T) {
	for p, ok := range map[string]bool{"/var/log/nginx/access.log": true, "/etc/shadow": false, "/root/.ssh/id_rsa": false, "/home/bob/.ssh/id_ed25519": false, "/var/log/../../etc/shadow": false} {
		if got := pathAllowed(p, []string{"/var/log", "/etc", "/root", "/home"}); got != ok {
			t.Errorf("%s: %v, want %v", p, got, ok)
		}
	}
	if pathAllowed("/etc/hosts", []string{"/"}) {
		t.Error("allowing / must not allow everything")
	}
}
