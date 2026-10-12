package server

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"wemanageit/internal/modules/pangolin"
	"wemanageit/internal/modules/pangolin/pangolintest"
)

// dockerContainer is a container as Docker's /containers/json lists it.
func dockerContainer(name, project, service, state string, networks map[string]string, ports ...map[string]any) map[string]any {
	nets := map[string]any{}
	for n, ip := range networks {
		nets[n] = map[string]any{"IPAddress": ip}
	}
	labels := map[string]string{}
	if service != "" {
		labels["com.docker.compose.project"], labels["com.docker.compose.service"] = project, service
	}
	if ports == nil {
		ports = []map[string]any{}
	}
	return map[string]any{"Id": strings.Repeat("a", 64), "Names": []string{"/" + name}, "Image": "example/" + name + ":1", "ImageID": "sha256:" + strings.Repeat("b", 64),
		"State": state, "Labels": labels, "Ports": ports, "NetworkSettings": map[string]any{"Networks": nets}}
}

func pangolinPtr[T any](v T) *T { return &v }

// pangolinResource finds an imported resource by name.
func pangolinResource(inv pangolin.Inventory, name string) pangolin.ResourceView {
	for _, r := range inv.Resources {
		if r.Name == name {
			return r
		}
	}
	return pangolin.ResourceView{}
}

// pangolinShop gives the fixture's server a shop of containers and the
// stand-in resources, targets and private resources that reach them.
func pangolinShop(f *backupFixture) *pangolintest.Server {
	p := pangolintest.New()
	f.t.Cleanup(p.Close)
	shop := map[string]string{"shop_default": ""}
	f.mu.Lock()
	f.containers = []any{
		dockerContainer("shop-web-1", "shop", "web", "running", map[string]string{"shop_default": "172.20.0.5"}, map[string]any{"PrivatePort": 80, "Type": "tcp"}),
		dockerContainer("shop-web-2", "shop", "web", "running", map[string]string{"shop_default": "172.20.0.6"}, map[string]any{"PrivatePort": 80, "Type": "tcp"}),
		dockerContainer("shop-db-1", "shop", "db", "running", map[string]string{"shop_default": "172.20.0.4"}, map[string]any{"PrivatePort": 5432, "Type": "tcp"}),
		dockerContainer("shop-admin-1", "shop", "admin", "running", map[string]string{"shop_default": "172.20.0.7"}),
		dockerContainer("billing", "", "", "running", map[string]string{"bridge": "172.17.0.3"}, map[string]any{"PrivatePort": 8080, "PublicPort": 18080, "Type": "tcp"}),
		dockerContainer("a1", "", "", "running", map[string]string{"bridge": "172.17.0.4"}, map[string]any{"PrivatePort": 443, "PublicPort": 8443, "IP": "127.0.0.1", "Type": "tcp"}),
		dockerContainer("a2", "", "", "running", map[string]string{"bridge": "172.17.0.5"}, map[string]any{"PrivatePort": 8443, "PublicPort": 8443, "IP": "0.0.0.0", "Type": "tcp"}),
		dockerContainer("legacy", "", "", "exited", shop),
	}
	f.mu.Unlock()

	p.Lock()
	p.Sites = []*pangolintest.Site{{SiteID: 1, NiceID: "home", Name: "Home", Type: "newt", Online: true, Org: "acme"}, {SiteID: 2, NiceID: "edge", Name: "Edge", Type: "newt", Online: false, Org: "acme"}}
	p.Domains = []*pangolintest.Domain{{DomainID: "d1", BaseDomain: "example.com", Verified: true, Org: "acme"}}
	resource := func(id int, name, mode string, sso bool, target pangolintest.Target) {
		r := &pangolintest.Resource{ResourceID: id, NiceID: strings.ToLower(name), Name: name, Mode: mode, SSO: sso, Enabled: true, Org: "acme"}
		if mode == "http" {
			r.FullDomain = pangolinPtr(strings.ToLower(name) + ".example.com")
		} else {
			r.ProxyPort = pangolinPtr(target.Port)
		}
		p.Resources = append(p.Resources, r)
		target.ResourceID, target.TargetID, target.Enabled, target.Mode = id, id*10, true, mode
		p.Targets = append(p.Targets, &target)
	}
	resource(1, "Shop", "http", true, pangolintest.Target{SiteID: 1, IP: "web", Port: 80})
	resource(2, "Billing", "http", false, pangolintest.Target{SiteID: 1, IP: "127.0.0.1", Port: 18080})
	resource(3, "DB", "tcp", false, pangolintest.Target{SiteID: 1, IP: "172.20.0.99", Port: 5432})
	resource(4, "Ambiguous", "http", false, pangolintest.Target{SiteID: 1, IP: "127.0.0.1", Port: 8443})
	resource(5, "Remote", "http", false, pangolintest.Target{SiteID: 2, IP: "web", Port: 80})
	resource(6, "Admin", "http", true, pangolintest.Target{SiteID: 1, IP: "172.20.0.7", Port: 9000})
	resource(7, "Legacy", "http", false, pangolintest.Target{SiteID: 1, IP: "legacy", Port: 80})
	p.Private = []*pangolintest.PrivateResource{
		{SiteResourceID: 81, SiteID: 1, NiceID: "db", Name: "Database", Mode: "host", Destination: "shop-db-1", TCPPortRangeString: "5432", Enabled: true, Org: "acme"},
		{SiteResourceID: 82, SiteID: 1, NiceID: "lan", Name: "LAN", Mode: "cidr", Destination: "10.0.0.0/24", TCPPortRangeString: "*", Enabled: true, Org: "acme"},
		{SiteResourceID: 83, SiteID: 1, NiceID: "host", Name: "Host", Mode: "host", Destination: "127.0.0.1", TCPPortRangeString: "22", Enabled: true, Org: "acme"},
	}
	p.Unlock()
	return p
}

// TestPangolinInventory imports sites, resources, targets, private
// resources and domains, maps targets to containers and Compose services on
// the server a site is linked to, and shows ambiguous and unmapped targets
// instead of guessing.
func TestPangolinInventory(t *testing.T) {
	f := newBackupFixture(t)
	p := pangolinShop(f)

	id := newPangolinConnection(f, p, "Edge", "org-key", nil)
	var inv pangolin.Inventory
	json.Unmarshal(f.call("POST", "/api/pangolin/connections/"+id+"/sync", nil, 200), &inv)
	if len(inv.Sites) != 2 || len(inv.Resources) != 7 || len(inv.Private) != 3 || len(inv.Domains) != 1 || inv.Stale || inv.SyncedAt == nil {
		t.Fatalf("imported %+v", inv)
	}
	// Nothing maps until a site is linked to a server.
	if inv.Summary["unmapped"] != 10 || pangolinResource(inv, "Shop").Mappings[0].Reason != "Its site is not linked to a server" {
		t.Fatalf("before linking %+v", inv.Summary)
	}
	shopResource := pangolinResource(inv, "Shop")
	if shopResource.Address != "shop.example.com" || strings.Join(shopResource.Authentication, ",") != "Pangolin sign-in" || shopResource.Kind() != "http" {
		t.Fatalf("shop %+v", shopResource)
	}
	if db := pangolinResource(inv, "DB"); db.Address != "TCP port 5432" || len(db.Authentication) != 0 {
		t.Fatalf("raw tcp %+v", db)
	}

	f.call("PUT", "/api/pangolin/connections/"+id+"/sites/9/link", map[string]string{"environmentId": f.server}, 404)
	f.call("PUT", "/api/pangolin/connections/"+id+"/sites/1/link", map[string]string{"environmentId": "00000000-0000-4000-8000-000000000000"}, 400)
	json.Unmarshal(f.call("PUT", "/api/pangolin/connections/"+id+"/sites/1/link", map[string]string{"environmentId": f.server}, 200), &inv)
	if inv.Sites[1].EnvironmentName != "storage-01" && inv.Sites[0].EnvironmentName != "storage-01" {
		t.Fatalf("site link %+v", inv.Sites)
	}
	got := map[string]pangolin.Mapping{}
	for _, r := range inv.Resources {
		got[r.Name] = r.Mappings[0]
	}
	for _, pr := range inv.Private {
		got[pr.Name] = pr.Mapping
	}
	want := map[string]string{
		"Shop":      "matched service shop/web Compose service name",
		"Billing":   "matched container billing published port 18080",
		"DB":        "unmapped  ",
		"Ambiguous": "ambiguous  ",
		"Remote":    "unmapped  ",
		"Admin":     "matched container shop-admin-1 container address",
		"Legacy":    "unmapped  ",
		"Database":  "matched container shop-db-1 container name",
		"LAN":       "matched network 10.0.0.0/24",
		"Host":      "matched host  host address",
	}
	for name, w := range want {
		mp := got[name]
		if s := strings.TrimSpace(mp.State + " " + mp.Kind + " " + mp.Resource + " " + mp.Via); s != strings.TrimSpace(w) {
			t.Errorf("%s: %q, want %q (%s)", name, s, w, mp.Reason)
		}
	}
	if c := got["Ambiguous"].Candidates; len(c) != 2 || c[0].Resource != "a1" || c[1].Resource != "a2" {
		t.Fatalf("candidates %+v", c)
	}
	if !strings.Contains(got["Remote"].Reason, "not linked") || !strings.Contains(got["DB"].Reason, "172.20.0.99:5432") {
		t.Fatalf("reasons %q %q", got["Remote"].Reason, got["DB"].Reason)
	}

	// An administrator settles the ambiguous target.
	f.call("PUT", "/api/pangolin/connections/"+id+"/targets/40/link", map[string]string{"environmentId": f.server, "kind": "pod", "resource": "a1"}, 400)
	json.Unmarshal(f.call("PUT", "/api/pangolin/connections/"+id+"/targets/40/link", map[string]string{"environmentId": f.server, "kind": "container", "resource": "a1"}, 200), &inv)
	if mp := pangolinResource(inv, "Ambiguous").Mappings[0]; mp.State != "linked" || mp.Resource != "a1" || mp.Via != "administrator" {
		t.Fatalf("linked %+v", mp)
	}
	// A failed import keeps the last one and says why.
	p.Lock()
	p.Fail["/org/acme/sites"] = 5
	p.Unlock()
	f.call("POST", "/api/pangolin/connections/"+id+"/sync", nil, 502)
	json.Unmarshal(f.call("GET", "/api/pangolin/connections/"+id+"/inventory", nil, 200), &inv)
	if len(inv.Resources) != 7 || !strings.Contains(inv.Error, "503") {
		t.Fatalf("after failure %d %q", len(inv.Resources), inv.Error)
	}
	p.Lock()
	p.Fail["/org/acme/sites"] = 0
	p.Unlock()

	// The background import keeps evidence fresh.
	f.db.Exec(f.ctx, `UPDATE pangolin_connections SET synced_at=now()-interval '2 hours'`)
	json.Unmarshal(f.call("GET", "/api/pangolin/connections/"+id+"/inventory", nil, 200), &inv)
	if !inv.Stale {
		t.Fatal("two-hour-old import is not stale")
	}
	ctx, cancel := context.WithCancel(f.ctx)
	f.app.Pangolin.SyncEvery = 100 * time.Millisecond
	done := make(chan struct{})
	go func() { defer close(done); f.app.Pangolin.Run(ctx) }()
	for deadline := time.Now().Add(20 * time.Second); inv.Stale && time.Now().Before(deadline); time.Sleep(100 * time.Millisecond) {
		json.Unmarshal(f.call("GET", "/api/pangolin/connections/"+id+"/inventory", nil, 200), &inv)
	}
	cancel()
	<-done
	if inv.Stale || inv.Error != "" {
		t.Fatalf("background import %+v", inv.Error)
	}
}
