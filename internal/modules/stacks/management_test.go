package stacks

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"github.com/jackc/pgx/v5/pgxpool"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"wemanageit/internal/modules/environments"
	"wemanageit/internal/modules/jobs"
	"wemanageit/internal/platform"
)

func stackFixture(t *testing.T) (*Module, *http.ServeMux, platform.User, string) {
	t.Helper()
	raw := os.Getenv("TEST_DATABASE_URL")
	if raw == "" {
		t.Skip("TEST_DATABASE_URL required")
	}
	ctx := context.Background()
	root, err := pgxpool.New(ctx, raw)
	if err != nil {
		t.Fatal(err)
	}
	schema := "stack_test_" + strings.ReplaceAll(platform.ID(), "-", "")
	if _, err = root.Exec(ctx, "CREATE SCHEMA "+schema); err != nil {
		t.Fatal(err)
	}
	u, _ := url.Parse(raw)
	q := u.Query()
	q.Set("search_path", schema)
	u.RawQuery = q.Encode()
	db, err := platform.OpenDatabase(ctx, u.String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close(); _, _ = root.Exec(ctx, "DROP SCHEMA "+schema+" CASCADE"); root.Close() })
	vault, _ := platform.NewVault(bytes.Repeat([]byte{9}, 32))
	queue, err := jobs.New(ctx, db, vault)
	if err != nil {
		t.Fatal(err)
	}
	env := &environments.Module{DB: db, Vault: vault}
	m := &Module{DB: db, Vault: vault, Jobs: queue, Environments: env}
	mux := http.NewServeMux()
	m.Register(mux)
	actor := platform.User{ID: platform.ID(), Username: "stack-admin", Role: "admin"}
	id := platform.ID()
	if _, err = db.Exec(ctx, `INSERT INTO users(id,username,password_hash,role) VALUES($1,$2,'test','admin')`, actor.ID, actor.Username); err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(ctx, `INSERT INTO environments(id,name,endpoint) VALUES($1,'test-host','unix:///var/run/docker.sock')`, id); err != nil {
		t.Fatal(err)
	}
	return m, mux, actor, id
}
func stackRequest(t *testing.T, h http.Handler, u platform.User, method, path string, body any, want int) []byte {
	t.Helper()
	raw, _ := json.Marshal(body)
	r := httptest.NewRequest(method, path, bytes.NewReader(raw))
	r = r.WithContext(platform.WithUser(r.Context(), u))
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != want {
		t.Fatalf("%s %s: %d want %d: %s", method, path, w.Code, want, w.Body.String())
	}
	return w.Body.Bytes()
}
func TestConfigurationGuards(t *testing.T) {
	good := Configuration{Files: []ComposeFile{{Name: "override.yml", Content: "services: {}"}}, EnvFile: "# comment\nPORT=8080\nPASSWORD='a b'", Bindings: map[string]string{"TOKEN": "GLOBAL_TOKEN"}, Arguments: map[string][]string{"global": {"--profile=jobs", "--parallel=2"}, "deploy": {"--pull=always", "--wait"}}}
	if err := validateConfiguration(good, "services: {}"); err != nil {
		t.Fatal(err)
	}
	for _, c := range []Configuration{
		{Source: "host", HostFiles: []string{"../compose.yaml"}},
		{Files: []ComposeFile{{Name: "../evil.yaml", Content: "x"}}},
		{Files: []ComposeFile{{Name: "compose.yaml", Content: "x"}}},
		{EnvFile: "COMPOSE_FILE=/bad.yaml"}, {EnvFile: "PATH=/bad"}, {EnvFile: "X='unterminated"}, {EnvFile: "export X=1"},
		{Bindings: map[string]string{"DOCKER_HOST": "OTHER"}},
		{Arguments: map[string][]string{"global": {"--file=/bad"}}}, {Arguments: map[string][]string{"down": {"--volumes"}}}, {Arguments: map[string][]string{"deploy": {"--build"}}},
	} {
		if err := validateConfiguration(c, "services: {}"); err == nil {
			t.Fatalf("accepted unsafe configuration %+v", c)
		}
	}
	if err := validateConfiguration(Configuration{Source: "host", HostFiles: []string{"/srv/app/compose.yaml", "/srv/app/override.yaml"}, Arguments: map[string][]string{"deploy": {"--build"}}}, ""); err != nil {
		t.Fatal(err)
	}
	for _, services := range [][]string{{"--remove-orphans"}, {"web", "web"}, {"web;sh"}} {
		if validateServices("deploy", services) == nil {
			t.Fatal("invalid service accepted")
		}
	}
	if validateServices("down", []string{"web"}) == nil {
		t.Fatal("partial down accepted")
	}
}
func TestStackEncryptedSettingsSharedSecretsAndVersions(t *testing.T) {
	m, h, u, env := stackFixture(t)
	stackRequest(t, h, u, "PUT", "/api/stack-values/DB_SECRET", map[string]any{"value": "db-password-secret", "secret": true, "version": 0}, 200)
	values := stackRequest(t, h, u, "GET", "/api/stack-values", nil, 200)
	if bytes.Contains(values, []byte("db-password-secret")) {
		t.Fatal("secret disclosed")
	}
	stackRequest(t, h, u, "PUT", "/api/stack-values/DB_SECRET", map[string]any{"secret": true, "version": 1}, 200)
	stackRequest(t, h, u, "PUT", "/api/stack-values/DB_SECRET", map[string]any{"secret": false, "version": 2}, 400)
	config := Configuration{Source: "editor", Files: []ComposeFile{{Name: "override.yaml", Content: "# override-secret\nservices: {}"}}, EnvFile: "LOCAL=env-secret", Bindings: map[string]string{"PASSWORD": "DB_SECRET"}, IgnoredServices: []string{"migration"}}
	in := map[string]any{"environmentId": env, "name": "app", "definition": "services: {}", "configuration": config}
	raw := stackRequest(t, h, u, "POST", "/api/stacks", in, 200)
	var result struct {
		ID      string `json:"id"`
		Version int    `json:"version"`
	}
	_ = json.Unmarshal(raw, &result)
	var stored string
	if err := m.DB.QueryRow(context.Background(), `SELECT configuration FROM stacks WHERE id=$1`, result.ID).Scan(&stored); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(stored, "env-secret") {
		t.Fatal("plaintext settings")
	}
	prepared, err := m.PrepareProcedure(context.Background(), result.ID, "deploy")
	if err != nil {
		t.Fatal(err)
	}
	var snapshot execution
	if json.Unmarshal(prepared.Payload, &snapshot) != nil {
		t.Fatal("invalid payload")
	}
	if snapshot.Options.Variables["PASSWORD"] != "db-password-secret" || snapshot.Options.Configuration.Files[0].Name != "override.yaml" {
		t.Fatal("snapshot lost settings")
	}
	raw = stackRequest(t, h, u, "POST", "/api/stacks/"+result.ID+"/deploy", map[string]any{"version": 1, "services": []string{"web"}}, 202)
	var job jobs.Job
	_ = json.Unmarshal(raw, &job)
	var payload string
	if err = m.DB.QueryRow(context.Background(), `SELECT payload FROM jobs WHERE id=$1`, job.ID).Scan(&payload); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(payload, "db-password-secret") {
		t.Fatal("plaintext queued secret")
	}
	stackRequest(t, h, u, "POST", "/api/stacks/"+result.ID+"/stop", map[string]any{}, 409)
	in["version"] = 1
	stackRequest(t, h, u, "PUT", "/api/stacks/"+result.ID, in, 200)
	stackRequest(t, h, u, "PUT", "/api/stacks/"+result.ID, in, 409)
	stackRequest(t, h, u, "POST", "/api/stacks/"+result.ID+"/deploy", map[string]any{"version": 1}, 400)
	stackRequest(t, h, u, "DELETE", "/api/stack-values/DB_SECRET", map[string]int{"version": 2}, 200)
	if _, err = m.PrepareProcedure(context.Background(), result.ID, "deploy"); err == nil {
		t.Fatal("missing shared secret did not reject run")
	}
	clear, err := m.Vault.Open(payload)
	if err != nil || !strings.Contains(clear, "db-password-secret") {
		t.Fatal("accepted job did not retain snapshot")
	}
	viewer := u
	viewer.Role = "viewer"
	for _, route := range []struct{ method, path string }{{"GET", "/api/stacks"}, {"GET", "/api/stacks/" + result.ID + "/services"}, {"GET", "/api/environments/" + env + "/compose-projects"}, {"GET", "/api/stack-values"}, {"PUT", "/api/stack-values/X"}, {"DELETE", "/api/stack-values/X"}, {"POST", "/api/stacks/" + result.ID + "/deploy"}} {
		stackRequest(t, h, viewer, route.method, route.path, nil, 403)
	}
}

type engineTransport func(*http.Request) (*http.Response, error)

func (f engineTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
func TestImportServicesAndHealth(t *testing.T) {
	m, h, u, env := stackFixture(t)
	if _, err := m.DB.Exec(context.Background(), `UPDATE environments SET endpoint='agent://test-agent' WHERE id=$1`, env); err != nil {
		t.Fatal(err)
	}
	m.Environments.AgentTransport = engineTransport(func(r *http.Request) (*http.Response, error) {
		body := `{"ApiVersion":"1.47"}`
		if strings.Contains(r.URL.Path, "containers/json") {
			if r.URL.Query().Get("filters") == "" {
				t.Fatal("missing project filter")
			}
			body = `[{"Id":"web-id","Names":["/app-web-1"],"Image":"nginx:alpine","State":"running","Status":"Up (healthy)","Labels":{"com.docker.compose.project":"app","com.docker.compose.service":"web"}},{"Id":"job-id","State":"exited","Status":"Exited (0)","Labels":{"com.docker.compose.project":"app","com.docker.compose.service":"migration"}},{"Id":"oneoff","State":"exited","Labels":{"com.docker.compose.project":"app","com.docker.compose.service":"oneoff","com.docker.compose.oneoff":"True"}},{"Id":"other","State":"exited","Labels":{"com.docker.compose.project":"other","com.docker.compose.service":"other"}}]`
		}
		return &http.Response{StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(body))}, nil
	})
	b := stackRequest(t, h, u, "GET", "/api/environments/"+env+"/compose-projects", nil, 200)
	if bytes.Contains(b, []byte("oneoff")) {
		t.Fatal("one-off included")
	}
	config := Configuration{Source: "host", HostFiles: []string{"/srv/app/compose.yaml"}, IgnoredServices: []string{"migration"}}
	raw := stackRequest(t, h, u, "POST", "/api/stacks", map[string]any{"environmentId": env, "name": "app", "definition": "", "configuration": config, "import": true}, 200)
	var result map[string]any
	_ = json.Unmarshal(raw, &result)
	id := result["id"].(string)
	b = stackRequest(t, h, u, "GET", "/api/stacks/"+id+"/services", nil, 200)
	if !bytes.Contains(b, []byte(`"health":"healthy"`)) || bytes.Contains(b, []byte("other")) || bytes.Contains(b, []byte("oneoff")) {
		t.Fatalf("wrong health grouping: %s", b)
	}
	stackRequest(t, h, u, "POST", "/api/stacks", map[string]any{"environmentId": env, "name": "missing", "definition": "services: {}", "import": true}, 409)
	if _, err := m.DB.Exec(context.Background(), `UPDATE environments SET endpoint='https://remote.test' WHERE id=$1`, env); err != nil {
		t.Fatal(err)
	}
	stackRequest(t, h, u, "POST", "/api/stacks", map[string]any{"environmentId": env, "name": "remote", "definition": "", "configuration": config}, 400)
}
func TestBundleCommandAndAgentRouting(t *testing.T) {
	var cmd *exec.Cmd
	m := &Module{command: func(ctx context.Context, _ string, args ...string) *exec.Cmd {
		cmd = exec.CommandContext(ctx, os.Args[0], append([]string{"-test.run=TestComposeHelper", "--", "--wmi-compose-helper"}, args...)...)
		return cmd
	}}
	opts := ExecutionOptions{Configuration: Configuration{Source: "editor", Files: []ComposeFile{{Name: "override.yaml", Content: "# snapshot-secret\nservices: {}"}}, EnvFile: "APP_TAG=stable", Arguments: map[string][]string{"global": {"--profile=web"}, "deploy": {"--pull=always"}}}, Variables: map[string]string{"PASSWORD": "literal $value"}, Services: []string{"web"}}
	raw, _ := json.Marshal(opts)
	var out bytes.Buffer
	if err := m.ExecuteBundle(context.Background(), "deploy", "app", "# snapshot-secret\nservices: {}", raw, environments.Environment{Endpoint: "unix:///var/run/docker.sock"}, nil, &out); err != nil {
		t.Fatal(err, out.String())
	}
	args := strings.Join(cmd.Args, "|")
	if strings.Count(args, "--file|") != 2 || !strings.Contains(args, "--env-file|") || !strings.Contains(args, "up|-d|--no-deps|--pull=always|web") || strings.Contains(args, "--remove-orphans") {
		t.Fatal("wrong service command", args)
	}
	if !strings.Contains(strings.Join(cmd.Env, "\n"), "PASSWORD=literal $value") {
		t.Fatal("binding lost")
	}
	if _, err := os.Stat(cmd.Dir); !os.IsNotExist(err) {
		t.Fatal("temporary bundle not removed")
	}
	m.Environments = &environments.Module{AgentComposeV2: func(ctx context.Context, id, action, project, definition string, body []byte, out io.Writer) error {
		if id != "host-id" || action != "deploy" || project != "app" || !bytes.Contains(body, []byte("literal $value")) {
			t.Fatal("agent bundle changed")
		}
		return errors.New("routed-v2")
	}}
	err := m.ExecuteBundle(context.Background(), "deploy", "app", "# snapshot-secret", raw, environments.Environment{Endpoint: "agent://host-id"}, nil, &out)
	if err == nil || err.Error() != "routed-v2" {
		t.Fatal("agent v2 not used", err)
	}
	m.Environments.AgentComposeV2 = nil
	if err = m.ExecuteBundle(context.Background(), "deploy", "app", "# snapshot-secret", raw, environments.Environment{Endpoint: "agent://host-id"}, nil, &out); err == nil {
		t.Fatal("missing agent v2 silently ignored")
	}
}

// Optional real Compose parser check; no daemon or container operations are used.
func TestRealComposeMergeAndInterpolation(t *testing.T) {
	binary := os.Getenv("TEST_COMPOSE_BINARY")
	if binary == "" {
		t.Skip("TEST_COMPOSE_BINARY required")
	}
	m := &Module{command: func(ctx context.Context, _ string, args ...string) *exec.Cmd {
		for i, arg := range args {
			if arg == "--quiet" {
				args[i] = "--format=json"
			}
		}
		return exec.CommandContext(ctx, binary, args...)
	}}
	opts := ExecutionOptions{Configuration: Configuration{Source: "editor", EnvFile: "APP_TAG=stable\nPASSWORD=env-file-value\nLOCAL='local value'", Files: []ComposeFile{{Name: "production.yaml", Content: "services:\n  web:\n    image: nginx:${APP_TAG}\n    environment:\n      MODE: production\n"}}}, Variables: map[string]string{"PASSWORD": "bound$literal"}}
	raw, _ := json.Marshal(opts)
	var out bytes.Buffer
	definition := "services:\n  web:\n    image: nginx:alpine\n    environment:\n      PASSWORD: ${PASSWORD}\n      LOCAL: ${LOCAL}\n"
	if err := m.ExecuteBundle(context.Background(), "validate", "merge-test", definition, raw, environments.Environment{Endpoint: "https://127.0.0.1:1"}, nil, &out); err != nil {
		t.Fatal(err, out.String())
	}
	start := strings.Index(out.String(), "{")
	if start < 0 {
		t.Fatal("missing Compose JSON", out.String())
	}
	var model struct {
		Services map[string]struct {
			Image       string
			Environment map[string]string
		}
	}
	if err := json.Unmarshal(out.Bytes()[start:], &model); err != nil {
		t.Fatal(err)
	}
	web := model.Services["web"]
	// Compose's rendered configuration escapes literal dollar signs for reuse.
	if web.Image != "nginx:stable" || strings.ReplaceAll(web.Environment["PASSWORD"], "$$", "$") != "bound$literal" || web.Environment["LOCAL"] != "local value" || web.Environment["MODE"] != "production" {
		t.Fatalf("unexpected Compose merge: %+v", web)
	}
}

func TestHostFilesKeepTheirDirectoryAndAreNeverRemoved(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Host files use Linux absolute paths")
	}
	dir := t.TempDir()
	file := filepath.Join(dir, "compose.yaml")
	if err := os.WriteFile(file, []byte("# snapshot-secret\nservices: {}"), 0600); err != nil {
		t.Fatal(err)
	}
	var command *exec.Cmd
	m := &Module{command: func(ctx context.Context, _ string, args ...string) *exec.Cmd {
		command = exec.CommandContext(ctx, os.Args[0], append([]string{"-test.run=TestComposeHelper", "--", "--wmi-compose-helper"}, args...)...)
		return command
	}}
	options, _ := json.Marshal(ExecutionOptions{Configuration: Configuration{Source: "host", HostFiles: []string{file}}})
	var out bytes.Buffer
	if err := m.ExecuteBundle(context.Background(), "deploy", "app", "", options, environments.Environment{Endpoint: "unix:///var/run/docker.sock"}, nil, &out); err != nil {
		t.Fatal(err, out.String())
	}
	if command.Dir != dir {
		t.Fatal("relative paths lost host directory")
	}
	if _, err := os.Stat(file); err != nil {
		t.Fatal("host file removed", err)
	}
}
