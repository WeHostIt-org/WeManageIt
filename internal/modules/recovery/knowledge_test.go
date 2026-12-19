package recovery

import (
	"context"
	"strings"
	"testing"

	"wemanageit/internal/platform/tenant"
)

// TestKnowledgeDocs: the Knowledge store gets each published plan with its
// stages and steps and its last four quarters, as the quarterly report
// counts them; archived plans and other tenants' plans are left out.
func TestKnowledgeDocs(t *testing.T) {
	d := newDrillFixture(t)
	plan := d.publish("Shop", drillPlan())
	target := d.target(srvC)
	run, code, msg := d.drill("admin", "admin", plan.ID, target)
	if code != 201 {
		t.Fatalf("drill: %d %s", code, msg)
	}
	d.tick()
	d.dex.set("restore", stSucceeded, "Restore test passed")
	d.dex.startOut["check"] = Outcome{State: stSucceeded, Message: "The agent answers"}
	d.tick()
	d.tick()
	d.tick()
	if got := d.run("admin", "admin", run.ID); got.State != runSucceeded {
		t.Fatalf("state %s", got.State)
	}
	ctx := tenant.With(context.Background(), tenant.Platform)
	docs, err := d.m.KnowledgeDocs(ctx)
	if err != nil || len(docs) != 1 || docs[0].Ref != plan.ID || docs[0].Title != "Shop" {
		t.Fatalf("docs %+v %v", docs, err)
	}
	body := docs[0].Body
	for _, want := range []string{"Recovery plan Shop.", "Stage Servers:", "- Restore alpha (restore)", "2026-Q4: 1 drills (1 succeeded), 0 live runs (0 succeeded); the last ended succeeded on 2026-12-16."} {
		if !strings.Contains(body, want) {
			t.Fatalf("body lacks %q:\n%s", want, body)
		}
	}
	// The text follows the plan's runs, not the calendar: a new quarter
	// changes nothing until the plan runs.
	d.clock = d.clock.AddDate(0, 6, 0)
	if again, _ := d.m.KnowledgeDoc(ctx, plan.ID); again.Body != body {
		t.Fatalf("text changed with the calendar:\n%s\n%s", body, again.Body)
	}
	if _, ok := d.m.KnowledgeDoc(tenant.With(context.Background(), tenant.ID(7)), plan.ID); ok {
		t.Fatal("another tenant read the plan")
	}
	if _, err := d.m.DB.Exec(ctx, `UPDATE recovery_plans SET archived_at=now() WHERE id::text=$1`, plan.ID); err != nil {
		t.Fatal(err)
	}
	if _, ok := d.m.KnowledgeDoc(ctx, plan.ID); ok {
		t.Fatal("an archived plan is still indexed")
	}
}
