package server

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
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
	pve, _ := fakeProxmox(t, "wemanageit@pve!ops=pve-secret", func(http.ResponseWriter, *http.Request) bool { return false })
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
			return json.RawMessage(`{"tunnel":{"state":"picked-up"}}`), nil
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

	var e proxmox.Exposure
	f.decode(f.call(admin, "POST", base, private, 200), &e)
	if e.State != "done" || e.ResourceID != "res-1" || e.Tunnel != "pending" || len(e.Detail) > 510 || e.Intent != "waiting" {
		t.Fatalf("exposure %+v", e)
	}
	mu.Lock()
	last := calls[len(calls)-1]
	mu.Unlock()
	if last["which"] != "apply" || last["args"].(map[string]any)["authProvider"] != "sso" {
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
	db.Exec(ctx, `UPDATE inventory_assets SET merged_into='7b1f0c1e-3c55-4a8e-9a4e-2f7f1d1c0a11' WHERE key='proxmox-guest:'||$1||'/100'`, cluster)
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
}
