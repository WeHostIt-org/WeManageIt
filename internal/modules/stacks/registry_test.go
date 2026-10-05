package stacks

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"wemanageit/internal/modules/environments"
)

// TestRegistryConfigHelper stands in for docker compose: it prints the
// registry credentials Compose would read from DOCKER_CONFIG.
func TestRegistryConfigHelper(t *testing.T) {
	if len(os.Args) < 2 || os.Args[len(os.Args)-1] != "--wmi-registry-helper" {
		return
	}
	b, err := os.ReadFile(filepath.Join(os.Getenv("DOCKER_CONFIG"), "config.json"))
	if err != nil {
		fmt.Print("no-config")
	} else {
		fmt.Print("config:" + string(b))
	}
	os.Exit(0)
}

func registryHelper(ctx context.Context, _ string, _ ...string) *exec.Cmd {
	return exec.CommandContext(ctx, os.Args[0], "-test.run=TestRegistryConfigHelper", "--", "--wmi-registry-helper")
}

const definition = "services:\n  web:\n    image: ghcr.io/team/web:1\n"

func TestComposeReceivesRegistryCredentials(t *testing.T) {
	ctx := context.Background()
	config := `{"auths":{"ghcr.io":{"auth":"dXNlcjp0b2tlbg=="}}}`
	asked := ""
	core := &Module{command: registryHelper, RegistryConfig: func(_ context.Context, id string) ([]byte, error) {
		asked = id
		return []byte(config), nil
	}}
	env := environments.Environment{ID: "env-1", Endpoint: "unix:///var/run/docker.sock"}
	var out bytes.Buffer
	if err := core.ExecuteDefinition(ctx, "validate", "app", definition, env, nil, &out); err != nil {
		t.Fatal(err, out.String())
	}
	if asked != "env-1" || !strings.Contains(out.String(), "config:"+config) {
		t.Fatalf("Core run: asked=%q output=%q", asked, out.String())
	}

	// Without applicable registries, Compose gets an empty configuration directory.
	none := &Module{command: registryHelper, RegistryConfig: func(context.Context, string) ([]byte, error) { return nil, nil }}
	out.Reset()
	none.ExecuteDefinition(ctx, "validate", "app", definition, env, nil, &out)
	if !strings.Contains(out.String(), "no-config") {
		t.Fatalf("unexpected config: %q", out.String())
	}

	// Core sends credentials to agents with the versioned Compose task, even
	// for legacy single-definition runs, and only when a registry applies.
	var sent []byte
	legacy := false
	agentEnv := &environments.Module{
		AgentComposeV2: func(_ context.Context, id, action, project, def string, options []byte, _ io.Writer) error {
			sent = options
			return nil
		},
		AgentCompose: func(context.Context, string, string, string, string, io.Writer) error { legacy = true; return nil },
	}
	remote := environments.Environment{ID: "env-2", Endpoint: "agent://agent-1"}
	core.Environments = agentEnv
	if err := core.ExecuteDefinition(ctx, "deploy", "app", definition, remote, nil, &out); err != nil {
		t.Fatal(err)
	}
	var opts ExecutionOptions
	if json.Unmarshal(sent, &opts) != nil || string(opts.DockerConfig) != config || legacy {
		t.Fatalf("agent options %s legacy=%v", sent, legacy)
	}
	none.Environments = agentEnv
	if err := none.ExecuteDefinition(ctx, "deploy", "app", definition, remote, nil, &out); err != nil || !legacy {
		t.Fatalf("legacy path without credentials: %v %v", err, legacy)
	}

	// The agent writes what Core sent; it never resolves credentials itself.
	agent := &Module{command: registryHelper}
	out.Reset()
	if err := agent.ExecuteBundle(ctx, "validate", "app", definition, sent, environments.Environment{Endpoint: "unix:///var/run/docker.sock"}, nil, &out); err != nil {
		t.Fatal(err, out.String())
	}
	if !strings.Contains(out.String(), "config:"+config) {
		t.Fatalf("agent run: %q", out.String())
	}
	bad, _ := json.Marshal(map[string]any{"dockerConfig": json.RawMessage(`{"auths":{"x":{"auth":"` + strings.Repeat("a", 300<<10) + `"}}}`)})
	if err := agent.ExecuteBundle(ctx, "validate", "app", definition, bad, environments.Environment{Endpoint: "unix:///var/run/docker.sock"}, nil, &out); err == nil || !strings.Contains(err.Error(), "registry credentials") {
		t.Fatalf("oversized credentials: %v", err)
	}
}
