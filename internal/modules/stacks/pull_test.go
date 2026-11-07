package stacks

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"testing"

	"wemanageit/internal/modules/environments"
	"wemanageit/internal/modules/jobs"
)

func snapshotOf(running, refs map[string]string, images ...localImage) imageSnapshot {
	return imageSnapshot{Running: running, Refs: refs, Images: images}
}

func TestComparePull(t *testing.T) {
	oldWeb := localImage{ID: "sha256:old", Tags: []string{"nginx:latest"}, Digests: []string{"nginx@sha256:d1"}}
	newWeb := localImage{ID: "sha256:new", Tags: []string{"nginx:latest"}, Digests: []string{"nginx@sha256:d2"}}
	untagged := localImage{ID: "sha256:old", Digests: []string{"nginx@sha256:d1"}}
	db := localImage{ID: "sha256:pg", Tags: []string{"ghcr.io/acme/db:16"}, Digests: []string{"other/mirror@sha256:x", "ghcr.io/acme/db@sha256:p1"}}
	declared := []DeclaredService{{Name: "web", Image: "nginx"}, {Name: "db", Image: "ghcr.io/acme/db:16"}, {Name: "app", Build: true}, {Name: "pinned", Image: "redis@sha256:abc"}, {Name: "later", Image: "docker.io/library/busybox"}, {Name: "env", Image: "${IMAGE}"}}
	running := map[string]string{"web": "sha256:old", "db": "sha256:pg"}
	refs := map[string]string{"web": "nginx", "db": "ghcr.io/acme/db:16"}
	before := snapshotOf(running, refs, oldWeb, db)
	after := snapshotOf(running, refs, untagged, newWeb, db, localImage{ID: "sha256:bb", Tags: []string{"busybox:latest"}})
	got := map[string]PulledImage{}
	for _, p := range comparePull(declared, nil, before, after) {
		got[p.Service] = p
	}
	web := got["web"]
	if web.State != "updated" || !web.Recreate || web.Running.Digest != "sha256:d1" || web.Before.ID != "sha256:old" || web.After.ID != "sha256:new" || web.After.Digest != "sha256:d2" {
		t.Fatalf("web: %+v", web)
	}
	if d := got["db"]; d.State != "current" || d.Recreate || d.After.Digest != "sha256:p1" {
		t.Fatalf("db: %+v", d)
	}
	if got["app"].State != "built" || got["pinned"].State != "pinned" || got["env"].State != "unknown" {
		t.Fatalf("kinds: %+v", got)
	}
	// A service without containers names its declared image; pulling it
	// recreates nothing.
	if l := got["later"]; l.State != "updated" || l.Recreate || l.Image != "docker.io/library/busybox" {
		t.Fatalf("later: %+v", l)
	}
	only := comparePull(declared, []string{"db"}, before, after)
	if len(only) != 1 || only[0].Service != "db" {
		t.Fatalf("only: %+v", only)
	}
	// An image that is gone after the pull is missing, not current.
	if m := comparePull([]DeclaredService{{Name: "web", Image: "nginx"}}, nil, before, snapshotOf(running, refs)); m[0].State != "missing" || m[0].Recreate {
		t.Fatalf("missing: %+v", m)
	}
}

func TestNormalTag(t *testing.T) {
	for in, want := range map[string]string{"nginx": "nginx:latest", "docker.io/library/nginx:1.27": "nginx:1.27", "library/nginx": "nginx:latest", "localhost:5000/app": "localhost:5000/app:latest", "ghcr.io/a/b:v1": "ghcr.io/a/b:v1"} {
		if got := normalTag(in); got != want {
			t.Errorf("normalTag(%q) = %q, want %q", in, got, want)
		}
	}
}

func progressEvents(out string) []map[string]any {
	var events []map[string]any
	for _, line := range strings.Split(out, "\n") {
		if raw, ok := strings.CutPrefix(line, "WMI_PROGRESS "); ok {
			var e map[string]any
			if json.Unmarshal([]byte(raw), &e) == nil {
				events = append(events, e)
			}
		}
	}
	return events
}

func states(e map[string]any) string {
	parts := []string{}
	for _, i := range e["images"].([]any) {
		item := i.(map[string]any)
		parts = append(parts, item["service"].(string)+"="+item["state"].(string))
	}
	return strings.Join(parts, ",")
}

func TestPullProgress(t *testing.T) {
	var out bytes.Buffer
	p := newPullProgress(&out, []PulledImage{{Service: "db", Image: "postgres:16"}, {Service: "web", Image: "nginx"}, {Service: "app", State: "built"}})
	// Compose writes partial lines and carriage returns.
	for _, chunk := range []string{" web Pull", "ing \n", " 3f4ca61aafcd Pulling fs layer\r", " web Pulled \n", "Image postgres:16 Pulling\n", " db Error toomanyrequests\n"} {
		if _, err := p.Write([]byte(chunk)); err != nil {
			t.Fatal(err)
		}
	}
	events := progressEvents(out.String())
	if len(events) != 4 {
		t.Fatalf("events %d: %s", len(events), out.String())
	}
	if got := states(events[1]); got != "db=waiting,web=pulled,app=skipped" {
		t.Fatalf("after pulled: %s", got)
	}
	if got := states(events[3]); got != "db=failed,web=pulled,app=skipped" {
		t.Fatalf("after error: %s", got)
	}
	if !strings.Contains(out.String(), "3f4ca61aafcd Pulling fs layer") {
		t.Fatal("output not passed through")
	}
	p.finish([]PulledImage{{Service: "db", State: "current"}, {Service: "web", State: "updated"}, {Service: "app", State: "built"}}, true)
	events = progressEvents(out.String())
	last := events[len(events)-1]
	if got := states(last); got != "db=failed,web=updated,app=skipped" || last["percent"].(float64) != 100 {
		t.Fatalf("finished: %s %v", got, last["percent"])
	}
}

// Pull Images end to end with a fake agent: Core reads the images, asks
// the agent to pull every image again, reads them once more and reports
// which services to recreate.
func TestPullImagesThroughAgent(t *testing.T) {
	before := snapshotOf(map[string]string{"web": "sha256:old", "db": "sha256:pg"}, map[string]string{"web": "nginx:latest", "db": "postgres:16"},
		localImage{ID: "sha256:old", Tags: []string{"nginx:latest"}, Digests: []string{"nginx@sha256:d1"}},
		localImage{ID: "sha256:pg", Tags: []string{"postgres:16"}, Digests: []string{"postgres@sha256:p1"}})
	after := before
	after.Images = []localImage{{ID: "sha256:old", Digests: []string{"nginx@sha256:d1"}}, {ID: "sha256:new", Tags: []string{"nginx:latest"}, Digests: []string{"nginx@sha256:d2"}}, before.Images[1]}
	pulled := false
	var refreshed []string
	m := &Module{
		Environments: &environments.Module{AgentComposeV2: func(_ context.Context, agent, action, project, _ string, options []byte, out io.Writer) error {
			var opts ExecutionOptions
			if agent != "agent-1" || action != "pull" || project != "shop" || json.Unmarshal(options, &opts) != nil || !opts.Pull {
				t.Fatalf("agent task %s %s %s %s", agent, action, project, options)
			}
			fmt.Fprint(out, " web Pulling \n db Pulling \n db Pulled \n web Pulled \n")
			pulled = true
			return nil
		}},
		snapshot: func(_ context.Context, env, project string) (imageSnapshot, error) {
			if env != "env-1" || project != "shop" {
				t.Fatalf("snapshot of %s/%s", env, project)
			}
			if pulled {
				return after, nil
			}
			return before, nil
		},
		RefreshUpdates: func(_ context.Context, env string, online bool) error {
			refreshed = append(refreshed, fmt.Sprintf("%s %v", env, online))
			return nil
		},
	}
	raw, _ := json.Marshal(execution{Action: "pull", Name: "shop", Definition: "services:\n  web:\n    image: nginx:latest\n  db:\n    image: postgres:16\n", StackID: "stack-1",
		Environment: environments.Environment{ID: "env-1", Endpoint: "agent://agent-1"}, Options: &ExecutionOptions{Pull: true}})
	var out jobs.Output
	if err := m.pull(context.Background(), raw, &out); err != nil {
		t.Fatal(err, out.String())
	}
	text := out.String()
	if !strings.Contains(text, "web: pulled a newer nginx:latest (d1 → d2)") || !strings.Contains(text, "db: postgres:16 is already the latest") || !strings.Contains(text, "Recreate web to run the pulled images") {
		t.Fatalf("summary: %s", text)
	}
	events := progressEvents(text)
	if got := states(events[len(events)-1]); got != "db=current,web=updated" {
		t.Fatalf("final progress: %s", got)
	}
	if strings.Join(refreshed, ";") != "env-1 true" {
		t.Fatalf("refreshed: %v", refreshed)
	}
	// A failed pull still reports what the Server has, and fails.
	pulled = false
	m.Environments.AgentComposeV2 = func(context.Context, string, string, string, string, []byte, io.Writer) error {
		return fmt.Errorf("Compose pull failed: exit status 1")
	}
	var failed jobs.Output
	if err := m.pull(context.Background(), raw, &failed); err == nil || !strings.Contains(failed.String(), "is already the latest") {
		t.Fatalf("failed pull: %v %s", err, failed.String())
	}
	// An image Compose skipped was never compared with its registry, so it
	// is reported as skipped, not as the latest.
	pulled = false
	m.Environments.AgentComposeV2 = func(_ context.Context, _, _, _, _ string, _ []byte, w io.Writer) error {
		fmt.Fprint(w, " Image nginx:latest Skipped Image can be built\n db Pulling \n db Pulled \n")
		return nil
	}
	var skipped jobs.Output
	if err := m.pull(context.Background(), raw, &skipped); err != nil {
		t.Fatal(err)
	}
	text = skipped.String()
	if !strings.Contains(text, "web: Compose skipped nginx:latest, so it was not checked for a newer image.") || strings.Contains(text, "web: nginx:latest is already the latest") {
		t.Fatalf("skipped pull: %s", text)
	}
	events = progressEvents(text)
	if got := states(events[len(events)-1]); got != "db=current,web=skipped" {
		t.Fatalf("skipped progress: %s", got)
	}
}

// pullHelper stands in for docker and prints its arguments.
func pullHelper(ctx context.Context, _ string, args ...string) *exec.Cmd {
	return exec.CommandContext(ctx, os.Args[0], append([]string{"-test.run=TestComposeHelper", "--", "--wmi-compose-helper"}, args...)...)
}

// The root cause of images on a moved tag (latest) staying old: Deploy ran
// Compose up, which pulls only missing images. Deploy with pull pulls
// every image again; Recreate (local) never pulls; Pull Images pulls every
// image, where the vulnerability gate's pull fetches only missing ones.
func TestComposePullPolicies(t *testing.T) {
	m := &Module{}
	definition := "# snapshot-secret\nservices:\n  web:\n    image: nginx:latest\n"
	host := environments.Environment{Endpoint: "unix:///var/run/docker.sock"}
	for _, c := range []struct {
		action string
		opts   ExecutionOptions
		want   string
		not    string
	}{
		{"deploy", ExecutionOptions{}, "up|-d|--remove-orphans", "--pull"},
		{"deploy", ExecutionOptions{Pull: true}, "up|--pull|always|-d|--remove-orphans", "--pull|never"},
		{"deploy", ExecutionOptions{Pull: true, Services: []string{"web"}}, "up|--pull|always|-d|--no-deps|web", "--remove-orphans"},
		{"deploy", ExecutionOptions{Local: true, Services: []string{"web"}}, "up|--pull|never|-d|--no-deps|web", "--pull|always"},
		{"pull", ExecutionOptions{Pull: true, Services: []string{"web"}}, "pull|web", "--ignore-buildable"},
		{"pull", ExecutionOptions{}, "pull|--ignore-buildable|--policy|missing", "--pull"},
	} {
		var cmd *exec.Cmd
		m.command = func(ctx context.Context, name string, args ...string) *exec.Cmd {
			cmd = pullHelper(ctx, name, args...)
			return cmd
		}
		raw, _ := json.Marshal(c.opts)
		var out bytes.Buffer
		if err := m.ExecuteBundle(context.Background(), c.action, "app", definition, raw, host, nil, &out); err != nil {
			t.Fatal(c.action, err, out.String())
		}
		args := strings.Join(cmd.Args, "|")
		if !strings.Contains(args, c.want) || strings.Contains(args, c.not) {
			t.Errorf("%s %+v: %s", c.action, c.opts, args)
		}
	}
}
