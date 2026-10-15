package gitops

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"sync"
	"testing"

	"wemanageit/internal/modules/plugins"
	"wemanageit/internal/pluginkit"
)

// fakeSyncs is a plugin that adds [[edge_blueprint]]: its state is the
// declaration's file, "taken" in it is a conflict, and drift can be set.
type fakeSyncs struct {
	mu      sync.Mutex
	drift   []string
	applied []string
	release []string
}

func (f *fakeSyncs) SyncKinds(context.Context) (map[string]plugins.SyncKind, error) {
	p := &plugins.Installed{ID: "dev.example.edge", Manifest: pluginkit.Manifest{Name: "Edge", Connection: pluginkit.Connection{Multiple: true}}}
	return map[string]plugins.SyncKind{"edge_blueprint": {Kind: "edge_blueprint", Label: "Edge blueprint", Plugin: p, Connections: map[string]string{"Edge": "c1"}}}, nil
}

func (f *fakeSyncs) PlanSync(_ context.Context, k plugins.SyncKind, owner string, decl map[string]any) (plugins.SyncPlan, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if decl["connection"] != "Edge" {
		return plugins.SyncPlan{}, fmt.Errorf("connection %q is not an Edge connection", decl["connection"])
	}
	content, _ := decl["fileContent"].(string)
	p := plugins.SyncPlan{State: content, Drift: f.drift, Notes: []string{"Planned for " + owner}, ConnectionID: k.Connections["Edge"]}
	if strings.Contains(content, "taken") {
		p.Conflicts = []string{"taken is managed by another owner"}
	}
	return p, nil
}

func (f *fakeSyncs) ApplySync(_ context.Context, _ plugins.SyncKind, conn, owner string, decl map[string]any, out io.Writer) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	fmt.Fprintln(out, "Edge applied the blueprint.")
	f.applied = append(f.applied, conn+" "+owner+" "+decl["name"].(string))
	f.drift = nil
	return nil
}

func (f *fakeSyncs) ReleaseSync(_ context.Context, _ plugins.SyncKind, conn, owner string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.release = append(f.release, conn+" "+owner)
	return nil
}

// TestPluginSyncKinds declares a table a plugin adds in a resource sync:
// planned and applied by the plugin and owned by the sync; drift is
// applied again; conflicts block the plan; undeclared ones are retained,
// and released with pruning. Tables no plugin adds, and typos in Core's
// own tables, are refused.
func TestPluginSyncKinds(t *testing.T) {
	f := setup(t)
	fake := &fakeSyncs{}
	f.m.Plugins = fake
	declaration := "[[edge_blueprint]]\nname = \"shop\"\nconnection = \"Edge\"\nfile = \"edge/shop.yaml\"\nafter = [\"monitoring\"]\n" +
		"[[stack]]\nname = \"monitoring\"\nenvironment = \"edge\"\ndeploy = false\ncompose = \"services: {}\\n\"\n"
	infra := idOf(f.call(t, f.admin, "POST", "/api/git/repositories", map[string]any{"name": "infra", "url": infraURL, "provider": "generic", "branch": "main"}, 200))
	f.remote.push(infraURL, map[string]string{"resources/edge.toml": declaration, "edge/shop.yaml": "shop: web\n"})
	sync := idOf(f.call(t, f.admin, "POST", "/api/gitops/syncs", map[string]any{"name": "production", "repositoryId": infra, "path": "resources"}, 200))
	plan := f.refresh(t, sync)
	if actions(plan) != "create stack:monitoring, create edge_blueprint:shop" || plan.Steps[1].Environment != "Edge" || !strings.Contains(strings.Join(plan.Steps[1].Notes, "|"), "Planned for production/shop") {
		t.Fatalf("plan %s %+v", actions(plan), plan.Steps)
	}
	if j := f.apply(t, sync, plan, "succeeded"); !strings.Contains(j.Output, "Edge applied the blueprint.") {
		t.Fatalf("apply output %s", j.Output)
	}
	if strings.Join(fake.applied, "|") != "c1 production/shop shop" {
		t.Fatalf("applied %v", fake.applied)
	}
	if plan = f.refresh(t, sync); actions(plan) != "unchanged stack:monitoring, unchanged edge_blueprint:shop" {
		t.Fatalf("after apply %s", actions(plan))
	}
	fake.mu.Lock()
	fake.drift = []string{"shop: full-domain changed in Edge"}
	fake.mu.Unlock()
	if plan = f.refresh(t, sync); actions(plan) != "unchanged stack:monitoring, update edge_blueprint:shop" || !strings.Contains(strings.Join(plan.Steps[1].Notes, "|"), "Drift: shop: full-domain changed in Edge; applying restores Git.") {
		t.Fatalf("drift %s %+v", actions(plan), plan.Steps[1].Notes)
	}
	f.apply(t, sync, plan, "succeeded")

	// Conflicts the plugin reports, unknown connections, tables no plugin
	// adds and typos in Core's tables fail the refresh.
	for content, want := range map[string]string{
		strings.Replace(declaration, "edge/shop.yaml", "edge/taken.yaml", 1):                                   "taken is managed by another owner",
		strings.Replace(declaration, `connection = "Edge"`, `connection = "Other"`, 1):                         `connection "Other" is not an Edge connection`,
		"[[mail_domain]]\nname = \"example\"\n":                                                                "no installed plugin adds [[mail_domain]]",
		"[[stack]]\nname = \"x\"\nenvironment = \"edge\"\ncompose = \"services: {}\\n\"\ncompsoe = \"typo\"\n": `unknown key "stack.compsoe"`,
	} {
		f.remote.push(infraURL, map[string]string{"resources/edge.toml": content, "edge/shop.yaml": "shop: web\n", "edge/taken.yaml": "taken: web\n"})
		job := f.wait(t, f.call(t, f.admin, "POST", "/api/gitops/syncs/"+sync+"/refresh", nil, 202), "failed")
		if !strings.Contains(job.Output, want) {
			t.Fatalf("want %q in %s", want, job.Output)
		}
	}

	// Leaving Git retains it; with pruning the plugin releases it.
	f.remote.push(infraURL, map[string]string{"resources/other.toml": "[[stack]]\nname = \"monitoring\"\nenvironment = \"edge\"\ndeploy = false\ncompose = \"services: {}\\n\"\n"})
	if plan = f.refresh(t, sync); !strings.Contains(actions(plan), "retain edge_blueprint:shop") {
		t.Fatalf("undeclared %s", actions(plan))
	}
	var syncs []Sync
	json.Unmarshal(f.call(t, f.admin, "GET", "/api/gitops/syncs", nil, 200), &syncs)
	f.call(t, f.admin, "PUT", "/api/gitops/syncs/"+sync, map[string]any{"name": "production", "repositoryId": infra, "path": "resources", "prune": true, "version": syncs[0].Version}, 200)
	if plan = f.refresh(t, sync); !strings.Contains(actions(plan), "release edge_blueprint:shop") {
		t.Fatalf("pruned %s", actions(plan))
	}
	f.apply(t, sync, plan, "succeeded")
	if strings.Join(fake.release, "|") != "c1 production/shop" {
		t.Fatalf("released %v", fake.release)
	}
	if plan = f.refresh(t, sync); strings.Contains(actions(plan), "edge_blueprint") {
		t.Fatalf("still owned %s", actions(plan))
	}
}
