package server

import (
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"wemanageit/internal/agent"
)

// fakeContainerEngine answers what container captures, restores and tests
// ask of Docker: one container, web, with a volume, and whatever restores
// create. Core's own requests carry an API version prefix.
func fakeContainerEngine(f *backupFixture) {
	data := filepath.Join(f.dir, "volumes", "appdata", "_data")
	os.MkdirAll(data, 0o755)
	os.WriteFile(filepath.Join(data, "orders.db"), []byte("42 orders"), 0o600)
	volumes := map[string]string{"appdata": data}
	containers := map[string]map[string]any{"web": {
		"Id": "c0ffee000001", "Name": "/web", "Image": "sha256:img1",
		"State":           map[string]any{"Running": true, "Status": "running"},
		"Config":          map[string]any{"Image": "shop:1.0", "Labels": map[string]any{}},
		"Mounts":          []map[string]any{{"Type": "volume", "Name": "appdata", "Source": data, "Destination": "/data", "Driver": "local", "RW": true}},
		"NetworkSettings": map[string]any{"Networks": map[string]any{}},
		"HostConfig":      map[string]any{"NetworkMode": "bridge"},
	}}
	version := regexp.MustCompile(`^/v[0-9.]+`)
	f.docker = func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		p := version.ReplaceAllString(r.URL.Path, "")
		parts := strings.Split(strings.Trim(p, "/"), "/")
		write := func(v any) { json.NewEncoder(w).Encode(v) }
		find := func(name string) map[string]any {
			for id, c := range containers {
				if id == name || c["Id"] == name || c["Name"] == "/"+name {
					return c
				}
			}
			return nil
		}
		switch {
		case p == "/version":
			write(map[string]string{"ApiVersion": "1.45"})
		case p == "/info":
			write(map[string]string{"Architecture": "x86_64"})
		case p == "/containers/json":
			list := []map[string]any{}
			for _, c := range containers {
				mounts := []map[string]any{}
				if m, ok := c["Mounts"].([]map[string]any); ok {
					mounts = m
				}
				list = append(list, map[string]any{"Id": c["Id"], "Names": []string{c["Name"].(string)}, "Image": "shop:1.0", "State": "running", "Mounts": mounts, "Ports": []any{}, "Labels": map[string]string{}})
			}
			write(list)
		case p == "/volumes" && r.Method == "GET":
			list := []map[string]string{}
			for name, mp := range volumes {
				list = append(list, map[string]string{"Name": name, "Driver": "local", "Mountpoint": mp})
			}
			write(map[string]any{"Volumes": list})
		case p == "/volumes/create":
			var body struct{ Name string }
			json.NewDecoder(r.Body).Decode(&body)
			mp := filepath.Join(f.dir, "volumes", body.Name, "_data")
			os.MkdirAll(mp, 0o755)
			volumes[body.Name] = mp
			write(map[string]string{"Name": body.Name, "Mountpoint": mp})
		case len(parts) == 2 && parts[0] == "volumes":
			if r.Method == "DELETE" {
				delete(volumes, parts[1])
				w.WriteHeader(204)
				return
			}
			if mp, ok := volumes[parts[1]]; ok {
				write(map[string]string{"Name": parts[1], "Mountpoint": mp})
				return
			}
			w.WriteHeader(404)
			write(map[string]string{"message": "no such volume"})
		case len(parts) == 3 && parts[0] == "images" && parts[2] == "json":
			write(map[string]any{"RepoDigests": []string{"registry.example/shop@sha256:abc"}, "Architecture": "amd64"})
		case p == "/containers/create":
			var body map[string]any
			json.NewDecoder(r.Body).Decode(&body)
			name := r.URL.Query().Get("name")
			if find(name) != nil {
				w.WriteHeader(409)
				write(map[string]string{"message": "name in use"})
				return
			}
			containers[name] = map[string]any{"Id": "new-" + name, "Name": "/" + name, "State": map[string]any{"Running": false, "Status": "created"}, "Config": map[string]any{}, "HostConfig": body["HostConfig"]}
			write(map[string]string{"Id": "new-" + name})
		case len(parts) == 3 && parts[0] == "containers" && parts[2] == "json":
			if c := find(parts[1]); c != nil {
				write(c)
				return
			}
			w.WriteHeader(404)
			write(map[string]string{"message": "No such container"})
		case len(parts) == 3 && parts[0] == "containers" && r.Method == "POST":
			c := find(parts[1])
			if c == nil {
				w.WriteHeader(404)
				return
			}
			switch parts[2] {
			case "start":
				c["State"].(map[string]any)["Running"] = true
			case "stop":
				c["State"].(map[string]any)["Running"] = false
			case "rename":
				c["Name"] = "/" + r.URL.Query().Get("name")
			}
			w.WriteHeader(204)
		case len(parts) == 2 && parts[0] == "containers" && r.Method == "DELETE":
			for id, c := range containers {
				if c["Id"] == parts[1] {
					delete(containers, id)
				}
			}
			w.WriteHeader(204)
		default:
			io.Copy(io.Discard, r.Body)
			w.WriteHeader(404)
			write(map[string]string{"message": "not faked: " + r.Method + " " + p})
		}
	}
}

// TestBackupContainerRecovery backs up a container with a container
// source, lists it as protected with its recovery points, reads its
// manifest, plans, reviews and runs a restore alongside, refuses replacing
// without the typed name, and tests restoring it.
func TestBackupContainerRecovery(t *testing.T) {
	f := newBackupFixture(t)
	f.mu.Lock()
	fakeContainerEngine(f)
	f.mu.Unlock()
	repo := idFrom(f.call("POST", "/api/backup-repositories", map[string]any{"name": "primary", "kind": "local", "config": map[string]any{"path": filepath.Join(f.dir, "primary")}, "password": "p"}, 200))
	source := map[string]any{"name": "web", "kind": "container", "container": "web", "consistency": "pause"}
	for _, bad := range []map[string]any{
		{"name": "web", "kind": "container", "container": "-bad"},
		{"name": "web", "kind": "container", "container": "web", "consistency": "freeze"},
		{"name": "web", "kind": "container", "container": "web", "consistency": "exec"},
		{"name": "web", "kind": "container", "container": "web", "consistency": "pause", "preExec": []string{"true"}},
	} {
		f.call("POST", "/api/backup-policies", map[string]any{"name": "bad", "environmentId": f.server, "enabled": true, "sources": []any{bad}, "destinations": []any{map[string]string{"repositoryId": repo}}}, 400)
	}
	policy := idFrom(f.call("POST", "/api/backup-policies", map[string]any{"name": "web", "environmentId": f.server, "enabled": true, "sources": []any{source}, "destinations": []any{map[string]string{"repositoryId": repo}}}, 200))
	if state, output := f.wait(f.call("POST", "/api/backup-policies/"+policy+"/run", nil, 202)); state != "succeeded" || !strings.Contains(output, "Pausing web for the copy") {
		t.Fatalf("%s:\n%s", state, output)
	}
	var items struct {
		Items []struct {
			Kind, Name, Host, LatestID string
			Points                     int
		}
	}
	json.Unmarshal(f.call("GET", "/api/backup-recovery/items", nil, 200), &items)
	if len(items.Items) != 1 || items.Items[0].Kind != "container" || items.Items[0].Name != "web" || items.Items[0].Host != "storage-01" || items.Items[0].Points != 1 {
		t.Fatalf("items %+v", items)
	}
	point := items.Items[0].LatestID
	var points struct {
		Points   []struct{ ID string }
		Selected *string
	}
	json.Unmarshal(f.call("GET", "/api/backup-recovery/timeline?kind=container&name=web&host=storage-01&at="+time.Now().UTC().Add(time.Minute).Format(time.RFC3339), nil, 200), &points)
	if len(points.Points) != 1 || points.Selected == nil || *points.Selected != point {
		t.Fatalf("points %+v", points)
	}
	json.Unmarshal(f.call("GET", "/api/backup-recovery/timeline?kind=container&name=web&host=storage-01&at=2000-01-01T00:00:00Z", nil, 200), &points)
	if points.Selected != nil {
		t.Fatal("a point before any backup")
	}
	var manifest struct {
		Kind     string
		Manifest map[string]any
	}
	json.Unmarshal(f.call("GET", "/api/backup-snapshots/"+point+"/manifest", nil, 200), &manifest)
	if manifest.Kind != "container" || manifest.Manifest["name"] != "web" || manifest.Manifest["inspect"] != nil {
		t.Fatalf("manifest %+v", manifest)
	}

	type plan struct {
		ID, Digest, Confirm, Status, Server string
		Container                           struct {
			Name      string
			Volumes   []struct{ Name string }
			Image     struct{ Action string }
			Conflicts []string
		}
	}
	var p plan
	json.Unmarshal(f.call("POST", "/api/backup-recovery/container/plan", map[string]any{"snapshotId": point, "mode": "alongside", "name": "web-restored"}, 200), &p)
	if p.Status != "planned" || p.Confirm != "" || p.Container.Name != "web-restored" || len(p.Container.Volumes) != 1 || p.Container.Image.Action != "present" || len(p.Container.Conflicts) != 0 {
		t.Fatalf("plan %+v", p)
	}
	f.call("POST", "/api/backup-recovery/plans/"+p.ID+"/run", map[string]string{"digest": "not-the-plan"}, 409)
	state, output := f.wait(f.call("POST", "/api/backup-recovery/plans/"+p.ID+"/run", map[string]string{"digest": p.Digest}, 202))
	if state != "succeeded" || !strings.Contains(output, "Restored container web-restored") {
		t.Fatalf("%s:\n%s", state, output)
	}
	if b, _ := os.ReadFile(filepath.Join(f.dir, "volumes", p.Container.Volumes[0].Name, "_data", "orders.db")); string(b) != "42 orders" {
		t.Fatalf("restored volume holds %q", b)
	}
	json.Unmarshal(f.call("GET", "/api/backup-recovery/plans/"+p.ID, nil, 200), &p)
	if p.Status != "restored" {
		t.Fatalf("plan after the run %+v", p)
	}
	f.call("POST", "/api/backup-recovery/plans/"+p.ID+"/run", map[string]string{"digest": p.Digest}, 409)

	// Replacing names the container to type; the plan refuses without it.
	json.Unmarshal(f.call("POST", "/api/backup-recovery/container/plan", map[string]any{"snapshotId": point, "mode": "replace"}, 200), &p)
	if p.Confirm != "web" {
		t.Fatalf("replace plan %+v", p)
	}
	f.call("POST", "/api/backup-recovery/plans/"+p.ID+"/run", map[string]string{"digest": p.Digest, "confirm": "wrong"}, 400)
	f.call("POST", "/api/backup-recovery/container/plan", map[string]any{"snapshotId": point, "mode": "sideways"}, 400)

	// A restore test runs it without a network and removes it.
	state, output = f.wait(f.call("POST", "/api/backup-snapshots/"+point+"/container-test", map[string]any{"window": 5}, 202))
	if state != "succeeded" || !strings.Contains(output, "Restore test passed") || !strings.Contains(output, "Removed the test container") {
		t.Fatalf("%s:\n%s", state, output)
	}
	var tests []struct{ Status string }
	json.Unmarshal(f.call("GET", "/api/backup-restore-tests?snapshot="+point, nil, 200), &tests)
	if len(tests) != 1 || tests[0].Status != "passed" {
		t.Fatalf("tests %+v", tests)
	}
	// Coverage counts the container source and its passed test.
	var coverage struct {
		Servers []struct {
			Resources []struct{ Kind, Name, Status string }
		}
	}
	json.Unmarshal(f.call("GET", "/api/backup-coverage", nil, 200), &coverage)
	found := false
	for _, r := range coverage.Servers[0].Resources {
		if r.Kind == "container" && r.Name == "web" {
			found = true
			if r.Status != "protected" {
				t.Fatalf("web is %s: %+v", r.Status, coverage)
			}
		}
	}
	if !found {
		t.Fatalf("coverage %+v", coverage)
	}
}

// TestBackupMachineRecovery images the agent's view of a machine, lists it,
// and checks that bare-metal plans need a recovery environment.
func TestBackupMachineRecovery(t *testing.T) {
	root := filepath.Join(t.TempDir(), "host")
	for name, content := range map[string]string{
		"proc/1/mounts": "/dev/vda1 / ext4 rw 0 0\nproc /proc proc rw 0 0\n",
		"etc/hostname":  "storage-01\n",
		"etc/fstab":     "UUID=root-uuid / ext4 defaults 0 1\n",
		"srv/data.txt":  "important",
	} {
		p := filepath.Join(root, filepath.FromSlash(name))
		os.MkdirAll(filepath.Dir(p), 0o755)
		os.WriteFile(p, []byte(content), 0o644)
	}
	f := newBackupFixture(t, func(c *agent.Config) { c.HostRoot, c.MachineBackups = root, true })
	repo := idFrom(f.call("POST", "/api/backup-repositories", map[string]any{"name": "primary", "kind": "local", "config": map[string]any{"path": filepath.Join(f.dir, "primary")}, "password": "p"}, 200))
	f.call("POST", "/api/backup-policies", map[string]any{"name": "bad", "environmentId": f.server, "enabled": true, "sources": []any{map[string]any{"name": "m", "kind": "machine", "mode": "block"}}, "destinations": []any{map[string]string{"repositoryId": repo}}}, 400)
	policy := idFrom(f.call("POST", "/api/backup-policies", map[string]any{"name": "machine", "environmentId": f.server, "enabled": true,
		"sources": []any{map[string]any{"name": "machine", "kind": "machine"}}, "destinations": []any{map[string]string{"repositoryId": repo}}}, 200))
	state, output := f.wait(f.call("POST", "/api/backup-policies/"+policy+"/run", nil, 202))
	if state != "succeeded" && !strings.Contains(output, "Machine images need a Linux server") {
		t.Fatalf("%s:\n%s", state, output)
	}
	if state != "succeeded" {
		t.Skip("machine images need a Linux agent")
	}
	var items struct {
		Items []struct{ Kind, Name, Mode, LatestID string }
	}
	json.Unmarshal(f.call("GET", "/api/backup-recovery/items", nil, 200), &items)
	if len(items.Items) != 1 || items.Items[0].Kind != "machine" || items.Items[0].Name != "storage-01" || items.Items[0].Mode != "filesystem" {
		t.Fatalf("items %+v", items)
	}
	point := items.Items[0].LatestID
	var manifest struct{ Manifest map[string]any }
	json.Unmarshal(f.call("GET", "/api/backup-snapshots/"+point+"/manifest", nil, 200), &manifest)
	if manifest.Manifest["hostname"] != "storage-01" {
		t.Fatalf("manifest %+v", manifest)
	}
	// The machine's own agent cannot rebuild it; a missing mapping is refused.
	f.call("POST", "/api/backup-recovery/machine/plan", map[string]any{"snapshotId": point, "environmentId": f.server, "disks": map[string]string{"/dev/vda": "/dev/sdb"}}, 400)
	f.call("POST", "/api/backup-recovery/machine/plan", map[string]any{"snapshotId": point, "environmentId": f.server, "disks": map[string]string{}}, 400)
	// A container plan of a machine image is refused.
	f.call("POST", "/api/backup-recovery/container/plan", map[string]any{"snapshotId": point, "mode": "alongside"}, 400)
}
