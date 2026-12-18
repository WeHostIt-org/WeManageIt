package cloud

import (
	"context"
	"strings"
	"testing"
	"time"
)

// TestDecideIac: an IaC pool waits while an autoscale plan or an apply is
// pending, while its state is not indexed or disagrees with Cloud, and
// after a plan for the same change changed nothing; it grows to its least
// size, follows a sustained signal in one step within its limits and
// cooldowns, and scales in only when scale-in is on, the connection allows
// destroying and the person it acts as holds the Destroy right.
func TestDecideIac(t *testing.T) {
	now := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	pending, indexed, settled, destroyRight := false, true, false, false
	level := 90.0
	stateIDs := 0
	m := &Module{Iac: IacHooks{
		Pending: func(context.Context, string) bool { return pending },
		Members: func(context.Context, string, string) ([]string, bool) {
			ids := []string{}
			for i := 0; i < stateIDs; i++ {
				ids = append(ids, "x")
			}
			return ids, indexed
		},
		Settled: func(context.Context, string, string, int, int) bool { return settled },
		Plan: func(context.Context, string, string, string, int, int, string, string) (string, error) {
			return "run", nil
		},
	}}
	m.HasRight = func(_ context.Context, _, right string) bool { return right == DestroyRight && destroyRight }
	m.Samples = func(_ context.Context, servers []string, since time.Time) (map[string][]Sample, error) {
		out := map[string][]Sample{}
		for _, id := range servers {
			for i := 0; i < 15; i++ {
				out[id] = append(out[id], Sample{At: now.Add(-time.Duration(i)*time.Minute - 10*time.Second), CPU: level, Memory: level})
			}
		}
		return out, nil
	}
	p := Pool{Backend: "iac", IacEnvironmentID: "env", IacVariable: "n", MinSize: 1, MaxSize: 4, Metric: "cpu", OutAbove: 75, InBelow: 25, SustainMinutes: 10,
		CooldownOutMinutes: 15, CooldownInMinutes: 60, MaxStep: 2}
	c := Connection{Destroy: true}
	members := []member{{state: "enrolled", env: "s1"}, {state: "enrolled", env: "s2"}}
	ctx := context.Background()

	if d := m.decideIac(ctx, p, c, nil, now); d.action != "out" || d.target != 1 {
		t.Fatalf("below the least %+v", d)
	}
	pending = true
	if d := m.decideIac(ctx, p, c, nil, now); d.action != "none" || !strings.Contains(d.reason, "autoscale plan") {
		t.Fatalf("pending %+v", d)
	}
	pending, indexed = false, false
	if d := m.decideIac(ctx, p, c, nil, now); d.action != "none" || !strings.Contains(d.reason, "indexed") {
		t.Fatalf("not indexed %+v", d)
	}
	indexed, stateIDs = true, 3
	if d := m.decideIac(ctx, p, c, members, now); d.action != "none" || !strings.Contains(d.reason, "agree") {
		t.Fatalf("state and Cloud disagree %+v", d)
	}
	stateIDs = 2
	if d := m.decideIac(ctx, p, c, members, now); d.action != "out" || d.target != 4 || d.count != 2 {
		t.Fatalf("scale out %+v", d)
	}
	settled = true
	if d := m.decideIac(ctx, p, c, members, now); d.action != "none" || !strings.Contains(d.reason, "changed nothing") {
		t.Fatalf("settled %+v", d)
	}
	settled = false
	last := now.Add(-5 * time.Minute)
	p.LastOutAt = &last
	if d := m.decideIac(ctx, p, c, members, now); d.action != "none" || !strings.Contains(d.reason, "last scale-out") {
		t.Fatalf("cooldown %+v", d)
	}
	p.LastOutAt = nil
	p.MaxSize = 2
	if d := m.decideIac(ctx, p, c, members, now); d.action != "none" || !strings.Contains(d.reason, "most servers") {
		t.Fatalf("at the most %+v", d)
	}
	level = 10
	if d := m.decideIac(ctx, p, c, members, now); d.action != "none" || !strings.Contains(d.reason, "Scale-in is off") {
		t.Fatalf("scale-in off %+v", d)
	}
	p.ScaleIn = true
	if d := m.decideIac(ctx, p, c, members, now); d.action != "none" || !strings.Contains(d.reason, "Destroy Cloud Servers") {
		t.Fatalf("scale in without the Destroy right %+v", d)
	}
	destroyRight = true
	if d := m.decideIac(ctx, p, Connection{}, members, now); d.action != "none" || !strings.Contains(d.reason, "does not allow destroying") {
		t.Fatalf("scale in on a connection that does not destroy %+v", d)
	}
	if d := m.decideIac(ctx, p, c, members, now); d.action != "in" || d.target != 1 {
		t.Fatalf("scale in %+v", d)
	}
	stateIDs = 1
	if d := m.decideIac(ctx, p, c, members[:1], now); d.action != "none" || !strings.Contains(d.reason, "least servers") {
		t.Fatalf("at the least %+v", d)
	}
	// Without IaC in the edition nothing is decided.
	if d := (&Module{}).decideIac(ctx, p, c, members, now); d.action != "none" {
		t.Fatalf("no IaC %+v", d)
	}
}

// TestFilterManaged: the Servers tab's IaC filter.
func TestFilterManaged(t *testing.T) {
	list := []Server{{Name: "a", ManagedBy: &IacRef{Environment: "staging"}}, {Name: "b"}}
	if got := filterManaged(list, "managed"); len(got) != 1 || got[0].Name != "a" {
		t.Fatalf("managed %+v", got)
	}
	if got := filterManaged(list, "unmanaged"); len(got) != 1 || got[0].Name != "b" {
		t.Fatalf("unmanaged %+v", got)
	}
	if got := filterManaged(list, ""); len(got) != 2 {
		t.Fatalf("all %+v", got)
	}
	m := &Module{Iac: IacHooks{Managed: func(_ context.Context, provider string, ids []string) map[string]IacRef {
		if provider != "hetzner" || len(ids) != 2 {
			t.Fatalf("asked %s %v", provider, ids)
		}
		return map[string]IacRef{"7": {Environment: "production", EnvironmentID: "env-p"}}
	}}}
	// The badge needs the provider's own label naming the environment:
	// state alone (the repository's word) is not enough.
	servers := []Server{{Provider: "hetzner", ExternalID: "7", Tags: map[string]string{labelEnvironment: "env-p"}}, {Provider: "hetzner"},
		{Provider: "hetzner", ExternalID: "7", Tags: map[string]string{labelEnvironment: "other"}}}
	m.markManaged(context.Background(), servers)
	if servers[0].ManagedBy == nil || servers[0].ManagedBy.Environment != "production" || servers[1].ManagedBy != nil || servers[2].ManagedBy != nil {
		t.Fatalf("marked %+v", servers)
	}
}
