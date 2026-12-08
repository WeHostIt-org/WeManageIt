package live

import (
	"bufio"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"wemanageit/internal/platform"
)

// testDB opens a fresh schema with the tables the triggers watch, reduced
// to the columns they read, and returns a pool opener for it, so a test
// can stand up several Cores sharing one database.
func testDB(t *testing.T) func() *pgxpool.Pool {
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
	schema := "live_test_" + strings.ReplaceAll(platform.ID(), "-", "")
	if _, err = root.Exec(ctx, "CREATE SCHEMA "+schema); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { root.Exec(context.Background(), "DROP SCHEMA "+schema+" CASCADE") })
	u, _ := url.Parse(raw)
	q := u.Query()
	q.Set("search_path", schema)
	u.RawQuery = q.Encode()
	open := func() *pgxpool.Pool {
		db, err := platform.OpenDatabase(ctx, u.String())
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(db.Close)
		return db
	}
	if _, err = open().Exec(ctx, `CREATE TABLE jobs(id uuid PRIMARY KEY,resource text NOT NULL,actor_id uuid NOT NULL,state text NOT NULL,output text NOT NULL DEFAULT '');
CREATE TABLE vuln_plans(id uuid PRIMARY KEY,status text NOT NULL DEFAULT 'draft');
CREATE TABLE vuln_runs(id uuid PRIMARY KEY,plan_id uuid NOT NULL,status text NOT NULL DEFAULT 'queued');
CREATE TABLE vuln_findings(id uuid PRIMARY KEY,fix_state text NOT NULL DEFAULT 'unchecked');`); err != nil {
		t.Fatal(err)
	}
	return open
}

// core starts a module the way a Core does, until the test ends.
func core(t *testing.T, db *pgxpool.Pool) *Module {
	t.Helper()
	m, err := New(context.Background(), db)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	go m.Run(ctx)
	deadline := time.Now().Add(10 * time.Second)
	for m.pid.Load() == 0 {
		if time.Now().After(deadline) {
			t.Fatal("not listening")
		}
		time.Sleep(10 * time.Millisecond)
	}
	return m
}

// next waits for a subscriber's next delivery.
func next(t *testing.T, s *subscriber) ([]Event, bool) {
	t.Helper()
	select {
	case <-s.wake:
		return s.take()
	case <-time.After(10 * time.Second):
		t.Fatal("no delivery")
		return nil, false
	}
}

func ids(events []Event) []string {
	var out []string
	for _, e := range events {
		out = append(out, e.Kind+":"+e.ID)
	}
	slices.Sort(out)
	return out
}

func TestChangesReachEveryCore(t *testing.T) {
	open := testDB(t)
	writer, reader := open(), open()
	core(t, writer)
	other := core(t, reader)
	s, _ := other.subscribe("u1")
	defer other.unsubscribe(s)
	ctx := context.Background()
	plan, run := platform.ID(), platform.ID()
	// A write on one Core (or a worker) reaches a stream on another.
	if _, err := writer.Exec(ctx, `WITH p AS (INSERT INTO vuln_plans(id) VALUES($1)) INSERT INTO vuln_runs(id,plan_id) VALUES($2,$1)`, plan, run); err != nil {
		t.Fatal(err)
	}
	got := map[string]bool{}
	for len(got) < 2 {
		batch, _ := next(t, s)
		for _, e := range batch {
			got[e.Kind+":"+e.ID] = true
		}
	}
	for _, want := range []string{"api:/vulnerabilities/plans/" + plan, "api:/vulnerabilities/runs/" + run} {
		if !got[want] {
			t.Fatalf("missing %s in %v", want, got)
		}
	}
	// Bulk changes to findings come once per statement, without ids.
	if _, err := writer.Exec(ctx, `INSERT INTO vuln_findings(id) SELECT gen_random_uuid() FROM generate_series(1,50)`); err != nil {
		t.Fatal(err)
	}
	batch, _ := next(t, s)
	if got := ids(batch); !slices.Equal(got, []string{"api:/vulnerabilities/findings"}) {
		t.Fatalf("findings: %v", got)
	}
}

func TestJobsPublishStateChangesOnly(t *testing.T) {
	db := testDB(t)()
	m := core(t, db)
	s, _ := m.subscribe("u1")
	defer m.unsubscribe(s)
	ctx := context.Background()
	id, actor := platform.ID(), platform.ID()
	if _, err := db.Exec(ctx, `INSERT INTO jobs(id,resource,actor_id,state) VALUES($1,'vulnerability-remediation:p1',$2,'pending')`, id, actor); err != nil {
		t.Fatal(err)
	}
	batch, _ := next(t, s)
	if len(batch) != 1 || batch[0].Kind != "job" || batch[0].ID != id || batch[0].Resource != "vulnerability-remediation:p1" || batch[0].actor != actor {
		t.Fatalf("insert: %+v", batch)
	}
	// Output is written constantly while a job runs; it publishes nothing.
	if _, err := db.Exec(ctx, `UPDATE jobs SET output=output||'line' WHERE id=$1`, id); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(ctx, `UPDATE jobs SET state='succeeded' WHERE id=$1`, id); err != nil {
		t.Fatal(err)
	}
	batch, _ = next(t, s)
	if len(batch) != 1 || batch[0].ID != id {
		t.Fatalf("state change: %+v", batch)
	}
	select {
	case <-s.wake:
		t.Fatalf("unexpected delivery: %v", s.pending)
	case <-time.After(3 * coalesce):
	}
}

func TestReconnectAsksForResync(t *testing.T) {
	db := testDB(t)()
	m := core(t, db)
	s, _ := m.subscribe("u1")
	defer m.unsubscribe(s)
	ctx := context.Background()
	old := m.pid.Load()
	if _, err := db.Exec(ctx, `SELECT pg_terminate_backend($1)`, old); err != nil {
		t.Fatal(err)
	}
	// Whatever changed while it was gone is unknown: every view refetches.
	if _, resync := next(t, s); !resync {
		t.Fatal("no resync after reconnect")
	}
	if m.pid.Load() == old {
		t.Fatal("same connection")
	}
	plan := platform.ID()
	if _, err := db.Exec(ctx, `INSERT INTO vuln_plans(id) VALUES($1)`, plan); err != nil {
		t.Fatal(err)
	}
	batch, _ := next(t, s)
	if got := ids(batch); !slices.Equal(got, []string{"api:/vulnerabilities/plans/" + plan}) {
		t.Fatalf("after reconnect: %v", got)
	}
}

func TestStreamLimits(t *testing.T) {
	m := &Module{subs: map[*subscriber]struct{}{}, byUser: map[string]int{}}
	var held []*subscriber
	for i := 0; i < streamsPerUser; i++ {
		s, ok := m.subscribe("u1")
		if !ok {
			t.Fatalf("stream %d refused", i)
		}
		held = append(held, s)
	}
	if _, ok := m.subscribe("u1"); ok {
		t.Fatal("over the per-person limit")
	}
	if _, ok := m.subscribe("u2"); !ok {
		t.Fatal("another person refused")
	}
	m.unsubscribe(held[0])
	if _, ok := m.subscribe("u1"); !ok {
		t.Fatal("closing a stream frees its place")
	}
}

func TestSlowStreamResyncs(t *testing.T) {
	s := &subscriber{wake: make(chan struct{}, 1)}
	for i := 0; i <= pendingLimit; i++ {
		s.deliver([]Event{{Kind: "api", ID: "/x"}}, false)
	}
	if p, resync := s.take(); !resync || p != nil {
		t.Fatalf("pending %d, resync %v", len(p), resync)
	}
}

// stream opens the event stream as u and returns its "change" events.
func stream(t *testing.T, m *Module, u platform.User) <-chan []Event {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		m.events(w, r.WithContext(platform.WithUser(r.Context(), u)))
	}))
	t.Cleanup(srv.Close)
	// Cleanups run last first: the client hangs up before the server closes.
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	req, _ := http.NewRequestWithContext(ctx, "GET", srv.URL, nil)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	if res.StatusCode != 200 || res.Header.Get("Content-Type") != "text/event-stream" {
		t.Fatalf("status %d %s", res.StatusCode, res.Header.Get("Content-Type"))
	}
	out := make(chan []Event, 16)
	opened := make(chan struct{})
	go func() {
		defer res.Body.Close()
		sc := bufio.NewScanner(res.Body)
		event := ""
		for sc.Scan() {
			line := sc.Text()
			switch {
			case strings.HasPrefix(line, "event: "):
				event = strings.TrimPrefix(line, "event: ")
				if event == "open" {
					close(opened)
				}
			case strings.HasPrefix(line, "data: ") && event == "change":
				var batch []Event
				_ = json.Unmarshal([]byte(strings.TrimPrefix(line, "data: ")), &batch)
				out <- batch
			}
		}
	}()
	select {
	case <-opened:
	case <-time.After(10 * time.Second):
		t.Fatal("stream did not open")
	}
	return out
}

func TestStreamsOnlyWhatThePersonMayRead(t *testing.T) {
	db := testDB(t)()
	m := core(t, db)
	// Viewers read plans but not runs, in this test's permission model.
	m.CanReadPath = func(r *http.Request, path string) bool {
		u := platform.CurrentUser(r)
		return u.Role == "admin" || strings.HasPrefix(path, "/api/vulnerabilities/plans/")
	}
	admin := platform.User{ID: platform.ID(), Username: "root", Role: "admin"}
	viewer := platform.User{ID: platform.ID(), Username: "viewer", Role: "viewer"}
	operator := platform.User{ID: platform.ID(), Username: "op", Role: "operator"}
	streams := map[string]<-chan []Event{"admin": stream(t, m, admin), "viewer": stream(t, m, viewer), "operator": stream(t, m, operator)}
	ctx := context.Background()
	plan, run, own, other := platform.ID(), platform.ID(), platform.ID(), platform.ID()
	if _, err := db.Exec(ctx, `WITH p AS (INSERT INTO vuln_plans(id) VALUES($1)), r AS (INSERT INTO vuln_runs(id,plan_id) VALUES($2,$1))
INSERT INTO jobs(id,resource,actor_id,state) VALUES($3,'r1',$5,'pending'),($4,'r2',$6,'pending')`, plan, run, own, other, operator.ID, admin.ID); err != nil {
		t.Fatal(err)
	}
	want := map[string][]string{
		"admin":    {"api:/vulnerabilities/plans/" + plan, "api:/vulnerabilities/runs/" + run, "job:" + other, "job:" + own},
		"viewer":   {"api:/vulnerabilities/plans/" + plan},
		"operator": {"api:/vulnerabilities/plans/" + plan, "job:" + own},
	}
	slices.Sort(want["admin"])
	slices.Sort(want["operator"])
	for name, ch := range streams {
		var got []string
		deadline := time.After(10 * time.Second)
		for len(got) < len(want[name]) {
			select {
			case batch := <-ch:
				got = append(got, ids(batch)...)
				slices.Sort(got)
			case <-deadline:
				t.Fatalf("%s: got %v, want %v", name, got, want[name])
			}
		}
		if !slices.Equal(got, want[name]) {
			t.Fatalf("%s: got %v, want %v", name, got, want[name])
		}
	}
	// Events never carry who started a job.
	for _, e := range []Event{{Kind: "job", ID: "j", actor: "secret"}} {
		raw, _ := json.Marshal(e)
		if strings.Contains(string(raw), "secret") {
			t.Fatalf("actor leaked: %s", raw)
		}
	}
}

func TestRevokedAccessClosesTheStream(t *testing.T) {
	db := testDB(t)()
	m := core(t, db)
	m.Sockets = platform.NewRegistry()
	u := platform.User{ID: platform.ID(), Role: "admin"}
	stream(t, m, u)
	if n := m.Sockets.Count(func(s platform.LiveSocket) bool { return s.Kind == "events" && s.UserID == u.ID }); n != 1 {
		t.Fatalf("registered %d", n)
	}
	m.Sockets.CloseUser(u.ID, "suspended")
	deadline := time.Now().Add(10 * time.Second)
	for {
		m.mu.Lock()
		n := len(m.subs)
		m.mu.Unlock()
		if n == 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("stream still open")
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestWatchPublishesSuccessfulWrites(t *testing.T) {
	db := testDB(t)()
	m := core(t, db)
	s, _ := m.subscribe("u1")
	defer m.unsubscribe(s)
	h := m.Watch(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/bad") {
			http.Error(w, "no", 400)
			return
		}
		w.WriteHeader(200)
	}))
	for _, c := range []struct{ method, path string }{
		{"GET", "/api/vulnerabilities/plans/a"},        // reads publish nothing
		{"PUT", "/api/vulnerabilities/plans/a/bad"},    // nor failed writes
		{"POST", "/api/auth/login"},                    // nor signing in
		{"PUT", "/api/vulnerabilities/plans/a/review"}, // this one does
	} {
		h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(c.method, c.path, nil))
	}
	batch, _ := next(t, s)
	if got := ids(batch); !slices.Equal(got, []string{"api:/vulnerabilities/plans/a/review"}) {
		t.Fatalf("published %v", got)
	}
	// Publish works inside a transaction and only when it commits.
	ctx := context.Background()
	tx, err := db.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err = Publish(ctx, tx, "/rolled/back"); err != nil {
		t.Fatal(err)
	}
	_ = tx.Rollback(ctx)
	if err = Publish(ctx, db, "/committed"); err != nil {
		t.Fatal(err)
	}
	batch, _ = next(t, s)
	if got := ids(batch); !slices.Equal(got, []string{"api:/committed"}) {
		t.Fatalf("published %v", got)
	}
}

func TestClosingThePoolStopsListening(t *testing.T) {
	open := testDB(t)
	db, watcher := open(), open()
	m, err := New(context.Background(), db)
	if err != nil {
		t.Fatal(err)
	}
	// A Core stopped by closing its pool, without ending Run's context.
	done := make(chan struct{})
	go func() { m.Run(context.Background()); close(done) }()
	deadline := time.Now().Add(10 * time.Second)
	for m.pid.Load() == 0 {
		if time.Now().After(deadline) {
			t.Fatal("not listening")
		}
		time.Sleep(10 * time.Millisecond)
	}
	db.Close()
	select {
	case <-done:
	case <-time.After(15 * time.Second):
		t.Fatal("still running after its pool closed")
	}
	// Run closed the connection before returning, but its server process
	// leaves pg_stat_activity only once it has exited, which a loaded
	// server can take a while to do.
	deadline = time.Now().Add(15 * time.Second)
	for {
		var alive bool
		if err := watcher.QueryRow(context.Background(), `SELECT EXISTS(SELECT 1 FROM pg_stat_activity WHERE pid=$1)`, m.pid.Load()).Scan(&alive); err != nil {
			t.Fatal(err)
		}
		if !alive {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the listening connection is still open")
		}
		time.Sleep(50 * time.Millisecond)
	}
}
