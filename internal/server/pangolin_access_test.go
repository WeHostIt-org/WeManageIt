package server

import (
	"encoding/json"
	"net/url"
	"strings"
	"testing"

	"wemanageit/internal/modules/pangolin"
	"wemanageit/internal/modules/pangolin/pangolintest"
)

// TestPangolinWorkloadAccess shows, for a container, every Pangolin
// resource that reaches it (directly or through its Compose service): its
// address, visibility, authentication, site, health and evidence freshness,
// with links into Pangolin's dashboard.
func TestPangolinWorkloadAccess(t *testing.T) {
	f := newBackupFixture(t)
	p := pangolinShop(f)
	// A raw TCP resource straight to the database's address.
	p.Lock()
	p.Resources = append(p.Resources, &pangolintest.Resource{ResourceID: 8, NiceID: "db-direct", Name: "DB direct", Mode: "tcp", ProxyPort: pangolinPtr(15432), Enabled: true, Org: "acme"})
	p.Targets = append(p.Targets, &pangolintest.Target{TargetID: 80, ResourceID: 8, SiteID: 1, IP: "172.20.0.4", Port: 5432, Mode: "tcp", Enabled: true, HealthStatus: "healthy"})
	p.Unlock()
	id := newPangolinConnection(f, p, "Edge", "org-key", nil)
	access := func(container string) pangolin.Access {
		var a pangolin.Access
		json.Unmarshal(f.call("GET", "/api/environments/"+f.server+"/pangolin-access?container="+url.QueryEscape(container), nil, 200), &a)
		return a
	}
	// Nothing until the site is linked to this server.
	f.call("POST", "/api/pangolin/connections/"+id+"/sync", nil, 200)
	if a := access("shop-web-1"); len(a.Exposures) != 0 || len(a.Connections) != 0 {
		t.Fatalf("before linking %+v", a)
	}
	f.call("PUT", "/api/pangolin/connections/"+id+"/sites/1/link", map[string]string{"environmentId": f.server}, 200)

	web := access("shop-web-1")
	if web.Service != "shop/web" || len(web.Exposures) != 1 || len(web.Connections) != 1 || web.Connections[0].Stale {
		t.Fatalf("web %+v", web)
	}
	e := web.Exposures[0]
	if e.Name != "Shop" || e.Visibility != "public" || e.Domain != "shop.example.com" || e.Site != "Home" || e.SiteOnline == nil || !*e.SiteOnline ||
		strings.Join(e.Authentication, ",") != "Pangolin sign-in" || e.Unauthenticated || e.Mapping != "matched" || e.Via != "Compose service name" ||
		e.OpenURL != "https://pangolin.example.com/acme/settings/resources/public/shop" || e.Target != "web:80" {
		t.Fatalf("shop exposure %+v", e)
	}
	// The other replica is reached the same way.
	if len(access("shop-web-2").Exposures) != 1 {
		t.Fatal("replica not exposed")
	}
	db := access("shop-db-1")
	kinds := map[string]pangolin.Exposure{}
	for _, x := range db.Exposures {
		kinds[x.Name] = x
	}
	if len(db.Exposures) != 2 || kinds["DB direct"].Visibility != "public" || !kinds["DB direct"].Unauthenticated || kinds["DB direct"].Address != "TCP port 15432" ||
		kinds["DB direct"].Health != "healthy" || kinds["Database"].Visibility != "private" || kinds["Database"].Target != "shop-db-1" ||
		kinds["Database"].OpenURL != "https://pangolin.example.com/acme/settings/resources/private/db" {
		t.Fatalf("db %+v", db.Exposures)
	}
	if b := access("billing"); len(b.Exposures) != 1 || len(b.Exposures[0].Authentication) != 0 || b.Exposures[0].Via != "published port 18080" {
		t.Fatalf("billing %+v", b)
	}
	// An ambiguous target is counted for each candidate until settled.
	if a := access("a2"); len(a.Exposures) != 0 || a.Unmapped != 1 {
		t.Fatalf("a2 %+v", a)
	}
	f.call("PUT", "/api/pangolin/connections/"+id+"/targets/40/link", map[string]string{"environmentId": f.server, "kind": "container", "resource": "a1"}, 200)
	if a := access("a2"); a.Unmapped != 0 {
		t.Fatalf("a2 after link %+v", a)
	}
	if a := access("a1"); len(a.Exposures) != 1 || a.Exposures[0].Mapping != "linked" {
		t.Fatalf("a1 %+v", a)
	}
	if a := access("unpublished"); len(a.Exposures) != 0 {
		t.Fatalf("unpublished %+v", a)
	}

	// Stale evidence is marked as such.
	f.db.Exec(f.ctx, `UPDATE pangolin_connections SET synced_at=now()-interval '2 hours'`)
	if a := access("shop-web-1"); !a.Connections[0].Stale || !a.Exposures[0].Stale {
		t.Fatalf("stale %+v", a)
	}
	// Older releases link to their own dashboard pages.
	p.Lock()
	p.Legacy = true
	p.Unlock()
	f.call("POST", "/api/pangolin/connections/"+id+"/capabilities", nil, 200)
	f.call("POST", "/api/pangolin/connections/"+id+"/sync", nil, 200)
	if a := access("shop-web-1"); a.Exposures[0].OpenURL != "https://pangolin.example.com/acme/settings/resources/shop" {
		t.Fatalf("legacy link %q", a.Exposures[0].OpenURL)
	}

	f.call("GET", "/api/environments/"+f.server+"/pangolin-access", nil, 400)
	f.call("GET", "/api/environments/00000000-0000-4000-8000-000000000000/pangolin-access?container=x", nil, 404)
}
