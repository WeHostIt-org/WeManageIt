package netquality

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"wemanageit/internal/agentprotocol"
	"wemanageit/internal/modules/alerts"
	"wemanageit/internal/platform"
	"wemanageit/internal/telemetry/ingest"
)

func testDB(t *testing.T) *pgxpool.Pool {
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
	schema := "netquality_test_" + strings.ReplaceAll(platform.ID(), "-", "")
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
	if _, err = db.Exec(ctx, `CREATE TABLE IF NOT EXISTS agents(id uuid PRIMARY KEY REFERENCES environments(id),approved boolean NOT NULL DEFAULT true,revoked boolean NOT NULL DEFAULT false,options text[]);`); err != nil {
		t.Fatal(err)
	}
	return db
}

// fleet is simulated agents: they keep their plans and answer traces.
type fleet struct {
	t      *testing.T
	m      *Module
	mu     sync.Mutex
	now    time.Time
	plans  map[string]agentprotocol.NetMeshPlan
	traces []string
	open   map[string]alerts.Event
	closed map[string]string
	series int
	off    map[string]bool
	peers  map[string]string
	echo   int
}

func newFleet(t *testing.T, names ...string) *fleet {
	db := testDB(t)
	vault, err := platform.NewVault([]byte(strings.Repeat("k", 32)))
	if err != nil {
		t.Fatal(err)
	}
	m, err := New(t.Context(), db, vault)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = New(t.Context(), db, vault); err != nil {
		t.Fatal("the schema is not repeatable:", err)
	}
	f := &fleet{t: t, m: m, now: time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC), plans: map[string]agentprotocol.NetMeshPlan{}, open: map[string]alerts.Event{}, closed: map[string]string{}, off: map[string]bool{}}
	m.now = func() time.Time { return f.now }
	f.peers = map[string]string{}
	for _, id := range servers(len(names)) {
		f.peers[id] = "10.0.0." + id[len(id)-1:]
	}
	m.Agents = AgentLink{Online: func(_ context.Context, id string) bool { return !f.off[id] }, Call: f.call, Peers: func(context.Context) map[string]string { return f.peers }}
	m.Raise = func(_ context.Context, e alerts.Event) error { f.open[e.Key] = e; return nil }
	m.Resolve = func(_ context.Context, key, msg string) error { delete(f.open, key); f.closed[key] = msg; return nil }
	m.OpenAlerts = func(context.Context, string) ([]string, error) {
		out := []string{}
		for k := range f.open {
			out = append(out, k)
		}
		return out, nil
	}
	m.History = func(_ context.Context, _ string, b ingest.Batch) error { f.series += len(b.Series); return nil }
	for i, name := range names {
		id := servers(len(names))[i]
		if _, err := db.Exec(t.Context(), `INSERT INTO environments(id,name,endpoint,tags) VALUES($1,$2,'agent://x','{}')`, id, name); err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec(t.Context(), `INSERT INTO agents(id,options) VALUES($1,'{network-probes}')`, id); err != nil {
			t.Fatal(err)
		}
	}
	return f
}

func (f *fleet) call(_ context.Context, id, kind string, body []byte) ([]byte, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if kind == agentprotocol.NetMeshPlanTask {
		var p agentprotocol.NetMeshPlan
		if json.Unmarshal(body, &p) != nil || p.Agent != id || p.Digest != agentprotocol.NetMeshDigest(p) {
			return nil, errors.New("bad plan")
		}
		f.plans[id] = p
		return json.Marshal(map[string]int{"version": p.Version})
	}
	var in agentprotocol.NetMeshTrace
	_ = json.Unmarshal(body, &in)
	f.traces = append(f.traces, in.Link)
	return json.Marshal(agentprotocol.NetMeshPath{Address: "10.0.0.9", Reached: true, Hops: []agentprotocol.NetMeshHop{{TTL: 1, Address: "<script>", Sent: 3, Received: 9}, {TTL: 2, Address: "10.0.0.9", Sent: 3, Received: 3, AvgUs: 900}}})
}

func (f *fleet) step() {
	f.t.Helper()
	if err := f.m.step(f.t.Context()); err != nil {
		f.t.Fatal(err)
	}
	f.m.jobs.Wait()
}

// post sends an agent's heartbeat with one round of each of its links;
// answered says how many packets of five came back.
func (f *fleet) post(id string, answered func(l agentprotocol.NetMeshLink) int) (any, int) {
	in := agentprotocol.NetMeshResults{Now: f.now, Plan: f.plans[id].Version, Addresses: []string{"192.0.2.66", "127.0.0.1", "junk"}, EchoPort: f.echo, Rounds: []agentprotocol.NetMeshRound{}}
	for _, l := range f.plans[id].Links {
		n := 5
		if answered != nil {
			n = answered(l)
		}
		r := agentprotocol.NetMeshRound{Link: l.ID, At: f.now.Add(-time.Second), Sent: 5, Received: n}
		if n > 0 {
			r.MinUs, r.AvgUs, r.P50Us, r.P95Us, r.MaxUs, r.JitterUs = 1000, 2000, 2000, 3000, 4000, 100
		}
		in.Rounds = append(in.Rounds, r)
	}
	b, _ := json.Marshal(in)
	return f.m.AgentPost(f.t.Context(), id, "results", b)
}

// rounds runs n rounds, 15 seconds apart, of every agent.
func (f *fleet) rounds(n int, answered func(source string, l agentprotocol.NetMeshLink) int) {
	f.t.Helper()
	for range n {
		f.now = f.now.Add(15 * time.Second)
		for id := range f.plans {
			if f.off[id] {
				continue
			}
			if _, status := f.post(id, func(l agentprotocol.NetMeshLink) int {
				if answered == nil {
					return 5
				}
				return answered(id, l)
			}); status != 200 {
				f.t.Fatalf("post: %d", status)
			}
		}
	}
}

func (f *fleet) do(method, path string, body any, role string, reach func(string) bool) *httptest.ResponseRecorder {
	b, _ := json.Marshal(body)
	r := httptest.NewRequest(method, path, bytes.NewReader(b))
	ctx := platform.WithUser(r.Context(), platform.User{ID: "u", Username: "someone", Role: role})
	if reach != nil {
		ctx = platform.WithReacher(ctx, func(*http.Request, string) platform.Reach {
			return func(kind, id string) bool { return id != "" && reach(id) }
		})
	}
	mux := http.NewServeMux()
	f.m.Register(mux)
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, r.WithContext(ctx))
	return w
}

func into[T any](t *testing.T, w *httptest.ResponseRecorder, status int) T {
	t.Helper()
	var out T
	if w.Code != status {
		t.Fatalf("status %d: %s", w.Code, w.Body)
	}
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func (f *fleet) group(in GroupInput) string {
	f.t.Helper()
	return into[struct{ ID string }](f.t, f.do("POST", "/api/network-quality/groups", in, "admin", nil), 201).ID
}

func TestLifecycle(t *testing.T) {
	ids := servers(4)
	f := newFleet(t, "alpha", "beta", "gamma", "delta")
	for _, id := range ids {
		if _, status := f.post(id, nil); status != 200 {
			t.Fatal(status)
		}
	}
	id := f.group(GroupInput{Name: "Sites", Members: ids, Targets: []Target{{"Resolver", "192.0.2.53"}}})
	f.step()
	if len(f.plans) != 4 || len(f.plans[ids[0]].Links) != 4 || f.plans[ids[0]].Links[0].Address == "" {
		t.Fatalf("%+v", f.plans)
	}
	version := f.plans[ids[0]].Version
	f.now = f.now.Add(time.Minute)
	f.step()
	if f.plans[ids[0]].Version != version {
		t.Fatal("an unchanged plan got a new version")
	}
	f.rounds(3, nil)
	o := into[Overview](t, f.do("GET", "/api/network-quality", nil, "user", nil), 200)
	if o.Links[OK] != 16 || o.Probing != 4 || o.Groups != 1 || f.series != 3*16*5 {
		t.Fatalf("%+v, %d series", o, f.series)
	}
	// Healthy paths are taken to compare with.
	f.step()
	f.step()
	if len(f.traces) != 16 {
		t.Fatalf("%d paths", len(f.traces))
	}
	// Nobody reaches delta, but delta reaches everyone.
	f.now = f.now.Add(6 * time.Minute)
	f.rounds(3, func(_ string, l agentprotocol.NetMeshLink) int {
		if strings.HasSuffix(l.Address, ".3") {
			return 0
		}
		return 5
	})
	f.traces = nil
	f.step()
	if len(f.open) != 1 || f.open["network_quality:server:"+id+":"+ids[3]].Level != "critical" {
		t.Fatalf("%+v", f.open)
	}
	if len(f.traces) != 6 {
		t.Fatalf("%d paths, want both ways of three", len(f.traces))
	}
	o = into[Overview](t, f.do("GET", "/api/network-quality", nil, "user", nil), 200)
	if o.Links[Down] != 3 || o.OneWay != 3 || len(o.Worst) != 3 {
		t.Fatalf("%+v", o)
	}
	l := o.Worst[0]
	if l.ReverseState != OK || !l.OneWay {
		t.Fatalf("%+v", l)
	}
	paths := into[[]Path](t, f.do("GET", "/api/network-quality/links/"+l.ID+"/paths", nil, "user", nil), 200)
	if len(paths) != 2 || paths[0].Reason != "degraded" || paths[1].Reason != "baseline" || paths[0].Hops[0].Address != "" || paths[0].Hops[0].Received != 3 {
		t.Fatalf("%+v", paths)
	}
	h := into[History](t, f.do("GET", "/api/network-quality/links/"+l.ID+"/history?compare=true", nil, "user", nil), 200)
	if h.Summary.Sent != 30 || h.Summary.Received != 15 || *h.Summary.Loss != 50 || *h.Summary.P95Ms != 3 || h.Before == nil || h.Before.Loss != nil || h.StepSeconds != 120 {
		t.Fatalf("%+v", h)
	}
	x := into[Matrix](t, f.do("GET", "/api/network-quality/matrix?group="+id+"&window=1h", nil, "user", nil), 200)
	if len(x.Nodes) != 5 || len(x.Cells) != 16 || !x.Nodes[4].External || x.Cells[0].Now == nil {
		t.Fatalf("%+v", x)
	}
	// Recovery closes the alert.
	f.rounds(3, nil)
	f.step()
	if len(f.open) != 0 {
		t.Fatalf("%+v", f.open)
	}
	// Hours carry on when minutes are gone.
	f.now = f.now.Add(8 * 24 * time.Hour)
	f.step()
	var minutes, hours int
	_ = f.m.DB.QueryRow(t.Context(), `SELECT (SELECT count(*) FROM netmesh_minutes),(SELECT count(*) FROM netmesh_hours)`).Scan(&minutes, &hours)
	if minutes != 0 || hours < 16 {
		t.Fatalf("%d minutes, %d hours", minutes, hours)
	}
	// Silence is not an outage.
	o = into[Overview](t, f.do("GET", "/api/network-quality", nil, "user", nil), 200)
	if o.Links[Unknown] != 16 {
		t.Fatalf("%+v", o)
	}
	// Removing a server removes its links; its return finds its history.
	var g Group
	for _, g = range into[[]Group](t, f.do("GET", "/api/network-quality/groups", nil, "user", nil), 200) {
	}
	if g.MemberCount != 4 || g.Possible != 16 {
		t.Fatalf("%+v", g)
	}
	change := GroupInput{Name: "Sites", Members: ids[:3], Revision: g.Revision}
	into[any](t, f.do("PUT", "/api/network-quality/groups/"+id, change, "admin", nil), 200)
	if w := f.do("PUT", "/api/network-quality/groups/"+id, change, "admin", nil); w.Code != 409 {
		t.Fatal("an old revision was saved")
	}
	f.step()
	if n := len(into[[]Link](t, f.do("GET", "/api/network-quality/links", nil, "user", nil), 200)); n != 6 {
		t.Fatalf("%d links", n)
	}
	if len(f.plans[ids[3]].Links) != 0 {
		t.Fatal("the removed server still measures")
	}
	into[any](t, f.do("DELETE", "/api/network-quality/groups/"+id, nil, "admin", nil), 200)
	f.step()
	f.now = f.now.Add(time.Minute)
	f.step()
	for id, p := range f.plans {
		if len(p.Links) != 0 {
			t.Fatalf("%s still measures", id)
		}
	}
	var audits int
	_ = f.m.DB.QueryRow(t.Context(), `SELECT count(*) FROM audit WHERE action LIKE 'netmesh.%'`).Scan(&audits)
	if audits != 3 {
		t.Fatalf("%d audit entries", audits)
	}
}

// An agent speaks only for its own links, and only when approved.
func TestAgentPostLimits(t *testing.T) {
	ids := servers(2)
	f := newFleet(t, "alpha", "beta")
	f.group(GroupInput{Name: "Pair", Members: ids})
	for _, id := range ids {
		f.post(id, nil)
	}
	f.step()
	f.now = f.now.Add(20 * time.Second)
	forged := f.plans[ids[0]].Links[0].ID
	send := func(id string, r ...agentprotocol.NetMeshRound) int {
		b, _ := json.Marshal(agentprotocol.NetMeshResults{Now: f.now, Rounds: r})
		_, status := f.m.AgentPost(t.Context(), id, "results", b)
		return status
	}
	count := func() (n int) {
		_ = f.m.DB.QueryRow(t.Context(), `SELECT COALESCE(sum(sent),0) FROM netmesh_minutes`).Scan(&n)
		return
	}
	good := agentprotocol.NetMeshRound{Link: forged, At: f.now, Sent: 5}
	if send(ids[1], good); count() != 0 {
		t.Fatal("a server reported another's link")
	}
	send(ids[0], good, good)
	send(ids[0], good)
	if count() != 5 {
		t.Fatalf("a repeated round was counted: %d", count())
	}
	old, wrong := good, good
	old.At, wrong.At, wrong.Received = f.now.Add(-3*time.Hour), f.now.Add(time.Second), 9
	if send(ids[0], old, wrong); count() != 5 {
		t.Fatal("an old or impossible round was kept")
	}
	if send("99999999-9999-4999-8999-999999999999") != 403 {
		t.Fatal("an unknown agent was heard")
	}
	_, _ = f.m.DB.Exec(t.Context(), `UPDATE agents SET approved=false WHERE id=$1`, ids[1])
	if send(ids[1]) != 403 {
		t.Fatal("an unapproved agent was heard")
	}
	if _, status := f.m.AgentPost(t.Context(), ids[0], "plan", nil); status != 404 {
		t.Fatal(status)
	}
	last := 200
	for range postsPerWindow + 1 {
		last = send(ids[0])
	}
	if last != 429 {
		t.Fatal("posts are not limited")
	}
}

// Reads show only links between servers a person reaches; changes need an
// administrator or the right.
func TestAccess(t *testing.T) {
	ids := servers(3)
	f := newFleet(t, "alpha", "beta", "gamma")
	for _, id := range ids {
		f.post(id, nil)
	}
	id := f.group(GroupInput{Name: "Sites", Members: ids})
	f.step()
	all := into[[]Link](t, f.do("GET", "/api/network-quality/links", nil, "user", nil), 200)
	if len(all) != 6 {
		t.Fatal(len(all))
	}
	two := func(id string) bool { return id != ids[2] }
	mine := into[[]Link](t, f.do("GET", "/api/network-quality/links", nil, "user", two), 200)
	if len(mine) != 2 {
		t.Fatalf("%+v", mine)
	}
	for _, l := range all {
		hidden := l.SourceID == ids[2] || l.TargetID == ids[2]
		for _, path := range []string{"", "/history", "/paths"} {
			want := 200
			if hidden {
				want = 404
			}
			if w := f.do("GET", "/api/network-quality/links/"+l.ID+path, nil, "user", two); w.Code != want {
				t.Errorf("%s of %s to %s: %d", path, l.Source, l.Target, w.Code)
			}
		}
	}
	for _, path := range []string{"", "/groups", "/hosts", "/matrix?group=" + id} {
		if w := f.do("GET", "/api/network-quality"+path, nil, "user", two); w.Code != 200 || strings.Contains(w.Body.String(), ids[2]) || strings.Contains(w.Body.String(), "gamma") {
			t.Errorf("%s names a hidden server: %d %s", path, w.Code, w.Body)
		}
	}
	if list := into[[]Group](t, f.do("GET", "/api/network-quality/groups", nil, "user", func(string) bool { return false }), 200); len(list) != 0 {
		t.Fatal("a group without any reachable server is listed")
	}
	if strings.Contains(f.do("GET", "/api/network-quality/groups", nil, "admin", nil).Body.String(), "cho") {
		t.Fatal("the echo key is shown")
	}
	for _, x := range []struct{ method, path string }{{"POST", "/groups"}, {"POST", "/preview"}, {"PUT", "/groups/" + id}, {"DELETE", "/groups/" + id}, {"PUT", "/hosts/" + ids[0]}, {"PUT", "/settings"}, {"POST", "/links/" + all[0].ID + "/trace"}} {
		if w := f.do(x.method, "/api/network-quality"+x.path, map[string]any{}, "user", nil); w.Code != 403 {
			t.Errorf("%s %s: %d", x.method, x.path, w.Code)
		}
	}
}

// Each server may be reached at another address than it reports, and says
// honestly why a link cannot be measured.
func TestAddressesAndProblems(t *testing.T) {
	ids := servers(3)
	f := newFleet(t, "alpha", "beta", "gamma")
	f.post(ids[0], nil)
	f.post(ids[1], nil)
	_, _ = f.m.DB.Exec(t.Context(), `UPDATE agents SET options='{}' WHERE id=$1`, ids[2])
	delete(f.peers, ids[2])
	if w := f.do("POST", "/api/network-quality/groups", GroupInput{Name: "Echo", Members: ids, Method: "udp"}, "admin", nil); w.Code != 400 {
		t.Fatal("an echo group without a port", w.Code)
	}
	f.group(GroupInput{Name: "Echo", Members: ids, Method: "udp", Port: 8621})
	for _, bad := range []string{"127.0.0.1", "169.254.169.254", "fe80::1%eth0", "not a host", "localhost"} {
		if w := f.do("PUT", "/api/network-quality/hosts/"+ids[0], HostInput{bad}, "admin", nil); w.Code != 400 {
			t.Errorf("%s: %d", bad, w.Code)
		}
	}
	into[any](t, f.do("PUT", "/api/network-quality/hosts/"+ids[0], HostInput{"198.51.100.7"}, "admin", nil), 200)
	_, _ = f.m.DB.Exec(t.Context(), `UPDATE netmesh_hosts SET echo_port=8621 WHERE environment_id=$1`, ids[0])
	f.step()
	links := into[[]Link](t, f.do("GET", "/api/network-quality/links", nil, "admin", nil), 200)
	problems := map[string]string{}
	for _, l := range links {
		problems[l.Source+">"+l.Target] = l.Problem
		if l.Target == "alpha" && (l.Address != "198.51.100.7" || l.Port != 8621) {
			t.Errorf("%+v", l)
		}
	}
	if problems["beta>alpha"] != "" || problems["alpha>beta"] != noEcho || problems["gamma>alpha"] != noProbes || problems["alpha>gamma"] != noAddress {
		t.Fatalf("%+v", problems)
	}
	if p := f.plans[ids[1]]; len(p.Links) != 1 || len(p.Echo) != 1 || len(p.Echo[0].Key) != 32 || p.Links[0].Group == "" {
		t.Fatalf("%+v", p)
	}
	w := f.do("POST", "/api/network-quality/preview", GroupInput{Name: "x", Members: ids, MaxLinks: 4}, "admin", nil)
	if p := into[Preview](t, w, 200); p.Servers != 3 || p.Links != 4 || p.Possible != 6 || !p.Sampled || p.WithoutProbes != 1 {
		t.Fatalf("%+v", p)
	}
	link := f.plans[ids[1]].Links[0].ID
	into[Path](t, f.do("POST", "/api/network-quality/links/"+link+"/trace", nil, "admin", nil), 200)
	if w := f.do("POST", "/api/network-quality/links/"+link+"/trace", nil, "admin", nil); w.Code != 429 {
		t.Fatalf("a second capture at once: %d", w.Code)
	}
	f.now = f.now.Add(time.Minute)
	f.off[ids[1]] = true
	if w := f.do("POST", "/api/network-quality/links/"+link+"/trace", nil, "admin", nil); w.Code != 409 {
		t.Fatalf("an offline server: %d", w.Code)
	}
}

// A server that was broken into may say anything about itself. The others
// send only to the address Core knows, and only to the port of their group.
func TestReportedAddressesAreNotUsed(t *testing.T) {
	ids := servers(3)
	f := newFleet(t, "alpha", "beta", "gamma")
	f.echo = 53
	for _, id := range ids {
		f.post(id, nil)
	}
	f.group(GroupInput{Name: "Ping", Members: ids})
	f.group(GroupInput{Name: "Echo", Members: ids, Method: "udp", Port: 8621})
	all := func() []Link {
		f.step()
		return into[[]Link](t, f.do("GET", "/api/network-quality/links", nil, "admin", nil), 200)
	}
	for _, l := range all() {
		if l.Address != f.peers[l.TargetID] {
			t.Errorf("%s is measured at %s", l.Target, l.Address)
		}
		if l.Method == "udp" && (l.Problem != otherEcho || l.Port != 8621) {
			t.Errorf("%+v", l)
		}
	}
	for id, p := range f.plans {
		if len(p.Links) != 2 {
			t.Fatalf("%s: %+v", id, p.Links)
		}
	}
	// Two servers behind one address, and one behind a refused one.
	f.peers[ids[1]], f.peers[ids[2]] = f.peers[ids[0]], "127.0.0.1"
	for _, l := range all() {
		if l.Address != "" || l.Problem != noAddress {
			t.Errorf("%+v", l)
		}
	}
	for _, h := range into[[]Host](t, f.do("GET", "/api/network-quality/hosts", nil, "admin", nil), 200) {
		if h.Address != "" || h.Addresses[0] != "192.0.2.66" {
			t.Errorf("%+v", h)
		}
	}
	into[any](t, f.do("PUT", "/api/network-quality/hosts/"+ids[2], HostInput{"198.51.100.7"}, "admin", nil), 200)
	for _, l := range all() {
		if l.TargetID == ids[2] && l.Address != "198.51.100.7" {
			t.Errorf("%+v", l)
		}
	}
}
