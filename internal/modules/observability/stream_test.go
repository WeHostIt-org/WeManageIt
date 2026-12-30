package observability

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sort"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"wemanageit/internal/platform"
	"wemanageit/internal/telemetry/ingest"
	"wemanageit/internal/telemetry/model"
)

// Live data against PostgreSQL (O15): how soon a sample is readable per
// ingest path, a panel batch's cost, and panel streams applying the
// viewer's rights on every run and closing when the session ends.

// TestLiveLatencyByPath writes one sample per ingest path, timestamped now,
// and measures how long until a query reads it. Points are readable before
// the store flushes, so this is Core's share of the delay; agents and scrape
// jobs add up to one collection interval before they send.
func TestLiveLatencyByPath(t *testing.T) {
	m, db := testModule(t)
	seed(t, m, db)
	private, _ := mux(m)
	for _, source := range []string{"agent", "scrape:node", "otlp", "remote_write"} {
		name := "latency_" + strings.NewReplacer(":", "_").Replace(source)
		now := time.Now()
		s := model.Series{Labels: model.FromMap(map[string]string{"__name__": name, "instance": "x"}), Samples: []model.Sample{{T: now.UnixMilli(), V: 1}}}
		if err := m.write(context.Background(), ingest.Sender{Environment: envA, Source: source, Agent: envA}, ingest.Batch{Series: []model.Series{s}}); err != nil {
			t.Fatal(err)
		}
		body := map[string]any{"from": "now-1m", "to": "now", "queries": []map[string]any{{"refId": "A", "datasource": map[string]string{"uid": "wmi-metrics"}, "expr": name, "instant": true}}}
		var took time.Duration
		for {
			w := call(t, private, "POST", "/api/observe/query", body, adminUser, nil)
			var res QueryResult
			_ = json.Unmarshal(w.Body.Bytes(), &res)
			if len(res.Results["A"].Frames) > 0 {
				took = time.Since(now)
				break
			}
			if time.Since(now) > 10*time.Second {
				t.Fatalf("%s: not readable after 10 s", source)
			}
			time.Sleep(20 * time.Millisecond)
		}
		t.Logf("%s: readable %v after its timestamp", source, took.Round(time.Millisecond))
		if took > 2*time.Second {
			t.Errorf("%s: %v until readable, want under 2 s", source, took)
		}
	}
	paths := map[string]bool{}
	for _, p := range m.ages.report() {
		paths[p.Path] = true
	}
	for _, p := range []string{"agent", "scrape", "otlp", "remote_write"} {
		if !paths[p] {
			t.Errorf("no age recorded for %s", p)
		}
	}
}

// TestLivePanelBatch runs a 60-panel dashboard batch the way a refreshing
// view does and reports p50 and p95; identical panels share reads.
func TestLivePanelBatch(t *testing.T) {
	m, db := testModule(t)
	seed(t, m, db)
	private, _ := mux(m)
	var panels []map[string]any
	for i := range 60 {
		expr := []string{"node_load1", "rate(node_load1[1m])", "sum by (instance) (node_load1)"}[i%3]
		panels = append(panels, map[string]any{"id": fmt.Sprint(i), "maxDataPoints": 300,
			"queries": []map[string]any{{"refId": "A", "datasource": map[string]string{"uid": "wmi-metrics"}, "expr": expr}}})
	}
	body := map[string]any{"from": "now-1h", "to": "now", "panels": panels, "refreshMs": 5000}
	var took []time.Duration
	for range 20 {
		start := time.Now()
		w := call(t, private, "POST", "/api/observe/query", body, viewerUser, onlyA)
		took = append(took, time.Since(start))
		if w.Code != 200 {
			t.Fatalf("%d %s", w.Code, w.Body)
		}
	}
	sort.Slice(took, func(i, j int) bool { return took[i] < took[j] })
	p50, p95 := took[len(took)/2], took[len(took)*95/100-1]
	st := m.cache.stats()
	t.Logf("60 panels: p50 %v, p95 %v; reads: %d hits, %d shared, %d run", p50.Round(time.Millisecond), p95.Round(time.Millisecond), st.Hits, st.Shared, st.Misses)
	if p95 > 3*time.Second {
		t.Errorf("a 60-panel refresh took %v at p95, want under 3 s", p95)
	}
	if st.Hits+st.Shared == 0 {
		t.Error("identical panels did not share a read")
	}
}

type sseEvent struct {
	name string
	data string
}

// readEvents reads a stream's events until it or the test ends.
func readEvents(t *testing.T, res *http.Response, out chan<- sseEvent) {
	defer close(out)
	sc := bufio.NewScanner(res.Body)
	sc.Buffer(make([]byte, 1<<20), 8<<20)
	var ev sseEvent
	for sc.Scan() {
		line := sc.Text()
		switch {
		case strings.HasPrefix(line, "event: "):
			ev.name = strings.TrimPrefix(line, "event: ")
		case strings.HasPrefix(line, "data: "):
			ev.data = strings.TrimPrefix(line, "data: ")
		case line == "" && ev.name != "":
			select {
			case out <- ev:
			case <-t.Context().Done():
				return
			}
			ev = sseEvent{}
		}
	}
}

func nextEvent(t *testing.T, ch <-chan sseEvent, want string, within time.Duration) sseEvent {
	t.Helper()
	deadline := time.After(within)
	for {
		select {
		case ev, ok := <-ch:
			if !ok {
				t.Fatalf("the stream closed before %s", want)
			}
			if ev.name == want {
				return ev
			}
		case <-deadline:
			t.Fatalf("no %s event in %v", want, within)
		}
	}
}

func TestPanelStreamRightsAndSession(t *testing.T) {
	m, db := testModule(t)
	seed(t, m, db)
	old := streamCheck
	streamCheck = 200 * time.Millisecond
	t.Cleanup(func() { streamCheck = old })
	var revoked, signedOut atomic.Bool
	m.SessionCheck = func(*http.Request) func(context.Context) error {
		return func(context.Context) error {
			if signedOut.Load() {
				return errors.New("Your session ended; sign in again")
			}
			return nil
		}
	}
	private, _ := mux(m)
	reach := func(kind, id string) bool { return !revoked.Load() && kind == "server" && id == envA }
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx := platform.WithUser(r.Context(), viewerUser)
		ctx = platform.WithReacher(ctx, func(*http.Request, string) platform.Reach { return reach })
		private.ServeHTTP(w, r.WithContext(ctx))
	}))
	// A test that fails leaves its stream open, and Close alone would wait
	// for it until the stream's lifetime ends.
	t.Cleanup(func() {
		srv.CloseClientConnections()
		srv.Close()
	})
	open := func() (*http.Response, chan sseEvent) {
		body := `{"from":"now-15m","to":"now","refreshMs":5000,"panels":[{"id":"p1","maxDataPoints":100,"queries":[{"refId":"A","datasource":{"uid":"wmi-metrics"},"expr":"node_load1"}]}]}`
		res, err := http.Post(srv.URL+"/api/observe/stream", "application/json", strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { res.Body.Close() })
		if res.StatusCode != 200 {
			t.Fatalf("open: %d", res.StatusCode)
		}
		ch := make(chan sseEvent, 64)
		go readEvents(t, res, ch)
		return res, ch
	}
	// fromB reads the labels only: a time in milliseconds may hold 2222 too.
	fromB := func(f model.Frame) bool {
		for _, field := range f.Fields {
			if field.Labels["instance"] == envB[:4] || field.Labels["wmi_environment"] == envB {
				return true
			}
		}
		return false
	}
	series := func(ev sseEvent) (n int, leaked bool) {
		var r StreamReplace
		var a StreamAppend
		if ev.name == "replace" {
			_ = json.Unmarshal([]byte(ev.data), &r)
			for _, f := range r.Results["A"].Frames {
				if len(f.Fields) == 0 {
					continue // no data
				}
				n++
				leaked = leaked || fromB(f)
			}
		} else {
			_ = json.Unmarshal([]byte(ev.data), &a)
			for _, f := range a.Result.Frames {
				if len(f.Fields) == 0 {
					continue // no data
				}
				n++
				leaked = leaked || fromB(f)
			}
		}
		return
	}

	res, ch := open()
	nextEvent(t, ch, "open", 30*time.Second)
	ev := nextEvent(t, ch, "replace", time.Minute)
	if n, leaked := series(ev); n != 1 || leaked {
		t.Fatalf("the viewer of server A got %d series (server B: %v): %s", n, leaked, ev.data)
	}
	// Access goes: the next run reads nothing more for this viewer. A first
	// run slower than the refresh is followed by another at once, which may
	// have read before access went: only the one after it must be empty.
	revoked.Store(true)
	ev = nextEvent(t, ch, "append", time.Minute)
	if n, _ := series(ev); n != 0 {
		ev = nextEvent(t, ch, "append", time.Minute)
	}
	if n, _ := series(ev); n != 0 {
		t.Fatalf("after access was removed the stream still sent %d series: %s", n, ev.data)
	}
	// Signing out closes the stream with a reason.
	signedOut.Store(true)
	end := nextEvent(t, ch, "end", 30*time.Second)
	if !strings.Contains(end.data, "session ended") {
		t.Fatalf("end: %s", end.data)
	}
	res.Body.Close()
	for deadline := time.Now().Add(10 * time.Second); m.streams.count() != 0; time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("a closed stream still counts")
		}
	}

	// Ranges that do not end now, and streams turned off, are refused.
	bad := `{"from":"now-2h","to":"now-1h","panels":[{"id":"p1","queries":[]}]}`
	if r, _ := http.Post(srv.URL+"/api/observe/stream", "application/json", strings.NewReader(bad)); r.StatusCode != 400 {
		t.Fatalf("fixed range: %d", r.StatusCode)
	}
	s := m.Current()
	s.Live.Streaming = false
	m.mu.Lock()
	m.settings = s
	m.mu.Unlock()
	signedOut.Store(false)
	r, _ := http.Post(srv.URL+"/api/observe/stream", "application/json", strings.NewReader(`{"from":"now-1h","to":"now","panels":[{"id":"p1","queries":[]}]}`))
	if r.StatusCode != 409 {
		t.Fatalf("streams off: %d", r.StatusCode)
	}
}
