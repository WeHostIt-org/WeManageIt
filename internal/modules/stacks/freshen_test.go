package stacks

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"sync"
	"testing"

	"wemanageit/internal/modules/environments"
	"wemanageit/internal/modules/jobs"
)

func TestPlanFreshness(t *testing.T) {
	declared := []DeclaredService{{Name: "web", Image: "nginx"}, {Name: "db", Image: "ghcr.io/acme/db:16"}, {Name: "cache", Image: "redis:7"},
		{Name: "app", Build: true}, {Name: "pinned", Image: "redis@sha256:abc"}, {Name: "fresh", Image: "busybox"}, {Name: "env", Image: "${IMAGE}"}, {Name: "own", Image: "acme/own:latest"}}
	snap := snapshotOf(map[string]string{"web": "sha256:web"}, map[string]string{"web": "nginx"},
		localImage{ID: "sha256:web", Tags: []string{"nginx:latest"}, Digests: []string{"nginx@sha256:d1"}},
		localImage{ID: "sha256:db", Tags: []string{"ghcr.io/acme/db:16"}, Digests: []string{"other/mirror@sha256:x", "ghcr.io/acme/db@sha256:p1"}},
		localImage{ID: "sha256:redis", Tags: []string{"redis:7"}, Digests: []string{"redis@sha256:r1"}},
		localImage{ID: "sha256:own", Tags: []string{"acme/own:latest"}})
	var mu sync.Mutex
	asked := []string{}
	remote := func(_ context.Context, ref string) (string, error) {
		mu.Lock()
		asked = append(asked, ref)
		mu.Unlock()
		switch ref {
		case "nginx":
			return "sha256:d2", nil
		case "ghcr.io/acme/db:16":
			return "sha256:p1", nil
		}
		return "", errors.New("registry-1.docker.io: connection refused")
	}
	got := map[string]freshness{}
	for _, f := range planFreshness(context.Background(), declared, nil, snap, remote) {
		got[f.Service] = f
	}
	for service, want := range map[string]string{"web": "pull", "db": "cached", "cache": "unreachable", "app": "built", "pinned": "pinned", "fresh": "absent", "env": "unknown", "own": "undigested"} {
		if got[service].Decision != want {
			t.Fatalf("%s: %+v, want %s", service, got[service], want)
		}
	}
	slices.Sort(asked)
	if strings.Join(asked, ",") != "ghcr.io/acme/db:16,nginx,redis:7" {
		t.Fatalf("asked the registry for %v", asked)
	}
	if got["web"].Local != "sha256:d1" || got["web"].Remote != "sha256:d2" || got["db"].Local != "sha256:p1" {
		t.Fatalf("digests: %+v %+v", got["web"], got["db"])
	}
	for service, line := range map[string]string{
		"web":    "web: nginx has a newer image in its registry (d1 → d2); pulling it.",
		"db":     "db: ghcr.io/acme/db:16 is the latest in its registry; using the cached image.",
		"cache":  "cache: could not check redis:7 in its registry (registry-1.docker.io: connection refused); using the cached image.",
		"pinned": "pinned: redis@sha256:abc is pinned by digest; not pulled.",
		"app":    "app: builds its image; not pulled.",
		"fresh":  "fresh: busybox is not on the Server yet; Compose pulls it.",
		"own":    "own: acme/own:latest on the Server has no registry digest; using it.",
	} {
		if d := got[service].describe(); d != line {
			t.Fatalf("%s: %q", service, d)
		}
	}
	// Only the chosen services are checked.
	asked = nil
	plan := planFreshness(context.Background(), declared, []string{"db"}, snap, remote)
	if len(plan) != 1 || plan[0].Service != "db" || strings.Join(asked, ",") != "ghcr.io/acme/db:16" {
		t.Fatalf("services filter: %+v %v", plan, asked)
	}
}

// A deploy pulls the services whose registry has a newer image, then
// deploys; with nothing newer, an unreachable registry or a failed pull it
// deploys the cached images. Recreate, rollbacks and deploys that pull
// anyway are not checked.
func TestDeployPullsNewerImages(t *testing.T) {
	definition := "services:\n  web:\n    image: nginx:latest\n  db:\n    image: postgres:16\n  pinned:\n    image: redis@sha256:abc\n"
	snap := snapshotOf(map[string]string{"web": "sha256:old", "db": "sha256:pg"}, map[string]string{"web": "nginx:latest", "db": "postgres:16"},
		localImage{ID: "sha256:old", Tags: []string{"nginx:latest"}, Digests: []string{"nginx@sha256:d1"}},
		localImage{ID: "sha256:pg", Tags: []string{"postgres:16"}, Digests: []string{"postgres@sha256:p1"}})
	for _, c := range []struct {
		name     string
		opts     *ExecutionOptions
		registry map[string]string // image → digest; missing means unreachable
		pullErr  error
		tasks    string
		log      []string
		checked  string
	}{
		{name: "newer latest", registry: map[string]string{"nginx:latest": "sha256:d2", "postgres:16": "sha256:p1"},
			tasks: "pull pull=true services=web;deploy", checked: "nginx:latest,postgres:16",
			log: []string{"web: nginx:latest has a newer image in its registry (d1 → d2); pulling it.", "db: postgres:16 is the latest in its registry; using the cached image.", "pinned: redis@sha256:abc is pinned by digest; not pulled.", "Pulled the newer images of web."}},
		{name: "nothing newer", registry: map[string]string{"nginx:latest": "sha256:d1", "postgres:16": "sha256:p1"},
			tasks: "deploy", checked: "nginx:latest,postgres:16",
			log: []string{"web: nginx:latest is the latest in its registry; using the cached image."}},
		{name: "unreachable", registry: map[string]string{"postgres:16": "sha256:p2"},
			tasks: "pull pull=true services=db;deploy", checked: "nginx:latest,postgres:16",
			log: []string{"web: could not check nginx:latest in its registry (unreachable); using the cached image.", "db: postgres:16 has a newer image in its registry (p1 → p2); pulling it."}},
		{name: "pull fails", registry: map[string]string{"nginx:latest": "sha256:d2", "postgres:16": "sha256:p1"}, pullErr: errors.New("Compose pull failed: exit status 1"),
			tasks: "pull pull=true services=web;deploy", checked: "nginx:latest,postgres:16",
			log: []string{"Could not pull web (Compose pull failed: exit status 1); deploying with the cached images."}},
		{name: "one service", opts: &ExecutionOptions{Services: []string{"db"}}, registry: map[string]string{"nginx:latest": "sha256:d2", "postgres:16": "sha256:p2"},
			tasks: "pull pull=true services=db;deploy services=db", checked: "postgres:16"},
		{name: "recreate", opts: &ExecutionOptions{Local: true}, tasks: "deploy local=true"},
		{name: "pull and redeploy", opts: &ExecutionOptions{Pull: true}, tasks: "deploy pull=true"},
	} {
		t.Run(c.name, func(t *testing.T) {
			if c.opts == nil {
				c.opts = &ExecutionOptions{}
			}
			var mu sync.Mutex
			tasks, checked := []string{}, []string{}
			m := &Module{
				Environments: &environments.Module{AgentComposeV2: func(_ context.Context, _, action, _, _ string, options []byte, out io.Writer) error {
					var opts ExecutionOptions
					json.Unmarshal(options, &opts)
					task := action
					if opts.Pull {
						task += " pull=true"
					}
					if opts.Local {
						task += " local=true"
					}
					if len(opts.Services) > 0 {
						task += " services=" + strings.Join(opts.Services, ",")
					}
					tasks = append(tasks, task)
					if action == "pull" {
						return c.pullErr
					}
					return nil
				}},
				snapshot: func(context.Context, string, string) (imageSnapshot, error) { return snap, nil },
				RemoteDigest: func(_ context.Context, env, image string) (string, error) {
					if env != "env-1" {
						t.Fatalf("checked on %s", env)
					}
					mu.Lock()
					checked = append(checked, image)
					mu.Unlock()
					if d, ok := c.registry[image]; ok {
						return d, nil
					}
					return "", errors.New("unreachable")
				},
			}
			raw, _ := json.Marshal(execution{Action: "deploy", Name: "shop", Definition: definition,
				Environment: environments.Environment{ID: "env-1", Endpoint: "agent://agent-1"}, Options: c.opts})
			var out jobs.Output
			if err := m.deploy(context.Background(), raw, &out); err != nil {
				t.Fatal(err, out.String())
			}
			if got := strings.Join(tasks, ";"); got != c.tasks {
				t.Fatalf("agent tasks %q, want %q\n%s", got, c.tasks, out.String())
			}
			slices.Sort(checked)
			if got := strings.Join(checked, ","); got != c.checked {
				t.Fatalf("checked %q, want %q", got, c.checked)
			}
			for _, line := range c.log {
				if !strings.Contains(out.String(), line) {
					t.Fatalf("log lacks %q:\n%s", line, out.String())
				}
			}
			if c.checked == "" && strings.Contains(out.String(), "Checking each image") {
				t.Fatalf("checked a deploy that should not be:\n%s", out.String())
			}
		})
	}
	// Without a registry lookup (agents' own runs, tests) deploys are unchanged.
	m := &Module{Environments: &environments.Module{AgentComposeV2: func(_ context.Context, _, action, _, _ string, _ []byte, _ io.Writer) error {
		if action != "deploy" {
			return fmt.Errorf("unexpected %s", action)
		}
		return nil
	}}}
	raw, _ := json.Marshal(execution{Action: "deploy", Name: "shop", Definition: definition, Environment: environments.Environment{ID: "env-1", Endpoint: "agent://agent-1"}, Options: &ExecutionOptions{}})
	var out jobs.Output
	if err := m.deploy(context.Background(), raw, &out); err != nil {
		t.Fatal(err)
	}
}
