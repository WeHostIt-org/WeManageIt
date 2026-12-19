package recovery

import (
	"context"
	"strings"
	"testing"
	"time"

	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
)

// srvE is the Server an ephemeral drill server's agent enrolls as.
const srvE = "eeeeeeee-0000-4000-8000-00000000000e"

// fakeCloud stands in for Cloud: a live provider is not part of the tests,
// so what Cloud does with the request is not verified here.
type fakeCloud struct {
	asked   []EphemeralSpec
	who     []string
	state   EphemeralState
	removes int
	goneOn  int
	// monthly is the catalog price, in micros of EUR; 0 is unknown.
	monthly int64
	found   string
}

// found is a server Cloud created that the drill did not record.
func (f *fakeCloud) Find(_ context.Context, _, name string) (string, bool) {
	if f.found != "" && name == f.found {
		return "cloud-1", true
	}
	return "", false
}

func (f *fakeCloud) Price(context.Context, string, string, string) (int64, string, bool) {
	return f.monthly, "EUR", f.monthly > 0
}

func (f *fakeCloud) Request(_ context.Context, u platform.User, spec EphemeralSpec) (string, error) {
	f.asked = append(f.asked, spec)
	f.who = append(f.who, u.Username)
	return "cloud-1", nil
}

func (f *fakeCloud) State(_ context.Context, id string) (EphemeralState, bool) {
	return f.state, id == "cloud-1"
}

func (f *fakeCloud) Remove(context.Context, platform.User, string, string) (bool, error) {
	f.removes++
	return f.removes >= f.goneOn, nil
}

func (f *fakeCloud) Connection(_ context.Context, id string) (string, string, bool) {
	return "Example Cloud", "", id == "conn-1"
}

func (f *fakeCloud) Connections(context.Context) []CatalogEntry {
	return []CatalogEntry{{ID: "conn-1", Name: "Example Cloud"}}
}

// fakeSandbox stands in for the host's agent.
type fakeSandbox struct {
	ops      []string
	isolated bool
}

func (f *fakeSandbox) do(_ context.Context, server, op, run, image string) (SandboxState, error) {
	f.ops = append(f.ops, op+" "+server+" "+image)
	if op == "remove" {
		return SandboxState{Gone: true}, nil
	}
	return SandboxState{Isolated: f.isolated}, nil
}

func (d *drillFixture) kindTarget(in DrillTargetInput) (string, int, string) {
	d.t.Helper()
	in.Enabled, in.ReceivesCredentials = true, true
	w := d.as("admin", "admin", "POST", "/api/recovery/drill-targets", in, tenant.Platform)
	if w.Code != 200 {
		return "", w.Code, w.Body.String()
	}
	return decode[map[string]string](d.t, w)["id"], 200, ""
}

func TestCloudDrillTargets(t *testing.T) {
	d := newDrillFixture(t)
	plan := d.publish("Shop", drillPlan())
	cloud := cloudTarget()
	// Without Cloud in the edition, a cloud target cannot be saved.
	if _, code, msg := d.kindTarget(cloud); code != 400 || !strings.Contains(msg, "not available") {
		t.Fatalf("no Cloud: %d %s", code, msg)
	}
	fc := &fakeCloud{state: EphemeralState{State: "preparing"}, goneOn: 1000, monthly: 7_300_000}
	d.m.Ephemeral = fc
	if _, code, _ := d.kindTarget(DrillTargetInput{Name: "Bad", Kind: TargetCloud, CloudConnection: "conn-2", CloudType: "cx22", CloudLocation: "fsn1", CloudImage: "debian-12"}); code != 400 {
		t.Fatalf("an unknown connection: %d", code)
	}
	target, code, msg := d.kindTarget(cloud)
	if code != 200 {
		t.Fatalf("cloud target: %d %s", code, msg)
	}
	pv := d.drillPreview("admin", "admin", plan.ID, target)
	if len(pv.Problems) != 0 || !pv.NeedsSignIn || !strings.Contains(strings.Join(pv.Isolation, " "), "Example Cloud") {
		t.Fatalf("preview: %+v", pv)
	}
	run, code, msg := d.drill("admin", "admin", plan.ID, target)
	if code != 201 {
		t.Fatalf("drill: %d %s", code, msg)
	}
	// One drill at a time on a target.
	if _, code, _ := d.drill("admin", "admin", plan.ID, target); code != 409 {
		t.Fatalf("a second drill on the target: %d", code)
	}
	// The drill asks Cloud for its server as its person, then waits: no
	// step starts before the server's agent enrolled.
	d.tick()
	d.tick()
	if len(fc.asked) != 1 || fc.who[0] != "admin" || fc.asked[0].Type != "cx22" || !strings.HasPrefix(fc.asked[0].Name, "wmi-drill-") || fc.asked[0].RunID != run.ID {
		t.Fatalf("asked %+v as %v", fc.asked, fc.who)
	}
	if len(d.dex.works["restore"]) != 0 {
		t.Fatal("a step started before the ephemeral server was up")
	}
	fc.state = EphemeralState{State: "ready", ServerID: srvE, Monthly: 7_300_000, Currency: "EUR"}
	d.tick()
	d.dex.set("restore", stSucceeded, "Restore test passed")
	d.dex.startOut["check"] = Outcome{State: stSucceeded, Message: "The agent answers"}
	d.tick()
	d.tick()
	d.tick()
	got := d.run("admin", "admin", run.ID)
	if got.State != runSucceeded {
		t.Fatalf("state %s: %+v", got.State, got.Steps)
	}
	if works := d.dex.works["restore"]; len(works) != 1 || works[0].Server != srvE || !works[0].Drill {
		t.Fatalf("restore ran as %+v", works)
	}
	// Cleanup removes the server, and waits until Cloud says it is gone.
	d.tick()
	if got = d.run("admin", "admin", run.ID); got.Cleanup != "pending" || fc.removes == 0 {
		t.Fatalf("cleanup %q after %d removes", got.Cleanup, fc.removes)
	}
	fc.goneOn = 0
	d.tick()
	if got = d.run("admin", "admin", run.ID); got.Cleanup != cleanupCleaned {
		t.Fatalf("cleanup %q after %d removes", got.Cleanup, fc.removes)
	}

	// A server that does not come up in time stops the drill, and what
	// was asked for is removed.
	fc.state, fc.removes = EphemeralState{State: "preparing"}, 0
	run, code, msg = d.drill("admin", "admin", plan.ID, target)
	if code != 201 {
		t.Fatalf("drill: %d %s", code, msg)
	}
	d.tick()
	d.clock = d.clock.Add(31 * time.Minute)
	d.tick()
	got = d.run("admin", "admin", run.ID)
	if got.State != runFailed || !strings.Contains(got.Outcome, "not ready within the 30 minutes") {
		t.Fatalf("state %s: %q", got.State, got.Outcome)
	}
	d.tick()
	d.tick()
	if fc.removes == 0 {
		t.Fatal("the server asked for was not removed")
	}
}

func cloudTarget() DrillTargetInput {
	return DrillTargetInput{Name: "Ephemeral", Kind: TargetCloud, CloudConnection: "conn-1", CloudType: "cx22", CloudLocation: "fsn1", CloudImage: "debian-12",
		DrillCostCap: "1", MonthlyCostCap: "5"}
}

func TestDockerDrillTargets(t *testing.T) {
	d := newDrillFixture(t)
	plan := d.publish("Shop", drillPlan())
	sb := &fakeSandbox{isolated: true}
	d.m.Sandbox = sb.do
	if _, code, _ := d.kindTarget(DrillTargetInput{Name: "Docker", Kind: TargetDocker, ServerID: srvC, SandboxImage: "Not An Image"}); code != 400 {
		t.Fatalf("a bad image: %d", code)
	}
	// The host passes the same checks as a Server target: it needs the tag.
	if _, code, _ := d.kindTarget(DrillTargetInput{Name: "Docker", Kind: TargetDocker, ServerID: srvB, SandboxImage: "alpine:3.20"}); code != 400 {
		t.Fatalf("an untagged host: %d", code)
	}
	target, code, msg := d.kindTarget(DrillTargetInput{Name: "Docker", Kind: TargetDocker, ServerID: srvC, SandboxImage: "alpine:3.20"})
	if code != 200 {
		t.Fatalf("docker target: %d %s", code, msg)
	}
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
	got := d.run("admin", "admin", run.ID)
	if got.State != runSucceeded || len(sb.ops) == 0 || sb.ops[0] != "create "+srvC+" alpine:3.20" {
		t.Fatalf("state %s, sandbox %v", got.State, sb.ops)
	}
	d.tick()
	if got = d.run("admin", "admin", run.ID); got.Cleanup != cleanupCleaned || sb.ops[len(sb.ops)-1] != "remove "+srvC+" " {
		t.Fatalf("cleanup %q, sandbox %v", got.Cleanup, sb.ops)
	}
	// A sandbox that cannot be shown to be set apart stops the drill
	// before any step.
	sb.isolated, sb.ops = false, nil
	before := len(d.dex.works["restore"])
	run, _, _ = d.drill("admin", "admin", plan.ID, target)
	d.tick()
	got = d.run("admin", "admin", run.ID)
	if got.State != runFailed || !strings.Contains(got.Outcome, "set apart") || len(d.dex.works["restore"]) != before {
		t.Fatalf("state %s: %q", got.State, got.Outcome)
	}
}
