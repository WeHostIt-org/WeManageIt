package server

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"wemanageit/internal/modules/pangolin"
	"wemanageit/internal/modules/pangolin/pangolintest"
)

// waitJob waits for an execution to finish and returns its state and
// output.
func (f *backupFixture) waitJob(raw []byte) (string, string) {
	f.t.Helper()
	id := idFrom(raw)
	for deadline := time.Now().Add(60 * time.Second); time.Now().Before(deadline); time.Sleep(100 * time.Millisecond) {
		var j struct{ State, Output string }
		json.Unmarshal(f.call("GET", "/api/jobs/"+id, nil, 200), &j)
		if j.State == "succeeded" || j.State == "failed" || j.State == "cancelled" {
			return j.State, j.Output
		}
	}
	f.t.Fatal("execution did not finish")
	return "", ""
}

// TestPangolinPublish publishes a Compose service through Pangolin from a
// reviewed plan: conflicts and unreachable targets block it, applies are
// idempotent and refused when anything changed after review, partial
// failures are reported and undone, and unpublishing removes only what
// WeManageIt created.
func TestPangolinPublish(t *testing.T) {
	f := newBackupFixture(t)
	f.mu.Lock()
	f.containers = []any{
		dockerContainer("shop-web-1", "shop", "web", "running", map[string]string{"shop_default": "172.20.0.5"}, map[string]any{"PrivatePort": 80, "Type": "tcp"}),
		dockerContainer("shop-api-1", "shop", "api", "running", map[string]string{"shop_default": "172.20.0.6"}, map[string]any{"PrivatePort": 8080, "Type": "tcp"}),
		dockerContainer("isolated", "", "", "running", map[string]string{"other_net": "172.30.0.2"}, map[string]any{"PrivatePort": 8080, "Type": "tcp"}),
		dockerContainer("stopped", "", "", "exited", map[string]string{"shop_default": ""}),
	}
	newt := dockerContainer("newt", "", "", "running", map[string]string{"shop_default": "172.20.0.2"})
	newt["Image"] = "fosrl/newt:1.5.0"
	f.containers = append(f.containers, newt)
	f.mu.Unlock()
	p := pangolintest.New()
	defer p.Close()
	p.Lock()
	p.Sites = []*pangolintest.Site{{SiteID: 1, NiceID: "home", Name: "Home", Type: "newt", Online: true, Org: "acme"}, {SiteID: 2, NiceID: "edge", Name: "Edge", Type: "newt", Online: true, Org: "acme"}}
	p.Domains = []*pangolintest.Domain{{DomainID: "d1", BaseDomain: "example.com", Verified: true, Org: "acme"}, {DomainID: "d2", BaseDomain: "new.example.net", Org: "acme"}}
	p.RoleList = []*pangolintest.Role{{RoleID: 1, Name: "Admin", IsAdmin: true, Org: "acme"}, {RoleID: 2, Name: "Member", Org: "acme"}}
	p.Resources = []*pangolintest.Resource{
		{ResourceID: 5, NiceID: "taken", Name: "Taken", Mode: "http", FullDomain: pangolinPtr("taken.example.com"), Enabled: true, Org: "acme"},
		{ResourceID: 6, NiceID: "ssh", Name: "SSH", Mode: "tcp", ProxyPort: pangolinPtr(2222), Enabled: true, Org: "acme"},
	}
	p.Keys["partial"] = pangolintest.Key{Org: "acme", Actions: p.Except("createTarget")}
	p.Unlock()
	id := newPangolinConnection(f, p, "Edge", "org-key", nil)
	f.call("POST", "/api/pangolin/connections/"+id+"/sync", nil, 200)
	f.call("PUT", "/api/pangolin/connections/"+id+"/sites/1/link", map[string]string{"environmentId": f.server}, 200)

	shop := map[string]any{"environmentId": f.server, "service": "shop/web", "port": 80, "protocol": "http", "siteId": 1, "domainId": "d1", "subdomain": "shop", "sso": true, "roleIds": []int{2}}
	with := func(changes map[string]any) map[string]any {
		out := map[string]any{}
		for k, v := range shop {
			out[k] = v
		}
		for k, v := range changes {
			if v == nil {
				delete(out, k)
			} else {
				out[k] = v
			}
		}
		return out
	}
	plan := func(body map[string]any) pangolin.Plan {
		var pl pangolin.Plan
		json.Unmarshal(f.call("POST", "/api/pangolin/connections/"+id+"/publish/plan", body, 200), &pl)
		return pl
	}
	pl := plan(shop)
	checks := map[string]string{}
	for _, c := range pl.Checks {
		checks[c.Name] = c.State
	}
	if !pl.OK || !pl.Changes || len(pl.Steps) != 3 || pl.Target != "web:80" || checks["Workload"] != "ok" || checks["Port"] != "ok" || checks["Reachability"] != "ok" ||
		!strings.Contains(pl.Steps[0], "shop.example.com") || !strings.Contains(pl.Steps[2], "roles [2]") {
		t.Fatalf("plan %+v", pl)
	}
	// Conflicts block a plan; bad requests are refused outright.
	for change, want := range map[string]map[string]any{
		"is already resource Taken":       {"subdomain": "taken"},
		"Site Edge is not linked":         {"siteId": 2},
		"not verified":                    {"domainId": "d2"},
		"shares no Docker network":        {"service": nil, "container": "isolated", "port": 8080},
		"not running":                     {"service": nil, "container": "stopped"},
		"Proxy port 2222/tcp":             {"protocol": "tcp", "proxyPort": 2222, "sso": false, "roleIds": []int{}, "domainId": nil, "subdomain": nil},
		"no such container or Compose":    {"service": "shop/missing"},
		"has no site 9 in":                {"siteId": 9},
		"has no domain dX in this organi": {"domainId": "dX"},
	} {
		if got := plan(with(want)); got.OK || !strings.Contains(strings.Join(got.Conflicts, "|"), change) {
			t.Errorf("%s: %+v", change, got.Conflicts)
		}
	}
	for _, bad := range []map[string]any{
		{"protocol": "tcp", "proxyPort": 2223},
		{"port": 0},
		{"service": "web"},
		{"container": "x"},
		{"subdomain": "Bad_Sub"},
	} {
		f.call("POST", "/api/pangolin/connections/"+id+"/publish/plan", with(bad), 400)
	}
	// A raw TCP plan warns that Pangolin cannot authenticate it.
	if tcp := plan(with(map[string]any{"service": "shop/api", "port": 8080, "protocol": "tcp", "proxyPort": 18080, "sso": false, "roleIds": []int{}, "domainId": nil, "subdomain": nil})); !tcp.OK || !strings.Contains(strings.Join(tcp.Warnings, "|"), "no Pangolin authentication") {
		t.Fatalf("tcp %+v", tcp)
	}

	// Applying needs the reviewed plan, unchanged.
	f.call("POST", "/api/pangolin/connections/"+id+"/publish", shop, 400)
	if state, out := f.waitJob(f.call("POST", "/api/pangolin/connections/"+id+"/publish", with(map[string]any{"hash": "stale"}), 202)); state != "failed" || !strings.Contains(out, "changed since the plan was reviewed") {
		t.Fatalf("stale plan %s: %s", state, out)
	}
	state, out := f.waitJob(f.call("POST", "/api/pangolin/connections/"+id+"/publish", with(map[string]any{"hash": pl.Hash}), 202))
	if state != "succeeded" || !strings.Contains(out, "Created resource") || !strings.Contains(out, "Created target") {
		t.Fatalf("publish %s: %s", state, out)
	}
	p.Lock()
	var created *pangolintest.Resource
	for _, r := range p.Resources {
		if r.FullDomain != nil && *r.FullDomain == "shop.example.com" {
			created = r
		}
	}
	targets := 0
	for _, tg := range p.Targets {
		if created != nil && tg.ResourceID == created.ResourceID && tg.IP == "web" && tg.Port == 80 && tg.SiteID == 1 && *tg.Method == "http" {
			targets++
		}
	}
	p.Unlock()
	if created == nil || !created.SSO || len(created.Roles) != 1 || created.Roles[0] != 2 || targets != 1 {
		t.Fatalf("created %+v, %d targets", created, targets)
	}
	var managed []pangolin.Managed
	json.Unmarshal(f.call("GET", "/api/pangolin/connections/"+id+"/managed", nil, 200), &managed)
	if len(managed) != 2 || managed[0].Workload != f.server+"/service/shop/web" || managed[0].Owner != "wemanageit" || !managed[0].Created {
		t.Fatalf("managed %+v", managed)
	}
	// The new route is in the inventory, mapped to the service.
	var inv pangolin.Inventory
	json.Unmarshal(f.call("GET", "/api/pangolin/connections/"+id+"/inventory", nil, 200), &inv)
	if mp := pangolinResource(inv, "shop-web").Mappings; len(mp) != 1 || mp[0].State != "matched" || mp[0].Resource != "shop/web" {
		t.Fatalf("mapped %+v", mp)
	}

	// Applying the same thing again changes nothing.
	again := plan(shop)
	if again.Changes || !again.OK || again.Steps[0] != "Nothing to change: Pangolin already matches" {
		t.Fatalf("again %+v", again)
	}
	before := len(p.Requests)
	if state, out = f.waitJob(f.call("POST", "/api/pangolin/connections/"+id+"/publish", with(map[string]any{"hash": again.Hash}), 202)); state != "succeeded" || !strings.Contains(out, "nothing changed") {
		t.Fatalf("idempotent %s: %s", state, out)
	}
	for _, req := range p.Requests[before:] {
		if !strings.HasPrefix(req, "GET ") {
			t.Fatalf("repeated apply changed %s", req)
		}
	}
	// Changing access and port updates in place.
	changed := plan(with(map[string]any{"sso": false, "roleIds": []int{}}))
	if !changed.Changes || len(changed.Steps) != 1 || !strings.Contains(changed.Steps[0], "Leave Pangolin sign-in off") {
		t.Fatalf("changed %+v", changed)
	}
	if state, out = f.waitJob(f.call("POST", "/api/pangolin/connections/"+id+"/publish", with(map[string]any{"sso": false, "roleIds": []int{}, "hash": changed.Hash}), 202)); state != "succeeded" {
		t.Fatalf("update %s: %s", state, out)
	}
	p.Lock()
	sso, roles := created.SSO, len(created.Roles)
	p.Unlock()
	if sso || roles != 0 {
		t.Fatalf("access not changed: sso %v roles %d", sso, roles)
	}

	// A key that may not create targets leaves a resource behind; the
	// execution says so and the operation undoes it.
	partial := newPangolinConnection(f, p, "Partial", "partial", nil)
	f.call("POST", "/api/pangolin/connections/"+partial+"/sync", nil, 200)
	f.call("PUT", "/api/pangolin/connections/"+partial+"/sites/1/link", map[string]string{"environmentId": f.server}, 200)
	api := map[string]any{"environmentId": f.server, "service": "shop/api", "port": 8080, "protocol": "http", "siteId": 1, "domainId": "d1", "subdomain": "api"}
	var apiPlan pangolin.Plan
	json.Unmarshal(f.call("POST", "/api/pangolin/connections/"+partial+"/publish/plan", api, 200), &apiPlan)
	api["hash"] = apiPlan.Hash
	state, out = f.waitJob(f.call("POST", "/api/pangolin/connections/"+partial+"/publish", api, 202))
	if state != "failed" || !strings.Contains(out, "Creating the target needs a permission the API key lacks") || !strings.Contains(out, "1 object(s) were created before the failure") {
		t.Fatalf("partial %s: %s", state, out)
	}
	var ops []pangolin.Operation
	json.Unmarshal(f.call("GET", "/api/pangolin/connections/"+partial+"/operations", nil, 200), &ops)
	if len(ops) != 1 || ops[0].State != "failed" || len(ops[0].Steps) != 1 {
		t.Fatalf("operations %+v", ops)
	}
	f.call("POST", "/api/pangolin/operations/"+ops[0].ID+"/undo", nil, 200)
	json.Unmarshal(f.call("GET", "/api/pangolin/connections/"+partial+"/managed", nil, 200), &managed)
	p.Lock()
	left := len(p.Resources)
	p.Unlock()
	if left != 3 || len(managed) != 0 {
		t.Fatalf("after undo: %d resources, managed %+v", left, managed)
	}

	// Unpublishing removes only what WeManageIt created.
	if state, out = f.waitJob(f.call("POST", "/api/pangolin/connections/"+id+"/unpublish", map[string]any{"environmentId": f.server, "service": "shop/web"}, 202)); state != "succeeded" || !strings.Contains(out, "Removed resource") {
		t.Fatalf("unpublish %s: %s", state, out)
	}
	p.Lock()
	names := []string{}
	for _, r := range p.Resources {
		names = append(names, r.Name)
	}
	p.Unlock()
	if strings.Join(names, ",") != "Taken,SSH" {
		t.Fatalf("left %v", names)
	}
	f.call("POST", "/api/pangolin/connections/"+id+"/unpublish", map[string]any{"environmentId": f.server, "service": "shop/web"}, 404)
}
