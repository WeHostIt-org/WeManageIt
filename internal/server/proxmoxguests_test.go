package server

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/cookiejar"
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
	partial := false
	// atDelete reads, when Proxmox is asked to delete guest 101, what its
	// exposure is then (stage 8 review L1: they go first).
	var atDelete func() string
	exposureAtDelete := ""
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
			if atDelete != nil {
				exposureAtDelete = atDelete()
			}
			tasks++
			data(w, fmt.Sprintf(`"UPID:pve2:0000%04X:00000001:00000001:vzdestroy:101:root@pam:"`, tasks))
		case strings.HasSuffix(p, "/snapshot"):
			data(w, `[{"name":"before-update","snaptime":1700000000,"description":"WeManageIt"},{"name":"current","parent":"before-update"}]`)
		case p == "/nodes/pve1/tasks" || p == "/cluster/tasks":
			data(w, `[{"upid":"UPID:pve1:00001234:00000001:00000001:qmstart:100:root@pam:","node":"pve1","type":"qmstart","id":"100","user":"root@pam","status":"OK","starttime":1700000000,"endtime":1700000005},
 {"upid":"not a upid; rm -rf /","node":"pve1","type":"x"}]`)
		case p == "/access/permissions" && partial:
			data(w, `{"/vms/100":{"VM.Audit":1}}`)
		case p == "/access/permissions":
			data(w, `{"/vms":{"VM.Audit":1,"VM.PowerMgmt":1}}`)
		case p == "/cluster/ha/resources":
			data(w, `[]`)
		case p == "/nodes/pve1/network":
			data(w, `[{"iface":"vmbr0","type":"bridge"},{"iface":"eno1","type":"eth"}]`)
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
	// A network card joins only a bridge the node has; a new disk imports
	// only from ISO or import content.
	f.call(admin, "PUT", base+"/guests/100/config", map[string]any{"digest": "d1", "set": map[string]string{"net1": "virtio=BC:24:11:00:00:09,bridge=vmbr9"}}, 400)
	f.call(admin, "PUT", base+"/guests/100/config", map[string]any{"digest": "d1", "set": map[string]string{"scsi1": "local-lvm:0,import-from=/etc/shadow"}}, 400)
	// Detaching a disk needs the Guest's live name.
	f.call(admin, "PUT", base+"/guests/100/config", map[string]any{"digest": "d1", "delete": []string{"scsi0"}, "confirm": "wrong"}, 400)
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
	// A clean-up removes only what a preview showed.
	f.call(admin, "POST", base+"/snapshots/cleanup", map[string]any{"confirm": "lab"}, 400)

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
		Blockers []string
	}
	f.decode(f.call(admin, "POST", base+"/nodes/pve1/reboot", map[string]any{"dryRun": true}, 200), &plan)
	if len(plan.Shutdown) != 1 || plan.Shutdown[0].VMID != 100 || len(plan.Blockers) != 0 {
		t.Fatalf("reboot plan %+v", plan)
	}
	f.call(admin, "POST", base+"/nodes/pve1/reboot", map[string]any{"confirm": "pve2"}, 400)
	// Another node in maintenance blocks it, whatever the reason.
	f.app.Proxmox.DB.Exec(f.ctx, `INSERT INTO proxmox_maintenance(integration_id,node,reason,started_at,until) VALUES($1,'pve2','test',now(),now()+interval '1 hour')`, cluster)
	f.decode(f.call(admin, "POST", base+"/nodes/pve1/reboot", map[string]any{"dryRun": true}, 200), &plan)
	if len(plan.Blockers) != 1 || !strings.Contains(plan.Blockers[0], "pve2 is in maintenance") {
		t.Fatalf("reboot blockers %+v", plan)
	}
	f.call(admin, "POST", base+"/nodes/pve1/reboot", map[string]any{"confirm": "pve1", "reason": "a long enough reason"}, 409)
	f.app.Proxmox.DB.Exec(f.ctx, `DELETE FROM proxmox_maintenance WHERE integration_id::text=$1`, cluster)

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
	// A record younger than a day is not an orphan yet.
	f.app.Proxmox.DB.Exec(f.ctx, `INSERT INTO proxmox_dependencies(integration_id,vmid,depends_on,created_at) VALUES($1,555,100,now()-interval '2 days'),($1,556,100,now())`, cluster)
	var orphans struct {
		Items []struct{ Key string }
	}
	f.decode(f.call(admin, "GET", base+"/orphans", nil, 200), &orphans)
	if len(orphans.Items) != 1 {
		t.Fatalf("orphans %+v", orphans)
	}
	f.call(admin, "POST", base+"/orphans/cleanup", map[string]any{"remove": []string{orphans.Items[0].Key}, "confirm": "nope"}, 400)
	// A token that sees only some guests cannot clean up.
	mu.Lock()
	partial = true
	mu.Unlock()
	f.call(admin, "POST", base+"/orphans/cleanup", map[string]any{"remove": []string{orphans.Items[0].Key}, "confirm": "lab"}, 409)
	mu.Lock()
	partial = false
	mu.Unlock()
	f.call(admin, "POST", base+"/orphans/cleanup", map[string]any{"remove": []string{orphans.Items[0].Key}, "confirm": "lab"}, 200)
	f.decode(f.call(admin, "GET", base+"/orphans", nil, 200), &orphans)
	if len(orphans.Items) != 0 {
		t.Fatalf("orphans after cleanup %+v", orphans)
	}
	// Break-glass passwords need their own confirmation.
	f.app.Proxmox.DB.Exec(f.ctx, `INSERT INTO proxmox_breakglass(id,integration_id,vmid,guest,secret,created_at) VALUES(gen_random_uuid(),$1,557,'gone','sealed',now()-interval '2 days')`, cluster)
	f.decode(f.call(admin, "GET", base+"/orphans", nil, 200), &orphans)
	if len(orphans.Items) != 1 {
		t.Fatalf("break-glass orphan %+v", orphans)
	}
	f.call(admin, "POST", base+"/orphans/cleanup", map[string]any{"remove": []string{orphans.Items[0].Key}, "confirm": "lab"}, 400)
	f.call(admin, "POST", base+"/orphans/cleanup", map[string]any{"remove": []string{orphans.Items[0].Key}, "confirm": "lab", "breakGlass": true}, 200)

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
	// A second administrator; a request older than 72 hours has expired.
	second := f.secondAdmin()
	f.app.Proxmox.DB.Exec(f.ctx, `UPDATE proxmox_operations SET created_at=now()-interval '73 hours' WHERE id::text=$1`, waiting.Operation)
	f.call(second, "POST", base+"/operations/"+waiting.Operation+"/decision", map[string]any{"approve": true}, 409)
	var status string
	f.app.Proxmox.DB.QueryRow(f.ctx, `SELECT status FROM proxmox_operations WHERE id::text=$1`, waiting.Operation).Scan(&status)
	if status != "expired" {
		t.Fatalf("expired request is %s", status)
	}
	// Turning the second administrator off is itself approved by another.
	f.decode(f.call(admin, "GET", "/api/proxmox-guests/settings", nil, 200), &settings)
	f.call(admin, "PUT", "/api/proxmox-guests/settings", map[string]any{"deleteApprover": false, "keepUpdateDays": 7, "oldDays": 30, "cleanupHour": 3, "consoleFallback": true, "proxmoxConsole": true, "version": settings.Version}, 200)
	var pending struct {
		DeleteApprover bool
		ApproverOffBy  string
	}
	f.decode(f.call(admin, "GET", "/api/proxmox-guests/settings", nil, 200), &pending)
	if !pending.DeleteApprover || pending.ApproverOffBy != "inc-admin" {
		t.Fatalf("approver off %+v", pending)
	}
	f.call(admin, "POST", "/api/proxmox-guests/settings/approver-off", map[string]any{"approve": true}, 403)
	f.call(second, "POST", "/api/proxmox-guests/settings/approver-off", map[string]any{"approve": true}, 200)
	f.decode(f.call(admin, "GET", "/api/proxmox-guests/settings", nil, 200), &pending)
	if pending.DeleteApprover {
		t.Fatal("approver still on")
	}
	f.app.Proxmox.DB.Exec(f.ctx, `INSERT INTO proxmox_breakglass(id,integration_id,vmid,guest,secret,created_at) VALUES(gen_random_uuid(),$1,101,'db','sealed',now())`, cluster)
	exposureID := ""
	if err := f.app.Proxmox.DB.QueryRow(f.ctx, `INSERT INTO proxmox_exposures(id,integration_id,vmid,guest,mode,state,intent,created_by) VALUES(gen_random_uuid(),$1,101,'db','internal','done','waiting','inc-admin') RETURNING id::text`, cluster).Scan(&exposureID); err != nil {
		t.Fatal(err)
	}
	atDelete = func() string {
		var s string
		f.app.Proxmox.DB.QueryRow(context.Background(), `SELECT state FROM proxmox_exposures WHERE id::text=$1`, exposureID).Scan(&s)
		return s
	}
	f.decode(f.call(admin, "POST", base+"/guests/101/decommission", map[string]any{"confirm": "db", "remove": []string{check.Items[0].Key}}, 202), &job)
	if j := waitJob(t, f.call, admin, job.ID); j.State != "succeeded" {
		t.Fatalf("decommission %+v", j)
	}
	var left int
	f.app.Proxmox.DB.QueryRow(f.ctx, `SELECT (SELECT count(*) FROM proxmox_dependencies WHERE integration_id::text=$1 AND vmid=101)+(SELECT count(*) FROM proxmox_breakglass WHERE integration_id::text=$1 AND vmid=101)`, cluster).Scan(&left)
	if left != 0 {
		t.Fatalf("%d records left after the decommission", left)
	}
	mu.Lock()
	if exposureAtDelete != "removed" {
		t.Fatalf("the guest was deleted while its exposure was %q", exposureAtDelete)
	}
	mu.Unlock()
	mu.Lock()
	joined = strings.Join(calls, "\n")
	mu.Unlock()
	if !strings.Contains(joined, "destroy-unreferenced-disks=0") {
		t.Fatalf("unreferenced disks were not kept:\n%s", joined)
	}

	// The console falls back to the host agent when Proxmox refuses, and
	// opens as a terminal session.
	if _, err := f.app.Proxmox.DB.Exec(f.ctx, `INSERT INTO proxmox_provision_settings(id,node_servers,tenant_id) VALUES(gen_random_uuid(),jsonb_build_object('pve1',$1::text),1)
 ON CONFLICT (tenant_id) DO UPDATE SET node_servers=excluded.node_servers`, f.env); err != nil {
		t.Fatal(err)
	}
	// The node's agent proves it runs on pve1 before any root command.
	f.app.Proxmox.HostRun = func(ctx context.Context, server, script string, timeout int) (int, string, error) {
		if strings.HasPrefix(script, "hostname -s") {
			return 0, "pve1\n0123456789abcdef0123456789abcdef\n", nil
		}
		return 1, "", errors.New("unexpected script")
	}
	var got []string
	f.app.Proxmox.HostTerminal = func(ctx context.Context, server string, command []string, cols, rows int) (terminal.Session, error) {
		got = append([]string{server}, command...)
		a, _ := net.Pipe()
		return pipeSession{a}, nil
	}
	var opened struct {
		Path     string
		Terminal struct {
			ID, Via  string
			Recorded bool
		}
	}
	// The node Server's terminal rules hold: with Server terminals off,
	// the host agent opens nothing.
	f.app.Proxmox.DB.Exec(f.ctx, `UPDATE terminal_settings SET server_enabled=false`)
	f.call(admin, "POST", base+"/guests/100/console", map[string]any{"cols": 80, "rows": 24}, 403)
	if len(got) != 0 {
		t.Fatalf("the agent opened %v", got)
	}
	f.app.Proxmox.DB.Exec(f.ctx, `UPDATE terminal_settings SET server_enabled=true`)
	f.decode(f.call(admin, "POST", base+"/guests/100/console", map[string]any{"cols": 80, "rows": 24}, 201), &opened)
	if opened.Path != "agent" || opened.Terminal.Via != "proxmox-agent" || strings.Join(got, " ") != f.env+" qm terminal 100" {
		t.Fatalf("console %+v %v", opened, got)
	}
	f.call(admin, "POST", "/api/terminals/"+opened.Terminal.ID+"/execute", map[string]any{"command": "id"}, 409)
	f.call(admin, "DELETE", "/api/terminals/"+opened.Terminal.ID, nil, 200)
	// Remote Access holds as for a Server terminal: recording that covers
	// every terminal records the console, and when recording is required
	// and cannot happen, the console is refused.
	recording := map[string]any{"mode": "on", "allTerminals": true, "recordInput": false, "retentionDays": 30, "maxSizeMb": 16, "maxHours": 4, "storageGb": 5}
	f.call(admin, "PUT", "/api/remote/recording-settings", recording, 200)
	f.decode(f.call(admin, "POST", base+"/guests/100/console", map[string]any{"cols": 80, "rows": 24}, 201), &opened)
	if !opened.Terminal.Recorded {
		t.Fatalf("the console was not recorded: %+v", opened)
	}
	f.call(admin, "DELETE", "/api/terminals/"+opened.Terminal.ID, nil, 200)
	recording["mode"], recording["storageGb"] = "required", 1
	f.call(admin, "PUT", "/api/remote/recording-settings", recording, 200)
	for _, q := range []string{`INSERT INTO remote_sessions(id,terminal_id,tenant_id) VALUES('00000000-0000-4000-8000-0000000000f2','x',1)`,
		`INSERT INTO remote_recordings(session_id,state,bytes,ended_at,tenant_id) VALUES('00000000-0000-4000-8000-0000000000f2','complete',2147483648,now(),1)`} {
		if _, err := f.app.Proxmox.DB.Exec(f.ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	if body := f.call(admin, "POST", base+"/guests/100/console", map[string]any{"path": "agent", "cols": 80, "rows": 24}, 403); !bytes.Contains(body, []byte("must be recorded")) {
		t.Fatalf("refusal %s", body)
	}
	f.app.Proxmox.DB.Exec(f.ctx, `DELETE FROM remote_sessions WHERE id='00000000-0000-4000-8000-0000000000f2'`)
	recording["mode"] = "off"
	f.call(admin, "PUT", "/api/remote/recording-settings", recording, 200) // A guest that is not running has no console.
	f.call(admin, "POST", base+"/guests/101/console", map[string]any{}, 409)

	var audited int
	f.app.Proxmox.DB.QueryRow(f.ctx, `SELECT count(*) FROM audit WHERE action IN ('proxmox.console.open','proxmox.orphans.cleanup','proxmox.guest.startorder')`).Scan(&audited)
	if audited < 3 {
		t.Fatalf("audited %d", audited)
	}
}

// secondAdmin signs in another administrator.
func (f *incidentFixture) secondAdmin() *http.Client {
	f.call(f.admin, "POST", "/api/users", map[string]string{"username": "inc-second", "password": "inc-second-password", "role": "admin"}, 201)
	jar, _ := cookiejar.New(nil)
	c := &http.Client{Jar: jar}
	f.call(c, "POST", "/api/auth/login", map[string]string{"username": "inc-second", "password": "inc-second-password"}, 200)
	return c
}
