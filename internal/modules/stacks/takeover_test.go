package stacks

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"wemanageit/internal/modules/environments"
)

func composeRow(project, service string, labels map[string]string) Container {
	l := map[string]string{"com.docker.compose.project": project, "com.docker.compose.service": service}
	for k, v := range labels {
		l[k] = v
	}
	return Container{ID: project + "-" + service, Labels: l}
}

// TestPlanTakeOver covers any running Compose project: one started by hand
// with several files (mailcow), one from Komodo, and one from Portainer,
// whose files are mapped to where Portainer's data is on the host.
func TestPlanTakeOver(t *testing.T) {
	mailcow := map[string]string{"com.docker.compose.project.working_dir": "/opt/mailcow-dockerized",
		"com.docker.compose.project.config_files": "/opt/mailcow-dockerized/docker-compose.yml,/opt/mailcow-dockerized/docker-compose.override.yml"}
	p := planTakeOver("mailcowdockerized", []Container{composeRow("mailcowdockerized", "postfix", mailcow), composeRow("mailcowdockerized", "dovecot", mailcow)}, mountedDirectory{}, true)
	if !p.Ready || p.Tool != "" || p.Warning != "" || p.Services != 2 || p.WorkingDirectory != "/opt/mailcow-dockerized" ||
		!slices.Equal(p.HostFiles, []string{"/opt/mailcow-dockerized/docker-compose.yml", "/opt/mailcow-dockerized/docker-compose.override.yml"}) ||
		!slices.Equal(p.HostEnvFiles, []string{"/opt/mailcow-dockerized/.env"}) {
		t.Fatalf("hand-run project: %+v", p)
	}
	c := p.configuration()
	if c.Source != "host" || validateConfiguration(c, "") != nil {
		t.Fatalf("configuration %+v: %v", c, validateConfiguration(c, ""))
	}

	komodo := map[string]string{"com.docker.compose.project.working_dir": "/etc/komodo/stacks/blog", "com.docker.compose.project.config_files": "/etc/komodo/stacks/blog/compose.yaml",
		"com.docker.compose.project.environment_file": "/etc/komodo/stacks/blog/.env"}
	p = planTakeOver("blog", []Container{composeRow("blog", "web", komodo)}, mountedDirectory{}, true)
	if !p.Ready || p.Tool != "Komodo" || !strings.Contains(p.Warning, "Komodo may still manage") || !slices.Equal(p.HostEnvFiles, []string{"/etc/komodo/stacks/blog/.env"}) {
		t.Fatalf("Komodo project: %+v", p)
	}

	portainer := map[string]string{"com.docker.compose.project.working_dir": "/data/compose/12", "com.docker.compose.project.config_files": "/data/compose/12/docker-compose.yml"}
	rows := []Container{composeRow("wiki", "app", portainer)}
	if p = planTakeOver("wiki", rows, mountedDirectory{}, true); p.Ready || !strings.Contains(p.Reason, "Portainer does not run on this Server") {
		t.Fatalf("Portainer elsewhere: %+v", p)
	}
	p = planTakeOver("wiki", rows, mountedDirectory{Destination: "/data", Source: "/var/lib/docker/volumes/portainer_data/_data"}, true)
	if !p.Ready || p.Tool != "Portainer" || p.WorkingDirectory != "/var/lib/docker/volumes/portainer_data/_data/compose/12" ||
		!slices.Equal(p.HostFiles, []string{"/var/lib/docker/volumes/portainer_data/_data/compose/12/docker-compose.yml"}) {
		t.Fatalf("Portainer here: %+v", p)
	}

	if p = planTakeOver("bare", []Container{composeRow("bare", "web", nil)}, mountedDirectory{}, true); p.Ready || !strings.Contains(p.Reason, "do not record their Compose files") {
		t.Fatalf("no files: %+v", p)
	}
	if p = planTakeOver("blog", []Container{composeRow("blog", "web", komodo)}, mountedDirectory{}, false); p.Ready || !strings.Contains(p.Reason, "needs the agent") {
		t.Fatalf("Docker connection: %+v", p)
	}
	if p = planTakeOver("gone", nil, mountedDirectory{}, true); p.Ready || !strings.Contains(p.Reason, "no longer on this Server") {
		t.Fatalf("no containers: %+v", p)
	}
}

// TestTakeOverInPlace takes over a running hand-run project through the
// API, then runs it as any Stack: deploy, stop, start, down, a service,
// and Forget.
func TestTakeOverInPlace(t *testing.T) {
	m, h, u, env := stackFixture(t)
	ctx := context.Background()
	if _, err := m.DB.Exec(ctx, `UPDATE environments SET endpoint='agent://agent-1' WHERE id=$1`, env); err != nil {
		t.Fatal(err)
	}
	m.Environments.AgentTransport = engineTransport(func(r *http.Request) (*http.Response, error) {
		body := `{"ApiVersion":"1.47"}`
		if strings.Contains(r.URL.Path, "containers/json") {
			body = `[{"Id":"p1","Names":["/mailcow-postfix-1"],"State":"running","Labels":{"com.docker.compose.project":"mailcow","com.docker.compose.service":"postfix","com.docker.compose.project.working_dir":"/opt/mailcow-dockerized","com.docker.compose.project.config_files":"/opt/mailcow-dockerized/docker-compose.yml,/opt/mailcow-dockerized/docker-compose.override.yml"}},
 {"Id":"d1","Names":["/mailcow-dovecot-1"],"State":"running","Labels":{"com.docker.compose.project":"mailcow","com.docker.compose.service":"dovecot","com.docker.compose.project.working_dir":"/opt/mailcow-dockerized","com.docker.compose.project.config_files":"/opt/mailcow-dockerized/docker-compose.yml,/opt/mailcow-dockerized/docker-compose.override.yml"}}]`
		}
		return &http.Response{StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(body))}, nil
	})
	path := "/api/environments/" + env + "/compose-projects/mailcow/take-over"
	var plan TakeOver
	_ = json.Unmarshal(stackRequest(t, h, u, "GET", path, nil, 200), &plan)
	if !plan.Ready || plan.Containers != 2 || plan.WorkingDirectory != "/opt/mailcow-dockerized" {
		t.Fatalf("preview %+v", plan)
	}
	var out struct{ ID string }
	_ = json.Unmarshal(stackRequest(t, h, u, "POST", path, nil, 200), &out)
	s, err := m.load(ctx, out.ID)
	if err != nil || s.Name != "mailcow" || s.Configuration.Source != "host" || s.Configuration.WorkingDirectory != "/opt/mailcow-dockerized" || len(s.Configuration.HostFiles) != 2 || s.Definition != "" {
		t.Fatalf("taken over %+v %v", s, err)
	}
	// Taking over runs nothing.
	var jobsQueued int
	_ = m.DB.QueryRow(ctx, `SELECT count(*) FROM jobs`).Scan(&jobsQueued)
	if jobsQueued != 0 {
		t.Fatalf("%d executions queued by taking over", jobsQueued)
	}
	var audited int
	_ = m.DB.QueryRow(ctx, `SELECT count(*) FROM audit WHERE action='stack.take-over' AND resource=$1`, out.ID).Scan(&audited)
	if audited != 1 {
		t.Fatalf("take over audited %d times", audited)
	}
	stackRequest(t, h, u, "POST", path, nil, 409)
	_ = json.Unmarshal(stackRequest(t, h, u, "GET", path, nil, 200), &plan)
	if plan.Ready || plan.StackID != out.ID {
		t.Fatalf("second preview %+v", plan)
	}
	stackRequest(t, h, u, "GET", "/api/environments/"+env+"/compose-projects/Bad!/take-over", nil, 400)

	// Every Stack action runs from the project's own directory and files.
	for _, action := range []string{"deploy", "stop", "start", "pull", "down"} {
		body := map[string]any{"version": s.Version}
		if action == "stop" {
			body["services"] = []string{"postfix"}
		}
		j, in := queued(t, m, stackRequest(t, h, u, "POST", "/api/stacks/"+out.ID+"/"+action, body, 202))
		// One execution at a time per project: settle it before the next.
		if _, err := m.DB.Exec(ctx, `UPDATE jobs SET state='cancelled' WHERE id=$1`, j.ID); err != nil {
			t.Fatal(err)
		}
		c := in.Options.Configuration
		if in.Action != action || in.Name != "mailcow" || c.Source != "host" || c.WorkingDirectory != "/opt/mailcow-dockerized" || !slices.Equal(c.HostEnvFiles, []string{"/opt/mailcow-dockerized/.env"}) {
			t.Fatalf("%s queued %+v", action, in)
		}
	}
	// Editing keeps the adoption; Forget leaves the project running.
	c := s.Configuration
	c.IgnoredServices = []string{"dovecot"}
	stackRequest(t, h, u, "PUT", "/api/stacks/"+out.ID, map[string]any{"environmentId": env, "name": "mailcow", "configuration": c, "version": s.Version}, 200)
	if s, _ = m.load(ctx, out.ID); s.Configuration.WorkingDirectory != "/opt/mailcow-dockerized" || len(s.Configuration.IgnoredServices) != 1 {
		t.Fatalf("edited %+v", s.Configuration)
	}
	stackRequest(t, h, u, "DELETE", "/api/stacks/"+out.ID, nil, 200)
}

// TestHostWorkingDirectoryAndEnvFiles runs a taken-over project's Compose
// from its directory, with its .env, once the Server allows the directory.
func TestHostWorkingDirectoryAndEnvFiles(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Host files use Linux absolute paths")
	}
	root := t.TempDir()
	dir := filepath.Join(root, "mailcow")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, "docker-compose.yml")
	if err := os.WriteFile(file, []byte("# snapshot-secret\nservices: {}"), 0o600); err != nil {
		t.Fatal(err)
	}
	envFile := filepath.Join(dir, ".env")
	if err := os.WriteFile(envFile, []byte("MAILCOW_HOSTNAME=mail.example.test\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	var command *exec.Cmd
	m := &Module{command: func(ctx context.Context, _ string, args ...string) *exec.Cmd {
		command = exec.CommandContext(ctx, os.Args[0], append([]string{"-test.run=TestComposeHelper", "--", "--wmi-compose-helper"}, args...)...)
		return command
	}}
	c := Configuration{Source: "host", HostFiles: []string{file}, HostEnvFiles: []string{envFile, filepath.Join(dir, "missing.env")}, WorkingDirectory: dir}
	options, _ := json.Marshal(ExecutionOptions{Configuration: c})
	var out bytes.Buffer
	unix := environments.Environment{Endpoint: "unix:///var/run/docker.sock"}
	if err := m.ExecuteBundle(context.Background(), "deploy", "mailcow", "", options, unix, nil, &out); err == nil || !strings.Contains(err.Error(), "WMI_STACK_DIRS="+dir) {
		t.Fatalf("not allowed: %v", err)
	}
	m.StackDirs = []string{root}
	if err := m.ExecuteBundle(context.Background(), "deploy", "mailcow", "", options, unix, nil, &out); err != nil {
		t.Fatal(err, out.String())
	}
	args := strings.Join(command.Args, "|")
	real, _ := filepath.EvalSymlinks(dir)
	if command.Dir != real || !strings.Contains(args, "--project-directory|"+real) || !strings.Contains(args, "--env-file|"+envFile+"|") || !strings.Contains(out.String(), "missing.env is not there") {
		t.Fatalf("dir %s args %s out %s", command.Dir, args, out.String())
	}
	if _, err := os.Stat(file); err != nil {
		t.Fatal("host file removed", err)
	}
}
