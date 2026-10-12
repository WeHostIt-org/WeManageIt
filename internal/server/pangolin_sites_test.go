package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"
	"testing"
	"time"

	"wemanageit/internal/modules/containers"
	"wemanageit/internal/modules/pangolin"
	"wemanageit/internal/modules/pangolin/pangolintest"
	"wemanageit/internal/platform"
	"wemanageit/internal/sharedvalues"
)

// TestPangolinSites provisions a site for a server and deploys its
// connector with the secret in secret storage, rotates its credentials and
// updates it, adopts an existing connector without changing it, and
// undoes a provisioning that failed.
func TestPangolinSites(t *testing.T) {
	f := newBackupFixture(t)
	f.mu.Lock()
	home := dockerContainer("home-newt", "", "", "running", map[string]string{"bridge": "172.17.0.9"})
	home["Image"] = "fosrl/newt:1.15.0"
	f.containers = []any{home, dockerContainer("shop-web-1", "shop", "web", "running", map[string]string{"shop_default": "172.20.0.5"})}
	f.mu.Unlock()
	p := pangolintest.New()
	defer p.Close()
	p.Lock()
	p.Sites = []*pangolintest.Site{{SiteID: 1, NiceID: "home", Name: "Home", Type: "newt", Online: true, Org: "acme", NewtID: "home-id", Secret: "home-secret"}}
	p.Keys["no-sites"] = pangolintest.Key{Org: "acme", Actions: p.Except("createSite")}
	p.Unlock()

	// The connector "connects" with what its container would be given:
	// NEWT_ID from its environment and NEWT_SECRET from the shared value.
	vault, _ := platform.NewVault(bytes.Repeat([]byte{41}, 32))
	var mu sync.Mutex
	type deployment struct {
		env    string
		in     containers.CreateInput
		secret string
	}
	var deployed []deployment
	f.app.Pangolin.OnlineWait = 3 * time.Second
	var removed []string
	f.app.Pangolin.Remove = func(ctx context.Context, env, name string) error {
		mu.Lock()
		defer mu.Unlock()
		removed = append(removed, name)
		return nil
	}
	f.app.Pangolin.Deploy = func(ctx context.Context, env string, in containers.CreateInput, out io.Writer) (string, error) {
		values, err := sharedvalues.Resolve(ctx, f.db, vault, in.Bindings)
		if err != nil {
			return "", err
		}
		mu.Lock()
		deployed = append(deployed, deployment{env, in, values["NEWT_SECRET"]})
		mu.Unlock()
		if strings.Contains(in.Name, "broken") || in.Image == "fosrl/newt:9.9.9" {
			return "", errors.New("image pull failed")
		}
		for _, e := range in.Env {
			if id, found := strings.CutPrefix(e, "NEWT_ID="); found {
				p.Connect(id, values["NEWT_SECRET"])
			}
		}
		mu.Lock()
		defer mu.Unlock()
		if len(deployed) == 1 {
			return "", nil
		}
		return fmt.Sprintf("wmi-backup-%d", len(deployed)), nil
	}
	last := func() deployment {
		mu.Lock()
		defer mu.Unlock()
		return deployed[len(deployed)-1]
	}

	noDashboard := idFrom(f.call("POST", "/api/pangolin/connections", map[string]any{"name": "Bare", "url": p.API(), "orgId": "acme", "apiKey": "org-key", "caPem": p.CA()}, 200))
	f.call("POST", "/api/pangolin/connections/"+noDashboard+"/sites", map[string]any{"name": "Edge", "environmentId": f.server}, 400)
	id := newPangolinConnection(f, p, "Edge", "org-key", nil)
	for _, bad := range []map[string]any{
		{"name": "", "environmentId": f.server},
		{"name": "Edge", "environmentId": "00000000-0000-4000-8000-000000000000"},
		{"name": "Edge", "environmentId": f.server, "image": "Bad Image"},
		{"name": "Edge", "environmentId": f.server, "network": "bad network"},
	} {
		f.call("POST", "/api/pangolin/connections/"+id+"/sites", bad, 400)
	}

	// Provisioning: a site with fresh credentials, its secret kept as a
	// secret shared value, the connector deployed and the site linked.
	state, out := f.waitJob(f.call("POST", "/api/pangolin/connections/"+id+"/sites", map[string]any{"name": "Edge VPS", "environmentId": f.server, "network": "shop_default"}, 202))
	if state != "succeeded" || !strings.Contains(out, "Pangolin sees the site online.") || !strings.Contains(out, "Deployed connector pangolin-newt-edge-vps ("+pangolin.NewtImage+")") {
		t.Fatalf("provision %s: %s", state, out)
	}
	d := last()
	p.Lock()
	var site *pangolintest.Site
	for _, s := range p.Sites {
		if s.Name == "Edge VPS" {
			site = s
		}
	}
	p.Unlock()
	if site == nil || !site.Online || d.env != f.server || d.in.Image != pangolin.NewtImage || d.in.Network != "shop_default" || d.in.Restart != "unless-stopped" ||
		d.in.Env[0] != "PANGOLIN_ENDPOINT=https://pangolin.example.com" || d.in.Env[1] != "NEWT_ID="+site.NewtID || d.secret != site.Secret ||
		d.in.Bindings["NEWT_SECRET"] != fmt.Sprintf("PANGOLIN_SITE_%d_NEWT_SECRET", site.SiteID) {
		t.Fatalf("deployed %+v for site %+v", d, site)
	}
	if strings.Contains(out, site.Secret) {
		t.Fatal("the secret is in the execution output")
	}
	var secret bool
	f.db.QueryRow(f.ctx, `SELECT secret FROM stack_values WHERE name=$1`, d.in.Bindings["NEWT_SECRET"]).Scan(&secret)
	if !secret {
		t.Fatal("the connector secret is not a secret shared value")
	}
	siteID := itoa(site.SiteID)
	var inv pangolin.Inventory
	json.Unmarshal(f.call("GET", "/api/pangolin/connections/"+id+"/inventory", nil, 200), &inv)
	linked := false
	for _, s := range inv.Sites {
		linked = linked || (s.SiteID == site.SiteID && s.EnvironmentID == f.server)
	}
	if !linked || len(inv.Resources) != 0 {
		t.Fatalf("after provisioning: linked %v, %d resources published", linked, len(inv.Resources))
	}
	var conns []pangolin.Connector
	json.Unmarshal(f.call("GET", "/api/pangolin/connections/"+id+"/connectors", nil, 200), &conns)
	if len(conns) != 1 || conns[0].State != "running" || conns[0].Online == nil || !*conns[0].Online || conns[0].Adopted || conns[0].DeployedAt == nil {
		t.Fatalf("connectors %+v", conns)
	}

	// Rotation: credentials regenerated in Pangolin take the site offline
	// until the connector is redeployed with them.
	p.Rekey(site.SiteID, "newt-rotated", "rotated-secret-0123456789")
	f.call("POST", "/api/pangolin/connections/"+id+"/sites/"+siteID+"/rotate", map[string]string{"newtId": "newt-rotated", "secret": "short"}, 400)
	f.call("POST", "/api/pangolin/connections/"+id+"/sites/"+siteID+"/rotate", map[string]string{"newtId": "bad id!", "secret": "rotated-secret-0123456789"}, 400)
	state, out = f.waitJob(f.call("POST", "/api/pangolin/connections/"+id+"/sites/"+siteID+"/rotate", map[string]string{"newtId": "newt-rotated", "secret": "rotated-secret-0123456789"}, 202))
	if d = last(); state != "succeeded" || d.in.Env[1] != "NEWT_ID=newt-rotated" || d.secret != "rotated-secret-0123456789" || d.in.Name != "pangolin-newt-edge-vps" {
		t.Fatalf("rotate %s: %s %+v", state, out, d)
	}
	p.Lock()
	online := site.Online
	p.Unlock()
	mu.Lock()
	gone := strings.Join(removed, ",")
	mu.Unlock()
	if !online || strings.Contains(out, "rotated-secret-0123456789") || gone != "wmi-backup-2" || !strings.Contains(out, "Removed the previous connector wmi-backup-2") {
		t.Fatalf("rotated site online %v, removed %s: %s", online, gone, out)
	}

	// Updates pin a version; a failing image restores the previous one.
	f.call("POST", "/api/pangolin/connections/"+id+"/sites/"+siteID+"/update", map[string]string{"image": "fosrl/newt"}, 400)
	f.call("POST", "/api/pangolin/connections/"+id+"/sites/"+siteID+"/update", map[string]string{"image": pangolin.NewtImage}, 400)
	if state, out = f.waitJob(f.call("POST", "/api/pangolin/connections/"+id+"/sites/"+siteID+"/update", map[string]string{"image": "fosrl/newt:1.16.0"}, 202)); state != "succeeded" || last().in.Image != "fosrl/newt:1.16.0" || last().in.Env[1] != "NEWT_ID=newt-rotated" {
		t.Fatalf("update %s: %s", state, out)
	}
	if state, out = f.waitJob(f.call("POST", "/api/pangolin/connections/"+id+"/sites/"+siteID+"/update", map[string]string{"image": "fosrl/newt:9.9.9"}, 202)); state != "failed" {
		t.Fatalf("failed update %s: %s", state, out)
	}
	json.Unmarshal(f.call("GET", "/api/pangolin/connections/"+id+"/connectors", nil, 200), &conns)
	if conns[0].State != "failed" || !strings.Contains(conns[0].Detail, "image pull failed") || conns[0].Image != "fosrl/newt:1.16.0" || conns[0].RotatedAt == nil {
		t.Fatalf("after failed update %+v", conns[0])
	}

	// Adopting the existing connector records it as it is: no deployment,
	// and no rotation or update through WeManageIt.
	f.call("POST", "/api/pangolin/connections/"+id+"/sync", nil, 200)
	mu.Lock()
	before := len(deployed)
	mu.Unlock()
	f.call("POST", "/api/pangolin/connections/"+id+"/sites/1/adopt", map[string]string{"environmentId": f.server, "container": "missing"}, 400)
	f.call("POST", "/api/pangolin/connections/"+id+"/sites/1/adopt", map[string]string{"environmentId": f.server, "container": "shop-web-1"}, 400)
	f.call("POST", "/api/pangolin/connections/"+id+"/sites/9/adopt", map[string]string{"environmentId": f.server, "container": "home-newt"}, 404)
	json.Unmarshal(f.call("POST", "/api/pangolin/connections/"+id+"/sites/1/adopt", map[string]string{"environmentId": f.server, "container": "home-newt"}, 200), &conns)
	adopted := false
	for _, c := range conns {
		adopted = adopted || (c.SiteID == "1" && c.Adopted && c.Image == "fosrl/newt:1.15.0" && c.Running != nil && *c.Running)
	}
	mu.Lock()
	after := len(deployed)
	mu.Unlock()
	if !adopted || after != before {
		t.Fatalf("adopted %v, deployments %d→%d: %+v", adopted, before, after, conns)
	}
	f.call("POST", "/api/pangolin/connections/"+id+"/sites/1/rotate", map[string]string{"secret": "rotated-secret-0123456789"}, 409)
	f.call("POST", "/api/pangolin/connections/"+id+"/sites/1/update", map[string]string{"image": "fosrl/newt:1.16.0"}, 409)

	// A key that may not create sites is told so before anything changes.
	limited := newPangolinConnection(f, p, "Limited", "no-sites", nil)
	if state, out = f.waitJob(f.call("POST", "/api/pangolin/connections/"+limited+"/sites", map[string]any{"name": "Nope", "environmentId": f.server}, 202)); state != "failed" || !strings.Contains(out, "Creating a site needs a permission the API key lacks") {
		t.Fatalf("no permission %s: %s", state, out)
	}
	// A connector that cannot be deployed leaves a site the operation
	// undoes.
	if state, out = f.waitJob(f.call("POST", "/api/pangolin/connections/"+id+"/sites", map[string]any{"name": "Broken", "environmentId": f.server}, 202)); state != "failed" || !strings.Contains(out, "image pull failed") {
		t.Fatalf("broken %s: %s", state, out)
	}
	var ops []pangolin.Operation
	json.Unmarshal(f.call("GET", "/api/pangolin/connections/"+id+"/operations", nil, 200), &ops)
	if len(ops) == 0 || ops[0].Kind != "provision-site" || ops[0].State != "failed" {
		t.Fatalf("operations %+v", ops)
	}
	f.call("POST", "/api/pangolin/operations/"+ops[0].ID+"/undo", nil, 200)
	p.Lock()
	names := []string{}
	for _, s := range p.Sites {
		names = append(names, s.Name)
	}
	p.Unlock()
	if strings.Join(names, ",") != "Home,Edge VPS" {
		t.Fatalf("sites after undo %v", names)
	}
}
