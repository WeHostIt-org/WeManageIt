package server

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"
)

// TestProxmoxInfrastructure lists and deletes storage content, adds a
// storage definition, stages and applies node network changes with the
// management path guarded, checks outbound NAT, and changes the firewall
// at the datacenter, node and guest levels with the lockout guard and the
// agent's dead-man switch, all against a simulated Proxmox VE.
func TestProxmoxInfrastructure(t *testing.T) {
	incidentFixtureFor = 10 * time.Minute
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
	// The firewall as Proxmox keeps it, per level.
	fwOptions := map[string]string{"/cluster/firewall": `"enable":0,"policy_in":"DROP","policy_out":"ACCEPT"`, "/nodes/pve1/firewall": `"enable":1`,
		"/nodes/pve2/firewall": `"enable":1`, "/nodes/pve1/qemu/100/firewall": `"enable":0`}
	fwRules := map[string][]string{"/cluster/firewall": {`{"pos":0,"type":"in","action":"SSH(ACCEPT)","macro":"SSH","enable":1}`}}
	// Proxmox's digest per file: each change must name the current one.
	fwDigest := map[string]int{}
	fwFile := func(base string) string {
		if strings.HasPrefix(base, "/cluster/firewall") {
			return "/cluster/firewall"
		}
		// A level's IP sets, aliases and rules live in its one file.
		if i := strings.Index(base, "/firewall/"); i >= 0 {
			return base[:i+len("/firewall")]
		}
		return base
	}
	digestOf := func(base string) string { return fmt.Sprintf("%040x", fwDigest[fwFile(base)]+1) }
	staleDigest := 0
	// The pending network change and the address pve2 is reached on.
	netDiff := "--- /etc/network/interfaces\n+++ /etc/network/interfaces.new\n@@ -9,2 +9,3 @@\n iface vmbr1 inet manual\n+\tcomments lab\n"
	pve2IP := "10.0.0.12"
	var probeListener net.Listener
	data := func(w http.ResponseWriter, v any) { fmt.Fprintf(w, `{"data":%s}`, v) }
	pve, _ := fakeProxmox(t, "wemanageit@pve!ops=pve-secret", func(w http.ResponseWriter, r *http.Request) bool {
		p := strings.TrimPrefix(r.URL.Path, "/api2/json")
		mu.Lock()
		defer mu.Unlock()
		if r.Method != "GET" {
			r.ParseForm()
			calls = append(calls, r.Method+" "+p+" "+r.Form.Encode())
		}
		fwBase := strings.TrimSuffix(strings.TrimSuffix(p, "/options"), "/rules")
		if strings.Contains(p, "/firewall") && r.Method != "GET" {
			if d := r.Form.Get("digest"); d != "" && d != digestOf(fwBase) {
				http.Error(w, `{"data":null}`, 400)
				staleDigest++
				return true
			}
			fwDigest[fwFile(fwBase)]++
			if probeListener != nil {
				probeListener.Close()
			}
		}
		switch {
		case p == "/cluster/status":
			data(w, `[{"type":"cluster","name":"lab","nodes":2,"quorate":1},{"type":"node","name":"pve1","online":1,"ip":"10.0.0.11"},{"type":"node","name":"pve2","online":1,"ip":"`+pve2IP+`"}]`)
		case p == "/nodes/pve1/storage":
			data(w, `[{"storage":"local","type":"dir","content":"iso,vztmpl,backup","active":1,"enabled":1,"used":1000,"avail":9000,"total":10000},{"storage":"bad name;","type":"dir"}]`)
		case p == "/nodes/pve1/storage/nfs-backups/content" && r.Method == "GET":
			data(w, `[{"volid":"nfs-backups:iso/debian.iso","content":"iso","format":"iso","size":600},{"volid":"nfs-backups:backup/vzdump-qemu-100.vma.zst","content":"backup","protected":1},
 {"volid":"nfs-backups:100/vm-100-disk-0.qcow2","content":"images","vmid":100}]`)
		case strings.HasPrefix(p, "/nodes/pve1/storage/nfs-backups/content/") && r.Method == "DELETE":
			data(w, `"UPID:pve1:00000001:00000001:00000001:imgdel:100:root@pam:"`)
		case p == "/storage" && r.Method == "GET":
			data(w, `[{"storage":"local","type":"dir","path":"/var/lib/vz","content":"iso"}]`)
		case p == "/storage" && r.Method == "POST":
			data(w, `null`)
		case p == "/nodes/pve1/network" && r.Method == "GET":
			// As the real API: the pending configuration as data, the diff in
			// the envelope's changes attribute.
			b, _ := json.Marshal(netDiff)
			fmt.Fprintf(w, `{"data":[{"iface":"vmbr0","type":"bridge","cidr":"10.0.0.11/24","bridge_ports":"eno1","active":1},{"iface":"eno1","type":"eth","active":1},
 {"iface":"vmbr1","type":"bridge","bridge_ports":"","active":1,"comments":"lab"}],"changes":%s}`, b)
		case strings.HasPrefix(p, "/nodes/pve1/network"):
			data(w, `null`)
		case strings.HasSuffix(p, "/qemu/100/firewall/aliases") && r.Method == "GET":
			data(w, `[{"name":"web","cidr":"10.0.0.20"}]`)
		case strings.HasSuffix(p, "/firewall/groups") && r.Method == "GET", strings.HasSuffix(p, "/firewall/ipset") && r.Method == "GET",
			strings.HasSuffix(p, "/firewall/aliases") && r.Method == "GET":
			data(w, `[]`)
		case r.Method != "GET" && (strings.Contains(p, "/firewall/rules/") || strings.Contains(p, "/firewall/aliases") || strings.Contains(p, "/firewall/ipset")):
			// Stage 8: rule edits, IP sets and aliases.
			data(w, `null`)
		case strings.HasSuffix(p, "/firewall/options") && r.Method == "GET":
			data(w, "{"+fwOptions[fwBase]+`,"digest":"`+digestOf(fwBase)+`"}`)
		case strings.HasSuffix(p, "/firewall/options") && r.Method == "PUT":
			fwOptions[fwBase] = fmt.Sprintf(`"enable":%s,"policy_in":"DROP"`, r.Form.Get("enable"))
			data(w, `null`)
		case strings.HasSuffix(p, "/firewall/rules") && r.Method == "GET":
			data(w, "["+strings.Join(fwRules[fwBase], ",")+"]")
		case strings.HasSuffix(p, "/firewall/rules") && r.Method == "POST":
			fwRules[fwBase] = append(fwRules[fwBase], fmt.Sprintf(`{"pos":%d,"type":%q,"action":%q,"proto":%q,"dport":%q,"enable":1}`, len(fwRules[fwBase]),
				r.Form.Get("type"), r.Form.Get("action"), r.Form.Get("proto"), r.Form.Get("dport")))
			data(w, `null`)
		case p == "/version":
			data(w, `{"version":"8.3.0"}`)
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
	joined := func() string { mu.Lock(); defer mu.Unlock(); return strings.Join(calls, "\n") }

	// Storage: a name Proxmox should not send is dropped; guest disks and
	// protected backups stay; a file needs its name typed.
	st := string(f.call(admin, "GET", base+"/nodes/pve1/storage", nil, 200))
	if !strings.Contains(st, `"storage":"local"`) || strings.Contains(st, "bad name") {
		t.Fatalf("storage %s", st)
	}
	f.call(admin, "GET", base+"/nodes/nope/storage", nil, 404)
	content := string(f.call(admin, "GET", base+"/nodes/pve1/storage/nfs-backups/content", nil, 200))
	if !strings.Contains(content, "debian.iso") || !strings.Contains(content, `"vmid":100,"removable":false`) {
		t.Fatalf("content %s", content)
	}
	f.call(admin, "DELETE", base+"/nodes/pve1/storage/nfs-backups/content", map[string]any{"volid": "nfs-backups:iso/debian.iso", "confirm": "wrong"}, 400)
	f.call(admin, "DELETE", base+"/nodes/pve1/storage/nfs-backups/content", map[string]any{"volid": "nfs-backups:100/vm-100-disk-0.qcow2", "confirm": "vm-100-disk-0.qcow2"}, 409)
	f.call(admin, "DELETE", base+"/nodes/pve1/storage/nfs-backups/content", map[string]any{"volid": "nfs-backups:backup/vzdump-qemu-100.vma.zst", "confirm": "vzdump-qemu-100.vma.zst"}, 409)
	f.call(admin, "DELETE", base+"/nodes/pve1/storage/nfs-backups/content", map[string]any{"volid": "nfs-backups:iso/debian.iso", "confirm": "debian.iso"}, 200)
	// A download needs https and a checksum, and never a local address.
	f.call(admin, "POST", base+"/nodes/pve1/storage/nfs-backups/download", map[string]any{"url": "http://example.com/a.iso", "content": "iso", "checksum": strings.Repeat("a", 64)}, 400)
	f.call(admin, "POST", base+"/nodes/pve1/storage/nfs-backups/download", map[string]any{"url": "https://example.com/a.iso", "content": "iso"}, 400)
	f.call(admin, "POST", base+"/nodes/pve1/storage/nfs-backups/download", map[string]any{"url": "https://127.0.0.1/a.iso", "content": "iso", "checksum": strings.Repeat("a", 64)}, 400)
	// A storage definition: an NFS share is added, a path outside / refused.
	f.call(admin, "POST", base+"/storage-definitions", map[string]any{"storage": "nfs1", "type": "nfs", "server": "10.0.0.5", "export": "/srv/nfs", "content": []string{"backup"}}, 200)
	f.call(admin, "POST", base+"/storage-definitions", map[string]any{"storage": "dir1", "type": "dir", "path": "../etc", "content": []string{"iso"}}, 400)
	if j := joined(); !strings.Contains(j, "DELETE /nodes/pve1/storage/nfs-backups/content/nfs-backups:iso/debian.iso") || !strings.Contains(j, "POST /storage ") || strings.Contains(j, "dir1") {
		t.Fatalf("storage calls:\n%s", j)
	}

	// Network: the management bridge and its port are marked; changing
	// them needs the node's name; apply needs it too when a pending
	// change touches the path.
	var nw struct {
		Pending    bool
		Interfaces []struct {
			Iface      string
			Management bool
		}
	}
	f.decode(f.call(admin, "GET", base+"/nodes/pve1/network", nil, 200), &nw)
	marked := map[string]bool{}
	for _, it := range nw.Interfaces {
		marked[it.Iface] = it.Management
	}
	if !nw.Pending || !marked["vmbr0"] || !marked["eno1"] || marked["vmbr1"] {
		t.Fatalf("network %+v", nw)
	}
	f.call(admin, "PUT", base+"/nodes/pve1/network/vmbr0", map[string]any{"type": "bridge", "mtu": 9000}, 409)
	f.call(admin, "PUT", base+"/nodes/pve1/network/vmbr0", map[string]any{"type": "bridge", "mtu": 9000, "riskConfirm": "pve1"}, 200)
	f.call(admin, "POST", base+"/nodes/pve1/network", map[string]any{"iface": "vmbr2", "type": "bridge", "cidr": "10.0.1.1/24"}, 200)
	f.call(admin, "DELETE", base+"/nodes/pve1/network/vmbr0", map[string]any{"confirm": "vmbr0", "riskConfirm": "pve1"}, 409)
	f.call(admin, "POST", base+"/nodes/pve1/network/apply", map[string]any{"confirm": "wrong"}, 400)
	f.call(admin, "POST", base+"/nodes/pve1/network/apply", map[string]any{"confirm": "pve1"}, 200)
	// PX4 review: the diff Proxmox sends names what changes; a change to the
	// management bridge's running address asks for the risk confirmation.
	mu.Lock()
	netDiff = "--- /etc/network/interfaces\n+++ /etc/network/interfaces.new\n@@ -3,4 +3,4 @@\n iface vmbr0 inet static\n-\taddress 10.0.0.11/24\n+\taddress 10.0.0.21/24\n \tbridge-ports eno1\n"
	mu.Unlock()
	f.call(admin, "POST", base+"/nodes/pve1/network/apply", map[string]any{"confirm": "pve1"}, 409)
	f.call(admin, "POST", base+"/nodes/pve1/network/apply", map[string]any{"confirm": "pve1", "riskConfirm": "pve1"}, 200)
	f.call(admin, "POST", base+"/nodes/pve1/network/revert", nil, 200)
	if j := joined(); !strings.Contains(j, "PUT /nodes/pve1/network/vmbr0") || !strings.Contains(j, "PUT /nodes/pve1/network ") || !strings.Contains(j, "DELETE /nodes/pve1/network ") {
		t.Fatalf("network calls:\n%s", j)
	}

	// Outbound NAT and the dead-man switch read through the node's agent.
	if _, err := f.app.Proxmox.DB.Exec(f.ctx, `INSERT INTO proxmox_provision_settings(id,node_servers,tenant_id) VALUES(gen_random_uuid(),jsonb_build_object('pve1',$1::text),1)
 ON CONFLICT (tenant_id) DO UPDATE SET node_servers=excluded.node_servers`, f.env); err != nil {
		t.Fatal(err)
	}
	var agentMu sync.Mutex
	scripts := []string{}
	confirmFails := false
	outcome := "waiting\n"
	f.app.Proxmox.ProbeTimeout = 300 * time.Millisecond
	f.app.Proxmox.HostRun = func(ctx context.Context, server, script string, timeout int) (int, string, error) {
		agentMu.Lock()
		defer agentMu.Unlock()
		if strings.HasPrefix(script, "hostname -s") {
			return 0, "pve1\n0123456789abcdef0123456789abcdef\n", nil
		}
		scripts = append(scripts, script)
		switch {
		case strings.Contains(script, "ip_forward"):
			return 0, "forward=1\nmasquerade=nft\n", nil
		case strings.Contains(script, "echo armed"):
			return 0, "armed\n", nil
		case strings.Contains(script, "echo confirmed"):
			if confirmFails {
				return 0, "", fmt.Errorf("agent offline")
			}
			return 0, "confirmed\n", nil
		case strings.Contains(script, ".outcome\" ]; then cat"):
			return 0, outcome, nil
		case strings.Contains(script, "/restore.sh\"; else"):
			return 0, "restored\n", nil
		}
		return 0, "", nil
	}
	nat := string(f.call(admin, "GET", base+"/nodes/pve1/nat", nil, 200))
	if !strings.Contains(nat, `"forwarding":true`) || !strings.Contains(nat, `"source":"nft"`) {
		t.Fatalf("nat %s", nat)
	}

	// Firewall: reading every level.
	var lvl struct {
		Digest  string
		Guard   string
		Options map[string]string
		Rules   []struct{ Pos int }
	}
	f.decode(f.call(admin, "GET", base+"/firewall?scope=datacenter", nil, 200), &lvl)
	if lvl.Guard != "agent" || lvl.Options["enable"] != "0" || len(lvl.Rules) != 1 {
		t.Fatalf("datacenter %+v", lvl)
	}
	f.call(admin, "GET", base+"/firewall?scope=node:pve1", nil, 200)
	f.call(admin, "GET", base+"/firewall?scope=guest:100", nil, 200)
	f.call(admin, "GET", base+"/firewall?scope=guest:4242", nil, 404)
	f.call(admin, "GET", base+"/firewall?scope=cluster", nil, 400)

	// The lockout guard: turning the datacenter on needs the chosen allow
	// rules; SSH is there through its macro, the web interface is not.
	required := []map[string]any{{"name": "SSH", "proto": "tcp", "port": 22}, {"name": "Web interface", "proto": "tcp", "port": 8006}}
	on := map[string]any{"scope": "datacenter", "op": "options", "digest": lvl.Digest, "options": map[string]string{"enable": "1"}, "confirm": "lab"}
	f.call(admin, "POST", base+"/firewall/change", on, 400)
	on["required"] = required
	f.call(admin, "POST", base+"/firewall/change", on, 409)
	on["addMissing"] = true
	on["confirm"] = "wrong"
	f.call(admin, "POST", base+"/firewall/change", on, 400)
	on["confirm"] = "lab"
	var job struct{ ID string }
	f.decode(f.call(admin, "POST", base+"/firewall/change", on, 202), &job)
	if j := waitJob(t, f.call, admin, job.ID); j.State != "succeeded" {
		t.Fatalf("firewall on %+v", j)
	}
	j := joined()
	add, put := strings.Index(j, "POST /cluster/firewall/rules"), strings.Index(j, "PUT /cluster/firewall/options")
	if add < 0 || put < add || !strings.Contains(j, "dport=8006") || strings.Contains(j, "dport=22&") {
		t.Fatalf("the allow rule did not come first:\n%s", j)
	}
	agentMu.Lock()
	order := strings.Join(scripts, "\n----\n")
	agentMu.Unlock()
	if a, c := strings.Index(order, "echo armed"), strings.Index(order, "echo confirmed"); a < 0 || c < a || !strings.Contains(order, "--on-active=120s") {
		t.Fatalf("agent scripts:\n%s", order)
	}
	var status string
	f.app.Proxmox.DB.QueryRow(f.ctx, `SELECT status FROM proxmox_firewall_changes WHERE integration_id::text=$1 ORDER BY created_at DESC LIMIT 1`, cluster).Scan(&status)
	if status != "confirmed" {
		t.Fatalf("change %s", status)
	}

	// Each step named Proxmox's own digest, and no step was stale.
	if !strings.Contains(j, "digest=") || staleDigest != 0 {
		t.Fatalf("digests (%d stale):\n%s", staleDigest, j)
	}
	// Only the touched file is saved (PX4 review), and Core proved the
	// change with new connections, saying what it could not check.
	if !strings.Contains(order, "f=/etc/pve/firewall/cluster.fw") || strings.Contains(order, "/etc/pve/firewall/.") {
		t.Fatalf("arm script:\n%s", order)
	}
	var evidence string
	f.app.Proxmox.DB.QueryRow(f.ctx, `SELECT evidence FROM proxmox_firewall_changes WHERE integration_id::text=$1 ORDER BY created_at DESC LIMIT 1`, cluster).Scan(&evidence)
	if !strings.Contains(evidence, "Proxmox's API") || !strings.Contains(evidence, "Not proved from Core") || !strings.Contains(evidence, "10.0.0.12:8006") {
		t.Fatalf("evidence %q", evidence)
	}

	// A stale digest, or none, changes nothing.
	f.call(admin, "POST", base+"/firewall/change", map[string]any{"scope": "datacenter", "op": "add-rule", "digest": lvl.Digest,
		"rule": map[string]any{"type": "in", "action": "ACCEPT", "proto": "tcp", "dport": "443", "enable": true}}, 409)
	f.call(admin, "POST", base+"/firewall/change", map[string]any{"scope": "datacenter", "op": "add-rule",
		"rule": map[string]any{"type": "in", "action": "ACCEPT", "proto": "tcp", "dport": "443", "enable": true}}, 400)
	f.decode(f.call(admin, "GET", base+"/firewall?scope=datacenter", nil, 200), &lvl)
	// An inbound DROP needs the datacenter typed; one that would cut SSH is
	// refused outright; a comment with a line break is refused.
	f.call(admin, "POST", base+"/firewall/change", map[string]any{"scope": "datacenter", "op": "add-rule", "digest": lvl.Digest,
		"rule": map[string]any{"type": "in", "action": "DROP", "proto": "tcp", "dport": "23", "enable": true}}, 400)
	f.call(admin, "POST", base+"/firewall/change", map[string]any{"scope": "datacenter", "op": "add-rule", "digest": lvl.Digest, "confirm": "lab",
		"rule": map[string]any{"type": "in", "action": "DROP", "enable": true}}, 409)
	f.call(admin, "POST", base+"/firewall/change", map[string]any{"scope": "datacenter", "op": "add-ipset", "digest": lvl.Digest, "name": "admins", "comment": "a\nb"}, 400)

	// When the agent cannot confirm, the change is left to its timer, and
	// no other guarded change starts until it has settled.
	confirmFails = true
	f.decode(f.call(admin, "POST", base+"/firewall/change", map[string]any{"scope": "datacenter", "op": "add-rule", "digest": lvl.Digest,
		"rule": map[string]any{"type": "in", "action": "ACCEPT", "proto": "tcp", "dport": "443", "enable": true}}, 202), &job)
	if j := waitJob(t, f.call, admin, job.ID); j.State != "failed" {
		t.Fatalf("unconfirmed change %+v", j)
	}
	f.app.Proxmox.DB.QueryRow(f.ctx, `SELECT status FROM proxmox_firewall_changes WHERE integration_id::text=$1 ORDER BY created_at DESC LIMIT 1`, cluster).Scan(&status)
	if status != "rolling-back" {
		t.Fatalf("unconfirmed change %s", status)
	}
	confirmFails = false
	f.decode(f.call(admin, "GET", base+"/firewall?scope=datacenter", nil, 200), &lvl)
	f.call(admin, "POST", base+"/firewall/change", map[string]any{"scope": "datacenter", "op": "add-rule", "digest": lvl.Digest,
		"rule": map[string]any{"type": "in", "action": "ACCEPT", "proto": "tcp", "dport": "444", "enable": true}}, 409)
	// Once the window ended, the agent says how it went.
	outcome = "restored\n"
	f.app.Proxmox.DB.Exec(f.ctx, `UPDATE proxmox_firewall_changes SET until=now()-interval '10 minutes' WHERE integration_id::text=$1`, cluster)
	f.app.Proxmox.SettleFirewall(f.ctx, cluster)
	f.app.Proxmox.DB.QueryRow(f.ctx, `SELECT status FROM proxmox_firewall_changes WHERE integration_id::text=$1 ORDER BY created_at DESC LIMIT 1`, cluster).Scan(&status)
	if status != "rolled-back" {
		t.Fatalf("settled change %s", status)
	}

	// A change that cuts a new connection Core could open before is rolled
	// back: pve2 is reached on a port that closes with the change.
	probe, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	pve2IP, probeListener = "127.0.0.1", probe
	mu.Unlock()
	port := probe.Addr().(*net.TCPAddr).Port
	f.decode(f.call(admin, "GET", base+"/firewall?scope=datacenter", nil, 200), &lvl)
	f.decode(f.call(admin, "POST", base+"/firewall/change", map[string]any{"scope": "datacenter", "op": "add-rule", "digest": lvl.Digest,
		"required": []map[string]any{{"name": "SSH", "proto": "tcp", "port": 22}, {"name": "Web interface", "proto": "tcp", "port": 8006}, {"name": "Probe", "proto": "tcp", "port": port}},
		"rule":     map[string]any{"type": "in", "action": "ACCEPT", "proto": "tcp", "dport": "445", "enable": true}}, 202), &job)
	if j := waitJob(t, f.call, admin, job.ID); j.State != "failed" {
		t.Fatalf("cut change %+v", j)
	}
	f.app.Proxmox.DB.QueryRow(f.ctx, `SELECT status,evidence FROM proxmox_firewall_changes WHERE integration_id::text=$1 ORDER BY created_at DESC LIMIT 1`, cluster).Scan(&status, &evidence)
	if status != "rolled-back" || !strings.Contains(evidence, fmt.Sprintf("127.0.0.1:%d", port)) {
		t.Fatalf("cut change %s %q", status, evidence)
	}
	mu.Lock()
	probeListener = nil
	mu.Unlock()

	// A guest's change needs no agent; a forward rule there is refused.
	f.decode(f.call(admin, "GET", base+"/firewall?scope=guest:100", nil, 200), &lvl)
	f.call(admin, "POST", base+"/firewall/change", map[string]any{"scope": "guest:100", "op": "add-rule", "digest": lvl.Digest, "rule": map[string]any{"type": "forward", "action": "DROP"}}, 400)
	f.decode(f.call(admin, "POST", base+"/firewall/change", map[string]any{"scope": "guest:100", "op": "add-rule", "digest": lvl.Digest,
		"rule": map[string]any{"type": "in", "action": "ACCEPT", "proto": "tcp", "dport": "80", "enable": true}}, 202), &job)
	if j := waitJob(t, f.call, admin, job.ID); j.State != "succeeded" {
		t.Fatalf("guest rule %+v", j)
	}
	// Stage 8: editing a rule needs the guest typed and writes every
	// field, removing the ones left empty; IP sets and aliases change at a
	// guest without an agent, and changing an alias is confirmed.
	f.decode(f.call(admin, "GET", base+"/firewall?scope=guest:100", nil, 200), &lvl)
	edit := map[string]any{"scope": "guest:100", "op": "update-rule", "pos": 0, "digest": lvl.Digest,
		"rule": map[string]any{"type": "in", "action": "ACCEPT", "proto": "tcp", "dport": "8080", "enable": true}}
	f.call(admin, "POST", base+"/firewall/change", edit, 400)
	edit["confirm"] = "100"
	f.decode(f.call(admin, "POST", base+"/firewall/change", edit, 202), &job)
	if j := waitJob(t, f.call, admin, job.ID); j.State != "succeeded" {
		t.Fatalf("rule edit %+v", j)
	}
	if j := joined(); !regexp.MustCompile(`PUT /nodes/pve1/qemu/100/firewall/rules/0 .*delete=`).MatchString(j) || !strings.Contains(j, "dport=8080") {
		t.Fatalf("rule edit calls:\n%s", j)
	}
	// Stage 8 review L3: the rule change is audited with before and after.
	var ruleAudit string
	f.app.Proxmox.DB.QueryRow(f.ctx, `SELECT details::text FROM audit WHERE action='proxmox.firewall.update-rule' ORDER BY id DESC LIMIT 1`).Scan(&ruleAudit)
	if !strings.Contains(ruleAudit, `"before"`) || !strings.Contains(ruleAudit, `"after"`) || !strings.Contains(ruleAudit, "8080") {
		t.Fatalf("rule edit audit %s", ruleAudit)
	}
	edit["pos"] = 9
	f.decode(f.call(admin, "GET", base+"/firewall?scope=guest:100", nil, 200), &lvl)
	edit["digest"] = lvl.Digest
	f.call(admin, "POST", base+"/firewall/change", edit, 404)
	for _, c := range []map[string]any{
		{"op": "add-ipset", "name": "admins", "comment": "Admins"},
		{"op": "add-ipset-entry", "name": "admins", "value": "!10.0.0.9", "confirm": "100"},
		{"op": "add-alias", "name": "db", "value": "10.0.0.30"},
		{"op": "update-alias", "name": "web", "value": "10.0.0.21", "confirm": "100"},
	} {
		f.decode(f.call(admin, "GET", base+"/firewall?scope=guest:100", nil, 200), &lvl)
		c["scope"], c["digest"] = "guest:100", lvl.Digest
		f.decode(f.call(admin, "POST", base+"/firewall/change", c, 202), &job)
		if j := waitJob(t, f.call, admin, job.ID); j.State != "succeeded" {
			t.Fatalf("%v %+v", c["op"], j)
		}
	}
	f.decode(f.call(admin, "GET", base+"/firewall?scope=guest:100", nil, 200), &lvl)
	// L4: an exception entry (!) takes an address out like a removal: typed.
	f.call(admin, "POST", base+"/firewall/change", map[string]any{"scope": "guest:100", "op": "add-ipset-entry", "name": "admins", "value": "!10.0.0.8", "digest": lvl.Digest}, 400)
	// L3: the alias change is audited with its old and new address.
	var aliasAudit string
	f.app.Proxmox.DB.QueryRow(f.ctx, `SELECT details::text FROM audit WHERE action='proxmox.firewall.update-alias' ORDER BY id DESC LIMIT 1`).Scan(&aliasAudit)
	if !strings.Contains(aliasAudit, `"before"`) || !strings.Contains(aliasAudit, "10.0.0.21") {
		t.Fatalf("alias audit %s", aliasAudit)
	}
	f.call(admin, "POST", base+"/firewall/change", map[string]any{"scope": "guest:100", "op": "update-alias", "name": "web", "value": "10.0.0.22", "digest": lvl.Digest}, 400)
	f.call(admin, "POST", base+"/firewall/change", map[string]any{"scope": "guest:100", "op": "update-alias", "name": "nope", "value": "10.0.0.22", "digest": lvl.Digest, "confirm": "100"}, 404)
	if j := joined(); !strings.Contains(j, "POST /nodes/pve1/qemu/100/firewall/ipset/admins") || !strings.Contains(j, "nomatch=1") || !strings.Contains(j, "PUT /nodes/pve1/qemu/100/firewall/aliases/web") {
		t.Fatalf("set calls:\n%s", j)
	}
	// Without a node Server, guarded scopes refuse changes.
	f.app.Proxmox.DB.Exec(f.ctx, `UPDATE proxmox_provision_settings SET node_servers='{}'::jsonb`)
	f.decode(f.call(admin, "GET", base+"/firewall?scope=node:pve1", nil, 200), &lvl)
	f.call(admin, "POST", base+"/firewall/change", map[string]any{"scope": "node:pve1", "op": "add-rule", "digest": lvl.Digest,
		"rule": map[string]any{"type": "in", "action": "ACCEPT", "proto": "tcp", "dport": "22", "enable": true}}, 409)

	var audited int
	f.app.Proxmox.DB.QueryRow(f.ctx, `SELECT count(*) FROM audit WHERE action LIKE 'proxmox.firewall.%' OR action LIKE 'proxmox.storage.%' OR action LIKE 'proxmox.network.%'`).Scan(&audited)
	if audited < 6 {
		t.Fatalf("audited %d", audited)
	}
}
