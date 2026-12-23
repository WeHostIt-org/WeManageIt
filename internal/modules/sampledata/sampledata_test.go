package sampledata

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
)

// second stands in for the second process: it answers on the address it is
// told and remembers what it was sent.
type second struct {
	mu    sync.Mutex
	env   map[string]string
	seen  []*http.Request
	fails bool
}

func (s *second) launch(ctx context.Context, env []string) (func() error, error) {
	if s.fails {
		return nil, errors.New("no")
	}
	s.mu.Lock()
	s.env = map[string]string{}
	for _, e := range env {
		k, v, _ := strings.Cut(e, "=")
		s.env[k] = v
	}
	s.mu.Unlock()
	l, err := net.Listen("unix", strings.TrimPrefix(s.env["LISTEN_ADDR"], "unix:"))
	if err != nil {
		return nil, err
	}
	srv := &http.Server{ReadHeaderTimeout: time.Second, Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/healthz" {
			s.mu.Lock()
			s.seen = append(s.seen, r)
			s.mu.Unlock()
		}
		w.Header().Set("Set-Cookie", "wmi_session=stolen")
		_, _ = w.Write([]byte("sample"))
	})}
	go func() { _ = srv.Serve(l) }()
	return func() error { <-ctx.Done(); return srv.Close() }, nil
}

func database(t *testing.T) (*pgxpool.Pool, string) {
	t.Helper()
	raw := os.Getenv("TEST_DATABASE_URL")
	if raw == "" {
		t.Skip("TEST_DATABASE_URL required")
	}
	ctx := context.Background()
	root, err := pgxpool.New(ctx, raw)
	if err != nil {
		t.Fatal(err)
	}
	schema := "adoption_sd_" + strings.ReplaceAll(platform.ID(), "-", "")[:12]
	if _, err = root.Exec(ctx, "CREATE SCHEMA "+schema); err != nil {
		t.Fatal(err)
	}
	u, _ := url.Parse(raw)
	q := u.Query()
	q.Set("search_path", schema)
	u.RawQuery = q.Encode()
	db, err := pgxpool.New(ctx, u.String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		db.Close()
		for _, s := range []string{schema, schema + "_sample", schema + "_sample_telemetry"} {
			_, _ = root.Exec(ctx, "DROP SCHEMA IF EXISTS "+s+" CASCADE")
		}
		root.Close()
	})
	return db, schema
}

func TestSampleData(t *testing.T) {
	db, schema := database(t)
	other := &second{}
	m := New(db, true, "web", "")
	m.launch = other.launch
	mux := http.NewServeMux()
	m.Register(mux)
	mux.HandleFunc("/", func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("real")) })
	h := m.Wrap(mux)
	call := func(role, method, path, cookie string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path, nil)
		r = r.WithContext(platform.WithUser(r.Context(), platform.User{ID: "u", Username: "alex", Role: role}))
		r.Header.Set("Authorization", "Bearer private")
		if cookie != "" {
			r.AddCookie(&http.Cookie{Name: Cookie, Value: cookie})
			r.AddCookie(&http.Cookie{Name: "wmi_session", Value: "private"})
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	state := func() (s status) {
		_ = json.Unmarshal(call("admin", "GET", "/api/sample-data", "").Body.Bytes(), &s)
		return s
	}
	until := func(want string) {
		t.Helper()
		for deadline := time.Now().Add(3 * time.Minute); time.Now().Before(deadline); {
			if state().State == want {
				return
			}
			time.Sleep(100 * time.Millisecond)
		}
		t.Fatalf("never %s: %+v", want, state())
	}
	exists := func() (n int) {
		_ = db.QueryRow(context.Background(), `SELECT count(*) FROM pg_namespace WHERE nspname=$1`, schema+"_sample").Scan(&n)
		return n
	}

	roles := func() (n int) {
		_ = db.QueryRow(context.Background(), `SELECT count(*) FROM pg_roles WHERE rolname=$1`, role(t, db)).Scan(&n)
		return n
	}

	for _, c := range [][2]string{{"GET", ""}, {"POST", ""}, {"DELETE", ""}, {"POST", "/enter"}} {
		if w := call("operator", c[0], "/api/sample-data"+c[1], ""); w.Code != 403 {
			t.Errorf("an operator may %s %s: %d", c[0], c[1], w.Code)
		}
	}
	if w := call("admin", "POST", "/api/sample-data/enter", ""); w.Code != 409 {
		t.Errorf("entered before it was made: %d", w.Code)
	}
	if w := call("admin", "POST", "/api/sample-data", ""); w.Code != 202 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	until(Ready)
	if other.env["WMI_DEMO"] != "on" || !strings.Contains(other.env["DATABASE_URL"], schema+"_sample") || other.env["WMI_DEMO_SANDBOX"] != "on" {
		t.Errorf("the second process was told %v", other.env)
	}
	if exists() != 1 {
		t.Error("it has no schema of its own")
	}
	if !strings.HasPrefix(other.env["LISTEN_ADDR"], "unix:") {
		t.Errorf("it listens on %s, which others on the host can reach", other.env["LISTEN_ADDR"])
	}
	if roles() != 1 {
		t.Error("it has no database role of its own")
	}
	if tenantCall := func(ctx context.Context) int {
		r := httptest.NewRequest("GET", "/api/sample-data", nil)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r.WithContext(platform.WithUser(ctx, platform.User{ID: "u", Role: "admin"})))
		return w.Code
	}; tenantCall(tenant.With(context.Background(), 7)) != 403 || tenantCall(tenant.WithStaff(context.Background(), false)) != 403 {
		t.Error("a tenant's administrator reached the sample data")
	}

	w := call("admin", "POST", "/api/sample-data/enter", "")
	cookies := w.Result().Cookies()
	if w.Code != 200 || len(cookies) != 1 || !cookies[0].HttpOnly || !cookies[0].Secure || cookies[0].SameSite != http.SameSiteStrictMode || len(cookies[0].Value) != 64 {
		t.Fatalf("%d %v", w.Code, cookies)
	}
	view := cookies[0].Value
	if w := call("admin", "GET", "/api/environments", view); w.Body.String() != "sample" || w.Header().Get("Set-Cookie") != "" {
		t.Errorf("the view shows %q and sets %q", w.Body, w.Header().Get("Set-Cookie"))
	}
	if got := call("admin", "GET", "/api/environments", "").Body.String(); got != "real" {
		t.Errorf("without the view: %q", got)
	}
	// A wrong cookie sees the real Core, with its own rights, and is dropped.
	w = call("admin", "GET", "/api/environments", strings.Repeat("0", 64))
	if w.Body.String() != "real" || !strings.Contains(w.Header().Get("Set-Cookie"), "Max-Age=0") {
		t.Errorf("a wrong cookie: %q %q", w.Body, w.Header().Get("Set-Cookie"))
	}
	if w = call("admin", "DELETE", "/api/environments/x", view); w.Code != 403 {
		t.Errorf("a change in the view: %d", w.Code)
	}
	for _, r := range other.seen {
		if r.Header.Get("Cookie") != "" || r.Header.Get("Authorization") != "" || r.Method != "GET" {
			t.Errorf("the second process was sent %s %v", r.Method, r.Header)
		}
	}
	if w = call("admin", "GET", "/sample-data/leave", view); w.Code != 303 || !strings.Contains(w.Header().Get("Set-Cookie"), "Max-Age=0") {
		t.Errorf("leaving: %d", w.Code)
	}

	// Removing it leaves nothing behind.
	if w = call("admin", "DELETE", "/api/sample-data", ""); w.Code != 200 || state().State != Off || exists() != 0 || roles() != 0 {
		t.Errorf("removed: %d %+v %d %d", w.Code, state(), exists(), roles())
	}
	if got := call("admin", "GET", "/api/environments", view).Body.String(); got != "real" {
		t.Errorf("after its end the view shows %q", got)
	}

	other.fails = true
	call("admin", "POST", "/api/sample-data", "")
	until(Failed)
	if s := state(); s.Error == "" || exists() != 0 || roles() != 0 {
		t.Errorf("failed: %+v", s)
	}
}

func role(t *testing.T, db *pgxpool.Pool) string {
	t.Helper()
	n, err := (&Module{DB: db}).names(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return n.role
}

// TestRoleSeesOnlyItsSchema signs in as the sample data's role and tries
// what a second process that somebody had taken over could.
func TestRoleSeesOnlyItsSchema(t *testing.T) {
	db, schema := database(t)
	ctx := context.Background()
	if _, err := db.Exec(ctx, "CREATE TABLE "+schema+".secrets(v text); INSERT INTO "+schema+".secrets VALUES('private')"); err != nil {
		t.Fatal(err)
	}
	m := New(db, true, "web", "")
	address, err := m.Isolate(ctx)
	if err != nil {
		t.Fatal(err)
	}
	limited, err := pgxpool.New(ctx, address)
	if err != nil {
		t.Fatal(err)
	}
	defer limited.Close()
	var who, in string
	if err = limited.QueryRow(ctx, "SELECT current_user,current_schema()").Scan(&who, &in); err != nil || who != role(t, db) || in != schema+"_sample" {
		t.Fatalf("%s %s %v", who, in, err)
	}
	if _, err = limited.Exec(ctx, "CREATE TABLE "+platform.DemoMarker+"(v int); CREATE TABLE "+schema+"_sample_telemetry.x(v int)"); err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		"SELECT * FROM " + schema + ".secrets", "INSERT INTO " + schema + ".secrets VALUES('x')", "DROP TABLE " + schema + ".secrets",
		"CREATE TABLE " + schema + ".mine(v int)", "CREATE SCHEMA other", "CREATE ROLE other", "CREATE DATABASE other",
		"ALTER ROLE CURRENT_USER SUPERUSER", "ALTER ROLE CURRENT_USER CREATEROLE", "SET ROLE pg_read_server_files", "COPY (SELECT 1) TO PROGRAM 'true'",
		"SELECT pg_read_file('postgresql.conf')", "SELECT rolpassword FROM pg_authid", "CREATE EXTENSION dblink",
	} {
		if _, err = limited.Exec(ctx, q); err == nil {
			t.Errorf("the role may run %s", q)
		}
	}
	if _, err = limited.Exec(ctx, "SET SESSION AUTHORIZATION postgres"); err == nil {
		t.Error("the role may become another")
	}
	// Removing it ends its connections, and a second time does nothing.
	for range 2 {
		if err = m.Clean(ctx); err != nil {
			t.Fatal(err)
		}
	}
	if err = limited.Ping(ctx); err == nil {
		t.Error("the role still signs in")
	}
	var v string
	if err = db.QueryRow(ctx, "SELECT v FROM "+schema+".secrets").Scan(&v); err != nil || v != "private" {
		t.Errorf("%q %v", v, err)
	}
}

// Without the right to make roles there is no sample data, rather than one
// with Core's own rights; with CREATEROLE alone it works.
func TestRoleWithoutSuperuser(t *testing.T) {
	db, schema := database(t)
	ctx := context.Background()
	core := schema + "_core"
	if _, err := db.Exec(ctx, "CREATE ROLE "+core+" LOGIN PASSWORD 'not-a-secret'; GRANT ALL ON SCHEMA "+schema+" TO "+core+"; GRANT CREATE ON DATABASE "+db.Config().ConnConfig.Database+" TO "+core); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		root, err := pgxpool.New(ctx, os.Getenv("TEST_DATABASE_URL"))
		if err != nil {
			return
		}
		defer root.Close()
		_, _ = root.Exec(ctx, "DROP OWNED BY "+core+" CASCADE; DROP ROLE "+core)
	})
	u, _ := url.Parse(db.Config().ConnString())
	u.User = url.UserPassword(core, "not-a-secret")
	limited, err := pgxpool.New(ctx, u.String())
	if err != nil {
		t.Fatal(err)
	}
	defer limited.Close()
	m := New(limited, true, "web", "")
	if _, err = m.Isolate(ctx); !errors.Is(err, ErrNoRoles) {
		t.Fatalf("%v", err)
	}
	if _, err = db.Exec(ctx, "ALTER ROLE "+core+" CREATEROLE"); err != nil {
		t.Fatal(err)
	}
	if _, err = m.Isolate(ctx); err != nil {
		t.Fatal(err)
	}
	if err = m.Clean(ctx); err != nil {
		t.Fatal(err)
	}
}

func TestAddressHoldsNothingOfCore(t *testing.T) {
	for _, address := range []string{
		"postgres://core:private@db.example.com:5432/wmi?sslmode=verify-full&sslcert=/private/c&sslkey=/private/k&password=private&search_path=x",
		"host=db.example.com port=5432 user=core password=private dbname=wmi sslmode=require",
	} {
		got, err := addressFor(address, "x_sample", "wmi_sample_1", "new")
		if err != nil || strings.Contains(got, "private") || strings.Contains(got, "core") {
			t.Errorf("%s %v", got, err)
			continue
		}
		c, err := pgxpool.ParseConfig(got)
		if err != nil {
			t.Error(err)
			continue
		}
		if cc := c.ConnConfig; cc.User != "wmi_sample_1" || cc.Password != "new" || cc.Host != "db.example.com" || cc.Database != "wmi" || cc.TLSConfig == nil || cc.RuntimeParams["search_path"] != "x_sample" || c.MaxConns != 8 {
			t.Errorf("%s was read as %+v", got, cc)
		}
	}
}

// TestLeavesOthersAlone: a schema of that name which sample data did not
// make is somebody's.
func TestLeavesOthersAlone(t *testing.T) {
	db, schema := database(t)
	ctx := context.Background()
	if _, err := db.Exec(ctx, "CREATE SCHEMA "+schema+"_sample; CREATE TABLE "+schema+"_sample.precious(v int)"); err != nil {
		t.Fatal(err)
	}
	m := New(db, true, "web", "")
	if err := m.Clean(ctx); err == nil {
		t.Fatal("a schema without the marker was accepted")
	}
	if _, err := db.Exec(ctx, "SELECT * FROM "+schema+"_sample.precious"); err != nil {
		t.Fatal(err)
	}
}

func TestUnavailable(t *testing.T) {
	m := New(nil, true, "web", "Not with high availability")
	r := httptest.NewRequest("POST", "/api/sample-data", nil)
	w := httptest.NewRecorder()
	m.start(w, r.WithContext(platform.WithUser(r.Context(), platform.User{Role: "admin"})))
	if w.Code != 409 || !strings.Contains(w.Body.String(), "Not with high availability") {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
}

func TestEnvironmentPassesNothingOn(t *testing.T) {
	t.Setenv("DATABASE_PASSWORD_FILE", "/run/secrets/private")
	t.Setenv("COSIGN_PASSWORD", "private")
	for _, e := range environment("postgres://x", "127.0.0.1:1", "web") {
		if strings.Contains(e, "private") {
			t.Errorf("passed on %s", e)
		}
	}
}
