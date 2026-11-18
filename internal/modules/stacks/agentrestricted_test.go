package stacks

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"

	"wemanageit/internal/modules/environments"
	"wemanageit/internal/platform"
)

// TestCheckAgentCompose: the check an agent with -docker-restricted runs
// on inline Compose tasks, which Core also uses for its report.
func TestCheckAgentCompose(t *testing.T) {
	if err := CheckAgentCompose("services:\n  web:\n    image: nginx\n    volumes: [data:/data]\nvolumes: {data: {}}\n", nil); err != nil {
		t.Fatalf("plain definition: %v", err)
	}
	for name, c := range map[string]struct {
		definition string
		opts       *ExecutionOptions
		want       string
	}{
		"privileged":     {"services:\n  x:\n    image: a\n    privileged: true\n", nil, "privileged containers"},
		"host files":     {"services: {}\n", &ExecutionOptions{Configuration: Configuration{Source: "host", HostFiles: []string{"/srv/compose.yaml"}}}, "Compose files from the host"},
		"bound variable": {"services:\n  x:\n    image: a\n    volumes: ['${ROOT}:/host']\n", &ExecutionOptions{Variables: map[string]string{"ROOT": "/"}}, "bind mounts"},
		"env file":       {"services:\n  x:\n    image: a\n    network_mode: ${NET}\n", &ExecutionOptions{Configuration: Configuration{EnvFile: "NET=host\n"}}, "host namespaces"},
		"override file":  {"services:\n  x:\n    image: a\n", &ExecutionOptions{Configuration: Configuration{Files: []ComposeFile{{Name: "o.yaml", Content: "services:\n  x:\n    cap_add: [SYS_ADMIN]\n"}}}}, "added capabilities"},
	} {
		err := CheckAgentCompose(c.definition, c.opts)
		if err == nil || !strings.Contains(err.Error(), c.want) || !strings.Contains(err.Error(), "-docker-restricted") {
			t.Errorf("%s: %v", name, err)
		}
	}
	// A Stack environment is no longer refused as such: its values are
	// used, and the agent checks what Compose resolves as well.
	if err := CheckAgentCompose("services:\n  x:\n    image: a\n", &ExecutionOptions{Configuration: Configuration{EnvFile: "A=1\n"}}); err != nil {
		t.Fatalf("Stack environment: %v", err)
	}
}

// TestRestrictionFindings (Security 18, follow-up of 2026-11-17): Core
// lists what an agent with -docker-restricted would refuse on a server:
// containers and services as Docker inspects them, and Stacks.
func TestRestrictionFindings(t *testing.T) {
	m, h, u, env := stackFixture(t)
	ctx := context.Background()
	if _, err := m.DB.Exec(ctx, `UPDATE environments SET endpoint='agent://test-agent' WHERE id=$1`, env); err != nil {
		t.Fatal(err)
	}
	inspect := map[string]string{
		"plain":   `{"Id":"plain","HostConfig":{"NetworkMode":"bridge","CgroupnsMode":"host","Binds":["data:/data"]}}`,
		"root":    `{"Id":"root","HostConfig":{"Privileged":true,"Binds":["/:/host"]}}`,
		"hostnet": `{"Id":"hostnet","HostConfig":{"NetworkMode":"host","Mounts":[{"Type":"bind","Source":"/srv"}]}}`,
	}
	swarm := true
	m.Environments.AgentTransport = engineTransport(func(r *http.Request) (*http.Response, error) {
		body, status := `{"ApiVersion":"1.47"}`, 200
		p := r.URL.Path
		switch {
		case strings.HasSuffix(p, "/containers/json"):
			body = `[{"Id":"plain","Names":["/plain"],"Image":"nginx"},{"Id":"root","Names":["/root"],"Image":"alpine"},{"Id":"hostnet","Names":["/hostnet"],"Image":"traefik"},{"Id":"gone","Names":["/gone"]}]`
		case strings.Contains(p, "/containers/"):
			id := strings.TrimSuffix(p[strings.Index(p, "/containers/")+len("/containers/"):], "/json")
			if b, ok := inspect[id]; ok {
				body = b
			} else {
				body, status = `{"message":"No such container"}`, 404
			}
		case strings.HasSuffix(p, "/services"):
			if swarm {
				body = `[{"ID":"s1","Spec":{"Name":"web","TaskTemplate":{"ContainerSpec":{"Image":"nginx"}}}},{"ID":"s2","Spec":{"Name":"agent","TaskTemplate":{"ContainerSpec":{"Mounts":[{"Type":"bind","Source":"/var/run/docker.sock"}]}}}}]`
			} else {
				body, status = `{"message":"This node is not a swarm manager."}`, 503
			}
		}
		return &http.Response{StatusCode: status, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(body))}, nil
	})
	save := func(name, definition string, config Configuration) string {
		raw := stackRequest(t, h, u, "POST", "/api/stacks", map[string]any{"environmentId": env, "name": name, "definition": definition, "configuration": config}, 200)
		var saved struct{ ID string }
		_ = json.Unmarshal(raw, &saved)
		return saved.ID
	}
	save("fine", "services:\n  web:\n    image: nginx\n", Configuration{})
	save("tools", "services:\n  t:\n    image: alpine\n    privileged: true\n    volumes: ['/:/host']\n", Configuration{})
	save("onhost", "", Configuration{Source: "host", HostFiles: []string{"/srv/x/compose.yaml"}})

	got, err := m.RestrictionFindings(ctx, env)
	if err != nil {
		t.Fatal(err)
	}
	names := func(list []environments.Finding) []string {
		out := []string{}
		for _, f := range list {
			out = append(out, f.Name)
		}
		slices.Sort(out)
		return out
	}
	if n := names(got.Containers); !slices.Equal(n, []string{"hostnet", "root"}) || got.CheckedContainers != 3 {
		t.Fatalf("containers: %v of %d", n, got.CheckedContainers)
	}
	for _, c := range got.Containers {
		if c.Name == "root" && (!slices.Contains(c.Reasons, "privileged containers") || !slices.Contains(c.Reasons, "bind mounts") || c.Detail != "alpine") {
			t.Fatalf("root: %+v", c)
		}
		if c.Name == "hostnet" && (!slices.Contains(c.Reasons, "host namespaces") || !slices.Contains(c.Reasons, "bind mounts")) {
			t.Fatalf("hostnet: %+v", c)
		}
	}
	if n := names(got.Services); !slices.Equal(n, []string{"agent"}) || got.CheckedServices != 2 {
		t.Fatalf("services: %v of %d", n, got.CheckedServices)
	}
	if n := names(got.Stacks); !slices.Equal(n, []string{"onhost", "tools"}) || got.CheckedStacks != 3 {
		t.Fatalf("stacks: %v of %d", n, got.CheckedStacks)
	}

	// A Git Stack is checked with what Compose rendered at its last
	// deploy; without one it is listed as unchecked.
	if _, err := m.DB.Exec(ctx, `INSERT INTO stacks(id,environment_id,name,definition,configuration) VALUES($1,$2,'repo',$3,$4)`, platform.ID(), env, m.Vault.Seal(""), m.Vault.Seal(`{"source":"git"}`)); err != nil {
		t.Fatal(err)
	}
	got, err = m.RestrictionFindings(ctx, env)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, s := range got.Stacks {
		if s.Name == "repo" {
			found = strings.Contains(s.Unchecked, "Not deployed") && len(s.Reasons) == 0 && s.Detail == "Git"
		}
	}
	if !found {
		t.Fatalf("Git Stack without a deploy: %+v", got.Stacks)
	}
	reasons, unchecked := m.checkGitRestrictedConfig("repo", "name: repo\nservices:\n  web:\n    image: nginx\n    network_mode: host\n")
	if unchecked != "" || !slices.Contains(reasons, "host namespaces") {
		t.Fatalf("rendered Git Stack: %v %q", reasons, unchecked)
	}
	if reasons, _ := m.checkGitRestrictedConfig("repo", "name: repo\nservices:\n  web:\n    image: nginx\n    volumes: [{type: volume, source: repo_data, target: /data}]\nvolumes:\n  data: {name: repo_data}\n"); len(reasons) != 0 {
		t.Fatalf("project volume in a rendered Git Stack: %v", reasons)
	}

	// Engines that are not Swarm managers have no services to check.
	swarm = false
	got, err = m.RestrictionFindings(ctx, env)
	if err != nil || len(got.Services) != 0 || got.CheckedServices != 0 {
		t.Fatalf("no Swarm: %+v %v", got, err)
	}
}
