package observability

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

// liveEvents collects the paths published on the schema's live channel.
type liveEvents struct {
	mu    sync.Mutex
	paths []string
}

func listenLive(t *testing.T, db *pgxpool.Pool) *liveEvents {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	c, err := db.Acquire(ctx)
	if err != nil {
		t.Fatal(err)
	}
	conn := c.Hijack()
	var schema string
	if err := conn.QueryRow(ctx, `SELECT current_schema()`).Scan(&schema); err != nil {
		t.Fatal(err)
	}
	if _, err := conn.Exec(ctx, `LISTEN "wmi_live:`+schema+`"`); err != nil {
		t.Fatal(err)
	}
	ev := &liveEvents{}
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			n, err := conn.WaitForNotification(ctx)
			if err != nil {
				return
			}
			var p struct {
				K string `json:"k"`
				I string `json:"i"`
			}
			if json.Unmarshal([]byte(n.Payload), &p) == nil && p.K == "api" {
				ev.mu.Lock()
				ev.paths = append(ev.paths, p.I)
				ev.mu.Unlock()
			}
		}
	}()
	t.Cleanup(func() {
		cancel()
		<-done
		_ = conn.Close(context.Background())
	})
	return ev
}

// take waits briefly, then reports how often path was published since
// the last take, and forgets what it has seen.
func (e *liveEvents) take(settle time.Duration) map[string]int {
	time.Sleep(settle)
	e.mu.Lock()
	defer e.mu.Unlock()
	out := map[string]int{}
	for _, p := range e.paths {
		out[p]++
	}
	e.paths = nil
	return out
}

// shortThrottle sets m's throttle window, and waits for trailing publishes
// before the database closes. Call it after testModule, so its cleanup
// runs first.
func shortThrottle(t *testing.T, m *Module, d time.Duration) {
	m.live.mu.Lock()
	m.live.every = d
	m.live.mu.Unlock()
	t.Cleanup(m.live.pending.Wait)
}

func TestEvaluatorPublishesStateChanges(t *testing.T) {
	m, db := testModule(t)
	shortThrottle(t, m, 50*time.Millisecond)
	h, _ := mux(m)
	ev := listenLive(t, db)
	ctx := context.Background()
	rule := createRule(t, h, thresholdRule("LiveLoad", "live_load", 60, 0))
	path := "/observe/rules/" + rule.UID
	base := time.Now().Add(-10 * time.Minute).Truncate(time.Second)
	step := func(sec int, v float64) map[string]int {
		t.Helper()
		at := base.Add(time.Duration(sec) * time.Second)
		writeSample(t, m, "live_load", map[string]string{"job": "api"}, at, v)
		if err := m.evalGroup(ctx, rule.Group.ID, at); err != nil {
			t.Fatal(err)
		}
		return ev.take(300 * time.Millisecond)
	}
	if got := step(0, 5); got[path] != 1 {
		t.Fatalf("normal to pending: %v", got)
	}
	if got := step(30, 5); got[path] != 0 {
		t.Fatalf("still pending published: %v", got)
	}
	if got := step(60, 5); got[path] != 1 {
		t.Fatalf("pending to firing: %v", got)
	}
}

func TestPublishSoonThrottles(t *testing.T) {
	m, db := testModule(t)
	shortThrottle(t, m, 3*time.Second)
	ev := listenLive(t, db)
	for i := 0; i < 20; i++ {
		m.publishSoon("/observe/scrape-jobs/x")
	}
	// The first goes now and the rest once, when the window ends. Only
	// the total is counted: a busy database delays both.
	if got := ev.take(10 * time.Second); got["/observe/scrape-jobs/x"] != 2 {
		t.Fatalf("published %v, want the first and one trailing", got)
	}
}

func TestBackgroundChangesPublish(t *testing.T) {
	m, db := testModule(t)
	shortThrottle(t, m, 10*time.Millisecond)
	h, _ := mux(m)
	ev := listenLive(t, db)
	ctx := context.Background()

	// A data source's health: published when it changes, not when it stays.
	down := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(503) }))
	defer down.Close()
	w := call(t, h, "POST", "/api/observe/datasources", map[string]any{"name": "Flaky", "kind": "prometheus", "url": down.URL, "allowPrivate": true}, adminUser, nil)
	if w.Code != 201 {
		t.Fatalf("create: %d %s", w.Code, w.Body)
	}
	var ds Datasource
	_ = json.Unmarshal(w.Body.Bytes(), &ds)
	src, err := m.source(ctx, ds.ID)
	if err != nil {
		t.Fatal(err)
	}
	m.check(ctx, src)
	if got := ev.take(200 * time.Millisecond); got["/observe/datasources/"+ds.UID] != 1 {
		t.Fatalf("first check: %v", got)
	}
	src, _ = m.source(ctx, ds.ID)
	m.check(ctx, src)
	if got := ev.take(200 * time.Millisecond); got["/observe/datasources/"+ds.UID] != 0 {
		t.Fatalf("unchanged health published: %v", got)
	}

	// Silences that end and snapshots that expire.
	if w := call(t, h, "POST", "/api/observe/silences", SilenceInput{Matchers: []Matcher{{"job", "=", "api"}}, EndsAt: time.Now().Add(time.Hour), Comment: "deploy"}, operatorUser, nil); w.Code != 201 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	if _, err := db.Exec(ctx, `UPDATE obs_silences SET starts_at=now()-interval '2 hours', ends_at=now()-interval '1 minute'`); err != nil {
		t.Fatal(err)
	}
	if _, _, err := m.storeSnapshot(ctx, "old", nil, nil, "admin", time.Hour); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(ctx, `UPDATE obs_snapshots SET expires_at=now()-interval '1 minute'`); err != nil {
		t.Fatal(err)
	}
	ev.take(100 * time.Millisecond)
	m.expireOther(ctx)
	if got := ev.take(200 * time.Millisecond); got["/observe/silences"] != 1 || got["/observe/snapshots"] != 1 {
		t.Fatalf("expiry: %v", got)
	}
	m.expireOther(ctx)
	if got := ev.take(200 * time.Millisecond); len(got) != 0 {
		t.Fatalf("nothing expired, yet: %v", got)
	}

	// An SLO's rules show on Alert rules.
	in := SLOInput{Name: "Live", SLI: SLI{Type: "ratio", Good: `ok_total`, Total: `all_total`}, Target: 0.99, WindowDays: 7, Alerting: SLOAlerting{FastBurn: true}}
	if w := call(t, h, "POST", "/api/observe/slos", in, operatorUser, nil); w.Code != 201 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	if got := ev.take(200 * time.Millisecond); got["/observe/rules"] != 1 {
		t.Fatalf("SLO save: %v", got)
	}

	// Settings saved by background work, and a copy's progress.
	s := m.Current()
	if err := m.saveSettings(ctx, s, s.Version); err != nil {
		t.Fatal(err)
	}
	m.progress("metrics", "Copying 1 of 4 six-hour windows")
	got := ev.take(200 * time.Millisecond)
	if got["/observe/settings"] != 1 || got["/observe/storage"] < 1 {
		t.Fatalf("settings and progress: %v", got)
	}
	w = call(t, h, "GET", "/api/observe/storage", nil, adminUser, nil)
	var st struct {
		Progress map[string]string `json:"migrationProgress"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &st)
	if st.Progress["metrics"] != "Copying 1 of 4 six-hour windows" {
		t.Fatalf("progress: %s", w.Body)
	}
}

func TestSameTargets(t *testing.T) {
	a := []TargetState{{Target: "a:9100", Up: true}, {Target: "b:9100", Up: false, Error: "refused"}}
	b := []TargetState{{Target: "a:9100", Up: true, Samples: 9, At: time.Now()}, {Target: "b:9100", Up: false, Error: "refused"}}
	if !sameTargets(a, b) {
		t.Fatal("samples and times are not a change")
	}
	b[1].Up = true
	if sameTargets(a, b) || sameTargets(a, a[:1]) {
		t.Fatal("health and targets are")
	}
}
