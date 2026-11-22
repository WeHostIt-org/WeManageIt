package actions

import (
	"context"
	"errors"
	"strings"
	"testing"

	"wemanageit/internal/agentprotocol"
	"wemanageit/internal/platform"
)

func TestWaiverBinding(t *testing.T) {
	w := HostWaiver{Enabled: true, Version: 4, ScriptSHA256: "abc"}
	if !waiverMatches(w, false, "manual", 4, "abc") || !waiverMatches(w, false, "schedule", 4, "abc") {
		t.Error("the waiver does not cover its own version")
	}
	for name, ok := range map[string]bool{
		"another version":  waiverMatches(w, false, "manual", 5, "abc"),
		"another script":   waiverMatches(w, false, "manual", 4, "abd"),
		"a draft test":     waiverMatches(w, true, "test", 4, "abc"),
		"a Procedure step": waiverMatches(w, false, "step", 4, "abc"),
		"turned off":       waiverMatches(HostWaiver{}, false, "manual", 4, "abc"),
		// Deploying clears the row; an old row for an earlier version
		// never covers the new one either.
		"after a deploy": waiverMatches(HostWaiver{Enabled: true, Version: 3, ScriptSHA256: "abc"}, false, "manual", 4, "abc"),
	} {
		if ok {
			t.Errorf("%s ran without approval", name)
		}
	}
}

func TestOnlySchedulesUseTheWaiver(t *testing.T) {
	w := HostWaiver{Enabled: true, Version: 1, ScriptSHA256: "abc"}
	sched := automatedTrigger(platform.WithChangeOrigin(context.Background(), platform.OriginSchedule))
	auto := automatedTrigger(platform.WithChangeOrigin(context.Background(), platform.OriginAutomation))
	if sched != "schedule" || !waiverMatches(w, false, sched, 1, "abc") {
		t.Errorf("a Schedule occurrence: %s", sched)
	}
	if auto != "automation" || waiverMatches(w, false, auto, 1, "abc") || waiverMatches(w, false, automatedTrigger(context.Background()), 1, "abc") {
		t.Errorf("a route or trigger ran without approval: %s", auto)
	}
}

func TestApprovalNamesScriptAndEveryTarget(t *testing.T) {
	s := hostStart{ActionID: "act", WorkspaceID: "ws", Name: "Rotate Logs", Runtime: "bash", Version: 7, Host: HostSettings{RunAs: "root"},
		Run: []HostTarget{{ID: srvA, Name: "web-01"}, {ID: srvB, Name: "web-02"}}, Skipped: []HostTarget{{ID: srvC, Name: "edge", Reason: reasonContainer}}}
	u := platform.User{ID: "u1", Username: "ada", Role: "admin"}
	q := approvalRequest(s, u, "run1", "f00d")
	for _, want := range []string{"Rotate Logs", "version 7", "bash", "**root**", "f00d", "web-01, web-02", "Skipped: 1"} {
		if !strings.Contains(q.Description, want) {
			t.Errorf("description lacks %q:\n%s", want, q.Description)
		}
	}
	if q.Kind != HostApprovalKind || q.RunID != "run1" || !q.RequireAuth || !q.DisallowSelf || q.StartedBy.ID != "u1" {
		t.Errorf("request %+v", q)
	}
	s.Host.AllowStarterApproval, s.Host.Approvers, s.Test = true, []string{"ops"}, true
	q = approvalRequest(s, u, "run1", "f00d")
	if q.DisallowSelf || len(q.Groups) != 1 || !strings.Contains(q.Description, "draft") {
		t.Errorf("configured request %+v", q)
	}
}

func TestApprovalMismatchAtResume(t *testing.T) {
	all := map[string]bool{"server:" + srvA + ":write": true, "server:" + srvB + ":write": true, "server:" + srvC + ":write": true, "server:" + srvD + ":write": true}
	m := fakeHost(all)
	admin := platform.User{ID: "u1", Username: "ada", Role: "admin"}
	targets := HostTargets{Fleets: []string{grp1}}
	s, err := m.prepareHost(context.Background(), admin, hostPayload(targets), "ws", "manual")
	if err != nil {
		t.Fatal(err)
	}
	sha := agentprotocol.HostScriptSHA256(s.Source)
	snap := hostSnapshot{ID: "run1", ActionID: "act", Interpreter: "bash", RunAs: s.Host.RunAs, SHA: sha, Version: 3, Targets: s.Host.Targets,
		Digest: targetsDigest(sha, "bash", s.Host.RunAs, s.Run)}
	if run, err := m.checkResume(context.Background(), snap, admin, 3); err != nil || len(run) != len(s.Run) {
		t.Fatalf("unchanged run refused: %v", err)
	}
	if _, err := m.checkResume(context.Background(), snap, admin, 4); err == nil || !strings.Contains(err.Error(), "Version 4 was deployed") {
		t.Errorf("a new deploy: %v", err)
	}
	if _, err := m.checkResume(context.Background(), snap, platform.User{ID: "u1", Role: "operator"}, 3); !errors.Is(err, errHostAdmin) {
		t.Errorf("starter no longer an administrator: %v", err)
	}
	// media-02 turns Host Scripts on while the run waits: it would run on a
	// Server nobody approved.
	states := map[string]HostAgentState{srvA: {Agent: true, Online: true, Enabled: true}, srvB: {Agent: true, Online: true, Enabled: true}, srvC: {Agent: true, Enabled: true, Container: true}}
	m.HostAgents.State = func(_ context.Context, id string) HostAgentState { return states[id] }
	if _, err := m.checkResume(context.Background(), snap, admin, 3); !errors.Is(err, errHostChanged) {
		t.Errorf("a new target: %v", err)
	}
	// The starter lost access to one of them.
	delete(all, "server:"+srvC+":write")
	if _, err := m.checkResume(context.Background(), snap, admin, 3); err == nil || !strings.Contains(err.Error(), "may not manage") {
		t.Errorf("lost access: %v", err)
	}
	// A different script hash than the one approved.
	snap.SHA = "other"
	all["server:"+srvC+":write"] = true
	states[srvA] = HostAgentState{Agent: true, Online: true}
	if _, err := m.checkResume(context.Background(), snap, admin, 3); !errors.Is(err, errHostChanged) {
		t.Errorf("another script: %v", err)
	}
	// Test runs of drafts do not compare the deployed version.
	snap.SHA, snap.Test = sha, true
	if _, err := m.checkResume(context.Background(), snap, admin, 9); err != nil {
		t.Errorf("test run: %v", err)
	}
}
