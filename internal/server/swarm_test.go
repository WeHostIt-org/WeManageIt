package server

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// swarmFixture is a Core with a three-manager Swarm (two of whose
// managers are connected as servers) and a worker.
type swarmFixture struct {
	*infraFixture
	s        *fakeSwarm
	a, b     *swarmManager
	envA     string
	envB     string
	swarm    string
	viewer   *http.Client
	operator *http.Client
}

func newSwarmFixture(t *testing.T, before ...func(*App)) *swarmFixture {
	s := newFakeSwarm("cluster-one")
	s.addNode("m1", "manager-1", "manager", "ready", true)
	s.addNode("m2", "manager-2", "manager", "ready", false)
	s.addNode("m3", "manager-3", "manager", "ready", false)
	s.addNode("w1", "worker-1", "worker", "ready", false)
	a, b := &swarmManager{s: s, node: "m1"}, &swarmManager{s: s, node: "m2"}
	f := newInfraFixture(t, "swarm", a, before...)
	other := httptest.NewTLSServer(b)
	t.Cleanup(other.Close)
	sf := &swarmFixture{infraFixture: f, s: s, a: a, b: b, envA: f.env, envB: f.addEngine("engine-b", other.URL)}
	sf.viewer = f.user("swarm-viewer", "viewer")
	sf.operator = f.user("swarm-operator", "operator")
	var saved struct{ Swarm struct{ ID string } }
	f.decode(f.call(f.admin, "POST", "/api/swarms", map[string]any{"name": "Production", "managers": []string{sf.envA, sf.envB}}, 201), &saved)
	sf.swarm = saved.Swarm.ID
	return sf
}

func (f *swarmFixture) path(rest string) string { return "/api/swarms/" + f.swarm + rest }

// TestSwarmConnectionsHealthAndNodes covers WMI-0063–0066 and WMI-0082:
// connecting Swarms through their managers, failing over between them,
// health with alerts, and node management.
func TestSwarmConnectionsHealthAndNodes(t *testing.T) {
	f := newSwarmFixture(t)
	type swarmRow struct {
		ID, Name, ClusterID, Health string
		Version                     int
		Managers                    []struct{ EnvironmentID, Name string }
	}
	var list []swarmRow
	f.decode(f.call(f.viewer, "GET", "/api/swarms", nil, 200), &list)
	if len(list) != 1 || list[0].ClusterID != "cluster-one" || len(list[0].Managers) != 2 || list[0].Managers[0].EnvironmentID != f.envA || list[0].Health != "unknown" {
		t.Fatalf("list %+v", list)
	}

	// Validation: viewers cannot connect; managers must be reachable
	// managers of one Swarm; a Swarm is connected once.
	f.call(f.viewer, "POST", "/api/swarms", map[string]any{"name": "Other", "managers": []string{f.envA}}, 403)
	f.call(f.admin, "POST", "/api/swarms", map[string]any{"name": "Again", "managers": []string{f.envB}}, 409)
	f.call(f.admin, "POST", "/api/swarms", map[string]any{"name": "Production", "managers": []string{}}, 400)
	f.call(f.admin, "POST", "/api/swarms", map[string]any{"name": "Dup", "managers": []string{f.envA, f.envA}}, 400)
	worker := &swarmManager{s: f.s, node: "w1", worker: true}
	ws := httptest.NewTLSServer(worker)
	defer ws.Close()
	envW := f.addEngine("worker", ws.URL)
	if msg := string(f.call(f.admin, "POST", "/api/swarms", map[string]any{"name": "Workers", "managers": []string{envW}}, 400)); !strings.Contains(msg, "worker") {
		t.Fatal(msg)
	}
	foreign := &swarmManager{s: f.s, node: "x1", cluster: "cluster-two"}
	fs := httptest.NewTLSServer(foreign)
	defer fs.Close()
	envF := f.addEngine("foreign", fs.URL)
	if msg := string(f.call(f.admin, "POST", "/api/swarms", map[string]any{"name": "Mixed", "managers": []string{f.envA, envF}}, 400)); !strings.Contains(msg, "different Swarm") {
		t.Fatal(msg)
	}
	// A second Swarm connects on its own.
	var second struct {
		Swarm    struct{ ID string }
		Warnings []string
	}
	f.decode(f.call(f.admin, "POST", "/api/swarms", map[string]any{"name": "Staging", "managers": []string{envF}}, 201), &second)
	// Changing the managers to another Swarm's is refused.
	f.call(f.admin, "PUT", "/api/swarms/"+second.Swarm.ID, map[string]any{"name": "Staging", "managers": []string{f.envA}, "version": 1}, 409)
	f.call(f.admin, "PUT", "/api/swarms/"+second.Swarm.ID, map[string]any{"name": "Staging 2", "managers": []string{envF}, "version": 9}, 409)
	f.call(f.admin, "PUT", "/api/swarms/"+second.Swarm.ID, map[string]any{"name": "Staging 2", "managers": []string{envF}, "version": 1}, 200)
	f.call(f.viewer, "DELETE", "/api/swarms/"+second.Swarm.ID, nil, 403)
	f.call(f.admin, "DELETE", "/api/swarms/"+second.Swarm.ID, nil, 200)

	// Health: healthy, then degraded with a down worker (warning alert),
	// then failing over to the second manager while the first is down.
	type health struct {
		State, Summary, Via string
		Problems            []string
		Quorum              bool
		Nodes               struct{ Total, Ready, Down, Managers, ManagersReachable int }
		Managers            []struct {
			Name      string
			Reachable bool
			Leader    bool
		}
	}
	var h health
	f.decode(f.call(f.viewer, "GET", f.path("/health"), nil, 200), &h)
	if h.State != "healthy" || !h.Quorum || h.Nodes.Total != 4 || h.Nodes.Managers != 3 || h.Via != "engine" || !h.Managers[0].Leader {
		t.Fatalf("healthy %+v", h)
	}
	alert := func() (level string, open bool) {
		f.t.Helper()
		err := f.app.Alerts.DB.QueryRow(f.ctx, `SELECT level,resolved_at IS NULL FROM alerts WHERE key=$1 ORDER BY id DESC LIMIT 1`, "swarm:"+f.swarm).Scan(&level, &open)
		if err != nil {
			return "", false
		}
		return level, open
	}
	if _, open := alert(); open {
		t.Fatal("alert while healthy")
	}
	f.s.mu.Lock()
	f.s.nodes["w1"]["Status"].(map[string]any)["State"] = "down"
	f.s.mu.Unlock()
	f.decode(f.call(f.viewer, "GET", f.path("/health"), nil, 200), &h)
	if h.State != "degraded" || !strings.Contains(h.Summary, "worker-1 is down") {
		t.Fatalf("degraded %+v", h)
	}
	if level, open := alert(); level != "warning" || !open {
		t.Fatalf("alert %s %v", level, open)
	}
	f.a.down.Store(true)
	f.decode(f.call(f.viewer, "GET", f.path("/health"), nil, 200), &h)
	if h.Via != "engine-b" || h.Managers[0].Reachable || !h.Managers[1].Reachable || h.State != "degraded" {
		t.Fatalf("failover %+v", h)
	}
	// Losing quorum is down, and critical.
	f.s.mu.Lock()
	for _, id := range []string{"m1", "m3"} {
		f.s.nodes[id]["ManagerStatus"].(map[string]any)["Reachability"] = "unreachable"
	}
	f.s.mu.Unlock()
	f.decode(f.call(f.viewer, "GET", f.path("/health"), nil, 200), &h)
	if h.State != "down" || h.Quorum || !strings.Contains(h.Summary, "quorum") {
		t.Fatalf("quorum %+v", h)
	}
	if level, open := alert(); level != "critical" || !open {
		t.Fatalf("alert %s %v", level, open)
	}
	// No manager at all: down, and every request says why.
	f.b.down.Store(true)
	f.decode(f.call(f.viewer, "GET", f.path("/health"), nil, 200), &h)
	if h.State != "down" || h.Summary != "No manager server is reachable" {
		t.Fatalf("down %+v", h)
	}
	if msg := string(f.call(f.viewer, "GET", f.path("/nodes"), nil, 502)); !strings.Contains(msg, "No manager of this Swarm is reachable") {
		t.Fatal(msg)
	}
	// Recovery resolves the alert, also through the background check.
	f.a.down.Store(false)
	f.b.down.Store(false)
	f.s.mu.Lock()
	for _, id := range []string{"m1", "m3"} {
		f.s.nodes[id]["ManagerStatus"].(map[string]any)["Reachability"] = "reachable"
	}
	f.s.nodes["w1"]["Status"].(map[string]any)["State"] = "ready"
	f.s.mu.Unlock()
	f.app.Swarm.CheckAll(f.ctx)
	if _, open := alert(); open {
		t.Fatal("alert still open")
	}
	f.decode(f.call(f.viewer, "GET", "/api/swarms/"+f.swarm, nil, 200), &list[0])
	if list[0].Health != "healthy" {
		t.Fatalf("recorded %+v", list[0])
	}

	// Nodes: list, inspect, drain, label, promote, remove.
	type node struct {
		ID, Hostname, Role, Availability, State string
		Leader, Via                             bool
		Labels                                  map[string]string
	}
	var nodes []node
	f.decode(f.call(f.viewer, "GET", f.path("/nodes"), nil, 200), &nodes)
	if len(nodes) != 4 || nodes[0].Hostname != "manager-1" || !nodes[0].Leader || !nodes[0].Via || nodes[3].Role != "worker" {
		t.Fatalf("nodes %+v", nodes)
	}
	f.call(f.viewer, "GET", f.path("/nodes/worker-1"), nil, 200)
	f.call(f.viewer, "GET", f.path("/nodes/bad%20name"), nil, 400)
	f.call(f.operator, "PUT", f.path("/nodes/w1"), map[string]any{"availability": "drain"}, 403)
	f.call(f.admin, "PUT", f.path("/nodes/w1"), map[string]any{"availability": "sideways"}, 400)
	f.call(f.admin, "PUT", f.path("/nodes/w1"), map[string]any{"availability": "drain", "labels": map[string]string{"zone": "a"}}, 200)
	f.call(f.admin, "PUT", f.path("/nodes/m1"), map[string]any{"role": "worker"}, 409)
	f.call(f.admin, "PUT", f.path("/nodes/w1"), map[string]any{"role": "manager"}, 200)
	f.decode(f.call(f.viewer, "GET", f.path("/nodes"), nil, 200), &nodes)
	for _, n := range nodes {
		if n.ID == "w1" && (n.Availability != "drain" || n.Labels["zone"] != "a" || n.Role != "manager") {
			t.Fatalf("updated %+v", n)
		}
	}
	if msg := string(f.call(f.admin, "DELETE", f.path("/nodes/w1"), nil, 409)); !strings.Contains(msg, "Demote") {
		t.Fatal(msg)
	}
	f.call(f.admin, "PUT", f.path("/nodes/w1"), map[string]any{"role": "worker"}, 200)
	if msg := string(f.call(f.admin, "DELETE", f.path("/nodes/w1"), nil, 409)); !strings.Contains(msg, "still up") {
		t.Fatal(msg)
	}
	f.call(f.admin, "DELETE", f.path("/nodes/w1?force=1"), nil, 200)

	// Join commands are for administrators and audited.
	f.call(f.viewer, "GET", f.path("/join"), nil, 403)
	var join struct{ Worker, Manager string }
	f.decode(f.call(f.admin, "GET", f.path("/join"), nil, 200), &join)
	if join.Worker != "docker swarm join --token SWMTKN-1-worker 10.0.0.1:2377" || !strings.Contains(join.Manager, "SWMTKN-1-manager") {
		t.Fatalf("join %+v", join)
	}
	var audits int
	f.app.Alerts.DB.QueryRow(f.ctx, `SELECT count(*) FROM audit WHERE action LIKE 'swarm.%' AND outcome='success'`).Scan(&audits)
	if audits < 9 {
		t.Fatalf("audits %d", audits)
	}
}
