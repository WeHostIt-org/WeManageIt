package stacks

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"wemanageit/internal/modules/environments"
	"wemanageit/internal/modules/jobs"
)

// TestResolvedHelper stands in for docker: `config` prints the model in the
// file named after --wmi-resolved-helper (or fails when it holds "fail"),
// anything else records that Compose ran.
func TestResolvedHelper(t *testing.T) {
	index := -1
	for i, arg := range os.Args {
		if arg == "--wmi-resolved-helper" {
			index = i + 1
		}
	}
	if index < 0 {
		return
	}
	model, _ := os.ReadFile(os.Args[index])
	args := os.Args[index+1:]
	for _, a := range args {
		if a == "config" {
			if string(model) == "fail" {
				fmt.Fprintln(os.Stderr, "invalid interpolation format")
				os.Exit(1)
			}
			fmt.Print(string(model))
			os.Exit(0)
		}
	}
	fmt.Println("COMPOSE RAN " + strings.Join(args, " "))
	os.Exit(0)
}

// TestRestrictionsCheckResolvedModel checks that a deploy to a restricted
// environment checks the configuration Compose resolves, not Core's own
// interpolation (security record 17, H-7): an env file value that refers to
// another variable passes the file check but not this one.
func TestRestrictionsCheckResolvedModel(t *testing.T) {
	modelFile := filepath.Join(t.TempDir(), "model.json")
	setModel := func(model string) {
		if err := os.WriteFile(modelFile, []byte(model), 0600); err != nil {
			t.Fatal(err)
		}
	}
	m := &Module{command: func(ctx context.Context, _ string, args ...string) *exec.Cmd {
		return exec.CommandContext(ctx, os.Args[0], append([]string{"-test.run=TestResolvedHelper", "--", "--wmi-resolved-helper", modelFile}, args...)...)
	}}
	definition := "services:\n  web:\n    image: nginx\n    volumes: [\"${ROOT}:/host\"]\n"
	deploy := func(env environments.Environment, security *environments.Security) (string, error) {
		payload, _ := json.Marshal(execution{Action: "deploy", Name: "shop", Definition: definition, Environment: env, Options: &ExecutionOptions{
			Configuration: Configuration{Source: "editor", EnvFile: "A=/\nROOT=${A}\n"},
			Security:      security,
		}})
		var out jobs.Output
		err := m.execute(context.Background(), payload, &out)
		return out.String(), err
	}
	restricted := environments.Environment{Name: "prod", Endpoint: "unix:///var/run/docker.sock", Security: environments.Security{DenyBindMounts: true}}

	// Compose expands ROOT to "/", so the resolved model binds the host root.
	setModel(`{"name":"shop","services":{"web":{"image":"nginx","volumes":[{"type":"bind","source":"/","target":"/host"}]}}}`)
	out, err := deploy(restricted, nil)
	if err == nil || !strings.Contains(err.Error(), "bind mounts") || strings.Contains(out, "COMPOSE RAN") {
		t.Fatalf("resolved bind mount: err=%v out=%s", err, out)
	}
	// An agent gets the restrictions with the task, not in its environment.
	out, err = deploy(environments.Environment{Endpoint: "unix:///var/run/docker.sock"}, &environments.Security{DenyBindMounts: true})
	if err == nil || !strings.Contains(err.Error(), "bind mounts") || strings.Contains(out, "COMPOSE RAN") {
		t.Fatalf("agent restrictions: err=%v out=%s", err, out)
	}
	// Restrictions in the task only add to the environment's.
	out, err = deploy(restricted, &environments.Security{})
	if err == nil || strings.Contains(out, "COMPOSE RAN") {
		t.Fatalf("empty task restrictions lifted the environment's: err=%v out=%s", err, out)
	}
	// Rendering failures fail closed.
	setModel("fail")
	out, err = deploy(restricted, nil)
	if err == nil || !strings.Contains(err.Error(), "invalid interpolation format") || strings.Contains(out, "COMPOSE RAN") {
		t.Fatalf("render failure: err=%v out=%s", err, out)
	}
	// A clean model deploys.
	setModel(`{"name":"shop","services":{"web":{"image":"nginx","volumes":[{"type":"volume","source":"data","target":"/host"}]}},"volumes":{"data":{"name":"shop_data"}}}`)
	if out, err = deploy(restricted, nil); err != nil || !strings.Contains(out, "COMPOSE RAN") {
		t.Fatalf("clean model: err=%v out=%s", err, out)
	}
	// Without restrictions, nothing is rendered first.
	setModel("fail")
	if out, err = deploy(environments.Environment{Endpoint: "unix:///var/run/docker.sock"}, nil); err != nil || !strings.Contains(out, "COMPOSE RAN") {
		t.Fatalf("unrestricted: err=%v out=%s", err, out)
	}
}

// TestRestrictionsForAgents checks the restrictions an agent task carries.
func TestRestrictionsForAgents(t *testing.T) {
	if restrictionsFor(environments.Security{}) != nil {
		t.Fatal("no restrictions should send none")
	}
	if s := restrictionsFor(environments.Security{DenyPrivileged: true}); s == nil || !s.DenyPrivileged {
		t.Fatal("restrictions not carried")
	}
}
