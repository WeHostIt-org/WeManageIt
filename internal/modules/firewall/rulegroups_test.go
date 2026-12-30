package firewall

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"wemanageit/internal/agentprotocol"
	"wemanageit/internal/fwrules"
	"wemanageit/internal/modules/approvals"
	"wemanageit/internal/platform"
)

// groupFixture has three Servers, each with an agent of its own, and one
// group that a test fills.
type groupFixture struct {
	*rulesFixture
	envs   []string
	agents map[string]*fakeAgent
	groups []HostGroup
}

func newGroupFixture(t *testing.T) *groupFixture {
	f := &groupFixture{rulesFixture: newRulesFixture(t), agents: map[string]*fakeAgent{}}
	f.agents["agent-1"], f.envs = f.agent, []string{f.env}
	for _, n := range []string{"2", "3"} {
		id := platform.ID()
		for _, q := range []string{`INSERT INTO environments(id,name,endpoint) VALUES('` + id + `','web-` + n + `','agent://agent-` + n + `')`,
			`INSERT INTO host_management(environment_id,enabled) VALUES('` + id + `',true)`, `INSERT INTO agents(id) VALUES('agent-` + n + `')`} {
			if _, err := f.m.DB.Exec(f.ctx, q); err != nil {
				t.Fatal(err)
			}
		}
		f.agents["agent-"+n], f.envs = &fakeAgent{writable: true}, append(f.envs, id)
	}
	m := f.m
	m.State = func(_ context.Context, agent string, _ agentprotocol.FirewallStateRequest) (agentprotocol.FirewallState, error) {
		st := baseState()
		st.CheckedAt, st.Managed = m.now(), f.agents[agent].managed()
		if agent == "agent-3" {
			st.Rules[0].Ports = "2222"
		}
		return st, nil
	}
	m.Apply = func(_ context.Context, agent string, in agentprotocol.FirewallApplyRequest) (agentprotocol.FirewallApplyResult, error) {
		return f.agents[agent].apply(in, m.now()), nil
	}
	m.Confirm = func(_ context.Context, agent string, in agentprotocol.FirewallChangeRequest) (agentprotocol.FirewallChangeResult, error) {
		a := f.agents[agent]
		if a.cutOff {
			return agentprotocol.FirewallChangeResult{}, errors.New("Server offline")
		}
		a.pending, a.confirmed = nil, in.ChangeID
		return agentprotocol.FirewallChangeResult{State: agentprotocol.ChangeConfirmed}, nil
	}
	m.HostGroups = func(context.Context) ([]HostGroup, error) { return f.groups, nil }
	f.enable()
	f.setSettings(func(s *Settings) { s.RuleApproval = "never" })
	return f
}

func (f *groupFixture) set(t *testing.T, id string) RuleSet {
	t.Helper()
	_, body := f.as(f.operator, "GET", "/api/firewall/rulesets", nil)
	var sets []RuleSet
	_ = json.Unmarshal(body, &sets)
	for _, s := range sets {
		if s.ID == id {
			return s
		}
	}
	t.Fatalf("no rule set %s: %s", id, body)
	return RuleSet{}
}

func (f *groupFixture) save(t *testing.T, name string, in RuleSetInput, id string, want int) RuleSet {
	t.Helper()
	in.Name, in.Ruleset = name, defaultDeny(t)
	method, path := "POST", "/api/firewall/rulesets"
	if id != "" {
		method, path = "PUT", path+"/"+id
	}
	code, body := f.as(f.operator, method, path, in)
	if code != want {
		t.Fatalf("save %s: %d %s", name, code, body)
	}
	var s RuleSet
	_ = json.Unmarshal(body, &s)
	return s
}

// TestRuleSetGroups: a rule set bound to a group is every member's, those
// who join later included; a Server bound by hand keeps its own, and
// nothing is changed on any Server.
func TestRuleSetGroups(t *testing.T) {
	f := newGroupFixture(t)
	g, other := HostGroup{ID: platform.ID(), Name: "Web", Servers: f.envs[:2]}, HostGroup{ID: platform.ID(), Name: "All", Servers: append([]string{platform.ID()}, f.envs...)}
	f.groups = []HostGroup{g, other}
	web := f.save(t, "Web Rules", RuleSetInput{Servers: []string{}, Groups: &[]string{g.ID}}, "", 201)
	if len(web.Servers) != 2 || web.Servers[0].GroupID != g.ID || len(web.Groups) != 1 || web.Groups[0].Servers != 2 || web.Groups[0].Elsewhere != 0 {
		t.Fatalf("%+v", web)
	}
	// By hand wins over the group.
	own := f.save(t, "Own Rules", RuleSetInput{Servers: []string{f.envs[1]}}, "", 201)
	if web = f.set(t, web.ID); len(web.Servers) != 1 || web.Groups[0].Elsewhere != 1 {
		t.Fatalf("%+v", web)
	}
	// A second group: only who is not in the first gets its rule set.
	f.advance(time.Minute)
	all := f.save(t, "All Rules", RuleSetInput{Groups: &[]string{other.ID}}, "", 201)
	if len(all.Servers) != 1 || all.Servers[0].EnvironmentID != f.envs[2] || all.Groups[0].Servers != 3 || all.Groups[0].Elsewhere != 2 {
		t.Fatalf("%+v", all)
	}
	// Letting go of the Server gives it back to its group, and one that
	// joins gets the rule set by itself.
	f.save(t, "Own Rules", RuleSetInput{Servers: []string{}, Version: own.Version}, own.ID, 200)
	f.groups[0].Servers = f.envs
	if err := f.m.syncGroups(f.ctx); err != nil {
		t.Fatal(err)
	}
	if web = f.set(t, web.ID); len(web.Servers) != 3 {
		t.Fatalf("%+v", web)
	}
	// Saving without groups keeps them; a bound rule set is not archived.
	web = f.save(t, "Web Rules", RuleSetInput{Servers: []string{}, Version: web.Version}, web.ID, 200)
	if len(web.Groups) != 1 || len(web.Servers) != 3 {
		t.Fatalf("%+v", web)
	}
	if code, _ := f.as(f.operator, "POST", "/api/firewall/rulesets/"+web.ID+"/archive", nil); code != 409 {
		t.Fatalf("archived while bound: %d", code)
	}
	// Groups need execute access to every Server in them.
	if code, _ := f.as(f.outsider, "POST", "/api/firewall/rulesets", RuleSetInput{Name: "X", Ruleset: defaultDeny(t), Groups: &[]string{g.ID}}); code != 403 {
		t.Fatalf("outsider bound a group: %d", code)
	}
	if code, body := f.as(f.outsider, "GET", "/api/firewall/rulesets/groups", nil); code != 200 || strings.TrimSpace(string(body)) != "[]" {
		t.Fatalf("outsider sees %d %s", code, body)
	}
	// The group is gone: so is its binding.
	f.groups = f.groups[1:]
	if err := f.m.syncGroups(f.ctx); err != nil {
		t.Fatal(err)
	}
	if web = f.set(t, web.ID); len(web.Servers) != 0 || len(web.Groups) != 0 {
		t.Fatalf("%+v", web)
	}
	for _, a := range f.agents {
		if len(a.applied) != 0 {
			t.Fatal("binding changed a Server")
		}
	}
}

// TestRuleSetBatch: one request changes several Servers one after the
// other, and stops where a change is not confirmed.
func TestRuleSetBatch(t *testing.T) {
	f := newGroupFixture(t)
	changeHook = func(m *Module, id string) {
		f.launched = append(f.launched, id)
		ctx, cancel := context.WithTimeout(f.ctx, 300*time.Millisecond)
		defer cancel()
		_ = m.runChange(ctx, id)
	}
	set := f.save(t, "Web Rules", RuleSetInput{Servers: f.envs}, "", 201)
	base := "/api/firewall/rulesets/" + set.ID + "/apply"
	preview := func() BatchPreview {
		t.Helper()
		code, body := f.as(f.operator, "POST", base+"/preview", BatchInput{})
		var p BatchPreview
		if _ = json.Unmarshal(body, &p); code != 200 {
			t.Fatalf("preview %d %s", code, body)
		}
		return p
	}
	apply := func(p BatchPreview, mut func(*BatchInput)) (int, []Change, string) {
		t.Helper()
		in := BatchInput{Digest: p.Digest, ConfirmRuleSet: p.ConfirmRuleSet}
		for _, i := range p.Items {
			in.Servers = append(in.Servers, i.EnvironmentID)
		}
		if mut != nil {
			mut(&in)
		}
		code, body := f.as(f.operator, "POST", base, in)
		var out []Change
		_ = json.Unmarshal(body, &out)
		return code, out, string(body)
	}
	states := func(batch string) string {
		t.Helper()
		var s string
		if err := f.m.DB.QueryRow(f.ctx, `SELECT string_agg(server_name||' '||state,', ' ORDER BY batch_pos) FROM fw_rule_applications WHERE batch::text=$1`, batch).Scan(&s); err != nil {
			t.Fatal(err)
		}
		return s
	}
	p := preview()
	if p.Ready != 3 || p.Items[0].Server != "web-1" || p.Items[2].Preview == nil {
		t.Fatalf("%+v", p)
	}
	if code, _, _ := apply(p, func(in *BatchInput) { in.Digest = "x" }); code != 409 {
		t.Fatalf("another digest: %d", code)
	}
	if code, _, _ := apply(p, func(in *BatchInput) { in.ConfirmRuleSet = "Web" }); code != 400 {
		t.Fatalf("another name: %d", code)
	}
	if code, _ := f.as(f.viewer, "POST", base, BatchInput{Servers: f.envs, Digest: p.Digest, ConfirmRuleSet: p.ConfirmRuleSet}); code != 409 {
		t.Fatalf("a viewer: %d", code)
	}
	if f.stepUps != 0 || len(f.launched) != 0 {
		t.Fatal("a refused request went on")
	}
	// The second Server is cut off after the change: the third never starts.
	f.agents["agent-2"].cutOff = true
	code, list, body := apply(p, nil)
	if code != 202 || len(list) != 3 || f.stepUps != 1 {
		t.Fatalf("%d %s", code, body)
	}
	batch := list[0].Batch
	if got := states(batch); got != "web-1 confirmed, web-2 confirming, web-3 queued" {
		t.Fatal(got)
	}
	f.agents["agent-2"].expire(f.m.now())
	f.advance(3 * time.Minute)
	f.m.settleChanges(f.ctx)
	if got := states(batch); got != "web-1 confirmed, web-2 rolled_back, web-3 cancelled" {
		t.Fatal(got)
	}
	if len(f.agents["agent-3"].applied) != 0 {
		t.Fatal("the third Server was changed")
	}
	// Again: only what is not done yet, and this time after an approval that
	// covers all of them.
	f.agents["agent-2"].cutOff = false
	f.setSettings(func(s *Settings) { s.RuleApproval = "always" })
	p = preview()
	if p.Ready != 2 || !p.NeedsApproval {
		t.Fatalf("%+v", p)
	}
	code, list, body = apply(p, nil)
	if code != 202 || list[0].State != "approval" || list[1].ApprovalID != "approval-1" || f.approval == nil || !strings.Contains(f.approval.Description, "web-2, web-3") {
		t.Fatalf("%d %s %+v", code, body, f.approval)
	}
	a := approvals.Approval{ID: "approval-1", RunID: f.approval.RunID, State: "approved", Responder: "ann"}
	if ok, _ := f.m.ChangeApprovalPermit(f.ctx, a, f.viewer); ok {
		t.Fatal("a viewer may answer")
	}
	f.m.ChangeApprovalResolved(f.ctx, a)
	if got := states(list[0].Batch); got != "web-2 confirmed, web-3 confirmed" {
		t.Fatal(got)
	}
	if p = preview(); p.Ready != 0 || len(p.Items) != 0 {
		t.Fatalf("%+v", p)
	}
	// Cancelling one that waits cancels the rest and closes the approval.
	set = f.set(t, set.ID)
	rs := set.Ruleset
	rs.Rules = append(rs.Rules, fwrules.Rule{ID: "web", Direction: fwrules.In, Action: fwrules.Accept, Proto: fwrules.TCP, Ports: []fwrules.PortRange{{From: 443, To: 443}}})
	if code, b := f.as(f.operator, "PUT", "/api/firewall/rulesets/"+set.ID, RuleSetInput{Name: set.Name, Ruleset: rs, Servers: f.envs, Version: set.Version}); code != 200 {
		t.Fatalf("%d %s", code, b)
	}
	_, list, _ = apply(preview(), nil)
	if code, b := f.as(f.operator, "POST", "/api/firewall/changes/"+list[1].ID+"/rollback", nil); code != 200 {
		t.Fatalf("%d %s", code, b)
	}
	if got := states(list[0].Batch); got != "web-1 cancelled, web-2 cancelled, web-3 cancelled" || len(f.closed) != 1 || f.closed[0] != list[0].ID {
		t.Fatal(got, f.closed)
	}
}

// TestRuleEngines: a rule set for another engine needs an agent that can
// write it, does not switch engines in place, and warns when a rule that
// kept SSH open goes away.
func TestRuleEngines(t *testing.T) {
	f := newGroupFixture(t)
	rs := fwrules.Ruleset{Engine: fwrules.UFW, Rules: []fwrules.Rule{{ID: "ssh", Direction: fwrules.In, Action: fwrules.Accept, Proto: fwrules.TCP, Ports: []fwrules.PortRange{{From: 22, To: 22}}}}}
	set := f.createSet("UFW Rules", rs)
	if code, _, body := f.preview(ChangeInput{}); code != 409 || !strings.Contains(string(body), "UFW is not in use") {
		t.Fatalf("%d %s", code, body)
	}
	state := f.m.State
	f.m.State = func(ctx context.Context, agent string, in agentprotocol.FirewallStateRequest) (agentprotocol.FirewallState, error) {
		st, err := state(ctx, agent, in)
		st.Managed.Engines = []string{"", fwrules.UFW, "bogus"}
		if st.Managed.Ruleset != nil {
			st.Managed.Engine = st.Managed.Ruleset.Engine
		}
		return st, err
	}
	f.advance(time.Minute)
	_, p, body := f.preview(ChangeInput{})
	if p.Engine != fwrules.UFW || !strings.Contains(p.Script, fwrules.UFWBefore) || p.ConfirmMode != "auto" {
		t.Fatalf("%s", body)
	}
	if code, c, body := f.request(p); code != 202 || f.m.runChange(f.ctx, c.ID) != nil || f.change(c.ID).State != "confirmed" {
		t.Fatalf("%d %s", code, body)
	}
	// Without the SSH rule UFW's own rules decide.
	rs.Rules[0].Ports[0] = fwrules.PortRange{From: 443, To: 443}
	set = f.set(t, set.ID)
	save := func(rs fwrules.Ruleset) {
		t.Helper()
		if code, b := f.as(f.operator, "PUT", "/api/firewall/rulesets/"+set.ID, RuleSetInput{Name: set.Name, Ruleset: rs, Servers: []string{f.env}, Version: set.Version}); code != 200 {
			t.Fatalf("%d %s", code, b)
		}
		set = f.set(t, set.ID)
		f.advance(time.Minute)
	}
	save(rs)
	_, p, body = f.preview(ChangeInput{})
	if p.ConfirmMode != "manual" || !p.Broad || !strings.Contains(strings.Join(p.Warnings, " "), "goes away") {
		t.Fatalf("%s", body)
	}
	_, p, body = f.preview(ChangeInput{Kind: "remove"})
	if p.ConfirmMode != "manual" || !strings.Contains(p.Script, "reload UFW") {
		t.Fatalf("%s", body)
	}
	rs.Engine = ""
	save(rs)
	if code, _, body := f.preview(ChangeInput{}); code != 409 || !strings.Contains(string(body), "Remove them first") {
		t.Fatalf("%d %s", code, body)
	}
}

// TestCompareRules lines up what each Server has, whatever the engine.
func TestCompareRules(t *testing.T) {
	f := newGroupFixture(t)
	for _, env := range f.envs[:3] {
		if code, b := f.as(f.operator, "POST", "/api/environments/"+env+"/firewall/refresh", nil); code != 200 {
			t.Fatalf("%d %s", code, b)
		}
	}
	f.groups = []HostGroup{{ID: platform.ID(), Name: "All", Servers: f.envs}}
	for _, q := range []string{"servers=" + strings.Join(f.envs, ","), "group=" + f.groups[0].ID} {
		code, body := f.as(f.viewer, "GET", "/api/firewall/rulesets/compare?"+q, nil)
		var c RuleComparison
		_ = json.Unmarshal(body, &c)
		if code != 200 || len(c.Servers) != 3 || c.Different != 2 || c.Same != 1 {
			t.Fatalf("%d %s", code, body)
		}
		if r := c.Rows[0]; r.Same || r.Rule.Ports != "22" || len(r.Servers) != 2 || r.Editable {
			t.Fatalf("%+v", r)
		}
		if r := c.Rows[2]; !r.Same || r.Rule.Source != "203.0.113.9" {
			t.Fatalf("%+v", r)
		}
	}
	if code, _ := f.as(f.outsider, "GET", "/api/firewall/rulesets/compare?servers="+strings.Join(f.envs, ","), nil); code != 400 {
		t.Fatalf("outsider %d", code)
	}
	a, b := agentprotocol.FirewallRule{Engine: "nftables", Chain: "DOCKER", Native: "x", Packets: 4}, agentprotocol.FirewallRule{Engine: "nftables", Table: "wmi_managed", Native: "y"}
	c := compare([]ComparedServer{{ID: "1", State: "ok"}, {ID: "2", State: "ok"}, {ID: "3", State: "error"}}, map[string][]agentprotocol.FirewallRule{"1": {a, b}, "2": {{Engine: "nftables", Chain: "DOCKER", Native: "x", Packets: 9}}}, nil)
	if len(c.Rows) != 2 || !c.Rows[0].Editable || c.Rows[0].Same || !c.Rows[1].Same || !c.Rows[1].Generated {
		t.Fatalf("%+v", c.Rows)
	}
}
