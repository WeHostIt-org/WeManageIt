package server

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"
)

// livePVE is a stateful fake of a Proxmox VE 9 cluster for operations:
// guests whose status and node change, snapshots, HA, quorum, node health,
// the token's privileges, and tasks that finish (or fail) when polled.
type livePVE struct {
	mu        sync.Mutex
	quorate   bool
	pve2      string // pve2's status
	zfsUsed   int64
	guests    map[int]*fakeGuest
	snapshots map[int][]map[string]any
	failNext  string // a task kind that fails once
	tasks     map[string]string
	actions   []string
}

type fakeGuest struct {
	kind, node, name, status, qmp string
	template                      bool
}

func newLivePVE() *livePVE {
	return &livePVE{quorate: true, pve2: "online", zfsUsed: 100 << 30, tasks: map[string]string{},
		guests: map[int]*fakeGuest{
			100:  {kind: "qemu", node: "pve1", name: "web", status: "running", qmp: "running"},
			101:  {kind: "lxc", node: "pve2", name: "db", status: "stopped"},
			9000: {kind: "qemu", node: "pve1", name: "debian-template", status: "stopped", template: true},
		},
		snapshots: map[int][]map[string]any{100: {{"name": "wmi-update-20261030", "description": "Before guest update\n", "snaptime": 1793325600}}}}
}

func (p *livePVE) did(format string, args ...any) {
	p.actions = append(p.actions, fmt.Sprintf(format, args...))
}

// task starts a task whose status is OK, or an error when kind fails.
func (p *livePVE) task(node, kind string) string {
	upid := fmt.Sprintf("UPID:%s:%s:%d", node, kind, len(p.tasks))
	p.tasks[upid] = "OK"
	if p.failNext == kind {
		p.tasks[upid], p.failNext = "command failed: storage is locked", ""
	}
	return upid
}

func (p *livePVE) handle(w http.ResponseWriter, r *http.Request) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	r.ParseForm()
	data := func(v any) { json.NewEncoder(w).Encode(map[string]any{"data": v}) }
	path := strings.TrimPrefix(r.URL.Path, "/api2/json")
	parts := strings.Split(strings.Trim(path, "/"), "/")
	switch {
	case path == "/cluster/resources":
		res := []map[string]any{
			{"type": "node", "node": "pve1", "status": "online", "cpu": 0.12, "maxcpu": 16, "mem": 8 << 30, "maxmem": 64 << 30, "uptime": 86400},
			{"type": "node", "node": "pve2", "status": p.pve2, "cpu": 0.05, "maxcpu": 8, "mem": 2 << 30, "maxmem": 32 << 30, "uptime": 3600},
			{"type": "storage", "storage": "local-zfs", "node": "pve1", "plugintype": "zfspool", "content": "images,rootdir", "status": "available", "shared": 0, "disk": p.zfsUsed, "maxdisk": 1000 << 30},
			{"type": "storage", "storage": "local-zfs", "node": "pve2", "plugintype": "zfspool", "content": "images,rootdir", "status": "available", "shared": 0, "disk": 10 << 30, "maxdisk": 1000 << 30},
		}
		ids := []int{}
		for id := range p.guests {
			ids = append(ids, id)
		}
		sort.Ints(ids)
		for _, id := range ids {
			g := p.guests[id]
			res = append(res, map[string]any{"type": g.kind, "vmid": id, "name": g.name, "node": g.node, "status": g.status, "template": map[bool]int{true: 1}[g.template], "maxcpu": 2, "maxmem": 4 << 30})
		}
		data(res)
	case path == "/cluster/status":
		data([]map[string]any{{"type": "cluster", "name": "acme", "nodes": 2, "quorate": map[bool]int{true: 1}[p.quorate]},
			{"type": "node", "name": "pve1", "online": 1, "ip": "10.0.0.1"}, {"type": "node", "name": "pve2", "online": map[bool]int{true: 1}[p.pve2 == "online"], "ip": "10.0.0.2"}})
	case path == "/version":
		data(map[string]string{"version": "9.0.6", "release": "9.0"})
	case path == "/cluster/ha/status/current":
		data([]map[string]any{{"id": "quorum", "type": "quorum", "status": "OK"}, {"id": "master", "type": "master", "status": "pve1 (active, Sun Nov  1 10:00:00 2026)"},
			{"id": "service:vm:100", "type": "service", "sid": "vm:100", "state": "started", "node": "pve1"}})
	case path == "/nodes/pve1/status":
		data(map[string]any{"cpu": 0.2, "cpuinfo": map[string]any{"cpus": 16}, "memory": map[string]any{"used": 9 << 30, "total": 64 << 30},
			"rootfs": map[string]any{"used": 5 << 30, "total": 100 << 30}, "loadavg": []string{"0.52", "0.40", "0.31"}, "uptime": 86400,
			"pveversion": "pve-manager/9.0.6/49c767b70aeb6648", "current-kernel": map[string]any{"release": "6.14.8-2-pve"}})
	case path == "/access/permissions":
		// The token may do everything but roll back.
		data(map[string]map[string]int{"/": {"Sys.Audit": 1}, "/vms": {"VM.PowerMgmt": 1, "VM.Migrate": 1, "VM.Snapshot": 1, "VM.Audit": 1}, "/vms/100": {"VM.Snapshot.Rollback": 1}})
	case len(parts) == 4 && parts[0] == "nodes" && parts[2] == "tasks":
		return false
	case len(parts) == 5 && parts[0] == "nodes" && parts[2] == "tasks" && parts[4] == "status":
		exit, ok := p.tasks[parts[3]]
		if !ok {
			return false
		}
		data(map[string]string{"status": "stopped", "exitstatus": exit})
	case len(parts) == 5 && parts[0] == "nodes" && parts[2] == "tasks" && parts[4] == "log":
		data([]map[string]any{{"n": 1, "t": "task " + parts[3]}, {"n": 2, "t": "TASK " + p.tasks[parts[3]]}})
	case len(parts) >= 4 && parts[0] == "nodes" && (parts[2] == "qemu" || parts[2] == "lxc"):
		var id int
		fmt.Sscan(parts[3], &id)
		g, ok := p.guests[id]
		if !ok || g.node != parts[1] || g.kind != parts[2] {
			http.Error(w, `{"data":null}`, 500)
			return true
		}
		rest := strings.Join(parts[4:], "/")
		switch {
		case rest == "config":
			data(map[string]any{"name": g.name, "scsi0": "local-zfs:vm-" + parts[3] + "-disk-0,size=32G", "net0": "virtio=BC:24:11:AA:BB:CC,bridge=vmbr0"})
		case rest == "status/current":
			data(map[string]any{"status": g.status, "qmpstatus": g.qmp, "uptime": 7200, "ha": map[string]any{"managed": map[bool]int{true: 1}[id == 100], "state": map[bool]string{true: "started"}[id == 100]}})
		case strings.HasPrefix(rest, "status/") && r.Method == "POST":
			action := strings.TrimPrefix(rest, "status/")
			p.did("%s %d", action, id)
			switch action {
			case "start", "resume", "reboot", "reset":
				g.status, g.qmp = "running", "running"
			case "stop", "shutdown":
				g.status, g.qmp = "stopped", ""
			case "suspend":
				g.qmp = "paused"
			}
			data(p.task(g.node, "qm"+action))
		case rest == "migrate" && r.Method == "GET":
			data(map[string]any{"running": g.status == "running", "allowed_nodes": []string{"pve2"}, "not_allowed_nodes": map[string]any{},
				"local_disks": []map[string]any{{"volid": "local-zfs:vm-100-disk-0", "size": 32 << 30}}, "local_resources": []string{}})
		case rest == "migrate" && r.Method == "POST":
			p.did("migrate %d to %s online=%s local=%s restart=%s", id, r.PostForm.Get("target"), r.PostForm.Get("online"), r.PostForm.Get("with-local-disks"), r.PostForm.Get("restart"))
			upid := p.task(g.node, "migrate")
			if p.tasks[upid] == "OK" {
				g.node = r.PostForm.Get("target")
			}
			data(upid)
		case rest == "snapshot" && r.Method == "GET":
			list := append([]map[string]any{}, p.snapshots[id]...)
			parent := ""
			if len(list) > 0 {
				parent = list[len(list)-1]["name"].(string)
			}
			data(append(list, map[string]any{"name": "current", "description": "You are here!", "parent": parent}))
		case rest == "snapshot" && r.Method == "POST":
			p.did("snapshot %d %s vmstate=%s", id, r.PostForm.Get("snapname"), r.PostForm.Get("vmstate"))
			upid := p.task(g.node, "qmsnapshot")
			if p.tasks[upid] == "OK" {
				p.snapshots[id] = append(p.snapshots[id], map[string]any{"name": r.PostForm.Get("snapname"), "description": r.PostForm.Get("description"),
					"snaptime": 1793400000, "vmstate": map[bool]int{true: 1}[r.PostForm.Get("vmstate") == "1"]})
			}
			data(upid)
		case strings.HasSuffix(rest, "/rollback") && r.Method == "POST":
			p.did("rollback %d %s start=%s", id, parts[5], r.PostForm.Get("start"))
			data(p.task(g.node, "qmrollback"))
		case strings.HasPrefix(rest, "snapshot/") && r.Method == "DELETE":
			p.did("delsnapshot %d %s", id, parts[5])
			kept := []map[string]any{}
			for _, s := range p.snapshots[id] {
				if s["name"] != parts[5] {
					kept = append(kept, s)
				}
			}
			p.snapshots[id] = kept
			data(p.task(g.node, "qmdelsnapshot"))
		case rest == "agent/network-get-interfaces":
			data(map[string]any{"result": []map[string]any{{"name": "lo", "ip-addresses": []map[string]any{{"ip-address": "127.0.0.1"}}},
				{"name": "eth0", "ip-addresses": []map[string]any{{"ip-address": "10.0.10.21"}, {"ip-address": "fe80::1"}, {"ip-address": "fd00::21"}}}}})
		default:
			return false
		}
	default:
		return false
	}
	return true
}

func (p *livePVE) recorded() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]string{}, p.actions...)
}

// openProxmoxAlerts lists the open Proxmox alerts as key=level.
func openProxmoxAlerts(t *testing.T, f *backupFixture) map[string]string {
	t.Helper()
	rows, err := f.db.Query(f.ctx, `SELECT key,level FROM alerts WHERE resolved_at IS NULL AND type='proxmox_health'`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	out := map[string]string{}
	for rows.Next() {
		var k, l string
		rows.Scan(&k, &l)
		out[k] = l
	}
	return out
}

func certFingerprint(raw []byte) string {
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

func addLiveCluster(t *testing.T, f *backupFixture) (string, *livePVE, func(bool) error) {
	t.Helper()
	pve := newLivePVE()
	srv, _ := fakeProxmox(t, "wemanageit@pve!ops=secret", pve.handle)
	id := idFrom(f.call("POST", "/api/proxmox", map[string]any{"name": "acme", "url": srv.URL, "tokenId": "wemanageit@pve!ops", "tokenSecret": "secret",
		"fingerprint": certFingerprint(srv.Certificate().Raw)}, 200))
	poll := func(full bool) error {
		_, err := f.app.Proxmox.PollCluster(context.Background(), id, full)
		return err
	}
	return id, pve, poll
}

// TestProxmoxPolling polls a cluster in the background's place: it keeps
// the cluster's health and the token's capabilities, raises alerts for a
// node down twice, lost quorum, nearly full storage and an unreachable
// cluster, and resolves them when they clear.
func TestProxmoxPolling(t *testing.T) {
	f := newBackupFixture(t)
	id, pve, poll := addLiveCluster(t, f)
	if err := poll(false); err != nil {
		t.Fatal(err)
	}
	var o struct {
		Status struct {
			Name, Version       string
			Standalone, Quorate bool
			Nodes               []struct {
				Name, Version, Kernel string
				Online                bool
				Load                  float64
				MaxCPU                int
			}
			HA struct {
				Manager   string
				Resources []struct {
					SID, State string
					VMID       int
				}
			}
			Capabilities map[string]struct{ Allowed, Partial bool }
		}
		Error    string
		Failures int
		PolledAt *time.Time
		Busy     map[string]string
	}
	json.Unmarshal(f.call("GET", "/api/proxmox/"+id+"/status", nil, 200), &o)
	st := o.Status
	if st.Name != "acme" || st.Version != "9.0.6" || st.Standalone || !st.Quorate || len(st.Nodes) != 2 || o.PolledAt == nil {
		t.Fatalf("status %+v", o)
	}
	if n := st.Nodes[0]; n.Name != "pve1" || n.Version != "9.0.6" || n.Kernel != "6.14.8-2-pve" || n.Load != 0.52 || n.MaxCPU != 16 {
		t.Fatalf("node %+v", n)
	}
	if len(st.HA.Resources) != 1 || st.HA.Resources[0].VMID != 100 || st.HA.Resources[0].State != "started" || !strings.HasPrefix(st.HA.Manager, "pve1") {
		t.Fatalf("ha %+v", st.HA)
	}
	if c := st.Capabilities; !c["power"].Allowed || !c["migrate"].Allowed || c["rollback"].Allowed || !c["rollback"].Partial || c["backup"].Allowed {
		t.Fatalf("capabilities %+v", c)
	}
	var inv struct{ Guests []struct{ VMID int } }
	json.Unmarshal(f.call("GET", "/api/proxmox/"+id+"/inventory", nil, 200), &inv)
	if len(inv.Guests) != 3 {
		t.Fatalf("inventory %+v", inv)
	}
	if len(openProxmoxAlerts(t, f)) != 0 {
		t.Fatalf("alerts %v", openProxmoxAlerts(t, f))
	}

	// A node offline for one poll is not yet down; for two it is.
	pve.mu.Lock()
	pve.pve2, pve.quorate, pve.zfsUsed = "offline", false, 900<<30
	pve.mu.Unlock()
	poll(false)
	alerts := openProxmoxAlerts(t, f)
	prefix := "proxmox:" + id + ":"
	if alerts[prefix+"quorum"] != "critical" || alerts[prefix+"storage:pve1/local-zfs"] != "warning" || alerts[prefix+"node:pve2"] != "" {
		t.Fatalf("after one poll %v", alerts)
	}
	poll(false)
	if alerts = openProxmoxAlerts(t, f); alerts[prefix+"node:pve2"] != "critical" {
		t.Fatalf("after two polls %v", alerts)
	}
	pve.mu.Lock()
	pve.zfsUsed = 960 << 30
	pve.mu.Unlock()
	poll(false)
	if alerts = openProxmoxAlerts(t, f); alerts[prefix+"storage:pve1/local-zfs"] != "critical" {
		t.Fatalf("storage 96%% %v", alerts)
	}

	// Recovered: everything resolves.
	pve.mu.Lock()
	pve.pve2, pve.quorate, pve.zfsUsed = "online", true, 100<<30
	pve.mu.Unlock()
	poll(false)
	if alerts = openProxmoxAlerts(t, f); len(alerts) != 0 {
		t.Fatalf("after recovery %v", alerts)
	}

	// Three failed polls in a row make the cluster unreachable; a good
	// poll resolves it.
	var saved []struct{ Version int }
	json.Unmarshal(f.call("GET", "/api/proxmox", nil, 200), &saved)
	f.call("PUT", "/api/proxmox/"+id, map[string]any{"name": "acme", "url": "https://127.0.0.1:1", "tokenId": "wemanageit@pve!ops", "version": saved[0].Version}, 400)
	// A moved cluster needs its secret again (security review).
	f.call("PUT", "/api/proxmox/"+id, map[string]any{"name": "acme", "url": "https://127.0.0.1:1", "tokenId": "wemanageit@pve!ops", "tokenSecret": "secret", "version": saved[0].Version}, 200)
	for i := 0; i < 3; i++ {
		if poll(false) == nil {
			t.Fatal("polled an unreachable cluster")
		}
	}
	json.Unmarshal(f.call("GET", "/api/proxmox/"+id+"/status", nil, 200), &o)
	if o.Failures != 3 || o.Error == "" || openProxmoxAlerts(t, f)[prefix+"unreachable"] != "critical" {
		t.Fatalf("unreachable %+v %v", o, openProxmoxAlerts(t, f))
	}
	f.call("DELETE", "/api/proxmox/"+id, nil, 200)
}

// TestProxmoxGuestOperations changes guests' power states, migrates a
// running virtual machine live with its local disks, and takes, rolls
// back to and deletes snapshots, each as an execution that follows the
// Proxmox task; destructive operations need the guest's name, templates
// and impossible changes are refused, and a failed task fails the run.
func TestProxmoxGuestOperations(t *testing.T) {
	f := newBackupFixture(t)
	f.app.Proxmox.Poll = 20 * time.Millisecond
	id, pve, poll := addLiveCluster(t, f)
	if err := poll(true); err != nil {
		t.Fatal(err)
	}
	g := "/api/proxmox/" + id + "/guests/"
	run := func(method, path string, body any) (string, string) {
		t.Helper()
		return f.wait(f.call(method, path, body, 202))
	}

	// Refusals before anything is queued.
	f.call("POST", g+"100/power", map[string]any{"action": "hibernate"}, 400)
	f.call("POST", g+"100/power", map[string]any{"action": "stop"}, 400)
	f.call("POST", g+"100/power", map[string]any{"action": "stop", "confirm": "wrong"}, 400)
	f.call("POST", g+"101/power", map[string]any{"action": "reset", "confirm": "db"}, 400)
	f.call("POST", g+"9000/power", map[string]any{"action": "start"}, 400)
	f.call("POST", g+"404/power", map[string]any{"action": "start"}, 404)
	f.call("POST", g+"100/migrate", map[string]any{"target": "pve1"}, 400)
	f.call("POST", g+"100/migrate", map[string]any{"target": "pve9"}, 400)
	f.call("POST", g+"100/snapshots", map[string]any{"name": "1bad"}, 400)
	f.call("POST", g+"101/snapshots", map[string]any{"name": "ok", "ram": true}, 400)
	f.call("POST", g+"100/snapshots/missing/rollback", map[string]any{"confirm": "web"}, 404)

	// Guest detail: live status, IPs from the guest agent, snapshots.
	var d struct {
		Status, HAState, Current string
		IPs                      []string
		Snapshots                []struct {
			Name, Description string
			RAM               bool
		}
		Errors []string
	}
	json.Unmarshal(f.call("GET", g+"100", nil, 200), &d)
	if d.Status != "running" || d.HAState != "started" || strings.Join(d.IPs, ",") != "10.0.10.21,fd00::21" || len(d.Snapshots) != 1 ||
		d.Snapshots[0].Description != "Before guest update" || d.Current != "wmi-update-20261030" || len(d.Errors) != 0 {
		t.Fatalf("detail %+v", d)
	}

	// Power: start a stopped container, shut it down; starting a running
	// guest is a no-op that succeeds; shutting down a stopped one fails.
	if state, out := run("POST", g+"101/power", map[string]any{"action": "start"}); state != "succeeded" || !strings.Contains(out, "TASK OK") {
		t.Fatalf("start %s %s", state, out)
	}
	if state, out := run("POST", g+"100/power", map[string]any{"action": "start"}); state != "succeeded" || !strings.Contains(out, "already running") {
		t.Fatalf("start running %s %s", state, out)
	}
	if state, _ := run("POST", g+"101/power", map[string]any{"action": "stop", "confirm": "db"}); state != "succeeded" {
		t.Fatal(state)
	}
	if state, out := run("POST", g+"101/power", map[string]any{"action": "shutdown"}); state != "failed" || !strings.Contains(out, "nothing to shutdown") {
		t.Fatalf("shutdown stopped %s %s", state, out)
	}

	// Migrate: the check offers pve2 and names the local disk; the
	// running VM moves live with its disks and the inventory follows.
	var check struct {
		Running, HA bool
		Nodes       []struct {
			Name    string
			Allowed bool
		}
		LocalDisks []string
	}
	json.Unmarshal(f.call("GET", g+"100/migrate", nil, 200), &check)
	if !check.Running || !check.HA || len(check.Nodes) != 1 || check.Nodes[0].Name != "pve2" || !check.Nodes[0].Allowed || len(check.LocalDisks) != 1 {
		t.Fatalf("check %+v", check)
	}
	if state, out := run("POST", g+"100/migrate", map[string]any{"target": "pve2"}); state != "succeeded" || !strings.Contains(out, "while it runs") {
		t.Fatalf("migrate %s %s", state, out)
	}
	var inv struct {
		Guests []struct {
			VMID int
			Node string
		}
	}
	json.Unmarshal(f.call("GET", "/api/proxmox/"+id+"/inventory", nil, 200), &inv)
	if inv.Guests[0].VMID != 100 || inv.Guests[0].Node != "pve2" {
		t.Fatalf("inventory after migration %+v", inv)
	}

	// Snapshots: take one with RAM, roll back to it, delete it.
	if state, _ := run("POST", g+"100/snapshots", map[string]any{"name": "before-php84", "description": "Kyle: before PHP 8.4", "ram": true}); state != "succeeded" {
		t.Fatal(state)
	}
	f.call("POST", g+"100/snapshots/before-php84/rollback", map[string]any{}, 400)
	if state, _ := run("POST", g+"100/snapshots/before-php84/rollback", map[string]any{"confirm": "web", "start": true}); state != "succeeded" {
		t.Fatal(state)
	}
	if state, _ := run("DELETE", g+"100/snapshots/before-php84", map[string]any{"confirm": "web"}); state != "succeeded" {
		t.Fatal(state)
	}

	// A failed Proxmox task fails the run and keeps its log.
	pve.mu.Lock()
	pve.failNext = "qmsnapshot"
	pve.mu.Unlock()
	if state, out := run("POST", g+"100/snapshots", map[string]any{"name": "locked"}); state != "failed" || !strings.Contains(out, "storage is locked") {
		t.Fatalf("failed snapshot %s %s", state, out)
	}

	want := []string{"start 101", "stop 101", "migrate 100 to pve2 online=1 local=1 restart=", "snapshot 100 before-php84 vmstate=1",
		"rollback 100 before-php84 start=1", "delsnapshot 100 before-php84", "snapshot 100 locked vmstate="}
	if got := pve.recorded(); strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("actions\n got %q\nwant %q", got, want)
	}

	// The operations list records each, newest first, with who and how.
	var ops []struct {
		Action, Target, Status, RequestedBy, JobID string
		VMID                                       int
	}
	json.Unmarshal(f.call("GET", "/api/proxmox/"+id+"/operations?vmid=100", nil, 200), &ops)
	if len(ops) != 6 || ops[0].Action != "snapshot" || ops[0].Status != "failed" || ops[1].Action != "delsnapshot" || ops[5].Action != "start" || ops[0].JobID == "" || ops[0].RequestedBy == "" {
		t.Fatalf("operations %+v", ops)
	}
	audit := string(f.call("GET", "/api/audit", nil, 200))
	for _, a := range []string{"proxmox.guest.migrate", "proxmox.guest.rollback", "proxmox.guest.delsnapshot"} {
		if !strings.Contains(audit, a) {
			t.Fatalf("audit lacks %s", a)
		}
	}
}
