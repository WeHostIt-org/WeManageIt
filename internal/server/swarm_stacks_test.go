package server

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// TestHelperDockerCLI stands in for the docker CLI in stack deployments:
// it records its arguments, environment and Compose file. It does nothing
// in a normal test run.
func TestHelperDockerCLI(t *testing.T) {
	i := slices.Index(os.Args, "--")
	if i < 0 || len(os.Args) < i+3 {
		return
	}
	record, args := os.Args[i+1], os.Args[i+2:]
	compose := ""
	for j, a := range args {
		if a == "--compose-file" && j+1 < len(args) {
			b, _ := os.ReadFile(args[j+1])
			compose = string(b)
		}
	}
	certs := ""
	for _, e := range os.Environ() {
		if dir, ok := strings.CutPrefix(e, "DOCKER_CERT_PATH="); ok {
			if _, err := os.Stat(filepath.Join(dir, "cert.pem")); err == nil {
				certs = "present"
			}
		}
	}
	b, _ := json.Marshal(map[string]any{"args": args, "env": os.Environ(), "compose": compose, "certs": certs})
	_ = os.WriteFile(record, b, 0o600)
	fmt.Println("Creating service shop_web")
	if strings.Contains(compose, "fail-me") {
		fmt.Println("failed to create service shop_web: image not found")
		os.Exit(3)
	}
	os.Exit(0)
}

// TestSwarmStacksAndDeployments covers WMI-0073, WMI-0074 and WMI-0075:
// docker stack deploy through a manager, the stack's services and tasks,
// removal, and container deployments as services.
func TestSwarmStacksAndDeployments(t *testing.T) {
	f := newSwarmFixture(t)
	record := filepath.Join(t.TempDir(), "docker.json")
	f.app.Swarm.Command = func(ctx context.Context, name string, args ...string) *exec.Cmd {
		return exec.CommandContext(ctx, os.Args[0], append([]string{"-test.run=^TestHelperDockerCLI$", "--", record}, args...)...)
	}
	type call struct {
		Args    []string
		Env     []string
		Compose string
		Certs   string
	}
	recorded := func() call {
		t.Helper()
		var c call
		b, err := os.ReadFile(record)
		if err != nil {
			t.Fatal(err)
		}
		json.Unmarshal(b, &c)
		return c
	}
	base := f.path("/stacks")
	compose := "services:\n  web:\n    image: nginx:${TAG}\n    deploy:\n      replicas: 2\n  api:\n    image: shop/api:${TAG}\n    secrets: [pw]\nsecrets:\n  pw:\n    external: false\n    file: ./pw\n"
	input := map[string]any{"name": "shop", "compose": compose, "variables": map[string]string{"TAG": "2.1", "DB_PASSWORD": "pw-secret"}, "prune": true, "resolveImage": "changed"}
	f.call(f.viewer, "POST", base, input, 403)
	for _, bad := range []map[string]any{
		{"name": "bad name", "compose": compose},
		{"name": "shop", "compose": ""},
		{"name": "shop", "compose": "services: ["},
		{"name": "shop", "compose": "volumes: {}\n"},
		{"name": "shop", "compose": compose, "resolveImage": "sometimes"},
		{"name": "shop", "compose": compose, "variables": map[string]string{"bad name": "x"}},
	} {
		f.call(f.admin, "POST", base, bad, 400)
	}
	// Restrictions of a manager server are checked before queueing.
	f.call(f.admin, "PUT", "/api/environments/"+f.envA+"/security", map[string]bool{"denyPrivileged": true}, 200)
	if msg := string(f.call(f.admin, "POST", base, map[string]any{"name": "root", "compose": "services:\n  x:\n    image: busybox\n    privileged: true\n"}, 403)); !strings.Contains(msg, "privileged") {
		t.Fatal(msg)
	}

	state, output := f.wait(f.call(f.admin, "POST", base, input, 202))
	if state != "succeeded" || !strings.Contains(output, "Creating service shop_web") || !strings.Contains(output, "through engine") {
		t.Fatalf("%s %s", state, output)
	}
	c := recorded()
	want := []string{"stack", "deploy", "--compose-file", "--with-registry-auth", "--resolve-image", "changed", "--prune", "shop"}
	for _, w := range want {
		if !slices.Contains(c.Args, w) {
			t.Fatalf("args %v lack %s", c.Args, w)
		}
	}
	if c.Args[len(c.Args)-1] != "shop" || c.Compose != compose || c.Certs != "present" {
		t.Fatalf("call %+v", c)
	}
	for _, w := range []string{"TAG=2.1", "DB_PASSWORD=pw-secret", "DOCKER_TLS_VERIFY=1"} {
		if !slices.Contains(c.Env, w) {
			t.Fatalf("env lacks %s: %v", w, c.Env)
		}
	}
	host := ""
	for _, e := range c.Env {
		if h, ok := strings.CutPrefix(e, "DOCKER_HOST="); ok {
			host = h
		}
	}
	if !strings.HasPrefix(host, "tcp://127.0.0.1:") {
		t.Fatalf("DOCKER_HOST %q", host)
	}

	// What docker stack deploy would have created.
	f.s.mu.Lock()
	label := map[string]any{"com.docker.stack.namespace": "shop"}
	for _, name := range []string{"shop_web", "shop_api"} {
		id := f.s.id()
		f.s.services[id] = map[string]any{"ID": id, "Version": map[string]any{"Index": 1}, "CreatedAt": "2026-10-14T10:00:00Z", "UpdatedAt": "2026-10-14T10:00:00Z",
			"Spec": map[string]any{"Name": name, "Labels": label, "Mode": map[string]any{"Replicated": map[string]any{"Replicas": float64(2)}}, "TaskTemplate": map[string]any{"ContainerSpec": map[string]any{"Image": "nginx:2.1", "Labels": label}}}}
		f.s.schedule(id)
	}
	f.s.networks["netshop"] = map[string]any{"Id": "netshop", "Name": "shop_default", "Driver": "overlay", "Scope": "swarm", "Labels": label}
	f.s.secrets["secshop"] = map[string]any{"ID": "secshop", "Version": map[string]any{"Index": 1}, "Spec": map[string]any{"Name": "shop_pw", "Labels": label}}
	f.s.mu.Unlock()

	type stack struct {
		Name                                                   string
		Services, Running, Desired, Networks, Configs, Secrets int
		Saved                                                  bool
		LastJob, UpdatedBy                                     string
	}
	var stacks []stack
	f.decode(f.call(f.viewer, "GET", base, nil, 200), &stacks)
	if len(stacks) != 1 || stacks[0].Name != "shop" || stacks[0].Services != 2 || stacks[0].Running != 4 || stacks[0].Networks != 1 || stacks[0].Secrets != 1 || !stacks[0].Saved || stacks[0].UpdatedBy != "infra-admin" {
		t.Fatalf("stacks %+v", stacks)
	}
	type detail struct {
		stack
		ServiceList []struct{ Name, Stack string }
		Tasks       []struct{ Service string }
		NetworkList []struct{ Name, Detail string }
		SecretList  []struct{ Name string }
		Definition  *struct {
			Compose      string
			Variables    map[string]string
			Prune        bool
			ResolveImage string
		}
	}
	var d detail
	f.decode(f.call(f.viewer, "GET", base+"/shop", nil, 200), &d)
	if len(d.ServiceList) != 2 || len(d.Tasks) != 4 || d.NetworkList[0].Detail != "overlay · swarm" || d.SecretList[0].Name != "shop_pw" || d.Definition != nil {
		t.Fatalf("viewer detail %+v", d)
	}
	f.decode(f.call(f.admin, "GET", base+"/shop", nil, 200), &d)
	if d.Definition == nil || d.Definition.Compose != compose || d.Definition.Variables["DB_PASSWORD"] != "••••••" || !d.Definition.Prune || d.Definition.ResolveImage != "changed" {
		t.Fatalf("admin detail %+v", d.Definition)
	}
	var services []struct{ Name string }
	f.decode(f.call(f.viewer, "GET", f.path("/services?stack=shop"), nil, 200), &services)
	if len(services) != 2 {
		t.Fatalf("stack services %+v", services)
	}
	f.call(f.viewer, "GET", base+"/missing", nil, 404)

	// Redeploying with masked variables keeps the saved values; a failing
	// deploy fails the execution with Docker's output.
	input["variables"] = map[string]string{"TAG": "2.2", "DB_PASSWORD": "••••••"}
	if state, _ = f.wait(f.call(f.admin, "POST", base, input, 202)); state != "succeeded" {
		t.Fatal(state)
	}
	if c = recorded(); !slices.Contains(c.Env, "DB_PASSWORD=pw-secret") || !slices.Contains(c.Env, "TAG=2.2") {
		t.Fatalf("redeploy env %v", c.Env)
	}
	if state, output = f.wait(f.call(f.admin, "POST", base, map[string]any{"name": "broken", "compose": "services:\n  x:\n    image: fail-me\n"}, 202)); state != "failed" || !strings.Contains(output, "image not found") {
		t.Fatalf("%s %s", state, output)
	}

	// Removing a stack removes its services, then networks and secrets.
	f.s.mu.Lock()
	f.s.networks["netshop"]["InUse"] = true
	f.s.mu.Unlock()
	f.call(f.viewer, "DELETE", base+"/shop", nil, 403)
	var removed struct{ Removed, Failed []string }
	f.decode(f.call(f.admin, "DELETE", base+"/shop", nil, 200), &removed)
	if len(removed.Removed) != 3 || len(removed.Failed) != 1 || !strings.Contains(removed.Failed[0], "network shop_default") {
		t.Fatalf("removed %+v", removed)
	}
	f.s.mu.Lock()
	f.s.networks["netshop"]["InUse"] = false
	f.s.mu.Unlock()
	f.decode(f.call(f.admin, "DELETE", base+"/shop", nil, 200), &removed)
	if len(removed.Removed) != 1 || len(removed.Failed) != 0 {
		t.Fatalf("removed again %+v", removed)
	}
	f.call(f.admin, "DELETE", base+"/shop", nil, 404)

	// A container on a server, deployed as a service.
	from := f.path("/services/from-container")
	f.call(f.viewer, "POST", from, map[string]any{"environmentId": f.envA, "container": "legacy"}, 403)
	f.call(f.admin, "POST", from, map[string]any{}, 400)
	f.call(f.admin, "POST", from, map[string]any{"environmentId": f.envA, "container": "ghost"}, 404)
	type converted struct {
		ID    string
		Input struct {
			Name, Image string
			Args, Env   []string
			Ports       []struct{ Target, Published int }
			Mounts      []struct{ Type, Source, Target string }
			Restart     struct{ Condition string }
			Resources   struct{ MemoryLimit int64 }
			Networks    []struct{ Target string }
		}
		Skipped []string
	}
	var cv converted
	f.decode(f.call(f.admin, "POST", from, map[string]any{"environmentId": f.envA, "container": "legacy", "replicas": 3, "preview": true}, 200), &cv)
	if cv.ID != "" || cv.Input.Name != "legacy" || cv.Input.Image != "shop/legacy:1.4" || cv.Input.Args[0] != "serve" || cv.Input.Ports[0].Published != 8088 ||
		cv.Input.Mounts[0].Source != "legacy-data" || cv.Input.Restart.Condition != "any" || cv.Input.Resources.MemoryLimit != 256<<20 || len(cv.Input.Networks) != 0 {
		t.Fatalf("preview %+v", cv)
	}
	if len(f.s.seen("POST /services/create")) != 0 {
		t.Fatal("preview created a service")
	}
	f.decode(f.call(f.admin, "POST", from, map[string]any{"environmentId": f.envA, "container": "legacy", "name": "legacy-svc", "replicas": 3, "networks": []map[string]string{{"target": "shop_default"}}}, 201), &cv)
	created := f.s.seen("POST /services/create")
	if cv.ID == "" || len(created) != 1 || !strings.Contains(created[0], `"Name":"legacy-svc"`) || !strings.Contains(created[0], `"Replicas":3`) || !strings.Contains(created[0], `"Target":"shop_default"`) {
		t.Fatalf("created %s", created)
	}
	// A definition as the container editor saves it.
	f.decode(f.call(f.admin, "POST", from, map[string]any{"deployment": map[string]any{"name": "from-form", "image": "busybox:1.36", "restart": "no", "command": []string{"sleep", "60"}, "args": []string{"--memory", "64m", "--cap-add", "NET_ADMIN"}}}, 201), &cv)
	if len(cv.Skipped) != 1 || !strings.Contains(cv.Skipped[0], "--cap-add") {
		t.Fatalf("skipped %v", cv.Skipped)
	}
}
