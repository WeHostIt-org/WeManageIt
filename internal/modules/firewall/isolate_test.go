package firewall

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"wemanageit/internal/agentprotocol"
	"wemanageit/internal/fwrules"
	"wemanageit/internal/modules/approvals"
)

// TestIsolate cuts a Server off through approval and confirmation, keeps
// its rules for later, tells when the isolation is gone, and brings the
// rules back when the Server is released.
func TestIsolate(t *testing.T) {
	f := newRulesFixture(t)
	f.enable()
	state := f.m.State
	var keep []fwrules.Probe
	f.m.State = func(ctx context.Context, agent string, in agentprotocol.FirewallStateRequest) (agentprotocol.FirewallState, error) {
		st, err := state(ctx, agent, in)
		if st.Managed != nil {
			st.Managed.Keep = keep
		}
		return st, err
	}
	web, _ := fwrules.Normalize(fwrules.Ruleset{InputPolicy: fwrules.Accept, Rules: []fwrules.Rule{{ID: "telnet", Direction: fwrules.In, Action: fwrules.Drop, Proto: fwrules.TCP, Ports: []fwrules.PortRange{{From: 23, To: 23}}}}})
	f.agent.table = &web
	run := func(kind string) Change {
		t.Helper()
		code, p, body := f.preview(ChangeInput{Kind: kind})
		if code != 200 || p.Blocked || !p.NeedsApproval || p.ConfirmRuleSet != kind {
			t.Fatalf("%s: preview %d %s", kind, code, body)
		}
		code, c, body := f.request(p)
		if code != 202 || c.State != "approval" {
			t.Fatalf("%s: request %d %s", kind, code, body)
		}
		f.m.ChangeApprovalResolved(f.ctx, approvals.Approval{ID: "approval-1", RunID: c.ID, State: "approved", Responder: "ann"})
		if err := f.m.runChange(f.ctx, c.ID); err != nil {
			t.Fatal(kind, err)
		}
		if c = f.change(c.ID); c.State != "confirmed" {
			t.Fatalf("%s: %+v", kind, c)
		}
		return c
	}
	if code, _, body := f.preview(ChangeInput{Kind: "isolate"}); code != 409 || !strings.Contains(string(body), "upgrade") {
		t.Fatalf("an old agent: %d %s", code, body)
	}
	keep = []fwrules.Probe{{Name: "The agent's connection to Core (192.0.2.1)", Direction: fwrules.Out, Proto: fwrules.TCP, Remote: "192.0.2.1", Port: 443}}
	if code, _, _ := f.preview(ChangeInput{Kind: "release"}); code != 409 {
		t.Fatalf("release without isolation: %d", code)
	}
	// A change freeze does not stop it.
	f.gate = errors.New("a change freeze")
	run("isolate")
	last := f.agent.applied[len(f.agent.applied)-1]
	if !last.Cut || f.agent.table.InputPolicy != fwrules.Drop || f.agent.table.ForwardPolicy != fwrules.Drop {
		t.Fatalf("applied %+v", last)
	}
	view := func() (v ManagedView) {
		t.Helper()
		code, b := f.as(f.operator, "GET", "/api/environments/"+f.env+"/firewall/managed", nil)
		if code != 200 || json.Unmarshal(b, &v) != nil {
			t.Fatal(code, string(b))
		}
		return v
	}
	if v := view(); v.Drift != DriftIsolated || v.Isolation == nil || v.Isolation.By != "olga" {
		t.Fatalf("view %+v", v)
	}
	if code, _, body := f.preview(ChangeInput{Kind: "remove"}); code != 409 || !strings.Contains(string(body), "release it first") {
		t.Fatalf("another change: %d %s", code, body)
	}
	// The Server restarted: its table is gone.
	isolated := f.agent.table
	f.agent.table = nil
	read := func() {
		t.Helper()
		srv, err := f.m.targetOf(f.ctx, f.env)
		if err != nil || f.m.read(f.ctx, srv) != nil {
			t.Fatal("read", err)
		}
	}
	read()
	if e, ok := f.raised["firewall-isolation:"+f.env]; !ok || e.Level != "critical" {
		t.Fatalf("raised %+v", f.raised)
	}
	f.agent.table = isolated
	read()
	if !f.resolved["firewall-isolation:"+f.env] {
		t.Fatal("still raised")
	}
	run("release")
	if fwrules.Digest(f.agent.table) != fwrules.Digest(&web) {
		t.Fatalf("released to %+v", f.agent.table)
	}
	if v := view(); v.Isolation != nil || v.Drift != DriftUnmanaged {
		t.Fatalf("released view %+v", v)
	}
}
