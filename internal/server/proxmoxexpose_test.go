package server

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"wemanageit/internal/modules/proxmox"
)

// TestProxmoxExposeRoutes: exposing through the proxy needs the rights of
// all three modules, held by the caller; nothing is public by default;
// the plugin's answer is bounded; the intent reaches Network Paths once
// the guest is a Server; one operation at a time per guest.
func TestProxmoxExposeRoutes(t *testing.T) {
	incidentFixtureFor = 10 * time.Minute
	t.Cleanup(func() { incidentFixtureFor = 4 * time.Minute })
	f := newIncidentFixture(t)
	admin, db, ctx := f.admin, f.app.Audit.DB, f.ctx
	// Guest 100 has a creation time and a card; its guest agent answers
	// once agentUp; ctime changes when another guest takes its number.
	var pveMu sync.Mutex
	agentUp, ctime, gone := false, "1700000000", false
	data := func(w http.ResponseWriter, v any) { json.NewEncoder(w).Encode(map[string]any{"data": v}) }
	pve, _ := fakeProxmox(t, "wemanageit@pve!ops=pve-secret", func(w http.ResponseWriter, r *http.Request) bool {
		pveMu.Lock()
		defer pveMu.Unlock()
		switch r.URL.Path {
		case "/api2/json/nodes/pve1/qemu/100/config":
			data(w, map[string]any{"name": "web", "meta": "creation-qemu=8.1.2,ctime=" + ctime, "digest": "d1", "net0": "virtio=BC:24:11:00:00:01,bridge=vmbr0"})
			return true
		case "/api2/json/nodes/pve1/qemu/100/agent/network-get-interfaces":
			if !agentUp {
				http.Error(w, `{"data":null}`, 500)
			} else {
				data(w, map[string]any{"result": []map[string]any{{"name": "eth0", "ip-addresses": []map[string]any{{"ip-address": "10.0.0.5", "prefix": 24}, {"ip-address": "127.0.0.1"}}}}})
			}
			return true
		case "/api2/json/cluster/resources":
			if gone {
				data(w, []map[string]any{{"type": "node", "node": "pve1", "status": "online", "maxcpu": 16, "maxmem": 64 << 30}})
				return true
			}
		}
		return false
	})
	setPVE := func(fn func()) { pveMu.Lock(); fn(); pveMu.Unlock() }
	sum := sha256.Sum256(pve.Certificate().Raw)
	cluster := idFrom(f.call(admin, "POST", "/api/proxmox", map[string]any{"name": "lab", "url": pve.URL, "tokenId": "wemanageit@pve!ops", "tokenSecret": "pve-secret",
		"fingerprint": hex.EncodeToString(sum[:])}, 200))
	f.call(admin, "POST", "/api/proxmox/"+cluster+"/discover", nil, 200)
	base := "/api/proxmox/" + cluster + "/guests/100/expose"

	// No proxy plugin: nothing to publish through, internal still works.
	var pubs []proxmox.Publisher
	f.decode(f.call(admin, "GET", "/api/proxmox-expose/publishers", nil, 200), &pubs)
	if len(pubs) != 0 {
		t.Fatalf("publishers %+v", pubs)
	}
	private := map[string]any{"mode": "private", "plugin": "example.proxy", "connection": "", "hostname": "app.example.com", "port": 8080, "authProvider": "sso", "groups": []string{"ops"}}
	f.call(admin, "POST", base, private, 400)
	f.call(f.operator, "POST", base, map[string]any{"mode": "internal"}, 403)

	// A proxy plugin, faked at the adapter.
	var mu sync.Mutex
	var calls []map[string]any
	failApply, failRemove, statusExists := false, false, false
	count := func(which, host string) int {
		mu.Lock()
		defer mu.Unlock()
		n := 0
		for _, c := range calls {
			if args, _ := c["args"].(map[string]any); c["which"] == which && (host == "" || args["hostname"] == host) {
				n++
			}
		}
		return n
	}
	f.app.Proxmox.Publishers = func(context.Context) ([]proxmox.Publisher, error) {
		return []proxmox.Publisher{{Plugin: "example.proxy", Name: "Example Proxy", Label: "Reverse proxy", Right: "plugin:example.proxy:publish",
			Connections: []proxmox.PublishConnection{{ID: "", Name: "Example Proxy"}}}}, nil
	}
	f.app.Proxmox.PublishCall = func(_ context.Context, plugin, conn, which string, args map[string]any) (json.RawMessage, error) {
		mu.Lock()
		defer mu.Unlock()
		calls = append(calls, map[string]any{"which": which, "args": args})
		switch which {
		case "options":
			return json.RawMessage(`{"authProviders":[{"id":"sso","label":"SSO"},{"id":"bad id"}],"groups":[{"id":"ops"}],"note":"The tunnel agent reloads targets every minute."}`), nil
		case "status":
			if statusExists {
				return json.RawMessage(`{"exists":true,"resourceId":"res-left"}`), nil
			}
			return json.RawMessage(`{"tunnel":{"state":"picked-up"}}`), nil
		case "remove":
			if failRemove {
				return nil, errors.New("proxy unreachable")
			}
			return json.RawMessage(`{}`), nil
		}
		if failApply {
			return nil, errors.New("upstream timeout")
		}
		return json.RawMessage(`{"resourceId":"res-1","detail":"` + strings.Repeat("x", 900) + `","tunnel":{"state":"pending","note":"Wait a minute"}}`), nil
	}
	holds := true
	wired := f.app.Proxmox.HoldsRight
	f.app.Proxmox.HoldsRight = func(ctx context.Context, user, right string) bool {
		if right == "plugin:example.proxy:publish" {
			return holds
		}
		return wired(ctx, user, right)
	}
	var opts proxmox.PublishOptions
	f.decode(f.call(admin, "GET", "/api/proxmox-expose/options?plugin=example.proxy&connection=", nil, 200), &opts)
	if len(opts.AuthProviders) != 1 || opts.Note == "" {
		t.Fatalf("options %+v", opts)
	}

	// The proxy's own right is the caller's.
	holds = false
	f.call(admin, "POST", base, private, 403)
	holds = true
	// Nothing is public by default: a reason is needed.
	public := map[string]any{"mode": "public", "plugin": "example.proxy", "connection": "", "hostname": "www.example.com", "port": 80}
	f.call(admin, "POST", base, public, 400)

	// Private with no groups needs an explicit confirmation; groups and
	// authentication must be ones the plugin offers; one name, no wildcard.
	noGroups := map[string]any{"mode": "private", "plugin": "example.proxy", "connection": "", "hostname": "app.example.com", "port": 8080, "authProvider": "sso"}
	f.call(admin, "POST", base, noGroups, 400)
	f.call(admin, "POST", base, map[string]any{"mode": "private", "plugin": "example.proxy", "connection": "", "hostname": "app.example.com", "port": 8080, "authProvider": "sso", "groups": []string{"admins"}}, 400)
	f.call(admin, "POST", base, map[string]any{"mode": "private", "plugin": "example.proxy", "connection": "", "hostname": "app.example.com", "port": 8080, "authProvider": "github"}, 400)
	f.call(admin, "POST", base, map[string]any{"mode": "public", "plugin": "example.proxy", "connection": "", "hostname": "*.example.com", "port": 80, "note": "Public website"}, 400)
	// No address from the guest agent, the cards or the registry: refused.
	f.call(admin, "POST", base, private, 409)
	setPVE(func() { agentUp = true })

	var e proxmox.Exposure
	f.decode(f.call(admin, "POST", base, private, 200), &e)
	if e.State != "done" || e.ResourceID != "res-1" || e.Tunnel != "pending" || len(e.Detail) > 510 || e.Intent != "waiting" {
		t.Fatalf("exposure %+v", e)
	}
	mu.Lock()
	last := calls[len(calls)-1]
	mu.Unlock()
	if last["which"] != "apply" || last["args"].(map[string]any)["authProvider"] != "sso" || !slices.Equal(last["args"].(map[string]any)["addresses"].([]string), []string{"10.0.0.5"}) {
		t.Fatalf("apply %+v", last)
	}
	var audited int
	db.QueryRow(ctx, `SELECT count(*) FROM audit WHERE action='proxmox.expose.create' AND outcome='success'`).Scan(&audited)
	if audited != 1 {
		t.Fatalf("audit %d", audited)
	}
	f.decode(f.call(admin, "POST", base+"/"+e.ID+"/check", nil, 200), &e)
	if e.Tunnel != "picked-up" {
		t.Fatalf("check %+v", e)
	}
	// A name already exposed is refused.
	f.call(admin, "POST", base, map[string]any{"mode": "public", "plugin": "example.proxy", "connection": "", "hostname": "app.example.com", "port": 80, "note": "Public website"}, 409)

	// One operation at a time per guest.
	if _, err := db.Exec(ctx, `INSERT INTO proxmox_operations(id,integration_id,node,vmid,type,guest,action,status,requested_by,created_at)
 VALUES(gen_random_uuid(),$1,'pve1',100,'qemu','web','power','running','admin',now())`, cluster); err != nil {
		t.Fatal(err)
	}
	f.call(admin, "POST", base, map[string]any{"mode": "internal"}, 409)
	db.Exec(ctx, `UPDATE proxmox_operations SET status='succeeded' WHERE vmid=100 AND action='power'`)

	// Once the guest is a Server, the intent reaches Network Paths.
	if _, err := db.Exec(ctx, `INSERT INTO inventory_assets(id,key,kind,source,source_ref,name,fingerprint) VALUES
 ('7b1f0c1e-3c55-4a8e-9a4e-2f7f1d1c0a11','server:expose','server','servers',$1,'web','\x00'),
 ('8b1f0c1e-3c55-4a8e-9a4e-2f7f1d1c0a11','proxmox-guest:'||$2||'/100','proxmox-guest','proxmox','100','web','\x00')
 ON CONFLICT (key) DO UPDATE SET source_ref=EXCLUDED.source_ref`, f.env, cluster); err != nil {
		t.Fatal(err)
	}
	// Discovery may have made either asset already, under another ID: the
	// keys are what count, so read the IDs back.
	var serverID, guestID string
	if err := db.QueryRow(ctx, `SELECT id::text FROM inventory_assets WHERE key='server:expose'`).Scan(&serverID); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRow(ctx, `SELECT id::text FROM inventory_assets WHERE key='proxmox-guest:'||$1||'/100'`, cluster).Scan(&guestID); err != nil {
		t.Fatal(err)
	}
	db.Exec(ctx, `UPDATE inventory_assets SET merged_into=$1 WHERE id::text=$2`, serverID, guestID)
	// The two share no identifier, so Core's inventory loop would undo
	// the merge on its next correlation pass, and the guest would stop
	// being a Server partway through the test: record it as a person's
	// merge, which correlation keeps, and run a pass now to show it stays.
	if _, err := db.Exec(ctx, `INSERT INTO inventory_matches(id,a,b,state,decided_by,decided_at) VALUES(gen_random_uuid(),$1,$2,'accepted','inc-admin',now())
 ON CONFLICT (a,b) DO UPDATE SET state='accepted',decided_by='inc-admin'`, serverID, guestID); err != nil {
		t.Fatal(err)
	}
	if err := f.app.Inventory.Correlate(ctx); err != nil {
		t.Fatal(err)
	}
	var merged int
	db.QueryRow(ctx, `SELECT count(*) FROM inventory_assets WHERE id::text IN ($1,$2) AND merged_into IS NOT NULL`, serverID, guestID).Scan(&merged)
	if merged != 1 {
		t.Fatalf("the guest and its Server are not merged after correlation (%d)", merged)
	}
	f.app.Proxmox.ExposeDue(ctx)
	var intent, by string
	if err := db.QueryRow(ctx, `SELECT intent,updated_by FROM fw_path_intents WHERE scope='service' AND target=$1`, strings.ToLower(f.env)+"/tcp/8080").Scan(&intent, &by); err != nil || intent != "private" {
		t.Fatalf("intent %q by %q: %v", intent, by, err)
	}
	var list []proxmox.Exposure
	f.decode(f.call(admin, "GET", base, nil, 200), &list)
	if len(list) != 1 || list[0].Intent != "recorded" {
		t.Fatalf("list %+v", list)
	}
	// An internal default never replaces a choice someone declared.
	db.Exec(ctx, `INSERT INTO fw_path_intents(id,scope,target,intent,note,updated_by) VALUES(gen_random_uuid(),'server',$1,'mesh','chosen','someone')`, strings.ToLower(f.env))
	f.decode(f.call(admin, "POST", base, map[string]any{"mode": "internal"}, 200), &e)
	db.QueryRow(ctx, `SELECT intent FROM fw_path_intents WHERE scope='server' AND target=$1`, strings.ToLower(f.env)).Scan(&intent)
	if intent != "mesh" || e.Intent != "recorded" {
		t.Fatalf("internal default replaced %q (%+v)", intent, e)
	}

	// The create wizard plans the exposure and checks it first.
	var plan proxmox.CreatePlan
	create := map[string]any{"kind": "qemu", "template": 9000, "node": "pve1", "storage": "local-lvm", "bridge": "vmbr0", "cores": 1, "memoryMiB": 512, "name": "app1", "ipMode": "dhcp", "dryRun": true}
	f.decode(f.call(admin, "POST", "/api/proxmox/"+cluster+"/provision", create, 200), &plan)
	if !strings.Contains(strings.Join(plan.Actions, "\n"), "internal only") {
		t.Fatalf("plan %+v", plan.Actions)
	}
	create["expose"] = public
	f.call(admin, "POST", "/api/proxmox/"+cluster+"/provision", create, 400)
	public["note"] = "Public website"
	f.decode(f.call(admin, "POST", "/api/proxmox/"+cluster+"/provision", create, 200), &plan)
	if !strings.Contains(strings.Join(plan.Actions, "\n"), "Publish www.example.com") {
		t.Fatalf("plan %+v", plan.Actions)
	}

	// Review PX7 4 and 5: queued requests are applied once, under the
	// guest's lock, for the person who asked as they are now; expired ones
	// never are; each applied one is audited with before and after.
	var adminID string
	db.QueryRow(ctx, `SELECT id::text FROM users WHERE username='inc-admin'`).Scan(&adminID)
	queue := func(host, by, expires string) string {
		var id string
		if err := db.QueryRow(ctx, `INSERT INTO proxmox_exposures(id,integration_id,vmid,guest,mode,plugin,connection,hostname,proto,port,auth_provider,groups,state,intent,created_by,created_by_id,expires_at)
 VALUES(gen_random_uuid(),$1,100,'web','private','example.proxy','',$2,'tcp',8443,'sso','["ops"]','waiting','waiting','inc-admin',$3,now()+$4::interval) RETURNING id::text`, cluster, host, by, expires).Scan(&id); err != nil {
			t.Fatal(err)
		}
		return id
	}
	stateOf := func(id string) (state, detail string) {
		db.QueryRow(ctx, `SELECT state,detail FROM proxmox_exposures WHERE id::text=$1`, id).Scan(&state, &detail)
		return
	}
	db.Exec(ctx, `INSERT INTO proxmox_operations(id,integration_id,node,vmid,type,guest,action,status,requested_by,created_at)
 VALUES(gen_random_uuid(),$1,'pve1',100,'qemu','web','power','running','admin',now())`, cluster)
	q1 := queue("q1.example.com", adminID, "24 hours")
	f.app.Proxmox.ExposeDue(ctx)
	if s, _ := stateOf(q1); s != "waiting" || count("apply", "q1.example.com") != 0 {
		t.Fatalf("published past the guest's lock: %s", s)
	}
	db.Exec(ctx, `UPDATE proxmox_operations SET status='succeeded' WHERE vmid=100 AND action='power'`)
	var wg sync.WaitGroup
	for range 3 {
		wg.Add(1)
		go func() { defer wg.Done(); f.app.Proxmox.ExposeDue(ctx) }()
	}
	wg.Wait()
	if s, d := stateOf(q1); s != "done" || count("apply", "q1.example.com") != 1 {
		t.Fatalf("queued request %s (%s), applied %d times", s, d, count("apply", "q1.example.com"))
	}
	q2 := queue("q2.example.com", "00000000-0000-4000-8000-000000000099", "24 hours")
	q3 := queue("q3.example.com", adminID, "-1 hour")
	f.app.Proxmox.ExposeDue(ctx)
	if s, d := stateOf(q2); s != "failed" || !strings.Contains(d, "no longer active") || count("apply", "q2.example.com") != 0 {
		t.Fatalf("inactive person's request %s (%s)", s, d)
	}
	if s, _ := stateOf(q3); s != "expired" || count("apply", "q3.example.com") != 0 {
		t.Fatalf("expired request %s", s)
	}
	db.QueryRow(ctx, `SELECT count(*) FROM audit WHERE action='proxmox.expose.apply' AND details::text LIKE '%before%'`).Scan(&audited)
	if audited < 2 {
		t.Fatalf("applied requests audited %d", audited)
	}

	// Review PX7 6: after a refused apply the plugin is asked by hostname;
	// a resource it holds makes the exposure unknown, never internal.
	setFail := func(apply, remove, exists bool) {
		mu.Lock()
		failApply, failRemove, statusExists = apply, remove, exists
		mu.Unlock()
	}
	setFail(true, false, true)
	flaky := map[string]any{"mode": "public", "plugin": "example.proxy", "connection": "", "hostname": "flaky.example.com", "port": 80, "note": "Public website"}
	f.decode(f.call(admin, "POST", base, flaky, 200), &e)
	if e.State != "unknown" || e.ResourceID != "res-left" {
		t.Fatalf("refused apply %+v", e)
	}
	setFail(false, false, false)
	// Removing: a failure is reported and alerted; then it is removed.
	f.decode(f.call(admin, "GET", base, nil, 200), &list)
	var unknownID string
	for _, x := range list {
		if x.Hostname == "flaky.example.com" {
			unknownID = x.ID
		}
	}
	setFail(false, true, false)
	f.call(admin, "DELETE", base+"/"+unknownID, nil, 502)
	var open bool
	db.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM alerts WHERE key=$1 AND resolved_at IS NULL)`, "proxmox-expose:"+unknownID).Scan(&open)
	if !open {
		t.Fatal("no alert for a failed removal")
	}
	setFail(false, false, false)
	f.decode(f.call(admin, "DELETE", base+"/"+unknownID, nil, 200), &e)
	db.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM alerts WHERE key=$1 AND resolved_at IS NULL)`, "proxmox-expose:"+unknownID).Scan(&open)
	if e.State != "removed" || open || count("remove", "flaky.example.com") != 2 {
		t.Fatalf("removed %+v, alert open %v", e, open)
	}

	// Mode change: the same proxy updates its resource in place; becoming
	// internal removes it.
	var appID string
	for _, x := range list {
		if x.Hostname == "app.example.com" {
			appID = x.ID
		}
	}
	f.decode(f.call(admin, "PUT", base+"/"+appID, map[string]any{"mode": "public", "plugin": "example.proxy", "connection": "", "hostname": "app.example.com", "port": 8080, "note": "Opened up"}, 200), &e)
	mu.Lock()
	last = calls[len(calls)-1]
	mu.Unlock()
	if e.Mode != "public" || last["which"] != "apply" || last["args"].(map[string]any)["resourceId"] != "res-1" {
		t.Fatalf("mode change %+v, last call %+v", e, last)
	}
	f.decode(f.call(admin, "PUT", base+"/"+appID, map[string]any{"mode": "internal"}, 200), &e)
	if e.Mode != "internal" || e.State != "done" || count("remove", "app.example.com") != 1 {
		t.Fatalf("to internal %+v", e)
	}
	// Stage 8: the service intent it declared goes with it; the choice
	// someone made for the whole Server stays.
	intentOf := func(scope, target string) string {
		var i string
		db.QueryRow(ctx, `SELECT intent FROM fw_path_intents WHERE scope=$1 AND target=$2`, scope, target).Scan(&i)
		return i
	}
	if i := intentOf("service", strings.ToLower(f.env)+"/tcp/8080"); i != "" {
		t.Fatalf("old service intent %q stayed", i)
	}
	if i := intentOf("server", strings.ToLower(f.env)); i != "mesh" {
		t.Fatalf("server intent %q", i)
	}
	// Removing an exposure withdraws the intent it recorded.
	f.decode(f.call(admin, "POST", base, map[string]any{"mode": "private", "plugin": "example.proxy", "connection": "", "hostname": "w.example.com", "port": 9100, "authProvider": "sso", "groups": []string{"ops"}}, 200), &e)
	if e.Intent != "recorded" || intentOf("service", strings.ToLower(f.env)+"/tcp/9100") != "private" {
		t.Fatalf("w.example.com %+v", e)
	}
	// Stage 8 review M3: while another live exposure declares the same
	// service, removing one leaves the intent; and an intent someone
	// changed since is theirs and stays.
	var e2 proxmox.Exposure
	f.decode(f.call(admin, "POST", base, map[string]any{"mode": "private", "plugin": "example.proxy", "connection": "", "hostname": "w2.example.com", "port": 9100, "authProvider": "sso", "groups": []string{"ops"}}, 200), &e2)
	f.decode(f.call(admin, "DELETE", base+"/"+e2.ID, nil, 200), &e2)
	if intentOf("service", strings.ToLower(f.env)+"/tcp/9100") != "private" {
		t.Fatalf("a shared intent went with one of its exposures (%+v)", e2)
	}
	f.decode(f.call(admin, "POST", base, map[string]any{"mode": "private", "plugin": "example.proxy", "connection": "", "hostname": "w3.example.com", "port": 9300, "authProvider": "sso", "groups": []string{"ops"}}, 200), &e2)
	// On a busy database the live call can leave the intent waiting, and
	// Core's own loop records it a moment later: wait until it has, so
	// that record does not overwrite the change below.
	for deadline := time.Now().Add(time.Minute); ; {
		var state, intent string
		db.QueryRow(ctx, `SELECT state,intent FROM proxmox_exposures WHERE id::text=$1`, e2.ID).Scan(&state, &intent)
		if state == "done" && intent == "recorded" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("w3.example.com stayed %s, intent %s", state, intent)
		}
		time.Sleep(100 * time.Millisecond)
	}
	if tag, err := db.Exec(ctx, `UPDATE fw_path_intents SET note='Kept by hand',updated_by='someone' WHERE scope='service' AND target=$1`, strings.ToLower(f.env)+"/tcp/9300"); err != nil || tag.RowsAffected() != 1 {
		t.Fatalf("changing the intent by hand: %v %v", tag, err)
	}
	f.decode(f.call(admin, "DELETE", base+"/"+e2.ID, nil, 200), &e2)
	if i := intentOf("service", strings.ToLower(f.env)+"/tcp/9300"); i != "private" {
		t.Fatalf("an intent someone changed was withdrawn (%q, %+v)", i, e2)
	}
	// An intent that waited is recorded by Core's loop under the guest's
	// operation lock, and never over one someone declared in the meantime.
	waitingIntent := func(host string, port int) string {
		var id string
		if err := db.QueryRow(ctx, `INSERT INTO proxmox_exposures(id,integration_id,vmid,guest,mode,plugin,connection,hostname,proto,port,auth_provider,groups,state,intent,created_by,created_by_id,expires_at)
 VALUES(gen_random_uuid(),$1,100,'web','private','example.proxy','',$2,'tcp',$3,'sso','["ops"]','done','waiting','inc-admin',$4,now()+interval '1 day') RETURNING id::text`, cluster, host, port, adminID).Scan(&id); err != nil {
			t.Fatal(err)
		}
		return id
	}
	exposureIntent := func(id string) string {
		var i string
		db.QueryRow(ctx, `SELECT intent FROM proxmox_exposures WHERE id::text=$1`, id).Scan(&i)
		return i
	}
	w4 := waitingIntent("w4.example.com", 9400)
	db.Exec(ctx, `INSERT INTO proxmox_operations(id,integration_id,node,vmid,type,guest,action,status,requested_by,created_at)
 VALUES(gen_random_uuid(),$1,'pve1',100,'qemu','web','power','running','admin',now())`, cluster)
	f.app.Proxmox.ExposeDue(ctx)
	if i := intentOf("service", strings.ToLower(f.env)+"/tcp/9400"); i != "" || exposureIntent(w4) != "waiting" {
		t.Fatalf("an intent was recorded past the guest's lock: %q, %s", i, exposureIntent(w4))
	}
	db.Exec(ctx, `UPDATE proxmox_operations SET status='succeeded' WHERE vmid=100 AND action='power' AND status='running'`)
	f.app.Proxmox.ExposeDue(ctx)
	if i := intentOf("service", strings.ToLower(f.env)+"/tcp/9400"); i != "private" || exposureIntent(w4) != "recorded" {
		t.Fatalf("the waiting intent: %q, %s", i, exposureIntent(w4))
	}
	w5 := waitingIntent("w5.example.com", 9500)
	db.Exec(ctx, `INSERT INTO fw_path_intents(id,scope,target,intent,note,updated_by,updated_at) VALUES(gen_random_uuid(),'service',$1,'public','Declared meanwhile','someone',now())`, strings.ToLower(f.env)+"/tcp/9500")
	f.app.Proxmox.ExposeDue(ctx)
	var declaredBy string
	db.QueryRow(ctx, `SELECT updated_by FROM fw_path_intents WHERE scope='service' AND target=$1`, strings.ToLower(f.env)+"/tcp/9500").Scan(&declaredBy)
	if i := intentOf("service", strings.ToLower(f.env)+"/tcp/9500"); i != "public" || declaredBy != "someone" || exposureIntent(w5) != "kept" {
		t.Fatalf("an intent declared meanwhile was replaced: %q by %q, %s", i, declaredBy, exposureIntent(w5))
	}
	f.decode(f.call(admin, "DELETE", base+"/"+e.ID, nil, 200), &e)
	if e.Intent != "withdrawn" || intentOf("service", strings.ToLower(f.env)+"/tcp/9100") != "" {
		t.Fatalf("removed but intent %q (%+v)", intentOf("service", strings.ToLower(f.env)+"/tcp/9100"), e)
	}
	var changes int
	db.QueryRow(ctx, `SELECT count(*) FROM audit WHERE action='proxmox.expose.change' AND outcome='success'`).Scan(&changes)
	if changes != 2 {
		t.Fatalf("changes audited %d", changes)
	}

	// Review PX7 11: anything but internal needs a recent sign-in.
	db.Exec(ctx, `UPDATE sessions SET authenticated_at=now()-interval '1 hour',step_up_at=NULL WHERE user_id::text=$1`, adminID)
	f.call(admin, "POST", base, map[string]any{"mode": "public", "plugin": "example.proxy", "connection": "", "hostname": "late.example.com", "port": 80, "note": "Public website"}, 403)
	db.Exec(ctx, `UPDATE sessions SET authenticated_at=now() WHERE user_id::text=$1`, adminID)

	// Review PX7 3: another guest taking the number orphans the exposure
	// and its resource is removed; a deleted guest's removal that fails is
	// alerted and tried again.
	setPVE(func() { ctime = "1800000000" })
	f.app.Proxmox.ExposeOrphans(ctx)
	if s, d := stateOf(q1); s != "removed" || !strings.Contains(d, "different guest") || count("remove", "q1.example.com") != 1 {
		t.Fatalf("replaced guest's exposure %s (%s)", s, d)
	}
	setPVE(func() { ctime = "1700000000" })
	// Stage 8: deleting the guest through WeManageIt marks its exposures
	// at once and withdraws their intents, without the orphan scan.
	f.decode(f.call(admin, "POST", base, map[string]any{"mode": "private", "plugin": "example.proxy", "connection": "", "hostname": "del.example.com", "port": 9200, "authProvider": "sso", "groups": []string{"ops"}}, 200), &e)
	f.app.Proxmox.OrphanGuestExposures(ctx, cluster, 100, f.env, "The guest was deleted through WeManageIt")
	if s, d := stateOf(e.ID); s != "removed" || !strings.Contains(d, "deleted through WeManageIt") || count("remove", "del.example.com") != 1 || intentOf("service", strings.ToLower(f.env)+"/tcp/9200") != "" {
		t.Fatalf("deleted guest %s (%s)", s, d)
	}
	f.decode(f.call(admin, "POST", base, map[string]any{"mode": "private", "plugin": "example.proxy", "connection": "", "hostname": "gone.example.com", "port": 9000, "authProvider": "sso", "groups": []string{"ops"}}, 200), &e)
	goneID := e.ID
	setFail(false, true, false)
	setPVE(func() { gone = true })
	f.call(admin, "POST", "/api/proxmox/"+cluster+"/discover", nil, 200)
	f.app.Proxmox.ExposeOrphans(ctx)
	db.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM alerts WHERE key=$1 AND resolved_at IS NULL)`, "proxmox-expose:"+goneID).Scan(&open)
	if s, d := stateOf(goneID); s != "orphaned" || !strings.Contains(d, "deleted") || !open {
		t.Fatalf("deleted guest's exposure %s (%s), alert %v", s, d, open)
	}
	setFail(false, false, false)
	f.app.Proxmox.ExposeOrphans(ctx)
	if s, _ := stateOf(goneID); s != "removed" {
		t.Fatalf("orphan not removed: %s", s)
	}
}
