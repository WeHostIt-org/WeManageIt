package server

import (
	"encoding/json"
	"strings"
	"testing"

	"wemanageit/internal/modules/pangolin"
	"wemanageit/internal/modules/pangolin/pangolintest"
)

// TestPangolinOlderRelease runs the main workflows against an older Pangolin
// that only has /resource routes and the older http/protocol request
// fields: inventory and mapping, publishing, an access change with its
// rollback, workload access links and unpublishing.
func TestPangolinOlderRelease(t *testing.T) {
	f := newBackupFixture(t)
	newt := dockerContainer("newt", "", "", "running", map[string]string{"shop_default": "172.20.0.2"})
	newt["Image"] = "fosrl/newt:1.17.0"
	f.mu.Lock()
	f.containers = []any{dockerContainer("shop-web-1", "shop", "web", "running", map[string]string{"shop_default": "172.20.0.5"}, map[string]any{"PrivatePort": 80, "Type": "tcp"}), newt}
	f.mu.Unlock()
	p := pangolintest.New()
	defer p.Close()
	p.Lock()
	p.Legacy = true
	p.Sites = []*pangolintest.Site{{SiteID: 1, NiceID: "home", Name: "Home", Type: "newt", Online: true, Org: "acme"}}
	p.Domains = []*pangolintest.Domain{{DomainID: "d1", BaseDomain: "example.com", Verified: true, Org: "acme"}}
	p.RoleList = []*pangolintest.Role{{RoleID: 2, Name: "Member", Org: "acme"}}
	p.Unlock()
	conn := newPangolinConnection(f, p, "Old", "org-key", nil)
	var prof pangolinProfile
	json.Unmarshal(f.call("POST", "/api/pangolin/connections/"+conn+"/capabilities", nil, 200), &prof)
	if prof.Routes != "resource" {
		t.Fatalf("routes %s", prof.Routes)
	}
	f.call("POST", "/api/pangolin/connections/"+conn+"/sync", nil, 200)
	f.call("PUT", "/api/pangolin/connections/"+conn+"/sites/1/link", map[string]string{"environmentId": f.server}, 200)

	// Publishing uses the older routes and fields.
	shop := map[string]any{"environmentId": f.server, "service": "shop/web", "port": 80, "protocol": "http", "siteId": 1, "domainId": "d1", "subdomain": "shop", "sso": true, "roleIds": []int{2}}
	var pl pangolin.Plan
	json.Unmarshal(f.call("POST", "/api/pangolin/connections/"+conn+"/publish/plan", shop, 200), &pl)
	shop["hash"] = pl.Hash
	if state, out := f.waitJob(f.call("POST", "/api/pangolin/connections/"+conn+"/publish", shop, 202)); state != "succeeded" {
		t.Fatalf("publish on an older release %s:\n%s", state, out)
	}
	p.Lock()
	published := len(p.Resources) == 1 && p.Resources[0].Mode == "http" && *p.Resources[0].FullDomain == "shop.example.com" && len(p.Targets) == 1 && p.Targets[0].IP == "web"
	resourceID := p.Resources[0].ResourceID
	p.Unlock()
	if !published {
		t.Fatal("not published through the older routes")
	}
	seen := false
	for _, r := range p.Requests {
		seen = seen || r == "PUT /org/acme/resource"
		// Only route detection asks for the newer routes, and falls back.
		if strings.Contains(r, "public-resource") && r != "GET /org/acme/public-resources" {
			t.Fatalf("an older release was sent %s", r)
		}
	}
	if !seen {
		t.Fatal("the resource was not created through /org/acme/resource")
	}
	// Open in Pangolin points at the older dashboard pages.
	var access pangolin.Access
	json.Unmarshal(f.call("GET", "/api/environments/"+f.server+"/pangolin-access?container=shop-web-1", nil, 200), &access)
	if len(access.Exposures) != 1 || access.Exposures[0].Managed == "" {
		t.Fatalf("access %+v", access)
	}

	// An access change and its rollback.
	approver := f.secondAdmin("old-release-approver")
	var ch pangolin.Change
	json.Unmarshal(f.call("POST", "/api/pangolin/changes", map[string]any{"connectionId": conn, "name": "Open", "kind": "access", "resourceId": resourceID, "spec": map[string]any{"sso": false}}, 200), &ch)
	approver("POST", "/api/pangolin/changes/"+ch.ID+"/decision", map[string]any{"approve": true, "version": ch.Version}, 200)
	if state, out := f.waitJob(f.call("POST", "/api/pangolin/changes/"+ch.ID+"/run", nil, 202)); state != "succeeded" {
		t.Fatalf("change %s:\n%s", state, out)
	}
	f.waitJob(f.call("POST", "/api/pangolin/changes/"+ch.ID+"/rollback", nil, 202))
	p.Lock()
	sso := p.Resources[0].SSO
	p.Unlock()
	if !sso {
		t.Fatal("rollback did not restore sign-in")
	}

	// Unpublishing removes what was created.
	if state, out := f.waitJob(f.call("POST", "/api/pangolin/connections/"+conn+"/unpublish", map[string]any{"environmentId": f.server, "service": "shop/web"}, 202)); state != "succeeded" {
		t.Fatalf("unpublish %s:\n%s", state, out)
	}
	p.Lock()
	left := len(p.Resources) + len(p.Targets)
	p.Unlock()
	if left != 0 {
		t.Fatalf("%d objects left", left)
	}
}
