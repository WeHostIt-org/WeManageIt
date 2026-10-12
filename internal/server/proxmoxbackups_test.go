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
			actions = append(actions, "restore "+r.PostForm.Get("archive")+" as "+r.PostForm.Get("vmid")+" on "+r.PostForm.Get("storage")+" unique="+r.PostForm.Get("unique"))
			created[r.PostForm.Get("vmid")] = true
			data(w, "UPID:pve1:restore")
		case p == "/nodes/pve1/qemu/9001/config":
			if !created["9001"] {
				return false
			}
			data(w, map[string]any{"name": "web", "scsi0": "local-lvm:vm-9001-disk-0,size=32G", "net0": "virtio=AA:BB,bridge=vmbr0"})
		case p == "/nodes/pve1/qemu/9001" && r.Method == "DELETE":
			actions = append(actions, "delete 9001 "+r.URL.RawQuery)
			delete(created, "9001")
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
	for _, want := range []string{"temporary qemu 9001", "Restored configuration with 1 disk(s): scsi0=local-lvm:vm-9001-disk-0,size=32G.", "Removed the temporary guest 9001.", "Verified."} {
		if state != "succeeded" || !strings.Contains(output, want) {
			t.Fatalf("verify %s lacks %q:\n%s", state, want, output)
		}
	}
	json.Unmarshal(f.call("GET", "/api/proxmox/"+id+"/backups", nil, 200), &l)
	if l.Archives[0].VerifiedAt == nil || l.Archives[0].VerifiedBy != "backup-admin" || l.Archives[1].VerifiedAt != nil {
		t.Fatalf("verified %+v", l.Archives)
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
		"restore " + volid + " as 9001 on local-lvm unique=1",
		"delete 9001 purge=1&destroy-unreferenced-disks=1",
		"restore " + volid + " as 9001 on local-lvm unique=1",
	}
	if strings.Join(actions, "\n") != strings.Join(want, "\n") {
		t.Fatalf("actions:\n%s", strings.Join(actions, "\n"))
	}
}
