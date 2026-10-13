package server

import (
	"strings"
	"testing"
)

// TestEnvironmentRestrictions covers per-environment security restrictions:
// only administrators change them, and they refuse restricted containers,
// Compose deployments and terminals on that environment only.
func TestEnvironmentRestrictions(t *testing.T) {
	host := newFakeEngine()
	f := newInfraFixture(t, "restrict", host)
	other := f.addEngine("staging", f.engine.URL)
	operator := f.user("restrict-operator", "operator")
	base := "/api/environments/" + f.env

	var envs []struct {
		ID       string
		Security map[string]bool
	}
	f.decode(f.call(operator, "GET", "/api/environments", nil, 200), &envs)
	if len(envs) != 2 || envs[0].Security["denyPrivileged"] {
		t.Fatalf("default restrictions: %+v", envs)
	}
	rules := map[string]bool{"denyBindMounts": true, "denyPrivileged": true, "denyHostNamespaces": true, "denyDevices": true, "denyCapabilities": true, "denyTerminals": true}
	f.call(operator, "PUT", base+"/security", rules, 403)
	f.call(f.admin, "PUT", base+"/security", map[string]any{"denyEverything": true}, 400)
	f.call(f.admin, "PUT", "/api/environments/00000000-0000-4000-8000-000000000000/security", rules, 404)
	f.call(f.admin, "PUT", base+"/security", rules, 200)
	f.decode(f.call(operator, "GET", "/api/environments", nil, 200), &envs)
	for _, e := range envs {
		if (e.ID == f.env) != e.Security["denyTerminals"] {
			t.Fatalf("restrictions saved on the wrong environment: %+v", envs)
		}
	}

	container := func(extra map[string]any) map[string]any {
		in := map[string]any{"name": "web", "image": "nginx:1", "restart": "no", "env": []string{}, "ports": []any{}, "mounts": []any{}, "command": []string{}, "labels": map[string]string{}}
		for k, v := range extra {
			in[k] = v
		}
		return in
	}
	for what, extra := range map[string]map[string]any{
		"bind mounts":           {"mounts": []map[string]any{{"type": "bind", "source": "/etc", "target": "/host"}}},
		"privileged containers": {"args": []string{"--privileged"}},
		"host namespaces":       {"args": []string{"--pid", "host"}},
		"added capabilities":    {"args": []string{"--cap-add", "NET_ADMIN"}},
		"host devices":          {"args": []string{"--device", "/dev/fuse"}},
	} {
		b := f.call(f.admin, "POST", base+"/containers", container(extra), 403)
		if !strings.Contains(string(b), what) || !strings.Contains(string(b), "engine does not allow") {
			t.Errorf("%s: %s", what, b)
		}
	}
	// Named volumes are fine, and other environments are unaffected.
	state, out := f.wait(f.call(f.admin, "POST", base+"/containers", container(map[string]any{"mounts": []map[string]any{{"type": "volume", "source": "data", "target": "/data"}}}), 202))
	if state != "succeeded" {
		t.Fatalf("allowed container: %s %s", state, out)
	}
	state, out = f.wait(f.call(f.admin, "POST", "/api/environments/"+other+"/containers", container(map[string]any{"name": "tools", "args": []string{"--privileged"}}), 202))
	if state != "succeeded" {
		t.Fatalf("unrestricted environment: %s %s", state, out)
	}

	// Terminals and one-off commands.
	web := host.find("web")["Id"].(string)
	b := f.call(f.admin, "POST", base+"/containers/"+web+"/exec", map[string]any{"command": "ls"}, 403)
	if !strings.Contains(string(b), "terminals and commands") {
		t.Fatalf("exec: %s", b)
	}
	f.call(f.admin, "POST", "/api/terminals", map[string]any{"environmentId": f.env, "target": "container", "container": web}, 403)

	// Compose: the deployment fails before Compose runs.
	var stack struct{ ID string }
	f.decode(f.call(f.admin, "POST", "/api/stacks", map[string]any{"environmentId": f.env, "name": "tools", "definition": "services:\n  shell:\n    image: alpine\n    privileged: ${PRIV:-true}\n"}, 200), &stack)
	state, out = f.wait(f.call(f.admin, "POST", "/api/stacks/"+stack.ID+"/deploy", nil, 202))
	if state != "failed" || !strings.Contains(out, "does not allow privileged containers") {
		t.Fatalf("compose: %s %s", state, out)
	}

	// Lifting the restrictions allows them again.
	f.call(f.admin, "PUT", base+"/security", map[string]bool{}, 200)
	state, out = f.wait(f.call(f.admin, "POST", base+"/containers", container(map[string]any{"name": "priv", "args": []string{"--privileged"}}), 202))
	if state != "succeeded" {
		t.Fatalf("after lifting: %s %s", state, out)
	}
}
