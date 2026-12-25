package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"strings"
	"testing"
	"time"

	"wemanageit/internal/agentprotocol"
	"wemanageit/internal/netmesh"
)

func meshPlan(version int, links ...agentprotocol.NetMeshLink) []byte {
	p := agentprotocol.NetMeshPlan{Version: version, Agent: "me", Links: links, Echo: []agentprotocol.NetMeshEcho{}}
	p.Digest = agentprotocol.NetMeshDigest(p)
	b, _ := json.Marshal(p)
	return b
}

func meshOf(i int) agentprotocol.NetMeshLink {
	return agentprotocol.NetMeshLink{ID: fmt.Sprintf("link-%03d", i), Address: "10.0.0.1", Method: "icmp", Interval: 5, Count: 20, Size: 56, TimeoutMs: 1000}
}

// A plan is only run by the agent it is for, whole, and never replaced by
// an older one; links are cut to the agent's own bounds.
func TestMeshPlan(t *testing.T) {
	u := newMesh(&Client{})
	flood := meshOf(1)
	flood.Interval, flood.Count, flood.Size, flood.TimeoutMs = 0, 5000, 60000, 1<<30
	if v, err := u.apply(meshPlan(3, flood), "me"); err != nil || v != 3 {
		t.Fatal(v, err)
	}
	if l := u.links["link-001"].link; l.Interval != 5 || l.Count != 20 || l.Size != 1400 || l.TimeoutMs != 5000 {
		t.Fatalf("%+v", l)
	}
	for _, x := range []struct {
		body []byte
		self string
	}{{meshPlan(4), "other"}, {meshPlan(2), "me"}, {[]byte(strings.Replace(string(meshPlan(4, meshOf(1))), "10.0.0.1", "10.0.0.2", 1)), "me"}, {[]byte("{"), "me"}} {
		if _, err := u.apply(x.body, x.self); err == nil {
			t.Errorf("accepted %s", x.body)
		}
	}
	local, meta, noPort := meshOf(2), meshOf(3), meshOf(4)
	local.Address, meta.Address, noPort.Method = "127.0.0.1", "169.254.169.254", "tcp"
	if _, err := u.apply(meshPlan(5, local, meta, noPort, meshOf(6)), "me"); err != nil || len(u.links) != 1 {
		t.Fatal(err, u.links)
	}
}

// Whatever Core asks, an agent sends at most NetMeshPacketsASecond.
func TestMeshRate(t *testing.T) {
	u := newMesh(&Client{})
	links := []agentprotocol.NetMeshLink{}
	for i := range 400 {
		links = append(links, meshOf(i))
	}
	now := time.Now()
	u.now = func() time.Time { return now }
	if _, err := u.apply(meshPlan(1, links...), "me"); err != nil {
		t.Fatal(err)
	}
	sent, seen := 0, map[string]bool{}
	for range 120 {
		now = now.Add(time.Second)
		for _, l := range u.due(now) {
			sent += l.link.Count
			seen[l.link.ID] = true
			l.running = false
		}
	}
	if most := 121 * agentprotocol.NetMeshPacketsASecond; sent > most || sent < most*8/10 {
		t.Fatalf("sent %d packets in 120 s", sent)
	}
	// The budget goes round: no link starves.
	if len(seen) != 400 {
		t.Fatalf("only %d links were measured", len(seen))
	}
}

func TestMeshRounds(t *testing.T) {
	u := newMesh(&Client{})
	now := time.Now()
	u.now = func() time.Time { return now }
	named := meshOf(2)
	named.Address = "probe.example.com"
	if _, err := u.apply(meshPlan(1, meshOf(1), named), "me"); err != nil {
		t.Fatal(err)
	}
	// A name is checked by what it resolves to, by the prober itself.
	u.resolve = func(context.Context, string) ([]netip.Addr, error) {
		return []netip.Addr{netip.MustParseAddr("169.254.169.254")}, nil
	}
	if r := u.round(t.Context(), u.links["link-002"].link); r.Error == "" {
		t.Fatalf("a name that resolves to a metadata address was probed: %+v", r)
	}
	u.measure = func(context.Context, netmesh.Spec) ([]time.Duration, error) {
		return []time.Duration{time.Millisecond, 3 * time.Millisecond}, nil
	}
	r := u.round(t.Context(), u.links["link-001"].link)
	if r.Sent != 20 || r.Received != 2 || r.MaxUs != 3000 {
		t.Fatalf("%+v", r)
	}
	var posts []agentprotocol.NetMeshResults
	fail := true
	u.post = func(_ context.Context, in agentprotocol.NetMeshResults) (agentprotocol.NetMeshResultsReply, error) {
		if fail {
			return agentprotocol.NetMeshResultsReply{}, errors.New("offline")
		}
		posts = append(posts, in)
		return agentprotocol.NetMeshResultsReply{Plan: 1}, nil
	}
	old := r
	old.At = now.Add(-2 * time.Hour)
	u.record(u.links["link-001"], old)
	u.record(u.links["link-001"], r)
	u.flush(t.Context())
	fail = false
	u.flush(t.Context())
	if len(posts) != 1 || len(posts[0].Rounds) != 1 || posts[0].Plan != 1 || len(u.pending) != 0 {
		t.Fatalf("%+v", posts)
	}
	u.flush(t.Context())
	if len(posts) != 1 {
		t.Fatal("posted nothing new")
	}
	now = now.Add(time.Minute)
	u.flush(t.Context())
	if len(posts) != 2 {
		t.Fatal("no heartbeat")
	}
	u.trace = func(_ context.Context, a netip.Addr) agentprotocol.NetMeshPath {
		return agentprotocol.NetMeshPath{Address: a.String()}
	}
	if p, err := u.path(t.Context(), []byte(`{"link":"link-001"}`)); err != nil || p.Address != "10.0.0.1" {
		t.Fatal(p, err)
	}
	// Core cannot have a path taken to anywhere it likes.
	if _, err := u.path(t.Context(), []byte(`{"link":"10.0.0.9"}`)); err == nil {
		t.Fatal("traced a link that is not in the plan")
	}
	if err := (&Client{}).meshTask(t.Context(), agentprotocol.Task{Kind: agentprotocol.NetMeshPlanTask}, nil); err == nil || !strings.Contains(err.Error(), "-network-probes") {
		t.Fatal(err)
	}
}
