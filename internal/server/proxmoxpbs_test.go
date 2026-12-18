package server

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"wemanageit/internal/platform"
)

// fakePBS answers the Proxmox Backup Server API for one datastore that is
// 90% full, a failed verify job, a failed client backup and a certificate
// expiring in ten days, checking the API token. It records the changes it
// was asked for.
func fakePBS(t *testing.T, token string) (*httptest.Server, func() []string) {
	t.Helper()
	var mu sync.Mutex
	changes := []string{}
	now := time.Now().Unix()
	data := func(w http.ResponseWriter, v any) { json.NewEncoder(w).Encode(map[string]any{"data": v}) }
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "PBSAPIToken="+token {
			http.Error(w, `{"message":"authentication failure"}`, 401)
			return
		}
		p := strings.TrimPrefix(r.URL.Path, "/api2/json")
		if r.Method != "GET" {
			mu.Lock()
			changes = append(changes, r.Method+" "+p+" "+r.URL.RawQuery)
			mu.Unlock()
		}
		switch {
		case p == "/version":
			data(w, map[string]any{"version": "3.4", "release": "1"})
		case p == "/admin/datastore":
			data(w, []map[string]any{{"store": "store1", "comment": "Main"}})
		case p == "/status/datastore-usage":
			data(w, []map[string]any{{"store": "store1", "used": 900, "total": 1000, "avail": 100, "estimated-full-date": now + 86400*30}})
		case p == "/config/datastore":
			data(w, []map[string]any{{"name": "store1", "path": "/mnt/datastore/store1", "gc-schedule": "daily"}})
		case p == "/admin/gc" && r.Method == "GET":
			data(w, []map[string]any{{"store": "store1", "last-run-state": "ok", "last-run-endtime": now - 600, "schedule": "daily"}})
		case p == "/admin/verify":
			data(w, []map[string]any{{"id": "v-store1", "store": "store1", "last-run-state": "TASK ERROR: verification failed", "last-run-endtime": now - 300, "last-run-upid": "UPID:pbs:1"}})
		case p == "/admin/prune" || p == "/admin/sync":
			data(w, []map[string]any{})
		case p == "/nodes/localhost/tasks":
			data(w, []map[string]any{{"upid": "UPID:pbs:2", "worker_type": "backup", "worker_id": `store1:vm\x2f100`, "starttime": now - 200, "endtime": now - 100, "status": "error: connection reset", "user": "root@pam"}})
		case p == "/nodes/localhost/report":
			data(w, "pbs system report: hostname pbs1")
		case p == "/nodes/localhost/certificates/info":
			data(w, []map[string]any{{"filename": "proxy.pem", "notafter": now + 10*86400, "subject": "CN=pbs.example.org", "fingerprint": "AA:BB"}})
		case p == "/admin/datastore/store1/gc" && r.Method == "POST":
			data(w, "UPID:pbs:00000001:00000002:00000003:00000004:garbage_collection:store1:root@pam:")
		case p == "/admin/datastore/store1/snapshots" && r.Method == "DELETE":
			data(w, nil)
		case p == "/admin/datastore/store1/namespace":
			data(w, []map[string]any{{"ns": ""}})
		case p == "/admin/datastore/store1/groups":
			data(w, []map[string]any{{"backup-type": "vm", "backup-id": "100", "backup-count": 3, "last-backup": now - 3600, "owner": "root@pam"},
				{"backup-type": "host", "backup-id": "files", "backup-count": 1}})
		default:
			http.Error(w, `{"message":"not found"}`, 404)
		}
	}))
	t.Cleanup(srv.Close)
	return srv, func() []string { mu.Lock(); defer mu.Unlock(); return append([]string(nil), changes...) }
}

// TestProxmoxBackupServer adds a backup server, reads it, refuses changes
// until Allow changes is on and destructive ones until confirmed, polls
// its health into alerts once, takes its notifications through the
// webhook, carries the retired plugin's connections and the earlier
// built-in servers over, keeps the plugin's Flow step, event and webhook
// address working once it is removed, and maps guests to backup groups.
func TestProxmoxBackupServer(t *testing.T) {
	incidentFixtureFor = 12 * time.Minute
	t.Cleanup(func() { incidentFixtureFor = 4 * time.Minute })
	f := newIncidentFixture(t)
	admin := f.admin
	pbs, changes := fakePBS(t, "wemanageit@pbs!ops:secret")
	sum := sha256.Sum256(pbs.Certificate().Raw)
	fingerprint := hex.EncodeToString(sum[:])

	for _, bad := range []map[string]any{
		{"name": "x", "url": "http://pbs.example.org:8007", "tokenId": "a@pbs!b", "tokenSecret": "s"},
		{"name": "x", "url": pbs.URL + "/api2/json", "tokenId": "a@pbs!b", "tokenSecret": "s"},
		{"name": "x", "url": pbs.URL, "tokenId": "no-realm", "tokenSecret": "s"},
		{"name": "x", "url": pbs.URL, "tokenId": "a@pbs!b"},
		{"name": "x", "url": pbs.URL, "tokenId": "a@pbs!b", "tokenSecret": "s", "fingerprint": "zz"},
	} {
		f.call(admin, "POST", "/api/proxmox-pbs", bad, 400)
	}
	var created struct {
		ID      string
		Version int
	}
	f.decode(f.call(admin, "POST", "/api/proxmox-pbs", map[string]any{"name": "backup-1", "url": pbs.URL, "tokenId": "wemanageit@pbs!ops", "tokenSecret": "secret",
		"fingerprint": strings.ToUpper(fingerprint)}, 200), &created)
	id := created.ID
	f.call(f.operator, "GET", "/api/proxmox-pbs", nil, 403)
	listed := string(f.call(admin, "GET", "/api/proxmox-pbs", nil, 200))
	if strings.Contains(listed, "secret\"") || !strings.Contains(listed, `"hasSecret":true`) || !strings.Contains(listed, `"allowChanges":false`) {
		t.Fatalf("listed %s", listed)
	}

	// Reads.
	tested := string(f.call(admin, "POST", "/api/proxmox-pbs/"+id+"/test", nil, 200))
	if !strings.Contains(tested, "3.4-1: 1 datastore, read-only.") {
		t.Fatalf("test %s", tested)
	}
	var stores struct{ Result []map[string]any }
	f.decode(f.call(admin, "POST", "/api/proxmox-pbs/"+id+"/call/datastores", map[string]any{}, 200), &stores)
	if len(stores.Result) != 1 || stores.Result[0]["usedPercent"] != 90.0 || stores.Result[0]["gcSchedule"] != "daily" {
		t.Fatalf("datastores %+v", stores.Result)
	}
	f.call(admin, "POST", "/api/proxmox-pbs/"+id+"/call/nothing", map[string]any{}, 404)

	// Changes need Allow changes, then a typed confirmation where they
	// remove something.
	f.call(admin, "POST", "/api/proxmox-pbs/"+id+"/call/startGc", map[string]any{"args": map[string]any{"store": "store1"}}, 403)
	f.call(admin, "PUT", "/api/proxmox-pbs/"+id, map[string]any{"name": "backup-1", "url": pbs.URL, "tokenId": "wemanageit@pbs!ops", "fingerprint": fingerprint,
		"allowChanges": true, "version": 9}, 409)
	f.call(admin, "PUT", "/api/proxmox-pbs/"+id, map[string]any{"name": "backup-1", "url": pbs.URL, "tokenId": "wemanageit@pbs!ops", "fingerprint": fingerprint,
		"allowChanges": true, "version": created.Version}, 200)
	started := string(f.call(admin, "POST", "/api/proxmox-pbs/"+id+"/call/startGc", map[string]any{"args": map[string]any{"store": "store1"}}, 200))
	if !strings.Contains(started, "garbage_collection") {
		t.Fatalf("gc %s", started)
	}
	forget := map[string]any{"store": "store1", "snapshot": "vm/100/2026-10-11T02:00:00Z"}
	f.call(admin, "POST", "/api/proxmox-pbs/"+id+"/call/forgetSnapshot", map[string]any{"args": forget}, 400)
	f.call(admin, "POST", "/api/proxmox-pbs/"+id+"/call/forgetSnapshot", map[string]any{"args": forget, "confirm": "vm/100"}, 400)
	// The confirmation names the datastore too (review 15).
	f.call(admin, "POST", "/api/proxmox-pbs/"+id+"/call/forgetSnapshot", map[string]any{"args": forget, "confirm": "vm/100/2026-10-11T02:00:00Z"}, 400)
	f.call(admin, "POST", "/api/proxmox-pbs/"+id+"/call/forgetSnapshot", map[string]any{"args": forget, "confirm": "vm/100/2026-10-11T02:00:00Z in store1"}, 200)
	// The API console confirms a change as METHOD path (review 2).
	f.call(admin, "POST", "/api/proxmox-pbs/"+id+"/call/apiConsole", map[string]any{"args": map[string]any{"method": "POST", "path": "/admin/datastore/store1/gc"}}, 400)
	f.call(admin, "POST", "/api/proxmox-pbs/"+id+"/call/apiConsole", map[string]any{"args": map[string]any{"method": "DELETE", "path": "/access/users/wemanageit@pbs/token/ops"},
		"confirm": "DELETE /access/users/wemanageit@pbs/token/ops"}, 403)
	// A download leaves Core: audited with what and how large, never its
	// contents (review 3).
	f.call(admin, "POST", "/api/proxmox-pbs/"+id+"/call/report", map[string]any{}, 200)
	var reportAudit string
	f.app.Proxmox.DB.QueryRow(f.ctx, `SELECT details::text FROM audit WHERE action='proxmox.pbs.report' ORDER BY id DESC LIMIT 1`).Scan(&reportAudit)
	if !strings.Contains(reportAudit, `"bytes"`) || strings.Contains(reportAudit, "hostname pbs1") {
		t.Fatalf("report audit %q", reportAudit)
	}
	// Moving a server needs its secret again (review 4); a pin cannot be
	// checked through an agent (review 9); the agent's Server must exist.
	f.call(admin, "PUT", "/api/proxmox-pbs/"+id, map[string]any{"name": "backup-1", "url": "https://pbs-elsewhere.example.org:8007", "tokenId": "wemanageit@pbs!ops", "fingerprint": fingerprint,
		"allowChanges": true, "version": created.Version + 1}, 400)
	f.call(admin, "PUT", "/api/proxmox-pbs/"+id, map[string]any{"name": "backup-1", "url": pbs.URL, "tokenId": "wemanageit@pbs!ops", "tokenSecret": "secret", "fingerprint": fingerprint,
		"viaServer": platform.ID(), "allowChanges": true, "version": created.Version + 1}, 400)
	f.call(admin, "PUT", "/api/proxmox-pbs/"+id, map[string]any{"name": "backup-1", "url": pbs.URL, "tokenId": "wemanageit@pbs!ops", "tokenSecret": "secret",
		"viaServer": platform.ID(), "allowChanges": true, "version": created.Version + 1}, 400)
	got := strings.Join(changes(), "\n")
	when, _ := time.Parse(time.RFC3339, "2026-10-11T02:00:00Z")
	if !strings.Contains(got, "POST /admin/datastore/store1/gc") || !strings.Contains(got, "DELETE /admin/datastore/store1/snapshots backup-id=100&backup-time="+strconv.FormatInt(when.Unix(), 10)+"&backup-type=vm") {
		t.Fatalf("changes:\n%s", got)
	}
	f.call(f.operator, "POST", "/api/proxmox-pbs/"+id+"/call/datastores", map[string]any{}, 403)

	// Health: each condition once, with its alert under the plugin's name.
	f.app.Proxmox.PollPBS(f.ctx)
	_, _ = f.app.Proxmox.DB.Exec(f.ctx, `UPDATE proxmox_pbs_servers SET polled_at=NULL`)
	f.app.Proxmox.PollPBS(f.ctx)
	var events []struct{ Type, Key, Title string }
	f.decode(f.call(admin, "GET", "/api/proxmox-pbs/"+id+"/events", nil, 200), &events)
	types := map[string]string{}
	for _, e := range events {
		types[e.Type+" "+e.Key] = e.Title
	}
	for k, want := range map[string]string{
		"jobFailed job:verify:v-store1":     "The verify job v-store1 failed on store1",
		"backupFailed backup:store1:vm/100": "A backup of store1:vm/100 failed",
		"datastoreSpace space:store1":       "store1 is 90% full",
		"certificateExpiring cert:proxy":    "PBS's certificate expires in 9 days",
		"datastoreUnavailable down:store1":  "store1 is available again",
		"jobFailed job:gc:store1":           "Garbage collection ran again on store1",
	} {
		if title, ok := types[k]; !ok || (title != want && !(strings.HasPrefix(k, "certificate") && strings.HasPrefix(title, "PBS's certificate expires in"))) {
			t.Errorf("event %s: %q, want %q (all %v)", k, title, want, types)
		}
	}
	if len(events) != 6 {
		t.Fatalf("events polled twice: %d", len(events))
	}
	var open int
	f.app.Proxmox.DB.QueryRow(f.ctx, `SELECT count(*) FROM alerts WHERE key LIKE 'plugin:wemanageit.pbs:event:%' AND type LIKE 'plugin:wemanageit.pbs:%' AND resolved_at IS NULL`).Scan(&open)
	if open != 4 {
		t.Fatalf("open alerts %d", open)
	}

	// Notifications through the webhook, with its own secret.
	note := map[string]any{"title": "Verify failed", "message": "store1: 2 chunks bad", "severity": "error", "timestamp": time.Now().Unix(), "fields": map[string]any{"type": "verify", "datastore": "store1"}}
	hook := func(path, secret string, want int) string {
		b, _ := json.Marshal(note)
		req, _ := http.NewRequest("POST", f.srv.URL+path, bytes.NewReader(b))
		if secret != "" {
			req.Header.Set("Authorization", "Bearer "+secret)
		}
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		var out bytes.Buffer
		out.ReadFrom(res.Body)
		if res.StatusCode != want {
			t.Fatalf("%s: %d %s", path, res.StatusCode, out.String())
		}
		return out.String()
	}
	hook("/hooks/proxmox-pbs/"+id+"/notifications", "x", 404)
	var made struct{ Secret, Path string }
	f.decode(f.call(admin, "POST", "/api/proxmox-pbs/"+id+"/webhook-secret", nil, 200), &made)
	hook(made.Path, "wrong", 401)
	if got := hook(made.Path, made.Secret, 200); !strings.Contains(got, `"accepted":1`) {
		t.Fatalf("webhook %s", got)
	}
	if got := hook(made.Path, made.Secret, 200); !strings.Contains(got, `"accepted":0`) {
		t.Fatalf("webhook again %s", got)
	}

	// Guests the backup server protects, through its link to a cluster.
	pve, _ := fakeProxmox(t, "wemanageit@pve!ops=pve-secret")
	pveSum := sha256.Sum256(pve.Certificate().Raw)
	cluster := idFrom(f.call(admin, "POST", "/api/proxmox", map[string]any{"name": "lab", "url": pve.URL, "tokenId": "wemanageit@pve!ops", "tokenSecret": "pve-secret",
		"fingerprint": hex.EncodeToString(pveSum[:])}, 200))
	f.call(admin, "POST", "/api/proxmox/"+cluster+"/discover", nil, 200)
	// A cluster's address cannot move without its secret (review 4).
	f.call(admin, "PUT", "/api/proxmox/"+cluster, map[string]any{"name": "lab", "url": "https://pve-elsewhere.example.org:8006", "tokenId": "wemanageit@pve!ops", "version": 1}, 400)
	f.call(admin, "PUT", "/api/proxmox-pbs/"+id, map[string]any{"name": "backup-1", "url": pbs.URL, "tokenId": "wemanageit@pbs!ops", "fingerprint": fingerprint,
		"allowChanges": true, "clusterId": cluster, "clusterStore": "store1", "version": created.Version + 1}, 200)
	// Protection comes from the health poll's cache (review 5).
	_, _ = f.app.Proxmox.DB.Exec(f.ctx, `UPDATE proxmox_pbs_servers SET polled_at=NULL`)
	f.app.Proxmox.PollPBS(f.ctx)
	var protection struct {
		Groups []struct {
			VMID      int
			Server    string
			Group     string
			Snapshots float64
		}
	}
	f.decode(f.call(admin, "GET", "/api/proxmox/"+cluster+"/pbs-protection", nil, 200), &protection)
	if len(protection.Groups) != 1 || protection.Groups[0].VMID != 100 || protection.Groups[0].Snapshots != 3 || protection.Groups[0].Server != "backup-1" {
		t.Fatalf("protection %+v", protection)
	}

	// Carry-over: the plugin's connection keeps its ID, Allow changes,
	// webhook secret and seen events; the earlier built-in server keeps its
	// ID and reads only.
	db, vault := f.app.Proxmox.DB, f.app.Proxmox.Vault
	pluginConn, legacyID := platform.ID(), platform.ID()
	values, _ := json.Marshal(map[string]string{"url": pbs.URL, "tokenId": "wemanageit@pbs!ops", "tokenSecret": "secret", "fingerprint": fingerprint, "allowChanges": "true"})
	mustExec := func(sql string, args ...any) {
		t.Helper()
		if _, err := db.Exec(f.ctx, sql, args...); err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
	}
	mustExec(`INSERT INTO plugins(id,version,tier,source,source_name,manifest,digest,bundle,sha256,installed_by) VALUES('wemanageit.pbs','1.0.0','official','catalog','WeManageIt','{"id":"wemanageit.pbs","name":"Proxmox Backup Server","api":4}','d','\x00','s','inc-admin')`)
	mustExec(`INSERT INTO plugin_connections(id,plugin,name,connection) VALUES($1,'wemanageit.pbs','backup-1',$2)`, pluginConn, vault.Seal(string(values)))
	mustExec(`INSERT INTO plugin_event_sources(plugin,connection,source,secret) VALUES('wemanageit.pbs',$1,'notifications',$2)`, pluginConn, vault.Seal("plugin-hook-secret"))
	mustExec(`INSERT INTO plugin_events(id,plugin,connection,source,type,key,dedupe,title) VALUES($1,'wemanageit.pbs',$2,'health','jobFailed','job:verify:v-store1','seen-before','Seen')`, platform.ID(), pluginConn)
	mustExec(`CREATE TABLE pbs_servers(id uuid PRIMARY KEY,name text,url text,token_id text,token_secret text,fingerprint text,inventory jsonb,created_at timestamptz DEFAULT now())`)
	mustExec(`INSERT INTO pbs_servers(id,name,url,token_id,token_secret,fingerprint,inventory) VALUES($1,'old-pbs',$2,'old@pbs!ro',$3,'','{"datastores":1}')`, legacyID, "https://pbs-old.example.org:8007", vault.Seal("old-secret"))
	var state struct {
		PluginInstalled                           bool
		PluginConnections, LegacyServers, Waiting int
	}
	f.decode(f.call(admin, "GET", "/api/proxmox-pbs-migration", nil, 200), &state)
	if !state.PluginInstalled || state.PluginConnections != 1 || state.LegacyServers != 1 || state.Waiting != 2 {
		t.Fatalf("migration %+v", state)
	}
	var carried struct {
		Carried int
		Lines   []string
	}
	f.decode(f.call(admin, "POST", "/api/proxmox-pbs-migration", nil, 200), &carried)
	if carried.Carried != 2 || !strings.Contains(strings.Join(carried.Lines, "\n"), "backup-1: carried over from the plugin as backup-1 2") {
		t.Fatalf("carried %+v", carried)
	}
	f.decode(f.call(admin, "POST", "/api/proxmox-pbs-migration", nil, 200), &carried)
	if carried.Carried != 0 {
		t.Fatalf("carried twice %+v", carried)
	}
	var servers []struct {
		ID, Name, CarriedFrom string
		AllowChanges, Webhook bool
	}
	f.decode(f.call(admin, "GET", "/api/proxmox-pbs", nil, 200), &servers)
	byID := map[string]string{}
	for _, s := range servers {
		byID[s.ID] = s.Name + " " + s.CarriedFrom + " " + map[bool]string{true: "changes", false: "reads"}[s.AllowChanges] + " " + map[bool]string{true: "webhook", false: "-"}[s.Webhook]
	}
	if byID[pluginConn] != "backup-1 2 plugin changes webhook" || byID[legacyID] != "old-pbs core reads -" {
		t.Fatalf("servers %v", byID)
	}
	var seen int
	db.QueryRow(f.ctx, `SELECT count(*) FROM proxmox_pbs_events WHERE server_id=$1 AND dedupe='seen-before'`, pluginConn).Scan(&seen)
	if seen != 1 {
		t.Fatal("the plugin's seen events were not carried over")
	}

	// While the plugin is installed it still answers its own steps; once it
	// is removed, Core answers its Flow step, event and webhook address.
	mustExec(`DELETE FROM plugins WHERE id='wemanageit.pbs'`)
	if err := f.app.Plugins.CheckEvent(f.ctx, "wemanageit.pbs", "jobFailed"); err != nil {
		t.Fatalf("event: %v", err)
	}
	if err := f.app.Plugins.CheckFlowStep(f.ctx, "plugin:wemanageit.pbs:datastore-usage", "backup-1"); err != nil {
		t.Fatalf("step: %v", err)
	}
	var actor platform.User
	db.QueryRow(f.ctx, `SELECT id::text,username,role FROM users WHERE username='inc-admin'`).Scan(&actor.ID, &actor.Username, &actor.Role)
	out, err := f.app.Plugins.RunFlowStep(context.Background(), actor, "plugin:wemanageit.pbs:datastore-usage", "backup-1", map[string]any{"store": "store1"}, "run/1")
	if err != nil {
		t.Fatalf("step: %v", err)
	}
	if o, _ := out.(map[string]any); o["usedPercent"] != 90.0 {
		t.Fatalf("step %+v", out)
	}
	if _, err := f.app.Plugins.RunFlowStep(context.Background(), actor, "plugin:wemanageit.pbs:garbage-collection", "old-pbs", map[string]any{"store": "store1"}, "run/2"); err == nil ||
		!strings.Contains(err.Error(), "only reads") {
		t.Fatalf("read-only step: %v", err)
	}
	hook("/hooks/plugin-events/wemanageit.pbs/notifications/"+pluginConn, "plugin-hook-secret", 200)
	// The old address takes the bearer word in any case (review 13).
	{
		b, _ := json.Marshal(map[string]any{"title": "Sync done", "severity": "info", "timestamp": time.Now().Unix() + 1})
		req, _ := http.NewRequest("POST", f.srv.URL+"/hooks/plugin-events/wemanageit.pbs/notifications/"+pluginConn, bytes.NewReader(b))
		req.Header.Set("Authorization", "  bearer   plugin-hook-secret ")
		res, err := http.DefaultClient.Do(req)
		if err != nil || res.StatusCode != 200 {
			t.Fatalf("lower-case bearer: %v %v", err, res)
		}
		res.Body.Close()
	}
	// The plugin's call route answers with the built-in operation.
	var compat struct {
		Result []map[string]any `json:"result"`
	}
	f.decode(f.call(admin, "POST", "/api/plugins/wemanageit.pbs/call/datastores", map[string]any{"connection": pluginConn, "args": map[string]any{}}, 200), &compat)
	if len(compat.Result) != 1 || compat.Result[0]["store"] != "store1" {
		t.Fatalf("compat %+v", compat)
	}
	f.call(f.operator, "POST", "/api/plugins/wemanageit.pbs/call/datastores", map[string]any{"connection": pluginConn}, 403)
	// A carried server that is removed never comes back (review 1): not by
	// the button, nor by a later start.
	f.call(admin, "DELETE", "/api/proxmox-pbs/"+legacyID, nil, 200)
	f.decode(f.call(admin, "POST", "/api/proxmox-pbs-migration", nil, 200), &carried)
	if carried.Carried != 0 {
		t.Fatalf("a removed server came back %+v", carried)
	}
	if _, n, err := f.app.Proxmox.CarryOverPBS(f.ctx); err != nil || n != 0 {
		t.Fatalf("carry-over after removal: %d %v", n, err)
	}
	f.decode(f.call(admin, "GET", "/api/proxmox-pbs-migration", nil, 200), &state)
	if state.Waiting != 0 {
		t.Fatalf("a removed server waits to be carried over %+v", state)
	}
	var audits int
	db.QueryRow(f.ctx, `SELECT count(*) FROM audit WHERE action IN ('proxmox.pbs.startGc','proxmox.pbs.forgetSnapshot','proxmox.pbs.save','proxmox.pbs.carry_over')`).Scan(&audits)
	if audits < 5 {
		t.Fatalf("audits %d", audits)
	}
}
