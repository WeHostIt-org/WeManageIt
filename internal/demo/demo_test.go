package demo

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"wemanageit/internal/modules/api"
	"wemanageit/internal/modules/auth"
	"wemanageit/internal/modules/sampledata"
	"wemanageit/internal/platform"
	"wemanageit/internal/server"
)

// testDatabase makes an empty schema for a demo and returns its address.
func testDatabase(t *testing.T) string {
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
	schema := "adoption_demo_" + strings.ReplaceAll(platform.ID(), "-", "")[:12]
	if _, err = root.Exec(ctx, "CREATE SCHEMA "+schema); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if os.Getenv("KEEP_DEMO_SCHEMA") == "" {
			_, _ = root.Exec(ctx, "DROP SCHEMA IF EXISTS "+schema+"_telemetry CASCADE")
			_, _ = root.Exec(ctx, "DROP SCHEMA IF EXISTS "+schema+" CASCADE")
		} else {
			t.Log("kept", schema)
		}
		root.Close()
	})
	u, _ := url.Parse(raw)
	q := u.Query()
	q.Set("search_path", schema)
	u.RawQuery = q.Encode()
	return u.String()
}

func testWeb(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	for _, f := range []string{"index.html", "files.html", "support.html", "robots.txt"} {
		if err := os.WriteFile(filepath.Join(dir, f), []byte("<!doctype html><title>"+f+"</title>"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

// startDemo runs with the database role the sample data view gets, which
// may use nothing but its own schemas (internal/modules/sampledata).
func startDemo(t *testing.T) (*Demo, *pgxpool.Pool) {
	t.Helper()
	core, err := pgxpool.New(context.Background(), testDatabase(t))
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	t.Cleanup(cancel)
	place := sampledata.New(core, true, "", "")
	address, err := place.Isolate(ctx)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := place.Clean(context.Background()); err != nil {
			t.Error(err)
		}
		core.Close()
	})
	if err := Prepare(ctx, address); err != nil {
		t.Fatal(err)
	}
	db, err := platform.OpenDatabase(ctx, address)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(db.Close)
	t.Cleanup(func() { platform.SetDatabaseReadOnly(false) })
	vault, _ := platform.NewVault(bytes.Repeat([]byte{9}, 32))
	web := testWeb(t)
	Seal()
	app, err := server.NewWithOptions(db, vault, "unused", web, true, server.Options{StartLeaderLater: true})
	if err != nil {
		t.Fatal(err)
	}
	d, err := Start(ctx, app, db, vault, web, Config{Rate: 6000, Reset: time.Hour})
	if err != nil {
		t.Fatal(err)
	}
	return d, db
}

func visit(d *Demo, method, path string, change func(*http.Request)) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, path, nil)
	r.RemoteAddr = "198.51.100.7:4000"
	if change != nil {
		change(r)
	}
	w := httptest.NewRecorder()
	d.Handler.ServeHTTP(w, r)
	return w
}

// firstID finds an ID in a list's answer.
func firstID(b []byte) string {
	var v any
	if json.Unmarshal(b, &v) != nil {
		return ""
	}
	if m, ok := v.(map[string]any); ok {
		v = m["items"]
	}
	list, _ := v.([]any)
	if len(list) == 0 {
		return ""
	}
	m, _ := list[0].(map[string]any)
	id, _ := m["id"].(string)
	return id
}

var parameter = regexp.MustCompile(`\{[^}]+\}`)

// TestDemo makes the sample data once and tries everything a visitor could.
func TestDemo(t *testing.T) {
	d, db := startDemo(t)
	checkDemo(t, d, db)
}

func checkDemo(t *testing.T, d *Demo, db *pgxpool.Pool) {
	ctx := context.Background()
	count := func() (n int) {
		t.Helper()
		if err := db.QueryRow(ctx, `SELECT (SELECT count(*) FROM audit)+(SELECT count(*) FROM jobs)+(SELECT count(*) FROM users)+(SELECT count(*) FROM stacks)+(SELECT count(*) FROM work_issues)`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	before := count()
	d.keep(platform.AllowWrites(ctx))

	t.Run("welcome", func(t *testing.T) {
		var s struct {
			Enabled, ShowWelcome, ShowNews, Hints bool
			Checklist                             struct{ Total int }
		}
		w := visit(d, "GET", "/api/me/onboarding", nil)
		if err := json.Unmarshal(w.Body.Bytes(), &s); w.Code != 200 || err != nil {
			t.Fatalf("%d %v %.200s", w.Code, err, w.Body.String())
		}
		if s.Enabled || s.ShowWelcome || s.ShowNews || s.Hints || s.Checklist.Total == 0 {
			t.Fatalf("a visitor is met by the welcome page or What's New at every visit: %+v", s)
		}
	})
	t.Run("reads", func(t *testing.T) {
		tried := Attempts()
		ids := map[string]string{}
		lists, items := []string{}, []string{}
		for _, op := range api.AuthOperations() {
			if op.Method != http.MethodGet || !allowed[op.Path] {
				continue
			}
			if strings.Contains(op.Path, "{") {
				items = append(items, op.Path)
			} else {
				lists = append(lists, op.Path)
			}
		}
		read := func(path string) {
			before := Attempts()
			defer func() {
				if Attempts() != before {
					t.Errorf("GET %s tried to reach another system: refuse it in reads.txt", path)
				}
			}()
			w := visit(d, "GET", path, nil)
			for w.Code == http.StatusTooManyRequests {
				time.Sleep(200 * time.Millisecond)
				w = visit(d, "GET", path, nil)
			}
			// Core asks a Proxmox host before it says that there is none.
			if w.Code >= 500 && !strings.Contains(w.Body.String(), "Integration not found") {
				t.Errorf("GET %s: %d %.200s", path, w.Code, w.Body.String())
			}
			if id := firstID(w.Body.Bytes()); id != "" {
				ids[path] = id
			}
			if w.Header().Get("Set-Cookie") != "" {
				t.Errorf("GET %s set a cookie", path)
			}
		}
		for _, p := range lists {
			read(p)
		}
		for _, p := range items {
			base, _, _ := strings.Cut(p, "/{")
			id := ids[base]
			if id == "" {
				id = demoID("server", "app-01")
			}
			read(parameter.ReplaceAllString(p, id))
		}
		if n := Attempts() - tried; n != 0 {
			t.Errorf("%d attempts to reach another system", n)
		}
		for _, p := range []string{"/api/environments", "/api/stacks", "/api/uptime/monitors", "/api/incidents?state=all", "/api/work/issues", "/api/docs/spaces", "/api/dashboards", "/api/backup-policies", "/api/procedures", "/api/flows", "/api/actions", "/api/runbooks", "/api/jobs", "/api/alerts"} {
			if w := visit(d, "GET", p, nil); w.Code != 200 || len(w.Body.Bytes()) < 40 {
				t.Errorf("GET %s shows nothing: %d %.200s", p, w.Code, w.Body.String())
			}
		}
	})

	t.Run("writes", func(t *testing.T) {
		for _, op := range api.AuthOperations() {
			if op.Method == http.MethodGet {
				continue
			}
			if w := visit(d, op.Method, parameter.ReplaceAllString(op.Path, "x"), nil); w.Code != 403 || !strings.Contains(w.Body.String(), "read-only demo") {
				t.Fatalf("%s %s: %d", op.Method, op.Path, w.Code)
			}
		}
		for _, m := range []string{"OPTIONS", "TRACE", "CONNECT", "PROPFIND", "get"} {
			if w := visit(d, m, "/api/me", nil); w.Code != 403 {
				t.Errorf("%s: %d", m, w.Code)
			}
		}
		// Method overrides, sockets and bodies change nothing.
		for name, change := range map[string]func(*http.Request){
			"upgrade": func(r *http.Request) { r.Header.Set("Upgrade", "websocket") },
			"body":    func(r *http.Request) { r.ContentLength = 3 },
			"chunked": func(r *http.Request) { r.TransferEncoding = []string{"chunked"} },
		} {
			if w := visit(d, "GET", "/api/me", change); w.Code != 403 {
				t.Errorf("%s: %d", name, w.Code)
			}
		}
		for _, op := range api.AuthOperations() {
			p := op.Path
			if op.Method != http.MethodGet || allowed[p] {
				continue
			}
			if w := visit(d, "GET", parameter.ReplaceAllString(p, "x"), nil); w.Code != 403 {
				t.Errorf("GET %s: %d", p, w.Code)
			}
		}
		for _, p := range []string{"/agent/v1/install.sh", "/metrics", "/files/", "/support/", "/hooks/x", "/public/dashboards/x", "/s/x", "/scim/v2/Users", "/otlp/v1/metrics", "/sample-data/leave", "/files.html"} {
			if w := visit(d, "GET", p, nil); w.Code != 403 {
				t.Errorf("GET %s: %d", p, w.Code)
			}
		}
		if after := count(); after != before {
			t.Errorf("rows went from %d to %d", before, after)
		}
	})

	t.Run("the database refuses writes by itself", func(t *testing.T) {
		if _, err := db.Exec(ctx, `UPDATE users SET role='viewer'`); err == nil || !strings.Contains(err.Error(), "read-only") {
			t.Fatalf("a write went through: %v", err)
		}
		if _, err := db.Exec(platform.AllowWrites(ctx), `UPDATE agents SET last_seen=now()`); err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec(ctx, `CREATE TABLE x(a int)`); err == nil {
			t.Fatal("a table was made")
		}
	})

	t.Run("credentials mean nothing", func(t *testing.T) {
		w := visit(d, "GET", "/api/me", func(r *http.Request) {
			r.Header.Set("Cookie", "wmi_session=x")
			r.Header.Set("Authorization", "Bearer wmi_x")
		})
		if w.Code != 200 || !strings.Contains(w.Body.String(), `"demo"`) {
			t.Fatalf("%d %s", w.Code, w.Body.String())
		}
	})

	t.Run("status", func(t *testing.T) {
		w := visit(d, "GET", "/api/auth/status", nil)
		var s struct {
			Demo *Status `json:"demo"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &s); err != nil || s.Demo == nil || s.Demo.ResetsAt == nil {
			t.Fatalf("%v %s", err, w.Body.String())
		}
	})

	t.Run("nothing is reached", func(t *testing.T) {
		for _, address := range []string{"http://192.0.2.1/", "https://example.com/"} {
			if _, err := http.Get(address); err == nil || !strings.Contains(err.Error(), ErrSealed.Error()) {
				t.Errorf("%s: %v", address, err)
			}
		}
		if _, err := net.DefaultResolver.LookupHost(ctx, "example.com"); err == nil {
			t.Error("a name was looked up")
		}
		if _, err := exec.LookPath("git"); err == nil {
			t.Error("a program was found")
		}
	})

	t.Run("an ordinary Core refuses the database", func(t *testing.T) {
		if found, err := Holds(ctx, db); err != nil || !found {
			t.Fatal(found, err)
		}
	})
}

// Every read of the API contract is classed: a new route fails here until
// someone decides whether a public demo answers it.
func TestReadsAreClassed(t *testing.T) {
	classed := map[string]int{}
	for _, l := range classes() {
		classed[l.path]++
	}
	contract := map[string]bool{}
	for _, op := range api.AuthOperations() {
		if op.Method != http.MethodGet {
			continue
		}
		contract[op.Path] = true
		if classed[op.Path] != 1 {
			t.Errorf("GET %s is in internal/demo/reads.txt %d times: class it once, as allow or refuse", op.Path, classed[op.Path])
		}
	}
	for p := range classed {
		if !contract[p] {
			t.Errorf("internal/demo/reads.txt has %s, which the API contract does not", p)
		}
	}
	// A route nobody classed is refused.
	g := &Gate{Next: http.NotFoundHandler(), Operations: append(api.AuthOperations(), auth.Operation{Method: "GET", Path: "/api/new-route"}), Rate: 60}
	if w := visit(&Demo{Handler: g}, "GET", "/api/new-route", nil); w.Code != 403 {
		t.Errorf("a new route: %d", w.Code)
	}
}

// A flood of new addresses never locks another visitor out, and the
// limiter's memory stays bounded.
func TestGateForgetsTheOldest(t *testing.T) {
	g := &Gate{Next: http.NotFoundHandler(), Rate: 60}
	if !g.enter("busy") {
		t.Fatal("refused")
	}
	for i := range maxClients + 500 {
		key := strconv.Itoa(i)
		if !g.enter(key) {
			t.Fatalf("visitor %d was refused", i)
		}
		g.leave(key)
	}
	if n := len(g.clients); n > maxClients || n != g.recent.Len() {
		t.Errorf("%d clients remembered, %d in order", n, g.recent.Len())
	}
	if g.clients["0"] != nil || g.clients["busy"] == nil {
		t.Error("the oldest quiet visitor goes first, and one with a request running stays")
	}
	for range perClient - 1 {
		if !g.enter("busy") {
			t.Fatal("refused under the limit")
		}
	}
	if g.enter("busy") {
		t.Error("one visitor may hold more than", perClient, "requests")
	}
}

func TestGateTimesOut(t *testing.T) {
	var left time.Duration
	g := &Gate{Operations: api.AuthOperations(), Rate: 60, Next: http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		until, _ := r.Context().Deadline()
		left = time.Until(until)
	})}
	visit(&Demo{Handler: g}, "GET", "/api/me", nil)
	if left <= 0 || left > answerWithin {
		t.Errorf("a read may take %s", left)
	}
}

func TestGateRate(t *testing.T) {
	g := &Gate{Next: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(204) }), Operations: api.AuthOperations(), Rate: 60}
	d := &Demo{Handler: g}
	codes := map[int]int{}
	for range 40 {
		codes[visit(d, "GET", "/api/me", nil).Code]++
	}
	if codes[204] != 30 || codes[429] != 10 {
		t.Fatalf("one visitor: %v", codes)
	}
	// Another visitor is not affected; addresses in one IPv6 /64 are one.
	from := func(a string) int {
		return visit(d, "GET", "/api/me", func(r *http.Request) { r.RemoteAddr = a }).Code
	}
	if from("203.0.113.9:1") != 204 {
		t.Error("another visitor was refused")
	}
	for range 30 {
		from("[2001:db8::1]:1")
	}
	if from("[2001:db8::2]:1") != 429 || from("[2001:db8:0:1::2]:1") != 204 {
		t.Error("IPv6 visitors are not counted by /64")
	}
}

func TestConfig(t *testing.T) {
	for k, bad := range map[string]string{"WMI_DEMO_RESET_HOURS": "200", "WMI_DEMO_RATE": "5", "WMI_DEMO_LINK": "javascript:alert(1)"} {
		t.Run(k, func(t *testing.T) {
			t.Setenv(k, bad)
			if _, err := FromEnv(); err == nil {
				t.Error("accepted", bad)
			}
		})
	}
	t.Setenv("WMI_DEMO", "maybe")
	if _, err := Enabled(); err == nil {
		t.Error("accepted WMI_DEMO=maybe")
	}
}

func TestPrepareRefusesOtherData(t *testing.T) {
	address := testDatabase(t)
	ctx := context.Background()
	db, err := pgxpool.New(ctx, address)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err = db.Exec(ctx, `CREATE TABLE precious(v text); INSERT INTO precious VALUES('keep')`); err != nil {
		t.Fatal(err)
	}
	if err = Prepare(ctx, address); !errors.Is(err, ErrNotDemo) {
		t.Fatalf("%v", err)
	}
	var v string
	if err = db.QueryRow(ctx, `SELECT v FROM precious`).Scan(&v); err != nil || v != "keep" {
		t.Fatal(v, err)
	}
	// With the marker it is a demo's, and is emptied.
	if _, err = db.Exec(ctx, `CREATE TABLE `+Marker+`(made_at timestamptz)`); err != nil {
		t.Fatal(err)
	}
	if err = Prepare(ctx, address); err != nil {
		t.Fatal(err)
	}
	if err = db.QueryRow(ctx, `SELECT v FROM precious`).Scan(&v); err == nil {
		t.Fatal("the old data is still there")
	}
}
