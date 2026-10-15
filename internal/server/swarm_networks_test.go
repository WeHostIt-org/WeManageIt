package server

import (
	"strings"
	"testing"
)

// TestSwarmNetworksAndVolumes covers WMI-0425 and WMI-0426: overlay
// networks with the services using them, and CSI cluster volumes.
func TestSwarmNetworksAndVolumes(t *testing.T) {
	f := newSwarmFixture(t)
	f.s.mu.Lock()
	f.s.networks["ing"] = map[string]any{"Id": "ing", "Name": "ingress", "Driver": "overlay", "Scope": "swarm", "Ingress": true, "IPAM": map[string]any{"Config": []any{map[string]any{"Subnet": "10.0.0.0/24", "Gateway": "10.0.0.1"}}}}
	f.s.networks["br"] = map[string]any{"Id": "br", "Name": "bridge", "Driver": "bridge", "Scope": "local"}
	f.s.mu.Unlock()
	base := f.path("/networks")
	f.call(f.viewer, "POST", base, map[string]any{"name": "backend"}, 403)
	for _, bad := range []map[string]any{
		{"name": "ingress"},
		{"name": "bad name"},
		{"name": "backend", "subnets": []map[string]string{{"subnet": "10.1.0.0"}}},
		{"name": "backend", "subnets": []map[string]string{{"subnet": "10.1.0.0/24", "gateway": "10.2.0.1"}}},
		{"name": "backend", "driver": "Bad Driver"},
	} {
		f.call(f.admin, "POST", base, bad, 400)
	}
	f.call(f.admin, "POST", base, map[string]any{"name": "backend", "attachable": true, "encrypted": true, "subnets": []map[string]string{{"subnet": "10.20.0.0/24", "gateway": "10.20.0.1"}}, "labels": map[string]string{"team": "shop"}}, 201)
	f.call(f.admin, "POST", base, map[string]any{"name": "backend"}, 409)
	created := f.s.seen("POST /networks/create")[0]
	for _, want := range []string{`"Driver":"overlay"`, `"Scope":"swarm"`, `"Attachable":true`, `"encrypted":""`, `"Subnet":"10.20.0.0/24"`, `"team":"shop"`} {
		if !strings.Contains(created, want) {
			t.Fatalf("create lacks %s: %s", want, created)
		}
	}
	f.call(f.admin, "POST", f.path("/services"), map[string]any{"name": "api", "image": "shop/api:1", "networks": []map[string]any{{"target": "backend"}},
		"ports":  []map[string]any{{"target": 80, "published": 8080}},
		"mounts": []map[string]any{{"type": "volume", "source": "uploads", "target": "/uploads"}, {"type": "cluster", "source": "pgdata", "target": "/var/lib/postgresql"}}}, 201)
	type network struct {
		Name, Driver                   string
		Attachable, Encrypted, Ingress bool
		Subnets                        []struct{ Subnet, Gateway string }
		Services                       []string
	}
	var list []network
	f.decode(f.call(f.viewer, "GET", base, nil, 200), &list)
	if len(list) != 2 || !list[0].Ingress || list[0].Services[0] != "api" || list[1].Name != "backend" || !list[1].Encrypted || !list[1].Attachable || list[1].Services[0] != "api" || list[1].Subnets[0].Gateway != "10.20.0.1" {
		t.Fatalf("networks %+v", list)
	}
	f.call(f.viewer, "GET", base+"/backend", nil, 200)
	f.call(f.admin, "DELETE", base+"/ingress", nil, 400)
	f.call(f.admin, "DELETE", base+"/bridge", nil, 400)
	f.s.mu.Lock()
	for _, n := range f.s.networks {
		if n["Name"] == "backend" {
			n["InUse"] = true
		}
	}
	f.s.mu.Unlock()
	if msg := string(f.call(f.admin, "DELETE", base+"/backend", nil, 409)); !strings.Contains(msg, "Detach the services") {
		t.Fatal(msg)
	}
	f.s.mu.Lock()
	for _, n := range f.s.networks {
		n["InUse"] = false
	}
	f.s.mu.Unlock()
	f.call(f.viewer, "DELETE", base+"/backend", nil, 403)
	f.call(f.admin, "DELETE", base+"/backend", nil, 200)

	// Cluster volumes.
	volumes := f.path("/volumes")
	f.call(f.viewer, "POST", volumes, map[string]any{"name": "pgdata", "driver": "csi-nfs"}, 403)
	for _, bad := range []map[string]any{
		{"name": "pgdata", "driver": ""},
		{"name": "pgdata", "driver": "csi-nfs", "scope": "everywhere"},
		{"name": "pgdata", "driver": "csi-nfs", "sharing": "some"},
		{"name": "pgdata", "driver": "csi-nfs", "requiredBytes": 10, "limitBytes": 5},
	} {
		f.call(f.admin, "POST", volumes, bad, 400)
	}
	f.call(f.admin, "POST", volumes, map[string]any{"name": "pgdata", "driver": "csi-nfs", "group": "db", "scope": "multi", "sharing": "onewriter", "requiredBytes": 1 << 30, "limitBytes": 10 << 30, "options": map[string]string{"server": "nfs.lan"}}, 201)
	if req := f.s.seen("POST /volumes/create")[0]; !strings.Contains(req, `"Scope":"multi"`) || !strings.Contains(req, `"Sharing":"onewriter"`) || !strings.Contains(req, `"Group":"db"`) || !strings.Contains(req, `"LimitBytes":10737418240`) || !strings.Contains(req, `"server":"nfs.lan"`) {
		t.Fatalf("volume create %s", req)
	}
	var vols struct {
		Cluster []struct {
			Name, Driver, Group, Scope, Sharing, Availability string
			Services                                          []string
			Published                                         []struct{ Node, State string }
		}
		Local []struct {
			Name     string
			Services []string
		}
		Supported bool
	}
	f.decode(f.call(f.viewer, "GET", volumes, nil, 200), &vols)
	if !vols.Supported || len(vols.Cluster) != 1 || vols.Cluster[0].Services[0] != "api" || vols.Cluster[0].Published[0].Node != "worker-1" || vols.Cluster[0].Availability != "active" ||
		len(vols.Local) != 1 || vols.Local[0].Name != "uploads" || vols.Local[0].Services[0] != "api" {
		t.Fatalf("volumes %+v", vols)
	}
	if msg := string(f.call(f.admin, "DELETE", volumes+"/pgdata", nil, 409)); !strings.Contains(msg, "Drain") {
		t.Fatal(msg)
	}
	f.call(f.admin, "PUT", volumes+"/pgdata", map[string]string{"availability": "sideways"}, 400)
	f.call(f.viewer, "PUT", volumes+"/pgdata", map[string]string{"availability": "drain"}, 403)
	f.call(f.admin, "PUT", volumes+"/pgdata", map[string]string{"availability": "drain"}, 200)
	f.decode(f.call(f.viewer, "GET", volumes, nil, 200), &vols)
	if vols.Cluster[0].Availability != "drain" || vols.Cluster[0].Sharing != "onewriter" {
		t.Fatalf("drained %+v", vols.Cluster)
	}
	f.call(f.admin, "DELETE", volumes+"/pgdata", nil, 200)
	f.call(f.admin, "DELETE", volumes+"/pgdata", nil, 404)
}
