package cloud

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"
)

// TestReadSignal: missing, stale, out-of-range, all-zero, thin and spiking
// metrics never move a pool; only a whole window past a threshold does.
func TestReadSignal(t *testing.T) {
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	p := Pool{Metric: "cpu", OutAbove: 75, InBelow: 25, SustainMinutes: 10}
	series := func(f func(i int) float64, every, from int) []Sample {
		var out []Sample
		for i := from; i < 10; i += every {
			out = append(out, Sample{At: now.Add(-time.Duration(9-i)*time.Minute - 30*time.Second), CPU: f(i), Memory: 50})
		}
		return out
	}
	flat := func(v float64) func(int) float64 { return func(int) float64 { return v } }
	cases := []struct {
		name    string
		servers []string
		samples map[string][]Sample
		ok      bool
		dir     int
	}{
		{"no servers", nil, nil, false, 0},
		{"one server silent", []string{"a", "b"}, map[string][]Sample{"a": series(flat(90), 1, 0)}, false, 0},
		{"stale", []string{"a"}, map[string][]Sample{"a": series(flat(90), 1, 0)[:5]}, false, 0},
		{"thin", []string{"a"}, map[string][]Sample{"a": series(flat(90), 2, 0)}, false, 0},
		{"out of range", []string{"a"}, map[string][]Sample{"a": series(func(i int) float64 { return map[bool]float64{true: 140, false: 90}[i == 3] }, 1, 0)}, false, 0},
		{"all zero", []string{"a"}, map[string][]Sample{"a": series(flat(0), 1, 0)}, false, 0},
		{"spike up", []string{"a"}, map[string][]Sample{"a": series(func(i int) float64 { return map[bool]float64{true: 99, false: 50}[i == 8] }, 1, 0)}, true, 0},
		{"one minute dips", []string{"a"}, map[string][]Sample{"a": series(func(i int) float64 { return map[bool]float64{true: 60, false: 90}[i == 4] }, 1, 0)}, true, 0},
		{"dip down", []string{"a"}, map[string][]Sample{"a": series(func(i int) float64 { return map[bool]float64{true: 1, false: 40}[i == 2] }, 1, 0)}, true, 0},
		{"sustained high", []string{"a", "b"}, map[string][]Sample{"a": series(flat(90), 1, 0), "b": series(flat(80), 1, 0)}, true, 1},
		{"one server busy", []string{"a", "b"}, map[string][]Sample{"a": series(flat(100), 1, 0), "b": series(flat(20), 1, 0)}, true, 0},
		{"sustained low", []string{"a"}, map[string][]Sample{"a": series(flat(10), 1, 0)}, true, -1},
	}
	for _, tc := range cases {
		s := readSignal(p, tc.servers, tc.samples, now)
		if s.OK != tc.ok || s.Dir != tc.dir {
			t.Errorf("%s: %+v", tc.name, s)
		}
	}
	// Memory is read the same way; a missing memory total (-1) is out of
	// range.
	p.Metric = "memory"
	bad := series(flat(90), 1, 0)
	bad[4].Memory = -1
	if s := readSignal(p, []string{"a"}, map[string][]Sample{"a": bad}, now); s.OK {
		t.Fatal("a missing memory total was trusted")
	}
}

// scaler is the changes fixture with host metrics the test sets.
type scaler struct {
	*changes
	smu     sync.Mutex
	samples map[string][]Sample
}

func newScaler(t *testing.T, approve bool) *scaler {
	s := &scaler{changes: newChanges(t, approve), samples: map[string][]Sample{}}
	s.m.Samples = func(_ context.Context, servers []string, since time.Time) (map[string][]Sample, error) {
		s.smu.Lock()
		defer s.smu.Unlock()
		out := map[string][]Sample{}
		for _, id := range servers {
			for _, x := range s.samples[id] {
				if !x.At.Before(since) {
					out[id] = append(out[id], x)
				}
			}
		}
		return out, nil
	}
	return s
}

// load gives every enrolled Server of the pool a sample a minute at v for
// the last 15 minutes.
func (s *scaler) load(p Pool, v float64) {
	s.t.Helper()
	rows, err := s.m.DB.Query(s.ctx, `SELECT environment_id::text FROM cloud_servers WHERE pool_id::text=$1 AND environment_id IS NOT NULL`, p.ID)
	if err != nil {
		s.t.Fatal(err)
	}
	defer rows.Close()
	s.smu.Lock()
	defer s.smu.Unlock()
	for rows.Next() {
		var id string
		_ = rows.Scan(&id)
		s.samples[id] = nil
		for i := 0; i < 15; i++ {
			s.samples[id] = append(s.samples[id], Sample{At: s.m.now().Add(-time.Duration(i)*time.Minute - 10*time.Second), CPU: v, Memory: v})
		}
	}
}

// tick is one round a minute later: the changes asked for, then the
// autoscaler.
func (s *scaler) tick() {
	s.advance(time.Minute)
	s.m.execute(s.ctx)
	s.m.autoscale(s.ctx)
}

// enrolAll enrols every booting server of the pool and links it.
func (s *scaler) enrolAll(p Pool) {
	s.t.Helper()
	rows, _ := s.m.DB.Query(s.ctx, `SELECT id::text,name FROM cloud_servers WHERE pool_id::text=$1 AND state='booting'`, p.ID)
	var list []Server
	for rows.Next() {
		var x Server
		_ = rows.Scan(&x.ID, &x.Name)
		list = append(list, x)
	}
	rows.Close()
	for _, x := range list {
		s.enrol(x)
	}
	s.sync(s.conn.ID)
}

func (s *scaler) poolNow(id string) Pool {
	s.t.Helper()
	p, err := s.m.pool(s.ctx, s.m.DB, id)
	if err != nil {
		s.t.Fatal(err)
	}
	return p
}

func (s *scaler) setMode(p Pool, mode string) Pool {
	s.t.Helper()
	p = s.poolNow(p.ID)
	in := poolToInputGo(p)
	in.Mode = mode
	code, body := s.call("admin", "PUT", "/api/cloud/pools/"+p.ID, in)
	s.decode(code, 200, body, &p)
	return p
}

func poolToInputGo(p Pool) PoolInput {
	return PoolInput{Name: p.Name, Connection: p.ProviderID, Type: p.Type, Location: p.Location, Image: p.Image, MinSize: p.MinSize, MaxSize: p.MaxSize,
		Mode: p.Mode, Metric: p.Metric, OutAbove: p.OutAbove, InBelow: p.InBelow, SustainMinutes: p.SustainMinutes, CooldownOutMinutes: p.CooldownOutMinutes,
		CooldownInMinutes: p.CooldownInMinutes, MaxStep: p.MaxStep, ScaleIn: p.ScaleIn, DrainMinutes: p.DrainMinutes, Version: p.Version}
}

func (s *scaler) creates() int { return s.fake.callCount("POST /hetzner/v1/servers") }

func (s *scaler) events(p Pool, action string) int {
	var n int
	_ = s.m.DB.QueryRow(s.ctx, `SELECT count(*) FROM cloud_scale_events WHERE pool_id::text=$1 AND action=$2`, p.ID, action).Scan(&n)
	return n
}

// grown makes an Act pool with one enrolled server.
func (s *scaler) grown(max int) Pool {
	s.t.Helper()
	in := s.poolInput("game", max)
	in.MinSize, in.Mode = 1, "act"
	p := s.addPool(in)
	s.tick()
	s.tick()
	s.enrolAll(p)
	if got := s.poolNow(p.ID); got.Enrolled != 1 || s.creates() != 1 {
		s.t.Fatalf("not grown to its least: %+v creates %d", got, s.creates())
	}
	// Growing to the least servers is a scale-out: its cooldown runs.
	s.advance(time.Duration(in.CooldownOutMinutes) * time.Minute)
	return s.poolNow(p.ID)
}

// TestAutoscaleOut: a pool below its least servers grows to it; then only
// a sustained signal from fresh samples adds servers, at most its step, at
// most to its maximum, with the cooldown between. Every change goes
// through the executor once, and its servers are the pool's by record.
func TestAutoscaleOut(t *testing.T) {
	s := newScaler(t, false)
	p := s.grown(2)
	var o Operation
	_ = s.m.DB.QueryRow(s.ctx, `SELECT id::text FROM cloud_operations WHERE pool_id=$1`, p.ID).Scan(&o.ID)
	if got := s.op(o.ID); got.Origin != "autoscale" || got.PoolID != p.ID || got.State != "done" {
		t.Fatalf("the pool's create: %+v", got)
	}
	// Each automatic change is asked of the change calendar as automatic.
	if len(s.gated) == 0 || !s.gated[len(s.gated)-1] {
		t.Fatal("the change calendar was not asked as automatic:", s.gated)
	}
	// No metrics yet: nothing.
	s.tick()
	if s.creates() != 1 || !strings.Contains(s.poolNow(p.ID).Decision, "samples") {
		t.Fatal("scaled without metrics:", s.poolNow(p.ID).Decision)
	}
	s.load(p, 90)
	s.tick()
	if got := s.poolNow(p.ID); got.Size != 2 || !strings.Contains(got.Decision, "add 1") {
		t.Fatalf("did not scale out on a sustained signal: %+v", got)
	}
	s.tick()
	s.enrolAll(p)
	s.load(p, 95)
	s.tick()
	if got := s.poolNow(p.ID); got.Size != 2 || !strings.Contains(got.Decision, "most servers") || s.creates() != 2 {
		t.Fatalf("passed its maximum: %+v creates %d", got, s.creates())
	}
	var maxAlert bool
	for _, e := range s.raised {
		maxAlert = maxAlert || strings.HasPrefix(e.Key, "cloud-pool-max:")
	}
	if !maxAlert {
		t.Fatal("hitting the maximum raised no alert")
	}
	// The servers are named after the pool and carry its tag, but their
	// pool is WeManageIt's record.
	var names []string
	rows, _ := s.m.DB.Query(s.ctx, `SELECT name FROM cloud_servers WHERE pool_id::text=$1`, p.ID)
	for rows.Next() {
		var n string
		_ = rows.Scan(&n)
		names = append(names, n)
	}
	rows.Close()
	if len(names) != 2 || !strings.HasPrefix(names[0], "game-") {
		t.Fatal("names:", names)
	}
}

// TestAutoscaleCooldown: after a scale-out the pool waits its cooldown,
// however high the signal.
func TestAutoscaleCooldown(t *testing.T) {
	s := newScaler(t, false)
	conn, _ := s.m.connection(s.ctx, s.conn.ID)
	cin := ConnectionInput{Name: conn.Name, Sync: true, Actions: true, Destroy: true, MaxServers: 10, MaxVCPUs: 4, MaxMemoryGB: 8, MaxMonthly: "100", Revision: conn.Revision}
	code, body := s.call("admin", "PUT", "/api/cloud/providers/"+s.conn.ID, cin)
	s.decode(code, 200, body, nil)
	p := s.grown(5)
	s.load(p, 90)
	s.tick()
	s.tick()
	s.enrolAll(p)
	s.load(p, 90)
	s.tick()
	if got := s.poolNow(p.ID); got.Size != 2 || !strings.Contains(got.Decision, "after the last scale-out") {
		t.Fatalf("no cooldown: %+v", got)
	}
	s.advance(15 * time.Minute)
	s.load(p, 90)
	s.tick()
	if got := s.poolNow(p.ID); got.Size != 3 {
		t.Fatalf("did not scale after the cooldown: %+v", got)
	}
}

// TestAutoscaleQuietDecisions: deciding not to act is recorded once per
// reason, not every minute.
func TestAutoscaleQuietDecisions(t *testing.T) {
	s := newScaler(t, false)
	p := s.grown(2)
	before := s.events(p, "none")
	for i := 0; i < 5; i++ {
		s.tick()
	}
	if n := s.events(p, "none"); n != before+1 {
		t.Fatal("decisions not to act recorded:", n-before)
	}
}

// TestAutoscaleSimulate: Simulate records what it would do and asks for
// nothing.
func TestAutoscaleSimulate(t *testing.T) {
	s := newScaler(t, false)
	in := s.poolInput("sim", 2)
	in.MinSize, in.Mode = 1, "simulate"
	p := s.addPool(in)
	s.tick()
	s.tick()
	var ops int
	_ = s.m.DB.QueryRow(s.ctx, `SELECT count(*) FROM cloud_operations`).Scan(&ops)
	if ops != 0 || s.creates() != 0 || s.events(p, "out") != 1 || !strings.HasPrefix(s.poolNow(p.ID).Decision, "Would add 1") {
		t.Fatalf("simulate asked for something: ops %d, %+v", ops, s.poolNow(p.ID))
	}
}

// TestAutoscalePropose: Propose sends each change to Approvals; nothing
// runs until it is approved.
func TestAutoscalePropose(t *testing.T) {
	s := newScaler(t, false)
	in := s.poolInput("ask", 2)
	in.MinSize, in.Mode = 1, "propose"
	p := s.addPool(in)
	s.tick()
	s.tick()
	var o Operation
	_ = s.m.DB.QueryRow(s.ctx, `SELECT id::text FROM cloud_operations WHERE pool_id=$1`, p.ID).Scan(&o.ID)
	o = s.op(o.ID)
	if o.State != "approval" || s.creates() != 0 || len(s.approvals) != 1 || s.approvals[0].StartedBy.Username != "autoscaler" {
		t.Fatalf("propose: %+v %d", o, len(s.approvals))
	}
	s.tick()
	if s.creates() != 0 || s.poolNow(p.ID).Size != 1 {
		t.Fatal("a proposal ran, or was asked twice, before approval")
	}
	s.approve(o, "approved")
	s.tick()
	if s.creates() != 1 || s.op(o.ID).State != "done" {
		t.Fatal("an approved proposal did not run")
	}
}

// TestAutoscaleActAsksWhenSettingsAsk: when Settings ask for an approval of
// every create, Act's creates wait in Approvals too.
func TestAutoscaleActAsksWhenSettingsAsk(t *testing.T) {
	s := newScaler(t, true)
	in := s.poolInput("game", 2)
	in.MinSize, in.Mode = 1, "act"
	p := s.addPool(in)
	s.tick()
	s.tick()
	var state string
	_ = s.m.DB.QueryRow(s.ctx, `SELECT state FROM cloud_operations WHERE pool_id=$1`, p.ID).Scan(&state)
	if state != "approval" || s.creates() != 0 {
		t.Fatal("Act passed the approval Settings ask for:", state, s.creates())
	}
}

// TestAutoscaleGuards: the kill switch and the change calendar stop the
// autoscaler before it asks for anything, and a freeze that begins after
// it asked stops the create when it runs.
func TestAutoscaleGuards(t *testing.T) {
	s := newScaler(t, false)
	st, _, _ := s.m.settings(s.ctx)
	st.Paused = true
	code, body := s.call("admin", "PUT", "/api/cloud/settings", st)
	s.decode(code, 200, body, &st)
	in := s.poolInput("game", 2)
	in.MinSize, in.Mode = 1, "act"
	p := s.addPool(in)
	s.tick()
	if got := s.poolNow(p.ID); got.Size != 0 || !strings.Contains(got.Decision, "kill switch") {
		t.Fatalf("acted with the kill switch on: %+v", got)
	}
	st.Paused = false
	code, body = s.call("admin", "PUT", "/api/cloud/settings", st)
	s.decode(code, 200, body, nil)
	s.gate = errors.New("A change freeze is on")
	s.tick()
	if got := s.poolNow(p.ID); got.Size != 0 || !strings.Contains(got.Decision, "calendar") {
		t.Fatalf("acted in a freeze: %+v", got)
	}
	s.gate = nil
	s.advance(time.Minute)
	s.m.autoscale(s.ctx)
	if s.poolNow(p.ID).Size != 1 {
		t.Fatal("did not ask once the freeze ended")
	}
	s.gate = errors.New("A change freeze is on")
	s.advance(time.Minute)
	s.m.execute(s.ctx)
	if s.creates() != 0 {
		t.Fatal("a create ran in a freeze that began after it was asked")
	}
}

// TestAutoscaleStops: repeated provider errors back off and then stop the
// pool; an unknown outcome or an unknown price stops it at once; each
// alerts, and only an administrator resumes it, with a recent sign-in.
// Nothing is ever destroyed for it.
func TestAutoscaleStops(t *testing.T) {
	s := newScaler(t, false)
	s.fake.createMode = "refuse"
	in := s.poolInput("game", 2)
	in.MinSize, in.Mode = 1, "act"
	p := s.addPool(in)
	for i := 0; i < 3; i++ {
		s.tick()
		s.tick()
		if got := s.poolNow(p.ID); i < 2 && (got.Errors != i+1 || got.BackoffUntil == nil) {
			t.Fatalf("after error %d: %+v", i+1, got)
		}
		s.advance(time.Duration(5<<i) * time.Minute)
	}
	got := s.poolNow(p.ID)
	if got.State != "stopped" || !strings.Contains(got.StopReason, "in a row") || s.creates() != 3 {
		t.Fatalf("not stopped after three errors: %+v creates %d", got, s.creates())
	}
	for i := 0; i < 3; i++ {
		s.tick()
	}
	if s.creates() != 3 {
		t.Fatal("a stopped pool asked again")
	}
	if code, _ := s.call("user", "POST", "/api/cloud/pools/"+p.ID+"/resume", nil); code != 403 {
		t.Fatal("a person who is not an administrator resumed a pool")
	}
	s.stepUp = false
	if code, _ := s.call("admin", "POST", "/api/cloud/pools/"+p.ID+"/resume", nil); code != 403 {
		t.Fatal("a pool was resumed without a recent sign-in")
	}
	s.stepUp = true
	code, body := s.call("admin", "POST", "/api/cloud/pools/"+p.ID+"/resume", nil)
	s.decode(code, 200, body, nil)

	// Unknown outcome: the answer never comes and nothing is found.
	s.fake.createMode = "fail"
	s.tick()
	s.tick()
	s.advance(16 * time.Minute)
	s.m.execute(s.ctx)
	s.tick()
	got = s.poolNow(p.ID)
	if got.State != "stopped" || !strings.Contains(got.StopReason, "unknown outcome") {
		t.Fatalf("not stopped on an unknown outcome: %+v", got)
	}
	if last := s.raised[len(s.raised)-1]; last.Level != "critical" {
		t.Fatal("the unknown outcome did not raise a critical alert:", last)
	}
	if s.fake.callCount("DELETE ") != 0 {
		t.Fatal("something was destroyed")
	}
	// The lost server keeps counting against the rails.
	if n, _, _ := usage(s.ctx, s.m.DB, s.conn.ID, ""); n != 1 {
		t.Fatal("the lost server does not count:", n)
	}
}

// TestAutoscaleUnknownPrice: a price that is unknown or older than a day
// stops the pool before anything is asked.
func TestAutoscaleUnknownPrice(t *testing.T) {
	s := newScaler(t, false)
	in := s.poolInput("game", 2)
	in.MinSize, in.Mode = 1, "act"
	p := s.addPool(in)
	s.advance(25 * time.Hour)
	s.m.autoscale(s.ctx)
	got := s.poolNow(p.ID)
	if got.State != "stopped" || !strings.Contains(got.StopReason, "price") || got.Size != 0 {
		t.Fatalf("acted on a stale price: %+v", got)
	}
}

// TestAutoscaleLyingProvider: a provider that says it created servers that
// then never appear cannot make the autoscaler create without end: the
// anomaly brake stops the pool, well inside the hourly create cap.
func TestAutoscaleLyingProvider(t *testing.T) {
	s := newScaler(t, false)
	conn, _ := s.m.connection(s.ctx, s.conn.ID)
	cin := ConnectionInput{Name: conn.Name, Sync: true, Actions: true, Destroy: true, MaxServers: 20, MaxVCPUs: 4, MaxMemoryGB: 8, MaxMonthly: "100", Revision: conn.Revision}
	code, body := s.call("admin", "PUT", "/api/cloud/providers/"+s.conn.ID, cin)
	s.decode(code, 200, body, nil)
	in := s.poolInput("game", 2)
	in.MinSize, in.MaxStep, in.Mode = 2, 2, "act"
	p := s.addPool(in)
	for i := 0; i < 30; i++ {
		s.tick()
		// Whatever was created is gone at the next read.
		s.fake.mu.Lock()
		for id := range s.fake.servers[Hetzner] {
			delete(s.fake.servers[Hetzner], id)
		}
		s.fake.mu.Unlock()
		s.sync(s.conn.ID)
	}
	got := s.poolNow(p.ID)
	if got.State != "stopped" || s.creates() > anomalyChanges || s.creates() < 2 {
		t.Fatalf("a lying provider looped creates: %d, %+v", s.creates(), got)
	}
}

// TestAutoscaleOnceAcrossLeaders: two Cores evaluating at once (a leader
// handover), or a restart after the decision was recorded, never ask
// twice.
func TestAutoscaleOnceAcrossLeaders(t *testing.T) {
	s := newScaler(t, false)
	in := s.poolInput("game", 2)
	in.MinSize, in.MaxStep, in.Mode = 2, 2, "act"
	p := s.addPool(in)
	s.advance(time.Minute)
	m2, err := New(s.ctx, s.m.DB, s.m.Vault)
	if err != nil {
		t.Fatal(err)
	}
	m2.Client, m2.Now, m2.Install, m2.RevokeKey, m2.ChangeGate, m2.Samples, m2.Raise = s.m.Client, s.m.Now, s.m.Install, s.m.RevokeKey, s.m.ChangeGate, s.m.Samples, s.m.Raise
	var wg sync.WaitGroup
	for _, m := range []*Module{s.m, m2} {
		wg.Add(1)
		go func(m *Module) { defer wg.Done(); m.autoscale(s.ctx) }(m)
	}
	wg.Wait()
	var ops int
	_ = s.m.DB.QueryRow(s.ctx, `SELECT count(*) FROM cloud_operations WHERE pool_id=$1`, p.ID).Scan(&ops)
	if ops != 2 {
		t.Fatal("operations asked by two Cores:", ops)
	}
	// A restart: a new Core runs the round again.
	m3, _ := New(s.ctx, s.m.DB, s.m.Vault)
	m3.Client, m3.Now, m3.Install, m3.RevokeKey, m3.ChangeGate, m3.Samples, m3.Raise = s.m.Client, s.m.Now, s.m.Install, s.m.RevokeKey, s.m.ChangeGate, s.m.Samples, s.m.Raise
	s.advance(time.Minute)
	m3.autoscale(s.ctx)
	m3.execute(s.ctx)
	m3.execute(s.ctx)
	_ = s.m.DB.QueryRow(s.ctx, `SELECT count(*) FROM cloud_operations WHERE pool_id=$1`, p.ID).Scan(&ops)
	if ops != 2 || s.creates() != 2 {
		t.Fatal("asked again after a restart:", ops, s.creates())
	}
}

// TestCreateCap: at most createCap creates are sent per connection in an
// hour, counted when sent.
func TestCreateCap(t *testing.T) {
	c := newChanges(t, false)
	s := c.managed("cap-1")
	for i := 0; i < createCap; i++ {
		_, _ = c.m.DB.Exec(c.ctx, `INSERT INTO cloud_operations(id,provider_id,server_id,kind,state,created_at,sent_at) VALUES(gen_random_uuid(),$1,$2,'create','failed',$3,$4)`,
			c.conn.ID, s.ID, c.now.Add(-2*time.Hour), c.now.Add(-10*time.Minute))
	}
	_, o := c.create("cap-2", "cx22")
	c.m.execute(c.ctx)
	if got := c.op(o.ID); got.State != "failed" || !strings.Contains(got.Message, "in an hour") || c.fake.callCount("POST ") != 1 {
		t.Fatalf("the create cap was passed: %+v", got)
	}
}

// Observe gets each pool's size, target, maximum and cost.
func TestPoolMetrics(t *testing.T) {
	s := newScaler(t, false)
	p := s.poolNow(s.grown(3).ID)
	got := map[string]float64{}
	for _, x := range s.m.ObserveSamples(s.ctx) {
		if len(x.Labels) < 6 || x.Labels[1] != p.Name || x.Labels[3] != p.Connection || x.Labels[5] != "act" {
			t.Fatalf("labels %v", x.Labels)
		}
		got[x.Name] = x.Value
	}
	if len(got) != 4 || got["wmi_pool_size"] != 1 || got["wmi_pool_target"] != float64(p.Target) || got["wmi_pool_max"] != 3 || got["wmi_pool_cost_per_hour"] <= 0 {
		t.Fatalf("metrics %v", got)
	}
}
