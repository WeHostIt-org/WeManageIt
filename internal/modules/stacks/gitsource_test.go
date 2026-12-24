package stacks

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"wemanageit/internal/modules/environments"
	"wemanageit/internal/modules/jobs"
)

func gitConfiguration() Configuration {
	return Configuration{Source: "git", Files: []ComposeFile{}, HostFiles: []string{}, Bindings: map[string]string{}, Arguments: map[string][]string{}, IgnoredServices: []string{},
		Git: &GitSource{RepositoryID: "0b6d3f0e-6f4e-4a52-9d55-8a3c1f0e2b11", RunDirectory: "deploy", FilePaths: []string{"compose.yaml", "compose.prod.yaml"}}}
}

func TestGitConfigurationValidation(t *testing.T) {
	if err := validateConfiguration(gitConfiguration(), ""); err != nil {
		t.Fatal(err)
	}
	cases := map[string]func(c *Configuration){
		"no repository":        func(c *Configuration) { c.Git = nil },
		"bad repository":       func(c *Configuration) { c.Git.RepositoryID = "x" },
		"no files":             func(c *Configuration) { c.Git.FilePaths = nil },
		"nine files":           func(c *Configuration) { c.Git.FilePaths = strings.Split("a,b,c,d,e,f,g,h,i", ",") },
		"escaping file":        func(c *Configuration) { c.Git.FilePaths = []string{"../compose.yaml"} },
		"absolute run dir":     func(c *Configuration) { c.Git.RunDirectory = "/srv" },
		"escaping run dir":     func(c *Configuration) { c.Git.RunDirectory = "../x" },
		"duplicate file":       func(c *Configuration) { c.Git.FilePaths = []string{"a.yaml", "a.yaml"} },
		"short commit":         func(c *Configuration) { c.Git.Commit = "abc" },
		"ref branch":           func(c *Configuration) { c.Git.Branch = "refs/../x" },
		"escaping env file":    func(c *Configuration) { c.EnvFilePath = "../.env" },
		"env file is compose":  func(c *Configuration) { c.AdditionalEnvFiles = []EnvFileRef{{Path: "compose.yaml"}} },
		"editor files":         func(c *Configuration) { c.Files = []ComposeFile{{Name: "x.yaml", Content: "a"}} },
		"link scheme":          func(c *Configuration) { c.Links = []Link{{URL: "javascript:alert(1)"}} },
		"webhook auth":         func(c *Configuration) { c.Webhook = &Webhook{Auth: "bitbucket"} },
		"unlisted argument":    func(c *Configuration) { c.Arguments = map[string][]string{"deploy": {"--project-directory=/"}} },
		"env file for editor":  func(c *Configuration) { c.Source, c.Git = "editor", nil; c.EnvFilePath = "x.env" },
		"webhook for editor":   func(c *Configuration) { c.Source, c.Git = "editor", nil; c.Webhook = &Webhook{Enabled: true} },
		"pre-build for editor": func(c *Configuration) { c.Source, c.Git = "editor", nil; c.PreBuild = true },
	}
	for name, change := range cases {
		c := gitConfiguration()
		change(&c)
		definition := ""
		if c.Source == "editor" {
			definition = "services: {}\n"
		}
		if err := validateConfiguration(c, definition); err == nil {
			t.Errorf("%s accepted", name)
		}
	}
	c := gitConfiguration()
	c.Arguments = map[string][]string{"deploy": {"--build", "--quiet-pull"}, "down": {"--remove-orphans"}}
	c.Links = []Link{{Label: "Site", URL: "https://blog.example.org"}}
	c.Webhook = &Webhook{Enabled: true, Auth: "gitlab", ForceDeploy: true}
	c.EnvFilePath, c.AdditionalEnvFiles = "config/stack.env", []EnvFileRef{{Path: "common.env", Track: true}}
	if err := validateConfiguration(c, ""); err != nil {
		t.Fatal(err)
	}
}

// TestGitStackDeploy runs a Git Stack on Core's local engine: Core fetches
// the commit, the files go to the project directory, the environment is
// written to its env file, and the deploy steps run before up with every
// Compose and env file.
func TestGitStackDeploy(t *testing.T) {
	projects := t.TempDir()
	m := &Module{ProjectsDir: projects, command: func(ctx context.Context, _ string, args ...string) *exec.Cmd {
		return exec.CommandContext(ctx, os.Args[0], append([]string{"-test.run=TestTreeComposeHelper", "--", "--wmi-tree-helper"}, args...)...)
	}}
	compose := "services:\n  web:\n    image: nginx\n    volumes: [./conf/site.conf:/etc/nginx/conf.d/site.conf]\n"
	files := map[string]string{"deploy/compose.yaml": compose, "deploy/compose.prod.yaml": "services: {web: {restart: always}}\n", "deploy/common.env": "A=1\n", "deploy/conf/site.conf": "v1", "README.md": "readme"}
	var fetched []GitSource
	m.GitFetch = func(_ context.Context, g GitSource, _ []string, out io.Writer) (*GitCheckout, error) {
		fetched = append(fetched, g)
		return &GitCheckout{Commit: strings.Repeat("c", 40), Archive: tarOf(t, files), Files: []string{compose, files["deploy/compose.prod.yaml"]}, Close: func() {}}, nil
	}
	var policed []string
	m.Policy = func(_ context.Context, _ environments.Environment, _ string, f []string, _ io.Writer) error {
		policed = f
		return nil
	}
	var ruled Deployment
	m.Rules = func(_ context.Context, _ environments.Environment, d Deployment, _ io.Writer) error {
		ruled = d
		return nil
	}
	c := gitConfiguration()
	c.EnvFile = "TAG=2\n"
	c.AdditionalEnvFiles = []EnvFileRef{{Path: "common.env", Track: true}}
	c.PrePull, c.PreBuild, c.DestroyBeforeDeploy = true, true, true
	c.Arguments = map[string][]string{"deploy": {"--force-recreate"}}
	env := environments.Environment{ID: "env-1", Name: "lab", Endpoint: "unix:///var/run/docker.sock"}
	run := func(c Configuration, services []string) string {
		t.Helper()
		raw, _ := json.Marshal(execution{Action: "deploy", Name: "blog", Environment: env, Options: &ExecutionOptions{Configuration: c, Services: services}, StackID: "s1"})
		var out jobs.Output
		if err := m.execute(context.Background(), raw, &out); err != nil {
			t.Fatal(err, out.String())
		}
		return out.String()
	}
	got := run(c, nil)
	dir := filepath.Join(projects, "env-1", "blog")
	run1 := filepath.Join(dir, "deploy")
	base := strings.Join([]string{"--file", filepath.Join(run1, "compose.yaml"), "--file", filepath.Join(run1, "compose.prod.yaml"), "--env-file", filepath.Join(run1, "common.env"), "--env-file", filepath.Join(run1, ".env")}, "|")
	for _, want := range []string{
		"Running Compose pull", "Running Compose build", "Running Compose down", "Running Compose up",
		base + "|pull", base + "|build", base + "|down", base + "|up|-d|--remove-orphans|--force-recreate",
		"CWD " + run1, "CONF v1", "Environment written to .env.",
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("lacks %q:\n%s", want, got)
		}
	}
	if strings.Contains(got, "WMI-DEPLOYED-CONFIG") {
		t.Fatalf("the rendered configuration's marker reached the output:\n%s", got)
	}
	if strings.Index(got, "Running Compose down") > strings.Index(got, "Running Compose up") {
		t.Fatalf("down after up:\n%s", got)
	}
	if b, err := os.ReadFile(filepath.Join(run1, ".env")); err != nil || string(b) != "TAG=2\n" {
		t.Fatalf("env file %q %v", b, err)
	}
	if len(fetched) != 1 || fetched[0].RunDirectory != "deploy" || len(policed) != 2 || policed[1] != files["deploy/compose.prod.yaml"] {
		t.Fatalf("fetched %+v policed %d", fetched, len(policed))
	}
	if len(ruled.Files) != 2 || ruled.Variables["TAG"] != "2" || !ruled.Partial || ruled.Project != "blog" {
		t.Fatalf("the deploy policies saw %+v", ruled)
	}
	// A refusal stops the run before Compose, also for create.
	for _, action := range []string{"deploy", "create"} {
		refused := &Module{ProjectsDir: t.TempDir(), command: m.command, GitFetch: m.GitFetch, Rules: func(context.Context, environments.Environment, Deployment, io.Writer) error {
			return errors.New("Blocked by deploy policy")
		}}
		raw, _ := json.Marshal(execution{Action: action, Name: "blog", Environment: env, Options: &ExecutionOptions{Configuration: c}})
		var out jobs.Output
		if err := refused.execute(context.Background(), raw, &out); err == nil || strings.Contains(out.String(), "Running Compose") {
			t.Fatalf("%s: %v\n%s", action, err, out.String())
		}
	}
	// A service deploy does not take the whole project down.
	if got = run(c, []string{"web"}); strings.Contains(got, "Running Compose down") || !strings.Contains(got, "|up|-d|--no-deps|--force-recreate|web") {
		t.Fatalf("service deploy:\n%s", got)
	}
	// A rollback deploys the images on the server: no pre-pull or build,
	// and Compose never pulls the tag back to the new image.
	raw, _ := json.Marshal(execution{Action: "deploy", Name: "blog", Environment: env, Options: &ExecutionOptions{Configuration: c, Services: []string{"web"}, Local: true}, StackID: "s1"})
	var local jobs.Output
	if err := m.execute(context.Background(), raw, &local); err != nil {
		t.Fatal(err, local.String())
	}
	if got = local.String(); strings.Contains(got, "Running Compose pull") || strings.Contains(got, "Running Compose build") || !strings.Contains(got, "|up|--pull|never|-d|--no-deps|--force-recreate|web") {
		t.Fatalf("local deploy:\n%s", got)
	}
	// Files the containers made survive an update; Reclone removes them.
	_ = os.WriteFile(filepath.Join(run1, "data.db"), []byte("state"), 0600)
	run(c, nil)
	if _, err := os.Stat(filepath.Join(run1, "data.db")); err != nil {
		t.Fatal("update removed container data")
	}
	c.Git.Reclone = true
	if got = run(c, nil); !strings.Contains(got, "Removed the project directory") {
		t.Fatalf("reclone:\n%s", got)
	}
	if _, err := os.Stat(filepath.Join(run1, "data.db")); err == nil {
		t.Fatal("reclone kept old files")
	}
	// Missing Compose and env files are reported by name.
	c.Git.Reclone = false
	c.Git.FilePaths = []string{"compose.yaml", "missing.yaml"}
	raw, _ = json.Marshal(execution{Action: "deploy", Name: "blog", Environment: env, Options: &ExecutionOptions{Configuration: c}})
	if err := m.execute(context.Background(), raw, io.Discard); err == nil || !strings.Contains(err.Error(), "deploy/missing.yaml is not a regular file") {
		t.Fatalf("missing file: %v", err)
	}
	// Remote engines cannot hold a project directory.
	remote := env
	remote.Endpoint = "https://10.0.0.5:2376"
	c = gitConfiguration()
	raw, _ = json.Marshal(execution{Action: "deploy", Name: "blog", Environment: remote, Options: &ExecutionOptions{Configuration: c}})
	if err := m.execute(context.Background(), raw, io.Discard); err == nil || !strings.Contains(err.Error(), "Git Stacks need a server running the agent") {
		t.Fatalf("remote engine: %v", err)
	}
}

// TestGitStackOnAgent runs a Git Stack task as an agent does: the archive
// and settings arrive with the task, and nothing is fetched.
func TestGitStackOnAgent(t *testing.T) {
	projects := t.TempDir()
	m := &Module{ProjectsDir: projects, command: func(ctx context.Context, _ string, args ...string) *exec.Cmd {
		return exec.CommandContext(ctx, os.Args[0], append([]string{"-test.run=TestTreeComposeHelper", "--", "--wmi-tree-helper"}, args...)...)
	}}
	archive := tarOf(t, map[string]string{"compose.yaml": "services: {web: {image: nginx}}\n"})
	c := gitConfiguration()
	c.Git.RunDirectory, c.Git.FilePaths = "", []string{"compose.yaml"}
	c.EnvFilePath, c.EnvFile = "config/app.env", "TAG=3\n"
	options, _ := json.Marshal(ExecutionOptions{Configuration: c, DockerConfig: json.RawMessage(`{"auths":{}}`)})
	var out jobs.Output
	if err := m.ExecuteAgentGit(context.Background(), "deploy", "site", "compose.yaml", strings.Repeat("a", 40), archive, options, environments.Environment{Endpoint: "unix:///var/run/docker.sock"}, &out); err != nil {
		t.Fatal(err, out.String())
	}
	dir := filepath.Join(projects, "site")
	if got := out.String(); !strings.Contains(got, "--env-file|"+filepath.Join(dir, "config", "app.env")) || !strings.Contains(got, "CWD "+dir) {
		t.Fatalf("agent run:\n%s", got)
	}
	if _, err := os.Stat(filepath.Join(projects, "site", "config.json")); err == nil {
		t.Fatal("registry credentials written to the project directory")
	}
	if err := m.ExecuteAgentGit(context.Background(), "deploy", "site", "compose.yaml", "a", archive, []byte(`{"configuration":{"source":"editor"}}`), environments.Environment{Endpoint: "unix:///var/run/docker.sock"}, io.Discard); err == nil {
		t.Fatal("non-Git options accepted")
	}
}
