package stacks

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
	"wemanageit/internal/modules/environments"
	"wemanageit/internal/modules/jobs"
)

// The test binary stands in for docker to verify real process lifecycle and temp-file cleanup.
func TestComposeHelper(t *testing.T) {
	index := -1
	for i, arg := range os.Args {
		if arg == "--wmi-compose-helper" {
			index = i + 1
			break
		}
	}
	if index < 0 {
		return
	}
	args := os.Args[index:]
	var file string
	for i, arg := range args {
		if arg == "--file" {
			file = args[i+1]
		}
	}
	b, err := os.ReadFile(file)
	if err != nil || !strings.Contains(string(b), "snapshot-secret") {
		os.Exit(4)
	}
	if os.Getenv("DATABASE_URL") != "" || os.Getenv("DOCKER_HOST") != "unix:///var/run/docker.sock" {
		os.Exit(5)
	}
	fmt.Println("FILE=" + file)
	fmt.Println(strings.Join(args, "|"))
	if args[len(args)-1] == "stop" {
		time.Sleep(10 * time.Second)
	}
	os.Exit(0)
}
func TestComposeProcessArgumentsAndCleanup(t *testing.T) {
	m := &Module{command: func(ctx context.Context, _ string, args ...string) *exec.Cmd {
		return exec.CommandContext(ctx, os.Args[0], append([]string{"-test.run=TestComposeHelper", "--", "--wmi-compose-helper"}, args...)...)
	}}
	payload, _ := json.Marshal(execution{Action: "deploy", Name: "safe-project", Definition: "# snapshot-secret\nservices: {}", Environment: environments.Environment{Endpoint: "unix:///var/run/docker.sock"}})
	var output jobs.Output
	if err := m.execute(context.Background(), payload, &output); err != nil {
		t.Fatal(err, output.String())
	}
	if !strings.Contains(output.String(), "compose|--ansi|never|--project-name|safe-project|--file|") || !strings.Contains(output.String(), "up|-d|--remove-orphans") {
		t.Fatal("incorrect arguments", output.String())
	}
	for _, line := range strings.Split(output.String(), "\n") {
		if strings.HasPrefix(line, "FILE=") {
			if _, err := os.Stat(strings.TrimPrefix(line, "FILE=")); !os.IsNotExist(err) {
				t.Fatal("temporary definition not removed")
			}
		}
	}
}
func TestComposeProcessCancellation(t *testing.T) {
	m := &Module{command: func(ctx context.Context, _ string, args ...string) *exec.Cmd {
		return exec.CommandContext(ctx, os.Args[0], append([]string{"-test.run=TestComposeHelper", "--", "--wmi-compose-helper"}, args...)...)
	}}
	payload, _ := json.Marshal(execution{Action: "stop", Name: "test", Definition: "# snapshot-secret", Environment: environments.Environment{Endpoint: "unix:///var/run/docker.sock"}})
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	var output jobs.Output
	start := time.Now()
	err := m.execute(ctx, payload, &output)
	if err == nil || time.Since(start) > 3*time.Second {
		t.Fatal("process was not cancelled promptly", err)
	}
	if !strings.Contains(err.Error(), "verify the project") {
		t.Fatal("missing remote-state warning")
	}
}

func TestCreateAction(t *testing.T) {
	args, err := composeArgs("create")
	if err != nil || strings.Join(args, " ") != "up --no-start" {
		t.Fatalf("create: %v %v", args, err)
	}
}
