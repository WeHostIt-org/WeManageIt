package stacks

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"

	"wemanageit/internal/modules/environments"
	"wemanageit/internal/modules/jobs"
	"wemanageit/internal/platform"
)

// TestRestartAuthorisationAndServices holds Restart to what Stop and Deploy
// need: the same role, the same Git-only guard, the same queue per project,
// and only the Stack's own services.
func TestRestartAuthorisationAndServices(t *testing.T) {
	m, h, u, env := stackFixture(t)
	if _, err := m.DB.Exec(context.Background(), `UPDATE environments SET endpoint='agent://test-agent' WHERE id=$1`, env); err != nil {
		t.Fatal(err)
	}
	reachable := true
	m.Environments.AgentTransport = engineTransport(func(r *http.Request) (*http.Response, error) {
		if !reachable {
			return nil, errors.New("offline")
		}
		body := `{"ApiVersion":"1.47"}`
		if strings.Contains(r.URL.Path, "containers/json") {
			body = `[{"Id":"w","State":"running","Labels":{"com.docker.compose.project":"app","com.docker.compose.service":"worker"}},{"Id":"o","State":"running","Labels":{"com.docker.compose.project":"other","com.docker.compose.service":"private"}}]`
		}
		return &http.Response{StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(body))}, nil
	})
	stackRequest(t, h, u, "PUT", "/api/stack-values/DB_SECRET", map[string]any{"value": "db-password-secret", "secret": true, "version": 0}, 200)
	config := Configuration{Source: "editor", EnvFile: "LOCAL=env-secret", Bindings: map[string]string{"PASSWORD": "DB_SECRET"}, Files: []ComposeFile{{Name: "more.yaml", Content: "services:\n  cache:\n    image: redis\n"}}}
	var saved struct{ ID string }
	_ = json.Unmarshal(stackRequest(t, h, u, "POST", "/api/stacks", map[string]any{"environmentId": env, "name": "app", "definition": "services:\n  web:\n    image: nginx\n", "configuration": config}, 200), &saved)
	path := "/api/stacks/" + saved.ID + "/restart"
	restart := func(want int, services ...string) []byte {
		t.Helper()
		return stackRequest(t, h, u, "POST", path, map[string]any{"version": 1, "services": services}, want)
	}

	// Whoever may not stop or deploy it may not restart it.
	for _, role := range []string{"viewer", "operator", ""} {
		other := u
		other.Role = role
		for _, action := range []string{"stop", "deploy", "restart"} {
			stackRequest(t, h, other, "POST", "/api/stacks/"+saved.ID+"/"+action, map[string]any{}, 403)
		}
	}
	// A Stack deployed only from Git is as locked for Restart as for Stop.
	m.Guard = func(_ context.Context, kind, key string) (string, error) {
		if kind == "stack" && key == env+"/app" {
			return "sync", nil
		}
		return "", nil
	}
	stop := httpStatus(h, u, "/api/stacks/"+saved.ID+"/stop")
	if got := httpStatus(h, u, path); got != stop || got < 400 {
		t.Fatalf("guarded restart %d, stop %d", got, stop)
	}
	m.Guard = nil

	// Options, shells, repeats and other projects' services are refused.
	for _, bad := range [][]string{{"--timeout=0"}, {"web;reboot"}, {"$(id)"}, {"web", "web"}, {"private"}, {"nothing"}, {"web", "private"}} {
		restart(400, bad...)
	}
	stackRequest(t, h, u, "POST", path, map[string]any{"version": 9}, 400)
	stackRequest(t, h, u, "POST", path, map[string]any{"pull": true}, 400)
	var queued int
	if err := m.DB.QueryRow(context.Background(), `SELECT count(*) FROM jobs`).Scan(&queued); err != nil || queued != 0 {
		t.Fatalf("refused restarts queued %d executions (%v)", queued, err)
	}
	// Unknown to the saved files and the Server cannot answer: refused.
	reachable = false
	restart(400, "worker")
	reachable = true

	// Declared in the definition, in an override file, or only running.
	var j jobs.Job
	_ = json.Unmarshal(restart(202, "web", "cache", "worker"), &j)
	var sealed string
	if err := m.DB.QueryRow(context.Background(), `SELECT payload FROM jobs WHERE id=$1`, j.ID).Scan(&sealed); err != nil {
		t.Fatal(err)
	}
	clear, err := m.Vault.Open(sealed)
	if err != nil {
		t.Fatal(err)
	}
	var in execution
	if json.Unmarshal([]byte(clear), &in) != nil || j.Kind != "compose.restart" || j.Resource != "compose:agent://test-agent:app" || in.Action != "restart" || !slices.Equal(in.Options.Services, []string{"web", "cache", "worker"}) {
		t.Fatalf("queued %+v %s", j, clear)
	}
	if strings.Contains(clear, "secret") {
		t.Fatal("a restart carries the Stack's secrets")
	}
	// One at a time per project, as every other action.
	restart(409)
}

func httpStatus(h http.Handler, u platform.User, path string) int {
	r, _ := http.NewRequest("POST", path, strings.NewReader("{}"))
	w := &statusWriter{header: http.Header{}}
	h.ServeHTTP(w, r.WithContext(platform.WithUser(r.Context(), u)))
	return w.status
}

type statusWriter struct {
	header http.Header
	status int
}

func (w *statusWriter) Header() http.Header { return w.header }
func (w *statusWriter) WriteHeader(s int)   { w.status = s }
func (w *statusWriter) Write(b []byte) (int, error) {
	if w.status == 0 {
		w.status = 200
	}
	return len(b), nil
}

// TestRestartRunsByProjectName: a restart names the project and services
// only; it reads no Compose or env file and fetches no commit.
func TestRestartRunsByProjectName(t *testing.T) {
	var args []string
	m := &Module{command: func(ctx context.Context, _ string, a ...string) *exec.Cmd {
		args = a
		return exec.CommandContext(ctx, os.Args[0], "-test.run=^$")
	}}
	run := func(services ...string) string {
		t.Helper()
		raw, _ := json.Marshal(execution{Action: "restart", Name: "app", Definition: restartDefinition, Environment: environments.Environment{Endpoint: "unix:///var/run/docker.sock"}, Options: &ExecutionOptions{Services: services}})
		var out bytes.Buffer
		if err := m.execute(context.Background(), raw, &out); err != nil {
			t.Fatal(err, out.String())
		}
		return strings.Join(args, " ")
	}
	if got := run(); got != "compose --ansi never --project-name app restart" {
		t.Fatal(got)
	}
	if got := run("web", "db"); got != "compose --ansi never --project-name app restart web db" {
		t.Fatal(got)
	}
	// The executing side checks names again.
	raw, _ := json.Marshal(ExecutionOptions{Services: []string{"--timeout=0"}})
	args = nil
	if err := m.ExecuteBundle(context.Background(), "restart", "app", restartDefinition, raw, environments.Environment{Endpoint: "unix:///var/run/docker.sock"}, nil, io.Discard); err == nil || args != nil {
		t.Fatalf("flag accepted as a service: %v %v", err, args)
	}
}

func TestRestartOnAgents(t *testing.T) {
	answer := error(nil)
	var sent string
	m := &Module{Environments: &environments.Module{AgentComposeV2: func(_ context.Context, id, action, project, definition string, options []byte, _ io.Writer) error {
		sent = strings.Join([]string{id, action, project, definition, string(options)}, "|")
		return answer
	}}}
	raw, _ := json.Marshal(execution{Action: "restart", Name: "app", Definition: restartDefinition, Environment: environments.Environment{Endpoint: "agent://a1"}, Options: &ExecutionOptions{Services: []string{"web"}}})
	if err := m.execute(context.Background(), raw, io.Discard); err != nil || !strings.HasPrefix(sent, "a1|restart|app|"+restartDefinition+"|") || !strings.Contains(sent, `"services":["web"]`) {
		t.Fatal(err, sent)
	}
	// An agent from before Restart answers that it does not know it.
	answer = errors.New("agent: Unsupported stack operation")
	if err := m.execute(context.Background(), raw, io.Discard); !errors.Is(err, errRestartAgent) {
		t.Fatal(err)
	}
	answer = errors.New("Compose restart failed: exit status 1")
	if err := m.execute(context.Background(), raw, io.Discard); err == nil || errors.Is(err, errRestartAgent) {
		t.Fatal(err)
	}
}
