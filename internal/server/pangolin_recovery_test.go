package server

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"wemanageit/internal/agent"
	"wemanageit/internal/modules/pangolin"
	"wemanageit/internal/modules/pangolin/pangolintest"
)

// TestPangolinRecovery recovers an application to a server from a real
// backup and moves its Pangolin route there: drills restore and check the
// application without ever exposing it, recoveries switch traffic only
// once the restored application is healthy, keep the domain and access,
// record what moved, and roll back.
func TestPangolinRecovery(t *testing.T) {
	vol := filepath.VolumeName(os.TempDir())
	f := newBackupFixture(t, func(c *agent.Config) {
		if vol != "" {
			c.BackupMounts = []agent.BackupMount{{Host: vol + `\`, Agent: vol + `\`}, {Host: "/" + strings.TrimSuffix(vol, ":"), Agent: vol + `\`}}
		}
	})
	src := f.files(map[string]string{"app/data.txt": "orders"})
	repo := idFrom(f.call("POST", "/api/backup-repositories", map[string]any{"name": "primary", "kind": "local", "config": map[string]any{"path": filepath.Join(f.dir, "primary")}, "password": "p"}, 200))
	policy := f.policy("nightly", []string{filepath.Join(src, "app")}, repo)
	if state, output := f.wait(f.call("POST", "/api/backup-policies/"+policy+"/run", nil, 202)); state != "succeeded" {
		t.Fatalf("%s:\n%s", state, output)
	}
	var page struct {
		Items []struct{ ID, Snapshot string }
	}
	json.Unmarshal(f.call("GET", "/api/backup-snapshots", nil, 200), &page)
	snapshot := page.Items[0].ID
	// restic names a Windows path C:\x /C/x; restoring the app directory
	// puts its contents in the target.
	tree := filepath.ToSlash(filepath.Join(src, "app"))
	if vol != "" {
		tree = "/" + strings.TrimSuffix(vol, ":") + tree[len(vol):]
	}
	restorePlan := func(dir string) (string, string) {
		var p struct{ ID, Digest string }
		json.Unmarshal(f.call("POST", "/api/backup-restores/plan", map[string]any{"snapshotId": snapshot, "destination": "directory", "target": filepath.Join(f.dir, dir), "paths": []string{tree}}, 200), &p)
		return p.ID, p.Digest
	}

	// The restored application, with a Docker health check that is still
	// starting, then healthy.
	setHealth := func(health string) {
		status := "Up 1 minute"
		if health != "" {
			status += " (" + health + ")"
		}
		f.mu.Lock()
		defer f.mu.Unlock()
		f.containers = []any{map[string]any{"Id": strings.Repeat("e", 64), "Names": []string{"/shop-web-1"}, "Image": "shop/web:2", "State": "running", "Status": status,
			"Ports": []map[string]any{{"PrivatePort": 80, "Type": "tcp"}}, "Labels": map[string]string{}, "NetworkSettings": map[string]any{"Networks": map[string]any{"shop": map[string]string{"IPAddress": "172.20.0.5"}}}}}
	}
	healthyAfter := func(d time.Duration) {
		setHealth("health: starting")
		go func() { time.Sleep(d); setHealth("healthy") }()
	}
	p := pangolintest.New()
	defer p.Close()
	p.Lock()
	p.Sites = []*pangolintest.Site{{SiteID: 1, NiceID: "dr", Name: "DR", Type: "newt", Online: true, Org: "acme"}, {SiteID: 2, NiceID: "elsewhere", Name: "Elsewhere", Type: "newt", Online: true, Org: "acme"}}
	shopDomain := "shop.example.com"
	p.Resources = []*pangolintest.Resource{{ResourceID: 1, NiceID: "shop", Name: "Shop", Mode: "http", FullDomain: &shopDomain, SSO: true, Enabled: true, Org: "acme"}}
	p.Targets = []*pangolintest.Target{{TargetID: 10, ResourceID: 1, SiteID: 1, IP: "old-web", Port: 80, Mode: "http", Enabled: true, HealthStatus: "healthy"}}
	p.Healthy["shop-web-1"] = true
	p.Unlock()
	f.app.Pangolin.Poll = 100 * time.Millisecond
	conn := newPangolinConnection(f, p, "Edge", "org-key", nil)
	f.call("POST", "/api/pangolin/connections/"+conn+"/sync", nil, 200)
	f.call("PUT", "/api/pangolin/connections/"+conn+"/sites/1/link", map[string]string{"environmentId": f.server}, 200)
	approver := f.secondAdmin("recovery-approver")
	save := func(body map[string]any, want int) pangolin.Recovery {
		body["connectionId"] = conn
		var x pangolin.Recovery
		json.Unmarshal(f.call("POST", "/api/pangolin/recoveries", body, want), &x)
		return x
	}
	run := func(id, query string) (string, string) {
		return f.waitJob(f.call("POST", "/api/pangolin/recoveries/"+id+"/run"+query, nil, 202))
	}
	target := map[string]any{"siteId": 1, "ip": "shop-web-1", "port": 80, "method": "http", "healthPath": "/health"}
	targets := func() map[string]bool {
		p.Lock()
		defer p.Unlock()
		out := map[string]bool{}
		for _, tg := range p.Targets {
			out[tg.IP] = tg.Enabled
		}
		return out
	}

	planID, digest := restorePlan("drill")
	for _, bad := range []map[string]any{
		{"name": "x", "resourceId": 1, "spec": map[string]any{"restorePlanId": planID, "restoreDigest": digest, "container": "shop-web-1", "drill": true, "target": target}},
		{"name": "x", "resourceId": 1, "spec": map[string]any{"restorePlanId": planID, "restoreDigest": digest, "container": "shop-web-1"}},
		{"name": "x", "resourceId": 1, "spec": map[string]any{"restorePlanId": planID, "restoreDigest": digest, "drill": true}},
		{"name": "x", "resourceId": 1, "spec": map[string]any{"restorePlanId": "00000000-0000-4000-8000-000000000000", "restoreDigest": digest, "container": "shop-web-1", "drill": true}},
		{"name": "x", "resourceId": 1, "spec": map[string]any{"restorePlanId": planID, "restoreDigest": digest, "container": "shop-web-1", "target": map[string]any{"siteId": 2, "ip": "shop-web-1", "port": 80}}},
	} {
		save(bad, 400)
	}

	// A drill restores and checks the application, and never touches
	// Pangolin.
	healthyAfter(time.Second)
	drill := save(map[string]any{"name": "Shop drill", "resourceId": 1, "spec": map[string]any{"restorePlanId": planID, "restoreDigest": digest, "container": "shop-web-1", "drill": true, "readySeconds": 30}}, 200)
	state, out := run(drill.ID, "")
	if got := targets(); state != "succeeded" || !strings.Contains(out, "Drill passed") || !strings.Contains(out, "never exposed through Pangolin") || len(got) != 1 || !got["old-web"] {
		t.Fatalf("drill %s %v:\n%s", state, got, out)
	}
	if b, err := os.ReadFile(filepath.Join(f.dir, "drill", "data.txt")); err != nil || string(b) != "orders" {
		t.Fatalf("drill restore: %q %v", b, err)
	}
	// A drill whose workload Pangolin already reaches is refused before
	// restoring anything.
	p.Lock()
	p.Resources = append(p.Resources, &pangolintest.Resource{ResourceID: 2, NiceID: "preview", Name: "Preview", Mode: "http", Enabled: true, Org: "acme"})
	p.Targets = append(p.Targets, &pangolintest.Target{TargetID: 30, ResourceID: 2, SiteID: 1, IP: "shop-web-1", Port: 80, Mode: "http", Enabled: true})
	p.Unlock()
	f.call("POST", "/api/pangolin/connections/"+conn+"/sync", nil, 200)
	exposedPlan, exposedDigest := restorePlan("exposed")
	exposed := save(map[string]any{"name": "Exposed drill", "resourceId": 1, "spec": map[string]any{"restorePlanId": exposedPlan, "restoreDigest": exposedDigest, "container": "shop-web-1", "drill": true}}, 200)
	if state, out = run(exposed.ID, ""); state != "failed" || !strings.Contains(out, "reachable through Preview; drills must stay isolated, so nothing was restored") {
		t.Fatalf("exposed drill %s:\n%s", state, out)
	}
	if _, err := os.Stat(filepath.Join(f.dir, "exposed")); err == nil {
		t.Fatal("the exposed drill restored data")
	}
	p.Lock()
	p.Resources, p.Targets = p.Resources[:1], p.Targets[:1]
	p.Unlock()
	f.call("POST", "/api/pangolin/connections/"+conn+"/sync", nil, 200)

	// A recovery that moves traffic needs another administrator's approval.
	recoverPlan, recoverDigest := restorePlan("recovered")
	rec := save(map[string]any{"name": "Shop to DR", "resourceId": 1, "spec": map[string]any{"restorePlanId": recoverPlan, "restoreDigest": recoverDigest, "container": "shop-web-1", "target": target, "readySeconds": 30}}, 200)
	if state, out = run(rec.ID, ""); state != "failed" || !strings.Contains(out, "another administrator must approve it") {
		t.Fatalf("unapproved %s:\n%s", state, out)
	}
	f.call("POST", "/api/pangolin/recoveries/"+rec.ID+"/decision", map[string]any{"approve": true, "version": rec.Version}, 403)
	approver("POST", "/api/pangolin/recoveries/"+rec.ID+"/decision", map[string]any{"approve": true, "version": rec.Version}, 200)
	healthyAfter(time.Second)
	state, out = run(rec.ID, "")
	if got := targets(); state != "succeeded" || !got["shop-web-1"] || got["old-web"] || !strings.Contains(out, "Traffic moved") {
		t.Fatalf("recovery %s %v:\n%s", state, got, out)
	}
	var list []pangolin.Recovery
	json.Unmarshal(f.call("GET", "/api/pangolin/connections/"+conn+"/recoveries", nil, 200), &list)
	var done pangolin.Recovery
	for _, x := range list {
		if x.ID == rec.ID {
			done = x
		}
	}
	if done.State != "switched" || done.Record == nil || done.Record.Snapshot == "" || len(done.Record.OldTargets) != 1 || !strings.Contains(done.Record.OldTargets[0], "old-web:80") ||
		!strings.Contains(done.Record.NewTarget, "shop-web-1:80") || !done.Record.Prior.SSO {
		t.Fatalf("record %+v", done)
	}
	p.Lock()
	sso := p.Resources[0].SSO
	p.Unlock()
	if !sso {
		t.Fatal("the recovery changed access")
	}
	// Rolling back returns traffic to the old targets.
	if state, out = run(rec.ID, "?rollback=true"); state != "succeeded" {
		t.Fatalf("rollback %s:\n%s", state, out)
	}
	if got := targets(); len(got) != 1 || !got["old-web"] {
		t.Fatalf("after rollback %v", got)
	}
	f.call("POST", "/api/pangolin/recoveries/"+rec.ID+"/run?rollback=true", nil, 409)

	// Without a health check readiness cannot be shown, and Pangolin is
	// left as it was.
	setHealth("")
	nohcPlan, nohcDigest := restorePlan("unverified")
	nohc := save(map[string]any{"name": "Unverified", "resourceId": 1, "spec": map[string]any{"restorePlanId": nohcPlan, "restoreDigest": nohcDigest, "container": "shop-web-1", "target": target, "readySeconds": 10}}, 200)
	approver("POST", "/api/pangolin/recoveries/"+nohc.ID+"/decision", map[string]any{"approve": true, "version": nohc.Version}, 200)
	if state, out = run(nohc.ID, ""); state != "failed" || !strings.Contains(out, "has no health check, so readiness cannot be shown") || !strings.Contains(out, "Pangolin was not changed") {
		t.Fatalf("no health check %s:\n%s", state, out)
	}
	if got := targets(); len(got) != 1 || !got["old-web"] {
		t.Fatalf("Pangolin changed without readiness %v", got)
	}
}
