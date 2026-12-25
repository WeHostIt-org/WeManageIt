package netquality

import (
	"fmt"
	"slices"
	"testing"
	"time"

	"wemanageit/internal/agentprotocol"
)

func servers(n int) []string {
	out := make([]string, n)
	for i := range out {
		out[i] = fmt.Sprintf("00000000-0000-4000-8000-%012d", i)
	}
	return out
}

func TestMesh(t *testing.T) {
	for n, want := range map[int]int{0: 0, 1: 0, 2: 1, 3: 3, 10: 45, 40: 780} {
		if got, total := Mesh(Full, servers(n), nil, nil, 1000); len(got) != want || total != want {
			t.Errorf("full mesh of %d: %d pairs of %d", n, len(got), total)
		}
	}
	// Past the limit: exactly the limit, every server in it, always the same.
	many := servers(100)
	got, total := Mesh(Full, many, nil, nil, 250)
	if len(got) != 250 || total != 4950 {
		t.Fatalf("%d of %d", len(got), total)
	}
	seen, twice := map[string]int{}, map[Pair]bool{}
	for _, p := range got {
		if p.A >= p.B || twice[p] {
			t.Fatalf("pair %v", p)
		}
		twice[p] = true
		seen[p.A]++
		seen[p.B]++
	}
	if len(seen) != 100 {
		t.Fatalf("only %d servers are measured", len(seen))
	}
	shuffled := slices.Clone(many)
	slices.Reverse(shuffled)
	if again, _ := Mesh(Full, shuffled, nil, nil, 250); !slices.Equal(got, again) {
		t.Fatal("the sample depends on the order")
	}
	// One more server leaves most pairs alone.
	more, _ := Mesh(Full, servers(101), nil, nil, 250)
	same := 0
	for _, p := range more {
		if twice[p] {
			same++
		}
	}
	if same < 220 {
		t.Fatalf("one more server kept only %d pairs", same)
	}
	if got, _ := Mesh(Full, many, nil, nil, 10); len(got) != 10 {
		t.Fatalf("limit below the ring: %d", len(got))
	}
	s := servers(5)
	if got, _ := Mesh(Hub, s, s[:2], nil, 100); len(got) != 7 {
		t.Fatalf("two hubs of five: %v", got)
	}
	if got, _ := Mesh(Custom, s, nil, []Pair{{s[0], s[1]}, {s[1], s[0]}, {s[2], s[2]}, {s[0], "gone"}}, 100); len(got) != 1 {
		t.Fatalf("custom: %v", got)
	}
}

func TestFit(t *testing.T) {
	rates := []rate{{5, 5}, {10, 5}}
	if fit(rates, 20) || rates[0].interval != 5 {
		t.Fatal("slowed within the limit")
	}
	rates = make([]rate, 40)
	for i := range rates {
		rates[i] = rate{5, 10}
	}
	if !fit(rates, 20) {
		t.Fatal("not slowed")
	}
	sum := 0.0
	for _, r := range rates {
		sum += float64(r.count) / float64(r.interval)
	}
	if sum > 20 || rates[0].interval != 20 {
		t.Fatalf("%.1f packets a second, every %d s", sum, rates[0].interval)
	}
	rates = make([]rate, 400)
	for i := range rates {
		rates[i] = rate{5, 20}
	}
	fit(rates, 20)
	if rates[0].interval != 60 || rates[0].count != 3 {
		t.Fatalf("%+v", rates[0])
	}
}

func TestJudge(t *testing.T) {
	lim := limits{rtt: 100, loss: 25, jitter: 50, breaches: 3, recoveries: 2, capture: true}
	good, lost, slow := moment{5, 5, 1000, 2000, 100}, moment{Sent: 5}, moment{5, 5, 1000, 200000, 100}
	run := func(l *link, list ...moment) string {
		for _, r := range list {
			l.judge(r, lim, time.Now())
		}
		return l.state
	}
	l := &link{state: Unknown}
	if run(l, lost, lost) != Unknown || run(l, lost) != Unreachable || l.pathDue != "" {
		t.Fatalf("never answered: %+v", l)
	}
	if run(l, good) != OK {
		t.Fatalf("first answer: %+v", l)
	}
	// One lost round, or two slow ones, change nothing.
	if run(l, lost, good, good, good, good, good, slow, slow, good) != OK {
		t.Fatalf("flapped: %+v", l)
	}
	l.recent = nil
	if run(l, slow, slow, slow) != Degraded || l.pathDue != "degraded" {
		t.Fatalf("slow: %+v", l)
	}
	if run(l, lost, lost, lost) != Down {
		t.Fatalf("silent: %+v", l)
	}
	l.pathDue = ""
	if run(l, good) != Down || run(l, good) != OK || l.pathDue != "recovered" {
		t.Fatalf("recovery: %+v", l)
	}
	// Steady loss under a whole round is found over the last ten rounds.
	lim.loss = 5
	l = &link{state: OK, answered: true}
	partly := moment{5, 4, 1000, 2000, 100}
	if run(l, partly, partly, partly) != Degraded {
		t.Fatalf("loss: %+v", l)
	}
}

func TestBucketAndSane(t *testing.T) {
	b := &bucket{}
	b.add(agentprotocol.NetMeshRound{Sent: 5, Received: 5, MinUs: 10, AvgUs: 20, P50Us: 20, P95Us: 40, MaxUs: 50, JitterUs: 4})
	b.add(agentprotocol.NetMeshRound{Sent: 5})
	b.add(agentprotocol.NetMeshRound{Sent: 5, Received: 5, MinUs: 5, AvgUs: 40, P50Us: 40, P95Us: 60, MaxUs: 90, JitterUs: 8})
	if b.sent != 15 || b.received != 10 || b.min != 5 || b.max != 90 || b.p50 != 30 || b.p95 != 50 {
		t.Fatalf("%+v", b)
	}
	for _, r := range []agentprotocol.NetMeshRound{{Sent: 0}, {Sent: 5, Received: 6}, {Sent: 21}, {Sent: 5, Received: 1, MinUs: 5, P50Us: 4, P95Us: 6, MaxUs: 7}, {Sent: 5, Received: 1, MaxUs: 1 << 30}, {Sent: 5, JitterUs: -1}} {
		if sane(r) {
			t.Errorf("believed %+v", r)
		}
	}
}

func TestEvents(t *testing.T) {
	bad := func(id, source, target, state string) troubled {
		return troubled{id: id, group: "g", groupName: "G", source: source, sourceName: source, target: target, targetName: target, state: state, recent: []moment{{Sent: 5}}}
	}
	measured := map[string]int{"g:a": 4, "g:b": 4, "g:c": 4, "g:d": 4, "g:e": 4}
	// Server a is cut off: its links, both ways, are one alert.
	list := []troubled{bad("1", "b", "a", Down), bad("2", "c", "a", Down), bad("3", "d", "a", Down), bad("4", "a", "b", Down), bad("5", "a", "c", Down), bad("6", "c", "d", Degraded)}
	got := events(list, measured)
	if len(got) != 2 || got[0].Key != "network_quality:server:g:a" || got[0].Level != "critical" || got[1].Key != "network_quality:link:6" || got[1].Level != "warning" {
		t.Fatalf("%+v", got)
	}
	if got = events(list[:2], measured); len(got) != 2 || got[0].Key != "network_quality:link:1" {
		t.Fatalf("%+v", got)
	}
}

func TestGroupInput(t *testing.T) {
	s := servers(3)
	base := func(change func(*GroupInput)) GroupInput {
		in := GroupInput{Name: "Sites", Members: s}
		change(&in)
		return in
	}
	g, msg := base(func(*GroupInput) {}).group()
	if msg != "" || g.Method != "icmp" || g.IntervalSeconds != 15 || g.Count != 5 || g.MaxLinks != 200 || !g.Alerts || !g.Enabled || g.WarnLoss != 5 {
		t.Fatalf("%s %+v", msg, g)
	}
	big := 1401
	for name, change := range map[string]func(*GroupInput){
		"interval": func(in *GroupInput) { in.IntervalSeconds = 4 }, "count": func(in *GroupInput) { in.Count = 21 }, "size": func(in *GroupInput) { in.Size = &big },
		"links": func(in *GroupInput) { in.MaxLinks = MaxLinks + 1 }, "no port": func(in *GroupInput) { in.Method = "tcp" }, "method": func(in *GroupInput) { in.Method = "sctp" },
		"nobody": func(in *GroupInput) { in.Members = nil }, "no hub": func(in *GroupInput) { in.Topology = Hub }, "server": func(in *GroupInput) { in.Members = []string{"x"} },
		"loopback":      func(in *GroupInput) { in.Targets = []Target{{"", "127.0.0.1"}} },
		"metadata":      func(in *GroupInput) { in.Targets = []Target{{"", "169.254.169.254"}} },
		"localhost":     func(in *GroupInput) { in.Targets = []Target{{"", "LOCALHOST"}} },
		"odd address":   func(in *GroupInput) { in.Targets = []Target{{"", "2130706433"}} },
		"url":           func(in *GroupInput) { in.Targets = []Target{{"", "http://example.com/"}} },
		"same name":     func(in *GroupInput) { in.Targets = []Target{{"a", "192.0.2.1"}, {"a", "192.0.2.2"}} },
		"paired itself": func(in *GroupInput) { in.Topology, in.Pairs = Custom, []Pair{{s[0], s[0]}} },
	} {
		if _, msg := base(change).group(); msg == "" {
			t.Errorf("%s was accepted", name)
		}
	}
	// Targets come first, then what is left of the limit.
	g.Targets, g.MaxLinks = []Target{{"DNS", "192.0.2.53"}}, 5
	edges, possible := groupEdges(g, s)
	if len(edges) != 5 || possible != 9 || edges[0].external == nil || edges[2].external == nil || edges[3].external != nil {
		t.Fatalf("%d of %d: %+v", len(edges), possible, edges)
	}
}
