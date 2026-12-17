package recovery

import (
	"context"
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"

	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
)

// planFixture adds plan hooks to the fixture: items by "kind:id" with a
// level per person, and Approvals kept in memory.
type planFixture struct {
	*fixture
	items     map[string]string         // kind:id -> name
	levels    map[string]map[string]int // user -> kind:id -> level
	approvals map[string]string         // approval ID -> state
	requests  []PublishRequest
}

type planList struct {
	Plans     []PlanSummary `json:"plans"`
	CanManage bool          `json:"canManage"`
}

func newPlanFixture(t *testing.T) *planFixture {
	f := newFixture(t)
	p := &planFixture{fixture: f, items: map[string]string{
		"action:" + actionID: "Start shop", "credential:" + credID: "Shop database login", "server:" + srvA: "alpha", "server:" + srvB: "bravo",
	}, levels: map[string]map[string]int{}, approvals: map[string]string{}}
	f.m.Items = func(_ context.Context, u platform.User, kind, id string) (Item, bool) {
		name, ok := p.items[kind+":"+id]
		if !ok {
			return Item{}, false
		}
		level := 0
		if u.Role == "admin" {
			level = 2
		} else if l, ok := p.levels[u.ID][kind+":"+id]; ok {
			level = l
		}
		return Item{Name: name, Level: level}, true
	}
	f.m.OpenApproval = func(_ context.Context, q PublishRequest) (string, error) {
		id := platform.ID()
		p.approvals[id] = "waiting"
		p.requests = append(p.requests, q)
		return id, nil
	}
	f.m.ApprovalState = func(_ context.Context, id string) (string, string, error) { return p.approvals[id], "approver", nil }
	f.m.CancelApproval = func(context.Context, string) {}
	f.evaluate()
	return p
}

// policyFor is the backup policy that protects a fixture Server.
func restorePlan(target string) Definition {
	return Definition{Stages: []Stage{{ID: "s1", Name: "Servers", Steps: []Step{
		{ID: "restore", Type: StepRestore, Title: "Restore alpha", Service: "server:" + target, Target: target, Backup: policyFor(target)},
		{ID: "start", Type: StepAction, Title: "Start the shop", Item: actionID, Credential: credID, DependsOn: []string{"restore"}},
	}}}}
}

func policyFor(server string) string {
	if server == srvB {
		return "00000000-0000-0000-0000-0000000000b2"
	}
	return "00000000-0000-0000-0000-0000000000a1"
}

func (p *planFixture) create(who, role string, d Definition) *httptest.ResponseRecorder {
	return p.as(who, role, "POST", "/api/recovery/plans", PlanInput{Name: "Shop", Definition: &d}, tenant.Platform)
}

func TestPlanReferencesFollowRights(t *testing.T) {
	p := newPlanFixture(t)
	p.items["backup-policy:"+policyFor(srvA)] = "Nightly"
	p.items["backup-policy:"+policyFor(srvB)] = "Secret policy"
	p.rights["editor"] = map[string]bool{RightManage: true}
	role := "operator+right:recovery.manage"
	p.levels["editor"] = map[string]int{"action:" + actionID: 2, "credential:" + credID: 1, "server:" + srvA: 2, "backup-policy:" + policyFor(srvA): 2}

	// A Credential the editor may only see cannot be put in a plan.
	if w := p.create("editor", role, restorePlan(srvA)); w.Code != 400 || !strings.Contains(w.Body.String(), "Credential not found") {
		t.Fatalf("a Credential the editor may not use: %d %s", w.Code, w.Body.String())
	}
	// One that does not exist reads the same.
	d := restorePlan(srvA)
	d.Stages[0].Steps[1].Credential = "99999999-9999-9999-9999-999999999999"
	missing := p.create("editor", role, d)
	if missing.Code != 400 || !strings.Contains(missing.Body.String(), "Credential not found") {
		t.Fatalf("a missing Credential: %d %s", missing.Code, missing.Body.String())
	}
	// The administrator makes the plan; the editor may see it and keep it.
	w := p.create("admin", "admin", restorePlan(srvA))
	if w.Code != 201 {
		t.Fatalf("create: %d %s", w.Code, w.Body.String())
	}
	plan := decode[Plan](t, w)
	got := decode[Plan](t, p.as("editor", role, "GET", "/api/recovery/plans/"+plan.ID, nil, tenant.Platform))
	if got.Refs["credential:"+credID].Usable || got.Refs["credential:"+credID].Name != "Shop database login" {
		t.Fatalf("refs: %+v", got.Refs)
	}
	// Renaming keeps the Credential where it was.
	upd := PlanUpdate{Name: "Shop restore", Definition: got.Draft, Version: got.Version}
	w = p.as("editor", role, "PUT", "/api/recovery/plans/"+plan.ID, upd, tenant.Platform)
	if w.Code != 200 {
		t.Fatalf("rename: %d %s", w.Code, w.Body.String())
	}
	got = decode[Plan](t, w)
	// Moving it into another step is refused.
	moved := got.Draft
	moved.Stages[0].Steps[1].Credential = ""
	moved.Stages[0].Steps[0].Credential = credID
	if w := p.as("editor", role, "PUT", "/api/recovery/plans/"+plan.ID, PlanUpdate{Name: "Shop restore", Definition: moved, Version: got.Version}, tenant.Platform); w.Code != 400 {
		t.Fatalf("moving a Credential: %d %s", w.Code, w.Body.String())
	}
	// A stale version is a conflict.
	if w := p.as("editor", role, "PUT", "/api/recovery/plans/"+plan.ID, PlanUpdate{Name: "x", Definition: got.Draft, Version: got.Version - 1}, tenant.Platform); w.Code != 409 {
		t.Fatalf("a stale version: %d", w.Code)
	}
	// A plan referring to something the person may not see is not there
	// for them: not listed, not counted, not readable, not exported, and
	// it answers like a plan that does not exist.
	hidden := p.create("admin", "admin", restorePlan(srvB))
	if hidden.Code != 201 {
		t.Fatal(hidden.Body.String())
	}
	hp := decode[Plan](t, hidden)
	p.hidden["server:"+srvB] = true
	list := p.as("editor", role, "GET", "/api/recovery/plans", nil, tenant.Platform)
	if strings.Contains(list.Body.String(), hp.ID) || strings.Contains(list.Body.String(), "bravo") {
		t.Fatalf("a hidden plan is listed: %s", list.Body.String())
	}
	if n := len(decode[planList](t, list).Plans); n != 1 {
		t.Fatalf("the editor counts %d plans, want 1", n)
	}
	for _, path := range []string{"", "/versions", "/versions/draft", "/diff?to=draft", "/export", "/suggestions"} {
		hw := p.as("editor", role, "GET", "/api/recovery/plans/"+hp.ID+path, nil, tenant.Platform)
		nw := p.as("editor", role, "GET", "/api/recovery/plans/"+platform.ID()+path, nil, tenant.Platform)
		if hw.Code != 404 || nw.Code != 404 || hw.Body.String() != nw.Body.String() {
			t.Errorf("GET %s: hidden %d %s, missing %d %s", path, hw.Code, hw.Body.String(), nw.Code, nw.Body.String())
		}
	}
	for _, path := range []string{"/validate", "/publish", "/archive", "/withdraw"} {
		body := map[string]any{"version": 1}
		if path == "/validate" {
			body = map[string]any{}
		}
		hw := p.as("editor", role, "POST", "/api/recovery/plans/"+hp.ID+path, body, tenant.Platform)
		if hw.Code != 404 {
			t.Errorf("POST %s on a hidden plan: %d", path, hw.Code)
		}
	}
	// View only: read, no change.
	p.rights["reader"] = map[string]bool{RightView: true}
	p.levels["reader"] = p.levels["editor"]
	if w := p.as("reader", "viewer+right:recovery.view", "GET", "/api/recovery/plans/"+plan.ID, nil, tenant.Platform); w.Code != 200 {
		t.Fatalf("read with the view right: %d", w.Code)
	}
	if w := p.as("reader", "viewer+right:recovery.view", "PUT", "/api/recovery/plans/"+plan.ID, upd, tenant.Platform); w.Code != 403 {
		t.Fatalf("change with the view right: %d", w.Code)
	}
	if w := p.as("reader", "viewer+right:recovery.view", "GET", "/api/recovery/catalog", nil, tenant.Platform); w.Code != 403 {
		t.Fatalf("catalog with the view right: %d", w.Code)
	}
	// Another tenant sees none of it.
	if w := p.as("admin", "admin", "GET", "/api/recovery/plans/"+plan.ID, nil, 2); w.Code != 404 {
		t.Fatalf("another tenant reads a plan: %d", w.Code)
	}
}

func TestPlanImportIsCheckedLikeCreate(t *testing.T) {
	p := newPlanFixture(t)
	p.items["backup-policy:"+policyFor(srvA)] = "Nightly"
	d := restorePlan(srvA)
	_ = normalize(&d)
	raw, err := ExportYAML("Shop", "", d)
	if err != nil {
		t.Fatal(err)
	}
	p.rights["editor"] = map[string]bool{RightManage: true}
	role := "operator+right:recovery.manage"
	p.levels["editor"] = map[string]int{"action:" + actionID: 2, "server:" + srvA: 2, "backup-policy:" + policyFor(srvA): 2}
	if w := p.as("editor", role, "POST", "/api/recovery/plans/import", ImportInput{YAML: string(raw)}, tenant.Platform); w.Code != 400 {
		t.Fatalf("importing a Credential the editor may not use: %d %s", w.Code, w.Body.String())
	}
	if w := p.as("admin", "admin", "POST", "/api/recovery/plans/import", ImportInput{YAML: string(raw), Name: "Imported"}, tenant.Platform); w.Code != 201 {
		t.Fatalf("import: %d %s", w.Code, w.Body.String())
	}
	if w := p.as("admin", "admin", "POST", "/api/recovery/plans/import", ImportInput{YAML: "kind: x\n"}, tenant.Platform); w.Code != 400 {
		t.Fatalf("a file of another kind: %d", w.Code)
	}
}

func TestPublishingNeedsAnApprovalFromSomeoneElse(t *testing.T) {
	p := newPlanFixture(t)
	p.items["backup-policy:"+policyFor(srvA)] = "Nightly"
	s := defaultSettings()
	s.PublishApproval = true
	if w := p.as("admin", "admin", "PUT", "/api/recovery/settings", s, tenant.Platform); w.Code != 200 {
		t.Fatal(w.Body.String())
	}
	// alpha's policy is p1 in the facts: point the restore at it.
	d := restorePlan(srvA)
	d.Stages[0].Steps[0].Backup = policyFor(srvA)
	w := p.create("admin", "admin", d)
	if w.Code != 201 {
		t.Fatal(w.Body.String())
	}
	plan := decode[Plan](t, w)
	w = p.as("admin", "admin", "POST", "/api/recovery/plans/"+plan.ID+"/publish", PublishInput{Version: plan.Version, ChangeNote: "First"}, tenant.Platform)
	if w.Code != 202 {
		t.Fatalf("publish with approval: %d %s", w.Code, w.Body.String())
	}
	if len(p.requests) != 1 || !p.requests[0].DisallowSelf || strings.Contains(p.requests[0].Title+p.requests[0].Description, "Shop") {
		t.Fatalf("the Approval: %+v", p.requests)
	}
	approval := decode[map[string]any](t, w)["approvalId"].(string)
	ctx := tenant.With(context.Background(), tenant.Platform)
	if ok, _ := p.m.PermitApproval(ctx, plan.ID, platform.User{ID: "admin", Role: "admin"}); ok {
		t.Fatal("the author approves their own publish")
	}
	if ok, _ := p.m.PermitApproval(ctx, plan.ID, platform.User{ID: "someone", Role: "operator"}); ok {
		t.Fatal("a person without the approval right approves")
	}
	p.rights["approver"] = map[string]bool{RightApprove: true}
	p.levels["approver"] = map[string]int{"action:" + actionID: 1, "credential:" + credID: 1, "server:" + srvA: 1, "backup-policy:" + policyFor(srvA): 1}
	if ok, why := p.m.PermitApproval(ctx, plan.ID, platform.User{ID: "approver", Role: "operator"}); !ok {
		t.Fatalf("a holder of the approval right who sees the plan: %s", why)
	}
	p.levels["approver"]["credential:"+credID] = 0
	if ok, _ := p.m.PermitApproval(ctx, plan.ID, platform.User{ID: "approver", Role: "operator"}); ok {
		t.Fatal("an approver who cannot see the whole plan approves")
	}
	// Another publish waits.
	if w := p.as("admin", "admin", "POST", "/api/recovery/plans/"+plan.ID+"/publish", PublishInput{Version: plan.Version + 1}, tenant.Platform); w.Code != 409 {
		t.Fatalf("a second publish while one waits: %d", w.Code)
	}
	p.m.Resolved(ctx, plan.ID, approval, "approved", "approver")
	got := decode[Plan](t, p.as("admin", "admin", "GET", "/api/recovery/plans/"+plan.ID, nil, tenant.Platform))
	if got.PublishedVersion != 1 || got.Pending != nil || got.Changed {
		t.Fatalf("after approval: published %d pending %v changed %v", got.PublishedVersion, got.Pending, got.Changed)
	}
	vs := decode[map[string][]VersionInfo](t, p.as("admin", "admin", "GET", "/api/recovery/plans/"+plan.ID+"/versions", nil, tenant.Platform))["versions"]
	if len(vs) != 1 || vs[0].ApprovedBy != "approver" || vs[0].ChangeNote != "First" {
		t.Fatalf("versions: %+v", vs)
	}
	// A late answer to an old Approval changes nothing.
	p.m.Resolved(ctx, plan.ID, approval, "approved", "approver")
	if n := len(decode[map[string][]VersionInfo](t, p.as("admin", "admin", "GET", "/api/recovery/plans/"+plan.ID+"/versions", nil, tenant.Platform))["versions"]); n != 1 {
		t.Fatalf("an old Approval published again: %d versions", n)
	}
	// An Approval that expires drops the request when the plan is read.
	got.Draft.Stages[0].Name = "Servers first"
	w = p.as("admin", "admin", "PUT", "/api/recovery/plans/"+plan.ID, PlanUpdate{Name: got.Name, Definition: got.Draft, Version: got.Version}, tenant.Platform)
	got = decode[Plan](t, w)
	w = p.as("admin", "admin", "POST", "/api/recovery/plans/"+plan.ID+"/publish", PublishInput{Version: got.Version}, tenant.Platform)
	if w.Code != 202 {
		t.Fatal(w.Body.String())
	}
	p.approvals[decode[map[string]any](t, w)["approvalId"].(string)] = "cancelled"
	got = decode[Plan](t, p.as("admin", "admin", "GET", "/api/recovery/plans/"+plan.ID, nil, tenant.Platform))
	if got.Pending != nil || got.PublishedVersion != 1 {
		t.Fatalf("a cancelled Approval: pending %v published %d", got.Pending, got.PublishedVersion)
	}
	diff := decode[map[string][]Change](t, p.as("admin", "admin", "GET", "/api/recovery/plans/"+plan.ID+"/diff?from=1&to=draft", nil, tenant.Platform))["changes"]
	if len(diff) != 1 || diff[0].Of != "stage" || diff[0].Kind != "changed" {
		t.Fatalf("diff: %+v", diff)
	}
}

func TestPublishingChecksTheDryRun(t *testing.T) {
	p := newPlanFixture(t)
	p.items["backup-policy:"+policyFor(srvB)] = "Secret policy"
	d := restorePlan(srvB)
	d.Stages[0].Steps[0].Backup = policyFor(srvB)
	d.Variables = []Variable{{Name: "host", Value: ""}}
	d.Stages[0].Steps[1].Arguments = map[string]string{"host": "{{vars.host}}", "port": "{{vars.port}}"}
	w := p.create("admin", "admin", d)
	if w.Code != 201 {
		t.Fatal(w.Body.String())
	}
	plan := decode[Plan](t, w)
	v := decode[Validation](t, p.as("admin", "admin", "POST", "/api/recovery/plans/"+plan.ID+"/validate", ValidateInput{}, tenant.Platform))
	msgs := []string{}
	for _, i := range v.Issues {
		msgs = append(msgs, i.Level+": "+i.Message)
	}
	all := strings.Join(msgs, "\n")
	for _, want := range []string{"error: Variable host has no value by default", "error: Variable port is not defined"} {
		if !strings.Contains(all, want) {
			t.Errorf("dry run misses %q:\n%s", want, all)
		}
	}
	if w := p.as("admin", "admin", "POST", "/api/recovery/plans/"+plan.ID+"/publish", PublishInput{Version: plan.Version}, tenant.Platform); w.Code != 400 {
		t.Fatalf("publishing with dry-run errors: %d %s", w.Code, w.Body.String())
	}
	if v := decode[Validation](t, p.as("admin", "admin", "POST", "/api/recovery/plans/"+plan.ID+"/validate", ValidateInput{Environment: "Nowhere"}, tenant.Platform)); v.Errors != 1 {
		t.Fatalf("an unknown environment: %+v", v)
	}
	// A deleted Action is an error.
	delete(p.items, "action:"+actionID)
	v = decode[Validation](t, p.as("admin", "admin", "POST", "/api/recovery/plans/"+plan.ID+"/validate", ValidateInput{}, tenant.Platform))
	if !strings.Contains(fmt.Sprint(v.Issues), "Action no longer exists") {
		t.Fatalf("a missing Action: %+v", v.Issues)
	}
}

func TestPlansAreArchivedNotDeleted(t *testing.T) {
	p := newPlanFixture(t)
	p.items["backup-policy:"+policyFor(srvA)] = "Nightly"
	w := p.create("admin", "admin", restorePlan(srvA))
	plan := decode[Plan](t, w)
	if w := p.as("admin", "admin", "POST", "/api/recovery/plans/"+plan.ID+"/archive", VersionInput{Version: plan.Version}, tenant.Platform); w.Code != 200 {
		t.Fatalf("archive: %d %s", w.Code, w.Body.String())
	}
	if n := len(decode[planList](t, p.as("admin", "admin", "GET", "/api/recovery/plans", nil, tenant.Platform)).Plans); n != 0 {
		t.Fatalf("an archived plan is listed with the others")
	}
	if n := len(decode[planList](t, p.as("admin", "admin", "GET", "/api/recovery/plans?archived=true", nil, tenant.Platform)).Plans); n != 1 {
		t.Fatalf("archived plans: %d", n)
	}
	if w := p.as("admin", "admin", "PUT", "/api/recovery/plans/"+plan.ID, PlanUpdate{Name: "x", Definition: plan.Draft, Version: plan.Version + 1}, tenant.Platform); w.Code != 409 {
		t.Fatalf("changing an archived plan: %d", w.Code)
	}
	if w := p.as("admin", "admin", "POST", "/api/recovery/plans/"+plan.ID+"/restore", VersionInput{Version: plan.Version + 1}, tenant.Platform); w.Code != 200 {
		t.Fatalf("restore: %d %s", w.Code, w.Body.String())
	}
	var audits int
	p.db.QueryRow(p.ctx, `SELECT count(*) FROM audit WHERE action LIKE 'recovery.plan.%'`).Scan(&audits)
	if audits != 3 {
		t.Fatalf("create, archive and restore are audited: %d", audits)
	}
}

func TestPlansFromServicesUseOnlyWhatThePersonMaySee(t *testing.T) {
	p := newPlanFixture(t)
	p.rights["editor"] = map[string]bool{RightManage: true}
	p.hidden["server:"+srvB] = true
	role := "operator+right:recovery.manage"
	if w := p.as("editor", role, "POST", "/api/recovery/plans", PlanInput{Name: "x", Services: []string{"server:" + srvB}}, tenant.Platform); w.Code != 404 {
		t.Fatalf("a hidden service: %d", w.Code)
	}
	w := p.as("editor", role, "POST", "/api/recovery/plans", PlanInput{Name: "x", Services: []string{"server:" + srvA}}, tenant.Platform)
	if w.Code != 400 {
		// alpha's step targets a Server the editor may not use.
		t.Fatalf("a target the editor may not use: %d %s", w.Code, w.Body.String())
	}
	p.levels["editor"] = map[string]int{"server:" + srvA: 2}
	w = p.as("editor", role, "POST", "/api/recovery/plans", PlanInput{Name: "x", Services: []string{"server:" + srvA}}, tenant.Platform)
	if w.Code != 201 {
		t.Fatalf("from a visible service: %d %s", w.Code, w.Body.String())
	}
	got := decode[Plan](t, w)
	if s := got.Draft.Stages[0].Steps[0]; s.Type != StepManual {
		// The editor may not use alpha's backup policy, so it is a manual step.
		t.Fatalf("a policy the editor may not use was put in: %+v", s)
	}
}
