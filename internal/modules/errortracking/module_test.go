package errortracking

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"wemanageit/internal/backup"
	"wemanageit/internal/platform"
	"wemanageit/internal/platform/intake"
	"wemanageit/internal/platform/tenant"
)

type bench struct {
	t    *testing.T
	m    *Module
	db   *pgxpool.Pool
	now  time.Time
	mu   sync.Mutex
	sent []Alert
	// changes are what Flows heard.
	changes []Change
}

func newBench(t *testing.T) *bench {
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
	schema := "errortracking_test_" + strings.ReplaceAll(platform.ID(), "-", "")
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
	vault, err := platform.NewVault([]byte(strings.Repeat("k", 32)))
	if err != nil {
		t.Fatal(err)
	}
	b := &bench{t: t, db: db, now: noon}
	for range 2 { // the schema is repeatable
		if b.m, err = New(ctx, db, vault); err != nil {
			t.Fatal(err)
		}
	}
	b.m.now = func() time.Time { return b.now }
	b.m.TenantOpen = func(context.Context, tenant.ID) bool { return true }
	b.m.Changed = func(_ context.Context, c Change) {
		b.mu.Lock()
		defer b.mu.Unlock()
		b.changes = append(b.changes, c)
	}
	b.m.Notify = func(_ context.Context, a Alert) error {
		b.mu.Lock()
		defer b.mu.Unlock()
		b.sent = append(b.sent, a)
		return nil
	}
	return b
}

// as answers a signed-in person's request.
func (b *bench) as(role string, id tenant.ID, method, path string, body any) *httptest.ResponseRecorder {
	b.t.Helper()
	var in bytes.Buffer
	if s, ok := body.(string); ok {
		in.WriteString(s)
	} else if body != nil {
		_ = json.NewEncoder(&in).Encode(body)
	}
	r := httptest.NewRequest(method, "/api/errors"+path, &in)
	ctx := platform.WithReacher(platform.WithUser(r.Context(), platform.User{ID: "u1", Username: "someone", Role: role}), func(*http.Request, string) platform.Reach {
		return func(string, string) bool { return role != "viewer" }
	})
	r = r.WithContext(tenant.With(ctx, id))
	mux := http.NewServeMux()
	b.m.Register(mux)
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, r)
	return w
}

func read[T any](b *bench, w *httptest.ResponseRecorder, code int) T {
	b.t.Helper()
	var v T
	if w.Code != code {
		b.t.Fatalf("got %d, want %d: %s", w.Code, code, w.Body)
	}
	if err := json.Unmarshal(w.Body.Bytes(), &v); err != nil {
		b.t.Fatal(err, w.Body)
	}
	return v
}

type app struct {
	Project
	key string
}

func (b *bench) project(id tenant.ID, change func(*ProjectSettings)) app {
	b.t.Helper()
	in := ProjectInput{ProjectSettings: defaults()}
	in.Name = "Shop"
	if change != nil {
		change(&in.ProjectSettings)
	}
	p := read[Project](b, b.as("admin", id, "POST", "/projects", in), 201)
	keys := read[[]Key](b, b.as("admin", id, "GET", "/projects/"+p.ID+"/keys", nil), 200)
	if len(keys) != 1 {
		b.t.Fatal("keys", keys)
	}
	return app{p, keys[0].Key}
}

func (b *bench) post(a app, end, body string, header ...string) *httptest.ResponseRecorder {
	b.t.Helper()
	r := httptest.NewRequest("POST", "/hooks/errors/api/"+strconv.FormatInt(a.Number, 10)+"/"+end+"/", strings.NewReader(body))
	r.RemoteAddr = "198.51.100.4:4000"
	r.Header.Set("X-Sentry-Auth", "Sentry sentry_version=7, sentry_client=example/1, sentry_key="+a.key)
	for i := 0; i+1 < len(header); i += 2 {
		r.Header.Set(header[i], header[i+1])
	}
	mux := http.NewServeMux()
	b.m.RegisterPublic(mux)
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, r)
	return w
}

func (b *bench) send(a app, body string, want int, header ...string) *httptest.ResponseRecorder {
	b.t.Helper()
	w := b.post(a, "envelope", "{}\n{\"type\":\"event\"}\n"+strings.ReplaceAll(body, "\n", "")+"\n", header...)
	if w.Code != want {
		b.t.Fatalf("got %d, want %d: %s", w.Code, want, w.Body)
	}
	return w
}

func failure(kind, function, release string) string {
	return fmt.Sprintf(`{"platform":"javascript","release":%q,"exception":{"values":[{"type":%q,"value":"broken","stacktrace":{"frames":[{"filename":"/app/a.js","function":%q,"lineno":1,"colno":1}]}}]}}`, release, kind, function)
}

func (b *bench) issues(id tenant.ID, query string) []Issue {
	b.t.Helper()
	return read[IssueList](b, b.as("admin", id, "GET", "/issues?"+query, nil), 200).Items
}

func TestIngest(t *testing.T) {
	b := newBench(t)
	a := b.project(tenant.Platform, nil)
	w := b.send(a, pythonEvent, 200)
	if !strings.Contains(w.Body.String(), "0123456789abcdef0123456789abcdef") {
		t.Fatal(w.Body)
	}
	b.send(a, pythonEvent, 200) // sent twice, counted once
	list := b.issues(tenant.Platform, "")
	if len(list) != 1 || list[0].Events != 1 || list[0].Users != 1 || list[0].Title != "OrderError: Order 4711 of [email] failed" || list[0].FirstRelease != "shop@1.4.0" || list[0].Trend[13] != 1 {
		t.Fatalf("%+v", list)
	}
	if w := b.as("viewer", tenant.Platform, "GET", "/issues/"+list[0].ID, nil); w.Code != 404 {
		t.Fatal(w.Code)
	}
	d := read[IssueDetail](b, b.as("admin", tenant.Platform, "GET", "/issues/"+list[0].ID, nil), 200)
	if d.Kept != 1 || d.Environments[0].Value != "staging" || d.Releases[0].Value != "shop@1.4.0" || len(d.Tags) != 2 || len(d.Groups) != 1 {
		t.Fatalf("%+v", d)
	}
	ev := read[EventView](b, b.as("admin", tenant.Platform, "GET", "/issues/"+list[0].ID+"/events/latest", nil), 200)
	if ev.TraceID == "" || ev.Request.URL != "https://www.example.com/orders/4711?token=[removed]&page=2" {
		t.Fatalf("%+v", ev.Request)
	}
	if l := read[[]EventRow](b, b.as("admin", tenant.Platform, "GET", "/issues/"+list[0].ID+"/events", nil), 200); len(l) != 1 {
		t.Fatal(l)
	}

	// The older endpoint, a packed body, a key in the address, and items
	// that are not errors.
	if w := b.post(a, "store", failure("A", "f", "")); w.Code != 200 {
		t.Fatal(w.Code, w.Body)
	}
	var packed bytes.Buffer
	z := gzip.NewWriter(&packed)
	fmt.Fprint(z, "{}\n{\"type\":\"event\"}\n"+failure("B", "f", "")+"\n")
	z.Close()
	if w := b.post(a, "envelope", packed.String(), "Content-Encoding", "gzip"); w.Code != 200 {
		t.Fatal(w.Code, w.Body)
	}
	if w := b.post(a, "envelope", "{}\n{\"type\":\"session\"}\n{}\n"); w.Code != 200 {
		t.Fatal(w.Code, w.Body)
	}
	byAddress := a
	byAddress.key = ""
	if w := b.post(byAddress, "envelope/?sentry_key="+a.key+"&x=", "{}\n"); w.Code != 200 {
		t.Fatal(w.Code, w.Body)
	}
	if n := len(b.issues(tenant.Platform, "project="+a.ID)); n != 3 {
		t.Fatal(n, "issues")
	}

	// What is refused, and how.
	wrong := a
	wrong.key = strings.Repeat("0", 32)
	other := a
	other.Number++
	for name, w := range map[string]*httptest.ResponseRecorder{"key": b.post(wrong, "envelope", "{}\n"), "project": b.post(other, "envelope", "{}\n"), "origin": b.post(a, "envelope", "{}\n", "Origin", "https://www.example.com")} {
		if w.Code != 403 {
			t.Error(name, w.Code)
		}
	}
	b.send(a, `{"a":1}`, 400)
	if w := b.post(a, "envelope", "{}\n", "Content-Encoding", "br"); w.Code != 415 {
		t.Error(w.Code)
	}
	var bomb bytes.Buffer
	z = gzip.NewWriter(&bomb)
	z.Write(bytes.Repeat([]byte(" "), maxRead+100))
	z.Close()
	if w := b.post(a, "envelope", bomb.String(), "Content-Encoding", "gzip"); w.Code != 413 {
		t.Error("a bomb", w.Code)
	}
	b.send(a, `{"message":"`+strings.Repeat("x", maxEvent)+`"}`, 413)

	// Nothing kept anywhere holds a secret or says who it happened to.
	var kept string
	if err := b.db.QueryRow(t.Context(), `SELECT (SELECT string_agg(to_jsonb(e)::text,'') FROM error_events e)||(SELECT string_agg(to_jsonb(i)::text,'') FROM error_issues i)||(SELECT string_agg(to_jsonb(p)::text,'') FROM error_people p)||(SELECT string_agg(to_jsonb(k)::text,'') FROM error_keys k)||(SELECT string_agg(to_jsonb(g)::text,'') FROM error_groups g)`).Scan(&kept); err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{"hunter22", "ann@", "198.51.100.", "s3cret", "abc123def", a.key} {
		if strings.Contains(kept, secret) {
			t.Errorf("%q was kept", secret)
		}
	}
	for _, x := range b.sent {
		if strings.Contains(x.Title+x.Detail, "ann@") {
			t.Error("an alert names a person", x)
		}
	}
	p := read[ProjectList](b, b.as("admin", tenant.Platform, "GET", "/projects", nil), 200).Projects[0]
	if p.Events != 3 || p.Refused != 3 || p.Refusal == "" {
		t.Fatalf("%+v", p)
	}
	b.now = b.now.Add(11 * time.Second)
	read[any](b, b.as("admin", tenant.Platform, "DELETE", "/projects/"+a.ID+"/keys/"+read[[]Key](b, b.as("admin", tenant.Platform, "GET", "/projects/"+a.ID+"/keys", nil), 200)[0].ID, nil), 200)
	if w := b.post(a, "envelope", "{}\n"); w.Code != 403 {
		t.Error("a removed key", w.Code)
	}
}

// TestIssuesStartFlows: a new issue and one that came back are passed on
// once each, with alerts off, and a tenant's are not.
func TestIssuesStartFlows(t *testing.T) {
	b := newBench(t)
	a := b.project(tenant.Platform, func(s *ProjectSettings) { s.Alerts = AlertSettings{} })
	b.send(a, failure("E", "f", "1.0"), 200)
	b.send(a, failure("E", "f", "1.0"), 200)
	x := b.issues(tenant.Platform, "status=all")[0]
	if len(b.changes) != 1 || len(b.sent) != 0 {
		t.Fatalf("%+v %+v", b.changes, b.sent)
	}
	if c := b.changes[0]; c.Kind != "new" || c.IssueID != x.ID || c.Number != x.Number || c.ProjectID != a.ID || c.Project == "" || c.Title == "" || c.Release != "1.0" {
		t.Fatalf("%+v", c)
	}
	b.now = b.now.Add(time.Minute)
	if w := b.as("admin", tenant.Platform, "PUT", "/issues/"+x.ID, IssueInput{Status: "resolved", Revision: x.Revision}); w.Code != 200 {
		t.Fatal(w.Code, w.Body)
	}
	b.now = b.now.Add(time.Minute)
	b.send(a, failure("E", "f", "1.0"), 200)
	b.send(a, failure("E", "f", "1.0"), 200)
	if len(b.changes) != 2 || b.changes[1].Kind != "returned" || b.changes[1].IssueID != x.ID || b.changes[1].Number != x.Number {
		t.Fatalf("%+v", b.changes)
	}
	// An application that fails in many ways at once starts ten a minute.
	b.now = b.now.Add(2 * time.Minute)
	b.changes = nil
	for i := range 15 {
		b.send(a, failure("E"+strconv.Itoa(i), "g"+strconv.Itoa(i), "1.0"), 200)
	}
	if len(b.changes) != 10 {
		t.Fatal(len(b.changes))
	}
}

// TestDeploysRecordReleases: deploying the Stack that runs an application
// records its release, by commit or by a service's image tag, once.
func TestDeploysRecordReleases(t *testing.T) {
	b := newBench(t)
	stack, other := platform.ID(), platform.ID()
	images := map[string]string{"web": "registry.example.com:5000/shop/web:1.4.0@sha256:abc", "worker": "shop/worker:latest"}
	b.m.CanReadStack = func(_ context.Context, _, id string) bool { return id == stack }
	b.m.StackRun = func(context.Context, string) (StackRun, error) {
		return StackRun{Commit: "c0ffee", Images: func(context.Context) (map[string]string, error) { return images, nil }}, nil
	}
	git := b.project(tenant.Platform, func(s *ProjectSettings) { s.Deploys = Deploys{Stack: stack, Environment: "production"} })
	tag := b.project(tenant.Platform, func(s *ProjectSettings) {
		s.Deploys = Deploys{Stack: stack, Service: "web", Prefix: "shop@"}
	})
	b.project(tenant.Platform, func(s *ProjectSettings) { s.Deploys = Deploys{Stack: stack, Service: "worker"} })
	releases := func(p app) []Release {
		return read[[]Release](b, b.as("admin", tenant.Platform, "GET", "/projects/"+p.ID+"/releases", nil), 200)
	}
	b.m.StackDeployed(t.Context(), other)
	if n := len(releases(git)); n != 0 {
		t.Fatal(n)
	}
	first := b.now
	b.m.StackDeployed(t.Context(), stack)
	b.now = b.now.Add(time.Hour)
	b.m.StackDeployed(t.Context(), stack) // the same version again
	if l := releases(git); len(l) != 1 || l[0].Version != "c0ffee" || l[0].Commit != "c0ffee" || l[0].Environment != "production" || l[0].DeployedAt == nil || !l[0].DeployedAt.Equal(first) {
		t.Fatalf("%+v", l)
	}
	if l := releases(tag); len(l) != 1 || l[0].Version != "shop@1.4.0" {
		t.Fatalf("%+v", l)
	}
	images["web"] = "shop/web:1.5.0"
	b.m.StackDeployed(t.Context(), stack)
	b.now = b.now.Add(time.Hour)
	images["web"] = "shop/web:1.4.0" // rolled back
	b.m.StackDeployed(t.Context(), stack)
	for _, x := range releases(tag) {
		if x.Version == "shop@1.4.0" && !x.DeployedAt.Equal(b.now) {
			t.Fatalf("%+v", x)
		}
	}
	var n int
	if err := b.db.QueryRow(t.Context(), `SELECT count(*) FROM error_releases`).Scan(&n); err != nil || n != 3 {
		t.Fatal(n, err)
	}
	// The issue names the Stack; one the person cannot see is refused.
	b.send(git, failure("E", "f", "c0ffee"), 200)
	x := b.issues(tenant.Platform, "status=all")[0]
	if d := read[IssueDetail](b, b.as("admin", tenant.Platform, "GET", "/issues/"+x.ID, nil), 200); d.Stack != stack {
		t.Fatalf("%+v", d)
	}
	in := ProjectInput{ProjectSettings: git.ProjectSettings, Revision: 1}
	in.Deploys.Stack = other
	if w := b.as("admin", tenant.Platform, "PUT", "/projects/"+git.ID, in); w.Code != 400 {
		t.Fatal(w.Code, w.Body)
	}
	b.m.CanReadStack = func(context.Context, string, string) bool { return false }
	in.Deploys.Stack = stack
	if w := b.as("admin", tenant.Platform, "PUT", "/projects/"+git.ID, in); w.Code != 200 {
		t.Fatal(w.Code, w.Body)
	}
	for ref, want := range map[string]string{"a": "", "host:5000/a": "", "host:5000/a:v2": "v2", "a@sha256:0": "", "": ""} {
		if got := imageVersion(ref); got != want {
			t.Errorf("%s: %q", ref, got)
		}
	}
}

func TestIssueLife(t *testing.T) {
	b := newBench(t)
	a := b.project(tenant.Platform, func(s *ProjectSettings) { s.Alerts.Hourly = 5 })
	kinds := func() (out []string) {
		for _, x := range b.sent {
			out = append(out, x.Kind)
		}
		b.sent = nil
		return
	}
	get := func() Issue { return b.issues(tenant.Platform, "status=all")[0] }
	set := func(in IssueInput, want int) {
		t.Helper()
		x := get()
		in.Revision = x.Revision
		if w := b.as("admin", tenant.Platform, "PUT", "/issues/"+x.ID, in); w.Code != want {
			t.Fatalf("got %d, want %d: %s", w.Code, want, w.Body)
		}
		b.now = b.now.Add(time.Minute)
	}
	b.send(a, failure("E", "f", "1.0"), 200)
	if k := kinds(); !slices.Equal(k, []string{"new"}) {
		t.Fatal(k)
	}
	b.now = b.now.Add(time.Minute)
	// Fixed everywhere: any new event brings it back.
	set(IssueInput{Status: "resolved"}, 200)
	b.send(a, failure("E", "f", "1.0"), 200)
	if x := get(); x.Status != "unresolved" || x.RegressedAt == nil || !slices.Equal(kinds(), []string{"regression"}) {
		t.Fatalf("%+v", x)
	}
	// Fixed in the next release: older ones still in use may fail.
	set(IssueInput{Status: "resolved", NextRelease: true}, 200)
	b.send(a, failure("E", "f", "1.0"), 200)
	if x := get(); x.Status != "resolved" || len(kinds()) != 0 {
		t.Fatalf("%+v", x)
	}
	b.now = b.now.Add(time.Minute)
	b.send(a, failure("E", "f", "1.1"), 200)
	if x := get(); x.Status != "unresolved" || x.Events != 4 {
		t.Fatalf("%+v", x)
	}
	kinds()
	// Fixed in a release that is not the latest one it fails in.
	set(IssueInput{Status: "resolved", ResolvedIn: "2.0"}, 400)
	read[any](b, b.as("admin", tenant.Platform, "POST", "/projects/"+a.ID+"/releases", ReleaseInput{Version: "1.2", Deployed: true, URL: "https://git.example.com/shop"}), 200)
	b.now = b.now.Add(time.Minute)
	set(IssueInput{Status: "resolved", ResolvedIn: "1.2"}, 200)
	b.send(a, failure("E", "f", "1.1"), 200) // the fifth this hour, too
	if x := get(); x.Status != "resolved" || !slices.Equal(kinds(), []string{"volume"}) {
		t.Fatalf("%+v", x)
	}
	b.send(a, failure("E", "f", "1.2"), 200)
	if get().Status != "unresolved" {
		t.Fatal("not back")
	}
	kinds()
	// Ignored until it happened twice more, and until a time.
	set(IssueInput{Status: "ignored", IgnoreEvents: 2}, 200)
	b.send(a, failure("E", "f", "1.2"), 200)
	if get().Status != "ignored" {
		t.Fatal("too early")
	}
	b.send(a, failure("E", "f", "1.2"), 200)
	if get().Status != "unresolved" {
		t.Fatal("still ignored")
	}
	set(IssueInput{Status: "ignored", IgnoreHours: 1}, 200)
	b.now = b.now.Add(2 * time.Hour)
	if err := b.m.step(t.Context()); err != nil {
		t.Fatal(err)
	}
	if get().Status != "unresolved" {
		t.Fatal("still ignored after its time")
	}
	x := get()
	if w := b.as("admin", tenant.Platform, "PUT", "/issues/"+x.ID, IssueInput{Status: "resolved", Revision: x.Revision - 1}); w.Code != 409 {
		t.Fatal(w.Code)
	}
	rel := read[[]Release](b, b.as("admin", tenant.Platform, "GET", "/projects/"+a.ID+"/releases", nil), 200)
	if len(rel) != 3 || rel[0].Version != "1.2" || rel[0].DeployedAt == nil || rel[2].NewIssues != 1 {
		t.Fatalf("%+v", rel)
	}
	if w := b.as("admin", tenant.Platform, "POST", "/projects/"+a.ID+"/releases", ReleaseInput{Version: "3", URL: "javascript:alert(1)"}); w.Code != 400 {
		t.Fatal("a script as a link", w.Code)
	}

	// Two issues made one, and one of its groups split off again.
	b.send(a, failure("Other", "g", "1.2"), 200)
	list := b.issues(tenant.Platform, "sort=first")
	other, main := list[0], list[1]
	got := read[Issue](b, b.as("admin", tenant.Platform, "POST", "/issues/"+main.ID+"/merge", MergeInput{[]string{other.ID}}), 200)
	if got.Events != main.Events+1 || len(b.issues(tenant.Platform, "")) != 1 {
		t.Fatalf("%+v", got)
	}
	b.send(a, failure("Other", "g", "1.2"), 200)
	d := read[IssueDetail](b, b.as("admin", tenant.Platform, "GET", "/issues/"+main.ID, nil), 200)
	if d.Events != main.Events+2 || len(d.Groups) != 2 {
		t.Fatalf("%+v", d)
	}
	var hash string
	for _, g := range d.Groups {
		if strings.HasPrefix(g.Title, "Other") {
			hash = g.Hash
		}
	}
	split := read[Issue](b, b.as("admin", tenant.Platform, "POST", "/issues/"+main.ID+"/split", SplitInput{hash}), 201)
	if split.Events != 2 || !strings.HasPrefix(split.Title, "Other") || split.Number != 3 {
		t.Fatalf("%+v", split)
	}
	if w := b.as("admin", tenant.Platform, "POST", "/issues/"+main.ID+"/split", SplitInput{hash}); w.Code != 400 {
		t.Fatal(w.Code)
	}
	if l := b.issues(tenant.Platform, "q=other&environment=production&release=1.2&days=1"); len(l) != 1 || l[0].Trend[23] != 2 {
		t.Fatalf("%+v", l)
	}

	// Past its retention everything goes.
	b.now = b.now.AddDate(0, 0, 31)
	if err := b.m.step(t.Context()); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := b.db.QueryRow(t.Context(), `SELECT (SELECT count(*) FROM error_events)+(SELECT count(*) FROM error_issues)+(SELECT count(*) FROM error_hours)+(SELECT count(*) FROM error_people)+(SELECT count(*) FROM error_releases)`).Scan(&n); err != nil || n != 0 {
		t.Fatal(n, err)
	}
}

func TestLimitsAndFilters(t *testing.T) {
	b := newBench(t)
	a := b.project(tenant.Platform, func(s *ProjectSettings) {
		s.Origins = []string{"https://*.example.com"}
		s.PerMinute = 3
		s.Filters.Messages = []string{"ResizeObserver*"}
		s.Filters.Environments = []string{"dev*"}
	})
	b.send(a, `{"message":"a"}`, 200, "Origin", "https://www.example.com")
	b.send(a, `{"message":"a"}`, 403, "Origin", "https://www.example.com.evil.example")
	b.send(a, `{"message":"a"}`, 403, "Origin", "http://www.example.com")
	for _, x := range []string{`{"message":"ResizeObserver loop"}`, `{"message":"b","environment":"dev-1"}`} {
		b.send(a, x, 200)
	}
	w := b.send(a, `{"message":"b"}`, 429)
	if w.Header().Get("Retry-After") != "60" || w.Header().Get("X-Sentry-Rate-Limits") != "60::project" {
		t.Error(w.Header())
	}
	b.now = b.now.Add(time.Minute)
	b.send(a, `{"message":"b","request":{"url":"http://localhost:3000/"}}`, 200)
	b.send(a, `{"message":"b","request":{"headers":{"User-Agent":"Examplebot/2.1"}}}`, 200)
	b.send(a, `{"exception":[{"type":"E","stacktrace":{"frames":[{"abs_path":"chrome-extension://abc/x.js"}]}}]}`, 200)
	if l := b.issues(tenant.Platform, ""); len(l) != 1 || l[0].Events != 1 {
		t.Fatalf("%+v", l)
	}
	if p := read[ProjectList](b, b.as("admin", tenant.Platform, "GET", "/projects", nil), 200).Projects[0]; p.Filtered != 5 || p.Events != 1 {
		t.Fatalf("%+v", p)
	}

	// Far more than usual: the rest of the hour is refused, once told.
	busy := b.project(tenant.Platform, func(s *ProjectSettings) { s.PerMinute = 5000 })
	b.send(busy, `{"message":"a"}`, 200)
	if _, err := b.db.Exec(t.Context(), `UPDATE error_hours SET events=$2 WHERE project_id=$1`, busy.ID, spikeFrom); err != nil {
		t.Fatal(err)
	}
	b.now = b.now.Add(31 * time.Second)
	b.sent = nil
	b.send(busy, `{"message":"a"}`, 429)
	b.send(busy, `{"message":"a"}`, 429)
	if len(b.sent) != 1 || b.sent[0].Kind != "spike" {
		t.Fatalf("%+v", b.sent)
	}
	b.now = b.now.Add(time.Hour)
	b.send(busy, `{"message":"a"}`, 200)

	// A tenant's month.
	most := int64(2)
	b.m.Limit = func(context.Context, tenant.ID) *int64 { return &most }
	in := b.project(2, nil)
	b.sent = nil
	b.send(in, `{"message":"a"}`, 200)
	b.send(in, `{"message":"b"}`, 200)
	if w := b.send(in, `{"message":"c"}`, 429); w.Header().Get("Retry-After") != "3600" {
		t.Error(w.Header())
	}
	if len(b.sent) != 0 {
		t.Error("a tenant's issue went to the platform's Alerters")
	}
	b.m.TenantOpen = func(context.Context, tenant.ID) bool { return false }
	b.now = b.now.Add(time.Minute)
	b.send(in, `{"message":"a"}`, 403)
}

func TestBurst(t *testing.T) {
	b := newBench(t)
	a := b.project(tenant.Platform, func(s *ProjectSettings) { s.PerMinute = 10_000 })
	const each = 60
	var wg sync.WaitGroup
	for n := range 4 {
		wg.Go(func() {
			for i := range each {
				body := "{}\n{\"type\":\"event\"}\n" + failure("E"+strconv.Itoa(i%3), "f", "1."+strconv.Itoa(n)) + "\n"
				if w := b.post(a, "envelope", body); w.Code != 200 {
					t.Errorf("%d %s", w.Code, w.Body)
				}
			}
		})
	}
	wg.Wait()
	list := b.issues(tenant.Platform, "")
	var events int64
	for _, x := range list {
		events += x.Events
	}
	if len(list) != 3 || events != 4*each {
		t.Fatalf("%d issues, %d events", len(list), events)
	}
	if d := read[IssueDetail](b, b.as("admin", tenant.Platform, "GET", "/issues/"+list[0].ID, nil), 200); d.Kept > keptADay+4 {
		t.Fatal("kept", d.Kept)
	}
}

func TestMaps(t *testing.T) {
	b := newBench(t)
	a := b.project(tenant.Platform, nil)
	event := `{"platform":"javascript","release":"1.0","exception":{"values":[{"type":"TypeError","value":"x","stacktrace":{"frames":[{"filename":"https://www.example.com/assets/app.js","function":"t","lineno":1,"colno":1}]}}]}}`
	b.send(a, event, 200)
	id := b.issues(tenant.Platform, "")[0].ID
	frame := func() Frame {
		return read[EventView](b, b.as("admin", tenant.Platform, "GET", "/issues/"+id+"/events/latest", nil), 200).Exceptions[0].Frames[0]
	}
	if f := frame(); f.Mapped {
		t.Fatalf("%+v", f)
	}
	path := "/projects/" + a.ID + "/sourcemaps"
	up := read[SourceMap](b, b.as("admin", tenant.Platform, "POST", path+"?release=1.0&file=~/assets/app.js.map", appMap), 201)
	if up.File != "/assets/app.js" {
		t.Fatalf("%+v", up)
	}
	// Also for events that came before the map.
	if f := frame(); !f.Mapped || f.File != "shop/src/cart.ts" || f.Code != "  return item.price" {
		t.Fatalf("%+v", f)
	}
	b.now = b.now.Add(time.Second)
	b.send(a, event, 200)
	if l := b.issues(tenant.Platform, "sort=last"); !strings.Contains(l[0].Culprit, "src/cart.ts") {
		t.Fatalf("%+v", l[0])
	}
	for _, x := range []struct{ query, body string }{{"?release=1.0&file=a.js", "x"}, {"?file=a.js", appMap}, {"?release=1.0", appMap}} {
		if w := b.as("admin", tenant.Platform, "POST", path+x.query, x.body); w.Code != 400 {
			t.Error(x.query, w.Code)
		}
	}
	if w := b.as("admin", tenant.Platform, "GET", path, nil); strings.Contains(w.Body.String(), "item.price") || len(read[[]SourceMap](b, w, 200)) != 1 {
		t.Error("the list", w.Body)
	}
	read[any](b, b.as("admin", tenant.Platform, "DELETE", path+"/"+up.ID, nil), 200)
}

// Every route answers 404 for another tenant's project or issue, and 403
// or 404 for someone who may not change it.
func TestAccess(t *testing.T) {
	b := newBench(t)
	a := b.project(2, nil)
	b.send(a, failure("E", "f", "1"), 200)
	issue := b.issues(2, "")[0].ID
	key := read[[]Key](b, b.as("admin", 2, "GET", "/projects/"+a.ID+"/keys", nil), 200)[0].ID
	settings := ProjectInput{ProjectSettings: a.ProjectSettings, Revision: 1}
	hash := strings.Repeat("0", 64)
	for _, x := range []struct {
		method, path string
		body         any
		viewer       int
	}{
		{"PUT", "/projects/" + a.ID, settings, 403}, {"DELETE", "/projects/" + a.ID, nil, 403},
		{"GET", "/projects/" + a.ID + "/keys", nil, 403}, {"POST", "/projects/" + a.ID + "/keys", KeyInput{"x"}, 403}, {"DELETE", "/projects/" + a.ID + "/keys/" + key, nil, 403},
		{"GET", "/projects/" + a.ID + "/releases", nil, 200}, {"POST", "/projects/" + a.ID + "/releases", ReleaseInput{Version: "2"}, 403},
		{"GET", "/projects/" + a.ID + "/sourcemaps", nil, 200}, {"POST", "/projects/" + a.ID + "/sourcemaps?release=1&file=a.js", appMap, 403}, {"DELETE", "/projects/" + a.ID + "/sourcemaps/" + key, nil, 403},
		{"GET", "/issues/" + issue, nil, 200}, {"PUT", "/issues/" + issue, IssueInput{Status: "resolved", Revision: 1}, 403}, {"DELETE", "/issues/" + issue, nil, 403},
		{"GET", "/issues/" + issue + "/events", nil, 200}, {"GET", "/issues/" + issue + "/events/latest", nil, 200},
		{"POST", "/issues/" + issue + "/merge", MergeInput{[]string{key}}, 403}, {"POST", "/issues/" + issue + "/split", SplitInput{hash}, 403},
	} {
		for _, other := range []tenant.ID{tenant.Platform, 3} {
			if w := b.as("admin", other, x.method, x.path, x.body); w.Code != 404 {
				t.Errorf("%s %s from tenant %d: %d", x.method, x.path, other, w.Code)
			}
		}
		if w := b.as("viewer", 2, x.method, x.path, x.body); w.Code != x.viewer {
			t.Errorf("%s %s as a viewer: %d, want %d", x.method, x.path, w.Code, x.viewer)
		}
	}
	if l := b.issues(3, "status=all&project="+a.ID); len(l) != 0 {
		t.Error("another tenant lists the issue")
	}
	// An issue of another project cannot be merged in.
	c := b.project(3, nil)
	b.send(c, failure("E", "f", "1"), 200)
	theirs := b.issues(3, "")[0].ID
	if w := b.as("admin", 2, "POST", "/issues/"+issue+"/merge", MergeInput{[]string{theirs}}); w.Code != 404 {
		t.Error("another tenant's issue was merged", w.Code)
	}
	// On the platform a viewer who may not read everything sees nothing.
	if l := read[ProjectList](b, b.as("viewer", tenant.Platform, "GET", "/projects", nil), 200); len(l.Projects) != 0 || l.Manage || l.Triage {
		t.Errorf("%+v", l)
	}
	if n := 0; b.db.QueryRow(t.Context(), `SELECT count(*) FROM audit WHERE action LIKE 'errors.%' AND after::text LIKE '%'||$1||'%'`, a.key).Scan(&n) == nil && n != 0 {
		t.Error("a key is in the audit log")
	}
}

func TestSettingsCheck(t *testing.T) {
	for name, change := range map[string]func(*ProjectSettings){
		"name": func(s *ProjectSettings) { s.Name = " " }, "origin": func(s *ProjectSettings) { s.Origins = []string{"example.com/x"} },
		"days": func(s *ProjectSettings) { s.KeepDays = 999 }, "sample": func(s *ProjectSettings) { s.Sample = 0 },
		"pattern": func(s *ProjectSettings) { s.Privacy.Patterns = []string{"("} }, "empty pattern": func(s *ProjectSettings) { s.Privacy.Patterns = []string{"a*"} },
		"rule": func(s *ProjectSettings) { s.Rules = []Rule{{"x", "a", "b"}} }, "level": func(s *ProjectSettings) { s.Alerts.Level = "loud" },
	} {
		s := defaults()
		s.Name = "Shop"
		if msg := s.check(); msg != "" {
			t.Fatal(msg)
		}
		if change(&s); s.check() == "" {
			t.Errorf("%s was taken", name)
		}
	}
}

// slow is a body that arrives only when it is let go.
type slow struct {
	started, let chan struct{}
	once         sync.Once
	rest         io.Reader
}

func (s *slow) Read(p []byte) (int, error) {
	s.once.Do(func() { s.started <- struct{}{}; <-s.let })
	return s.rest.Read(p)
}

// A sender that holds requests open gets no more than its share, and
// everyone else is still served.
func TestConcurrentRequests(t *testing.T) {
	b := newBench(t)
	b.m.Limits.Default = Limits{Concurrent: 4, ConcurrentProject: 1, MapStorage: 1 << 20}
	projects := []app{}
	for range 3 {
		projects = append(projects, b.project(5, nil))
	}
	other := b.project(6, nil)
	hold := &slow{started: make(chan struct{}, 9), let: make(chan struct{}), rest: strings.NewReader("{}\n")}
	done := make(chan int, 9)
	request := func(a app, address string, body io.Reader) int {
		r := httptest.NewRequest("POST", "/hooks/errors/api/"+strconv.FormatInt(a.Number, 10)+"/envelope/?sentry_key="+a.key, body)
		r.RemoteAddr = address + ":4000"
		mux := http.NewServeMux()
		b.m.RegisterPublic(mux)
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		if w.Code == 429 && w.Header().Get("Retry-After") == "" {
			t.Error("no Retry-After")
		}
		return w.Code
	}
	go func() { done <- request(projects[0], "198.51.100.1", hold) }()
	<-hold.started
	second := &slow{started: hold.started, let: hold.let, rest: strings.NewReader("{}\n")}
	go func() { done <- request(projects[1], "198.51.100.2", second) }()
	<-hold.started
	for name, got := range map[string]int{
		"the same project": request(projects[0], "198.51.100.3", strings.NewReader("{}\n")),
		"the same address": request(other, "198.51.100.1", strings.NewReader("{}\n")),
		"the same tenant":  request(projects[2], "198.51.100.4", strings.NewReader("{}\n")),
	} {
		if got != 429 {
			t.Error(name, got)
		}
	}
	if got := request(other, "198.51.100.5", strings.NewReader("{}\n")); got != 200 {
		t.Error("another tenant is locked out", got)
	}
	close(hold.let)
	if x, y := <-done, <-done; x != 200 || y != 200 {
		t.Error(x, y)
	}
	if got := request(projects[0], "198.51.100.1", strings.NewReader("{}\n")); got != 200 {
		t.Error("a place is not given back", got)
	}
}

// While one project reads a source map, others read theirs, and an event
// waits for its own only so long.
func TestSourceMapsOfOthers(t *testing.T) {
	b := newBench(t)
	a, o := b.project(5, nil), b.project(6, nil)
	for id, p := range map[tenant.ID]app{5: a, 6: o} {
		read[SourceMap](b, b.as("admin", id, "POST", "/projects/"+p.ID+"/sourcemaps?release=1&file=/assets/app.js", appMap), 201)
	}
	leave, ok := b.m.parsing.Enter(parsingSeats(5, a.ID)...)
	if !ok {
		t.Fatal("busy")
	}
	find := func(id tenant.ID, p app, wait time.Duration) (*parsedMap, error) {
		ctx, cancel := context.WithTimeout(t.Context(), wait)
		defer cancel()
		return b.m.sourceMap(ctx, id, p.ID, "1", "/assets/app.js", "")
	}
	if x, err := find(6, o, time.Minute); err != nil || x == nil {
		t.Error("another tenant waits", err)
	}
	if _, err := find(5, a, 300*time.Millisecond); !errors.Is(err, context.DeadlineExceeded) {
		t.Error("read twice at once", err)
	}
	leave()
	if x, err := find(5, a, time.Minute); err != nil || x == nil {
		t.Error(err)
	}
	for i := range 6 { // one tenant does not push out the others
		file := "/assets/" + strconv.Itoa(i) + ".js"
		read[SourceMap](b, b.as("admin", 5, "POST", "/projects/"+a.ID+"/sourcemaps?release=1&file="+file, appMap), 201)
		if _, err := b.m.sourceMap(t.Context(), 5, a.ID, "1", file, ""); err != nil {
			t.Fatal(err)
		}
	}
	own := 0
	for _, x := range b.m.maps {
		if x.tenant == 6 {
			own++
		}
	}
	if own != 1 || len(b.m.maps) != 3 {
		t.Error("open maps", len(b.m.maps), own)
	}
}

func TestSourceMapStorage(t *testing.T) {
	b := newBench(t)
	a, second, o := b.project(5, nil), b.project(5, nil), b.project(6, nil)
	upload := func(id tenant.ID, p app, file string, want int) {
		t.Helper()
		read[any](b, b.as("admin", id, "POST", "/projects/"+p.ID+"/sourcemaps?release=1&file="+file, appMap), want)
	}
	upload(5, a, "/a.js", 201)
	list := read[ProjectList](b, b.as("viewer", 5, "GET", "/projects", nil), 200)
	if list.MapsKept < 50 || list.MapStorage != defaultLimits.MapStorage {
		t.Fatalf("%+v", list)
	}
	// The plan of tenant 5 allows two of them, in all of its projects.
	most := list.MapsKept*2 + 10
	b.m.MapLimit = func(_ context.Context, id tenant.ID) *int64 {
		if id == 5 {
			return &most
		}
		return nil
	}
	upload(5, second, "/a.js", 201)
	upload(5, second, "/b.js", 409)
	upload(5, a, "/c.js", 409)
	upload(5, a, "/a.js", 201) // in place of the one there
	upload(6, o, "/a.js", 201)
	if x := read[ProjectList](b, b.as("viewer", 5, "GET", "/projects", nil), 200); x.MapStorage != most || x.MapsKept > most {
		t.Fatalf("%+v", x)
	}
}

func TestLimits(t *testing.T) {
	b := newBench(t)
	if _, err := b.db.Exec(t.Context(), `CREATE TABLE IF NOT EXISTS settings(key text PRIMARY KEY,value jsonb NOT NULL)`); err != nil {
		t.Fatal(err)
	}
	s := read[intake.Saved[Limits]](b, b.as("admin", tenant.Platform, "GET", "/settings", nil), 200)
	if s.Limits != defaultLimits || s.Revision != 1 {
		t.Fatalf("%+v", s)
	}
	s.Limits.Concurrent = 8
	for name, w := range map[string]*httptest.ResponseRecorder{
		"a viewer": b.as("viewer", tenant.Platform, "GET", "/settings", nil), "an operator": b.as("operator", tenant.Platform, "PUT", "/settings", s),
		"a tenant": b.as("admin", 5, "GET", "/settings", nil), "a tenant that saves": b.as("admin", 5, "PUT", "/settings", s),
	} {
		if w.Code != 403 {
			t.Error(name, w.Code)
		}
	}
	b.m.HoldsRight = func(*http.Request, string) bool { return true }
	read[any](b, b.as("operator", tenant.Platform, "PUT", "/settings", s), 403)
	read[any](b, b.as("admin", tenant.Platform, "PUT", "/settings", intake.Saved[Limits]{Limits: Limits{Concurrent: 1000, ConcurrentProject: 1, MapStorage: 1 << 30}, Revision: 1}), 400)
	s = read[intake.Saved[Limits]](b, b.as("admin", tenant.Platform, "PUT", "/settings", s), 200)
	if s.Revision != 2 || b.m.Limits.Get(t.Context()).Concurrent != 8 {
		t.Fatalf("%+v", s)
	}
	s.Revision = 1
	read[any](b, b.as("admin", tenant.Platform, "PUT", "/settings", s), 409)
}

// A database backup refuses identity columns, so projects made with one
// move to a sequence and keep their numbers; none is given twice.
func TestNumbering(t *testing.T) {
	b := newBench(t)
	exec := func(sql string) {
		t.Helper()
		if _, err := b.db.Exec(t.Context(), sql); err != nil {
			t.Fatal(err)
		}
	}
	exec(`ALTER TABLE error_projects ALTER COLUMN number DROP DEFAULT,ALTER COLUMN number ADD GENERATED ALWAYS AS IDENTITY;
DROP SEQUENCE error_project_number`)
	add := func(name string) (n int64) {
		t.Helper()
		if err := b.db.QueryRow(t.Context(), `INSERT INTO error_projects(id,name,salt) VALUES($1,$2,'') RETURNING number`, platform.ID(), name).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	if add("one") != 1 || add("two") != 2 {
		t.Fatal("numbered otherwise")
	}
	exec(`DELETE FROM error_projects WHERE name='two'`)
	for range 2 {
		if _, err := New(t.Context(), b.db, b.m.Vault); err != nil {
			t.Fatal(err)
		}
	}
	if n := add("three"); n != 3 {
		t.Fatalf("the next project is number %d", n)
	}
	var one int64
	if err := b.db.QueryRow(t.Context(), `SELECT number FROM error_projects WHERE name='one'`).Scan(&one); err != nil || one != 1 {
		t.Fatal(one, err)
	}
	// A tenant's work may use only a sequence that belongs to its table.
	var owned bool
	if err := b.db.QueryRow(t.Context(), `SELECT pg_get_serial_sequence('error_projects','number') LIKE '%.error_project_number'`).Scan(&owned); err != nil || !owned {
		t.Fatal(owned, err)
	}
	conn, err := b.db.Acquire(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Release()
	if _, err = backup.Dump(t.Context(), conn.Conn(), io.Discard, "test"); err != nil {
		t.Fatal(err)
	}
}
