package stacks

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"
	"testing"
	"time"

	"wemanageit/internal/modules/jobs"
	"wemanageit/internal/platform"
)

// queued opens the execution a request queued.
func queued(t *testing.T, m *Module, raw []byte) (jobs.Job, execution) {
	t.Helper()
	var j jobs.Job
	if err := json.Unmarshal(raw, &j); err != nil || j.ID == "" {
		t.Fatalf("not queued: %s", raw)
	}
	var sealed string
	if err := m.DB.QueryRow(context.Background(), `SELECT payload FROM jobs WHERE id=$1`, j.ID).Scan(&sealed); err != nil {
		t.Fatal(err)
	}
	opened, err := m.Vault.Open(sealed)
	if err != nil {
		t.Fatal(err)
	}
	var in execution
	if err = json.Unmarshal([]byte(opened), &in); err != nil {
		t.Fatal(err)
	}
	return j, in
}

// settled waits for the dispatcher to finish an execution. It gives up when
// the dispatcher has not looked for work and the execution has not changed
// for two minutes: a busy machine takes long, but it goes on. An execution
// that a working dispatcher leaves alone is given five.
func settled(t *testing.T, m *Module, id string) jobs.Job {
	t.Helper()
	began := time.Now()
	moved, state, beat := began, "", time.Time{}
	for {
		j, err := m.Jobs.Get(context.Background(), id)
		if err != nil {
			t.Fatal(err)
		}
		if j.State != "pending" && j.State != "running" {
			return j
		}
		if b := m.Jobs.Heartbeat(); j.State != state || !b.Equal(beat) {
			moved, state, beat = time.Now(), j.State, b
		}
		if time.Since(moved) > 2*time.Minute || time.Since(began) > 5*time.Minute {
			t.Fatalf("execution %s is still %s after %s; dispatcher %+v", id, j.State, time.Since(began).Round(time.Second), m.Jobs.Health())
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// Pull Images end to end: queued through the API like a deploy, run by the
// dispatcher on the Server's (fake) agent, its progress and result kept for
// the Stack and its execution; Recreate and Pull and Redeploy queue deploys
// that pull no image or every image.
func TestPullImagesRoutes(t *testing.T) {
	m, h, u, env := stackFixture(t)
	ctx := context.Background()
	if _, err := m.DB.Exec(ctx, `UPDATE environments SET endpoint='agent://agent-1' WHERE id=$1`, env); err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	pulled := false
	tasks := []string{}
	m.Environments.AgentComposeV2 = func(_ context.Context, agent, action, project, _ string, options []byte, out io.Writer) error {
		var opts ExecutionOptions
		if agent != "agent-1" || project != "shop" || json.Unmarshal(options, &opts) != nil {
			return errors.New("unexpected agent task")
		}
		mu.Lock()
		defer mu.Unlock()
		tasks = append(tasks, fmt.Sprintf("%s pull=%v local=%v services=%s", action, opts.Pull, opts.Local, strings.Join(opts.Services, ",")))
		if action == "pull" {
			fmt.Fprint(out, " web Pulling \n web Pulled \n")
			pulled = true
		}
		return nil
	}
	old := localImage{ID: "sha256:old", Tags: []string{"nginx:latest"}, Digests: []string{"nginx@sha256:d1"}}
	m.snapshot = func(context.Context, string, string) (imageSnapshot, error) {
		mu.Lock()
		defer mu.Unlock()
		s := snapshotOf(map[string]string{"web": "sha256:old"}, map[string]string{"web": "nginx:latest"}, old)
		if pulled {
			s.Images = []localImage{{ID: "sha256:old"}, {ID: "sha256:new", Tags: []string{"nginx:latest"}, Digests: []string{"nginx@sha256:d2"}}}
		}
		return s, nil
	}
	refreshed := []string{}
	m.RefreshUpdates = func(_ context.Context, id string, online bool) error {
		mu.Lock()
		defer mu.Unlock()
		if id == env {
			refreshed = append(refreshed, fmt.Sprint(online))
		}
		return nil
	}
	run, cancel := context.WithCancel(ctx)
	done := make(chan error, 1)
	go func() { done <- m.Jobs.Run(run) }()
	t.Cleanup(func() {
		cancel()
		select {
		case <-done:
		case <-time.After(10 * time.Second):
			t.Error("dispatcher did not stop")
		}
	})

	definition := "services:\n  web:\n    image: nginx:latest\n  db:\n    image: postgres:16\n"
	raw := stackRequest(t, h, u, "POST", "/api/stacks", map[string]any{"environmentId": env, "name": "shop", "definition": definition}, 200)
	var saved struct {
		ID      string `json:"id"`
		Version int    `json:"version"`
	}
	_ = json.Unmarshal(raw, &saved)
	if b := stackRequest(t, h, u, "GET", "/api/stacks/"+saved.ID+"/pull", nil, 200); strings.TrimSpace(string(b)) != "null" {
		t.Fatalf("no pull yet: %s", b)
	}

	j, in := queued(t, m, stackRequest(t, h, u, "POST", "/api/stacks/"+saved.ID+"/pull", map[string]any{"version": saved.Version, "services": []string{"web"}}, 202))
	if j.Kind != "compose.pull" || in.Action != "pull" || in.Options == nil || !in.Options.Pull || strings.Join(in.Options.Services, ",") != "web" || in.StackID != saved.ID {
		t.Fatalf("pull job %s %+v", j.Kind, in.Options)
	}
	var action, details string
	if err := m.DB.QueryRow(ctx, `SELECT action,details::text FROM audit WHERE resource=$1 ORDER BY id DESC LIMIT 1`, saved.ID).Scan(&action, &details); err != nil || action != "stack.pull" || !strings.Contains(details, j.ID) {
		t.Fatalf("audit %s %s %v", action, details, err)
	}
	finished := settled(t, m, j.ID)
	if finished.State != "succeeded" || !strings.Contains(finished.Output, "web: pulled a newer nginx:latest (d1 → d2)") {
		t.Fatalf("pull %s: %s", finished.State, finished.Output)
	}
	if finished.Progress == nil || finished.Progress.Percent == nil || *finished.Progress.Percent != 100 || !strings.Contains(fmt.Sprint(finished.Progress.Data["images"]), "updated") {
		t.Fatalf("progress %+v", finished.Progress)
	}
	var latest PullResult
	if err := json.Unmarshal(stackRequest(t, h, u, "GET", "/api/stacks/"+saved.ID+"/pull", nil, 200), &latest); err != nil {
		t.Fatal(err)
	}
	if latest.JobID != j.ID || len(latest.Services) != 1 || latest.Services[0].State != "updated" || !latest.Services[0].Recreate || latest.Services[0].After.Digest != "sha256:d2" || latest.Services[0].Running.Digest != "sha256:d1" {
		t.Fatalf("latest: %+v", latest)
	}
	var byJob PullResult
	if b := stackRequest(t, h, u, "GET", "/api/stacks/"+saved.ID+"/pull?job="+j.ID, nil, 200); json.Unmarshal(b, &byJob) != nil || len(byJob.Services) != 1 || !byJob.Services[0].Recreate {
		t.Fatalf("by job: %s", b)
	}
	stackRequest(t, h, u, "GET", "/api/stacks/"+saved.ID+"/pull?job=not-a-job", nil, 400)
	stackRequest(t, h, u, "GET", "/api/stacks/"+platform.ID()+"/pull", nil, 404)
	// The execution's result is the pull's.
	if got := m.pullResult(ctx, j.ID); !bytes.Contains(got, []byte(`"service": "web"`)) {
		t.Fatalf("execution result: %s", got)
	}

	// Recreate deploys the changed services from the images on the Server.
	j, in = queued(t, m, stackRequest(t, h, u, "POST", "/api/stacks/"+saved.ID+"/deploy", map[string]any{"version": saved.Version, "services": []string{"web"}, "local": true}, 202))
	if j.Kind != "compose.deploy" || !in.Options.Local || in.Options.Pull || strings.Join(in.Options.Services, ",") != "web" {
		t.Fatalf("recreate %+v", in.Options)
	}
	if s := settled(t, m, j.ID); s.State != "succeeded" {
		t.Fatalf("recreate %s: %s", s.State, s.Output)
	}
	// Pull and Redeploy pulls every image again.
	j, in = queued(t, m, stackRequest(t, h, u, "POST", "/api/stacks/"+saved.ID+"/deploy", map[string]any{"version": saved.Version, "pull": true}, 202))
	if !in.Options.Pull || in.Options.Local {
		t.Fatalf("pull and redeploy %+v", in.Options)
	}
	if err := m.DB.QueryRow(ctx, `SELECT action FROM audit WHERE resource=$1 ORDER BY id DESC LIMIT 1`, saved.ID).Scan(&action); err != nil || action != "stack.redeploy" {
		t.Fatalf("redeploy audit %s %v", action, err)
	}
	if s := settled(t, m, j.ID); s.State != "succeeded" {
		t.Fatalf("pull and redeploy %s: %s", s.State, s.Output)
	}
	mu.Lock()
	got, refresh := strings.Join(tasks, "; "), strings.Join(refreshed, ",")
	mu.Unlock()
	if got != "pull pull=true local=false services=web; deploy pull=false local=true services=web; deploy pull=true local=false services=" {
		t.Fatalf("agent tasks: %s", got)
	}
	// After the pull image updates ask registries again; after each deploy
	// they follow what now runs.
	if refresh != "true,false,false" {
		t.Fatalf("refreshed: %s", refresh)
	}
	stackRequest(t, h, u, "POST", "/api/stacks/"+saved.ID+"/deploy", map[string]any{"pull": true, "local": true}, 400)
	stackRequest(t, h, u, "POST", "/api/stacks/"+saved.ID+"/stop", map[string]any{"pull": true}, 400)
	// Only administrators (or those a permission raises) pull.
	viewer := platform.User{ID: platform.ID(), Username: "viewer", Role: "viewer"}
	stackRequest(t, h, viewer, "POST", "/api/stacks/"+saved.ID+"/pull", map[string]any{}, 403)
	stackRequest(t, h, viewer, "GET", "/api/stacks/"+saved.ID+"/pull", nil, 403)

	// Only the last ten pulls are kept.
	for i := 0; i < 12; i++ {
		m.savePull(ctx, PullResult{JobID: platform.ID(), StackID: saved.ID, Services: []PulledImage{}, PulledAt: time.Now()})
	}
	var kept int
	if err := m.DB.QueryRow(ctx, `SELECT count(*) FROM stack_image_pulls WHERE stack_id=$1`, saved.ID).Scan(&kept); err != nil || kept != 10 {
		t.Fatalf("kept %d %v", kept, err)
	}
}
