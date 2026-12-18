package recovery

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
)

// fakeCutover is a DNS provider with one zone: the record a plan switches
// and one it never names.
type fakeCutover struct {
	mu          sync.Mutex
	records     map[string]*CutoverRecord // record ID -> record
	applied     [][]CutoverChange
	maintenance []bool
	refuse      bool
	broken      bool
	keys        []string // idempotency keys of Apply and Maintenance
	reads       int      // Records calls
	maintErr    error
}

const provider = "dns-example|main"

func newFakeCutover() *fakeCutover {
	return &fakeCutover{records: map[string]*CutoverRecord{
		"r1": {ID: "r1", Type: "A", Name: "app.example.com", Content: "203.0.113.10", TTL: 300, Outside: true},
		"r2": {ID: "r2", Type: "A", Name: "mail.example.com", Content: "203.0.113.30", TTL: 300, Outside: true},
	}}
}

func (f *fakeCutover) Providers(context.Context) ([]CutoverProvider, error) {
	return []CutoverProvider{{ID: provider, Name: "Example DNS (main)", Label: "DNS records", Maintenance: true}}, nil
}

func (f *fakeCutover) Records(_ context.Context, p string) ([]CutoverZone, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.reads++
	if f.broken {
		return nil, errors.New("provider down")
	}
	z := CutoverZone{ID: "z1", Name: "example.com"}
	for _, id := range []string{"r1", "r2"} {
		z.Records = append(z.Records, *f.records[id])
	}
	return []CutoverZone{z}, nil
}

func (f *fakeCutover) Apply(_ context.Context, _, key string, changes []CutoverChange) ([]CutoverResult, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.keys = append(f.keys, key)
	f.applied = append(f.applied, changes)
	out := []CutoverResult{}
	for _, c := range changes {
		r := f.records[c.ID]
		if f.refuse || r == nil || !sameValue(r.Content, c.From) {
			out = append(out, CutoverResult{Zone: c.Zone, ID: c.ID, Error: "refused"})
			continue
		}
		r.Content = c.To
		if c.TTL != 0 {
			r.TTL = c.TTL
		}
		out = append(out, CutoverResult{Zone: c.Zone, ID: c.ID, OK: true, Content: r.Content, TTL: r.TTL})
	}
	return out, nil
}

func (f *fakeCutover) Maintenance(_ context.Context, _, key string, on bool, _ []CutoverChange) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.keys = append(f.keys, key)
	f.maintenance = append(f.maintenance, on)
	return f.maintErr
}

func (f *fakeCutover) value(id string) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.records[id].Content
}

// cutoverFixture is a run fixture with the fake provider and public DNS
// that answers what dns says.
type cutoverFixture struct {
	*runFixture
	cut *fakeCutover
	mu  sync.Mutex
	dns map[string]string // name -> answer
}

func newCutoverFixture(t *testing.T) *cutoverFixture {
	r := newRunFixture(t)
	c := &cutoverFixture{runFixture: r, cut: newFakeCutover(), dns: map[string]string{"app.example.com": "203.0.113.10"}}
	r.m.Cutover = c.cut
	r.m.Lookup = func(_ context.Context, _, name, _ string) ([]string, error) {
		c.mu.Lock()
		defer c.mu.Unlock()
		return []string{c.dns[name]}, nil
	}
	return c
}

func (c *cutoverFixture) answer(name, v string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.dns[name] = v
}

func cutoverPlan() Definition {
	return Definition{Stages: []Stage{{ID: "s1", Name: "Switch", Steps: []Step{
		{ID: "page", Type: StepMaintenance, Title: "Show maintenance page", Provider: provider, Maintenance: "on",
			Records: []RecordChange{{Zone: "z1", ID: "r1", Type: "A", Name: "app.example.com"}}},
		{ID: "dns", Type: StepCutover, Title: "Point app at the recovery site", Provider: provider, DependsOn: []string{"page"},
			Records: []RecordChange{{Zone: "z1", ZoneName: "example.com", ID: "r1", Type: "A", Name: "app.example.com", To: "203.0.113.20", TTL: 60}}},
	}}}}
}

// startCutover starts a run with the keys the preview showed.
func (c *cutoverFixture) startCutover(who, role, planID, name string) (Run, int, string) {
	c.t.Helper()
	pv := c.preview(who, role, planID)
	in := StartInput{Confirm: name, Cutovers: map[string]string{}}
	for _, x := range pv.Cutovers {
		in.Cutovers[x.StepID] = x.Key
	}
	return c.start(who, role, planID, in)
}

// A cutover shows exactly which records change and their old values,
// needs the run's Approval and an administrator, changes only the records
// the plan names, checks the answer from outside before going on and is
// reverted in one step with the saved values.
func TestCutoverIsShownApprovedCheckedFromOutsideAndReverted(t *testing.T) {
	c := newCutoverFixture(t)
	plan := c.publish("Shop", cutoverPlan())
	pv := c.preview("admin", "admin", plan.ID)
	if len(pv.Cutovers) != 2 || !pv.NeedsApproval {
		t.Fatalf("preview: %+v", pv)
	}
	dns := pv.Cutovers[1]
	if dns.Problem != "" || len(dns.Records) != 1 || dns.Records[0].From != "203.0.113.10" || dns.Records[0].FromTTL != 300 ||
		dns.Records[0].To != "203.0.113.20" || dns.Minutes != 12 || dns.Key == "" {
		t.Fatalf("cutover preview: %+v", dns)
	}
	// Someone who may run plans, but is no administrator, cannot start it:
	// only administrators may use a DNS or route provider.
	c.rights["olga"] = map[string]bool{RightRun: true, RightView: true}
	c.users["olga"] = platform.User{ID: "olga", Username: "olga", Role: "operator"}
	if _, code, msg := c.startCutover("olga", "operator+right:recovery.run", plan.ID, "Shop"); code != 400 || !strings.Contains(msg, "DNS or route provider") {
		t.Fatalf("a non-administrator started a cutover: %d %s", code, msg)
	}
	run, code, msg := c.startCutover("admin", "admin", plan.ID, "Shop")
	if code != 202 || run.State != runApproval {
		t.Fatalf("start: %d %s %s", code, run.State, msg)
	}
	c.tick()
	if len(c.cut.applied) != 0 || len(c.cut.maintenance) != 0 {
		t.Fatal("a cutover changed records before its Approval")
	}
	c.approvals[run.ApprovalID] = "approved"
	for i := 0; i < 4; i++ {
		c.tick()
	}
	if len(c.cut.maintenance) != 1 || !c.cut.maintenance[0] {
		t.Fatalf("maintenance: %v", c.cut.maintenance)
	}
	if len(c.cut.applied) != 1 || len(c.cut.applied[0]) != 1 || c.cut.applied[0][0].ID != "r1" || c.cut.applied[0][0].From != "203.0.113.10" {
		t.Fatalf("applied: %+v", c.cut.applied)
	}
	if c.cut.value("r2") != "203.0.113.30" {
		t.Fatal("a record the plan does not name changed")
	}
	// Public DNS still answers the old value: the step waits.
	got := c.run("admin", "admin", run.ID)
	if stepState(got, "dns") != stRunning {
		t.Fatalf("dns step: %s", stepState(got, "dns"))
	}
	c.answer("app.example.com", "203.0.113.20")
	c.clock = c.clock.Add(time.Minute)
	c.tick()
	c.tick()
	got = c.run("admin", "admin", run.ID)
	if stepState(got, "dns") != stSucceeded {
		t.Fatalf("dns step after DNS answered: %+v", got.Steps)
	}
	var st *CutoverState
	for _, s := range got.Steps {
		if s.StepID == "dns" {
			st = s.Cutover
			if len(s.Evidence) == 0 || !strings.Contains(s.Evidence[0].Text, "answers 203.0.113.20") {
				t.Fatalf("evidence: %+v", s.Evidence)
			}
		}
	}
	if st == nil || !st.CanRevert || st.Records[0].From != "203.0.113.10" {
		t.Fatalf("saved: %+v", st)
	}
	// Revert puts the saved value back, in one step.
	if w := c.as("admin", "admin", "POST", "/api/recovery/runs/"+run.ID+"/steps/dns/revert", RevertInput{}, tenant.Platform); w.Code != 400 {
		t.Fatalf("revert without a reason: %d", w.Code)
	}
	w := c.as("admin", "admin", "POST", "/api/recovery/runs/"+run.ID+"/steps/dns/revert", RevertInput{Reason: "The original site is back"}, tenant.Platform)
	if w.Code != 200 {
		t.Fatalf("revert: %d %s", w.Code, w.Body.String())
	}
	if c.cut.value("r1") != "203.0.113.10" || c.cut.value("r2") != "203.0.113.30" {
		t.Fatalf("after revert: r1 %s r2 %s", c.cut.value("r1"), c.cut.value("r2"))
	}
	if w := c.as("admin", "admin", "POST", "/api/recovery/runs/"+run.ID+"/steps/dns/revert", RevertInput{Reason: "again"}, tenant.Platform); w.Code != 409 {
		t.Fatalf("a second revert: %d", w.Code)
	}
}

// Records that changed since the preview, or since the run started, stop
// the cutover before anything changes.
func TestCutoverRefusesRecordsThatChanged(t *testing.T) {
	c := newCutoverFixture(t)
	d := cutoverPlan()
	d.Stages[0].Steps = d.Stages[0].Steps[1:]
	d.Stages[0].Steps[0].DependsOn = nil
	plan := c.publish("Shop", d)
	pv := c.preview("admin", "admin", plan.ID)
	c.cut.records["r1"].Content = "198.51.100.7"
	in := StartInput{Confirm: "Shop", Cutovers: map[string]string{"dns": pv.Cutovers[0].Key}}
	if _, code, msg := c.start("admin", "admin", plan.ID, in); code != 409 {
		t.Fatalf("start after the record changed: %d %s", code, msg)
	}
	c.cut.records["r1"].Content = "203.0.113.10"
	// A preview reuses the provider's answer for a short while.
	c.clock = c.clock.Add(cutReadFor)
	run, code, msg := c.startCutover("admin", "admin", plan.ID, "Shop")
	if code != 202 {
		t.Fatalf("start: %d %s", code, msg)
	}
	c.cut.records["r1"].Content = "198.51.100.7"
	c.approvals[run.ApprovalID] = "approved"
	c.tick()
	c.tick()
	got := c.run("admin", "admin", run.ID)
	if len(c.cut.applied) != 0 || stepState(got, "dns") != stFailed || !strings.Contains(got.Steps[0].Message, "changed since the run started") {
		t.Fatalf("applied %v, step %+v", c.cut.applied, got.Steps[0])
	}
}

// A cutover waits for caches no longer than its TTLs allow, then fails
// with the records it changed left as they are for a revert.
func TestCutoverGivesUpAfterTheTTLTime(t *testing.T) {
	c := newCutoverFixture(t)
	d := cutoverPlan()
	d.Stages[0].Steps = d.Stages[0].Steps[1:]
	d.Stages[0].Steps[0].DependsOn = nil
	plan := c.publish("Shop", d)
	run, code, msg := c.startCutover("admin", "admin", plan.ID, "Shop")
	if code != 202 {
		t.Fatalf("start: %d %s", code, msg)
	}
	c.approvals[run.ApprovalID] = "approved"
	c.tick()
	c.tick()
	c.clock = c.clock.Add(13 * time.Minute)
	c.tick()
	got := c.run("admin", "admin", run.ID)
	if stepState(got, "dns") != stFailed || !strings.Contains(got.Steps[0].Message, "After 12 minutes") {
		t.Fatalf("step %+v", got.Steps[0])
	}
}

// Drills never switch production traffic.
func TestDrillsRefuseCutoverSteps(t *testing.T) {
	d := newDrillFixture(t)
	d.m.Cutover = newFakeCutover()
	plan := d.publish("Shop", cutoverPlan())
	target := d.target(srvC)
	pv := d.drillPreview("admin", "admin", plan.ID, target)
	if !strings.Contains(strings.Join(pv.Problems, " "), "production traffic") {
		t.Fatalf("problems: %v", pv.Problems)
	}
	if _, code, _ := d.drill("admin", "admin", plan.ID, target); code != 400 {
		t.Fatalf("a drill with a cutover: %d", code)
	}
}

// The plan checks what a cutover may hold.
func TestCutoverStepsAreValidated(t *testing.T) {
	base := func() Step { return cutoverPlan().Stages[0].Steps[1] }
	cases := map[string]func(*Step){
		"choose the DNS or route provider": func(s *Step) { s.Provider = "" },
		"choose 1 to":                      func(s *Step) { s.Records = nil },
		"named twice":                      func(s *Step) { s.Records = append(s.Records, s.Records[0]) },
		"needs its new value":              func(s *Step) { s.Records[0].To = "" },
		"a TTL is":                         func(s *Step) { s.Records[0].TTL = 5 },
	}
	for want, change := range cases {
		s := base()
		s.Records = append([]RecordChange{}, s.Records...)
		change(&s)
		if err := normalizeRecords(&s); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v", want, err)
		}
	}
	m := base()
	m.Type, m.Maintenance = StepMaintenance, "on"
	if err := normalizeRecords(&m); err == nil || !strings.Contains(err.Error(), "changes no values") {
		t.Errorf("maintenance with values: %v", err)
	}
	if verifyMinutes([]SavedRecord{{FromTTL: 86400}}) != 120 || verifyMinutes([]SavedRecord{{FromTTL: 30}}) != 3 {
		t.Error("verifyMinutes")
	}
}

// A failback runs the plan backwards: a cutover switches back to the saved
// values, a maintenance page flips, a restore becomes re-sync guidance.
func TestFailbackRunsThePlanBackwards(t *testing.T) {
	d := Definition{Stages: []Stage{
		{ID: "s0", Name: "Restore", Steps: []Step{{ID: "r", Type: StepRestore, Title: "Restore alpha", Service: "server:" + srvA, Target: srvA, Backup: policyFor(srvA)}}},
		cutoverPlan().Stages[0],
		{ID: "rb", Name: "Undo", Rollback: true, Steps: []Step{{ID: "u", Type: StepManual, Title: "Undo", Instructions: "x"}}},
	}}
	saved := map[string]CutoverState{"dns": {Provider: provider, Records: []SavedRecord{{Zone: "z1", ID: "r1", Type: "A", Name: "app.example.com", From: "203.0.113.10", FromTTL: 300, To: "203.0.113.20", TTL: 60, Applied: true}}}}
	fb, notes := Failback(d, saved)
	if len(fb.Stages) != 2 || fb.Stages[0].ID != "s1" || fb.Stages[1].ID != "s0" {
		t.Fatalf("stages: %+v", fb.Stages)
	}
	first := fb.Stages[0].Steps[0]
	if first.ID != "dns" || first.Type != StepCutover || first.Records[0].To != "203.0.113.10" || first.Records[0].TTL != 300 || len(first.DependsOn) != 0 {
		t.Fatalf("switch back: %+v", first)
	}
	page := fb.Stages[0].Steps[1]
	if page.Type != StepMaintenance || page.Maintenance != "off" || strings.Join(page.DependsOn, ",") != "dns" {
		t.Fatalf("maintenance: %+v", page)
	}
	re := fb.Stages[1].Steps[0]
	if re.Type != StepManual || !strings.HasPrefix(re.Title, "Re-sync") || !strings.Contains(re.Instructions, "does not copy it back") {
		t.Fatalf("re-sync: %+v", re)
	}
	if len(notes) < 2 {
		t.Fatalf("notes: %v", notes)
	}
	// Without saved values the switch back is manual and says so.
	fb, notes = Failback(d, nil)
	if s := fb.Stages[0].Steps[0]; s.Type != StepManual || !strings.Contains(s.Instructions, "app.example.com") {
		t.Fatalf("manual switch back: %+v", s)
	}
	if err := normalize(&fb); err != nil {
		t.Fatalf("the failback is not a valid plan: %v", err)
	}
}
