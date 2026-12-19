package server

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

// fakeProxmox answers the Proxmox VE API for a two-node cluster, checking
// the API token.
// extra answers other requests first, such as guest updates.
func fakeProxmox(t *testing.T, token string, extra ...func(w http.ResponseWriter, r *http.Request) bool) (*httptest.Server, *[]string) {
	t.Helper()
	var mu sync.Mutex
	seen := []string{}
	data := func(w http.ResponseWriter, v any) { json.NewEncoder(w).Encode(map[string]any{"data": v}) }
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		seen = append(seen, r.URL.Path)
		mu.Unlock()
		// token may list several, separated by |; one ending in * is a prefix.
		ok := false
		for _, t := range strings.Split(token, "|") {
			got := strings.TrimPrefix(r.Header.Get("Authorization"), "PVEAPIToken=")
			if got == t || strings.HasSuffix(t, "*") && strings.HasPrefix(got, strings.TrimSuffix(t, "*")) {
				ok = true
			}
		}
		if !ok {
			http.Error(w, `{"data":null}`, 401)
			return
		}
		if len(extra) > 0 && extra[0](w, r) {
			return
		}
		switch r.URL.Path {
		case "/api2/json/cluster/resources":
			data(w, []map[string]any{
				{"type": "node", "node": "pve1", "status": "online", "cpu": 0.12, "maxcpu": 16, "mem": 8 << 30, "maxmem": 64 << 30, "uptime": 86400},
				{"type": "node", "node": "pve2", "status": "online", "cpu": 0.05, "maxcpu": 8, "mem": 2 << 30, "maxmem": 32 << 30, "uptime": 3600},
				{"type": "qemu", "vmid": 100, "name": "web", "node": "pve1", "status": "running", "cpu": 0.3, "maxcpu": 4, "mem": 2 << 30, "maxmem": 4 << 30, "disk": 0, "maxdisk": 32 << 30, "uptime": 7200, "tags": "prod;web"},
				{"type": "lxc", "vmid": 101, "name": "db", "node": "pve2", "status": "stopped", "cpu": 0, "maxcpu": 2, "mem": 0, "maxmem": 1 << 30, "disk": 1 << 30, "maxdisk": 8 << 30, "template": 0},
				{"type": "qemu", "vmid": 9000, "name": "debian-template", "node": "pve1", "status": "stopped", "template": 1, "maxdisk": 4 << 30},
				{"type": "storage", "storage": "local-lvm", "node": "pve1", "plugintype": "lvmthin", "content": "images,rootdir", "status": "available", "shared": 0, "disk": 40 << 30, "maxdisk": 400 << 30},
				{"type": "storage", "storage": "local-lvm", "node": "pve2", "plugintype": "lvmthin", "content": "images,rootdir", "status": "available", "shared": 0, "disk": 9 << 30, "maxdisk": 200 << 30},
				{"type": "storage", "storage": "nfs-backups", "node": "pve1", "plugintype": "nfs", "content": "backup,images", "status": "available", "shared": 1, "disk": 500 << 30, "maxdisk": 2000 << 30},
			})
		case "/api2/json/cluster/status":
			data(w, []map[string]any{{"type": "cluster", "name": "lab", "nodes": 2, "quorate": 1}, {"type": "node", "name": "pve1", "online": 1}, {"type": "node", "name": "pve2", "online": 1}})
		case "/api2/json/nodes/pve1/qemu/100/config":
			data(w, map[string]any{"name": "web", "scsi0": "local-lvm:vm-100-disk-0,iothread=1,size=32G", "ide2": "local:iso/debian.iso,media=cdrom", "net0": "virtio=AA:BB,bridge=vmbr0"})
		case "/api2/json/nodes/pve2/lxc/101/config":
			data(w, map[string]any{"hostname": "db", "rootfs": "local-lvm:subvol-101-disk-0,size=8G", "mp0": "nfs-backups:101/vm-101-disk-1.raw,mp=/data,size=100G"})
		case "/api2/json/nodes/pve1/qemu/9000/config":
			// The token may not read this one.
			http.Error(w, `{"data":null}`, 403)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return srv, &seen
}

// TestProxmoxDiscovery discovers a cluster's nodes, guests and storage
// through a scoped API token, trusting a self-signed certificate by its
// pinned fingerprint.
func TestProxmoxDiscovery(t *testing.T) {
	f := newBackupFixture(t)
	pve, seen := fakeProxmox(t, "wemanageit@pve!discovery=00000000-1111-2222-3333-444444444444")
	sum := sha256.Sum256(pve.Certificate().Raw)
	fingerprint := strings.ToUpper(hex.EncodeToString(sum[:]))
	for _, bad := range []map[string]any{
		{"name": "x", "url": "http://pve:8006", "tokenId": "a@pve!b", "tokenSecret": "s"},
		{"name": "x", "url": pve.URL, "tokenId": "no-realm", "tokenSecret": "s"},
		{"name": "x", "url": pve.URL, "tokenId": "a@pve!b"},
		{"name": "x", "url": pve.URL, "tokenId": "a@pve!b", "tokenSecret": "s", "fingerprint": "zz"},
	} {
		f.call("POST", "/api/proxmox", bad, 400)
	}
	id := idFrom(f.call("POST", "/api/proxmox", map[string]any{"name": "lab", "url": pve.URL + "/", "tokenId": "wemanageit@pve!discovery",
		"tokenSecret": "00000000-1111-2222-3333-444444444444", "fingerprint": fingerprint}, 200))
	listed := string(f.call("GET", "/api/proxmox", nil, 200))
	if strings.Contains(listed, "00000000-1111") || !strings.Contains(listed, `"tokenId":"wemanageit@pve!discovery"`) {
		t.Fatalf("listed %s", listed)
	}
	f.call("GET", "/api/proxmox/"+id+"/inventory", nil, 404)
	type inventory struct {
		Nodes  []struct{ Name, Status string }
		Guests []struct {
			VMID                     int
			Name, Type, Node, Status string
			Template, ConfigOK       bool
			MaxMem                   int64
			Tags                     []string
			Volumes                  []struct{ Key, Storage, Volume, Size string }
		}
		Storage []struct {
			Name, Node, Type string
			Shared           bool
			Used, Total      int64
			Guests           []int
		}
	}
	var inv inventory
	json.Unmarshal(f.call("POST", "/api/proxmox/"+id+"/discover", nil, 200), &inv)
	if len(inv.Nodes) != 2 || len(inv.Guests) != 3 || len(inv.Storage) != 3 {
		t.Fatalf("inventory %+v", inv)
	}
	web, db, tmpl := inv.Guests[0], inv.Guests[1], inv.Guests[2]
	if web.Name != "web" || web.Type != "qemu" || web.Status != "running" || web.MaxMem != 4<<30 || strings.Join(web.Tags, ",") != "prod,web" ||
		len(web.Volumes) != 1 || web.Volumes[0].Storage != "local-lvm" || web.Volumes[0].Size != "32G" {
		t.Fatalf("web %+v", web)
	}
	if db.Type != "lxc" || len(db.Volumes) != 2 || db.Volumes[0].Key != "mp0" || db.Volumes[0].Storage != "nfs-backups" || db.Volumes[1].Key != "rootfs" {
		t.Fatalf("db %+v", db)
	}
	if !tmpl.Template || tmpl.ConfigOK || len(tmpl.Volumes) != 0 {
		t.Fatalf("template %+v", tmpl)
	}
	storage := map[string][]int{}
	for _, s := range inv.Storage {
		storage[s.Node+"/"+s.Name] = s.Guests
	}
	if len(storage["pve1/local-lvm"]) != 1 || storage["pve1/local-lvm"][0] != 100 || len(storage["pve2/local-lvm"]) != 1 || storage["pve2/local-lvm"][0] != 101 ||
		len(storage["pve1/nfs-backups"]) != 1 || storage["pve1/nfs-backups"][0] != 101 {
		t.Fatalf("storage relationships %v", storage)
	}
	var kept inventory
	json.Unmarshal(f.call("GET", "/api/proxmox/"+id+"/inventory", nil, 200), &kept)
	if len(kept.Guests) != 3 {
		t.Fatalf("kept %+v", kept)
	}
	if !strings.Contains(strings.Join(*seen, " "), "/api2/json/cluster/resources") {
		t.Fatalf("requests %v", *seen)
	}

	// A wrong pin, or a wrong secret, is refused, and the error is kept.
	var saved []struct {
		Version int
		Error   string
	}
	json.Unmarshal(f.call("GET", "/api/proxmox", nil, 200), &saved)
	f.call("PUT", "/api/proxmox/"+id, map[string]any{"name": "lab", "url": pve.URL, "tokenId": "wemanageit@pve!discovery", "fingerprint": strings.Repeat("ab", 32), "version": saved[0].Version}, 400)
	// A new pin needs the secret again (security review).
	f.call("PUT", "/api/proxmox/"+id, map[string]any{"name": "lab", "url": pve.URL, "tokenId": "wemanageit@pve!discovery", "tokenSecret": "00000000-1111-2222-3333-444444444444",
		"fingerprint": strings.Repeat("ab", 32), "version": saved[0].Version}, 200)
	if msg := string(f.call("POST", "/api/proxmox/"+id+"/discover", nil, 502)); !strings.Contains(msg, "does not match the pinned fingerprint") {
		t.Fatal(msg)
	}
	f.call("PUT", "/api/proxmox/"+id, map[string]any{"name": "lab", "url": pve.URL, "tokenId": "wemanageit@pve!discovery", "tokenSecret": "wrong", "fingerprint": fingerprint, "version": saved[0].Version + 1}, 200)
	if msg := string(f.call("POST", "/api/proxmox/"+id+"/discover", nil, 502)); !strings.Contains(msg, "refused the token") {
		t.Fatal(msg)
	}
	json.Unmarshal(f.call("GET", "/api/proxmox", nil, 200), &saved)
	if !strings.Contains(saved[0].Error, "refused the token") {
		t.Fatalf("error kept %+v", saved)
	}
	// A change that keeps the address and the pin (here the name, and the
	// pin written with colons and capitals) keeps the saved secret.
	var pinned strings.Builder
	for i := 0; i < len(fingerprint); i += 2 {
		if i > 0 {
			pinned.WriteByte(':')
		}
		pinned.WriteString(strings.ToUpper(fingerprint[i : i+2]))
	}
	f.call("PUT", "/api/proxmox/"+id, map[string]any{"name": "lab-renamed", "url": pve.URL + "/", "tokenId": "wemanageit@pve!discovery", "fingerprint": pinned.String(), "version": saved[0].Version}, 200)
	f.call("DELETE", "/api/proxmox/"+id, nil, 200)
}
