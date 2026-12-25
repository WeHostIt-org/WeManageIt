package stacks

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"wemanageit/internal/agentprotocol"
)

// Relocate Stack end to end on Core: previewed, queued and run against a
// Server whose agent records what it was asked for.
func TestRelocateRoutes(t *testing.T) {
	m, h, u, env := stackFixture(t)
	ctx := context.Background()
	if _, err := m.DB.Exec(ctx, `UPDATE environments SET endpoint='agent://agent-1' WHERE id=$1`, env); err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	steps, failAt := []string{}, ""
	var started ExecutionOptions
	step := func(name string) error {
		mu.Lock()
		defer mu.Unlock()
		steps = append(steps, name)
		if failAt == name {
			return errors.New(name + " failed")
		}
		return nil
	}
	m.Environments.AgentStackRelocate = func(_ context.Context, id, op string, in agentprotocol.RelocateRequest, p *agentprotocol.RelocatePreview, _ io.Writer) error {
		if id != "agent-1" || in.EnvironmentID != "" {
			return errors.New("unexpected agent task")
		}
		if op == agentprotocol.RelocatePreviewOp {
			*p = agentprotocol.RelocatePreview{Source: in.Source, Destination: "/var/lib/wemanageit-agent/projects/" + in.Project, Containers: []agentprotocol.RelocateContainer{{ID: "c1", Service: "web", Running: true}}}
			return nil
		}
		return step(op)
	}
	m.Environments.AgentComposeV2 = func(_ context.Context, _, action, _, _ string, options []byte, _ io.Writer) error {
		mu.Lock()
		started = ExecutionOptions{}
		_ = json.Unmarshal(options, &started)
		mu.Unlock()
		return step(action)
	}
	// Each execution below otherwise waits up to a second to be found, and
	// another for its state.
	m.Jobs.PollInterval = 50 * time.Millisecond
	run, cancel := context.WithCancel(ctx)
	done := make(chan error, 1)
	go func() { done <- m.Jobs.Run(run) }()
	t.Cleanup(func() {
		cancel()
		select {
		case <-done:
		case <-time.After(2 * time.Minute):
			t.Error("dispatcher did not stop")
		}
	})
	create := func(name, dir string) string {
		var saved struct{ ID string }
		_ = json.Unmarshal(stackRequest(t, h, u, "POST", "/api/stacks", map[string]any{"environmentId": env, "name": name, "definition": "",
			"configuration": map[string]any{"source": "host", "hostFiles": []string{dir + "/compose.yaml"}, "workingDirectory": dir}}, 200), &saved)
		return saved.ID
	}
	const source, dest = "/opt/other/shop", "/var/lib/wemanageit-agent/projects/shop"
	shop := create("shop", source)
	path := "/api/stacks/" + shop + "/relocate"
	load := func() Stack {
		t.Helper()
		s, err := m.load(ctx, shop)
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	move := func(fail string, body map[string]any) (string, string) {
		t.Helper()
		mu.Lock()
		steps, failAt = []string{}, fail
		mu.Unlock()
		if body == nil {
			body = map[string]any{}
		}
		j, _ := queued(t, m, stackRequest(t, h, u, "POST", path, body, 202))
		end := settled(t, m, j.ID)
		mu.Lock()
		defer mu.Unlock()
		return end.State + ": " + end.Output, strings.Join(steps, " ")
	}
	if !load().Relocatable {
		t.Fatal("not relocatable")
	}

	// Another Stack in the same directory blocks it.
	other := create("other", source+"/sub")
	var p agentprotocol.RelocatePreview
	_ = json.Unmarshal(stackRequest(t, h, u, "POST", path+"/preview", nil, 200), &p)
	if len(p.Blockers) != 1 || !strings.Contains(p.Blockers[0], "also uses "+source) {
		t.Fatalf("%q", p.Blockers)
	}
	if out, ran := move("", nil); ran != "" || !strings.Contains(out, "Nothing was changed") {
		t.Fatal(ran, out)
	}
	stackRequest(t, h, u, "DELETE", "/api/stacks/"+other, nil, 200)
	stackRequest(t, h, u, "POST", path, map[string]any{"version": 99}, 409)

	// Whatever fails, the Stack is put back and its settings are unchanged.
	for fail, want := range map[string]string{"copy": "copy restore", "deploy": "copy deploy restore", "check": "copy deploy check restore"} {
		if out, ran := move(fail, nil); ran != want || !strings.HasPrefix(out, "failed") || !strings.Contains(out, "runs from "+source+" as before") {
			t.Fatalf("%s: %s\n%s", fail, ran, out)
		}
		if s := load(); s.Configuration.WorkingDirectory != source || len(s.KeptDirectories) != 0 {
			t.Fatalf("%+v", s)
		}
	}
	out, ran := move("", map[string]any{"keepStopped": true})
	if ran != "copy create check" || !strings.HasPrefix(out, "succeeded") {
		t.Fatal(ran, out)
	}
	if started.RelocatedFrom != source || started.Configuration.WorkingDirectory != dest {
		t.Fatalf("%+v", started)
	}
	s := load()
	if s.Relocatable || s.Configuration.WorkingDirectory != dest || s.Configuration.HostFiles[0] != dest+"/compose.yaml" || len(s.KeptDirectories) != 1 || s.KeptDirectories[0].Path != source {
		t.Fatalf("%+v", s)
	}
	outcomes := []string{}
	rows, err := m.DB.Query(ctx, `SELECT action||' '||outcome||' '||actor FROM audit WHERE resource=$1 AND action LIKE 'stack.relocat%'`, shop)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var line string
		_ = rows.Scan(&line)
		outcomes = append(outcomes, line)
	}
	rows.Close()
	slices.Sort(outcomes)
	count := func(line string) int {
		return len(slices.DeleteFunc(slices.Clone(outcomes), func(l string) bool { return l != line }))
	}
	if count("stack.relocate success stack-admin") != 5 || count("stack.relocated failure stack-admin") != 3 || count("stack.relocated success stack-admin") != 1 {
		t.Fatalf("audit %q", outcomes)
	}

	// The old directory goes only when named exactly and unused.
	for _, dir := range []string{"", "/opt/other", source + "/data", source + "/", "/etc"} {
		stackRequest(t, h, u, "DELETE", path+"/old-directory", map[string]string{"path": dir}, 409)
	}
	user := create("user", source)
	stackRequest(t, h, u, "DELETE", path+"/old-directory", map[string]string{"path": source}, 409)
	stackRequest(t, h, u, "DELETE", "/api/stacks/"+user, nil, 200)
	j, _ := queued(t, m, stackRequest(t, h, u, "DELETE", path+"/old-directory", map[string]string{"path": source}, 202))
	if got := settled(t, m, j.ID); got.State != "succeeded" {
		t.Fatalf("%+v", got)
	}
	mu.Lock()
	last := steps[len(steps)-1]
	mu.Unlock()
	if s = load(); last != "remove" || len(s.KeptDirectories) != 0 {
		t.Fatalf("%s %+v", last, s.KeptDirectories)
	}
}

// An older agent refuses at the preview, before anything is stopped.
func TestRelocateOldAgent(t *testing.T) {
	m, h, u, env := stackFixture(t)
	if _, err := m.DB.Exec(context.Background(), `UPDATE environments SET endpoint='agent://agent-1' WHERE id=$1`, env); err != nil {
		t.Fatal(err)
	}
	m.Environments.AgentStackRelocate = func(context.Context, string, string, agentprotocol.RelocateRequest, *agentprotocol.RelocatePreview, io.Writer) error {
		return errors.New("This Server's agent predates Relocate Stack. Upgrade the agent")
	}
	var saved struct{ ID string }
	_ = json.Unmarshal(stackRequest(t, h, u, "POST", "/api/stacks", map[string]any{"environmentId": env, "name": "shop", "definition": "",
		"configuration": map[string]any{"source": "host", "hostFiles": []string{"/opt/shop/compose.yaml"}, "workingDirectory": "/opt/shop"}}, 200), &saved)
	if b := stackRequest(t, h, u, "POST", "/api/stacks/"+saved.ID+"/relocate/preview", nil, 409); !strings.Contains(string(b), "Upgrade the agent") {
		t.Fatalf("%s", b)
	}
	// A Stack without a working directory has nothing to move.
	_ = json.Unmarshal(stackRequest(t, h, u, "POST", "/api/stacks", map[string]any{"environmentId": env, "name": "plain", "definition": "services: {}\n"}, 200), &saved)
	stackRequest(t, h, u, "POST", "/api/stacks/"+saved.ID+"/relocate", map[string]any{}, 409)
}
