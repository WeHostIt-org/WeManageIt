package server

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"wemanageit/internal/platform"
)

const gitStackTOML = `
[[server]]
name = "edge"
[server.config]
address = "https://10.0.0.5:8120"

[[stack]]
name = "blog"
[stack.config]
server = "edge"
repo = "team/blog"
git_provider = "git.example.org"
branch = "main"
run_directory = "deploy"
file_paths = ["compose.yaml", "compose.prod.yaml"]
reclone = true
environment = "TAG=1"
env_file_path = "stack.env"
additional_env_files = ["common.env"]
links = ["https://blog.example.org"]
extra_args = ["--force-recreate", "--abort-on-container-exit"]
ignore_services = ["migrate"]
auto_pull = true
destroy_before_deploy = true
webhook_force_deploy = true
auto_update = true
auto_update_skip_services = ["db"]
`

// TestImportKomodoGitStack imports a Komodo stack deploying from Git onto
// a Server with a project directory: it becomes a Git Stack with every
// setting WeManageIt has, its repository is saved for it, and its
// automatic image updates are turned on.
func TestImportKomodoGitStack(t *testing.T) {
	raw := os.Getenv("TEST_DATABASE_URL")
	if raw == "" {
		t.Skip("TEST_DATABASE_URL required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	root, err := platform.OpenDatabase(ctx, raw)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	schema := "gitstacks_test_" + strings.ReplaceAll(platform.ID(), "-", "")
	if _, err = root.Exec(ctx, "CREATE SCHEMA "+schema); err != nil {
		t.Fatal(err)
	}
	defer root.Exec(context.Background(), "DROP SCHEMA "+schema+" CASCADE")
	u, _ := url.Parse(raw)
	q := u.Query()
	q.Set("search_path", schema)
	u.RawQuery = q.Encode()
	db, err := platform.OpenDatabase(ctx, u.String())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	vault, _ := platform.NewVault(bytes.Repeat([]byte{12}, 32))
	app, err := NewWithOptions(db, vault, "setup", t.TempDir(), false, Options{StartLeaderLater: true})
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	srv := httptest.NewServer(app)
	defer srv.Close()
	app.Jobs.PollInterval = 20 * time.Millisecond
	startLeader(t, app)
	workerCtx, stopWorker := context.WithCancel(context.Background())
	workerDone := make(chan error, 1)
	go func() { workerDone <- app.Jobs.Run(workerCtx) }()
	defer func() { stopWorker(); <-workerDone }()
	jar, _ := cookiejar.New(nil)
	admin := &http.Client{Jar: jar}
	call := func(method, path string, body any, want int) []byte {
		t.Helper()
		var reader io.Reader
		if body != nil {
			b, _ := json.Marshal(body)
			reader = bytes.NewReader(b)
		}
		req, _ := http.NewRequestWithContext(ctx, method, srv.URL+path, reader)
		req.Header.Set("X-WMI-Request", "1")
		req.Header.Set("Content-Type", "application/json")
		res, err := admin.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		data, _ := io.ReadAll(res.Body)
		if res.StatusCode != want {
			t.Fatalf("%s %s: %d %s", method, path, res.StatusCode, data)
		}
		return data
	}
	call("POST", "/api/auth/setup", map[string]string{"username": "git-admin", "password": "git-stacks-long-password", "setupToken": "setup"}, 200)
	var env struct{ ID string }
	json.Unmarshal(call("POST", "/api/environments", map[string]any{"name": "edge", "endpoint": "unix:///var/run/docker.sock", "tags": []string{}}, 200), &env)

	type item struct {
		Key, Status, Detail string
		Result              *struct{ Status, Message, ID string }
	}
	var p struct {
		ID      string
		Version int
		Items   []item
	}
	json.Unmarshal(call("POST", "/api/imports", map[string]any{"source": "komodo", "files": []map[string]string{{"name": "export.toml", "content": gitStackTOML}}}, 200), &p)
	json.Unmarshal(call("PUT", "/api/imports/"+p.ID+"/mapping", map[string]any{"servers": map[string]string{"edge": env.ID}, "version": p.Version}, 200), &p)
	var planned item
	for _, it := range p.Items {
		if it.Key == "stack:edge/blog" {
			planned = it
		}
	}
	if planned.Status != "new" || !strings.Contains(planned.Detail, "Git Stack of compose.yaml, compose.prod.yaml") {
		t.Fatalf("planned %+v", planned)
	}
	var j struct{ ID, State, Output, Error string }
	json.Unmarshal(call("POST", "/api/imports/"+p.ID+"/apply", map[string]any{"items": []string{"stack:edge/blog"}, "deploy": false, "version": p.Version}, 202), &j)
	for deadline := time.Now().Add(time.Minute); j.State != "failed" && j.State != "succeeded" && time.Now().Before(deadline); {
		time.Sleep(20 * time.Millisecond)
		json.Unmarshal(call("GET", "/api/jobs/"+j.ID, nil, 200), &j)
	}
	if j.State != "succeeded" || !strings.Contains(j.Output, "Created as a Git Stack of compose.yaml, compose.prod.yaml in deploy") ||
		!strings.Contains(j.Output, "--abort-on-container-exit is not supported") || !strings.Contains(j.Output, "Automatic image updates turned on") {
		t.Fatalf("apply %s:\n%s %s", j.State, j.Output, j.Error)
	}
	var list []struct {
		ID            string
		Name          string
		Configuration struct {
			Source string
			Git    struct {
				RepositoryID string
				RunDirectory string
				FilePaths    []string
				Reclone      bool
			}
			EnvFile             string
			EnvFilePath         string
			AdditionalEnvFiles  []struct{ Path string }
			Links               []struct{ URL string }
			Arguments           map[string][]string
			IgnoredServices     []string
			PrePull             bool
			DestroyBeforeDeploy bool
			Webhook             struct{ Enabled, ForceDeploy bool }
		}
	}
	json.Unmarshal(call("GET", "/api/stacks", nil, 200), &list)
	if len(list) != 1 {
		t.Fatalf("stacks %+v", list)
	}
	c := list[0].Configuration
	if c.Source != "git" || c.Git.RunDirectory != "deploy" || strings.Join(c.Git.FilePaths, ",") != "compose.yaml,compose.prod.yaml" || !c.Git.Reclone ||
		c.EnvFile != "TAG=1\n" || c.EnvFilePath != "stack.env" || len(c.AdditionalEnvFiles) != 1 || len(c.Links) != 1 ||
		strings.Join(c.Arguments["deploy"], ",") != "--force-recreate" || strings.Join(c.IgnoredServices, ",") != "migrate" ||
		!c.PrePull || !c.DestroyBeforeDeploy || !c.Webhook.Enabled || !c.Webhook.ForceDeploy {
		t.Fatalf("imported configuration %+v", c)
	}
	var url, excluded string
	if err := db.QueryRow(ctx, `SELECT url FROM git_repositories WHERE id::text=$1 AND environment_id IS NULL`, c.Git.RepositoryID).Scan(&url); err != nil || url != "https://git.example.org/team/blog.git" {
		t.Fatalf("repository %q %v", url, err)
	}
	if err := db.QueryRow(ctx, `SELECT array_to_string(excluded,',') FROM image_update_policies WHERE kind='stack' AND target=$1`, list[0].ID).Scan(&excluded); err != nil || excluded != "db" {
		t.Fatalf("update policy %q %v", excluded, err)
	}
	// Full Stack Auto Update redeploys every service but the excluded ones.
	call("PUT", "/api/image-updates/policies", map[string]any{"kind": "stack", "target": list[0].ID, "excluded": []string{"db"}, "fullStack": true}, 200)
	var updates struct {
		Policies []struct {
			Target    string
			FullStack bool
		}
	}
	json.Unmarshal(call("GET", "/api/image-updates", nil, 200), &updates)
	if len(updates.Policies) != 1 || !updates.Policies[0].FullStack {
		t.Fatalf("policies %+v", updates.Policies)
	}
	// Polling a Git Stack is GitOps automation on the Stack.
	call("PUT", "/api/gitops/automations/stack/"+list[0].ID, map[string]any{"enabled": true, "pollMinutes": 5, "autoApply": true, "version": 0}, 200)
	call("PUT", "/api/gitops/automations/stack/"+list[0].ID, map[string]any{"enabled": true, "reconcileMinutes": 30, "autoApply": false, "version": 1}, 400)
	var automations []struct{ TargetKind, TargetName string }
	json.Unmarshal(call("GET", "/api/gitops/automations", nil, 200), &automations)
	if len(automations) != 1 || automations[0].TargetKind != "stack" || automations[0].TargetName != "blog" {
		t.Fatalf("automations %+v", automations)
	}
}
