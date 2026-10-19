package agent

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/json"
	"errors"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"wemanageit/internal/agentprotocol"
	"wemanageit/internal/modules/alerts"
)

// testIdentity makes an agent identity: a key and a certificate naming id.
func testIdentity(t *testing.T, id string) agentprotocol.Identity {
	t.Helper()
	pub, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: id}, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(24 * time.Hour)}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, pub, key)
	if err != nil {
		t.Fatal(err)
	}
	return agentprotocol.Identity{ID: id, Certificate: base64.StdEncoding.EncodeToString(der), PrivateKey: base64.StdEncoding.EncodeToString(key)}
}

func testUptimeClient(t *testing.T) *Client {
	dir := t.TempDir()
	return &Client{config: Config{Core: "https://core.example.test", StateFile: filepath.Join(dir, "identity.json"), Uptime: true}, identity: testIdentity(t, "agent-1")}
}

func testPlan(version int, agent string, monitors ...agentprotocol.UptimeMonitor) []byte {
	p := agentprotocol.UptimePlan{Version: version, Agent: agent, Name: "web-01", Core: "https://core.example.test", Monitors: monitors}
	p.Digest = agentprotocol.PlanDigest(p)
	b, _ := json.Marshal(p)
	return b
}

func TestUptimePlanSealedAndPersisted(t *testing.T) {
	c := testUptimeClient(t)
	u := newUptime(c)
	mon := agentprotocol.UptimeMonitor{ID: "m1", Name: "api", Type: "http", Interval: 60,
		Spec: json.RawMessage(`{"url":"https://api.example.test","headers":{"Authorization":"Bearer very-secret-token"}}`)}
	if v, err := u.applyPlan(testPlan(3, "agent-1", mon)); err != nil || v != 3 {
		t.Fatalf("plan: %d %v", v, err)
	}
	raw, err := os.ReadFile(u.file)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(raw, []byte("very-secret-token")) || bytes.Contains(raw, []byte("api.example.test")) || !bytes.HasPrefix(raw, []byte(planMagic)) {
		t.Fatal("the stored plan is not sealed")
	}
	if runtime.GOOS != "windows" {
		if st, _ := os.Stat(u.file); st.Mode().Perm() != 0600 {
			t.Fatalf("plan file mode %v", st.Mode().Perm())
		}
	}
	// A restarted agent keeps checking from the stored plan.
	again := newUptime(c)
	if err := again.load(); err != nil {
		t.Fatal(err)
	}
	if again.plan == nil || again.plan.Version != 3 || again.checks["m1"] == nil || again.checks["m1"].spec.URL != "https://api.example.test" {
		t.Fatalf("reloaded plan %+v", again.plan)
	}
	// Refused: another agent's plan, a wrong digest, an older version.
	if _, err := u.applyPlan(testPlan(4, "agent-2", mon)); err == nil {
		t.Fatal("accepted another agent's plan")
	}
	bad := agentprotocol.UptimePlan{Version: 5, Agent: "agent-1", Digest: "00"}
	b, _ := json.Marshal(bad)
	if _, err := u.applyPlan(b); err == nil || !strings.Contains(err.Error(), "digest") {
		t.Fatalf("accepted a plan with a wrong digest: %v", err)
	}
	if _, err := u.applyPlan(testPlan(2, "agent-1", mon)); err == nil {
		t.Fatal("accepted an older plan")
	}
	// A new identity key (renewal) cannot open the old file until it is
	// sealed again.
	c.identity = testIdentity(t, "agent-1")
	if err := newUptime(c).load(); err == nil {
		t.Fatal("opened the plan with another key")
	}
	u.reseal()
	fresh := newUptime(c)
	if err := fresh.load(); err != nil || fresh.plan.Version != 3 {
		t.Fatalf("resealed plan: %v", err)
	}
}

func TestUptimeSchedule(t *testing.T) {
	c := testUptimeClient(t)
	u := newUptime(c)
	t0 := time.Date(2026, 10, 18, 12, 0, 0, 0, time.UTC)
	now := t0
	u.now = func() time.Time { return now }
	if _, err := u.applyPlan(testPlan(1, "agent-1",
		agentprotocol.UptimeMonitor{ID: "a", Name: "A", Type: "port", Interval: 20, Spec: json.RawMessage(`{"hostname":"127.0.0.1","port":1}`)},
		agentprotocol.UptimeMonitor{ID: "b", Name: "B", Type: "port", Interval: 60, Spec: json.RawMessage(`{"hostname":"127.0.0.1","port":1}`)},
		agentprotocol.UptimeMonitor{ID: "c", Name: "C", Type: "port", Interval: 5, Spec: json.RawMessage(`{"hostname":"127.0.0.1","port":1}`)})); err != nil {
		t.Fatal(err)
	}
	// Each first check falls within its interval (spread by ID); intervals
	// below 20 seconds are raised to 20.
	if u.checks["c"].interval != 20*time.Second {
		t.Fatalf("interval %v", u.checks["c"].interval)
	}
	runs := map[string][]time.Time{}
	for now = t0; now.Before(t0.Add(3 * time.Minute)); now = now.Add(time.Second) {
		for _, ch := range u.due(now) {
			runs[ch.mon.ID] = append(runs[ch.mon.ID], now)
			u.record(ch, agentprotocol.UptimeResult{Monitor: ch.mon.ID, At: now, Up: true})
		}
	}
	if len(runs["a"]) != 9 || len(runs["b"]) != 3 || len(runs["c"]) != 9 {
		t.Fatalf("runs a=%d b=%d c=%d", len(runs["a"]), len(runs["b"]), len(runs["c"]))
	}
	for id, list := range runs {
		if list[0].Sub(t0) >= u.checks[id].interval {
			t.Fatalf("%s first ran after %v", id, list[0].Sub(t0))
		}
		for i := 1; i < len(list); i++ {
			if list[i].Sub(list[i-1]) != u.checks[id].interval {
				t.Fatalf("%s ran %v apart", id, list[i].Sub(list[i-1]))
			}
		}
	}
	// A check still running skips its turn.
	now = now.Add(time.Hour)
	first := u.due(now)
	if len(u.due(now.Add(time.Minute))) != 0 {
		t.Fatal("a running check was started again")
	}
	for _, ch := range first {
		u.record(ch, agentprotocol.UptimeResult{Monitor: ch.mon.ID, At: now, Up: false})
	}
	if len(u.due(now.Add(2*time.Minute))) != 3 {
		t.Fatal("checks did not run again once finished")
	}
	// A new plan keeps the schedule of monitors that stay.
	next := u.checks["b"].next
	if _, err := u.applyPlan(testPlan(2, "agent-1", agentprotocol.UptimeMonitor{ID: "b", Name: "B", Type: "port", Interval: 60, Spec: json.RawMessage(`{"hostname":"127.0.0.1","port":1}`)})); err != nil {
		t.Fatal(err)
	}
	if len(u.checks) != 1 || !u.checks["b"].next.Equal(next) || u.checks["b"].last != 0 {
		t.Fatal("the new plan lost the monitor's schedule")
	}
	// A real check runs through internal/probe.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	port := ln.Addr().(*net.TCPAddr).Port
	u.now = time.Now
	spec, _ := json.Marshal(map[string]any{"hostname": "127.0.0.1", "port": port})
	if _, err := u.applyPlan(testPlan(3, "agent-1", agentprotocol.UptimeMonitor{ID: "p", Name: "P", Type: "port", Interval: 60, Spec: spec})); err != nil {
		t.Fatal(err)
	}
	reply, err := u.probeNow(context.Background(), []byte(`{"monitors":["p","unknown"]}`))
	if err != nil || len(reply.Results) != 1 || !reply.Results[0].Up {
		t.Fatalf("probe %+v %v", reply, err)
	}
}

func TestUptimeRingAndLateUpload(t *testing.T) {
	c := testUptimeClient(t)
	u := newUptime(c)
	t0 := time.Date(2026, 10, 18, 12, 0, 0, 0, time.UTC)
	now := t0
	u.now = func() time.Time { return now }
	var mu sync.Mutex
	down := true
	var posts []agentprotocol.UptimeResults
	u.post = func(ctx context.Context, in agentprotocol.UptimeResults) (agentprotocol.UptimeResultsReply, error) {
		mu.Lock()
		defer mu.Unlock()
		if down {
			return agentprotocol.UptimeResultsReply{}, errors.New("connection refused")
		}
		posts = append(posts, in)
		return agentprotocol.UptimeResultsReply{Plan: 1}, nil
	}
	result := func(i int) agentprotocol.UptimeResult {
		return agentprotocol.UptimeResult{Monitor: "m", At: now, Up: i%2 == 0, Message: "r"}
	}
	// Core is unreachable for 2500 results: they wait in the ring, late.
	for i := range 2500 {
		u.pending = append(u.pending, result(i))
		if i%500 == 499 {
			u.flush(context.Background())
			now = now.Add(time.Minute)
		}
	}
	if u.ring.len() != 2500 || len(u.pending) != 0 {
		t.Fatalf("ring %d pending %d", u.ring.len(), len(u.pending))
	}
	// Core answers again: new results first, then the ring in chunks of
	// at most 1000, flagged late.
	mu.Lock()
	down = false
	mu.Unlock()
	u.pending = append(u.pending, result(1))
	u.flush(context.Background())
	if u.ring.len() != 0 || len(posts) != 4 {
		t.Fatalf("ring %d after %d posts", u.ring.len(), len(posts))
	}
	if len(posts[0].Results) != 1 || posts[0].Results[0].Late {
		t.Fatal("the new result was not posted first, on time")
	}
	total := 0
	for _, p := range posts[1:] {
		if len(p.Results) > agentprotocol.MaxUptimeResults {
			t.Fatalf("post of %d results", len(p.Results))
		}
		for _, r := range p.Results {
			if !r.Late {
				t.Fatal("a buffered result was not flagged late")
			}
		}
		total += len(p.Results)
	}
	if total != 2500 {
		t.Fatalf("uploaded %d late results", total)
	}
	// Heartbeats tell Core the agent checks even without results.
	posts = nil
	now = now.Add(time.Minute)
	u.flush(context.Background())
	if len(posts) != 1 || len(posts[0].Results) != 0 || posts[0].Core != "https://core.example.test" {
		t.Fatalf("heartbeat %+v", posts)
	}
	// The ring holds at most max results and none older than its age.
	r := resultRing{max: 3, age: time.Hour}
	r.add(t0, agentprotocol.UptimeResult{Monitor: "1", At: t0}, agentprotocol.UptimeResult{Monitor: "2", At: t0.Add(time.Minute)})
	r.add(t0, agentprotocol.UptimeResult{Monitor: "3", At: t0.Add(2 * time.Minute)}, agentprotocol.UptimeResult{Monitor: "4", At: t0.Add(3 * time.Minute)})
	if r.len() != 3 || r.items[0].Monitor != "2" {
		t.Fatalf("ring %+v", r.items)
	}
	if got := r.peek(t0.Add(time.Hour+150*time.Second), 10); len(got) != 1 || got[0].Monitor != "4" {
		t.Fatalf("expired results kept: %+v", got)
	}
	// The real bounds: 50,000 results or 24 hours.
	if ringMax != 50000 || ringAge != 24*time.Hour {
		t.Fatal("ring bounds changed")
	}
}

func TestWatcherStagger(t *testing.T) {
	t0 := time.Date(2026, 10, 18, 14, 3, 0, 0, time.UTC)
	plan := func(priority int, others ...agentprotocol.UptimePeer) *agentprotocol.UptimePlan {
		return &agentprotocol.UptimePlan{Agent: "a", Name: "web-01", Core: "https://wemanageit.example.test",
			Watcher: &agentprotocol.UptimeWatcher{Priority: priority, Alerters: []agentprotocol.UptimeAlerter{{ID: "x", Name: "ops", Kind: "ntfy"}}, Others: others}}
	}
	type sent struct {
		event, message string
	}
	newW := func(reachable map[string]bool) (*watcher, *time.Time, *[]sent, *[]string) {
		now := t0
		var out []sent
		var asked []string
		w := &watcher{now: func() time.Time { return now }, started: t0}
		w.reach = func(ctx context.Context, core string) error {
			asked = append(asked, core)
			if reachable[core] {
				return nil
			}
			return errors.New("timeout")
		}
		w.send = func(ctx context.Context, a agentprotocol.UptimeAlerter, n alerts.Notification) error {
			out = append(out, sent{n.Event, n.Alert.Message})
			return nil
		}
		return w, &now, &out, &asked
	}
	ctx := context.Background()
	lastOK := t0

	// Priority 1 sends after 3 minutes without Core, with the summary.
	w, now, out, _ := newW(nil)
	*now = t0.Add(3*time.Minute - time.Second)
	if w.tick(ctx, plan(1), lastOK, "connection refused", "41 monitors up, 1 down (mail.example.org)") != "" {
		t.Fatal("sent before 3 minutes")
	}
	*now = t0.Add(3 * time.Minute)
	msg := w.tick(ctx, plan(1), lastOK, "connection refused", "41 monitors up, 1 down (mail.example.org)")
	want := "web-01 cannot reach WeManageIt (https://wemanageit.example.test) since 14:03 UTC: connection refused. From web-01: 41 monitors up, 1 down (mail.example.org)."
	if msg != want || len(*out) != 1 || (*out)[0].event != "open" {
		t.Fatalf("sent %q", msg)
	}
	// Not again until 6 hours later, while the outage lasts.
	*now = t0.Add(3*time.Minute + 5*time.Hour)
	if w.tick(ctx, plan(1), lastOK, "x", "s") != "" {
		t.Fatal("resent before 6 hours")
	}
	*now = t0.Add(3*time.Minute + 6*time.Hour)
	if w.tick(ctx, plan(1), lastOK, "x", "s") == "" || len(*out) != 2 {
		t.Fatal("not resent after 6 hours")
	}
	// Once more when Core answers, then nothing.
	*now = t0.Add(7 * time.Hour)
	if m := w.tick(ctx, plan(1), *now, "", "s"); !strings.Contains(m, "reaches WeManageIt") || (*out)[2].event != "resolve" {
		t.Fatalf("recovery %q", m)
	}
	if w.tick(ctx, plan(1), *now, "", "s") != "" || len(*out) != 3 {
		t.Fatal("recovery sent twice")
	}

	// Priority 2 waits 2 more minutes and says others may have sent.
	w, now, out, asked := newW(nil)
	peer := agentprotocol.UptimePeer{Name: "edge-02", Priority: 1, Core: "https://10.0.0.5"}
	*now = t0.Add(5*time.Minute - time.Second)
	if w.tick(ctx, plan(2, peer), lastOK, "timeout", "s") != "" {
		t.Fatal("watcher 2 sent before 5 minutes")
	}
	*now = t0.Add(5 * time.Minute)
	if m := w.tick(ctx, plan(2, peer), lastOK, "timeout", "s"); !strings.Contains(m, "Higher-priority watchers may already have reported this.") || len(*asked) != 1 || (*asked)[0] != "https://10.0.0.5" {
		t.Fatalf("watcher 2 sent %q, asked %v", m, *asked)
	}
	_ = out

	// Priority 3 waits 7 minutes; when Core answers at another watcher's
	// address, the outage is local and nothing is sent.
	w, now, out, _ = newW(map[string]bool{"https://10.0.0.5": true})
	*now = t0.Add(7*time.Minute - time.Second)
	w.tick(ctx, plan(3, peer), lastOK, "timeout", "s")
	*now = t0.Add(7 * time.Minute)
	if w.tick(ctx, plan(3, peer), lastOK, "timeout", "s") != "" || len(*out) != 0 {
		t.Fatal("sent although Core answers for another watcher")
	}
	// Without a watcher role, nothing happens.
	if w.tick(ctx, &agentprotocol.UptimePlan{Name: "web-01"}, lastOK, "x", "s") != "" {
		t.Fatal("a non-watcher sent")
	}
}
