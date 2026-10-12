package server

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// TestProxmoxBackupServer onboards a Proxmox Backup Server read-only with
// a scoped token and a pinned certificate: datastores, capacity, garbage
// collection, namespaces, groups with verification and protection, jobs,
// and the paths the token may not read.
func TestProxmoxBackupServer(t *testing.T) {
	f := newBackupFixture(t)
	const token = "wemanageit@pbs!audit:00000000-1111-2222-3333-444444444444"
	data := func(w http.ResponseWriter, v any) { json.NewEncoder(w).Encode(map[string]any{"data": v}) }
	writes := 0
	pbs := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" {
			writes++
		}
		if r.Header.Get("Authorization") != "PBSAPIToken="+token {
			http.Error(w, `{"data":null}`, 401)
			return
		}
		switch r.URL.Path + "?" + r.URL.RawQuery {
		case "/api2/json/version?":
			data(w, map[string]any{"version": "3.4", "release": "1"})
		case "/api2/json/admin/datastore?":
			data(w, []map[string]any{{"store": "main", "comment": "Primary"}, {"store": "offsite"}})
		case "/api2/json/status/datastore-usage?":
			data(w, []map[string]any{{"store": "main", "total": 4 << 40, "used": 1 << 40, "avail": 3 << 40}, {"store": "offsite", "total": 8 << 40, "used": 2 << 40, "avail": 6 << 40}})
		case "/api2/json/admin/datastore/main/gc?":
			data(w, map[string]any{"pending-bytes": 5 << 30, "removed-bytes": 1 << 30})
		case "/api2/json/admin/datastore/main/namespace?":
			data(w, []map[string]any{{"ns": ""}, {"ns": "prod"}})
		case "/api2/json/admin/datastore/main/snapshots?":
			data(w, []map[string]any{
				{"backup-type": "vm", "backup-id": "100", "backup-time": 1760000000, "owner": "root@pam", "size": 10 << 30, "verification": map[string]any{"state": "ok"}},
				{"backup-type": "vm", "backup-id": "100", "backup-time": 1760086400, "owner": "root@pam", "size": 11 << 30, "protected": true},
			})
		case "/api2/json/admin/datastore/main/snapshots?ns=prod":
			data(w, []map[string]any{{"backup-type": "ct", "backup-id": "101", "backup-time": 1760000000, "size": 1 << 30, "verification": map[string]any{"state": "failed"}}})
		case "/api2/json/admin/datastore/offsite/gc?", "/api2/json/admin/datastore/offsite/namespace?", "/api2/json/admin/datastore/offsite/snapshots?":
			// The token may not read this datastore's contents.
			http.Error(w, `{"data":null}`, 403)
		case "/api2/json/admin/verify?":
			data(w, []map[string]any{{"id": "v-main", "store": "main", "schedule": "daily", "last-run-state": "OK", "last-run-endtime": 1760090000, "next-run": 1760176400}})
		case "/api2/json/admin/prune?":
			data(w, []map[string]any{})
		case "/api2/json/admin/sync?":
			http.Error(w, `{"data":null}`, 403)
		default:
			http.NotFound(w, r)
		}
	}))
	defer pbs.Close()
	sum := sha256.Sum256(pbs.Certificate().Raw)
	fingerprint := strings.ToUpper(hex.EncodeToString(sum[:]))
	for _, bad := range []map[string]any{
		{"name": "x", "url": "http://pbs:8007", "tokenId": "a@pbs!b", "tokenSecret": "s"},
		{"name": "x", "url": pbs.URL, "tokenId": "no-realm", "tokenSecret": "s"},
		{"name": "x", "url": pbs.URL, "tokenId": "a@pbs!b", "tokenSecret": "s", "fingerprint": "zz"},
		{"name": "x", "url": pbs.URL, "tokenId": "a@pbs!b"},
	} {
		f.call("POST", "/api/pbs", bad, 400)
	}
	id := idFrom(f.call("POST", "/api/pbs", map[string]any{"name": "backup-01", "url": pbs.URL, "tokenId": "wemanageit@pbs!audit",
		"tokenSecret": "00000000-1111-2222-3333-444444444444", "fingerprint": fingerprint}, 200))
	if listed := string(f.call("GET", "/api/pbs", nil, 200)); strings.Contains(listed, "00000000-1111") {
		t.Fatal("token secret listed")
	}
	f.call("GET", "/api/pbs/"+id+"/inventory", nil, 404)
	var inv struct {
		Version    string
		Datastores []struct {
			Name                                 string
			Total, Used, Available, PendingBytes int64
			Namespaces                           []struct {
				Name   string
				Groups []struct {
					Type, ID                                       string
					Count, Verified, Failed, Unverified, Protected int
				}
			}
		}
		Jobs    []struct{ Kind, ID, LastState string }
		Missing []string
	}
	json.Unmarshal(f.call("POST", "/api/pbs/"+id+"/discover", nil, 200), &inv)
	main := inv.Datastores[0]
	if inv.Version != "3.4-1" || len(inv.Datastores) != 2 || main.Name != "main" || main.Total != 4<<40 || main.PendingBytes != 5<<30 || len(main.Namespaces) != 2 {
		t.Fatalf("inventory %+v", inv)
	}
	if g := main.Namespaces[0].Groups[0]; g.Type != "vm" || g.ID != "100" || g.Count != 2 || g.Verified != 1 || g.Unverified != 1 || g.Protected != 1 {
		t.Fatalf("group %+v", g)
	}
	if g := main.Namespaces[1].Groups[0]; main.Namespaces[1].Name != "prod" || g.Failed != 1 {
		t.Fatalf("prod %+v", main.Namespaces[1])
	}
	if len(inv.Jobs) != 1 || inv.Jobs[0].Kind != "verify" || inv.Jobs[0].LastState != "OK" {
		t.Fatalf("jobs %+v", inv.Jobs)
	}
	if missing := strings.Join(inv.Missing, ","); !strings.Contains(missing, "/admin/datastore/offsite/gc") || !strings.Contains(missing, "/admin/sync") {
		t.Fatalf("missing %v", inv.Missing)
	}
	if writes != 0 {
		t.Fatalf("%d writes to a read-only server", writes)
	}
	// A different certificate is refused.
	f.call("PUT", "/api/pbs/"+id, map[string]any{"name": "backup-01", "url": pbs.URL, "tokenId": "wemanageit@pbs!audit", "fingerprint": strings.Repeat("ab", 32), "version": 1}, 200)
	if msg := string(f.call("POST", "/api/pbs/"+id+"/discover", nil, 502)); !strings.Contains(msg, "pinned fingerprint") {
		t.Fatal(msg)
	}
	f.call("DELETE", "/api/pbs/"+id, nil, 200)
}
