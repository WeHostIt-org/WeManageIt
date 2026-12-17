package recovery

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
)

// The tests in this file each cover one finding of the security review of
// RO1 and RO2, and fail without its fix.

// publishWaiting creates a plan as the administrator with a variable used
// by an argument, turns approvals on and asks to publish it.
func publishWaiting(t *testing.T, p *planFixture) (Plan, string) {
	t.Helper()
	p.items["backup-policy:"+policyFor(srvA)] = "Nightly"
	s := defaultSettings()
	s.PublishApproval = true
	if w := p.as("admin", "admin", "PUT", "/api/recovery/settings", s, tenant.Platform); w.Code != 200 {
		t.Fatal(w.Body.String())
	}
	d := restorePlan(srvA)
	d.Variables = []Variable{{Name: "host", Value: "db-a.example.test"}}
	d.Stages[0].Steps[1].Arguments = map[string]string{"host": "{{vars.host}}"}
	plan := decode[Plan](t, p.create("admin", "admin", d))
	w := p.as("admin", "admin", "POST", "/api/recovery/plans/"+plan.ID+"/publish", PublishInput{Version: plan.Version}, tenant.Platform)
	if w.Code != 202 {
		t.Fatalf("publish: %d %s", w.Code, w.Body.String())
	}
	return plan, decode[map[string]any](t, w)["approvalId"].(string)
}

// Finding 1: the approver reviews exactly what is published.
func TestApproverReviewsWhatIsPublished(t *testing.T) {
	p := newPlanFixture(t)
	plan, approval := publishWaiting(t, p)
	got := decode[Plan](t, p.as("admin", "admin", "GET", "/api/recovery/plans/"+plan.ID, nil, tenant.Platform))
	if got.CanEdit || got.Pending == nil {
		t.Fatalf("a plan waiting for approval is editable: %+v", got)
	}
	// The draft cannot change while the publish waits.
	got.Draft.Variables[0].Value = "db-b.example.test"
	w := p.as("admin", "admin", "PUT", "/api/recovery/plans/"+plan.ID, PlanUpdate{Name: got.Name, Definition: got.Draft, Version: got.Version}, tenant.Platform)
	if w.Code != 409 || !strings.Contains(w.Body.String(), "withdraw") {
		t.Fatalf("a draft edit while a publish waits: %d %s", w.Code, w.Body.String())
	}
	// The waiting version reads with its values, has its own dry run and
	// compares with values.
	v := decode[map[string]Definition](t, p.as("admin", "admin", "GET", "/api/recovery/plans/"+plan.ID+"/versions/pending", nil, tenant.Platform))["definition"]
	if v.Variables[0].Value != "db-a.example.test" {
		t.Fatalf("the waiting version: %+v", v.Variables)
	}
	if w := p.as("admin", "admin", "POST", "/api/recovery/plans/"+plan.ID+"/validate", ValidateInput{Version: "pending"}, tenant.Platform); w.Code != 200 {
		t.Fatalf("a dry run of the waiting version: %d", w.Code)
	}
	diff := decode[map[string][]Change](t, p.as("admin", "admin", "GET", "/api/recovery/plans/"+plan.ID+"/diff?to=pending", nil, tenant.Platform))["changes"]
	if !strings.Contains(fmt.Sprint(diff), "db-a.example.test") {
		t.Fatalf("compare shows no values: %+v", diff)
	}
	// A waiting definition changed behind the request is not published.
	if _, err := p.db.Exec(p.ctx, `UPDATE recovery_plans SET pending_definition=jsonb_set(pending_definition,'{variables,0,value}','"db-x.example.test"') WHERE id::text=$1`, plan.ID); err != nil {
		t.Fatal(err)
	}
	ctx := tenant.With(context.Background(), tenant.Platform)
	p.m.Resolved(ctx, plan.ID, approval, "approved", "approver")
	got = decode[Plan](t, p.as("admin", "admin", "GET", "/api/recovery/plans/"+plan.ID, nil, tenant.Platform))
	if got.PublishedVersion != 0 || got.Pending != nil {
		t.Fatalf("a tampered waiting version was published: %d %+v", got.PublishedVersion, got.Pending)
	}
	// The dry run runs again when the approver answers.
	_, approval = func() (Plan, string) {
		w := p.as("admin", "admin", "POST", "/api/recovery/plans/"+plan.ID+"/publish", PublishInput{Version: got.Version}, tenant.Platform)
		if w.Code != 202 {
			t.Fatalf("publish again: %d %s", w.Code, w.Body.String())
		}
		return got, decode[map[string]any](t, w)["approvalId"].(string)
	}()
	p.rights["approver"] = map[string]bool{RightApprove: true}
	p.levels["approver"] = map[string]int{"action:" + actionID: 1, "credential:" + credID: 1, "server:" + srvA: 1, "backup-policy:" + policyFor(srvA): 1}
	if ok, why := p.m.PermitApproval(ctx, plan.ID, platform.User{ID: "approver", Role: "operator"}); !ok {
		t.Fatalf("an approver who sees the plan: %s", why)
	}
	delete(p.items, "action:"+actionID)
	if ok, why := p.m.PermitApproval(ctx, plan.ID, platform.User{ID: "approver", Role: "operator"}); ok || !strings.Contains(why, "no longer exists") {
		t.Fatalf("approving with a reference gone: %v %s", ok, why)
	}
	_ = approval
}

// Finding 2: a change to what an unchanged step runs with needs the right
// to use it, and publishing needs the right to use everything.
func TestUnchangedStepsCannotChangeWhatTheyRun(t *testing.T) {
	p := newPlanFixture(t)
	p.items["backup-policy:"+policyFor(srvA)] = "Nightly"
	d := restorePlan(srvA)
	d.Variables = []Variable{{Name: "host", Value: "staging-db"}}
	d.Environments = []Environment{{Name: "dr", Values: map[string]string{"host": "dr-db"}}}
	d.Stages[0].Steps[1].Arguments = map[string]string{"host": "{{vars.host}}"}
	d.Stages = append(d.Stages, Stage{ID: "s2", Name: "Later", Steps: []Step{}})
	plan := decode[Plan](t, p.create("admin", "admin", d))
	p.rights["editor"] = map[string]bool{RightManage: true}
	role := "operator+right:recovery.manage"
	// The editor may see the Action and the Credential but not use them.
	p.levels["editor"] = map[string]int{"action:" + actionID: 1, "credential:" + credID: 1, "server:" + srvA: 2, "backup-policy:" + policyFor(srvA): 2}
	read := func() Plan {
		return decode[Plan](t, p.as("editor", role, "GET", "/api/recovery/plans/"+plan.ID, nil, tenant.Platform))
	}
	put := func(got Plan) int {
		return p.as("editor", role, "PUT", "/api/recovery/plans/"+plan.ID, PlanUpdate{Name: got.Name, Definition: got.Draft, Version: got.Version}, tenant.Platform).Code
	}
	got := read()
	got.Draft.Variables[0].Value = "prod-db"
	if c := put(got); c != 400 {
		t.Fatalf("changing a variable the Action uses: %d", c)
	}
	got = read()
	got.Draft.Environments[0].Values["host"] = "prod-db"
	if c := put(got); c != 400 {
		t.Fatalf("changing an override the Action uses: %d", c)
	}
	got = read()
	got.Draft.Environments = append(got.Draft.Environments, Environment{Name: "prod", Values: map[string]string{"host": "prod-db"}})
	if c := put(got); c != 400 {
		t.Fatalf("adding an environment the Action uses: %d", c)
	}
	got = read()
	step := got.Draft.Stages[0].Steps[1]
	step.DependsOn = nil
	got.Draft.Stages[0].Steps = got.Draft.Stages[0].Steps[:1]
	got.Draft.Stages[1].Steps = []Step{step}
	if c := put(got); c != 400 {
		t.Fatalf("moving the Action to another stage: %d", c)
	}
	// What does not touch the Action is still the editor's to change.
	got = read()
	got.Name = "Shop restore"
	if c := put(got); c != 200 {
		t.Fatalf("a rename: %d", c)
	}
	// Publishing needs the right to use everything the plan refers to.
	got = read()
	if w := p.as("editor", role, "POST", "/api/recovery/plans/"+plan.ID+"/publish", PublishInput{Version: got.Version}, tenant.Platform); w.Code != 403 {
		t.Fatalf("publishing without the right to use the Action: %d %s", w.Code, w.Body.String())
	}
	p.levels["editor"]["action:"+actionID] = 2
	p.levels["editor"]["credential:"+credID] = 2
	if w := p.as("editor", role, "POST", "/api/recovery/plans/"+plan.ID+"/publish", PublishInput{Version: got.Version}, tenant.Platform); w.Code != 200 {
		t.Fatalf("publishing with every right: %d %s", w.Code, w.Body.String())
	}
}

// Finding 3: a plan naming a service that left the facts stays hidden.
func TestPlansStayHiddenWhenAServiceLeavesTheFacts(t *testing.T) {
	p := newPlanFixture(t)
	d := Definition{Stages: []Stage{{ID: "s1", Name: "S", Steps: []Step{{ID: "m", Type: StepManual, Title: "Restore bravo payroll",
		Service: "server:" + srvB, Instructions: "Runbook text for bravo"}}}}}
	plan := decode[Plan](t, p.create("admin", "admin", d))
	p.rights["viewer"] = map[string]bool{RightView: true}
	role := "viewer+right:recovery.view"
	p.hidden["server:"+srvB] = true
	s := defaultSettings()
	s.Kinds = []string{"stack"}
	if w := p.as("admin", "admin", "PUT", "/api/recovery/settings", s, tenant.Platform); w.Code != 200 {
		t.Fatal(w.Body.String())
	}
	p.evaluate()
	if w := p.as("viewer", role, "GET", "/api/recovery/plans/"+plan.ID, nil, tenant.Platform); w.Code != 404 {
		t.Fatalf("a plan naming a service gone from the facts: %d %s", w.Code, w.Body.String())
	}
	if l := decode[planList](t, p.as("viewer", role, "GET", "/api/recovery/plans", nil, tenant.Platform)); len(l.Plans) != 0 {
		t.Fatalf("listed: %+v", l.Plans)
	}
	if w := p.as("admin", "admin", "GET", "/api/recovery/plans/"+plan.ID, nil, tenant.Platform); w.Code != 200 {
		t.Fatalf("the administrator still reads it: %d", w.Code)
	}
}

// Finding 4: secrets given under their name are refused everywhere.
func TestSecretsGivenByNameAreRefused(t *testing.T) {
	base := func() Definition {
		return Definition{
			Variables:    []Variable{{Name: "db_host", Value: "db-a"}},
			Environments: []Environment{{Name: "dr", Values: map[string]string{}}},
			Stages: []Stage{{ID: "s1", Name: "S", Steps: []Step{{ID: "a", Type: StepAction, Title: "Start", Item: actionID,
				Arguments: map[string]string{"host": "{{vars.db_host}}"}}}}},
		}
	}
	if d := base(); normalize(&d) != nil {
		t.Fatal("the base plan is refused")
	}
	cases := map[string]func(*Definition){
		"variable": func(d *Definition) {
			d.Variables = append(d.Variables, Variable{Name: "db_password", Value: "Winter2026!x"})
		},
		"description": func(d *Definition) { d.Variables[0].Description = "password=Hunter2Hunter2" },
		"override": func(d *Definition) {
			d.Variables = append(d.Variables, Variable{Name: "api_token", Value: ""})
			d.Environments[0].Values["api_token"] = "Summer2027!y"
		},
		"argument":    func(d *Definition) { d.Stages[0].Steps[0].Arguments["password"] = "hunter2-Prod!" },
		"api key":     func(d *Definition) { d.Stages[0].Steps[0].Arguments["api_key"] = "k3y-Prod-77x" },
		"title":       func(d *Definition) { d.Stages[0].Steps[0].Title = "token=abcd1234efgh" },
		"stage":       func(d *Definition) { d.Stages[0].Name = "secret: Plum-Tree-42" },
		"environment": func(d *Definition) { d.Environments[0].Name = "pwd=Orchard-88" },
	}
	for name, change := range cases {
		d := base()
		change(&d)
		if err := normalize(&d); err == nil {
			t.Errorf("%s: a secret given by name passes", name)
		}
	}
	// A reference to a variable is not a secret.
	d := base()
	d.Variables = append(d.Variables, Variable{Name: "token_name", Value: "deploy"})
	d.Stages[0].Steps[0].Arguments["token"] = "{{vars.token_name}}"
	if err := normalize(&d); err != nil {
		t.Fatalf("a variable reference: %v", err)
	}
}

// Finding 5: reads decode only, definitions are capped, the number of
// plans is capped and the list pages.
func TestPlansAreBoundedAndListsReadNoDefinitions(t *testing.T) {
	p := newPlanFixture(t)
	// Over 512 KiB is refused.
	big := Definition{Stages: []Stage{{ID: "s1", Name: "S"}}}
	for i := 0; i < 80; i++ {
		big.Stages[0].Steps = append(big.Stages[0].Steps, Step{ID: fmt.Sprintf("m%d", i), Type: StepManual, Title: "Read",
			Instructions: strings.Repeat("Check the disk and the mount. ", 330)})
	}
	if w := p.create("admin", "admin", big); w.Code != 400 || !strings.Contains(w.Body.String(), "KiB") {
		t.Fatalf("a plan over the cap: %d %.200s", w.Code, w.Body.String())
	}
	// The number of plans is a setting.
	s := defaultSettings()
	s.MaxPlans = 3
	if w := p.as("admin", "admin", "PUT", "/api/recovery/settings", s, tenant.Platform); w.Code != 200 {
		t.Fatal(w.Body.String())
	}
	small := Definition{Stages: []Stage{{ID: "s1", Name: "S", Steps: []Step{{ID: "w", Type: StepWait, Title: "Wait", Minutes: 1}}}}}
	ids := []string{}
	for i := 0; i < 3; i++ {
		w := p.as("admin", "admin", "POST", "/api/recovery/plans", PlanInput{Name: fmt.Sprintf("Plan %d", i), Definition: &small}, tenant.Platform)
		if w.Code != 201 {
			t.Fatalf("plan %d: %d %s", i, w.Code, w.Body.String())
		}
		ids = append(ids, decode[Plan](t, w).ID)
	}
	if w := p.create("admin", "admin", small); w.Code != 400 || !strings.Contains(w.Body.String(), "at most 3") {
		t.Fatalf("a plan over the limit: %d %s", w.Code, w.Body.String())
	}
	// Pages.
	type page struct {
		Plans []PlanSummary `json:"plans"`
		Next  string        `json:"next"`
	}
	first := decode[page](t, p.as("admin", "admin", "GET", "/api/recovery/plans?limit=2", nil, tenant.Platform))
	if len(first.Plans) != 2 || first.Next == "" {
		t.Fatalf("first page: %+v", first)
	}
	second := decode[page](t, p.as("admin", "admin", "GET", "/api/recovery/plans?limit=2&after="+first.Next, nil, tenant.Platform))
	if len(second.Plans) != 1 || second.Next != "" || second.Plans[0].Name != "Plan 2" {
		t.Fatalf("second page: %+v", second)
	}
	// A list reads no definition: one it could not decode is still listed.
	if _, err := p.db.Exec(p.ctx, `UPDATE recovery_plans SET draft='{"stages":"not a list"}' WHERE id::text=$1`, ids[0]); err != nil {
		t.Fatal(err)
	}
	if w := p.as("admin", "admin", "GET", "/api/recovery/plans", nil, tenant.Platform); w.Code != 200 || len(decode[planList](t, w).Plans) != 3 {
		t.Fatalf("the list decodes definitions: %d %s", w.Code, w.Body.String())
	}
}

// Finding 6: a runbook import that masks a secret keeps the plan.
func TestRunbookImportMasksAndKeepsThePlan(t *testing.T) {
	src := RunbookSource{Name: "rb", Steps: []RunbookStep{{Kind: "markdown", Title: "Log in", Body: "Log in with password: Sup3rS3cret!x"}}}
	d, masked := fromRunbook(src, func(string, string) bool { return false })
	if masked != 1 || strings.Contains(d.Stages[0].Steps[0].Instructions, "Sup3rS3cret") {
		t.Fatalf("masking: %d %q", masked, d.Stages[0].Steps[0].Instructions)
	}
	if err := normalize(&d); err != nil {
		t.Fatalf("the masked plan is refused: %v", err)
	}
}

// Finding 7: only administrators exclude services or set their site.
func TestOnlyAdministratorsExcludeOrSetSites(t *testing.T) {
	f := newFixture(t)
	f.evaluate()
	f.rights["manager"] = map[string]bool{RightManage: true}
	role := "operator+right:recovery.manage"
	put := func(who, role string, it ObjectiveInput) int {
		return f.as(who, role, "PUT", "/api/recovery/objectives", ObjectivesInput{Items: []ObjectiveInput{it}}, tenant.Platform).Code
	}
	if c := put("manager", role, ObjectiveInput{ServiceKey: "server:" + srvA, RPOMinutes: 60, Excluded: true}); c != 403 {
		t.Fatalf("a manager excludes a service: %d", c)
	}
	if c := put("manager", role, ObjectiveInput{ServiceKey: "server:" + srvA, RPOMinutes: 60, Site: "Site B"}); c != 403 {
		t.Fatalf("a manager sets a site: %d", c)
	}
	if c := put("manager", role, ObjectiveInput{ServiceKey: "server:" + srvA, RPOMinutes: 60}); c != 200 {
		t.Fatalf("a manager sets an RPO: %d", c)
	}
	if c := put("admin", "admin", ObjectiveInput{ServiceKey: "server:" + srvA, RPOMinutes: 60, Site: "Site B", Version: 1}); c != 200 {
		t.Fatalf("the administrator sets a site: %d", c)
	}
	// The manager keeps the site the administrator set.
	if c := put("manager", role, ObjectiveInput{ServiceKey: "server:" + srvA, RPOMinutes: 30, Site: "Site B", Version: 2}); c != 200 {
		t.Fatalf("a manager keeps the site: %d", c)
	}
}

// Finding 8: whoever last changed the draft does not approve its publish.
func TestTheLastEditorDoesNotApprove(t *testing.T) {
	p := newPlanFixture(t)
	p.items["backup-policy:"+policyFor(srvA)] = "Nightly"
	s := defaultSettings()
	s.PublishApproval = true
	if w := p.as("admin", "admin", "PUT", "/api/recovery/settings", s, tenant.Platform); w.Code != 200 {
		t.Fatal(w.Body.String())
	}
	plan := decode[Plan](t, p.create("admin", "admin", restorePlan(srvA)))
	p.rights["editor"] = map[string]bool{RightManage: true, RightApprove: true}
	role := "operator+right:recovery.manage"
	p.levels["editor"] = map[string]int{"action:" + actionID: 2, "credential:" + credID: 2, "server:" + srvA: 2, "backup-policy:" + policyFor(srvA): 2}
	got := decode[Plan](t, p.as("editor", role, "GET", "/api/recovery/plans/"+plan.ID, nil, tenant.Platform))
	got.Draft.Stages[0].Name = "Servers first"
	w := p.as("editor", role, "PUT", "/api/recovery/plans/"+plan.ID, PlanUpdate{Name: got.Name, Definition: got.Draft, Version: got.Version}, tenant.Platform)
	if w.Code != 200 {
		t.Fatal(w.Body.String())
	}
	got = decode[Plan](t, w)
	if w := p.as("admin", "admin", "POST", "/api/recovery/plans/"+plan.ID+"/publish", PublishInput{Version: got.Version}, tenant.Platform); w.Code != 202 {
		t.Fatal(w.Body.String())
	}
	ctx := tenant.With(context.Background(), tenant.Platform)
	if ok, _ := p.m.PermitApproval(ctx, plan.ID, platform.User{ID: "editor", Role: "operator"}); ok {
		t.Fatal("the last editor approves")
	}
	if ok, why := p.m.PermitApproval(ctx, plan.ID, platform.User{ID: "other-admin", Role: "admin"}); !ok {
		t.Fatalf("someone else: %s", why)
	}
}

// Finding 9: suggestions cost the steps and their waits, not every pair.
func TestSuggestIsLinearInTheWaits(t *testing.T) {
	d := Definition{}
	st := Stage{ID: "s1", Name: "S"}
	services := map[string]ServiceFacts{}
	keys := []string{}
	for i := 0; i < 300; i++ {
		keys = append(keys, fmt.Sprintf("stack:%d", i))
	}
	for i := 0; i < 300; i++ {
		s := Step{ID: fmt.Sprintf("p%d", i), Type: StepCheck, Title: "x", Service: keys[i]}
		for j := max(0, i-50); j < i; j++ {
			s.DependsOn = append(s.DependsOn, fmt.Sprintf("p%d", j))
		}
		st.Steps = append(st.Steps, s)
		deps := []string{}
		for j := i + 1; j < 300; j++ {
			deps = append(deps, keys[j])
		}
		services[keys[i]] = ServiceFacts{Key: keys[i], Name: keys[i], DependsOn: deps}
	}
	d.Stages = []Stage{st}
	start := time.Now()
	n := len(Suggest(d, services))
	if took := time.Since(start); took > 3*time.Second {
		t.Fatalf("Suggest took %v for %d suggestions", took, n)
	}
}

// Finding 10: names equal but for case are refused.
func TestNamesThatDifferOnlyInCaseAreRefused(t *testing.T) {
	d := Definition{Variables: []Variable{{Name: "host", Value: "a"}}, Environments: []Environment{{Name: "dr", Values: map[string]string{"host": "b", "HOST": "c"}}},
		Stages: []Stage{{ID: "s1", Name: "S", Steps: []Step{{ID: "w", Type: StepWait, Title: "Wait", Minutes: 1}}}}}
	if err := normalize(&d); err == nil {
		t.Fatal("an override given twice in different case passes")
	}
	d = Definition{Variables: []Variable{{Name: "host", Value: "a"}, {Name: "Host", Value: "b"}}}
	if err := normalize(&d); err == nil {
		t.Fatal("a variable given twice in different case passes")
	}
}

// Finding 11: a restore without a service does not claim a copy.
func TestARestoreWithoutAServiceIsUnknown(t *testing.T) {
	p := newPlanFixture(t)
	p.items["backup-policy:"+policyFor(srvA)] = "Nightly"
	d := restorePlan(srvA)
	d.Stages[0].Steps[0].Service = ""
	plan := decode[Plan](t, p.create("admin", "admin", d))
	v := decode[Validation](t, p.as("admin", "admin", "POST", "/api/recovery/plans/"+plan.ID+"/validate", ValidateInput{}, tenant.Platform))
	if !strings.Contains(fmt.Sprint(v.Issues), "names no service") {
		t.Fatalf("a restore without a service: %+v", v.Issues)
	}
	known, copied, _ := policyCopies(map[string]ServiceFacts{}, policyFor(srvA), "")
	if known || copied {
		t.Fatal("a copy is claimed for no service")
	}
}

// Finding 12 and approver groups: settings refuse what cannot work.
func TestSettingsRefuseNoKindsAndUnknownGroups(t *testing.T) {
	f := newFixture(t)
	f.m.OpenApproval = func(context.Context, PublishRequest) (string, error) { return platform.ID(), nil }
	f.m.CheckApprovalGroups = func(_ context.Context, groups []string) error {
		for _, g := range groups {
			if g != "Recovery leads" {
				return errors.New("no group named " + g + " in this workspace")
			}
		}
		return nil
	}
	s := defaultSettings()
	s.Kinds = []string{}
	if w := f.as("admin", "admin", "PUT", "/api/recovery/settings", s, tenant.Platform); w.Code != 400 || !strings.Contains(w.Body.String(), "kind") {
		t.Fatalf("no kinds: %d %s", w.Code, w.Body.String())
	}
	body := map[string]any{"kinds": nil, "intervalMinutes": 30, "testDays": 90, "maxPlans": 500}
	if w := f.as("admin", "admin", "PUT", "/api/recovery/settings", body, tenant.Platform); w.Code != 400 {
		t.Fatalf("null kinds: %d %s", w.Code, w.Body.String())
	}
	s = defaultSettings()
	s.PublishApproval, s.ApprovalGroups = true, []string{"Nobody here"}
	if w := f.as("admin", "admin", "PUT", "/api/recovery/settings", s, tenant.Platform); w.Code != 400 || !strings.Contains(w.Body.String(), "Nobody here") {
		t.Fatalf("an unknown group: %d %s", w.Code, w.Body.String())
	}
	s.ApprovalGroups = []string{"Recovery leads"}
	if w := f.as("admin", "admin", "PUT", "/api/recovery/settings", s, tenant.Platform); w.Code != 200 {
		t.Fatalf("a known group: %d %s", w.Code, w.Body.String())
	}
}
