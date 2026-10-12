package gitops

import (
	"bytes"
	"context"
	"encoding/json"
	"strconv"
	"strings"
	"testing"

	"wemanageit/internal/modules/pangolin"
	"wemanageit/internal/modules/pangolin/pangolintest"
	"wemanageit/internal/platform"
)

const shopBlueprint = `public-resources:
  shop:
    name: Shop
    mode: http
    full-domain: shop.example.com
    auth:
      sso-enabled: true
    targets:
      - site: home
        hostname: web
        port: 80
        method: http
`

// TestPangolinBlueprints applies Pangolin blueprints from a resource sync:
// planned, applied through the Integration API and owned by the
// blueprint; drift is restored; resources WeManageIt publishing or Compose
// labels own block the plan; publishing refuses blueprint-owned resources;
// and undeclared blueprints are released without deleting anything.
func TestPangolinBlueprints(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	vault, _ := platform.NewVault(bytes.Repeat([]byte{5}, 32))
	pm, err := pangolin.New(ctx, f.m.DB, vault)
	if err != nil {
		t.Fatal(err)
	}
	labels := map[string]string{"pangolin.public-resources.db-tcp.name": "DB", "pangolin.public-resources.db-tcp.mode": "tcp"}
	containers := []pangolin.Container{
		{Name: "shop-web-1", Project: "shop", Service: "web", State: "running", Networks: []string{"shop_default"}, Ports: []pangolin.Port{{Private: 80, Protocol: "tcp"}}},
		{Name: "shop-db-1", Project: "shop", Service: "db", State: "running", Labels: labels},
	}
	pm.Containers = func(context.Context, string) ([]pangolin.Container, error) { return containers, nil }
	pm.Environments = f.m.Environments
	pm.Register(f.mux)
	f.m.Pangolin = pm

	p := pangolintest.New()
	defer p.Close()
	p.Contract(t)
	p.Lock()
	p.Sites = []*pangolintest.Site{{SiteID: 1, NiceID: "home", Name: "Home", Type: "newt", Online: true, Org: "acme"}}
	p.Domains = []*pangolintest.Domain{{DomainID: "d1", BaseDomain: "example.com", Verified: true, Org: "acme"}}
	legacy, port := "legacy.example.com", 5432
	p.Resources = []*pangolintest.Resource{
		{ResourceID: 7, NiceID: "legacy", Name: "Legacy", Mode: "http", FullDomain: &legacy, Enabled: true, Org: "acme"},
		{ResourceID: 8, NiceID: "db-tcp", Name: "DB", Mode: "tcp", ProxyPort: &port, Enabled: true, Org: "acme"},
	}
	p.Unlock()
	conn := idOf(f.call(t, f.admin, "POST", "/api/pangolin/connections", map[string]any{"name": "Edge", "url": p.API(), "orgId": "acme", "apiKey": "org-key", "caPem": p.CA()}, 200))
	var edge string
	f.m.DB.QueryRow(ctx, `SELECT id::text FROM environments WHERE name='edge'`).Scan(&edge)
	f.call(t, f.admin, "POST", "/api/pangolin/connections/"+conn+"/sync", nil, 200)
	f.call(t, f.admin, "PUT", "/api/pangolin/connections/"+conn+"/sites/1/link", map[string]string{"environmentId": edge}, 200)
	// WeManageIt publishing owns legacy; Compose labels own db-tcp.
	f.m.DB.Exec(ctx, `INSERT INTO pangolin_managed(connection_id,kind,external_id,workload,owner) VALUES($1,'resource','7',$2,'wemanageit')`, conn, edge+"/container/legacy")
	var inv pangolin.Inventory
	json.Unmarshal(f.call(t, f.admin, "GET", "/api/pangolin/connections/"+conn+"/inventory", nil, 200), &inv)
	owners := map[string]string{}
	for _, r := range inv.Resources {
		owners[r.NiceID] = r.ManagedBy
	}
	if !strings.HasPrefix(owners["db-tcp"], "Compose labels ("+edge+"/shop)") || !strings.HasPrefix(owners["legacy"], "WeManageIt publishing") {
		t.Fatalf("owners %+v", owners)
	}

	infra := idOf(f.call(t, f.admin, "POST", "/api/git/repositories", map[string]any{"name": "infra", "url": infraURL, "provider": "generic", "branch": "main"}, 200))
	f.remote.push(infraURL, map[string]string{
		"resources/pangolin.toml": "[[pangolin_blueprint]]\nname = \"shop\"\nconnection = \"Edge\"\nfile = \"pangolin/shop.yaml\"\n",
		"pangolin/shop.yaml":      shopBlueprint,
	})
	sync := idOf(f.call(t, f.admin, "POST", "/api/gitops/syncs", map[string]any{"name": "production", "repositoryId": infra, "path": "resources"}, 200))
	plan := f.refresh(t, sync)
	if actions(plan) != "create pangolin_blueprint:shop" || !strings.Contains(strings.Join(plan.Steps[0].Notes, "|"), "Creates shop in Pangolin.") || plan.Steps[0].Environment != "Edge" {
		t.Fatalf("plan %s %+v", actions(plan), plan.Steps)
	}
	if j := f.apply(t, sync, plan, "succeeded"); !strings.Contains(j.Output, "Pangolin applied the blueprint to Edge.") || !strings.Contains(j.Output, "1 resource(s) are now configured from this blueprint.") {
		t.Fatalf("apply output %s", j.Output)
	}
	p.Lock()
	var shop *pangolintest.Resource
	for _, r := range p.Resources {
		if r.NiceID == "shop" {
			shop = r
		}
	}
	targets := 0
	for _, tg := range p.Targets {
		if shop != nil && tg.ResourceID == shop.ResourceID && tg.IP == "web" && tg.Port == 80 && tg.SiteID == 1 {
			targets++
		}
	}
	applied := len(p.Blueprints)
	p.Unlock()
	if shop == nil || !shop.SSO || *shop.FullDomain != "shop.example.com" || targets != 1 || applied != 1 {
		t.Fatalf("applied %+v targets %d blueprints %d", shop, targets, applied)
	}
	var owner, workload string
	f.m.DB.QueryRow(ctx, `SELECT owner,workload FROM pangolin_managed WHERE external_id=$1`, strconv.Itoa(shop.ResourceID)).Scan(&owner, &workload)
	if owner != "blueprint" || workload != "blueprint:production/shop" {
		t.Fatalf("ownership %s %s", owner, workload)
	}
	if plan = f.refresh(t, sync); actions(plan) != "unchanged pangolin_blueprint:shop" {
		t.Fatalf("after apply %s", actions(plan))
	}

	// Changes made in Pangolin are drift; applying restores Git.
	p.Lock()
	drifted := "drift.example.com"
	shop.FullDomain = &drifted
	p.Unlock()
	plan = f.refresh(t, sync)
	if actions(plan) != "update pangolin_blueprint:shop" || !strings.Contains(strings.Join(plan.Steps[0].Notes, "|"), `Drift: shop: full-domain is "drift.example.com" in Pangolin, "shop.example.com" in Git`) {
		t.Fatalf("drift %s %+v", actions(plan), plan.Steps[0].Notes)
	}
	f.apply(t, sync, plan, "succeeded")
	p.Lock()
	restored := *shop.FullDomain
	p.Unlock()
	if restored != "shop.example.com" {
		t.Fatalf("drift not restored: %s", restored)
	}

	// Publishing refuses what the blueprint owns, and says where to change it.
	c, connection, err := pm.Connect(ctx, conn)
	if err != nil {
		t.Fatal(err)
	}
	pub, err := pm.PlanPublish(ctx, c, connection, pangolin.PublishInput{EnvironmentID: edge, Service: "shop/web", Port: 80, SiteID: 1, DomainID: "d1", Subdomain: "shop"})
	if err != nil || pub.OK || !strings.Contains(strings.Join(pub.Conflicts, "|"), "managed by the Pangolin blueprint production/shop in a resource sync; change it there") {
		t.Fatalf("publish over a blueprint %v %+v", err, pub.Conflicts)
	}

	// A blueprint may not take over what another owner manages.
	for key, want := range map[string]string{"legacy": "managed by WeManageIt publishing", "db-tcp": "managed by Compose labels"} {
		f.remote.push(infraURL, map[string]string{
			"resources/pangolin.toml": "[[pangolin_blueprint]]\nname = \"shop\"\nconnection = \"Edge\"\nfile = \"pangolin/shop.yaml\"\n",
			"pangolin/shop.yaml":      shopBlueprint + "  " + key + ":\n    name: Taken\n    mode: http\n    full-domain: " + key + ".example.com\n",
		})
		job := f.wait(t, f.call(t, f.admin, "POST", "/api/gitops/syncs/"+sync+"/refresh", nil, 202), "failed")
		if !strings.Contains(job.Output, want) {
			t.Fatalf("%s: %s", key, job.Output)
		}
	}
	// Compose labels claiming a blueprint's resource are reported.
	labels["pangolin.public-resources.shop.name"] = "Shop"
	f.call(t, f.admin, "POST", "/api/pangolin/connections/"+conn+"/sync", nil, 200)
	json.Unmarshal(f.call(t, f.admin, "GET", "/api/pangolin/connections/"+conn+"/inventory", nil, 200), &inv)
	if len(inv.Conflicts) != 1 || !strings.Contains(inv.Conflicts[0], "shop is declared by Compose labels on shop-db-1 and also managed by the Pangolin blueprint production/shop") {
		t.Fatalf("conflicts %+v", inv.Conflicts)
	}
	delete(labels, "pangolin.public-resources.shop.name")

	// Removing the declaration keeps the resources; with pruning the
	// blueprint's ownership is released, and Pangolin keeps them.
	f.remote.push(infraURL, map[string]string{"resources/other.toml": "[[stack]]\nname = \"monitoring\"\nenvironment = \"edge\"\ndeploy = false\ncompose = \"services: {}\\n\"\n"})
	if plan = f.refresh(t, sync); !strings.Contains(actions(plan), "retain pangolin_blueprint:shop") {
		t.Fatalf("undeclared %s", actions(plan))
	}
	var syncs []Sync
	json.Unmarshal(f.call(t, f.admin, "GET", "/api/gitops/syncs", nil, 200), &syncs)
	f.call(t, f.admin, "PUT", "/api/gitops/syncs/"+sync, map[string]any{"name": "production", "repositoryId": infra, "path": "resources", "prune": true, "version": syncs[0].Version}, 200)
	plan = f.refresh(t, sync)
	if !strings.Contains(actions(plan), "release pangolin_blueprint:shop") {
		t.Fatalf("pruned %s", actions(plan))
	}
	f.apply(t, sync, plan, "succeeded")
	var left int
	f.m.DB.QueryRow(ctx, `SELECT count(*) FROM pangolin_managed WHERE owner='blueprint'`).Scan(&left)
	p.Lock()
	still := false
	for _, r := range p.Resources {
		still = still || r.NiceID == "shop"
	}
	p.Unlock()
	if left != 0 || !still {
		t.Fatalf("release: %d blueprint rows, resource kept %v", left, still)
	}
}
