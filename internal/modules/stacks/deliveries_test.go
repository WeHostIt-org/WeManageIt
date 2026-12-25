package stacks

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"

	"wemanageit/internal/modules/environments"
	"wemanageit/internal/modules/jobs"
	"wemanageit/internal/sharedvalues"
)

// TestDeliveriesHelper stands in for Compose: it answers with its last
// --file, its arguments and what of the environment matters here.
func TestDeliveriesHelper(*testing.T) {
	i := slices.Index(os.Args, "--wmi-deliveries-helper")
	if i < 0 {
		return
	}
	last := ""
	for n, a := range os.Args {
		if a == "--file" {
			last = os.Args[n+1]
		}
	}
	b, _ := os.ReadFile(last)
	fmt.Println(strings.Join(os.Args[i+1:], "|"))
	fmt.Println(string(b))
	for _, k := range []string{"PLAIN", "ON_DISK", "IN_MEMORY", "WMI_SECRET_ON_DISK", "WMI_SECRET_FILES"} {
		_, set := os.LookupEnv(k)
		fmt.Printf("%s=%v\n", k, set)
	}
	os.Exit(0)
}

func TestDeliveries(t *testing.T) {
	c := Configuration{Bindings: map[string]string{"PLAIN": "A", "ON_DISK": "B", "IN_MEMORY": "C"}, Deliveries: map[string]string{"ON_DISK": "file", "IN_MEMORY": "memory"}, SecretOwner: "1000:1001", Arguments: map[string][]string{"deploy": {"--no-recreate", "--wait"}}}
	if err := validateConfiguration(c, "services: {}"); err != nil {
		t.Fatal(err)
	}
	for name, change := range map[string]func(*Configuration){
		"unknown way":   func(c *Configuration) { c.Deliveries = map[string]string{"PLAIN": "email"} },
		"not bound":     func(c *Configuration) { c.Deliveries = map[string]string{"OTHER": "file"} },
		"owner by name": func(c *Configuration) { c.SecretOwner = "app" },
		"own commands":  func(c *Configuration) { c.Commands = map[string]StackCommand{"deploy": {Mode: "script"}} },
	} {
		bad := c
		change(&bad)
		if validateDeliveries(bad) == nil {
			t.Errorf("%s was taken", name)
		}
	}

	values := map[string]string{"PLAIN": "value-plain", "ON_DISK": "value-disk", "IN_MEMORY": "value-memory"}
	c.deliver(values)
	if len(values) != 2 || values["PLAIN"] != "value-plain" || values["WMI_SECRET_ON_DISK"] != "value-disk" {
		t.Fatalf("Compose would get %v", values)
	}

	changed, asked, done := true, SecretFiles{}, 0
	m := &Module{
		command: func(ctx context.Context, _ string, args ...string) *exec.Cmd {
			return exec.CommandContext(ctx, os.Args[0], append([]string{"-test.run=TestDeliveriesHelper", "--", "--wmi-deliveries-helper"}, args...)...)
		},
		SecretFiles: func(_ context.Context, in SecretFiles) (SecretFilesState, error) {
			asked = in
			return SecretFilesState{Dir: "/run/wemanageit-files/stack-1", Changed: changed, Done: func(context.Context) { done++ }}, nil
		},
	}
	run := func(m *Module, action string) string {
		t.Helper()
		raw, _ := json.Marshal(execution{Action: action, Name: "shop", Definition: "services: {}", StackID: "s1", Environment: environments.Environment{ID: "e1", Endpoint: "unix:///var/run/docker.sock"}, Options: &ExecutionOptions{Configuration: c, Variables: values, Consumer: &sharedvalues.Consumer{Kind: "stack", ID: "s1"}}})
		var out jobs.Output
		if err := m.execute(context.Background(), raw, &out); err != nil {
			t.Fatal(err, out.String())
		}
		return out.String()
	}
	out := run(m, "deploy")
	for _, want := range []string{"environment: WMI_SECRET_ON_DISK", "PLAIN=true", "ON_DISK=false", "IN_MEMORY=false", "WMI_SECRET_ON_DISK=true", "WMI_SECRET_FILES=true", "--wait|--force-recreate"} {
		if !strings.Contains(out, want) {
			t.Errorf("no %q in\n%s", want, out)
		}
	}
	if strings.Contains(out, "value-") || strings.Contains(out, "--no-recreate") || strings.Contains(out, "IN_MEMORY:") {
		t.Errorf("%s", out)
	}
	if done != 1 || !asked.Deploy || asked.UID != 1000 || asked.GID != 1001 || asked.StackID != "s1" || asked.Server != "e1" {
		t.Fatalf("%+v, recorded %d times", asked, done)
	}
	// Nothing changed: the containers stay, and other actions know the
	// secrets too, without delivering any.
	changed = false
	if out = run(m, "deploy"); strings.Contains(out, "--force-recreate") {
		t.Error("containers are made again although nothing changed")
	}
	if out = run(m, "stop"); !strings.Contains(out, "WMI_SECRET_ON_DISK") || asked.Deploy || done != 2 {
		t.Errorf("stop: %s", out)
	}
	// Without who gets them, nothing is asked for and nothing runs.
	asked = SecretFiles{}
	raw, _ := json.Marshal(execution{Action: "deploy", Name: "shop", Definition: "services: {}", StackID: "s1", Environment: environments.Environment{ID: "e1", Endpoint: "unix:///var/run/docker.sock"}, Options: &ExecutionOptions{Configuration: c, Variables: values}})
	if err := m.execute(context.Background(), raw, &jobs.Output{}); err == nil || !strings.Contains(err.Error(), "does not say which Stack") || asked.StackID != "" {
		t.Error("secrets were delivered without a consumer", err)
	}
	// An agent gets the directory from Core, or refuses.
	agent := &Module{command: m.command}
	raw, _ = json.Marshal(execution{Action: "deploy", Name: "shop", Definition: "services: {}", Environment: environments.Environment{Endpoint: "unix:///var/run/docker.sock"}, Options: &ExecutionOptions{Configuration: c, Variables: values}})
	if agent.execute(context.Background(), raw, &jobs.Output{}) == nil {
		t.Error("a Stack was deployed without its files in memory")
	}
	values["WMI_SECRET_FILES"] = "/run/wemanageit-files/stack-1"
	if out = run(agent, "deploy"); !strings.Contains(out, "WMI_SECRET_FILES=true") {
		t.Error(out)
	}
}
