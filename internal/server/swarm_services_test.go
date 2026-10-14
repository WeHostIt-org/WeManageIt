package server

import (
	"strings"
	"testing"
)

// TestSwarmServicesAndTasks covers WMI-0067, WMI-0069, WMI-0071, WMI-0421,
// WMI-0422 and WMI-0430: services with placement and resources, their
// tasks, logs, scaling, restarts and rollbacks.
func TestSwarmServicesAndTasks(t *testing.T) {
	f := newSwarmFixture(t)
	input := map[string]any{"name": "web", "image": "nginx:1.27", "mode": "replicated", "replicas": 3,
		"env": []string{"TOKEN=s3cret", "MODE=prod"}, "labels": map[string]string{"team": "web"},
		"ports":     []map[string]any{{"target": 80, "published": 8080}},
		"networks":  []map[string]any{{"target": "front", "aliases": []string{"www"}}},
		"mounts":    []map[string]any{{"type": "volume", "source": "data", "target": "/data"}},
		"placement": map[string]any{"constraints": []string{"node.role==worker", "node.labels.zone!=b"}, "preferences": []string{"node.labels.zone"}, "maxReplicas": 2},
		"resources": map[string]any{"cpuLimit": 0.5, "memoryLimit": 256 << 20, "cpuReservation": 0.25, "memoryReservation": 128 << 20},
		"restart":   map[string]any{"condition": "on-failure", "delay": "5s", "maxAttempts": 3},
		"update":    map[string]any{"parallelism": 1, "delay": "10s", "failureAction": "rollback", "order": "start-first"}}
	base := f.path("/services")
	f.call(f.viewer, "POST", base, input, 403)
	for _, bad := range []map[string]any{
		{"name": "bad name", "image": "nginx"},
		{"name": "web", "image": ""},
		{"name": "web", "image": "nginx", "mode": "sideways"},
		{"name": "web", "image": "nginx", "ports": []map[string]any{{"target": 0}}},
		{"name": "web", "image": "nginx", "placement": map[string]any{"constraints": []string{"node.role"}}},
		{"name": "web", "image": "nginx", "resources": map[string]any{"cpuLimit": 1, "cpuReservation": 2}},
		{"name": "web", "image": "nginx", "mounts": []map[string]any{{"type": "bind", "source": "relative", "target": "/x"}}},
		{"name": "web", "image": "nginx", "env": []string{"NOEQUALS"}},
		{"name": "web", "image": "nginx", "update": map[string]any{"order": "random"}},
		{"name": "web", "image": "nginx", "secrets": []map[string]any{{"name": "missing"}}},
	} {
		f.call(f.admin, "POST", base, bad, 400)
	}
	var created struct {
		ID       string
		Warnings []string
	}
	f.decode(f.call(f.admin, "POST", base, input, 201), &created)
	f.call(f.admin, "POST", base, input, 409)
	// What Docker received.
	req := f.s.seen("POST /services/create")
	if len(req) != 2 {
		t.Fatalf("requests %v", req)
	}
	for _, want := range []string{`"Replicas":3`, `"Constraints":["node.role==worker","node.labels.zone!=b"]`, `"SpreadDescriptor":"node.labels.zone"`, `"MaxReplicas":2`,
		`"NanoCPUs":500000000`, `"MemoryBytes":268435456`, `"Delay":5000000000`, `"Order":"start-first"`, `"PublishedPort":8080`, `"Target":"front"`, `"Aliases":["www"]`} {
		if !strings.Contains(req[0], want) {
			t.Fatalf("create request lacks %s: %s", want, req[0])
		}
	}

	type service struct {
		ID, Name, Image, Mode, Stack string
		Replicas                     *int
		Running, Desired, Version    int
		Rollback                     bool
		Ports                        []struct{ Target, Published int }
	}
	var list []service
	f.decode(f.call(f.viewer, "GET", base, nil, 200), &list)
	if len(list) != 1 || list[0].Name != "web" || list[0].Running != 3 || list[0].Desired != 3 || *list[0].Replicas != 3 || list[0].Ports[0].Published != 8080 || list[0].Rollback {
		t.Fatalf("list %+v", list)
	}
	type detail struct {
		service
		Input struct {
			Env       []string
			Version   int
			Placement struct {
				Constraints, Preferences []string
				MaxReplicas              int
			}
			Resources struct{ CPULimit, CPUReservation float64 }
			Restart   struct{ Condition, Delay string }
			Update    struct{ Order, Delay string }
		}
		Tasks []struct{ Service, Node, State, DesiredState string }
	}
	var d detail
	f.decode(f.call(f.viewer, "GET", base+"/web", nil, 200), &d)
	if d.Running != 3 || len(d.Tasks) != 3 || d.Tasks[0].Service != "web" || d.Tasks[0].Node == "" || d.Input.Env[0] != "TOKEN=••••••" ||
		d.Input.Placement.MaxReplicas != 2 || d.Input.Placement.Preferences[0] != "node.labels.zone" || d.Input.Resources.CPULimit != 0.5 || d.Input.Restart.Delay != "5s" || d.Input.Update.Order != "start-first" {
		t.Fatalf("detail %+v", d)
	}
	f.decode(f.call(f.admin, "GET", base+"/web", nil, 200), &d)
	if d.Input.Env[0] != "TOKEN=s3cret" {
		t.Fatalf("admin env %v", d.Input.Env)
	}
	if raw := string(f.call(f.viewer, "GET", base+"/web/inspect", nil, 200)); strings.Contains(raw, "s3cret") || !strings.Contains(raw, "TOKEN=") {
		t.Fatalf("inspect %s", raw)
	}

	// Changing keeps settings the form does not cover, and masked values.
	f.s.mu.Lock()
	f.s.services[created.ID]["Spec"].(map[string]any)["TaskTemplate"].(map[string]any)["ContainerSpec"].(map[string]any)["Healthcheck"] = map[string]any{"Test": []any{"CMD", "true"}}
	f.s.mu.Unlock()
	change := map[string]any{}
	for k, v := range input {
		change[k] = v
	}
	change["image"], change["replicas"], change["env"], change["version"] = "nginx:1.28", 2, []string{"TOKEN=••••••", "MODE=staging"}, d.Input.Version
	f.call(f.viewer, "PUT", base+"/web", change, 403)
	f.call(f.admin, "PUT", base+"/web", change, 200)
	f.call(f.admin, "PUT", base+"/web", change, 409)
	updates := f.s.seen("POST /services/" + created.ID + "/update")
	last := updates[len(updates)-1]
	for _, want := range []string{`"Healthcheck":{"Test":["CMD","true"]}`, `"Image":"nginx:1.28"`, `"Replicas":2`, `"TOKEN=s3cret"`, `"MODE=staging"`} {
		if !strings.Contains(last, want) {
			t.Fatalf("update lacks %s: %s", want, last)
		}
	}

	// Operators scale, restart and roll back; viewers cannot.
	f.call(f.viewer, "POST", base+"/web/scale", map[string]int{"replicas": 5}, 403)
	f.call(f.operator, "POST", base+"/web/scale", map[string]int{"replicas": 2000}, 400)
	f.call(f.operator, "POST", base+"/web/scale", map[string]int{"replicas": 5}, 200)
	f.decode(f.call(f.viewer, "GET", base, nil, 200), &list)
	if *list[0].Replicas != 5 || list[0].Running != 5 || !list[0].Rollback {
		t.Fatalf("scaled %+v", list)
	}
	f.call(f.operator, "POST", base+"/web/restart", nil, 200)
	if updates = f.s.seen("POST /services/" + created.ID + "/update"); !strings.Contains(updates[len(updates)-1], `"ForceUpdate":1`) {
		t.Fatalf("restart %s", updates[len(updates)-1])
	}
	f.call(f.operator, "POST", base+"/web/rollback", nil, 200)
	if updates = f.s.seen("POST /services/" + created.ID + "/update"); !strings.Contains(updates[len(updates)-1], "rollback=previous") {
		t.Fatalf("rollback %s", updates[len(updates)-1])
	}
	f.call(f.admin, "POST", base, map[string]any{"name": "agent", "image": "agent:1", "mode": "global"}, 201)
	f.call(f.operator, "POST", base+"/agent/scale", map[string]int{"replicas": 2}, 409)
	f.call(f.operator, "POST", base+"/agent/rollback", nil, 409)

	// Task counts across services.
	var tasks struct {
		Tasks   []struct{ Service, State, DesiredState string }
		States  map[string]int
		Desired map[string]int
	}
	f.decode(f.call(f.viewer, "GET", f.path("/tasks?state=current"), nil, 200), &tasks)
	running := 0
	for _, task := range tasks.Tasks {
		if task.State == "running" {
			running++
		}
	}
	if tasks.States["running"] != running || running < 5 || tasks.Desired["shutdown"] == 0 {
		t.Fatalf("tasks %+v %+v", tasks.States, tasks.Desired)
	}
	f.decode(f.call(f.viewer, "GET", f.path("/tasks?service=agent"), nil, 200), &tasks)
	if len(tasks.Tasks) != 4 || tasks.Tasks[0].Service != "agent" {
		t.Fatalf("agent tasks %+v", tasks.Tasks)
	}

	// Logs name their task and node, and can be searched.
	f.s.mu.Lock()
	var taskID string
	for _, task := range f.s.tasks {
		if task["ServiceID"] == created.ID && task["DesiredState"] == "running" {
			taskID = task["ID"].(string)
		}
	}
	attrs := " com.docker.swarm.node.id=m1,com.docker.swarm.service.id=" + created.ID + ",com.docker.swarm.task.id=" + taskID + " "
	f.s.logs[created.ID] = "2026-10-14T10:00:01.000000000Z" + attrs + "GET /health 200\n2026-10-14T10:00:02.000000000Z" + attrs + "GET /login 500\n"
	f.s.mu.Unlock()
	var logs struct {
		Logs           string
		Lines, Matched int
	}
	f.call(f.viewer, "GET", base+"/web/logs", nil, 403)
	f.decode(f.call(f.operator, "GET", base+"/web/logs?q=500&timestamps=false", nil, 200), &logs)
	if logs.Lines != 2 || logs.Matched != 1 || !strings.HasPrefix(logs.Logs, "web.") || !strings.Contains(logs.Logs, "| GET /login 500") {
		t.Fatalf("logs %+v", logs)
	}
	if logged := f.s.seen("GET /services/web/logs"); len(logged) != 1 || !strings.Contains(logged[0], "details=true") {
		t.Fatalf("logs request %v", logged)
	}

	// Security restrictions of any manager server apply to services.
	f.call(f.admin, "PUT", "/api/environments/"+f.envB+"/security", map[string]bool{"denyBindMounts": true}, 200)
	if msg := string(f.call(f.admin, "POST", base, map[string]any{"name": "host", "image": "busybox", "mounts": []map[string]any{{"type": "bind", "source": "/etc", "target": "/host"}}}, 403)); !strings.Contains(msg, "bind mounts") {
		t.Fatal(msg)
	}

	f.call(f.viewer, "DELETE", base+"/web", nil, 403)
	f.call(f.admin, "DELETE", base+"/web", nil, 200)
	f.call(f.admin, "DELETE", base+"/web", nil, 404)
}
