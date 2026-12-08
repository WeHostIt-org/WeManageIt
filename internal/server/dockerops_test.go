package server

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
)

// statsBody is an engine stats answer: two CPU readings, memory with
// reclaimable cache, two interfaces, cgroup v2 block I/O and processes.
const statsBody = `{"read":"2026-10-12T10:00:01Z",
 "cpu_stats":{"cpu_usage":{"total_usage":3000000000},"system_cpu_usage":20000000000,"online_cpus":2},
 "precpu_stats":{"cpu_usage":{"total_usage":2000000000},"system_cpu_usage":10000000000},
 "memory_stats":{"usage":300000000,"limit":1000000000,"stats":{"inactive_file":100000000}},
 "networks":{"eth0":{"rx_bytes":1000,"tx_bytes":2000,"rx_packets":10,"tx_packets":20},"eth1":{"rx_bytes":5,"tx_bytes":6,"rx_errors":1}},
 "blkio_stats":{"io_service_bytes_recursive":[{"op":"read","value":4096},{"op":"write","value":8192},{"op":"Read","value":4}]},
 "pids_stats":{"current":7}}`

func withStats(e *fakeEngine) *fakeEngine {
	e.Extra = func(w http.ResponseWriter, r *http.Request, path string, body []byte) bool {
		if r.Method == "GET" && strings.HasPrefix(path, "/containers/") && strings.HasSuffix(path, "/stats") {
			if strings.Contains(path, "broken") || e.find(strings.Split(path, "/")[2])["Name"] == "/broken" {
				w.WriteHeader(500)
				io.WriteString(w, `{"message":"cgroup gone"}`)
				return true
			}
			io.WriteString(w, statsBody)
			return true
		}
		if path == "/networks" {
			io.WriteString(w, `[{"Id":"p","Name":"podman","Driver":"bridge","Scope":"local","Containers":{}},{"Id":"a","Name":"apps","Driver":"bridge","Scope":"local","Containers":{}}]`)
			return true
		}
		return false
	}
	return e
}

// TestContainerOperations covers kill with signals, statistics for one and
// all containers, duplicating a container with its full configuration, and
// a Podman engine.
func TestContainerOperations(t *testing.T) {
	docker := withStats(newFakeEngine())
	f := newInfraFixture(t, "dockerops", docker)
	viewer := f.user("ops-viewer", "viewer")
	operator := f.user("ops-operator", "operator")
	base := "/api/environments/" + f.env

	create := func(name string, extra map[string]any) string {
		in := map[string]any{"name": name, "image": "nginx:1", "restart": "unless-stopped", "env": []string{"MODE=prod"}, "ports": []map[string]any{{"host": 8080, "container": 80, "protocol": "tcp", "bind": "0.0.0.0"}},
			"mounts": []map[string]any{{"type": "volume", "source": "data", "target": "/data"}}, "command": []string{}, "labels": map[string]string{"team": "web"}, "start": true}
		for k, v := range extra {
			in[k] = v
		}
		state, out := f.wait(f.call(f.admin, "POST", base+"/containers", in, 202))
		if state != "succeeded" {
			t.Fatalf("create %s: %s", name, out)
		}
		return docker.find(name)["Id"].(string)
	}
	web := create("web", map[string]any{"args": []string{"--memory", "256m", "--user", "1000"}})
	broken := create("broken", nil)
	// As if Compose had created it.
	docker.mu.Lock()
	docker.find("web")["Config"].(map[string]any)["Labels"].(map[string]any)["com.docker.compose.project"] = "shop"
	docker.mu.Unlock()

	// Kill: operators may; signals are checked.
	f.call(viewer, "POST", base+"/containers/"+web+"/kill", nil, 403)
	f.call(operator, "POST", base+"/containers/"+web+"/kill?signal=HUP%26rm", nil, 400)
	f.call(operator, "POST", base+"/containers/"+web+"/kill?signal=99", nil, 400)
	f.call(operator, "POST", base+"/containers/"+web+"/kill?signal=SIGHUP", nil, 200)
	if got := docker.seen("POST /containers/" + web + "/kill?signal=SIGHUP"); len(got) != 1 {
		t.Fatalf("signal not sent: %v", docker.seen("POST /containers/"+web+"/kill"))
	}
	f.call(operator, "POST", base+"/containers/"+broken+"/kill", nil, 200)
	f.call(operator, "POST", base+"/containers/"+broken+"/kill", nil, 502)

	// Statistics.
	var s struct {
		CPU, MemoryPercent                                                         float64
		MemoryUsed, MemoryLimit, NetworkRx, NetworkTx, BlockRead, BlockWrite, PIDs int64
		Networks                                                                   []struct{ Name string }
	}
	f.decode(f.call(viewer, "GET", base+"/containers/"+web+"/stats", nil, 200), &s)
	if s.CPU != 20 || s.MemoryUsed != 200000000 || s.MemoryPercent != 20 || s.NetworkRx != 1005 || s.NetworkTx != 2006 || s.BlockRead != 4100 || s.BlockWrite != 8192 || s.PIDs != 7 || len(s.Networks) != 2 || s.Networks[0].Name != "eth0" {
		t.Fatalf("stats %+v", s)
	}
	var all []struct {
		Name  string
		Stats *struct{ CPU float64 }
		Error string
	}
	f.decode(f.call(viewer, "GET", base+"/stats", nil, 200), &all)
	if len(all) != 2 {
		t.Fatalf("all stats %+v", all)
	}

	// Duplicate: the full configuration under a new name, out of its
	// Compose project, without host ports unless kept.
	f.call(operator, "POST", base+"/containers/"+web+"/duplicate", map[string]any{"name": "web-copy"}, 403)
	f.call(f.admin, "POST", base+"/containers/"+web+"/duplicate", map[string]any{"name": "web"}, 400)
	f.call(f.admin, "POST", base+"/containers/"+web+"/duplicate", map[string]any{"name": "bad name"}, 400)
	state, out := f.wait(f.call(f.admin, "POST", base+"/containers/"+web+"/duplicate", map[string]any{"name": "web-copy", "start": true}, 202))
	if state != "succeeded" {
		t.Fatalf("duplicate: %s", out)
	}
	cp := docker.find("web-copy")
	cfg, _ := json.Marshal(cp)
	for _, want := range []string{`"Memory":268435456`, `"User":"1000"`, `"MODE=prod"`, `"team":"web"`, `"RestartPolicy":{"Name":"unless-stopped"}`, `"Running":true`, `"Target":"/data"`} {
		if !strings.Contains(string(cfg), want) {
			t.Errorf("copy lacks %s: %s", want, cfg)
		}
	}
	if strings.Contains(string(cfg), "com.docker.compose.project") || strings.Contains(string(cfg), `"PortBindings"`) {
		t.Fatalf("copy kept Compose membership or host ports: %s", cfg)
	}
	state, _ = f.wait(f.call(f.admin, "POST", base+"/containers/"+web+"/duplicate", map[string]any{"name": "web-ports", "keepPorts": true}, 202))
	if b, _ := json.Marshal(docker.find("web-ports")); state != "succeeded" || !strings.Contains(string(b), `"8080"`) {
		t.Fatalf("keepPorts: %s %s", state, b)
	}
	// Restrictions apply to copies: a copy keeps the bind mount.
	host := create("host-src", map[string]any{"mounts": []map[string]any{{"type": "bind", "source": "/srv", "target": "/srv"}}})
	f.call(f.admin, "PUT", base+"/security", map[string]bool{"denyBindMounts": true}, 200)
	if b := f.call(f.admin, "POST", base+"/containers/"+host+"/duplicate", map[string]any{"name": "host-copy"}, 403); !strings.Contains(string(b), "bind mounts") {
		t.Fatalf("restricted copy: %s", b)
	}
	f.call(f.admin, "PUT", base+"/security", map[string]bool{}, 200)

	// A Podman engine is recognised, its default network is predefined and
	// its local sockets are accepted.
	docker.mu.Lock()
	docker.Version = `{"ApiVersion":"1.41","Version":"5.2.0","Components":[{"Name":"Podman Engine","Version":"5.2.0"}]}`
	docker.mu.Unlock()
	var health struct{ Engine, APIVersion string }
	f.decode(f.call(viewer, "GET", base+"/health", nil, 200), &health)
	if health.Engine != "Podman" || health.APIVersion != "1.41" {
		t.Fatalf("podman health %+v", health)
	}
	var nets []struct {
		Name       string
		Predefined bool
	}
	f.decode(f.call(viewer, "GET", base+"/networks", nil, 200), &nets)
	for _, n := range nets {
		if (n.Name == "podman") != n.Predefined {
			t.Fatalf("networks %+v", nets)
		}
	}
	f.call(f.admin, "DELETE", base+"/networks/podman", nil, 400)
	docker.mu.Lock()
	docker.Version = `{"ApiVersion":"1.40","Components":[{"Name":"Podman Engine","Version":"3.0.1"}]}`
	docker.mu.Unlock()
	// An engine changed outside WeManageIt shows at the next refresh of the
	// cached state (docs/CACHE.md); forget it to see the change now.
	f.app.State.Invalidate(f.ctx, f.env)
	if b := f.call(viewer, "GET", base+"/health", nil, 502); !strings.Contains(string(b), "Podman 3.4 or later") {
		t.Fatalf("old podman: %s", b)
	}
	var local struct{ ID string }
	f.decode(f.call(f.admin, "POST", "/api/environments", map[string]any{"name": "local-podman", "endpoint": "unix:///run/podman/podman.sock", "tags": []string{}}, 200), &local)
	f.call(f.admin, "POST", "/api/environments", map[string]any{"name": "rootless", "endpoint": "unix:///run/user/1000/podman/podman.sock", "tags": []string{}}, 200)
	f.call(f.admin, "POST", "/api/environments", map[string]any{"name": "other", "endpoint": "unix:///tmp/agent.sock", "tags": []string{}}, 400)

	// Git repositories deployed with their files need a place on the
	// server for them: an agent server or Core's local engine.
	repo := map[string]any{"name": "site", "url": "https://git.example.org/team/site.git", "provider": "generic", "branch": "main", "composePath": "deploy/compose.yaml", "environmentId": f.env, "project": "site", "repositoryFiles": true}
	if b := f.call(f.admin, "POST", "/api/git/repositories", repo, 400); !strings.Contains(string(b), "remote Docker connection") {
		t.Fatalf("remote engine: %s", b)
	}
	repo["environmentId"], repo["project"] = "", ""
	f.call(f.admin, "POST", "/api/git/repositories", repo, 400)
	repo["environmentId"], repo["project"] = local.ID, "site"
	f.call(f.admin, "POST", "/api/git/repositories", repo, 200)
	var repos []struct {
		Name            string
		RepositoryFiles bool
	}
	f.decode(f.call(f.admin, "GET", "/api/git/repositories", nil, 200), &repos)
	if len(repos) != 1 || !repos[0].RepositoryFiles {
		t.Fatalf("repositories %+v", repos)
	}
}
