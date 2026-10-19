package uptime

import (
	"slices"
	"testing"
	"time"
)

// TestConsensus covers every row of the consensus table (design §7.3),
// for each quorum.
func TestConsensus(t *testing.T) {
	up := func(n string) Point { return Point{Name: n, Up: true} }
	down := func(n string) Point { return Point{Name: n, Up: false} }
	core := func(ok bool) *Point { return &Point{Name: "WeManageIt", Up: ok} }
	cases := []struct {
		name     string
		core     *Point
		agents   []Point
		quorum   string
		degraded bool
		status   int
		path     bool
		verified bool
		agree    []string
	}{
		// Row 1: Core up → up, whatever the agents say.
		{"core up, agents down", core(true), []Point{down("web-01"), down("edge-02")}, QuorumAll, false, Up, false, false, nil},
		{"core up, no agents", core(true), nil, QuorumAny, false, Up, false, false, nil},
		{"core up while degraded", core(true), nil, QuorumAll, true, Up, false, false, nil},
		// Row 2: Core down, quorum says up → up, Core's path failing.
		{"all: one agent up", core(false), []Point{up("web-01"), down("edge-02")}, QuorumAll, false, Up, true, true, []string{"web-01"}},
		{"all: every agent up", core(false), []Point{up("web-01"), up("edge-02")}, QuorumAll, false, Up, true, true, []string{"web-01", "edge-02"}},
		{"majority: two of three up", core(false), []Point{up("web-01"), up("edge-02")}, QuorumMajority, false, Up, true, true, []string{"web-01", "edge-02"}},
		{"majority: tie is up", core(false), []Point{up("web-01")}, QuorumMajority, false, Up, true, true, []string{"web-01"}},
		// Row 3: Core down, quorum says down → down, naming who agrees.
		{"all: every point down", core(false), []Point{down("web-01"), down("edge-02")}, QuorumAll, false, Down, false, true, []string{"WeManageIt", "web-01", "edge-02"}},
		{"majority: two of three down", core(false), []Point{down("web-01"), up("edge-02")}, QuorumMajority, false, Down, false, true, []string{"WeManageIt", "web-01"}},
		{"any: Core's failure is enough", core(false), []Point{up("web-01"), up("edge-02")}, QuorumAny, false, Down, false, true, []string{"WeManageIt"}},
		// Row 4: Core down, no answers → down, not verified.
		{"no answers", core(false), nil, QuorumAll, false, Down, false, false, nil},
		{"no answers, any", core(false), []Point{}, QuorumAny, false, Down, false, false, nil},
		// Row 5: degraded, quorum says down → down, verified by agents.
		{"degraded: agents down", core(false), []Point{down("web-01"), down("edge-02")}, QuorumAll, true, Down, false, true, []string{"web-01", "edge-02"}},
		{"degraded: majority of agents down", core(false), []Point{down("web-01"), down("edge-02"), up("db-03")}, QuorumMajority, true, Down, false, true, []string{"web-01", "edge-02"}},
		{"degraded: agents up", core(false), []Point{up("web-01")}, QuorumAll, true, Up, false, true, []string{"web-01"}},
		// Row 6: degraded, no answers → unknown.
		{"degraded: no answers", core(false), nil, QuorumAll, true, Unknown, false, false, nil},
		// Agents-only monitors: the agents' quorum, unknown without answers.
		{"agents only: up", nil, []Point{up("web-01"), down("edge-02")}, QuorumAll, false, Up, false, true, []string{"web-01"}},
		{"agents only: down", nil, []Point{down("web-01"), down("edge-02")}, QuorumAll, false, Down, false, true, []string{"web-01", "edge-02"}},
		{"agents only: any", nil, []Point{up("web-01"), down("edge-02")}, QuorumAny, false, Down, false, true, []string{"edge-02"}},
		{"agents only: no answers", nil, nil, QuorumAll, false, Unknown, false, false, nil},
	}
	for _, c := range cases {
		v := Decide(c.core, c.agents, c.quorum, c.degraded)
		if v.Status != c.status || v.Path != c.path || v.Verified != c.verified || !slices.Equal(v.Agree, c.agree) {
			t.Errorf("%s: got %+v", c.name, v)
		}
	}
}

func TestEffectiveVantage(t *testing.T) {
	agents := []uptimeAgent{{id: "a1", tags: []string{"eu"}}, {id: "a2", tags: []string{"us"}}, {id: "a3", tags: []string{"eu"}}, {id: "a4", revoked: true}}
	// Without uptime agents everything is checked from Core.
	if p := effective("m", "http", Vantage{}, nil, 2, QuorumAll, ""); p.where != WhereCore || len(p.agents) != 0 {
		t.Fatalf("no agents: %+v", p)
	}
	// With them, the default is core+agents with any 2 of them.
	p := effective("m", "http", Vantage{}, agents, 2, QuorumAll, "")
	if p.where != WhereBoth || len(p.agents) != 2 || slices.Contains(p.agents, "a4") || p.quorum != QuorumAll {
		t.Fatalf("default: %+v", p)
	}
	// The same monitor gets the same agents; monitors spread over them.
	if q := effective("m", "http", Vantage{}, agents, 2, QuorumAll, ""); !slices.Equal(p.agents, q.agents) {
		t.Fatal("assignment is not stable")
	}
	used := map[string]bool{}
	for _, id := range []string{"m1", "m2", "m3", "m4", "m5", "m6", "m7", "m8"} {
		for _, a := range effective(id, "http", Vantage{Any: 1}, agents, 2, QuorumAll, "").agents {
			used[a] = true
		}
	}
	if len(used) < 2 {
		t.Fatalf("monitors all went to %v", used)
	}
	// Chosen agents, a tag, a quorum, agents only.
	if p := effective("m", "http", Vantage{Where: WhereAgents, Agents: []string{"a2", "a4"}, Quorum: QuorumMajority}, agents, 2, QuorumAll, ""); p.where != WhereAgents || !slices.Equal(p.agents, []string{"a2"}) || p.quorum != QuorumMajority {
		t.Fatalf("chosen: %+v", p)
	}
	if p := effective("m", "http", Vantage{Any: 5, Tag: "eu"}, agents, 2, QuorumAll, ""); !slices.Equal(p.agents, []string{"a1", "a3"}) {
		t.Fatalf("tag: %+v", p)
	}
	if p := effective("m", "http", Vantage{}, agents, 1, QuorumAny, "us"); !slices.Equal(p.agents, []string{"a2"}) || p.quorum != QuorumAny {
		t.Fatalf("default tag: %+v", p)
	}
	// Agents built without a type's driver (probe_lean) never get its
	// monitors; agents that do not say which types they run get every one.
	lean := []uptimeAgent{{id: "l1", types: []string{"http", "port"}}, {id: "f1"}}
	if p := effective("m", "mysql", Vantage{Where: WhereBoth, Any: 5}, lean, 2, QuorumAll, ""); !slices.Equal(p.agents, []string{"f1"}) {
		t.Fatalf("lean agent got a mysql monitor: %+v", p)
	}
	if p := effective("m", "http", Vantage{Where: WhereBoth, Any: 5}, lean, 2, QuorumAll, ""); len(p.agents) != 2 {
		t.Fatalf("http: %+v", p)
	}
	if p := effective("m", "mysql", Vantage{}, lean[:1], 2, QuorumAll, ""); p.where != WhereCore {
		t.Fatalf("only a lean agent: %+v", p)
	}
	// Types only Core can run, and agent-only types.
	if p := effective("m", "docker", Vantage{Where: WhereAgents}, agents, 2, QuorumAll, ""); p.where != WhereCore {
		t.Fatalf("docker: %+v", p)
	}
	if p := effective("m", "push", Vantage{}, agents, 2, QuorumAll, ""); p.where != WhereCore {
		t.Fatalf("push: %+v", p)
	}
	if p := effective("m", "system-service", Vantage{}, agents, 2, QuorumAll, ""); p.where != WhereAgents || len(p.agents) != 2 {
		t.Fatalf("system service: %+v", p)
	}
	// Validation.
	for _, bad := range []struct {
		v   Vantage
		typ string
	}{{Vantage{Where: "everywhere"}, "http"}, {Vantage{Quorum: "most"}, "http"}, {Vantage{Any: 11}, "http"}, {Vantage{Where: WhereAgents}, "push"},
		{Vantage{Where: WhereCore}, "pm2"}, {Vantage{Agents: []string{"not-an-id"}}, "http"}} {
		if err := bad.v.clean(bad.typ); err == nil {
			t.Errorf("accepted %+v for %s", bad.v, bad.typ)
		}
	}
	ok := Vantage{Where: WhereBoth, Agents: []string{"0b9a5a1e-1f0a-4c6c-9a51-2d3f8b1c6e70"}, Quorum: QuorumMajority}
	if err := ok.clean("http"); err != nil {
		t.Fatal(err)
	}
}

// TestDegradedMode drives canaries and Core's failing checks with a fake
// clock.
func TestDegradedMode(t *testing.T) {
	t0 := time.Date(2026, 10, 18, 12, 0, 0, 0, time.UTC)
	canaries := func(up ...bool) []Canary {
		out := []Canary{}
		for i, u := range up {
			out = append(out, Canary{Target: string(rune('a' + i)), Up: u})
		}
		return out
	}

	// Most canaries failing: degraded at once; two clean minutes end it.
	h := &health{}
	h.setCanaries(canaries(true, false, true, true))
	if e, l, _ := h.evaluate(t0); e || l || h.isDegraded() {
		t.Fatal("one failing canary of four degraded Core")
	}
	h.setCanaries(canaries(false, false, true, true))
	if e, _, _ := h.evaluate(t0); e {
		t.Fatal("half the canaries is not most")
	}
	h.setCanaries(append(canaries(false, false, false, true), Canary{Target: "gateway", Skipped: true}))
	if e, _, _ := h.evaluate(t0.Add(time.Second)); !e || !h.isDegraded() {
		t.Fatal("three of four failing canaries did not degrade Core")
	}
	h.setCanaries(canaries(true, true, true, true))
	if _, l, _ := h.evaluate(t0.Add(30 * time.Second)); l {
		t.Fatal("left at once")
	}
	h.setCanaries(canaries(false, false, false, true))
	h.evaluate(t0.Add(time.Minute))
	h.setCanaries(canaries(true, true, true, true))
	h.evaluate(t0.Add(90 * time.Second))
	if _, l, _ := h.evaluate(t0.Add(90*time.Second + 2*time.Minute - time.Second)); l {
		t.Fatal("left before two clean minutes")
	}
	if _, l, _ := h.evaluate(t0.Add(90*time.Second + 2*time.Minute)); !l || h.isDegraded() {
		t.Fatal("did not leave after two clean minutes")
	}
	// Only skipped canaries count as nothing.
	h = &health{}
	h.setCanaries([]Canary{{Skipped: true}, {Skipped: true}})
	if e, _, _ := h.evaluate(t0); e {
		t.Fatal("skipped canaries degraded Core")
	}

	// Core's checks: 30 % (at least 5) failing within a minute while
	// agents report those monitors up.
	h = &health{}
	at := t0
	for i := range 20 {
		h.observe(at, "m"+string(rune('a'+i)), i < 4)
	}
	if e, _, _ := h.evaluate(at); e {
		t.Fatal("4 failures degraded Core (minimum 5)")
	}
	h = &health{}
	for i := range 20 {
		h.observe(at, "m"+string(rune('a'+i)), i < 5)
	}
	if e, _, _ := h.evaluate(at); e {
		t.Fatal("25 % degraded Core")
	}
	h.observe(at, "x1", false)
	h = &health{}
	for i := range 10 {
		h.observe(at.Add(time.Duration(i)*time.Second), "m"+string(rune('a'+i)), i < 5)
	}
	if e, _, n := h.evaluate(at.Add(10 * time.Second)); !e || n != 5 {
		t.Fatalf("50 %% failing did not degrade Core (%d monitors)", n)
	}
	st := h.state()
	if !st.Degraded || st.Checks != 10 || st.Failing != 5 || st.Since == nil {
		t.Fatalf("state %+v", st)
	}
	// Failures older than a minute drop out; healthy checks then clear it.
	later := at.Add(80 * time.Second)
	for i := range 10 {
		h.observe(later, "ok"+string(rune('a'+i)), false)
	}
	h.evaluate(later)
	if !h.isDegraded() {
		t.Fatal("left without two clean minutes")
	}
	if _, l, _ := h.evaluate(later.Add(2 * time.Minute)); !l {
		t.Fatal("did not leave after the failures aged out")
	}
	// Canary settings.
	for _, c := range []string{"gateway", "public", "1.1.1.1:53", "[2606:4700::1111]:53", "https://example.org/health"} {
		if err := validCanary(c); err != nil {
			t.Errorf("%s: %v", c, err)
		}
	}
	for _, c := range []string{"", "1.1.1.1", "host:0", "ftp://x", "https://"} {
		if validCanary(c) == nil {
			t.Errorf("accepted canary %q", c)
		}
	}
	if !slices.Equal(DefaultCanaries, []string{"gateway", "1.1.1.1:53", "9.9.9.9:53", "public"}) {
		t.Fatal("default canaries changed")
	}
}
