package recovery

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
)

// dnsOnly is the cutover plan without its maintenance step.
func dnsOnly() Definition {
	d := cutoverPlan()
	d.Stages[0].Steps = d.Stages[0].Steps[1:]
	d.Stages[0].Steps[0].DependsOn = nil
	return d
}

// pageOnly is the cutover plan with only its maintenance step.
func pageOnly() Definition {
	d := cutoverPlan()
	d.Stages[0].Steps = d.Stages[0].Steps[:1]
	return d
}

func cutStep(run Run, id string) RunStep {
	for _, s := range run.Steps {
		if s.StepID == id {
			return s
		}
	}
	return RunStep{}
}

func (c *cutoverFixture) olga() {
	c.rights["olga"] = map[string]bool{RightRun: true, RightView: true}
	c.users["olga"] = platform.User{ID: "olga", Username: "olga", Role: "operator"}
}

func (c *cutoverFixture) audits(action, outcome string) int {
	var n int
	if err := c.db.QueryRow(c.ctx, `SELECT count(*) FROM audit WHERE action=$1 AND outcome=$2`, action, outcome).Scan(&n); err != nil {
		c.t.Fatal(err)
	}
	return n
}

// switchedAndFailed starts the DNS-only plan, lets the cutover apply and
// gives up waiting for caches, so the step fails with its record switched.
func (c *cutoverFixture) switchedAndFailed() (Run, Plan) {
	c.t.Helper()
	plan := c.publish("Shop", dnsOnly())
	run, code, msg := c.startCutover("admin", "admin", plan.ID, "Shop")
	if code != 202 {
		c.t.Fatalf("start: %d %s", code, msg)
	}
	c.approvals[run.ApprovalID] = "approved"
	c.tick()
	c.tick()
	c.clock = c.clock.Add(13 * time.Minute)
	c.tick()
	got := c.run("admin", "admin", run.ID)
	if stepState(got, "dns") != stFailed || c.cut.value("r1") != "203.0.113.20" {
		c.t.Fatalf("step %+v, r1 %s", got.Steps[0], c.cut.value("r1"))
	}
	return got, plan
}

// A step reverted and run again is a new round: only an administrator with
// a recent sign-in runs it again, the records switch again, the run says
// so and offers Revert, and the first round stays in the history. Every
// apply, revert and refusal is in the audit log.
func TestCutoverRunAgainAfterARevertIsANewRound(t *testing.T) {
	c := newCutoverFixture(t)
	run, _ := c.switchedAndFailed()
	st := cutStep(run, "dns").Cutover
	if st == nil || !st.Switched || !st.CanRevert || !strings.Contains(cutStep(run, "dns").Message, "Revert puts the saved values back") {
		t.Fatalf("a failed cutover with switched records: %+v %q", st, cutStep(run, "dns").Message)
	}
	if w := c.as("admin", "admin", "POST", "/api/recovery/runs/"+run.ID+"/steps/dns/revert", RevertInput{Reason: "back"}, tenant.Platform); w.Code != 200 {
		t.Fatalf("revert: %d %s", w.Code, w.Body.String())
	}
	got := c.run("admin", "admin", run.ID)
	if st := cutStep(got, "dns").Cutover; st.Switched || st.CanRevert || c.cut.value("r1") != "203.0.113.10" {
		t.Fatalf("after revert: %+v, r1 %s", st, c.cut.value("r1"))
	}
	// Someone with the run right who is no administrator cannot.
	c.olga()
	retry := StepChoice{Confirm: "Point app at the recovery site", Note: "again"}
	if w := c.as("olga", "operator+right:recovery.run", "POST", "/api/recovery/runs/"+run.ID+"/steps/dns/retry", retry, tenant.Platform); w.Code != 403 {
		t.Fatalf("a retry by an operator: %d %s", w.Code, w.Body.String())
	}
	if w := c.as("olga", "operator+right:recovery.run", "POST", "/api/recovery/runs/"+run.ID+"/steps/dns/skip", StepChoice{Note: "skip"}, tenant.Platform); w.Code != 403 {
		t.Fatalf("a skip by an operator: %d %s", w.Code, w.Body.String())
	}
	// Without a recent sign-in, neither can an administrator.
	c.stepUp = false
	if w := c.as("admin", "admin", "POST", "/api/recovery/runs/"+run.ID+"/steps/dns/retry", retry, tenant.Platform); w.Code != 403 {
		t.Fatalf("a retry without a recent sign-in: %d", w.Code)
	}
	c.stepUp = true
	if w := c.as("admin", "admin", "POST", "/api/recovery/runs/"+run.ID+"/steps/dns/retry", retry, tenant.Platform); w.Code != 200 {
		t.Fatalf("retry: %d %s", w.Code, w.Body.String())
	}
	c.tick()
	c.tick()
	got = c.run("admin", "admin", run.ID)
	st = cutStep(got, "dns").Cutover
	if c.cut.value("r1") != "203.0.113.20" || st == nil || !st.Switched || !st.CanRevert || st.RevertedAt != nil || len(st.History) != 1 || st.History[0].RevertedBy != "admin" {
		t.Fatalf("second round: r1 %s, %+v", c.cut.value("r1"), st)
	}
	if w := c.as("admin", "admin", "POST", "/api/recovery/runs/"+run.ID+"/steps/dns/revert", RevertInput{Reason: "back again"}, tenant.Platform); w.Code != 200 || c.cut.value("r1") != "203.0.113.10" {
		t.Fatalf("second revert: %d %s, r1 %s", w.Code, w.Body.String(), c.cut.value("r1"))
	}
	// Each apply and revert carried its own key: none is answered from an
	// earlier one.
	seen := map[string]bool{}
	for _, k := range c.cut.keys {
		if seen[k] {
			t.Fatalf("a key was used twice: %v", c.cut.keys)
		}
		seen[k] = true
	}
	if len(c.cut.keys) != 4 {
		t.Fatalf("keys: %v", c.cut.keys)
	}
	if c.audits("recovery.cutover.apply", "success") != 2 || c.audits("recovery.cutover.revert", "started") != 2 || c.audits("recovery.cutover.retry", "refused") != 1 {
		t.Fatal("applies, reverts and refusals are not all in the audit log")
	}
}

// A revert while the step waits to run again leaves it failed: running it
// again is a new choice, not something the revert starts.
func TestCutoverRevertOfAPendingStepStopsIt(t *testing.T) {
	c := newCutoverFixture(t)
	run, _ := c.switchedAndFailed()
	if _, err := c.db.Exec(c.ctx, `UPDATE recovery_run_steps SET state='pending',not_before=$2 WHERE run_id::text=$1 AND step_id='dns'`, run.ID, c.clock.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	got := c.run("admin", "admin", run.ID)
	if st := cutStep(got, "dns").Cutover; !st.CanRevert {
		t.Fatalf("a pending step with switched records offers no revert: %+v", st)
	}
	if w := c.as("admin", "admin", "POST", "/api/recovery/runs/"+run.ID+"/steps/dns/revert", RevertInput{Reason: "back"}, tenant.Platform); w.Code != 200 {
		t.Fatalf("revert: %d %s", w.Code, w.Body.String())
	}
	if got := c.run("admin", "admin", run.ID); stepState(got, "dns") != stFailed {
		t.Fatalf("after revert: %s", stepState(got, "dns"))
	}
}

// Saved records changed in the database stop the cutover and its revert:
// the run's signed record keeps their key.
func TestCutoverRefusesSavedRecordsChangedInTheDatabase(t *testing.T) {
	c := newCutoverFixture(t)
	plan := c.publish("Shop", dnsOnly())
	run, code, msg := c.startCutover("admin", "admin", plan.ID, "Shop")
	if code != 202 {
		t.Fatalf("start: %d %s", code, msg)
	}
	if _, err := c.db.Exec(c.ctx, `UPDATE recovery_run_steps SET cutover=jsonb_set(cutover,'{records,0,to}','"198.51.100.66"') WHERE run_id::text=$1 AND step_id='dns'`, run.ID); err != nil {
		t.Fatal(err)
	}
	c.approvals[run.ApprovalID] = "approved"
	c.tick()
	c.tick()
	got := c.run("admin", "admin", run.ID)
	if len(c.cut.applied) != 0 || stepState(got, "dns") != stFailed || !strings.Contains(cutStep(got, "dns").Message, "signed record") {
		t.Fatalf("applied %v, step %+v", c.cut.applied, cutStep(got, "dns"))
	}
	if c.audits("recovery.cutover.apply", "refused") == 0 {
		t.Fatal("the refusal is not in the audit log")
	}

	// A saved value changed after the apply stops the revert, which would
	// otherwise write it.
	c2 := newCutoverFixture(t)
	run2, _ := c2.switchedAndFailed()
	if _, err := c2.db.Exec(c2.ctx, `UPDATE recovery_run_steps SET cutover=jsonb_set(cutover,'{records,0,from}','"198.51.100.66"') WHERE run_id::text=$1 AND step_id='dns'`, run2.ID); err != nil {
		t.Fatal(err)
	}
	if w := c2.as("admin", "admin", "POST", "/api/recovery/runs/"+run2.ID+"/steps/dns/revert", RevertInput{Reason: "back"}, tenant.Platform); w.Code != 409 || c2.cut.value("r1") != "203.0.113.20" {
		t.Fatalf("revert of changed records: %d %s, r1 %s", w.Code, w.Body.String(), c2.cut.value("r1"))
	}
}

// A maintenance step is saved as applied before the plugin is called, so a
// revert is possible after the plugin failed.
func TestMaintenanceIsRevertibleAfterAnError(t *testing.T) {
	c := newCutoverFixture(t)
	c.cut.maintErr = errors.New("timeout")
	plan := c.publish("Shop", pageOnly())
	run, code, msg := c.startCutover("admin", "admin", plan.ID, "Shop")
	if code != 202 {
		t.Fatalf("start: %d %s", code, msg)
	}
	c.approvals[run.ApprovalID] = "approved"
	c.tick()
	c.tick()
	got := c.run("admin", "admin", run.ID)
	st := cutStep(got, "page").Cutover
	if stepState(got, "page") != stFailed || st == nil || !st.CanRevert || !strings.Contains(cutStep(got, "page").Message, "Revert") {
		t.Fatalf("step %+v, saved %+v", cutStep(got, "page"), st)
	}
	c.cut.maintErr = nil
	if w := c.as("admin", "admin", "POST", "/api/recovery/runs/"+run.ID+"/steps/page/revert", RevertInput{Reason: "back"}, tenant.Platform); w.Code != 200 {
		t.Fatalf("revert: %d %s", w.Code, w.Body.String())
	}
	if len(c.cut.maintenance) != 2 || !c.cut.maintenance[0] || c.cut.maintenance[1] {
		t.Fatalf("maintenance calls: %v", c.cut.maintenance)
	}
}

// Only administrators see the records and values a run will change, and
// the providers' answers are reused briefly; AI clients see none of it.
func TestCutoverPreviewIsForAdministrators(t *testing.T) {
	c := newCutoverFixture(t)
	plan := c.publish("Shop", cutoverPlan())
	c.olga()
	pv := c.preview("olga", "operator+right:recovery.run", plan.ID)
	if len(pv.Cutovers) != 2 || len(pv.Cutovers[1].Records) != 0 || pv.Cutovers[1].Key != "" || !strings.Contains(pv.Cutovers[1].Problem, "Only an administrator") {
		t.Fatalf("preview for an operator: %+v", pv.Cutovers)
	}
	if c.cut.reads != 0 {
		t.Fatal("an operator's preview called the provider")
	}
	c.preview("admin", "admin", plan.ID)
	c.preview("admin", "admin", plan.ID)
	if c.cut.reads != 1 {
		t.Fatalf("two previews read the provider %d times", c.cut.reads)
	}
	c.clock = c.clock.Add(cutReadFor + time.Second)
	c.preview("admin", "admin", plan.ID)
	if c.cut.reads != 2 {
		t.Fatalf("a preview after the cache time read %d times", c.cut.reads)
	}
	// An AI client acting for an administrator.
	r := httptest.NewRequest("GET", "/api/recovery/plans/"+plan.ID+"/run-preview", &bytes.Buffer{})
	ctx := platform.WithUser(tenant.With(r.Context(), tenant.Platform), platform.User{ID: "admin", Username: "admin", Role: "admin"})
	ctx = platform.WithAIPrincipal(ctx, platform.AIPrincipal{Kind: "key", ID: "k1", UserID: "admin", Tier: "read"})
	w := httptest.NewRecorder()
	c.mux.ServeHTTP(w, r.WithContext(ctx))
	var ai RunPreview
	_ = json.Unmarshal(w.Body.Bytes(), &ai)
	for _, x := range ai.Cutovers {
		if len(x.Records) != 0 || x.Key != "" {
			t.Fatalf("an AI client saw cutover records: %d %+v", w.Code, x)
		}
	}
	if c.cut.reads != 2 {
		t.Fatal("an AI client's preview called the provider")
	}
}

// A save under a claim a revert replaced writes nothing.
func TestCutoverSavesAreFenced(t *testing.T) {
	c := newCutoverFixture(t)
	run, _ := c.switchedAndFailed()
	var fence int64
	var t0 int64
	if err := c.db.QueryRow(c.ctx, `SELECT fence,tenant_id FROM recovery_run_steps WHERE run_id::text=$1 AND step_id='dns'`, run.ID).Scan(&fence, &t0); err != nil {
		t.Fatal(err)
	}
	st, err := c.m.loadCutover(c.ctx, t0, run.ID, "dns")
	if err != nil {
		t.Fatal(err)
	}
	if w := c.as("admin", "admin", "POST", "/api/recovery/runs/"+run.ID+"/steps/dns/revert", RevertInput{Reason: "back"}, tenant.Platform); w.Code != 200 {
		t.Fatalf("revert: %d", w.Code)
	}
	// The poll that read the state before the revert saves it late.
	if err := c.m.saveCutover(c.ctx, c.db, t0, run.ID, "dns", fence, st); !errors.Is(err, errStaleCutover) {
		t.Fatalf("a stale save: %v", err)
	}
	after, _ := c.m.loadCutover(c.ctx, t0, run.ID, "dns")
	if after.RevertedAt == nil {
		t.Fatal("a stale save lost the revert")
	}
}

// Provider answers count only for the change with the same zone and ID.
func TestCutoverResultsMatchZoneAndID(t *testing.T) {
	results := []CutoverResult{{Zone: "z2", ID: "r1", OK: true}, {Zone: "z1", ID: "r1", OK: false, Error: "refused"}}
	if r, ok := resultFor(results, CutoverChange{Zone: "z1", ID: "r1"}); !ok || r.OK {
		t.Fatalf("matched %+v", r)
	}
	if _, ok := resultFor(results, CutoverChange{Zone: "z3", ID: "r1"}); ok {
		t.Fatal("an answer for another zone counted")
	}
}

// Two cutover steps cannot switch the same record.
func TestTwoCutoversOfOneRecordAreRefused(t *testing.T) {
	d := cutoverPlan()
	again := d.Stages[0].Steps[1]
	again.ID, again.Title, again.DependsOn = "dns2", "Point app again", []string{"dns"}
	again.Records = append([]RecordChange{}, again.Records...)
	again.Records[0].To = "203.0.113.21"
	d.Stages[0].Steps = append(d.Stages[0].Steps, again)
	if err := normalize(&d); err == nil || !strings.Contains(err.Error(), "both switch record") {
		t.Fatalf("two cutovers of one record: %v", err)
	}
}

// Cancelling a run with switched records says they stay switched.
func TestCancelSaysRecordsStaySwitched(t *testing.T) {
	c := newCutoverFixture(t)
	plan := c.publish("Shop", dnsOnly())
	run, code, msg := c.startCutover("admin", "admin", plan.ID, "Shop")
	if code != 202 {
		t.Fatalf("start: %d %s", code, msg)
	}
	c.approvals[run.ApprovalID] = "approved"
	c.tick()
	c.tick()
	if w := c.as("admin", "admin", "POST", "/api/recovery/runs/"+run.ID+"/cancel", RunAction{Reason: "stop"}, tenant.Platform); w.Code != 200 {
		t.Fatalf("cancel: %d %s", w.Code, w.Body.String())
	}
	got := c.run("admin", "admin", run.ID)
	if m := cutStep(got, "dns").Message; !strings.Contains(m, "stay switched") {
		t.Fatalf("message: %q", m)
	}
	if st := cutStep(got, "dns").Cutover; !st.Switched || !st.CanRevert {
		t.Fatalf("after cancel: %+v", st)
	}
}

// Resolvers are public addresses that name themselves.
func TestResolversArePublicAddresses(t *testing.T) {
	for _, a := range []string{"::ffff:10.0.0.1", "::ffff:127.0.0.1", "::ffff:198.51.100.1", "100.64.0.1", "100.100.2.136", "240.0.0.1", "198.18.0.1", "192.0.0.8",
		"64:ff9b::a00:1", "2002:a00:1::1", "2001::1", "2001:db8::1", "fd00::1", "fe80::1", "0.1.2.3", "203.0.113.5", "224.0.0.1"} {
		if _, err := resolversValid([]string{a}); err == nil {
			t.Errorf("%s was accepted", a)
		}
	}
	if _, err := resolversValid([]string{"1.1.1.1", "2606:4700:4700::1111", "9.9.9.9"}); err != nil {
		t.Fatalf("public resolvers: %v", err)
	}
}

// A record that is the only one of its name and type is verified only
// when its old value is gone from public DNS.
func TestCutoverVerifiesTheOldValueIsGone(t *testing.T) {
	c := newCutoverFixture(t)
	both := false
	c.m.Lookup = func(_ context.Context, _, _, _ string) ([]string, error) {
		if both {
			return []string{"203.0.113.10", "203.0.113.20"}, nil
		}
		return []string{"203.0.113.20"}, nil
	}
	both = true
	plan := c.publish("Shop", dnsOnly())
	run, code, msg := c.startCutover("admin", "admin", plan.ID, "Shop")
	if code != 202 {
		t.Fatalf("start: %d %s", code, msg)
	}
	c.approvals[run.ApprovalID] = "approved"
	c.tick()
	c.tick()
	c.clock = c.clock.Add(time.Minute)
	c.tick()
	if got := c.run("admin", "admin", run.ID); stepState(got, "dns") != stRunning {
		t.Fatalf("verified while the old value still answers: %s", stepState(got, "dns"))
	}
	both = false
	c.clock = c.clock.Add(time.Minute)
	c.tick()
	got := c.run("admin", "admin", run.ID)
	if stepState(got, "dns") != stSucceeded || !strings.Contains(cutStep(got, "dns").Evidence[0].Text, "no longer 203.0.113.10") {
		t.Fatalf("step %+v", cutStep(got, "dns"))
	}
}

// Failback takes the newest run that left records switched, and does not
// copy a value that looks like a secret.
func TestFailbackTakesSwitchedRecordsAndKeepsSecretsOut(t *testing.T) {
	c := newCutoverFixture(t)
	run, plan := c.switchedAndFailed()
	var t0 int64
	if err := c.db.QueryRow(c.ctx, `SELECT tenant_id FROM recovery_runs WHERE id::text=$1`, run.ID).Scan(&t0); err != nil {
		t.Fatal(err)
	}
	saved, err := c.m.lastSaved(c.ctx, t0, plan.ID)
	if err != nil || len(saved["dns"].Records) != 1 || !saved["dns"].Records[0].Applied {
		t.Fatalf("saved: %+v %v", saved, err)
	}
	if w := c.as("admin", "admin", "POST", "/api/recovery/runs/"+run.ID+"/steps/dns/revert", RevertInput{Reason: "back"}, tenant.Platform); w.Code != 200 {
		t.Fatalf("revert: %d", w.Code)
	}
	if saved, _ := c.m.lastSaved(c.ctx, t0, plan.ID); len(saved) != 0 {
		t.Fatalf("a reverted run still counts for failback: %+v", saved)
	}
	d := Definition{Stages: []Stage{{ID: "s1", Name: "Switch", Steps: []Step{{ID: "txt", Type: StepCutover, Title: "Verify domain", Provider: provider,
		Records: []RecordChange{{Zone: "z1", ID: "t1", Type: "TXT", Name: "example.com", To: "v=spf1 -all"}}}}}}}
	fb, _ := Failback(d, map[string]CutoverState{"txt": {Provider: provider, Records: []SavedRecord{{Zone: "z1", ID: "t1", Type: "TXT", Name: "example.com",
		From: "api_key=" + strings.Repeat("Ab3", 12), To: "v=spf1 -all", Applied: true}}}})
	s := fb.Stages[0].Steps[0]
	if s.Type != StepManual || strings.Contains(s.Instructions, "Ab3Ab3") {
		t.Fatalf("a secret-looking value was copied: %+v", s)
	}
}

// An AI client reading a run learns where traffic stands, not the records
// and values a cutover saved.
func TestAIClientsSeeNoCutoverValues(t *testing.T) {
	c := newCutoverFixture(t)
	run, _ := c.switchedAndFailed()
	req := httptest.NewRequest("GET", "/api/recovery/runs/"+run.ID, nil)
	ctx := platform.WithUser(tenant.With(req.Context(), tenant.Platform), platform.User{ID: "admin", Username: "admin", Role: "admin"})
	ctx = platform.WithAIPrincipal(ctx, platform.AIPrincipal{Kind: "key", ID: "k1", UserID: "admin", Tier: "read"})
	w := httptest.NewRecorder()
	c.mux.ServeHTTP(w, req.WithContext(ctx))
	if w.Code != 200 || strings.Contains(w.Body.String(), "203.0.113.") {
		t.Fatalf("an AI client read cutover values: %d", w.Code)
	}
	var got Run
	_ = json.Unmarshal(w.Body.Bytes(), &got)
	if st := cutStep(got, "dns").Cutover; st == nil || !st.Switched || len(st.Records) != 0 {
		t.Fatalf("what an AI client sees: %+v", st)
	}
}
