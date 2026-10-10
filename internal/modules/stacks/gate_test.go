package stacks

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"slices"
	"strings"
	"sync"
	"testing"

	"wemanageit/internal/modules/environments"
)

// TestGateHelper stands in for docker compose: config --images lists the
// project's images.
func TestGateHelper(t *testing.T) {
	i := slices.Index(os.Args, "--wmi-gate-helper")
	if i < 0 {
		return
	}
	if slices.Contains(os.Args[i:], "--images") {
		fmt.Println("ghcr.io/team/web:1")
		fmt.Println("redis:7")
	}
	os.Exit(0)
}

// TestDeployGate runs the vulnerability gate before a deploy: Compose pull
// and images actions of the same project, then up only if the gate passes.
func TestDeployGate(t *testing.T) {
	for action, want := range map[string]string{"pull": "pull --ignore-buildable --policy missing", "images": "config --images"} {
		if args, err := composeArgs(action); err != nil || strings.Join(args, " ") != want {
			t.Fatalf("%s: %v %v", action, args, err)
		}
	}
	var mu sync.Mutex
	calls := []string{}
	m := &Module{command: func(ctx context.Context, _ string, args ...string) *exec.Cmd {
		mu.Lock()
		i := slices.Index(args, "--file")
		calls = append(calls, strings.Join(args[i+2:], " "))
		mu.Unlock()
		return exec.CommandContext(ctx, os.Args[0], append([]string{"-test.run=^TestGateHelper$", "--", "--wmi-gate-helper"}, args...)...)
	}}
	var listed string
	var block error
	m.Gate = func(ctx context.Context, env environments.Environment, project string, compose func(string, io.Writer) error, out io.Writer) error {
		if project != "shop" || env.ID != "env-1" {
			t.Fatalf("gate for %s on %+v", project, env)
		}
		if err := compose("pull", out); err != nil {
			return err
		}
		var b bytes.Buffer
		if err := compose("images", &b); err != nil {
			return err
		}
		listed = b.String()
		return block
	}
	env := environments.Environment{ID: "env-1", Endpoint: "unix:///var/run/docker.sock"}
	var out bytes.Buffer
	if err := m.ExecuteDefinition(context.Background(), "deploy", "shop", "services: {}\n", env, nil, &out); err != nil {
		t.Fatal(err, out.String())
	}
	if !slices.Equal(calls, []string{"pull --ignore-buildable --policy missing", "config --images", "up -d --remove-orphans"}) || !strings.Contains(listed, "ghcr.io/team/web:1\nredis:7") {
		t.Fatalf("calls %q, listed %q", calls, listed)
	}
	// A blocked gate stops before up; other actions are not gated.
	calls, block = nil, errors.New("Blocked by the vulnerability gate")
	if err := m.ExecuteDefinition(context.Background(), "deploy", "shop", "services: {}\n", env, nil, &out); err == nil || len(calls) != 2 {
		t.Fatalf("blocked deploy ran %q: %v", calls, err)
	}
	calls = nil
	if err := m.ExecuteDefinition(context.Background(), "stop", "shop", "services: {}\n", env, nil, &out); err != nil || !slices.Equal(calls, []string{"stop"}) {
		t.Fatalf("stop: %q %v", calls, err)
	}
}
