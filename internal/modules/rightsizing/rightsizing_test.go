package rightsizing

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"wemanageit/internal/modules/approvals"
	"wemanageit/internal/platform"
)

func ptr(v float64) *float64 { return &v }

func TestUsage(t *testing.T) {
	values := []float64{}
	for i := 100; i > 0; i-- {
		values = append(values, float64(i))
	}
	if u := usageOf(values); u != (Usage{50, 95, 99, 100}) {
		t.Fatalf("%+v", u)
	}
	if u := usageOf([]float64{3}); u != (Usage{3, 3, 3, 3}) {
		t.Fatalf("%+v", u)
	}
	if usageOf(nil) != (Usage{}) {
		t.Fatal("no readings")
	}
}

func TestContainerRecommendations(t *testing.T) {
	full := Evidence{Coverage: 100, Confidence: "high"}
	base := func(change func(*Container)) Container {
		c := Container{Name: "web", Evidence: full,
			CPU:    Limit{Usage: Usage{P50: .1, P95: .2, P99: .4, Peak: .9}, Limit: ptr(2)},
			Memory: Limit{Usage: Usage{P50: 100 * mib, P95: 150 * mib, P99: 200 * mib, Peak: 210 * mib}, Limit: ptr(gib)}}
		change(&c)
		c.recommend(defaults())
		return c
	}
	for name, tc := range map[string]struct {
		change  func(*Container)
		verdict string
		cpu     float64
		memory  float64
		says    string
	}{
		"far below its limits": {func(*Container) {}, "lower", .5, 240 * mib, "well above"},
		"no limits":            {func(c *Container) { c.CPU.Limit, c.Memory.Limit = ptr(0), ptr(0) }, "set", .5, 240 * mib, "Without a limit"},
		"about right":          {func(c *Container) { c.CPU.Limit, c.Memory.Limit = ptr(.6), ptr(256*mib) }, "keep", .5, 240 * mib, ""},
		"an old agent":         {func(c *Container) { c.CPU.Limit, c.Memory.Limit = nil, nil }, "unknown", .5, 240 * mib, "Update it"},
		"too few readings":     {func(c *Container) { c.Evidence.Coverage = 20 }, "wait", .5, 240 * mib, "50% are needed"},
		// Memory follows the peak, which one reading over the limit would end.
		"a high peak": {func(c *Container) { c.Memory.Usage.Peak = 900 * mib }, "lower", .5, 960 * mib, ""},
		// What a limit held back says nothing about the need.
		"throttled":     {func(c *Container) { c.CPU.Limit, c.Throttled = ptr(.4), ptr(30) }, "raise", .5, 240 * mib, "held it back 30%"},
		"out of memory": {func(c *Container) { c.Memory.Limit, c.OutOfMemory = ptr(256*mib), ptr(2) }, "raise", .5, 384 * mib, "out of memory 2 times"},
		"restarted":     {func(c *Container) { c.Restarts = ptr(1.02) }, "lower", .5, 240 * mib, "restarted it once"},
		"idle":          {func(c *Container) { c.CPU.Usage, c.Memory.Usage = Usage{}, Usage{Peak: mib} }, "lower", .05, 32 * mib, ""},
	} {
		c := base(tc.change)
		if c.Verdict != tc.verdict || c.CPU.Recommended != tc.cpu || c.Memory.Recommended != tc.memory || !strings.Contains(strings.Join(c.Reasons, " "), tc.says) {
			t.Errorf("%s: %s, %v CPUs, %v MiB, %q", name, c.Verdict, c.CPU.Recommended, c.Memory.Recommended/mib, c.Reasons)
		}
		if c.actionable() != slices.Contains([]string{"lower", "raise", "set"}, tc.verdict) {
			t.Errorf("%s: actionable", name)
		}
	}
	// A limit that is about right is kept when the other one changes.
	c := base(func(c *Container) { c.CPU.Limit = ptr(.6) })
	if c.CPU.target() != .6 || c.Memory.target() != 240*mib {
		t.Fatalf("%v %v", c.CPU.target(), c.Memory.target())
	}
}

func TestStacks(t *testing.T) {
	list := stacksOf([]Container{
		{ServerID: "a", Name: "alone"},
		{ServerID: "a", Stack: "shop", Verdict: "lower", CPU: Limit{Limit: ptr(2), Recommended: .5, Change: "lower"}, Memory: Limit{Limit: ptr(gib), Recommended: gib, Change: "keep"}, Evidence: Evidence{Confidence: "high"}},
		{ServerID: "a", Stack: "shop", Verdict: "set", CPU: Limit{Limit: ptr(0), Recommended: .25, Change: "set"}, Memory: Limit{Limit: ptr(gib), Recommended: gib, Change: "keep"}, Evidence: Evidence{Confidence: "medium"}},
		{ServerID: "b", Stack: "shop", Verdict: "keep", Evidence: Evidence{Confidence: "low"}},
	})
	if len(list) != 2 || list[0].Containers != 2 || list[0].Changes != 2 || list[0].Unlimited != 1 || list[0].CPU != 2 || list[0].RecommendedCPU != .75 ||
		list[0].Memory != 2*gib || list[0].Confidence != "medium" || list[1].Confidence != "low" {
		t.Fatalf("%+v", list)
	}
}

func TestServerRecommendations(t *testing.T) {
	set := defaults()
	server := func(id string, cores, memory, cpu, used float64) Server {
		s := Server{ServerID: id, Server: id, Machine: "x86_64", Cores: cores, Memory: memory * gib * .97, CPUUsage: Usage{P95: cpu}, MemoryUsage: Usage{P95: used * gib}, Evidence: Evidence{Coverage: 100}}
		s.recommend(set)
		return s
	}
	big := server("big", 8, 32, 1, 5)
	if big.Verdict != "smaller" || big.RecommendedCores != 2 || big.RecommendedMemory != 8*gib || big.savingShare() != .75 {
		t.Fatalf("%+v %v", big, big.savingShare())
	}
	if s := server("full", 4, 8, 3.5, 4); s.Verdict != "larger" || s.RecommendedCores != 6 || s.RecommendedMemory != 8*gib || s.savingShare() != 0 {
		t.Fatalf("%+v", s)
	}
	if s := server("right", 4, 8, 2, 4); s.Verdict != "keep" {
		t.Fatalf("%+v", s)
	}
	short := server("new", 8, 32, 1, 5)
	short.Evidence.Coverage = 10
	short.recommend(set)
	if short.Verdict != "wait" {
		t.Fatalf("%+v", short)
	}
	// The least used Server goes onto the fullest one with room; one that
	// takes work stays, and architectures do not mix.
	arm := server("arm", 4, 8, .1, .5)
	arm.Machine = "aarch64"
	list := []Server{server("a", 4, 8, .2, .6), server("b", 4, 16, 1, 6), server("c", 8, 64, 1, 8), arm, short}
	combine(list, set)
	if c := list[0].Combine; c == nil || c.ServerID != "b" || c.CPUPercent != 30 || c.MemoryPercent != 43 {
		t.Fatalf("%+v", c)
	}
	for _, s := range list[1:] {
		if s.ServerID != "c" && s.Combine != nil {
			t.Fatalf("%s: %+v", s.ServerID, s.Combine)
		}
	}
}

func TestLimitArgs(t *testing.T) {
	got := limitArgs([]string{"--cap-add", "NET_ADMIN", "--memory=512m", "--cpus", "2", "--hostname", "web"}, .5, 256*mib)
	if want := "--cap-add NET_ADMIN --hostname web --cpus 0.5 --memory 256m --memory-swap 512m"; strings.Join(got, " ") != want {
		t.Fatal(got)
	}
	if got := limitArgs([]string{"-m", "1g", "--memory-swap", "-1"}, 2, gib); strings.Join(got, " ") != "--cpus 2 --memory 1024m --memory-swap -1" {
		t.Fatal(got)
	}
}

func TestSettingsLimits(t *testing.T) {
	for _, change := range []func(*Settings){
		func(s *Settings) { s.WindowDays = 1 }, func(s *Settings) { s.RefreshHours = 0 }, func(s *Settings) { s.CPUHeadroom = -1 },
		func(s *Settings) { s.MinCPU = 0 }, func(s *Settings) { s.MinMemoryMiB = 1 }, func(s *Settings) { s.ServerCPU = 100 },
		func(s *Settings) { s.MinCoverage = 0 }, func(s *Settings) { s.Approval.ExpiresHours = 0 },
	} {
		s := defaults()
		change(&s)
		if s.validate() == nil {
			t.Errorf("accepted %+v", s)
		}
	}
	s := defaults()
	s.Approval.Groups = []string{" ops", "", "ops", "leads "}
	if s.validate() != nil || !slices.Equal(s.Approval.Groups, []string{"ops", "leads"}) {
		t.Fatalf("%+v", s)
	}
}

const (
	envA = "aaaaaaaa-0000-4000-8000-000000000001"
	envB = "bbbbbbbb-0000-4000-8000-000000000002"
	// cacheID is the engine's ID of the container cache.
	cacheID = "c0ffee000001"
)

type fixture struct {
	*testing.T
	m        *Module
	db       *pgxpool.Pool
	mux      *http.ServeMux
	asked    []approvals.Request
	calls    []string
	replaced map[string]any
	as       []string
	refuse   string
	active   bool
	// What Core says about the container cache.
	engineID, project string
	cpu, memory       float64
	role              string
	stepUp            bool
}

func newFixture(t *testing.T) *fixture {
	raw := os.Getenv("TEST_DATABASE_URL")
	if raw == "" {
		t.Skip("TEST_DATABASE_URL required")
	}
	ctx := context.Background()
	root, err := platform.OpenDatabase(ctx, raw)
	if err != nil {
		t.Fatal(err)
	}
	schema := "t" + strings.ReplaceAll(platform.ID(), "-", "")
	if _, err = root.Exec(ctx, `CREATE SCHEMA `+schema); err != nil {
		t.Fatal(err)
	}
	cfg, err := pgxpool.ParseConfig(raw)
	if err != nil {
		t.Fatal(err)
	}
	cfg.ConnConfig.RuntimeParams["search_path"] = schema
	db, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		db.Close()
		_, _ = root.Exec(ctx, `DROP SCHEMA `+schema+` CASCADE`)
		root.Close()
	})
	for _, s := range []string{
		`CREATE TABLE IF NOT EXISTS module_migrations(module text, version integer, applied_at timestamptz DEFAULT now(), PRIMARY KEY(module,version))`,
		`CREATE TABLE environments(id uuid PRIMARY KEY, name text NOT NULL)`,
		`CREATE TABLE stacks(id uuid PRIMARY KEY, environment_id uuid, name text)`,
		`CREATE TABLE jobs(id uuid PRIMARY KEY, state text)`,
		`INSERT INTO environments VALUES('` + envA + `','edge-1'),('` + envB + `','edge-2')`,
		`INSERT INTO stacks VALUES('cccccccc-0000-4000-8000-000000000003','` + envA + `','shop')`,
	} {
		if _, err := db.Exec(ctx, s); err != nil {
			t.Fatal(err)
		}
	}
	m, err := New(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = New(ctx, db); err != nil {
		t.Fatal("a second start:", err)
	}
	f := &fixture{T: t, m: m, db: db, mux: http.NewServeMux(), active: true, stepUp: true, engineID: cacheID, cpu: 2, memory: 2 * gib, role: "admin"}
	m.Vector, m.Range = f.vector, f.points
	m.CanRead = func(_ context.Context, user, _, id string) bool { return id == envA }
	m.CanExecute = func(_ context.Context, user, _, id string) bool { return user == "ada" || id == envA }
	m.HasRight = func(_ context.Context, user, right string) bool { return user == "costs" && right == "costs.read" }
	m.Costs = func(context.Context) (map[string]float64, string, error) {
		return map[string]float64{envA: 80, envB: 20}, "EUR", nil
	}
	m.StepUp = func(w http.ResponseWriter, _ *http.Request) bool {
		if !f.stepUp {
			platform.Error(w, 403, "Sign in again")
		}
		return f.stepUp
	}
	m.ActiveUser = func(_ context.Context, id string) (platform.User, bool) {
		return platform.User{ID: id, Username: id, Role: f.role}, f.active
	}
	m.OpenApproval = func(_ context.Context, q approvals.Request) (approvals.Approval, error) {
		f.asked = append(f.asked, q)
		return approvals.Approval{ID: "approval-1"}, nil
	}
	m.API = http.HandlerFunc(f.core)
	m.Register(f.mux)
	return f
}

// core stands in for Core's container routes.
func (f *fixture) core(w http.ResponseWriter, r *http.Request) {
	f.calls = append(f.calls, r.Method+" "+r.URL.Path)
	f.as = append(f.as, platform.CurrentUser(r).Username+" via "+platform.Automation(r.Context()))
	switch {
	case strings.HasSuffix(r.URL.Path, "/containers"):
		platform.JSON(w, 200, []map[string]any{{"Id": "0ther", "Names": []string{"/cache-2"}}, {"Id": f.engineID, "Names": []string{"/cache"}}})
	case strings.HasSuffix(r.URL.Path, "/summary"):
		platform.JSON(w, 200, map[string]any{"cpuLimit": f.cpu, "memoryLimit": f.memory, "project": f.project})
	case strings.HasSuffix(r.URL.Path, "/definition"):
		platform.JSON(w, 200, map[string]any{"revision": "r1", "input": map[string]any{"name": "cache", "image": "example/cache:1", "env": []string{"A=b"}, "args": []string{"--cpus", "2", "--memory", "2g"}}})
	default:
		f.replaced = nil
		_ = json.NewDecoder(r.Body).Decode(&f.replaced)
		platform.JSON(w, 202, map[string]string{"id": "dddddddd-0000-4000-8000-000000000004"})
	}
}

func named(name, stack, service string) map[string]string {
	return map[string]string{"name": name, "container_label_com_docker_compose_project": stack, "container_label_com_docker_compose_service": service}
}

func (f *fixture) vector(_ context.Context, expr string, _ time.Time) ([]Sample, error) {
	a := strings.Contains(expr, envA)
	switch {
	case strings.Contains(expr, "node_cpu_seconds_total"):
		return []Sample{{Value: 8}}, nil
	case strings.Contains(expr, "node_memory_MemTotal"):
		return []Sample{{Value: 31 * gib}}, nil
	case strings.Contains(expr, "node_uname_info"):
		return []Sample{{Labels: map[string]string{"machine": "x86_64"}, Value: 1}}, nil
	case !a:
		return nil, nil
	case strings.Contains(expr, "working_set"):
		return []Sample{{Labels: named("cache", "", "")}, {Labels: named("shop-web-1", "shop", "web")}}, nil
	case strings.Contains(expr, "memory_limit"):
		return []Sample{{Labels: named("cache", "", ""), Value: 2 * gib}, {Labels: named("shop-web-1", "", "")}}, nil
	case strings.Contains(expr, "cpu_quota"):
		return []Sample{{Labels: named("cache", "", ""), Value: 2}}, nil
	case strings.Contains(expr, "oom_events"):
		return []Sample{{Labels: named("shop-web-1", "", ""), Value: 1}}, nil
	}
	return nil, nil
}

func (f *fixture) points(_ context.Context, expr string, start, end time.Time, step time.Duration) ([]Points, error) {
	n := int(end.Sub(start) / step)
	line := func(name string, v float64) Points {
		p := Points{Labels: map[string]string{"name": name}}
		for range n {
			p.Values = append(p.Values, v)
		}
		return p
	}
	switch {
	case strings.Contains(expr, "node_cpu"):
		return []Points{line("", 1)}, nil
	case strings.Contains(expr, "node_memory"):
		return []Points{line("", 5*gib)}, nil
	case strings.Contains(expr, "container_cpu"):
		return []Points{line("cache", .2), line("shop-web-1", .2), line("gone", 1)}, nil
	}
	return []Points{line("cache", 200*mib), line("shop-web-1", 200*mib)}, nil
}

func (f *fixture) do(user, role, method, path string, in, out any, want int) {
	f.Helper()
	var body io.Reader
	if in != nil {
		b, _ := json.Marshal(in)
		body = strings.NewReader(string(b))
	}
	r := httptest.NewRequest(method, path, body)
	r = r.WithContext(platform.WithUser(r.Context(), platform.User{ID: user, Username: user, Role: role}))
	w := httptest.NewRecorder()
	f.mux.ServeHTTP(w, r)
	if w.Code != want {
		f.Fatalf("%s %s: %d %s", method, path, w.Code, w.Body)
	}
	if out != nil {
		if err := json.Unmarshal(w.Body.Bytes(), out); err != nil {
			f.Fatal(err)
		}
	}
}

func TestRecommendationsOverHTTP(t *testing.T) {
	f := newFixture(t)
	var o Overview
	f.do("ada", "admin", "GET", "/api/right-sizing", nil, &o, 200)
	if o.ComputedAt != nil || len(o.Containers)+len(o.Servers) != 0 || !o.Approval {
		t.Fatalf("%+v", o)
	}
	f.do("vera", "viewer", "POST", "/api/right-sizing/refresh", nil, nil, 403)
	f.do("ada", "admin", "POST", "/api/right-sizing/refresh", nil, nil, 202)
	f.m.work.Wait()
	f.do("ada", "admin", "GET", "/api/right-sizing", nil, &o, 200)
	if o.ComputedAt == nil || len(o.Containers) != 2 || len(o.Servers) != 2 || len(o.Stacks) != 1 || o.Stacks[0].StackID == "" {
		t.Fatalf("%+v", o)
	}
	cache, web := o.Containers[0], o.Containers[1]
	if cache.Verdict != "lower" || cache.CPU.Recommended != .25 || cache.Memory.Recommended != 240*mib || !cache.CanApply || cache.Evidence.Confidence != "high" ||
		cache.Evidence.To.Sub(cache.Evidence.From) != 14*24*time.Hour {
		t.Fatalf("%+v", cache)
	}
	// A Stack's container is changed in its Stack.
	if web.Verdict != "set" || web.CanApply || web.Service != "web" || !strings.Contains(strings.Join(web.Reasons, " "), "out of memory once") {
		t.Fatalf("%+v", web)
	}
	// Both Servers could be smaller, or one could move onto the other.
	if s := o.Servers[0]; s.Verdict != "smaller" || s.Saving == nil || *s.Saving != (Money{"60.00", "EUR"}) || s.Combine == nil || s.Combine.ServerID != envB || s.CombineSaving.Amount != "80.00" {
		t.Fatalf("%+v", o.Servers[0])
	}
	if o.Saving == nil || o.Saving.Amount != "95.00" {
		t.Fatalf("%+v", o.Saving)
	}
	// Others see the Servers they may read, no money, no name of a Server
	// they may not read, and nothing to apply.
	f.do("vera", "viewer", "GET", "/api/right-sizing", nil, &o, 200)
	if len(o.Servers) != 1 || o.Servers[0].Combine != nil || o.Servers[0].Cost != nil || o.Servers[0].Saving != nil || o.Manage || o.Containers[0].CanApply {
		t.Fatalf("%+v", o)
	}
	o = Overview{}
	f.do("costs", "viewer", "GET", "/api/right-sizing", nil, &o, 200)
	if o.Servers[0].Saving == nil {
		t.Fatal("the View Costs right shows no saving")
	}
	// Reading never changes a container.
	if len(f.calls) != 0 {
		t.Fatal(f.calls)
	}
}

func TestSettingsOverHTTP(t *testing.T) {
	f := newFixture(t)
	var s Settings
	f.do("vera", "viewer", "GET", "/api/right-sizing/settings", nil, nil, 403)
	f.do("ada", "admin", "GET", "/api/right-sizing/settings", nil, &s, 200)
	s.WindowDays = 7
	f.do("oscar", "operator", "PUT", "/api/right-sizing/settings", s, nil, 403)
	f.do("ada", "admin", "PUT", "/api/right-sizing/settings", s, &s, 200)
	if s.Version != 1 {
		t.Fatal(s.Version)
	}
	stale := s
	stale.Version = 0
	f.do("ada", "admin", "PUT", "/api/right-sizing/settings", stale, nil, 409)
	// Turning approvals off needs a recent sign-in.
	s.Approval.Required = false
	f.stepUp = false
	f.do("ada", "admin", "PUT", "/api/right-sizing/settings", s, nil, 403)
	f.stepUp = true
	f.do("ada", "admin", "PUT", "/api/right-sizing/settings", s, &s, 200)
	if got, _ := f.m.settings(context.Background()); got.WindowDays != 7 || got.Approval.Required || got.Version != 2 {
		t.Fatalf("%+v", got)
	}
	s.WindowDays = 3
	f.do("ada", "admin", "PUT", "/api/right-sizing/settings", s, nil, 400)
}

func TestApplyWithApproval(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	if err := f.m.Compute(ctx); err != nil {
		t.Fatal(err)
	}
	in := RequestInput{ServerID: envA, Container: "cache", CPU: .25, Memory: 240 * mib}
	post := func(change func(*RequestInput), user, role string, want int) Request {
		t.Helper()
		i := in
		change(&i)
		var q Request
		f.do(user, role, "POST", "/api/right-sizing/requests", i, &q, want)
		return q
	}
	same := func(*RequestInput) {}
	post(same, "oscar", "operator", 403)
	post(func(i *RequestInput) { i.ServerID = envB }, "eve", "admin", 404)
	post(func(i *RequestInput) { i.Container = "none" }, "ada", "admin", 404)
	post(func(i *RequestInput) { i.Memory = 64 * mib }, "ada", "admin", 409)
	post(func(i *RequestInput) { i.Container = "shop-web-1" }, "ada", "admin", 409)
	f.stepUp = false
	post(same, "ada", "admin", 403)
	// The review only reads, and needs no recent sign-in.
	review := func(user, role string, want int) (v platform.Review) {
		t.Helper()
		f.do(user, role, "POST", "/api/right-sizing/requests/review", in, &v, want)
		return v
	}
	review("oscar", "operator", 403)
	if v := review("ada", "admin", 200); v.Blocked || v.Action != "Request Change" || v.Approval.State != "required" || v.Total != 3 || v.Changes[1].Detail != "From 2 CPUs to 0.25 CPUs" || v.Changes[2].Detail != "From 2048 MiB to 240 MiB" {
		t.Fatalf("%+v", v)
	}
	f.cpu = 1
	if v := review("ada", "admin", 200); !v.Blocked || !strings.Contains(v.Prerequisites[0].Detail, "limits are not the ones") {
		t.Fatalf("%+v", v)
	}
	f.cpu = 2
	if list, err := f.m.load(ctx, ``); err != nil || len(list) != 0 || len(f.asked) != 0 {
		t.Fatalf("a review wrote: %+v %v", list, err)
	}
	f.stepUp = true
	q := post(same, "ada", "admin", 201)
	if v := review("ada", "admin", 200); !v.Blocked || v.Prerequisites[1].State != platform.CheckUnmet {
		t.Fatalf("%+v", v)
	}
	if q.State != "approval" || q.ApprovalID != "approval-1" || len(f.asked) != 1 || slices.ContainsFunc(f.calls, func(c string) bool { return !strings.HasPrefix(c, "GET ") }) {
		t.Fatalf("%+v, %v", q, f.calls)
	}
	if a := f.asked[0]; a.Kind != ApprovalKind || !a.StepUp || !a.DisallowSelf || a.StartedBy.ID != "ada" || !strings.Contains(a.Description, "from 2 CPUs to 0.25 CPUs and the memory limit from 2048 MiB to 240 MiB") {
		t.Fatalf("%+v", a)
	}
	post(same, "ada", "admin", 409)
	a := approvals.Approval{ID: "approval-1", RunID: q.ID, State: "approved", Responder: "bea"}
	if ok, _ := f.m.ApprovalPermit(ctx, a, platform.User{ID: "eve"}); !ok {
		t.Fatal("someone with execute access may not answer")
	}
	f.m.CanExecute = func(context.Context, string, string, string) bool { return false }
	if ok, _ := f.m.ApprovalPermit(ctx, a, platform.User{ID: "eve"}); ok {
		t.Fatal("someone without access to the Server may answer")
	}
	f.calls, f.as = nil, nil
	f.m.ApprovalResolved(ctx, a)
	f.m.ApprovalResolved(ctx, a)
	base := "/api/environments/" + envA + "/containers"
	if !slices.Equal(f.calls, []string{"GET " + base, "GET " + base + "/" + cacheID + "/definition", "GET " + base + "/" + cacheID + "/summary", "POST " + base + "/" + cacheID + "/replace"}) || f.as[3] != "ada via right-sizing" {
		t.Fatalf("%v %v", f.calls, f.as)
	}
	if f.replaced["revision"] != "r1" || f.replaced["confirm"] != true || f.replaced["image"] != "example/cache:1" {
		t.Fatalf("%v", f.replaced)
	}
	if args, _ := json.Marshal(f.replaced["args"]); string(args) != `["--cpus","0.25","--memory","240m","--memory-swap","480m"]` {
		t.Fatal(string(args))
	}
	var report Report
	read := func() Request {
		t.Helper()
		report = Report{}
		f.do("ada", "admin", "GET", "/api/right-sizing/requests", nil, &report, 200)
		return report.Requests[0]
	}
	if _, err := f.db.Exec(ctx, `INSERT INTO jobs VALUES('dddddddd-0000-4000-8000-000000000004','running')`); err != nil {
		t.Fatal(err)
	}
	if got := read(); got.State != "applying" || got.ExecutionID == "" || report.Applied != 0 {
		t.Fatalf("%+v", got)
	}
	if _, err := f.db.Exec(ctx, `UPDATE jobs SET state='succeeded'`); err != nil {
		t.Fatal(err)
	}
	if got := read(); got.State != "applied" || got.FinishedAt == nil || report.Applied != 1 || report.CPUFreed != 1.75 || report.MemoryFreed != 2*gib-240*mib {
		t.Fatalf("%+v", report)
	}

	// Rejected, and approved after the person left: nothing is changed.
	f.m.CanExecute, f.calls = nil, nil
	q = post(same, "ada", "admin", 201)
	f.m.ApprovalResolved(ctx, approvals.Approval{RunID: q.ID, State: "expired"})
	if got := read(); got.State != "rejected" || !strings.Contains(got.Message, "expired") {
		t.Fatalf("%+v", got)
	}
	q = post(same, "ada", "admin", 201)
	f.active, f.calls = false, nil
	f.m.ApprovalResolved(ctx, approvals.Approval{RunID: q.ID, State: "approved"})
	if got := read(); got.State != "failed" || len(f.calls) != 0 {
		t.Fatalf("%+v, %v", got, f.calls)
	}
	// Others see the changes on the Servers they may read.
	f.m.CanRead = func(context.Context, string, string, string) bool { return false }
	f.do("vera", "viewer", "GET", "/api/right-sizing/requests", nil, &report, 200)
	if len(report.Requests) != 0 {
		t.Fatalf("%+v", report)
	}
}

func TestApplyDirectlyAndRefusals(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	if err := f.m.Compute(ctx); err != nil {
		t.Fatal(err)
	}
	s := defaults()
	s.Approval.Required = false
	f.do("ada", "admin", "PUT", "/api/right-sizing/settings", s, nil, 200)
	in := RequestInput{ServerID: envA, Container: "cache", CPU: .25, Memory: 240 * mib}
	// What Core refuses, such as a change freeze, fails the request with
	// Core's words.
	core := f.m.API
	f.m.API = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "POST" && f.refuse != "" {
			platform.Error(w, 409, f.refuse)
			return
		}
		f.core(w, r)
	})
	f.refuse = "A change freeze is on until Monday"
	f.do("ada", "admin", "POST", "/api/right-sizing/requests", in, nil, 409)
	list, err := f.m.load(ctx, ``)
	if err != nil || len(list) != 1 || list[0].State != "failed" || list[0].Message != f.refuse {
		t.Fatalf("%+v %v", list, err)
	}
	f.refuse, f.m.API = "", core
	var v platform.Review
	f.do("ada", "admin", "POST", "/api/right-sizing/requests/review", in, &v, 200)
	if v.Blocked || v.Action != "Replace Container" || v.Approval.State != "none" {
		t.Fatalf("%+v", v)
	}
	var q Request
	f.do("ada", "admin", "POST", "/api/right-sizing/requests", in, &q, 201)
	if q.State != "applying" || q.ExecutionID == "" || len(f.asked) != 0 {
		t.Fatalf("%+v", q)
	}
	// An edition without containers only recommends.
	f.m.API = nil
	var o Overview
	f.do("ada", "admin", "GET", "/api/right-sizing", nil, &o, 200)
	if o.Containers[0].CanApply || o.Containers[0].Request != q.ID {
		t.Fatalf("%+v", o.Containers[0])
	}
	f.do("ada", "admin", "POST", "/api/right-sizing/requests", in, nil, 409)
	// A failed read keeps the last recommendations.
	f.m.Vector = func(context.Context, string, time.Time) ([]Sample, error) { return nil, errors.New("no store") }
	if f.m.Compute(ctx) == nil {
		t.Fatal("no error")
	}
	f.do("ada", "admin", "GET", "/api/right-sizing", nil, &o, 200)
	if len(o.Containers) != 2 {
		t.Fatal("the recommendations are gone")
	}
}

// TestApplyChecksAgain: an Approval may take days. What the recommendation
// was made for must still be there, and the person who asked still an
// administrator.
func TestApplyChecksAgain(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	if err := f.m.Compute(ctx); err != nil {
		t.Fatal(err)
	}
	in := RequestInput{ServerID: envA, Container: "cache", CPU: .25, Memory: 240 * mib}
	reset := func() {
		f.engineID, f.project, f.cpu, f.memory, f.role, f.calls = cacheID, "", 2, 2*gib, "admin", nil
	}
	for name, tc := range map[string]struct {
		change func()
		says   string
		asking bool // refused when asking too
	}{
		"another container": {func() { f.engineID = "c0ffee000002" }, "Another container", false},
		"in a Stack":        {func() { f.project = "shop" }, "belongs to a Stack", true},
		"another CPU limit": {func() { f.cpu = 1 }, "limits are not the ones", true},
		"no memory limit":   {func() { f.memory = 0 }, "limits are not the ones", true},
		"no administrator":  {func() { f.role = "operator" }, "not an administrator", false},
	} {
		t.Run(name, func(t *testing.T) {
			f.T = t
			reset()
			var q Request
			f.do("ada", "admin", "POST", "/api/right-sizing/requests", in, &q, 201)
			tc.change()
			f.m.ApprovalResolved(ctx, approvals.Approval{RunID: q.ID, State: "approved"})
			list, err := f.m.load(ctx, `WHERE id::text=$1`, q.ID)
			if err != nil || list[0].State != "failed" || !strings.Contains(list[0].Message, tc.says) {
				t.Fatalf("%+v %v", list, err)
			}
			if tc.asking {
				f.do("ada", "admin", "POST", "/api/right-sizing/requests", in, nil, 409)
			}
			for _, c := range f.calls {
				if !strings.HasPrefix(c, "GET ") {
					t.Fatal(c)
				}
			}
		})
	}
}
