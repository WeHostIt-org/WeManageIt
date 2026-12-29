package databases

import (
	"context"
	"errors"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"wemanageit/internal/platform/valkey"
	"wemanageit/internal/platform/valkey/valkeytest"
)

func at(s int) time.Time { return time.Unix(1_800_000_000+int64(s), 0) }

func TestRatesFromCountersShowGapsOnReset(t *testing.T) {
	first := &Sample{At: at(0), OK: true, UptimeSeconds: 100, counters: map[string]float64{"xact_commit": 1000, "blks_hit": 90, "blks_read": 10}}
	first.Rates = rates(nil, first)
	if first.Rates["xact_commit"] != nil {
		t.Fatal("the first sample has no rate")
	}
	second := &Sample{At: at(5), OK: true, UptimeSeconds: 105, counters: map[string]float64{"xact_commit": 1050, "blks_hit": 180, "blks_read": 20}}
	second.Rates = rates(first, second)
	pgDerived(second)
	if r := second.Rates["xact_commit"]; r == nil || *r != 10 {
		t.Fatalf("commit rate %v", r)
	}
	if r := second.Rates["cache_hit_ratio"]; r == nil || *r != 0.9 {
		t.Fatalf("hit ratio %v", r)
	}
	// One counter going back is a gap for that counter only.
	third := &Sample{At: at(10), OK: true, UptimeSeconds: 110, counters: map[string]float64{"xact_commit": 5, "blks_hit": 200, "blks_read": 20}}
	third.Rates = rates(second, third)
	if third.Rates["xact_commit"] != nil || third.Rates["blks_hit"] == nil {
		t.Fatalf("partial reset %v", third.Rates)
	}
	// A restart (uptime went down) is a gap for every counter, even ones
	// that happen to be higher.
	restarted := &Sample{At: at(15), OK: true, UptimeSeconds: 3, counters: map[string]float64{"xact_commit": 9999, "blks_hit": 9999, "blks_read": 20}}
	restarted.Rates = rates(third, restarted)
	for k, v := range restarted.Rates {
		if v != nil {
			t.Fatalf("%s after a restart: %v", k, *v)
		}
	}
	// No rates against a failed sample.
	if r := rates(&Sample{At: at(0)}, second); r["xact_commit"] != nil {
		t.Fatal("rate against a failed sample")
	}
}

func TestDiscoveryClassifiesImagesAndPorts(t *testing.T) {
	for image, want := range map[string]string{
		"postgres:18": "postgres", "docker.io/library/postgres:18-alpine": "postgres", "postgis/postgis:17-3.5": "postgres",
		"timescale/timescaledb-ha:pg17": "postgres", "pgvector/pgvector:pg17": "postgres", "ghcr.io/example/postgres@sha256:abc": "postgres",
		"valkey/valkey:9": "valkey", "redis:7.4": "redis", "bitnami/redis:7": "redis", "registry.local:5000/redis": "redis",
		"prometheuscommunity/postgres-exporter": "", "oliver006/redis_exporter": "", "redis/redisinsight": "", "dpage/pgadmin4": "",
		"edoburu/pgbouncer": "", "nginx:1": "", "bitnami/redis-sentinel": "",
	} {
		if got := engineOf(image); got != want {
			t.Errorf("%s: %q, want %q", image, got, want)
		}
	}
	published := map[string]any{"Image": "postgres:18", "Names": []any{"/app-db-1"}, "Labels": map[string]any{"com.docker.compose.project": "app"},
		"Ports": []any{map[string]any{"PrivatePort": 5432.0, "PublicPort": 15432.0, "Type": "tcp"}}}
	f, ok := classify(published)
	if !ok || f.Container != "app-db-1" || f.Project != "app" || f.Host != "127.0.0.1" || f.Port != 15432 || !f.ThroughAgent {
		t.Fatalf("published %+v", f)
	}
	private := map[string]any{"Image": "valkey/valkey:9", "Names": []any{"/cache"}, "Ports": []any{map[string]any{"PrivatePort": 6379.0, "Type": "tcp"}},
		"NetworkSettings": map[string]any{"Networks": map[string]any{"app": map[string]any{"IPAddress": "172.18.0.4"}}}}
	if f, ok = classify(private); !ok || f.Host != "172.18.0.4" || f.Port != 6379 || f.ThroughAgent {
		t.Fatalf("private %+v", f)
	}
	// A Postgres image serving another port is something else.
	if _, ok = classify(map[string]any{"Image": "postgres", "Names": []any{"/x"}, "Ports": []any{map[string]any{"PrivatePort": 8080.0}}}); ok {
		t.Fatal("a container without the default port was taken")
	}
}

func TestValkeySampleUsesOnlyMonitoringCommands(t *testing.T) {
	srv := valkeytest.Start(t, "monitor-secret-0123456789")
	r := &valkeyReader{client: valkey.New(valkey.Options{Address: srv.Addr, Password: srv.Password, Name: monitorClientName}), engine: "redis"}
	defer r.close()
	s, err := r.read(context.Background(), readOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if s.Engine != "valkey" || s.Version != "9.1.3" || s.UptimeSeconds != 42 || s.Gauges["used_memory"] != 1048576 || s.Gauges["maxmemory"] != 268435456 ||
		s.Info["maxmemory_policy"] != "noeviction" || s.Gauges["connected_clients"] != 1 {
		t.Fatalf("%+v", s)
	}
	for cmd := range srv.Commands {
		if cmd != "AUTH" && cmd != "CLIENT" && cmd != "INFO" {
			t.Errorf("sent %s", cmd)
		}
	}
	info := valkey.Info("# Keyspace\r\ndb0:keys=10,expires=4,avg_ttl=0\r\ndb2:keys=5,expires=1\r\nkeyspace_hits:30\r\nkeyspace_misses:10\r\nredis_version:7.4.1\r\n")
	s = valkeySample("redis", info)
	if s.Engine != "redis" || s.Gauges["keys"] != 15 || s.Gauges["keys_with_expiry"] != 5 || s.counters["keyspace_hits"] != 30 {
		t.Fatalf("%+v", s)
	}
}

// fakeReader counts readings and can be slow or fail.
type fakeReader struct {
	reads  atomic.Int32
	delay  atomic.Int64
	fail   atomic.Bool
	closed atomic.Int32
}

func (f *fakeReader) read(ctx context.Context, o readOptions) (*Sample, error) {
	n := f.reads.Add(1)
	time.Sleep(time.Duration(f.delay.Load()))
	if f.fail.Load() {
		return nil, errors.New("connection refused for postgres://monitor:hunter2@db.example:5432")
	}
	s := &Sample{Engine: "postgres", UptimeSeconds: 100 + int64(n), Gauges: map[string]float64{}, counters: map[string]float64{"xact_commit": float64(n) * 10}}
	if o.Detail {
		s.Postgres = &PostgresDetail{}
	}
	return s, nil
}
func (f *fakeReader) close() { f.closed.Add(1) }

func testHub(f *fakeReader) *hub {
	h := newHub(&Module{MaxFast: 1})
	h.m.hub = h
	h.opener = func(context.Context, string) (reader, target, error) { return f, target{engine: "postgres"}, nil }
	return h
}

func TestSamplerIsSharedAndSkipsInsteadOfQueueing(t *testing.T) {
	f := &fakeReader{}
	h := testHub(f)
	w1, _, stop1, err := h.watch("a", 50*time.Millisecond)
	if err != nil {
		t.Fatal(err)
	}
	w2, _, stop2, err := h.watch("a", time.Second)
	if err != nil {
		t.Fatal(err)
	}
	// Another instance would be a second fast sampler, over the cap.
	if _, _, _, err := h.watch("b", time.Second); !errors.Is(err, ErrBusy) {
		t.Fatalf("cap: %v", err)
	}
	var got []Sample
	for len(got) < 3 {
		select {
		case s := <-w1.ch:
			got = append(got, s)
		case <-time.After(3 * time.Second):
			t.Fatal("no samples")
		}
	}
	// Both viewers share one reader at the shortest interval.
	select {
	case <-w2.ch:
	case <-time.After(time.Second):
		t.Fatal("the second viewer got nothing")
	}
	if got[0].Rates["xact_commit"] != nil || got[2].Rates["xact_commit"] == nil || !got[2].OK {
		t.Fatalf("rates %+v", got)
	}
	// A slow reading skips the samples it overlaps.
	f.delay.Store(int64(130 * time.Millisecond))
	var skipped int
	for deadline := time.Now().Add(3 * time.Second); skipped == 0 && time.Now().Before(deadline); {
		select {
		case s := <-w1.ch:
			skipped = s.Skipped
		case <-time.After(time.Second):
		}
	}
	if skipped == 0 {
		t.Fatal("no sample was skipped")
	}
	f.delay.Store(0)
	stop1()
	stop2()
	// With nobody watching and no background interval, the sampler stops
	// after the grace period.
	h.mu.Lock()
	s := h.samplers["a"]
	h.mu.Unlock()
	s.mu.Lock()
	s.lastLeft = time.Now().Add(-fastGrace - time.Second)
	s.mu.Unlock()
	s.poke()
	for deadline := time.Now().Add(3 * time.Second); ; {
		h.mu.Lock()
		_, alive := h.samplers["a"]
		h.mu.Unlock()
		if !alive {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the sampler kept running")
		}
		time.Sleep(10 * time.Millisecond)
	}
	if f.closed.Load() == 0 {
		t.Fatal("the reader was not closed")
	}
}

// TestViewerWithoutDetailIsReadAtOnce: after the last viewer leaves, the
// sampler keeps its interval for a while, without live detail. A viewer who
// joins then is read for at once, not at the next tick of that schedule.
func TestViewerWithoutDetailIsReadAtOnce(t *testing.T) {
	f := &fakeReader{}
	h := testHub(f)
	const iv = 3 * time.Second
	w, _, stop, err := h.watch("a", iv)
	if err != nil {
		t.Fatal(err)
	}
	select {
	case s := <-w.ch:
		if !s.hasDetail() {
			t.Fatalf("a watched reading has no detail: %+v", s)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("no sample")
	}
	stop()
	// The next reading, nobody watching, has no detail.
	published := func() int {
		h.mu.Lock()
		s := h.samplers["a"]
		h.mu.Unlock()
		s.mu.Lock()
		defer s.mu.Unlock()
		return len(s.history)
	}
	for deadline := time.Now().Add(2 * iv); published() < 2; time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("no reading in the grace period")
		}
	}
	w, history, stop, err := h.watch("a", iv)
	if err != nil {
		t.Fatal(err)
	}
	defer stop()
	if n := len(history); n == 0 || history[n-1].Postgres != nil {
		t.Fatalf("history %+v", history)
	}
	// Well before the next tick (iv after the grace reading).
	select {
	case s := <-w.ch:
		if s.Postgres == nil {
			t.Fatalf("no detail: %+v", s)
		}
	case <-time.After(iv / 2):
		t.Fatal("the new viewer waited for the next tick")
	}
}

func TestFailedSampleIsMarkedAndScrubbed(t *testing.T) {
	f := &fakeReader{}
	f.fail.Store(true)
	h := testHub(f)
	w, _, stop, err := h.watch("a", 20*time.Millisecond)
	if err != nil {
		t.Fatal(err)
	}
	defer stop()
	select {
	case s := <-w.ch:
		if s.OK || s.Error == "" || strings.Contains(s.Error, "hunter2") || len(s.Gauges) > 0 {
			t.Fatalf("%+v", s)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("no sample")
	}
}

func TestBackgroundIntervalKeepsSampling(t *testing.T) {
	f := &fakeReader{}
	h := testHub(f)
	h.setBackground(map[string]time.Duration{"a": 30 * time.Millisecond})
	deadline := time.Now().Add(2 * time.Second)
	for f.reads.Load() < 3 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if f.reads.Load() < 3 {
		t.Fatal("no background samples")
	}
	h.setBackground(map[string]time.Duration{})
	for deadline = time.Now().Add(2 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		h.mu.Lock()
		_, alive := h.samplers["a"]
		h.mu.Unlock()
		if !alive {
			return
		}
	}
	t.Fatal("background sampling did not stop")
}

func TestSetupNeverAsksForSuperuser(t *testing.T) {
	m := &Module{}
	s := m.setup(context.Background(), Instance{Engine: "postgres", Source: "manual"})
	if len(s.Commands) != 2 || s.Commands[1] != "GRANT pg_monitor TO wmi_monitor;" || strings.Contains(strings.ToUpper(strings.Join(s.Commands, " ")), "SUPERUSER") {
		t.Fatalf("%+v", s)
	}
	s = m.setup(context.Background(), Instance{Engine: "valkey", Source: "discovered"})
	if len(s.Commands) != 1 || !strings.Contains(s.Commands[0], "-@all") || strings.Contains(s.Commands[0], "+config") {
		t.Fatalf("%+v", s)
	}
	if quoteIdent("WeManageIt") != `"WeManageIt"` || quoteIdent("wmi") != "wmi" {
		t.Fatal("quoting")
	}
}

// A database container's traffic comes from the container metrics, is read
// at most every 15 seconds, and says why when it is not available.
func TestTrafficComesFromContainerMetrics(t *testing.T) {
	calls, ok := 0, true
	m := &Module{Traffic: func(_ context.Context, env, container string) (float64, float64, bool, error) {
		calls++
		if env != "env-1" || container != "orders-db" {
			t.Fatalf("asked for %q on %q", container, env)
		}
		return 2048, 512, ok, nil
	}}
	s := &sampler{h: newHub(m), id: "a", tgt: target{environmentID: "env-1", container: "orders-db"}}
	now := time.Now()
	got := s.trafficNow(context.Background(), now)
	if got.Problem != "" || got.InBytesPerSecond == nil || *got.InBytesPerSecond != 2048 || *got.OutBytesPerSecond != 512 {
		t.Fatalf("traffic %+v", got)
	}
	s.trafficNow(context.Background(), now.Add(trafficEvery-time.Second))
	if calls != 1 {
		t.Fatalf("%d reads within %s", calls, trafficEvery)
	}
	ok = false
	if got = s.trafficNow(context.Background(), now.Add(trafficEvery)); calls != 2 || got.InBytesPerSecond != nil || got.Problem == "" {
		t.Fatalf("without metrics: %+v after %d reads", got, calls)
	}
	s.tgt, s.traffic = target{}, nil
	if got = s.trafficNow(context.Background(), now); calls != 2 || got.Problem == "" {
		t.Fatalf("not a container: %+v", got)
	}
}
