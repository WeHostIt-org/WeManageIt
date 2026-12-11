package firewall

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"wemanageit/internal/modules/crowdsec"
	"wemanageit/internal/platform"
)

// fakeDecisions is a crowdsec.DecisionService that only lists; the
// firewall must never ban or unban through it.
type fakeDecisions struct {
	list    []crowdsec.Decision
	err     error
	changes int
}

func (f *fakeDecisions) ActiveDecisions(_ context.Context, u *platform.User, _ crowdsec.DecisionFilter) ([]crowdsec.Decision, error) {
	if u != nil {
		return nil, errors.New("the firewall filters by person itself")
	}
	return append([]crowdsec.Decision(nil), f.list...), f.err
}

func (f *fakeDecisions) AddDecision(context.Context, platform.User, string, crowdsec.ActionInput) (crowdsec.Request, error) {
	f.changes++
	return crowdsec.Request{}, errors.New("not here")
}

func (f *fakeDecisions) RemoveDecision(context.Context, platform.User, string, crowdsec.ActionInput) (crowdsec.Request, error) {
	f.changes++
	return crowdsec.Request{}, errors.New("not here")
}

func csDecisions(env string) []crowdsec.Decision {
	t0 := time.Date(2026, 12, 1, 11, 0, 0, 0, time.UTC)
	until := t0.Add(4 * time.Hour)
	// Newest first, as ActiveDecisions returns them.
	return []crowdsec.Decision{
		{Source: "env:" + env, EnvironmentID: env, Place: "web-1", ID: 4, Origin: "cscli", Type: "captcha", Scope: "Ip", Value: "198.51.100.4", Scenario: "manual", FirstSeen: t0.Add(3 * time.Minute)},
		{Source: "env:" + env, EnvironmentID: env, Place: "web-1", ID: 3, Origin: "CAPI", Type: "ban", Scope: "Ip", Value: "192.0.2.3", Scenario: "http-probing", FirstSeen: t0.Add(2 * time.Minute)},
		{Source: "env:" + env, EnvironmentID: env, Place: "web-1", ID: 2, Origin: "crowdsec", Type: "ban", Scope: "Range", Value: "203.0.113.0/24", Scenario: "ssh-bf", FirstSeen: t0.Add(time.Minute), Until: &until},
		{Source: "env:" + env, EnvironmentID: env, Place: "web-1", ID: 1, Origin: "crowdsec", Type: "ban", Scope: "Ip", Value: "203.0.113.9", Scenario: "ssh-bf", FirstSeen: t0, Simulated: true},
		{Source: "lapi:x", ConnectionID: "x", Place: "edge", ID: 5, Origin: "crowdsec", Type: "ban", Scope: "Country", Value: "XX", FirstSeen: t0},
	}
}

// TestCrowdSecSource turns active decisions into blocks and ban events,
// leaving out simulated decisions, community blocklists and non-address
// scopes, and never changes a decision.
func TestCrowdSecSource(t *testing.T) {
	fake := &fakeDecisions{list: csDecisions("env-1")}
	src := CrowdSecSource(fake)
	if src.Name() != "crowdsec" {
		t.Fatal(src.Name())
	}
	blocks, err := src.Blocks(context.Background())
	if err != nil || len(blocks) != 2 {
		t.Fatalf("blocks %+v %v", blocks, err)
	}
	if blocks[0].Address != "198.51.100.4" || blocks[0].Detail != "scenario manual (captcha)" || blocks[0].Server != "web-1" {
		t.Fatalf("first block %+v", blocks[0])
	}
	if blocks[1].Address != "203.0.113.0/24" || blocks[1].Until == nil || blocks[1].Since == nil {
		t.Fatalf("range block %+v", blocks[1])
	}
	events, next, err := src.Since(context.Background(), 0, 10)
	if err != nil || len(events) != 2 {
		t.Fatalf("events %+v %v", events, err)
	}
	// Oldest first; the cursor is the newest one's time.
	if events[0].SrcIP != "203.0.113.0/24" || events[1].SrcIP != "198.51.100.4" || events[0].Ref != "cs:env:env-1:2" || events[0].Action != "ban" {
		t.Fatalf("events %+v", events)
	}
	if next != events[1].At.UnixMilli() {
		t.Fatalf("cursor %d", next)
	}
	// From the cursor only the newest comes again (Ref de-duplicates it).
	again, _, _ := src.Since(context.Background(), next, 10)
	if len(again) != 1 || again[0].Ref != "cs:env:env-1:4" {
		t.Fatalf("again %+v", again)
	}
	// A limit keeps the oldest and moves the cursor only that far.
	one, n1, _ := src.Since(context.Background(), 0, 1)
	if len(one) != 1 || one[0].Ref != "cs:env:env-1:2" || n1 != one[0].At.UnixMilli() {
		t.Fatalf("limited %+v %d", one, n1)
	}
	fake.err = errors.New("down")
	if _, err := src.Blocks(context.Background()); err == nil {
		t.Fatal("a failing source must say so")
	}
	if fake.changes != 0 {
		t.Fatal("the firewall changed a CrowdSec decision")
	}
}

// TestCrowdSecBlocksAndEvents registers the source with the module: the
// Blocks tab merges its decisions, the background pull stores its bans
// once, and Recent Events are newest by event time, not by storage order.
func TestCrowdSecBlocksAndEvents(t *testing.T) {
	f := newFixture(t)
	fake := &fakeDecisions{list: csDecisions(f.env)}
	src := CrowdSecSource(fake)
	f.m.AddBlockSource(src)
	f.m.AddEventSource(src)
	code, body := f.call("admin", "GET", "/api/firewall/blocks?source=crowdsec", nil)
	var bv BlocksView
	json.Unmarshal(body, &bv)
	if code != 200 || len(bv.Blocks) != 2 {
		t.Fatalf("blocks %d %s", code, body)
	}
	ok := false
	for _, s := range bv.Sources {
		ok = ok || (s.Name == "crowdsec" && s.OK && s.Blocks == 2)
	}
	if !ok {
		t.Fatalf("sources %+v", bv.Sources)
	}
	f.m.pullSources(f.ctx)
	f.m.pullSources(f.ctx)
	var n int
	f.m.DB.QueryRow(f.ctx, `SELECT count(*) FROM sec_events WHERE source='crowdsec'`).Scan(&n)
	if n != 2 {
		t.Fatalf("%d CrowdSec events stored, want 2", n)
	}
	// An event stored later but that happened earlier comes after the
	// newer ones.
	f.m.Ingest(f.ctx, "host_fw", []Event{{At: time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC), Action: "block", SrcIP: "192.0.2.50", EnvironmentID: f.env}})
	f.m.Ingest(f.ctx, "host_fw", []Event{{At: time.Date(2026, 12, 1, 11, 30, 0, 0, time.UTC), Action: "block", SrcIP: "192.0.2.51", EnvironmentID: f.env}})
	_, body = f.call("admin", "GET", "/api/firewall/events", nil)
	var ev []Event
	json.Unmarshal(body, &ev)
	if len(ev) != 4 {
		t.Fatalf("events %s", body)
	}
	for i := 1; i < len(ev); i++ {
		if ev[i].At.After(ev[i-1].At) {
			t.Fatalf("events not newest first by time: %v then %v", ev[i-1].At, ev[i].At)
		}
	}
	if ev[0].SrcIP != "192.0.2.51" || ev[3].SrcIP != "192.0.2.50" {
		t.Fatalf("order %s", body)
	}
	// Paging continues after the last event shown.
	_, body = f.call("admin", "GET", "/api/firewall/events?limit=2&before="+itoa(ev[1].ID), nil)
	var page []Event
	json.Unmarshal(body, &page)
	if len(page) != 2 || page[0].ID != ev[2].ID || page[1].ID != ev[3].ID {
		t.Fatalf("page %s", body)
	}
}
