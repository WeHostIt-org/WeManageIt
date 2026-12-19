package recovery

import (
	"context"
	"slices"
	"strings"
	"testing"

	"wemanageit/internal/platform/tenant"
)

// TestDrillNetworkIsolation: before its first step a drill shows its Server
// reaches none of production (the plan's Servers on the target's ports and
// the endpoints listed), or stops (WMI-1484). The reach check itself is a
// stand-in here.
func TestDrillNetworkIsolation(t *testing.T) {
	d := newDrillFixture(t)
	plan := d.publish("Shop", drillPlan())
	if _, code, _ := d.kindTarget(DrillTargetInput{Name: "Bad", ServerID: srvC, ProductionEndpoints: []string{"db.example.com:5432"}}); code != 400 {
		t.Fatalf("a name as an endpoint: %d", code)
	}
	target, code, msg := d.kindTarget(DrillTargetInput{Name: "Scratch", ServerID: srvC, ProductionEndpoints: []string{"10.0.0.20:5432"}, ProductionPorts: []int{5432, 22}})
	if code != 200 {
		t.Fatalf("target: %d %s", code, msg)
	}
	// Reachable: the drill stops before any step.
	d.reachable = []ReachEndpoint{{Address: "10.0.0.11", Port: 5432}}
	run, code, msg := d.drill("admin", "admin", plan.ID, target)
	if code != 201 {
		t.Fatalf("drill: %d %s", code, msg)
	}
	d.tick()
	got := d.run("admin", "admin", run.ID)
	if got.State != runFailed || !strings.Contains(got.Outcome, "can reach production at 10.0.0.11:5432") || len(d.dex.works["restore"]) != 0 {
		t.Fatalf("state %s: %q", got.State, got.Outcome)
	}
	// What was tried: alpha (the plan's Server) on both ports and the
	// listed endpoint, never the drill's own Server.
	var tried []string
	for _, e := range d.reached {
		tried = append(tried, e.String())
	}
	slices.Sort(tried)
	if strings.Join(tried, " ") != "10.0.0.11:22 10.0.0.11:5432 10.0.0.20:5432" {
		t.Fatalf("tried %v", tried)
	}
	// Nothing reachable: the drill goes on, once.
	d.reachable, d.reached = nil, nil
	run, _, _ = d.drill("admin", "admin", plan.ID, target)
	d.tick()
	d.dex.set("restore", stSucceeded, "Restore test passed")
	d.dex.startOut["check"] = Outcome{State: stSucceeded, Message: "The agent answers"}
	d.tick()
	d.tick()
	d.tick()
	if got = d.run("admin", "admin", run.ID); got.State != runSucceeded || len(d.reached) != 3 {
		t.Fatalf("state %s after %d tries", got.State, len(d.reached))
	}
	d.tick()

	// A target with the check off drills without it, and says so.
	off := false
	tg2, code, msg := d.kindTarget(DrillTargetInput{Name: "Unchecked", ServerID: srvC, ReachCheck: &off})
	if code != 200 {
		t.Fatalf("target: %d %s", code, msg)
	}
	pv := d.drillPreview("admin", "admin", plan.ID, tg2)
	if !strings.Contains(strings.Join(pv.Isolation, " "), "not checked") {
		t.Fatalf("preview: %+v", pv.Isolation)
	}
	d.reached = nil
	if _, code, msg := d.drill("admin", "admin", plan.ID, tg2); code != 201 {
		t.Fatalf("drill: %d %s", code, msg)
	}
	d.tick()
	if len(d.reached) != 0 {
		t.Fatalf("checked a target with the check off: %v", d.reached)
	}
}

// TestProductionOnlyCredentials: a drill that would use a production-only
// credential, or hand the drill target a production-only repository's
// credentials, is refused.
func TestProductionOnlyCredentials(t *testing.T) {
	d := newDrillFixture(t)
	d.m.ProductionOptions = func(context.Context) ProductionOptionLists {
		return ProductionOptionLists{Credentials: []CatalogEntry{{ID: "cred-1", Name: "Production database"}}, Repositories: []CatalogEntry{{ID: "repo-1", Name: "Production backups"}},
			Integrations: []CatalogEntry{{ID: "pve-1", Name: "Production cluster"}}, CloudConnections: []CatalogEntry{{ID: "conn-1", Name: "Example Cloud"}}}
	}
	d.m.PolicyRepositories = func(context.Context, string) []string { return []string{"repo-1"} }
	plan := d.publish("Shop", drillPlan())
	target := d.target(srvC)
	if _, code, msg := d.drill("admin", "admin", plan.ID, target); code != 201 {
		t.Fatalf("before: %d %s", code, msg)
	}
	d.tick()
	// Only administrators change the lists, with known IDs only.
	if w := d.as("op", "operator", "PUT", "/api/recovery/production-credentials", ProductionCredentialsInput{}, tenant.Platform); w.Code != 403 {
		t.Fatalf("an operator: %d", w.Code)
	}
	if w := d.as("admin", "admin", "PUT", "/api/recovery/production-credentials", ProductionCredentialsInput{ProductionLists: ProductionLists{Repositories: []string{"repo-9"}}}, tenant.Platform); w.Code != 400 {
		t.Fatalf("an unknown repository: %d", w.Code)
	}
	if w := d.as("admin", "admin", "PUT", "/api/recovery/production-credentials", ProductionCredentialsInput{ProductionLists: ProductionLists{Credentials: []string{"cred-1"}, Repositories: []string{"repo-1"}}}, tenant.Platform); w.Code != 200 {
		t.Fatalf("save: %d %s", w.Code, w.Body.String())
	}
	got := decode[ProductionCredentials](t, d.as("admin", "admin", "GET", "/api/recovery/production-credentials", nil, tenant.Platform))
	if got.Version != 1 || len(got.Repositories) != 1 || len(got.Options.Credentials) != 1 {
		t.Fatalf("lists: %+v", got)
	}
	// A stale version is refused.
	if w := d.as("admin", "admin", "PUT", "/api/recovery/production-credentials", ProductionCredentialsInput{}, tenant.Platform); w.Code != 409 {
		t.Fatalf("a stale save: %d", w.Code)
	}
	d.tick()
	if _, code, msg := d.drill("admin", "admin", plan.ID, target); code != 400 || !strings.Contains(msg, "production-only repository") {
		t.Fatalf("a production-only repository: %d %s", code, msg)
	}
	// A step naming a production-only credential.
	def := drillPlan()
	def.Stages[0].Steps[0].Credential = "cred-1"
	if probs := d.m.productionProblems(d.ctx, int64(tenant.Platform), def, drillTargetRow{}); len(probs) != 2 || !strings.Contains(probs[0], "credential is production-only") {
		t.Fatalf("problems: %v", probs)
	}
}
