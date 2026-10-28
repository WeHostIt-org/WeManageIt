package stacks

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"wemanageit/internal/modules/environments"
	"wemanageit/internal/modules/jobs"
)

// fakeContainers is the docker inspect answer the stand-in gives.
var fakeContainers string

func helperModule(projects string, dirs ...string) *Module {
	return &Module{ProjectsDir: projects, StackDirs: dirs, command: func(ctx context.Context, _ string, args ...string) *exec.Cmd {
		return exec.CommandContext(ctx, os.Args[0], append([]string{"-test.run=TestTreeComposeHelper", "--", "--wmi-fake-containers=" + fakeContainers, "--wmi-tree-helper"}, args...)...)
	}}
}

// TestWorkingDirectory deploys an adopted Git Stack in the directory its
// containers already ran from: Compose runs there, so relative bind mounts
// keep their data, and files the repository does not track stay.
func TestWorkingDirectory(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("working directories are Linux paths")
	}
	allowed := t.TempDir()
	root := filepath.Join(allowed, "pangolin")
	run := filepath.Join(root, "deploy")
	_ = os.MkdirAll(filepath.Join(run, "config", "letsencrypt"), 0750)
	_ = os.WriteFile(filepath.Join(run, "config", "letsencrypt", "acme.json"), []byte("certificates"), 0600)
	_ = os.WriteFile(filepath.Join(run, ".env"), []byte("DOMAIN=example.org\n"), 0600)
	compose := "services:\n  web:\n    image: nginx\n    volumes: [./conf/site.conf:/etc/nginx/conf.d/site.conf, ./config:/config]\n"
	archive := tarOf(t, map[string]string{"deploy/compose.yaml": compose, "deploy/conf/site.conf": "v1"})
	c := gitConfiguration()
	c.Git.FilePaths = []string{"compose.yaml"}
	env := environments.Environment{Endpoint: "unix:///var/run/docker.sock"}
	deploy := func(m *Module, c Configuration) (string, error) {
		options, _ := json.Marshal(ExecutionOptions{Configuration: c})
		var out jobs.Output
		err := m.ExecuteAgentGit(context.Background(), "deploy", "pangolin", "deploy/compose.yaml", strings.Repeat("a", 40), archive, options, env, &out)
		return out.String(), err
	}
	// Agents allow working directories only below WMI_STACK_DIRS.
	c.WorkingDirectory = run
	if _, err := deploy(helperModule(""), c); err == nil || !strings.Contains(err.Error(), "WMI_STACK_DIRS") {
		t.Fatalf("without WMI_STACK_DIRS: %v", err)
	}
	if _, err := deploy(helperModule("", t.TempDir()), c); err == nil || !strings.Contains(err.Error(), "is not below") {
		t.Fatalf("outside the allowed directories: %v", err)
	}
	got, err := deploy(helperModule("", allowed), c)
	if err != nil {
		t.Fatal(err, got)
	}
	real, _ := filepath.EvalSymlinks(run)
	for _, want := range []string{"CWD " + real, "--file|" + filepath.Join(real, "compose.yaml"), "CONF v1", "files it does not track were kept"} {
		if !strings.Contains(got, want) {
			t.Fatalf("lacks %q:\n%s", want, got)
		}
	}
	if b, _ := os.ReadFile(filepath.Join(run, "config", "letsencrypt", "acme.json")); string(b) != "certificates" {
		t.Fatal("the Stack's data was changed")
	}
	if b, _ := os.ReadFile(filepath.Join(run, ".env")); string(b) != "DOMAIN=example.org\n" {
		t.Fatal("the untracked .env was changed")
	}
}

// TestMovedBindMounts refuses to deploy a project from a new directory
// while its containers bind-mount paths inside the directory they ran from.
func TestMovedBindMounts(t *testing.T) {
	projects := t.TempDir()
	archive := tarOf(t, map[string]string{"compose.yaml": "services: {web: {image: nginx, volumes: [./data:/data]}}\n"})
	c := gitConfiguration()
	c.Git.RunDirectory, c.Git.FilePaths = "", []string{"compose.yaml"}
	options, _ := json.Marshal(ExecutionOptions{Configuration: c})
	deploy := func(containers string) (string, error) {
		fakeContainers = containers
		var out jobs.Output
		err := helperModule(projects).ExecuteAgentGit(context.Background(), "deploy", "pangolin", "compose.yaml", strings.Repeat("a", 40), archive, options, environments.Environment{Endpoint: "unix:///var/run/docker.sock"}, &out)
		return out.String(), err
	}
	komodo := `[{"Name":"/pangolin-web-1","Config":{"Labels":{"com.docker.compose.project.working_dir":"/etc/komodo/stacks/pangolin"}},"Mounts":[{"Type":"bind","Source":"/etc/komodo/stacks/pangolin/data"},{"Type":"volume","Source":"/var/lib/docker/volumes/x/_data"}]}]`
	_, err := deploy(komodo)
	if err == nil || !strings.Contains(err.Error(), "run from /etc/komodo/stacks/pangolin") || !strings.Contains(err.Error(), "/etc/komodo/stacks/pangolin/data (pangolin-web-1)") || !strings.Contains(err.Error(), "Set the Stack's working directory to /etc/komodo/stacks/pangolin") {
		t.Fatalf("moved bind mount: %v", err)
	}
	// Absolute bind mounts and named volumes do not move.
	absolute := strings.Replace(komodo, "/etc/komodo/stacks/pangolin/data", "/srv/data", 1)
	if out, err := deploy(absolute); err != nil || !strings.Contains(out, "up|-d") {
		t.Fatalf("absolute mount refused: %v\n%s", err, out)
	}
	// No containers yet: nothing to move.
	if _, err := deploy(""); err != nil {
		t.Fatal(err)
	}
}

func TestWorkingDirectoryValidation(t *testing.T) {
	c := gitConfiguration()
	for name, change := range map[string]func(*Configuration){
		"relative":            func(c *Configuration) { c.WorkingDirectory = "etc/komodo/stacks/blog/deploy" },
		"root":                func(c *Configuration) { c.WorkingDirectory = "/" },
		"not the run dir":     func(c *Configuration) { c.WorkingDirectory = "/etc/komodo/stacks/blog" },
		"unclean":             func(c *Configuration) { c.WorkingDirectory = "/etc/komodo/../stacks/deploy" },
		"with reclone":        func(c *Configuration) { c.WorkingDirectory = "/etc/komodo/stacks/blog/deploy"; c.Git.Reclone = true },
		"for an editor stack": func(c *Configuration) { c.Source, c.Git, c.WorkingDirectory = "editor", nil, "/srv/app" },
	} {
		v := c
		g := *c.Git
		v.Git = &g
		change(&v)
		definition := ""
		if v.Source == "editor" {
			definition = "services: {}\n"
		}
		if err := validateConfiguration(v, definition); err == nil {
			t.Errorf("%s accepted", name)
		}
	}
	c.WorkingDirectory = "/etc/komodo/stacks/blog/deploy"
	if err := validateConfiguration(c, ""); err != nil {
		t.Fatal(err)
	}
	if got := repositoryRoot(c); got != "/etc/komodo/stacks/blog" {
		t.Fatalf("repository root %q", got)
	}
}
