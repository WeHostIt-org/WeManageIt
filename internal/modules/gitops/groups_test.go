package gitops

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"wemanageit/internal/modules/fleets"
	"wemanageit/internal/platform"
)

// TestGroupStacks deploys one declared stack to every Docker environment of
// an environment group, with per-group and per-device variables from Git.
func TestGroupStacks(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	vault, _ := platform.NewVault(bytes.Repeat([]byte{5}, 32))
	if _, err := fleets.New(ctx, f.m.DB, vault, f.m.Jobs, f.m.Environments, f.m.Stacks, f.m.Git); err != nil {
		t.Fatal(err)
	}
	envs := map[string]string{}
	rows, _ := f.m.DB.Query(ctx, `SELECT name,id::text FROM environments`)
	for rows.Next() {
		var name, id string
		rows.Scan(&name, &id)
		envs[name] = id
	}
	rows.Close()
	if _, err := f.m.DB.Exec(ctx, `INSERT INTO fleet_groups(id,name,environment_ids) VALUES($1,'sites',$2)`, platform.ID(), []string{envs["data"], envs["edge"]}); err != nil {
		t.Fatal(err)
	}
	f.remote.push(infraURL, map[string]string{
		"resources/fleet.toml": `
[[stack]]
name = "agent"
group = "sites"
config_dir = "fleet"
compose = """
services:
  agent:
    image: busybox:${TAG:-1}
    environment:
      SITE: ${WMI_ENVIRONMENT}
      REGION: ${REGION}
      GROUP: ${WMI_GROUP}
"""
`,
		"fleet/groups/sites.env": "REGION=eu\nTAG=2\n",
		"fleet/devices/data.env": "TAG=3\n",
	})
	repo := idOf(f.call(t, f.admin, "POST", "/api/git/repositories", map[string]any{"name": "infra", "url": infraURL, "provider": "generic", "branch": "main"}, 200))
	sync := idOf(f.call(t, f.admin, "POST", "/api/gitops/syncs", map[string]any{"name": "fleet", "repositoryId": repo, "path": "resources"}, 200))
	plan := f.refresh(t, sync)
	if actions(plan) != "create stack:agent!, create stack:agent!" || plan.Steps[0].Environment != "data" || plan.Steps[1].Environment != "edge" {
		t.Fatalf("plan %s %+v", actions(plan), plan.Steps)
	}
	f.apply(t, sync, plan, "succeeded")
	for env, want := range map[string]string{"data": "busybox:3", "edge": "busybox:2"} {
		def, found, err := f.m.Stacks.Saved(ctx, envs[env], "agent")
		if err != nil || !found || !strings.Contains(def, want) || !strings.Contains(def, "SITE: "+env) || !strings.Contains(def, "REGION: eu") || !strings.Contains(def, "GROUP: sites") {
			t.Fatalf("%s: %q %v", env, def, err)
		}
	}
	if plan = f.refresh(t, sync); actions(plan) != "unchanged stack:agent, unchanged stack:agent" {
		t.Fatalf("replan %s", actions(plan))
	}
	// Removing an environment from the group leaves its stack to pruning.
	f.m.DB.Exec(ctx, `UPDATE fleet_groups SET environment_ids=$1`, []string{envs["edge"]})
	if plan = f.refresh(t, sync); actions(plan) != "unchanged stack:agent, retain stack:agent" {
		t.Fatalf("after leaving the group %s", actions(plan))
	}
}

func TestGroupStackValidation(t *testing.T) {
	for _, doc := range []string{
		"[[stack]]\nname = \"a\"\nenvironment = \"x\"\ngroup = \"g\"\ncompose = \"services: {}\"\n",
		"[[stack]]\nname = \"a\"\ncompose = \"services: {}\"\n",
		"[[stack]]\nname = \"a\"\nenvironment = \"x\"\nconfig_dir = \"fleet\"\ncompose = \"services: {}\"\n",
		"[[stack]]\nname = \"a\"\ngroup = \"g\"\nconfig_dir = \"../up\"\ncompose = \"services: {}\"\n",
	} {
		if _, err := Parse([]File{{"a.toml", doc}}); err == nil {
			t.Errorf("accepted %q", doc)
		}
	}
	if _, err := Parse([]File{{"a.toml", "[[stack]]\nname = \"a\"\ngroup = \"g\"\nconfig_dir = \"fleet\"\ncompose = \"services: {}\"\n"}}); err != nil {
		t.Error(err)
	}
}
