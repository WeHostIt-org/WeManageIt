package server

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"wemanageit/internal/platform"
)

// TestProxmoxBackups backs a virtual machine up with vzdump (consistency
// read from the task log), lists the cluster's backups, verifies one by
// restoring it to a temporary guest that is then removed, and restores
// one as a new guest; a running guest is not overwritten.
func TestProxmoxBackups(t *testing.T) {
	f := newBackupFixture(t)
	f.app.Proxmox.Poll = 50 * time.Millisecond
	var mu sync.Mutex
	archives := []map[string]any{{"volid": "nfs-backups:backup/vzdump-lxc-101-2026_10_01-02_00_00.tar.zst", "format": "tar.zst", "size": 1 << 20, "ctime": 1790000000, "vmid": 101}}
	actions := []string{}
	created := map[string]bool{}
	descriptions := map[string]string{}
	// puts are the temporary guests' configuration changes.
	puts := map[string]map[string]string{}
	// taken makes the next restore POST fail as if the ID were taken
	// meanwhile; foreign makes the restored guest lose its mark.
	taken, foreign := false, false
	data := func(w http.ResponseWriter, v any) { json.NewEncoder(w).Encode(map[string]any{"data": v}) }
	pve, _ := fakeProxmox(t, "wemanageit@pve!backups=secret", func(w http.ResponseWriter, r *http.Request) bool {
		mu.Lock()
		defer mu.Unlock()
		r.ParseForm()
		p := strings.TrimPrefix(r.URL.Path, "/api2/json")
		switch {
		case p == "/nodes/pve1/vzdump" && r.Method == "POST":
			actions = append(actions, "vzdump "+r.PostForm.Get("vmid")+" "+r.PostForm.Get("storage")+" "+r.PostForm.Get("mode"))
			archives = append(archives, map[string]any{"volid": "nfs-backups:backup/vzdump-qemu-100-2026_10_11-02_00_00.vma.zst", "format": "vma.zst", "size": 3 << 30, "ctime": 1791000000, "vmid": 100, "notes": "web by WeManageIt"})
			data(w, "UPID:pve1:vzdump")
		case strings.HasPrefix(p, "/nodes/pve1/storage/nfs-backups/content"):
			data(w, archives)
		case strings.HasSuffix(p, "/log") && strings.Contains(p, "vzdump"):
			data(w, []map[string]any{{"n": 1, "t": "INFO: starting new backup job: vzdump 100 --mode snapshot"}, {"n": 2, "t": "INFO: issuing guest-agent 'fs-freeze' command"}, {"n": 3, "t": "INFO: issuing guest-agent 'fs-thaw' command"}, {"n": 4, "t": "INFO: Finished Backup of VM 100"}})
		case strings.HasSuffix(p, "/log"):
			data(w, []map[string]any{{"n": 1, "t": "TASK OK"}})
		case strings.HasPrefix(p, "/nodes/pve1/tasks/"):
			data(w, map[string]string{"status": "stopped", "exitstatus": "OK"})
		case p == "/cluster/nextid":
			data(w, "9001")
		case p == "/nodes/pve1/qemu" && r.Method == "POST":
			if taken {
				http.Error(w, `{"data":null,"message":"VM `+r.PostForm.Get("vmid")+` already exists"}`, 500)
				actions = append(actions, "refused "+r.PostForm.Get("vmid"))
				return true
			}
			actions = append(actions, "restore "+r.PostForm.Get("archive")+" as "+r.PostForm.Get("vmid")+" on "+r.PostForm.Get("storage")+" unique="+r.PostForm.Get("unique"))
			created[r.PostForm.Get("vmid")] = true
			data(w, "UPID:pve1:restore")
		case strings.HasPrefix(p, "/nodes/pve1/qemu/") && strings.HasSuffix(p, "/config"):
			id := strings.TrimSuffix(strings.TrimPrefix(p, "/nodes/pve1/qemu/"), "/config")
			if !created[id] {
				return false
			}
			if r.Method == "PUT" {
				descriptions[id] = r.PostForm.Get("description")
				puts[id] = map[string]string{"onboot": r.PostForm.Get("onboot"), "net0": r.PostForm.Get("net0")}
				data(w, nil)
				return true
			}
			d := descriptions[id]
			if foreign {
				d = "someone else's guest"
			}
			data(w, map[string]any{"name": "web", "scsi0": "local-lvm:vm-" + id + "-disk-0,size=32G", "net0": "virtio=AA:BB,bridge=vmbr0", "description": d})
		case strings.HasPrefix(p, "/nodes/pve1/qemu/99") && r.Method == "DELETE":
			id := strings.TrimPrefix(p, "/nodes/pve1/qemu/")
			actions = append(actions, "delete "+id+" "+r.URL.RawQuery)
			delete(created, id)
			data(w, "UPID:pve1:delete")
		case p == "/nodes/pve1/qemu/100/status/current":
			data(w, map[string]string{"status": "running"})
		default:
			return false
		}
		return true
	})
	sum := sha256.Sum256(pve.Certificate().Raw)
	id := idFrom(f.call("POST", "/api/proxmox", map[string]any{"name": "lab", "url": pve.URL, "tokenId": "wemanageit@pve!backups", "tokenSecret": "secret", "fingerprint": hex.EncodeToString(sum[:])}, 200))
	f.call("POST", "/api/proxmox/"+id+"/backups", map[string]any{"vmid": 100, "storage": "nfs-backups"}, 400)
	f.call("POST", "/api/proxmox/"+id+"/discover", nil, 200)

	// Back up: vzdump, with the consistency the log shows.
	f.call("POST", "/api/proxmox/"+id+"/backups", map[string]any{"vmid": 100, "storage": "local-lvm"}, 400)
	f.call("POST", "/api/proxmox/"+id+"/backups", map[string]any{"vmid": 100, "storage": "nfs-backups", "mode": "hot"}, 400)
	f.call("POST", "/api/proxmox/"+id+"/backups", map[string]any{"vmid": 9000, "storage": "nfs-backups"}, 400)
	state, output := f.wait(f.call("POST", "/api/proxmox/"+id+"/backups", map[string]any{"vmid": 100, "storage": "nfs-backups"}, 202))
	if state != "succeeded" || !strings.Contains(output, "Backed up: application-consistent: the QEMU guest agent froze the file systems.") {
		t.Fatalf("backup %s:\n%s", state, output)
	}
	type listing struct {
		Archives []struct {
			VolID, Storage, Node, VerifiedBy string
			VMID                             int
			Size                             int64
			VerifiedAt                       *time.Time
		}
		Records []struct {
			Kind, Status, Consistency, VolID, Evidence string
			TargetVMID                                 int
		}
		Errors []string
	}
	var l listing
	json.Unmarshal(f.call("GET", "/api/proxmox/"+id+"/backups", nil, 200), &l)
	if len(l.Archives) != 2 || l.Archives[0].VMID != 100 || l.Archives[1].VMID != 101 || len(l.Errors) != 0 ||
		len(l.Records) != 1 || l.Records[0].VolID != "nfs-backups:backup/vzdump-qemu-100-2026_10_11-02_00_00.vma.zst" || !strings.HasPrefix(l.Records[0].Consistency, "application-consistent") {
		t.Fatalf("listing %+v", l)
	}
	volid := l.Archives[0].VolID

	// Verify: restored to a temporary guest, checked, removed.
	f.call("POST", "/api/proxmox/"+id+"/backups/verify", map[string]any{"volid": "nfs-backups:backup/missing.vma.zst", "node": "pve1", "storage": "local-lvm"}, 400)
	state, output = f.wait(f.call("POST", "/api/proxmox/"+id+"/backups/verify", map[string]any{"volid": volid, "node": "pve1", "storage": "local-lvm"}, 202))
	for _, want := range []string{"temporary qemu 990000", "Restored configuration with 1 disk(s): scsi0=local-lvm:vm-990000-disk-0,size=32G.", "Removed the temporary guest 990000.", "Verified."} {
		if state != "succeeded" || !strings.Contains(output, want) {
			t.Fatalf("verify %s lacks %q:\n%s", state, want, output)
		}
	}
	// The temporary guest is set apart in the same change as its mark: no
	// start on boot, its network link down (security review, stage 8).
	mu.Lock()
	got := puts["990000"]
	mu.Unlock()
	if got["onboot"] != "0" || got["net0"] != "virtio=AA:BB,bridge=vmbr0,link_down=1" {
		t.Fatalf("temporary guest not set apart: %v", got)
	}
	// Regression: a restore Proxmox refused (the ID was taken meanwhile)
	// removes nothing, and a restored guest that lost its mark is left in
	// place.
	mu.Lock()
	taken = true
	mu.Unlock()
	state, output = f.wait(f.call("POST", "/api/proxmox/"+id+"/backups/verify", map[string]any{"volid": volid, "node": "pve1", "storage": "local-lvm"}, 202))
	if state != "failed" || !strings.Contains(output, "Nothing was restored, so nothing is removed.") || strings.Contains(output, "Removed the temporary") {
		t.Fatalf("refused verify %s:\n%s", state, output)
	}
	mu.Lock()
	taken, foreign = false, true
	mu.Unlock()
	state, output = f.wait(f.call("POST", "/api/proxmox/"+id+"/backups/verify", map[string]any{"volid": volid, "node": "pve1", "storage": "local-lvm"}, 202))
	if !strings.Contains(output, "no longer carries this drill's mark, so it was left in place") || strings.Contains(output, "Removed the temporary") {
		t.Fatalf("unmarked verify %s:\n%s", state, output)
	}
	mu.Lock()
	foreign = false
	delete(created, "990000")
	mu.Unlock()
	json.Unmarshal(f.call("GET", "/api/proxmox/"+id+"/backups", nil, 200), &l)
	if l.Archives[0].VerifiedAt == nil || l.Archives[0].VerifiedBy != "backup-admin" || l.Archives[1].VerifiedAt != nil {
		t.Fatalf("verified %+v", l.Archives)
	}

	// A recovery plan's verify step (WMI-1487): the guest's newest backup,
	// to the cluster's drill storage, as an administrator only.
	var adminID string
	f.db.QueryRow(f.ctx, `SELECT id::text FROM users WHERE username='backup-admin'`).Scan(&adminID)
	admin := platform.User{ID: adminID, Username: "backup-admin", Role: "admin"}
	if _, _, err := f.app.Proxmox.VerifyGuestBackup(f.ctx, admin, id, 100); err == nil || !strings.Contains(err.Error(), "storage for restore drills") {
		t.Fatalf("without a drill storage: %v", err)
	}
	if _, err := f.db.Exec(f.ctx, `INSERT INTO proxmox_admin_settings(integration_id,settings) VALUES($1,'{"drillStorage":"local-lvm"}')`, id); err != nil {
		t.Fatal(err)
	}
	if _, _, err := f.app.Proxmox.VerifyGuestBackup(f.ctx, platform.User{ID: adminID, Username: "op", Role: "operator"}, id, 100); err == nil {
		t.Fatal("an operator verified a Proxmox backup")
	}
	if _, _, err := f.app.Proxmox.VerifyGuestBackup(f.ctx, admin, id, 4242); err == nil || !strings.Contains(err.Error(), "No backup of guest 4242") {
		t.Fatalf("a guest without backups: %v", err)
	}
	record, job, err := f.app.Proxmox.VerifyGuestBackup(f.ctx, admin, id, 100)
	if err != nil {
		t.Fatal(err)
	}
	if state, output := f.wait([]byte(`{"id":"` + job + `"}`)); state != "succeeded" || !strings.Contains(output, "Removed the temporary guest 990000.") {
		t.Fatalf("plan verify %s:\n%s", state, output)
	}
	if status, got, evidence, leftover, ok := f.app.Proxmox.VerifyOutcome(f.ctx, record); !ok || status != "succeeded" || got != volid || leftover || !strings.Contains(evidence, "Verified.") {
		t.Fatalf("outcome %s %s %v %q", status, got, leftover, evidence)
	}

	// Restore: never over a running guest; as a new guest it takes the
	// next free ID.
	f.call("POST", "/api/proxmox/"+id+"/backups/restore", map[string]any{"volid": volid, "node": "pve1", "storage": "local-lvm", "overwrite": true}, 400)
	f.call("POST", "/api/proxmox/"+id+"/backups/restore", map[string]any{"volid": volid, "node": "pve1", "storage": "local-lvm", "targetVmid": 5}, 400)
	state, output = f.wait(f.call("POST", "/api/proxmox/"+id+"/backups/restore", map[string]any{"volid": volid, "node": "pve1", "storage": "local-lvm"}, 202))
	if state != "succeeded" || !strings.Contains(output, "Restored to qemu 9001.") {
		t.Fatalf("restore %s:\n%s", state, output)
	}
	mu.Lock()
	defer mu.Unlock()
	want := []string{
		"vzdump 100 nfs-backups snapshot",
		"restore " + volid + " as 990000 on local-lvm unique=1",
		"delete 990000 purge=1&destroy-unreferenced-disks=1",
		"refused 990000",
		"restore " + volid + " as 990000 on local-lvm unique=1",
		"restore " + volid + " as 990000 on local-lvm unique=1",
		"delete 990000 purge=1&destroy-unreferenced-disks=1",
		"restore " + volid + " as 9001 on local-lvm unique=1",
	}
	if strings.Join(actions, "\n") != strings.Join(want, "\n") {
		t.Fatalf("actions:\n%s", strings.Join(actions, "\n"))
	}
}
