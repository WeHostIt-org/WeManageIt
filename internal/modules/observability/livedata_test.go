package observability

import (
	"encoding/json"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"wemanageit/internal/telemetry/ingest"
	"wemanageit/internal/telemetry/model"
	"wemanageit/internal/telemetry/promql"
)

// Live data (O15): settings, the shared query cache, data age, sample
// rates and what panel streams may extend.

func TestLiveSettingsDefaultsAndValidation(t *testing.T) {
	s := DefaultSettings()
	if s.Live.DefaultIntervalSeconds != 15 || s.Live.MinRefreshSeconds != 5 || !s.Live.Streaming {
		t.Fatalf("defaults: %+v", s.Live)
	}
	if msg := validSettings(&s); msg != "" {
		t.Fatal(msg)
	}
	if s.interval() != 15 || s.minRefresh() != 5 {
		t.Fatal(s.interval(), s.minRefresh())
	}
	for _, c := range []struct {
		live LiveSettings
		ok   bool
	}{
		{LiveSettings{DefaultIntervalSeconds: 5, MinRefreshSeconds: 5}, true},
		{LiveSettings{DefaultIntervalSeconds: 300, MinRefreshSeconds: 3600}, true},
		{LiveSettings{DefaultIntervalSeconds: 4, MinRefreshSeconds: 5}, false},
		{LiveSettings{DefaultIntervalSeconds: 301, MinRefreshSeconds: 5}, false},
		{LiveSettings{DefaultIntervalSeconds: 15, MinRefreshSeconds: 1}, false},
	} {
		x := DefaultSettings()
		x.Live = c.live
		if got := validSettings(&x) == ""; got != c.ok {
			t.Errorf("%+v: valid %v, want %v", c.live, got, c.ok)
		}
	}
	// A stored value out of range falls back to the default.
	bad := Settings{Live: LiveSettings{DefaultIntervalSeconds: 2, MinRefreshSeconds: 1}}
	if bad.interval() != 15 || bad.minRefresh() != 5 {
		t.Fatal(bad.interval(), bad.minRefresh())
	}
}

func TestScrapeJobIntervalDefault(t *testing.T) {
	job := func(name string, every int) ScrapeJobInput {
		var in ScrapeJobInput
		in.Name, in.Scraper, in.IntervalS = name, "core", every
		in.Targets = []string{"web:9100"}
		return in
	}
	in := job("web", 0)
	if msg := validJob(&in, 15); msg != "" {
		t.Fatal(msg)
	}
	if in.IntervalS != 0 || in.TimeoutS != 10 {
		t.Fatalf("0 keeps the default: %+v", in)
	}
	in = job("fast", 5)
	if msg := validJob(&in, 15); msg != "" || in.TimeoutS != 5 {
		t.Fatalf("%q %+v", msg, in)
	}
	in = job("too fast", 4)
	if validJob(&in, 15) == "" {
		t.Fatal("4 s accepted")
	}
}

func TestCacheWindow(t *testing.T) {
	for _, c := range []struct {
		step, refresh, want time.Duration
	}{
		{15 * time.Second, 5 * time.Second, time.Second},       // a 5 s refresh reuses for 1 s
		{15 * time.Second, 0, 3 * time.Second},                 // not refreshing: a fifth of the step
		{time.Hour, 30 * time.Second, 6 * time.Second},         // the refresh is shorter
		{time.Hour, 0, 15 * time.Second},                       // at most 15 s
		{time.Second, time.Second, time.Second},                // at least 1 s
		{72 * time.Second, 10 * time.Minute, 14 * time.Second}, // whole seconds
	} {
		if got := cacheWindow(c.step, c.refresh); got != c.want {
			t.Errorf("step %v refresh %v: %v, want %v", c.step, c.refresh, got, c.want)
		}
	}
}

func okResult(v float64) RefResult {
	return RefResult{Status: 200, Frames: []model.Frame{{RefID: "A", Fields: []model.Field{{Name: "Value", Type: model.FieldNumber, Values: []any{v}}}}}}
}

func TestQueryCacheSharesAndExpires(t *testing.T) {
	c := newQueryCache()
	now := time.Unix(1_700_000_000, 0)
	c.now = func() time.Time { return now }
	var runs atomic.Int32
	fn := func() RefResult { runs.Add(1); return okResult(1) }
	c.do("k", 2*time.Second, false, fn)
	c.do("k", 2*time.Second, false, fn)
	if runs.Load() != 1 {
		t.Fatalf("a fresh result is reused: %d runs", runs.Load())
	}
	c.do("k", 2*time.Second, true, fn)
	if runs.Load() != 2 {
		t.Fatal("bypass reads afresh")
	}
	now = now.Add(3 * time.Second)
	c.do("k", 2*time.Second, false, fn)
	if runs.Load() != 3 {
		t.Fatal("an expired result is read again")
	}
	// Failures are not kept.
	bad := func() RefResult { runs.Add(1); return RefResult{Status: 400, Error: "x"} }
	c.do("bad", 2*time.Second, false, bad)
	c.do("bad", 2*time.Second, false, bad)
	if runs.Load() != 5 {
		t.Fatal("a failed result was cached")
	}
	st := c.stats()
	if st.Hits != 1 || st.Misses != 5 {
		t.Fatalf("%+v", st)
	}
}

func TestQueryCacheCoalescesConcurrentReads(t *testing.T) {
	c := newQueryCache()
	var runs atomic.Int32
	release := make(chan struct{})
	started := make(chan struct{}, 1)
	fn := func() RefResult {
		runs.Add(1)
		started <- struct{}{}
		<-release
		return okResult(2)
	}
	var wg sync.WaitGroup
	wg.Add(1)
	go func() { defer wg.Done(); c.do("k", time.Second, false, fn) }()
	<-started
	const followers = 20
	results := make([]RefResult, followers)
	for i := range followers {
		wg.Add(1)
		go func() { defer wg.Done(); results[i] = c.do("k", time.Second, false, fn) }()
	}
	// Let the followers reach the running read before it finishes.
	time.Sleep(50 * time.Millisecond)
	close(release)
	wg.Wait()
	if runs.Load() != 1 {
		t.Fatalf("%d reads for one question", runs.Load())
	}
	for _, r := range results {
		if r.Status != 200 || r.Frames[0].Fields[0].Values[0] != 2.0 {
			t.Fatalf("%+v", r)
		}
	}
	if st := c.stats(); st.Shared+st.Hits != followers {
		t.Fatalf("%+v", st)
	}
}

func TestQueryCacheFollowerOfFailedReadRunsItsOwn(t *testing.T) {
	c := newQueryCache()
	release := make(chan struct{})
	started := make(chan struct{})
	go c.do("k", time.Second, false, func() RefResult {
		close(started)
		<-release
		return RefResult{Status: 504, Error: "canceled"}
	})
	<-started
	done := make(chan RefResult)
	go func() { done <- c.do("k", time.Second, false, func() RefResult { return okResult(3) }) }()
	time.Sleep(20 * time.Millisecond)
	close(release)
	if r := <-done; r.Status != 200 {
		t.Fatalf("the follower took the leader's failure: %+v", r)
	}
}

func TestQueryCacheKeySeparatesViewers(t *testing.T) {
	base := cacheKeyInput{UID: "wmi-metrics", Raw: json.RawMessage(`{"refId":"A","expr":"up"}`), From: 1_000_000, To: 2_000_000,
		Scope: promql.Scope{Environments: []string{"b", "a"}}}
	same := base
	same.Scope = promql.Scope{Environments: []string{"a", "b"}}
	same.From += 400 // inside the same 1 s window
	if base.key(time.Second) != same.key(time.Second) {
		t.Fatal("equal scopes in another order, or a time inside the window, changed the key")
	}
	other := base
	other.Scope = promql.Scope{Environments: []string{"a"}}
	if base.key(time.Second) == other.key(time.Second) {
		t.Fatal("viewers who may read different servers share a result")
	}
	all := base
	all.Scope = promql.Scope{All: true}
	if base.key(time.Second) == all.key(time.Second) {
		t.Fatal("an administrator's result is shared with a scoped viewer")
	}
	viewer := base
	viewer.Viewer = "u1/admin"
	if base.key(time.Second) == viewer.key(time.Second) {
		t.Fatal("per-viewer sources share results")
	}
	later := base
	later.To += 1500
	if base.key(time.Second) == later.key(time.Second) {
		t.Fatal("a later range has the same key")
	}
}

func TestAgeTracker(t *testing.T) {
	a := newAgeTracker()
	now := time.UnixMilli(1_700_000_000_000)
	a.now = func() time.Time { return now }
	var b ingest.Batch
	for i := range 100 {
		b.Series = append(b.Series, model.Series{Samples: []model.Sample{{T: now.UnixMilli() - int64(i+1)*100}}})
	}
	a.observe("agent", b)
	a.observe("scrape:web", ingest.Batch{Series: []model.Series{{Samples: []model.Sample{{T: now.UnixMilli() - 2000}, {T: now.UnixMilli() - 500}}}}})
	a.observe("otlp", ingest.Batch{})
	r := a.report()
	if len(r) != 2 || r[0].Path != "agent" || r[1].Path != "scrape" {
		t.Fatalf("%+v", r)
	}
	if r[0].P50Seconds != 5 || r[0].P95Seconds != 9.5 || r[0].Samples != 100 {
		t.Fatalf("agent ages %+v", r[0])
	}
	if r[1].P50Seconds != 0.5 {
		t.Fatalf("the newest point counts: %+v", r[1])
	}
	if pathOf("remote_write") != "remote_write" || pathOf("selfmetrics") != "core" {
		t.Fatal("paths")
	}
}

func TestSampleRates(t *testing.T) {
	r := sampleRates(50_000)
	want := map[int]float64{5: 10_000, 10: 5_000, 15: 3_333.3, 30: 1_666.7, 60: 833.3}
	for _, x := range r {
		if x.SamplesPerSecond != want[x.IntervalSeconds] {
			t.Errorf("%d s: %v, want %v", x.IntervalSeconds, x.SamplesPerSecond, want[x.IntervalSeconds])
		}
		if x.Exceeded != (x.SamplesPerSecond > samplesPerSecondLimit) {
			t.Errorf("%d s: exceeded %v", x.IntervalSeconds, x.Exceeded)
		}
	}
}

func TestStreamable(t *testing.T) {
	to := time.UnixMilli(1_700_000_000_000)
	from := to.Add(-time.Hour)
	p := PanelQuery{ID: "1", MaxDataPoints: 720}
	for _, c := range []struct {
		raw        string
		appendable bool
	}{
		{`{"refId":"A","expr":"rate(x[5m])"}`, true},
		{`{"refId":"A","expr":"up","datasource":{"uid":"wmi-metrics"}}`, true},
		{`{"refId":"A","expr":"up","instant":true}`, false},
		{`{"refId":"A","expr":"up","format":"table"}`, false},
		{`{"refId":"A","expr":"increase(x[$__range])"}`, false},
		{`{"refId":"A","expr":"x @ end()"}`, false},
		{`{"refId":"A","expr":"{app=\"a\"}","datasource":{"uid":"wmi-logs"}}`, false},
		{`{"refId":"A","expr":"up","exemplar":true}`, false},
	} {
		st := streamable(json.RawMessage(c.raw), p, from, to)
		if st == nil || st.state.appendable != c.appendable {
			t.Errorf("%s: %+v, want appendable %v", c.raw, st, c.appendable)
		}
	}
	if streamable(json.RawMessage(`{"refId":"A","expr":"up","hide":true}`), p, from, to) != nil {
		t.Error("a hidden query is streamed")
	}
	// The grid: a step of 5 s for an hour at 720 points, the last point on
	// the grid at or before the end.
	st := streamable(json.RawMessage(`{"refId":"A","expr":"up"}`), p, from, to)
	if st.state.step != 5000 || st.state.gridStart != from.UnixMilli() || (st.state.lastGrid-st.state.gridStart)%5000 != 0 || st.state.lastGrid > to.UnixMilli() {
		t.Fatalf("%+v", st.state)
	}
	var w map[string]any
	_ = json.Unmarshal(withStep(json.RawMessage(`{"refId":"A","expr":"up","maxDataPoints":100}`), 5000), &w)
	if w["intervalMs"] != 5000.0 || w["maxDataPoints"] != nil || w["expr"] != "up" {
		t.Fatalf("%v", w)
	}
}

func TestStreamLimits(t *testing.T) {
	var c streamCounter
	var releases []func()
	for i := range streamsPerUser {
		r, ok := c.acquire("u1")
		if !ok {
			t.Fatalf("stream %d refused", i)
		}
		releases = append(releases, r)
	}
	if _, ok := c.acquire("u1"); ok {
		t.Fatal("a person opened more than the limit")
	}
	if r, ok := c.acquire("u2"); !ok {
		t.Fatal("another person was refused")
	} else {
		r()
	}
	releases[0]()
	if _, ok := c.acquire("u1"); !ok {
		t.Fatal("a closed stream still counts")
	}
	if c.count() != streamsPerUser {
		t.Fatal(c.count())
	}
	m := &Module{settings: DefaultSettings()}
	if m.streamInterval(1000) != 5*time.Second || m.streamInterval(0) != 15*time.Second || m.streamInterval(30_000) != 30*time.Second {
		t.Fatal(m.streamInterval(1000), m.streamInterval(0))
	}
}
