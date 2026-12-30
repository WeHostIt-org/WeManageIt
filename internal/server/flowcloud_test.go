package server

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"wemanageit/internal/platform"
)

// hetznerAccount is a small Hetzner Cloud account for whole-server tests;
// the cloud package's own tests hold the full one.
type hetznerAccount struct {
	t       *testing.T
	mu      sync.Mutex
	servers map[int]map[string]any
	images  []any
	next    int
	calls   []string
}

func (h *hetznerAccount) RoundTrip(r *http.Request) (*http.Response, error) {
	rec := httptest.NewRecorder()
	h.answer(rec, r)
	res := rec.Result()
	res.Request = r
	return res, nil
}

func (h *hetznerAccount) answer(w http.ResponseWriter, r *http.Request) {
	h.mu.Lock()
	defer h.mu.Unlock()
	path := strings.TrimPrefix(r.URL.Path, "/v1")
	if r.URL.Host != "api.hetzner.cloud" {
		h.t.Errorf("a request left for %s", r.URL.Host)
	}
	h.calls = append(h.calls, r.Method+" "+path)
	var in map[string]any
	if r.Body != nil {
		raw, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(raw, &in)
	}
	w.Header().Set("Content-Type", "application/json")
	send := func(v any) { _ = json.NewEncoder(w).Encode(v) }
	file := func(name string) {
		b, err := os.ReadFile("../modules/cloud/testdata/hetzner_" + name + ".json")
		if err != nil {
			h.t.Error(err)
		}
		_, _ = w.Write(b)
	}
	if r.Method == "GET" {
		switch path {
		case "/server_types", "/locations", "/pricing":
			file(path[1:])
			return
		case "/images":
			if r.URL.Query().Get("type") == "snapshot" {
				send(map[string]any{"images": h.images})
				return
			}
			file("images")
			return
		case "/servers":
			k, v, _ := strings.Cut(r.URL.Query().Get("label_selector"), "=")
			list := []any{}
			for _, s := range h.servers {
				if l, _ := s["labels"].(map[string]any); k == "" || l[k] == v {
					list = append(list, s)
				}
			}
			send(map[string]any{"servers": list})
			return
		case "/volumes", "/primary_ips", "/floating_ips", "/firewalls", "/networks", "/ssh_keys":
			send(map[string]any{path[1:]: []any{}})
			return
		}
	}
	if r.Method == "POST" && path == "/servers" {
		h.next++
		s := map[string]any{"id": h.next, "name": in["name"], "status": "running", "created": time.Now().UTC().Format(time.RFC3339), "server_type": map[string]any{"name": in["server_type"], "cores": 2, "memory": 4.0, "disk": 40},
			"location": map[string]any{"name": in["location"]}, "image": map[string]any{"name": in["image"]}, "labels": in["labels"], "protection": map[string]any{"delete": false}, "volumes": []int{},
			"public_net": map[string]any{"ipv4": map[string]any{"ip": "203.0.113." + strconv.Itoa(h.next)}}}
		h.servers[h.next] = s
		w.WriteHeader(201)
		send(map[string]any{"server": s, "action": map[string]any{"id": 1, "status": "success"}})
		return
	}
	parts := strings.Split(strings.Trim(path, "/"), "/")
	id := 0
	if len(parts) > 1 && parts[0] == "servers" {
		id, _ = strconv.Atoi(parts[1])
	}
	s := h.servers[id]
	switch {
	case s == nil:
		w.WriteHeader(404)
		send(map[string]any{"error": map[string]any{"code": "not_found", "message": "not found"}})
	case r.Method == "GET":
		send(map[string]any{"server": s})
	case r.Method == "DELETE":
		delete(h.servers, id)
		send(map[string]any{"action": map[string]any{"id": 2, "status": "success"}})
	case len(parts) == 4:
		switch parts[3] {
		case "shutdown":
			s["status"] = "off"
		case "poweron":
			s["status"] = "running"
		case "change_type":
			s["server_type"] = map[string]any{"name": in["server_type"], "cores": 4, "memory": 8.0, "disk": 40}
		case "create_image":
			h.images = append(h.images, map[string]any{"id": 900 + len(h.images), "type": "snapshot", "status": "available", "description": in["description"], "labels": in["labels"], "image_size": 2.0, "created": time.Now().UTC().Format(time.RFC3339),
				"created_from": map[string]any{"id": id, "name": s["name"]}})
		}
		w.WriteHeader(201)
		send(map[string]any{"action": map[string]any{"id": 3, "status": "success"}})
	default:
		w.WriteHeader(404)
	}
}

func (h *hetznerAccount) count(call string) (n int) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, c := range h.calls {
		if c == call {
			n++
		}
	}
	return n
}

// TestFlowCloud runs the Cloud nodes through the whole server: a create, a
// resize and a destroy each ask one administrator other than the starter,
// and are made exactly once; a change that differs from what was approved
// is refused; and a server's own Flow runs when its agent enrolled and
// before it is destroyed.
func TestFlowCloud(t *testing.T) {
	h := &hetznerAccount{t: t, servers: map[int]map[string]any{}, next: 10}
	f := newIncidentFixtureWith(t, func(app *App) {
		app.Jobs.PollInterval = 50 * time.Millisecond
		app.Cloud.Client = &http.Client{Transport: h}
	})
	workerCtx, stop := context.WithCancel(context.Background())
	workerDone, resumeDone := make(chan struct{}), make(chan struct{})
	go func() { defer close(workerDone); _ = f.app.Jobs.Run(workerCtx) }()
	go func() { defer close(resumeDone); f.app.Flows.RunResumes(workerCtx) }()
	defer func() { stop(); <-workerDone; <-resumeDone }()

	// A second administrator answers; the first holds the destroy right.
	jar, _ := cookiejar.New(nil)
	second := &http.Client{Jar: jar}
	f.call(f.admin, "POST", "/api/users", map[string]string{"username": "inc-second", "password": "inc-second-password", "role": "admin"}, 201)
	f.call(second, "POST", "/api/auth/login", map[string]string{"username": "inc-second", "password": "inc-second-password"}, 200)
	var role, me struct{ ID string }
	f.decode(f.call(f.admin, "POST", "/api/iam/roles", map[string]any{"name": "Cloud", "rights": []string{"cloud.read", "cloud.provision", "cloud.destroy"}}, 200), &role)
	f.decode(f.call(f.admin, "GET", "/api/me", nil, 200), &me)
	f.call(second, "POST", "/api/iam/roles/"+role.ID+"/assignments", map[string]any{"principal": "user:" + me.ID}, 200)

	// New servers are told where Core is.
	if _, err := f.app.Proxmox.DB.Exec(f.ctx, `UPDATE auth_settings SET public_url='https://core.invalid'`); err != nil {
		t.Fatal(err)
	}
	var conn struct{ ID string }
	f.decode(f.call(f.admin, "POST", "/api/cloud/providers", map[string]any{"name": "Main", "provider": "hetzner", "token": strings.Repeat("t", 64), "sync": true, "actions": true, "destroy": true,
		"maxServers": 5, "maxVcpus": 8, "maxMemoryGb": 16, "maxMonthly": "60"}, 201), &conn)
	f.call(f.admin, "POST", "/api/cloud/providers/"+conn.ID+"/refresh", nil, 200)

	type ref struct {
		ID      string
		Version int
	}
	type node struct {
		typ    string
		params map[string]any
	}
	flow := func(name string, nodes ...node) ref {
		t.Helper()
		list := []any{map[string]any{"id": "start", "name": "start", "type": "trigger.manual", "position": []float64{0, 0}}}
		edges, before := []any{}, "start"
		for i, n := range nodes {
			id := "n" + strconv.Itoa(i)
			list = append(list, map[string]any{"id": id, "name": id, "type": n.typ, "position": []float64{0, 0}, "parameters": n.params})
			edges = append(edges, map[string]any{"id": "e" + id, "source": before, "sourceHandle": "", "target": id})
			before = id
		}
		var out ref
		f.decode(f.call(f.admin, "POST", "/api/flows", map[string]any{"name": name, "kind": "graph", "graph": map[string]any{"nodes": list, "edges": edges}}, 200), &out)
		f.decode(f.call(f.admin, "GET", "/api/flows/"+out.ID, nil, 200), &out)
		return out
	}
	start := func(x ref) string {
		t.Helper()
		var run ref
		f.decode(f.call(f.admin, "POST", "/api/flows/"+x.ID+"/run", map[string]any{"version": x.Version, "input": map[string]any{}}, 202), &run)
		return run.ID
	}
	type runState struct {
		State  string
		Result json.RawMessage
		Nodes  []struct{ Path, State, Error string }
	}
	until := func(what string, ok func() bool) {
		t.Helper()
		for end := time.Now().Add(20 * time.Second); !ok(); time.Sleep(100 * time.Millisecond) {
			if time.Now().After(end) {
				t.Fatalf("never came: %s\noperations: %s\nservers: %s\nprovider: %v", what, f.call(f.admin, "GET", "/api/cloud/operations", nil, 200), f.call(f.admin, "GET", "/api/cloud/servers", nil, 200), h.calls)
			}
		}
	}
	wait := func(run string, states ...string) runState {
		t.Helper()
		var r runState
		until("run "+strings.Join(states, " or "), func() bool {
			r = runState{}
			res, err := f.admin.Get(f.srv.URL + "/api/flow-runs/" + run)
			if err != nil {
				return false
			}
			defer res.Body.Close()
			_ = json.NewDecoder(res.Body).Decode(&r)
			for _, s := range states {
				if r.State == s {
					return true
				}
			}
			return false
		})
		return r
	}
	type approval struct{ ID, RunID, Title, Description, State string }
	asked := func(run string) approval {
		t.Helper()
		if r := wait(run, "waiting", "failed", "succeeded"); r.State != "waiting" {
			t.Fatalf("did not ask: %+v", r)
		}
		var all, mine []approval
		f.decode(f.call(second, "GET", "/api/approvals", nil, 200), &all)
		for _, a := range all {
			if a.RunID == run {
				mine = append(mine, a)
			}
		}
		if len(mine) != 1 {
			t.Fatalf("approvals of the run: %+v", mine)
		}
		return mine[0]
	}
	approve := func(run, title string, shows ...string) {
		t.Helper()
		a := asked(run)
		if a.Title != title {
			t.Fatalf("title %q, want %q", a.Title, title)
		}
		for _, s := range shows {
			if !strings.Contains(a.Description, s) {
				t.Fatalf("the Approval does not show %q:\n%s", s, a.Description)
			}
		}
		f.call(f.admin, "POST", "/api/approvals/"+a.ID+"/approve", map[string]any{}, 403)
		f.call(second, "POST", "/api/approvals/"+a.ID+"/approve", map[string]any{}, 200)
	}
	done := func(run string) runState {
		t.Helper()
		r := wait(run, "succeeded", "failed")
		if r.State != "succeeded" {
			t.Fatalf("run failed: %+v", r)
		}
		return r
	}
	type server struct{ ID, Name, State, Type, Setup, SetupEvent string }
	named := func(name string) (out server) {
		var l struct{ Servers []server }
		f.decode(f.call(f.admin, "GET", "/api/cloud/servers", nil, 200), &l)
		for _, s := range l.Servers {
			if s.Name == name {
				out = s
			}
		}
		return
	}
	enrol := func(name string) {
		t.Helper()
		db := f.app.Proxmox.DB
		if _, err := db.Exec(f.ctx, `INSERT INTO environments(id,name,endpoint) VALUES($1,$2,'agent://x')`, platform.ID(), name); err != nil {
			t.Fatal(err)
		}
		if tag, err := db.Exec(f.ctx, `UPDATE agent_keys SET uses=1 WHERE id::text=(SELECT key_id FROM cloud_servers WHERE name=$1)`, name); err != nil || tag.RowsAffected() != 1 {
			t.Fatal("no key was issued:", err)
		}
		until(name+" enrolled", func() bool {
			f.call(f.admin, "POST", "/api/cloud/providers/"+conn.ID+"/refresh", nil, 200)
			return named(name).State == "enrolled"
		})
	}

	// Prices, cheapest first.
	r := done(start(flow("Prices", node{"wmi.cloud.prices", map[string]any{"connection": "Main", "location": "nbg1", "limit": 1}})))
	if !strings.Contains(string(r.Result), "cx22") {
		t.Fatalf("prices: %s", r.Result)
	}

	// A create asks once, is made once, and the run goes on once the agent
	// enrolled.
	create := map[string]any{"connection": "Main", "name": "node-1", "type": "cx22", "location": "nbg1", "image": "ubuntu-24.04", "customer": "Acme", "tags": "team=ops"}
	run := start(flow("Create", node{"wmi.cloud.create", create}, node{"wmi.cloud.wait", map[string]any{"server": "node-1", "minutes": 2}}))
	approve(run, "Create cloud server node-1", "cx22", "nbg1", "3.79 EUR a month")
	until("the server", func() bool { return named("node-1").State == "booting" })
	enrol("node-1")
	if r = done(run); !strings.Contains(string(r.Result), "node-1") || h.count("POST /servers") != 1 {
		t.Fatalf("create: %s, sent %d", r.Result, h.count("POST /servers"))
	}
	var ops []struct{ Kind, State, AnsweredBy, ApprovalID string }
	f.decode(f.call(f.admin, "GET", "/api/cloud/operations", nil, 200), &ops)
	if len(ops) != 1 || ops[0].State != "done" || ops[0].AnsweredBy != "inc-second" || ops[0].ApprovalID != "" {
		t.Fatalf("the change was asked about twice: %+v", ops)
	}

	// A size the rails refuse fails before anyone is asked.
	if r = wait(start(flow("Too large", node{"wmi.cloud.create", map[string]any{"connection": "Main", "name": "big", "type": "ccx63", "location": "nbg1", "image": "ubuntu-24.04"}})), "failed", "waiting", "succeeded"); r.State != "failed" {
		t.Fatalf("a refused size: %+v", r)
	}

	// Resize: stopped, resized and started with one Approval.
	run = start(flow("Resize", node{"wmi.cloud.resize", map[string]any{"server": "node-1", "type": "cx32"}}))
	approve(run, "Resize cloud server node-1", "Stop cloud server node-1", "to cx32", "Start cloud server node-1")
	done(run)
	if named("node-1").Type != "cx32" || h.count("POST /servers/11/actions/shutdown") != 1 || h.count("POST /servers/11/actions/change_type") != 1 || h.count("POST /servers/11/actions/poweron") != 1 {
		t.Fatalf("resize: %+v %v", named("node-1"), h.calls)
	}

	// The rails or the price changed between the Approval and the change:
	// refused. Here someone resized the server meanwhile.
	run = start(flow("Stale", node{"wmi.cloud.destroy", map[string]any{"server": "node-1"}}))
	a := asked(run)
	if _, err := f.app.Proxmox.DB.Exec(f.ctx, `UPDATE cloud_servers SET type='cx42' WHERE name='node-1'`); err != nil {
		t.Fatal(err)
	}
	f.call(second, "POST", "/api/approvals/"+a.ID+"/approve", map[string]any{}, 200)
	if r = wait(run, "succeeded", "failed"); r.State != "failed" || !strings.Contains(r.Nodes[len(r.Nodes)-1].Error, "changed since it was approved") || h.count("DELETE /servers/11") != 0 {
		t.Fatalf("a changed destroy: %+v", r)
	}
	f.call(f.admin, "POST", "/api/cloud/providers/"+conn.ID+"/refresh", nil, 200)

	// Destroy, once.
	run = start(flow("Destroy", node{"wmi.cloud.destroy", map[string]any{"server": "node-1"}}))
	approve(run, "Destroy cloud server node-1", "cannot be undone")
	done(run)
	until("node-1 is gone", func() bool {
		f.call(f.admin, "POST", "/api/cloud/providers/"+conn.ID+"/refresh", nil, 200)
		return named("node-1").ID == ""
	})
	if h.count("DELETE /servers/11") != 1 {
		t.Fatal("destroys sent:", h.count("DELETE /servers/11"))
	}

	// A server's own Flow: told when it is ready, and before it leaves.
	own := flow("Finish", node{"core.noop", map[string]any{}})
	f.call(f.admin, "POST", "/api/cloud/servers", map[string]any{"connection": conn.ID, "name": "node-2", "type": "cx22", "location": "nbg1", "image": "ubuntu-24.04", "flowId": own.ID, "check": true}, 200)
	var settings map[string]any
	f.decode(f.call(f.admin, "GET", "/api/cloud/settings", nil, 200), &settings)
	settings["approveCreate"], settings["approveDestroy"] = false, false
	f.call(f.admin, "PUT", "/api/cloud/settings", settings, 200)
	f.call(f.admin, "POST", "/api/cloud/servers", map[string]any{"connection": conn.ID, "name": "node-2", "type": "cx22", "location": "nbg1", "image": "ubuntu-24.04", "flowId": own.ID}, 202)
	until("node-2", func() bool { return named("node-2").State == "booting" })
	enrol("node-2")
	until("its Flow", func() bool {
		f.call(f.admin, "POST", "/api/cloud/providers/"+conn.ID+"/refresh", nil, 200)
		s := named("node-2")
		return s.Setup == "done" && s.SetupEvent == "ready"
	})
	f.call(f.admin, "PUT", "/api/cloud/servers/"+named("node-2").ID+"/report", map[string]any{"host": map[string]any{"kind": "test", "memoryMb": 4096, "usedMb": 1024}}, 200)
	done(start(flow("Report", node{"wmi.cloud.report", map[string]any{"report": "revenue", "server": "node-2", "revenue": "12.50"}})))
	f.call(f.admin, "POST", "/api/cloud/servers/"+named("node-2").ID+"/destroy", map[string]any{"confirm": "node-2"}, 202)
	until("node-2 is gone", func() bool {
		f.call(f.admin, "POST", "/api/cloud/providers/"+conn.ID+"/refresh", nil, 200)
		return named("node-2").ID == ""
	})
	var runs int
	_ = f.app.Proxmox.DB.QueryRow(f.ctx, `SELECT count(*) FROM flow_runs WHERE flow_id::text=$1`, own.ID).Scan(&runs)
	if runs != 2 {
		t.Fatalf("its Flow ran %d times, want on ready and on leave", runs)
	}
}
