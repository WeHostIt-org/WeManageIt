package server

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"wemanageit/internal/modules/firewall"
)

type pathsView struct {
	Paths []struct {
		Server, Proto, Class, Declared string
		Port                           int
		Findings                       []string
	}
	Egress   []struct{ EnvironmentID string }
	Findings []struct {
		ID, Kind, Status, EnvironmentID string
		AcceptUntil                     *time.Time
		Stale                           bool
	}
	Intents []struct {
		ID, Scope, Target, Intent string
	}
	Settings struct {
		Alerts     bool
		AcceptDays int
		Version    int
	}
	MayReview bool
}

// TestNetworkPathsRoutes covers the Network Paths routes against the
// server (PX6 review): who may read, declare and accept; validation;
// settings; the evaluation round trip with stale findings and acceptances
// that expire or reopen; and the export.
func TestNetworkPathsRoutes(t *testing.T) {
	incidentFixtureFor = 10 * time.Minute
	t.Cleanup(func() { incidentFixtureFor = 4 * time.Minute })
	// A mesh plugin, stood in for at the adapter; it reports nothing at
	// first.
	var meshMu sync.Mutex
	var meshRaw json.RawMessage
	f := newIncidentFixtureWith(t, func(app *App) {
		app.Firewall.Mesh = func(context.Context) ([]firewall.MeshReport, error) {
			meshMu.Lock()
			defer meshMu.Unlock()
			if meshRaw == nil {
				return nil, nil
			}
			return []firewall.MeshReport{{Source: "Mesh (default)", Raw: meshRaw}}, nil
		}
	})
	db := f.app.Audit.DB
	ctx := f.ctx
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := db.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	// The fixture's Server, reached by an agent, with one socket.
	exec(`UPDATE environments SET endpoint='agent://paths-agent',tags='{Web}' WHERE id=$1`, f.env)
	exec(`INSERT INTO host_management(environment_id,enabled) VALUES($1,true) ON CONFLICT (environment_id) DO UPDATE SET enabled=true`, f.env)
	sockets := func(state, list string) {
		exec(`INSERT INTO fw_exposure_hosts(environment_id,state,sockets,checked_at) VALUES($1,$2,$3,now())
 ON CONFLICT (environment_id) DO UPDATE SET state=EXCLUDED.state,sockets=EXCLUDED.sockets,checked_at=now()`, f.env, state, list)
	}
	sockets("ok", `[{"proto":"tcp","address":"0.0.0.0","port":3000,"process":"node"}]`)
	view := func(c *http.Client) pathsView {
		var v pathsView
		f.decode(f.call(c, "GET", "/api/firewall/paths", nil, 200), &v)
		return v
	}
	wait := func(what string, ok func(pathsView) bool) pathsView {
		t.Helper()
		deadline := time.Now().Add(20 * time.Second)
		for {
			v := view(f.admin)
			if ok(v) {
				return v
			}
			if time.Now().After(deadline) {
				t.Fatalf("%s: %+v", what, v)
			}
			time.Sleep(100 * time.Millisecond)
		}
	}

	// Settings are for administrators; alerts start off; acceptances last
	// 90 days; versions and the range cap hold.
	f.call(f.viewer, "GET", "/api/firewall/paths/settings", nil, 403)
	f.call(f.operator, "PUT", "/api/firewall/paths/settings", map[string]any{"version": 0}, 403)
	var s pathsView
	f.decode(f.call(f.admin, "GET", "/api/firewall/paths/settings", nil, 200), &s.Settings)
	if s.Settings.Alerts || s.Settings.AcceptDays != 90 {
		t.Fatalf("defaults %+v", s.Settings)
	}
	f.call(f.admin, "PUT", "/api/firewall/paths/settings", map[string]any{"version": 3}, 409)
	ranges := []string{}
	for i := range 101 {
		ranges = append(ranges, fmt.Sprintf("10.%d.0.0/16", i))
	}
	f.call(f.admin, "PUT", "/api/firewall/paths/settings", map[string]any{"meshRanges": ranges, "version": 0}, 400)
	f.call(f.admin, "PUT", "/api/firewall/paths/settings", map[string]any{"acceptDays": 731, "version": 0}, 400)
	f.call(f.admin, "PUT", "/api/firewall/paths/settings", map[string]any{"alerts": true, "acceptDays": 30, "version": 0}, 200)

	// Declaring needs the Exposure Review right (or administrator).
	target := strings.ToUpper(f.env) + "/TCP/3000"
	f.call(f.viewer, "POST", "/api/firewall/paths/intents", map[string]any{"scope": "service", "target": target, "intent": "mesh"}, 403)
	f.call(f.operator, "POST", "/api/firewall/paths/intents", map[string]any{"scope": "service", "target": target, "intent": "mesh"}, 403)
	var role struct{ ID string }
	f.decode(f.call(f.admin, "POST", "/api/iam/roles", map[string]any{"name": "Exposure reviewers", "rights": []string{"firewall.exposure"}}, 200), &role)
	f.call(f.admin, "POST", "/api/iam/roles/"+role.ID+"/assignments", map[string]string{"principal": "user:" + f.ids["inc-operator"]}, 200)
	f.call(f.operator, "POST", "/api/firewall/paths/intents", map[string]any{"scope": "service", "target": target, "intent": "everywhere"}, 400)
	f.call(f.operator, "POST", "/api/firewall/paths/intents", map[string]any{"scope": "service", "target": f.env + "/tcp/70000", "intent": "mesh"}, 400)
	f.call(f.operator, "POST", "/api/firewall/paths/intents", map[string]any{"scope": "tag", "target": "web", "intent": "mesh"}, 400)
	var intents []struct{ ID, Scope, Target, Intent string }
	f.decode(f.call(f.operator, "POST", "/api/firewall/paths/intents", map[string]any{"scope": "service", "target": target, "intent": "mesh"}, 200), &intents)
	if len(intents) != 1 || intents[0].Target != f.env+"/tcp/3000" {
		t.Fatalf("target not lower-cased: %+v", intents)
	}
	// An administrator's tag intent: declaring the Server public against
	// it needs a reason.
	f.call(f.admin, "POST", "/api/firewall/paths/intents", map[string]any{"scope": "tag", "target": "Web", "intent": "private"}, 200)
	f.call(f.operator, "POST", "/api/firewall/paths/intents", map[string]any{"scope": "server", "target": f.env, "intent": "public"}, 400)
	f.decode(f.call(f.operator, "POST", "/api/firewall/paths/intents", map[string]any{"scope": "server", "target": f.env, "intent": "public", "note": "The public site"}, 200), &intents)
	// The cap on intents.
	exec(`INSERT INTO fw_path_intents(id,scope,target,intent) SELECT gen_random_uuid(),'tag','cap-'||g,'internal' FROM generate_series(1,2000) g`)
	f.call(f.admin, "POST", "/api/firewall/paths/intents", map[string]any{"scope": "tag", "target": "one-more", "intent": "mesh"}, 400)
	exec(`DELETE FROM fw_path_intents WHERE target LIKE 'cap-%'`)

	// The round trip: declared mesh, the socket is internal, so a
	// class_mismatch finding opens in the background.
	v := wait("finding opens", func(v pathsView) bool { return len(v.Findings) == 1 && v.Findings[0].Status == "open" })
	finding := v.Findings[0]
	if finding.Kind != "class_mismatch" || finding.EnvironmentID != f.env {
		t.Fatalf("finding %+v", finding)
	}
	// Accepting needs the right and a reason; it lasts the days set.
	f.call(f.viewer, "POST", "/api/firewall/paths/findings/"+finding.ID, map[string]any{"status": "accepted", "reason": "Known and fine"}, 403)
	f.call(f.operator, "POST", "/api/firewall/paths/findings/"+finding.ID, map[string]any{"status": "accepted", "reason": "ok"}, 400)
	f.call(f.operator, "POST", "/api/firewall/paths/findings/"+finding.ID, map[string]any{"status": "accepted", "reason": "Known and fine"}, 200)
	v = view(f.admin)
	if v.Findings[0].Status != "accepted" || v.Findings[0].AcceptUntil == nil || v.Findings[0].AcceptUntil.Sub(time.Now()) < 29*24*time.Hour || v.Findings[0].AcceptUntil.Sub(time.Now()) > 31*24*time.Hour {
		t.Fatalf("accepted %+v", v.Findings[0])
	}
	// What the finding shows changes (another process): it reopens.
	sockets("ok", `[{"proto":"tcp","address":"0.0.0.0","port":3000,"process":"=cmd"}]`)
	f.call(f.admin, "PUT", "/api/firewall/paths/settings", map[string]any{"alerts": true, "acceptDays": 30, "version": 1}, 200)
	wait("reopens on change", func(v pathsView) bool { return len(v.Findings) == 1 && v.Findings[0].Status == "open" })

	// The export: administrators' download, formulas guarded, audited.
	csv := string(f.call(f.admin, "GET", "/api/firewall/paths?format=csv", nil, 200))
	if !strings.HasPrefix(csv, "server,proto,port") || !strings.Contains(csv, "'=cmd") {
		t.Fatalf("csv %s", csv)
	}
	var exports int
	db.QueryRow(ctx, `SELECT count(*) FROM audit WHERE action='firewall.paths.export'`).Scan(&exports)
	if exports != 1 {
		t.Fatalf("exports audited %d", exports)
	}
	// Readers see their Servers' rows; settings beyond the ranges are
	// trimmed for them.
	rv := view(f.viewer)
	if len(rv.Paths) != 1 || rv.Settings.Version != 0 || rv.MayReview {
		t.Fatalf("viewer %+v", rv)
	}

	// The sockets cannot be read: the finding stays, marked stale.
	sockets("error", `[]`)
	f.call(f.admin, "PUT", "/api/firewall/paths/settings", map[string]any{"alerts": true, "acceptDays": 30, "version": 2}, 200)
	wait("stale", func(v pathsView) bool {
		return len(v.Findings) == 1 && v.Findings[0].Stale && v.Findings[0].Status == "open"
	})
	// Read again in full without the socket: it resolves, and a resolved
	// finding can be neither accepted nor reopened.
	sockets("ok", `[]`)
	f.call(f.admin, "PUT", "/api/firewall/paths/settings", map[string]any{"alerts": true, "acceptDays": 30, "version": 3}, 200)
	wait("resolves", func(v pathsView) bool { return len(v.Findings) == 0 })
	f.call(f.admin, "POST", "/api/firewall/paths/findings/"+finding.ID, map[string]any{"status": "open"}, 404)

	// Removing an intent needs the right and write access.
	f.call(f.viewer, "DELETE", "/api/firewall/paths/intents/"+intents[0].ID, nil, 403)
	f.call(f.operator, "DELETE", "/api/firewall/paths/intents/"+intents[0].ID, nil, 200)

	// Review PX7 2: a mesh plugin cannot call the whole internet mesh. The
	// refused range is a finding of its own; the plugin's ranges count only
	// once an administrator approves exactly that set, and public space
	// cannot be approved.
	meshMu.Lock()
	meshRaw = json.RawMessage(`{"ranges":["0.0.0.0/0","100.64.0.0/10"]}`)
	meshMu.Unlock()
	f.call(f.admin, "PUT", "/api/firewall/paths/settings", map[string]any{"alerts": true, "acceptDays": 30, "version": 4}, 200)
	wait("refused range", func(v pathsView) bool {
		return slices.ContainsFunc(v.Findings, func(x struct {
			ID, Kind, Status, EnvironmentID string
			AcceptUntil                     *time.Time
			Stale                           bool
		}) bool {
			return x.Kind == "mesh_range_refused" && x.Status == "open"
		})
	})
	type rangesView struct {
		PluginRanges []struct {
			Source   string
			Ranges   []string
			Refused  []struct{ Range, Reason string }
			Approved bool
		}
		LayersAt *time.Time
	}
	var rv2 rangesView
	f.decode(f.call(f.admin, "GET", "/api/firewall/paths", nil, 200), &rv2)
	if len(rv2.PluginRanges) != 1 || rv2.PluginRanges[0].Approved || !slices.Equal(rv2.PluginRanges[0].Ranges, []string{"100.64.0.0/10"}) ||
		len(rv2.PluginRanges[0].Refused) != 1 || rv2.PluginRanges[0].Refused[0].Range != "0.0.0.0/0" || rv2.LayersAt == nil {
		t.Fatalf("plugin ranges %+v", rv2)
	}
	f.decode(f.call(f.viewer, "GET", "/api/firewall/paths", nil, 200), &rv2)
	if len(rv2.PluginRanges) != 0 {
		t.Fatalf("a reader sees plugin ranges: %+v", rv2)
	}
	f.call(f.admin, "PUT", "/api/firewall/paths/settings", map[string]any{"alerts": true, "acceptDays": 30, "version": 5,
		"approvedMeshRanges": map[string][]string{"Mesh (default)": {"0.0.0.0/0"}}}, 400)
	f.call(f.admin, "PUT", "/api/firewall/paths/settings", map[string]any{"alerts": true, "acceptDays": 30, "version": 5,
		"approvedMeshRanges": map[string][]string{"Mesh (default)": {"100.64.0.0/10"}}}, 200)
	deadline := time.Now().Add(20 * time.Second)
	for {
		f.decode(f.call(f.admin, "GET", "/api/firewall/paths", nil, 200), &rv2)
		if len(rv2.PluginRanges) == 1 && rv2.PluginRanges[0].Approved {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("approval not shown: %+v", rv2)
		}
		time.Sleep(100 * time.Millisecond)
	}
}

// TestProxmoxMonitoringRoutes covers the monitoring, node check, capacity,
// fit and costs routes against a simulated Proxmox VE (PX6 review):
// rights (including a raised holder), validation, the node checks keeping
// what a failed part had, the Check Now cool-down, and audits.
func TestProxmoxMonitoringRoutes(t *testing.T) {
	incidentFixtureFor = 10 * time.Minute
	t.Cleanup(func() { incidentFixtureFor = 4 * time.Minute })
	f := newIncidentFixture(t)
	admin := f.admin
	db := f.app.Audit.DB
	var mu sync.Mutex
	failing := map[string]bool{}
	data := func(w http.ResponseWriter, v string) { fmt.Fprintf(w, `{"data":%s}`, v) }
	pve, _ := fakeProxmox(t, "wemanageit@pve!ops=pve-secret", func(w http.ResponseWriter, r *http.Request) bool {
		p := strings.TrimPrefix(r.URL.Path, "/api2/json")
		mu.Lock()
		defer mu.Unlock()
		if failing[p] {
			w.WriteHeader(500)
			return true
		}
		switch {
		case strings.HasSuffix(p, "/apt/update"):
			data(w, `[{"Package":"pve-manager"}]`)
		case p == "/nodes/pve1/disks/list":
			data(w, `[{"devpath":"/dev/sda","model":"Disk","health":"FAILED"}]`)
		case strings.HasSuffix(p, "/disks/list"):
			data(w, `[]`)
		case strings.HasSuffix(p, "/disks/zfs"):
			data(w, `[{"name":"tank","health":"ONLINE","size":100}]`)
		case strings.HasSuffix(p, "/certificates/info"):
			data(w, `[]`)
		case strings.Contains(p, "/storage/") && strings.HasSuffix(p, "/content"):
			data(w, `[]`)
		default:
			return false
		}
		return true
	})
	sum := sha256.Sum256(pve.Certificate().Raw)
	cluster := idFrom(f.call(admin, "POST", "/api/proxmox", map[string]any{"name": "lab", "url": pve.URL, "tokenId": "wemanageit@pve!ops", "tokenSecret": "pve-secret",
		"fingerprint": hex.EncodeToString(sum[:])}, 200))
	f.call(admin, "POST", "/api/proxmox/"+cluster+"/discover", nil, 200)
	base := "/api/proxmox/" + cluster

	// Monitoring settings: administrators, current version, audited in
	// full before and after.
	var ms map[string]any
	f.decode(f.call(admin, "GET", base+"/monitor-settings", nil, 200), &ms)
	ms["version"] = 7
	f.call(admin, "PUT", base+"/monitor-settings", ms, 409)
	ms["version"], ms["stoppedAlert"], ms["monitorMinutes"] = 0, false, 4
	f.call(admin, "PUT", base+"/monitor-settings", ms, 400)
	ms["monitorMinutes"] = 30
	f.call(admin, "PUT", base+"/monitor-settings", ms, 200)
	var details string
	db.QueryRow(context.Background(), `SELECT details::text FROM audit WHERE action='proxmox.monitor.settings' ORDER BY id DESC LIMIT 1`).Scan(&details)
	if !strings.Contains(details, `"before"`) || !strings.Contains(details, `"after"`) || !strings.Contains(details, `"monitorMinutes": 30`) && !strings.Contains(details, `"monitorMinutes":30`) {
		t.Fatalf("audit %s", details)
	}

	// Check Now, then at once again: the cool-down answers 429.
	var facts []struct {
		Node         string
		Updates      int
		UpdatesSince *time.Time
		Disks        []struct{ Path, Health string }
		Errors       []string
	}
	f.decode(f.call(admin, "POST", base+"/node-facts", nil, 200), &facts)
	if len(facts) != 2 || facts[0].Updates != 1 || facts[0].UpdatesSince == nil || len(facts[0].Disks) != 1 {
		t.Fatalf("facts %+v", facts)
	}
	since := *facts[0].UpdatesSince
	f.call(admin, "POST", base+"/node-facts", nil, 429)
	diskAlert := func(c *http.Client) bool {
		var list []struct{ Title, ResourceKind string }
		f.decode(f.call(c, "GET", "/api/alerts?state=open", nil, 200), &list)
		for _, a := range list {
			if strings.Contains(a.Title, "Disk /dev/sda") {
				return true
			}
		}
		return false
	}
	if !diskAlert(admin) {
		t.Fatal("no disk alert")
	}
	// Proxmox alerts are about no Server: administrators only.
	if diskAlert(f.operator) {
		t.Fatal("an operator sees a Proxmox alert")
	}
	// A part that fails keeps its facts and alerts: the update clock does
	// not restart and the disk alert does not resolve.
	mu.Lock()
	failing["/nodes/pve1/apt/update"], failing["/nodes/pve1/disks/list"] = true, true
	mu.Unlock()
	if err := f.app.Proxmox.RecheckNodes(f.ctx, cluster); err != nil {
		t.Fatal(err)
	}
	f.decode(f.call(admin, "GET", base+"/node-facts", nil, 200), &facts)
	if facts[0].Updates != 1 || facts[0].UpdatesSince == nil || !facts[0].UpdatesSince.Equal(since) || len(facts[0].Disks) != 1 || len(facts[0].Errors) != 2 {
		t.Fatalf("failed parts %+v", facts[0])
	}
	if !diskAlert(admin) {
		t.Fatal("a failed disk read resolved the disk alert")
	}

	// Capacity and fit.
	f.call(admin, "GET", base+"/capacity", nil, 200)
	for _, q := range []string{"node=pve1&cores=abc", "node=pve1&cores=99999", "node=pve1&memory=NaN", "node=pve1&disk=1e3", "node=pve1&cores=-1"} {
		f.call(admin, "GET", base+"/fit?"+q, nil, 400)
	}
	f.call(admin, "GET", base+"/fit?node=nope&cores=1", nil, 400)
	f.call(admin, "GET", base+"/fit?node=pve2&vmid=4242", nil, 404)
	var fit struct {
		Fits    bool
		Storage *struct {
			Key       string
			Allocated int64
		}
	}
	f.decode(f.call(admin, "GET", base+"/fit?node=pve2&vmid=100", nil, 200), &fit)
	if fit.Storage == nil || fit.Storage.Key != "pve2/local-lvm" || fit.Storage.Allocated < 32<<30 {
		t.Fatalf("a migration counts the guest's disks: %+v", fit.Storage)
	}

	// Costs: the month is bounded; an old month says its samples are gone;
	// the export is audited.
	f.call(admin, "GET", base+"/costs?month=1999-12", nil, 400)
	f.call(admin, "GET", base+"/costs?month="+time.Now().AddDate(0, 2, 0).Format("2006-01"), nil, 400)
	var costs struct{ Note string }
	f.decode(f.call(admin, "GET", base+"/costs?month="+time.Now().AddDate(0, -3, 0).Format("2006-01"), nil, 200), &costs)
	if !strings.Contains(costs.Note, "35 days") {
		t.Fatalf("note %q", costs.Note)
	}
	f.call(admin, "GET", base+"/costs?format=csv", nil, 200)
	var exports int
	db.QueryRow(context.Background(), `SELECT count(*) FROM audit WHERE action='proxmox.costs.export'`).Scan(&exports)
	if exports != 1 {
		t.Fatalf("costs export audited %d", exports)
	}

	// A raised holder (Infrastructure administration) reads capacity and
	// fit, never the monitoring settings, node checks or costs.
	var role struct{ ID string }
	f.decode(f.call(admin, "POST", "/api/iam/roles", map[string]any{"name": "Infra", "rights": []string{"infrastructure.admin"}}, 200), &role)
	f.call(admin, "POST", "/api/iam/roles/"+role.ID+"/assignments", map[string]string{"principal": "user:" + f.ids["inc-operator"]}, 200)
	f.call(f.operator, "GET", base+"/capacity", nil, 200)
	f.call(f.operator, "GET", base+"/fit?node=pve1&cores=1", nil, 200)
	for _, c := range []struct{ method, path string }{{"GET", "/monitor-settings"}, {"PUT", "/monitor-settings"}, {"GET", "/node-facts"}, {"POST", "/node-facts"}, {"GET", "/costs"}} {
		f.call(f.operator, c.method, base+c.path, ms, 403)
	}
	f.call(f.viewer, "GET", base+"/capacity", nil, 403)
}
