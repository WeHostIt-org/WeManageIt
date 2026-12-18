package server

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"wemanageit/internal/terminal"
)

// TestProxmoxGuestManagement edits a guest's configuration against
// Proxmox's digest, deletes a guest with its checks and a second
// administrator, lists tasks and snapshots, sets start order and
// dependencies, plans a node reboot, lists a decommission checklist and
// orphans, and opens a console through the host agent when Proxmox's own
// refuses, all against a simulated Proxmox VE.
func TestProxmoxGuestManagement(t *testing.T) {
	incidentFixtureFor = 12 * time.Minute
	t.Cleanup(func() { incidentFixtureFor = 4 * time.Minute })
	f := newIncidentFixture(t)
	admin := f.admin
	f.app.Jobs.PollInterval = 50 * time.Millisecond
	workerCtx, stopWorker := context.WithCancel(context.Background())
	workerDone := make(chan error, 1)
	go func() { workerDone <- f.app.Jobs.Run(workerCtx) }()
	t.Cleanup(func() { stopWorker(); <-workerDone })
	f.app.Proxmox.Poll = 20 * time.Millisecond

	var mu sync.Mutex
	calls := []string{}
	tasks := 0
	data := func(w http.ResponseWriter, v any) { fmt.Fprintf(w, `{"data":%s}`, v) }
	pve, _ := fakeProxmox(t, "wemanageit@pve!ops=pve-secret", func(w http.ResponseWriter, r *http.Request) bool {
		p := strings.TrimPrefix(r.URL.Path, "/api2/json")
		mu.Lock()
		defer mu.Unlock()
		if r.Method != "GET" {
			r.ParseForm()
			calls = append(calls, r.Method+" "+p+" "+r.Form.Encode())
		}
		switch {
		case r.Method == "GET" && p == "/nodes/pve1/qemu/100/config":
			data(w, `{"name":"web","digest":"d1","cores":2,"memory":2048,"cipassword":"hunter2","protection":0,"scsi0":"local-lvm:vm-100-disk-0,size=32G","onboot":1,"startup":"order=2"}`)
		case r.Method == "GET" && p == "/nodes/pve2/lxc/101/config":
			data(w, `{"hostname":"db","digest":"d2","rootfs":"local-lvm:subvol-101-disk-0,size=8G"}`)
		case r.Method == "PUT" && strings.HasSuffix(p, "/config"):
			data(w, `null`)
		case strings.HasSuffix(p, "/status/current") && strings.Contains(p, "/100/"):
			data(w, `{"status":"running","agent":0}`)
		case strings.HasSuffix(p, "/status/current"):
			data(w, `{"status":"stopped"}`)
		case r.Method == "DELETE" && strings.HasPrefix(p, "/nodes/pve2/lxc/101"):
			tasks++
			data(w, fmt.Sprintf(`"UPID:pve2:0000%04X:00000001:00000001:vzdestroy:101:root@pam:"`, tasks))
		case strings.HasSuffix(p, "/snapshot"):
			data(w, `[{"name":"before-update","snaptime":1700000000,"description":"WeManageIt"},{"name":"current","parent":"before-update"}]`)
		case p == "/nodes/pve1/tasks" || p == "/cluster/tasks":
			data(w, `[{"upid":"UPID:pve1:00001234:00000001:00000001:qmstart:100:root@pam:","node":"pve1","type":"qmstart","id":"100","user":"root@pam","status":"OK","starttime":1700000000,"endtime":1700000005},
 {"upid":"not a upid; rm -rf /","node":"pve1","type":"x"}]`)
		case strings.HasSuffix(p, "/termproxy"):
			http.Error(w, `{"data":null}`, 403)
		case strings.Contains(p, "/tasks/") && strings.HasSuffix(p, "/status"):
			data(w, `{"status":"stopped","exitstatus":"OK"}`)
		case strings.Contains(p, "/tasks/") && strings.HasSuffix(p, "/log"):
			data(w, `[{"n":1,"t":"TASK OK"}]`)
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

	// The configuration hides secrets and refuses unknown settings.
	cfg := string(f.call(admin, "GET", base+"/guests/100/config", nil, 200))
	if strings.Contains(cfg, "hunter2") || !strings.Contains(cfg, `"digest":"d1"`) {
		t.Fatalf("config %s", cfg)
	}
	f.call(admin, "PUT", base+"/guests/100/config", map[string]any{"digest": "d1", "set": map[string]string{"hookscript": "local:snippets/x.sh"}}, 400)
	var job struct{ ID string }
	f.decode(f.call(admin, "PUT", base+"/guests/100/config", map[string]any{"digest": "d1", "set": map[string]string{"cores": "4"}}, 202), &job)
	if j := waitJob(t, f.call, admin, job.ID); j.State != "succeeded" {
		t.Fatalf("config %+v", j)
	}
	// A digest Proxmox no longer has changes nothing.
	f.call(admin, "PUT", base+"/guests/100/config", map[string]any{"digest": "old", "set": map[string]string{"cores": "8"}}, 409)
	mu.Lock()
	joined := strings.Join(calls, "\n")
	mu.Unlock()
	if !strings.Contains(joined, "PUT /nodes/pve1/qemu/100/config cores=4&digest=d1") || strings.Contains(joined, "cores=8") {
		t.Fatalf("config calls:\n%s", joined)
	}

	// Tasks: Proxmox's answer is read with care.
	var list []struct{ UPID string }
	f.decode(f.call(admin, "GET", base+"/tasks?node=pve1", nil, 200), &list)
	if len(list) != 1 || !strings.HasPrefix(list[0].UPID, "UPID:pve1:") {
		t.Fatalf("tasks %+v", list)
	}
	f.call(admin, "GET", base+"/tasks?node=nope", nil, 400)

	// Snapshots across the cluster, and a clean-up preview.
	snaps := string(f.call(admin, "GET", base+"/snapshots", nil, 200))
	if !strings.Contains(snaps, "before-update") || strings.Contains(snaps, `"name":"current"`) {
		t.Fatalf("snapshots %s", snaps)
	}
	f.call(admin, "POST", base+"/snapshots/cleanup", map[string]any{"dryRun": true}, 200)
	f.call(admin, "POST", base+"/snapshots/cleanup", map[string]any{"confirm": "wrong"}, 400)

	// Start order: a dependency cycle is refused; Proxmox gets the order.
	f.call(admin, "PUT", base+"/guests/101/start-order", map[string]any{"onBoot": true, "order": 1, "dependsOn": []map[string]any{{"dependsOn": 100}}}, 202)
	f.call(admin, "PUT", base+"/guests/100/start-order", map[string]any{"onBoot": true, "order": 2, "dependsOn": []map[string]any{{"dependsOn": 101}}}, 409)
	f.call(admin, "PUT", base+"/guests/100/start-order", map[string]any{"dependsOn": []map[string]any{{"dependsOn": 4242}}}, 400)
	var order struct {
		Guests []struct {
			VMID      int
			DependsOn []struct{ DependsOn int }
		}
	}
	f.decode(f.call(admin, "GET", base+"/start-order", nil, 200), &order)
	if len(order.Guests) != 2 || order.Guests[0].VMID != 100 || order.Guests[1].VMID != 101 || len(order.Guests[1].DependsOn) != 1 {
		t.Fatalf("start order %+v", order)
	}
	// A planned reboot of pve1 shuts its running guest down, and is planned
	// only until confirmed.
	var plan struct {
		Shutdown []struct{ VMID int }
		Checks   []string
	}
	f.decode(f.call(admin, "POST", base+"/nodes/pve1/reboot", map[string]any{"dryRun": true}, 200), &plan)
	if len(plan.Shutdown) != 1 || plan.Shutdown[0].VMID != 100 {
		t.Fatalf("reboot plan %+v", plan)
	}
	f.call(admin, "POST", base+"/nodes/pve1/reboot", map[string]any{"confirm": "pve2"}, 400)

	// Decommission lists what refers to the guest; orphans what refers to
	// guests that are gone.
	var check struct {
		Items []struct {
			Key, Source string
			Removable   bool
		}
	}
	f.decode(f.call(admin, "GET", base+"/guests/101/decommission", nil, 200), &check)
	if len(check.Items) != 1 || check.Items[0].Source != "Start order" || !check.Items[0].Removable {
		t.Fatalf("checklist %+v", check)
	}
	f.app.Proxmox.DB.Exec(f.ctx, `INSERT INTO proxmox_dependencies(integration_id,vmid,depends_on) VALUES($1,555,100)`, cluster)
	var orphans struct {
		Items []struct{ Key string }
	}
	f.decode(f.call(admin, "GET", base+"/orphans", nil, 200), &orphans)
	if len(orphans.Items) != 1 {
		t.Fatalf("orphans %+v", orphans)
	}
	f.call(admin, "POST", base+"/orphans/cleanup", map[string]any{"remove": []string{orphans.Items[0].Key}, "confirm": "nope"}, 400)
	f.call(admin, "POST", base+"/orphans/cleanup", map[string]any{"remove": []string{orphans.Items[0].Key}, "confirm": "lab"}, 200)
	f.decode(f.call(admin, "GET", base+"/orphans", nil, 200), &orphans)
	if len(orphans.Items) != 0 {
		t.Fatalf("orphans after cleanup %+v", orphans)
	}

	// Deleting: a running guest is refused; a second administrator decides,
	// never the requester; once off, the guest is deleted with its records.
	f.call(admin, "DELETE", base+"/guests/100", map[string]any{"confirm": "web"}, 409)
	f.call(admin, "DELETE", base+"/guests/101", map[string]any{"confirm": "wrong"}, 400)
	var settings struct{ Version int }
	f.decode(f.call(admin, "GET", "/api/proxmox-guests/settings", nil, 200), &settings)
	f.call(admin, "PUT", "/api/proxmox-guests/settings", map[string]any{"deleteApprover": true, "keepUpdateDays": 7, "oldDays": 30, "cleanupHour": 3, "consoleFallback": true, "version": settings.Version}, 200)
	var waiting struct{ Operation, Status string }
	f.decode(f.call(admin, "DELETE", base+"/guests/101", map[string]any{"confirm": "db"}, 202), &waiting)
	if waiting.Status != "approval" {
		t.Fatalf("delete %+v", waiting)
	}
	f.call(admin, "POST", base+"/operations/"+waiting.Operation+"/decision", map[string]any{"approve": true}, 403)
	f.call(f.operator, "POST", base+"/operations/"+waiting.Operation+"/decision", map[string]any{"approve": true}, 403)
	f.app.Proxmox.DB.Exec(f.ctx, `UPDATE proxmox_operations SET status='rejected' WHERE id::text=$1`, waiting.Operation)
	f.decode(f.call(admin, "GET", "/api/proxmox-guests/settings", nil, 200), &settings)
	f.call(admin, "PUT", "/api/proxmox-guests/settings", map[string]any{"deleteApprover": false, "keepUpdateDays": 7, "oldDays": 30, "cleanupHour": 3, "consoleFallback": true, "version": settings.Version}, 200)
	f.app.Proxmox.DB.Exec(f.ctx, `INSERT INTO proxmox_breakglass(id,integration_id,vmid,guest,secret,created_at) VALUES(gen_random_uuid(),$1,101,'db','sealed',now())`, cluster)
	f.decode(f.call(admin, "POST", base+"/guests/101/decommission", map[string]any{"confirm": "db", "remove": []string{check.Items[0].Key}}, 202), &job)
	if j := waitJob(t, f.call, admin, job.ID); j.State != "succeeded" {
		t.Fatalf("decommission %+v", j)
	}
	var left int
	f.app.Proxmox.DB.QueryRow(f.ctx, `SELECT (SELECT count(*) FROM proxmox_dependencies WHERE integration_id::text=$1 AND vmid=101)+(SELECT count(*) FROM proxmox_breakglass WHERE integration_id::text=$1 AND vmid=101)`, cluster).Scan(&left)
	if left != 0 {
		t.Fatalf("%d records left after the decommission", left)
	}

	// The console falls back to the host agent when Proxmox refuses, and
	// opens as a terminal session.
	if _, err := f.app.Proxmox.DB.Exec(f.ctx, `INSERT INTO proxmox_provision_settings(id,node_servers,tenant_id) VALUES(gen_random_uuid(),'{"pve1":"6f1f0c1e-3c55-4a8e-9a4e-2f7f1d1c0a11"}',1)
 ON CONFLICT (tenant_id) DO UPDATE SET node_servers=excluded.node_servers`); err != nil {
		t.Fatal(err)
	}
	var got []string
	f.app.Proxmox.HostTerminal = func(ctx context.Context, server string, command []string, cols, rows int) (terminal.Session, error) {
		got = append([]string{server}, command...)
		a, _ := net.Pipe()
		return pipeSession{a}, nil
	}
	var opened struct {
		Path     string
		Terminal struct{ ID, Via string }
	}
	f.decode(f.call(admin, "POST", base+"/guests/100/console", map[string]any{"cols": 80, "rows": 24}, 201), &opened)
	if opened.Path != "agent" || opened.Terminal.Via != "proxmox-agent" || strings.Join(got, " ") != "6f1f0c1e-3c55-4a8e-9a4e-2f7f1d1c0a11 qm terminal 100" {
		t.Fatalf("console %+v %v", opened, got)
	}
	f.call(admin, "POST", "/api/terminals/"+opened.Terminal.ID+"/execute", map[string]any{"command": "id"}, 409)
	f.call(admin, "DELETE", "/api/terminals/"+opened.Terminal.ID, nil, 200)
	// A guest that is not running has no console.
	f.call(admin, "POST", base+"/guests/101/console", map[string]any{}, 409)

	var audited int
	f.app.Proxmox.DB.QueryRow(f.ctx, `SELECT count(*) FROM audit WHERE action IN ('proxmox.console.open','proxmox.orphans.cleanup','proxmox.guest.startorder')`).Scan(&audited)
	if audited < 3 {
		t.Fatalf("audited %d", audited)
	}
}
