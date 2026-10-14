package gitops

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"
	"wemanageit/internal/modules/containers"
	"wemanageit/internal/modules/environments"
	gitmodule "wemanageit/internal/modules/git"
	"wemanageit/internal/modules/jobs"
	"wemanageit/internal/modules/stacks"
	"wemanageit/internal/platform"

	"github.com/jackc/pgx/v5/pgxpool"
)

// remote simulates Git servers: each repository URL has commits and a moving head.
type remote struct {
	mu      sync.Mutex
	commits map[string]map[string]map[string]string // url → commit → files
	heads   map[string]string
	n       int
}

func (r *remote) push(url string, files map[string]string) string {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.n++
	sha := fmt.Sprintf("%040x", r.n)
	if r.commits[url] == nil {
		r.commits[url] = map[string]map[string]string{}
	}
	r.commits[url][sha] = files
	r.heads[url] = sha
	return sha
}

type fakeTree struct {
	commit string
	files  map[string]string
}

func (t fakeTree) Commit() string { return t.commit }
func (t fakeTree) Close()         {}
func (t fakeTree) Read(file string) (string, error) {
	content, ok := t.files[file]
	if !ok {
		return "", errors.New(file + " not found")
	}
	return content, nil
}
func (t fakeTree) List(dir string) ([]string, error) {
	out := []string{}
	for p := range t.files {
		if dir == "." || p == dir || strings.HasPrefix(p, dir+"/") {
			out = append(out, p)
		}
	}
	sort.Strings(out)
	return out, nil
}

type fixtureState struct {
	m      *Module
	mux    *http.ServeMux
	admin  platform.User
	remote *remote
	mu     sync.Mutex
	events []string
	stacks map[string]string
}

func (f *fixtureState) record(event string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.events = append(f.events, event)
}
func (f *fixtureState) log() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string{}, f.events...)
}
func setup(t *testing.T) *fixtureState {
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
	schema := "gitops_test_" + strings.ReplaceAll(platform.ID(), "-", "")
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
	vault, _ := platform.NewVault(bytes.Repeat([]byte{5}, 32))
	queue, err := jobs.New(ctx, db, vault)
	if err != nil {
		t.Fatal(err)
	}
	queue.PollInterval = 10 * time.Millisecond
	env := &environments.Module{DB: db, Vault: vault}
	stack := &stacks.Module{DB: db, Vault: vault, Environments: env, Jobs: queue}
	git, err := gitmodule.New(ctx, db, vault, queue, env, stack)
	if err != nil {
		t.Fatal(err)
	}
	c := &containers.Module{DB: db, Environments: env, Jobs: queue}
	m, err := New(ctx, db, vault, queue, env, git, stack, c)
	if err != nil {
		t.Fatal(err)
	}
	f := &fixtureState{m: m, mux: http.NewServeMux(), remote: &remote{commits: map[string]map[string]map[string]string{}, heads: map[string]string{}}, stacks: map[string]string{}}
	m.open = func(_ context.Context, src gitmodule.Source, commit string) (Tree, error) {
		f.remote.mu.Lock()
		defer f.remote.mu.Unlock()
		if commit == "" {
			commit = f.remote.heads[src.Repo.URL]
		}
		files, ok := f.remote.commits[src.Repo.URL][commit]
		if !ok {
			return nil, errors.New("Git operation failed")
		}
		if src.Repo.AccountID != "" && src.Credential.Token != "reader-token" {
			return nil, errors.New("wrong credential")
		}
		return fakeTree{commit, files}, nil
	}
	m.deployStack = func(_ context.Context, project, content string, e environments.Environment, _ *environments.TLSCredentials, out io.Writer) error {
		if strings.Contains(content, "fail-deploy") {
			return errors.New("compose up failed")
		}
		f.record("deploy " + project + "@" + e.Name)
		f.mu.Lock()
		f.stacks[project] = content
		f.mu.Unlock()
		return nil
	}
	m.converge = func(_ context.Context, e environments.Environment, _ *environments.TLSCredentials, in containers.CreateInput, out io.Writer) error {
		f.record("converge " + in.Name + "@" + e.Name + " " + in.Image)
		return nil
	}
	m.Register(f.mux, f.mux)
	git.Register(f.mux, f.mux)
	stack.Register(f.mux)
	queue.Register(f.mux)
	f.admin = platform.User{ID: platform.ID(), Username: "sync-admin", Role: "admin"}
	if _, err = db.Exec(ctx, `INSERT INTO users(id,username,password_hash,role) VALUES($1,$2,'unused','admin')`, f.admin.ID, f.admin.Username); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"edge", "data"} {
		if _, err = db.Exec(ctx, `INSERT INTO environments(id,name,endpoint) VALUES($1,$2,'unix:///var/run/docker.sock')`, platform.ID(), name); err != nil {
			t.Fatal(err)
		}
	}
	run, stop := context.WithCancel(ctx)
	done := make(chan error, 1)
	go func() { done <- queue.Run(run) }()
	t.Cleanup(func() { stop(); <-done })
	return f
}
func (f *fixtureState) call(t *testing.T, u platform.User, method, path string, body any, want int) []byte {
	t.Helper()
	b, _ := json.Marshal(body)
	req := httptest.NewRequest(method, path, bytes.NewReader(b))
	req = req.WithContext(platform.WithUser(req.Context(), u))
	w := httptest.NewRecorder()
	f.mux.ServeHTTP(w, req)
	if w.Code != want {
		t.Fatalf("%s %s: got %d want %d: %s", method, path, w.Code, want, w.Body.String())
	}
	return w.Body.Bytes()
}
func (f *fixtureState) wait(t *testing.T, body []byte, state string) jobs.Job {
	t.Helper()
	var j jobs.Job
	_ = json.Unmarshal(body, &j)
	deadline := time.Now().Add(10 * time.Second)
	for {
		current, err := f.m.Jobs.Get(context.Background(), j.ID)
		if err != nil {
			t.Fatal(err)
		}
		if current.State == state {
			return current
		}
		if current.FinishedAt != nil || time.Now().After(deadline) {
			t.Fatalf("job %s: want %s, got %s\n%s", j.ID, state, current.State, current.Output)
		}
		time.Sleep(10 * time.Millisecond)
	}
}
func (f *fixtureState) refresh(t *testing.T, id string) Plan {
	t.Helper()
	f.wait(t, f.call(t, f.admin, "POST", "/api/gitops/syncs/"+id+"/refresh", nil, 202), "succeeded")
	var p Plan
	if err := json.Unmarshal(f.call(t, f.admin, "GET", "/api/gitops/syncs/"+id+"/plan", nil, 200), &p); err != nil {
		t.Fatal(err)
	}
	return p
}
func (f *fixtureState) apply(t *testing.T, id string, p Plan, state string) jobs.Job {
	t.Helper()
	return f.wait(t, f.call(t, f.admin, "POST", "/api/gitops/syncs/"+id+"/apply", map[string]string{"digest": p.Digest}, 202), state)
}
func actions(p Plan) string {
	out := []string{}
	for _, s := range p.Steps {
		entry := s.Action + " " + s.Kind + ":" + s.Name
		if s.Deploy {
			entry += "!"
		}
		out = append(out, entry)
	}
	return strings.Join(out, ", ")
}
func idOf(b []byte) string {
	var v map[string]any
	_ = json.Unmarshal(b, &v)
	return v["id"].(string)
}

const (
	infraURL = "https://git.example.org/team/infra.git"
	appsURL  = "https://git.example.org/team/apps.git"
)

func resources(web string) map[string]string {
	return map[string]string{
		"resources/apps.toml": `
[[repository]]
name = "apps"
url = "` + appsURL + `"
provider = "gitlab"
account = "work"
`,
		"resources/services.toml": `
[[stack]]
name = "web"
environment = "edge"
repository = "apps"
file = "web/compose.yaml"
after = ["db"]

[[deployment]]
name = "db"
environment = "data"
image = "postgres:18"

[[stack]]
name = "monitoring"
environment = "edge"
deploy = false
compose = """
services:
  agent:
    image: busybox
"""
`,
		"README.md": "not a resource file",
	}
}
func TestResourceSyncLifecycle(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	f.call(t, f.admin, "POST", "/api/git/accounts", map[string]any{"name": "work", "address": "https://git.example.org/team", "username": "reader", "token": "reader-token"}, 200)
	account := ""
	_ = f.m.DB.QueryRow(ctx, `SELECT id FROM git_accounts`).Scan(&account)
	infra := idOf(f.call(t, f.admin, "POST", "/api/git/repositories", map[string]any{"name": "infra", "url": infraURL, "provider": "gitlab", "accountId": account, "branch": "main"}, 200))
	first := f.remote.push(infraURL, resources(""))
	appsV1 := f.remote.push(appsURL, map[string]string{"web/compose.yaml": "services:\n  web:\n    image: nginx:1.27\n"})
	sync := idOf(f.call(t, f.admin, "POST", "/api/gitops/syncs", map[string]any{"name": "production", "repositoryId": infra, "path": "resources"}, 200))
	f.call(t, f.admin, "POST", "/api/gitops/syncs", map[string]any{"name": "bad", "repositoryId": infra, "path": "../etc"}, 400)
	f.call(t, f.admin, "POST", "/api/gitops/syncs/"+sync+"/apply", map[string]string{"digest": "none"}, 409)

	for _, role := range []string{"operator", "viewer"} {
		u := f.admin
		u.Role = role
		f.call(t, u, "GET", "/api/gitops/syncs", nil, 403)
		f.call(t, u, "GET", "/api/gitops/syncs/"+sync+"/plan", nil, 403)
		f.call(t, u, "POST", "/api/gitops/syncs/"+sync+"/refresh", nil, 403)
		f.call(t, u, "POST", "/api/gitops/syncs/"+sync+"/apply", map[string]string{"digest": "x"}, 403)
		f.call(t, u, "GET", "/api/gitops/export", nil, 403)
	}
	schema := f.call(t, platform.User{}, "GET", "/schemas/resource-sync.json", nil, 200)
	if !json.Valid(schema) {
		t.Fatal("schema route did not return JSON")
	}

	// Plan: nothing changes until apply. Order honors after and repository dependencies.
	plan := f.refresh(t, sync)
	if got := actions(plan); got != "create repository:apps, create deployment:db!, create stack:web!, create stack:monitoring" {
		t.Fatalf("plan: %s", got)
	}
	if plan.Commit != first || len(plan.Sources) != 1 || plan.Sources[0].Commit != appsV1 || strings.Join(plan.Files, ",") != "resources/apps.toml,resources/services.toml" {
		t.Fatalf("plan sources: %+v", plan)
	}
	if len(f.log()) != 0 {
		t.Fatal("planning changed resources")
	}
	var stored string
	_ = f.m.DB.QueryRow(ctx, `SELECT plan FROM gitops_syncs WHERE id=$1`, sync).Scan(&stored)
	if strings.Contains(stored, "nginx") {
		t.Fatal("plan stored in plaintext")
	}

	// A push after review does not change what is applied: apply pins the reviewed commits.
	f.remote.push(appsURL, map[string]string{"web/compose.yaml": "services:\n  web:\n    image: nginx:unreviewed\n"})
	job := f.apply(t, sync, plan, "succeeded")
	if got := strings.Join(f.log(), ", "); got != "converge db@data postgres:18, deploy web@edge" {
		t.Fatalf("apply order: %s\n%s", got, job.Output)
	}
	if !strings.Contains(f.stacks["web"], "nginx:1.27") {
		t.Fatal("apply used an unreviewed commit")
	}
	repos, _ := f.m.Git.RepositoriesByName(ctx)
	if repos["apps"].AccountID != account || repos["apps"].LastCommit != appsV1 {
		t.Fatalf("repository not created and synced before its stack: %+v", repos["apps"])
	}
	envs := map[string]string{}
	rows, _ := f.m.DB.Query(ctx, `SELECT name,id FROM environments`)
	for rows.Next() {
		var n, id string
		_ = rows.Scan(&n, &id)
		envs[n] = id
	}
	rows.Close()
	if def, ok, _ := f.m.Stacks.Saved(ctx, envs["edge"], "monitoring"); !ok || !strings.Contains(def, "busybox") {
		t.Fatal("deploy=false stack not saved")
	}
	var managed int
	_ = f.m.DB.QueryRow(ctx, `SELECT count(*) FROM gitops_resources WHERE sync_id=$1`, sync).Scan(&managed)
	if managed != 4 {
		t.Fatalf("managed resources: %d", managed)
	}

	// Converged: a refresh reports no changes, and applying it changes nothing.
	plan = f.refresh(t, sync)
	if plan.Summary["unchanged"] != 3 || plan.Summary["update"] != 1 {
		t.Fatalf("after apply, only the unreviewed web push should differ: %s", actions(plan))
	}
	before := len(f.log())
	f.apply(t, sync, plan, "succeeded")
	if got := f.log()[before:]; len(got) != 1 || got[0] != "deploy web@edge" {
		t.Fatalf("only the changed stack should deploy: %v", got)
	}
	plan = f.refresh(t, sync)
	if plan.Summary["unchanged"] != 4 {
		t.Fatalf("not converged: %s", actions(plan))
	}

	// Configuration changed outside Git after review: apply refuses and changes nothing.
	f.remote.push(infraURL, map[string]string{"resources/x.toml": strings.Replace(resources("")["resources/services.toml"], "postgres:18", "postgres:18.1", 1), "resources/apps.toml": resources("")["resources/apps.toml"]})
	plan = f.refresh(t, sync)
	if got := actions(plan); !strings.Contains(got, "update deployment:db!") {
		t.Fatalf("image change not detected: %s", got)
	}
	var stackID string
	_ = f.m.DB.QueryRow(ctx, `SELECT id FROM stacks WHERE name='monitoring'`).Scan(&stackID)
	f.call(t, f.admin, "PUT", "/api/stacks/"+stackID, map[string]any{"environmentId": envs["edge"], "name": "monitoring", "definition": "services: {}\n"}, 200)
	before = len(f.log())
	job = f.apply(t, sync, plan, "failed")
	if !strings.Contains(job.Output, "changed since the plan was reviewed") || len(f.log()) != before {
		t.Fatalf("stale plan applied:\n%s", job.Output)
	}
	plan = f.refresh(t, sync)
	if got := actions(plan); got != "unchanged repository:apps, update deployment:db!, unchanged stack:web, update stack:monitoring" {
		t.Fatalf("drift not reported: %s", got)
	}
	f.apply(t, sync, plan, "succeeded")

	// A second sync cannot take over resources the first one manages.
	other := idOf(f.call(t, f.admin, "POST", "/api/gitops/syncs", map[string]any{"name": "shadow", "repositoryId": infra, "path": "resources"}, 200))
	job = f.wait(t, f.call(t, f.admin, "POST", "/api/gitops/syncs/"+other+"/refresh", nil, 202), "failed")
	if !strings.Contains(job.Output, "managed by another resource sync") {
		t.Fatalf("ownership not enforced:\n%s", job.Output)
	}
	f.call(t, f.admin, "DELETE", "/api/gitops/syncs/"+other, nil, 200)
	f.call(t, f.admin, "DELETE", "/api/git/repositories/"+infra, nil, 409)

	// Removing a declaration retains the resource unless pruning is enabled.
	trimmed := map[string]string{"resources/apps.toml": resources("")["resources/apps.toml"], "resources/services.toml": `
[[stack]]
name = "web"
environment = "edge"
repository = "apps"
file = "web/compose.yaml"
`}
	f.remote.push(infraURL, trimmed)
	plan = f.refresh(t, sync)
	if got := actions(plan); got != "unchanged repository:apps, unchanged stack:web, retain deployment:db, retain stack:monitoring" {
		t.Fatalf("orphans without pruning: %s", got)
	}
	var listed []Sync
	_ = json.Unmarshal(f.call(t, f.admin, "GET", "/api/gitops/syncs", nil, 200), &listed)
	if len(listed) != 1 || listed[0].PlanDigest != plan.Digest || listed[0].AppliedCommit == "" {
		t.Fatalf("sync status: %+v", listed)
	}
	f.call(t, f.admin, "PUT", "/api/gitops/syncs/"+sync, map[string]any{"name": "production", "repositoryId": infra, "path": "resources", "prune": true, "version": listed[0].Version}, 200)
	f.call(t, f.admin, "POST", "/api/gitops/syncs/"+sync+"/apply", map[string]string{"digest": plan.Digest}, 409)
	plan = f.refresh(t, sync)
	if got := actions(plan); got != "unchanged repository:apps, unchanged stack:web, release deployment:db, delete stack:monitoring" {
		t.Fatalf("orphans with pruning: %s", got)
	}
	f.apply(t, sync, plan, "succeeded")
	if _, ok, _ := f.m.Stacks.Saved(ctx, envs["edge"], "monitoring"); ok {
		t.Fatal("pruned stack definition retained")
	}
	_ = f.m.DB.QueryRow(ctx, `SELECT count(*) FROM gitops_resources WHERE sync_id=$1`, sync).Scan(&managed)
	if managed != 2 {
		t.Fatalf("ownership after prune: %d", managed)
	}

	// Failures stop the apply at the failing step and report what ran.
	f.remote.push(appsURL, map[string]string{"web/compose.yaml": "services:\n  web:\n    image: fail-deploy\n"})
	plan = f.refresh(t, sync)
	job = f.apply(t, sync, plan, "failed")
	if !strings.Contains(job.Output, "Stopped at stack web") {
		t.Fatalf("failure not reported:\n%s", job.Output)
	}
	if plan = f.refresh(t, sync); plan.Summary["update"] != 1 {
		t.Fatal("failed deployment recorded as applied")
	}

	// Export reproduces managed configuration as parseable TOML without credentials.
	var exported map[string]string
	_ = json.Unmarshal(f.call(t, f.admin, "GET", "/api/gitops/export", nil, 200), &exported)
	if strings.Contains(exported["toml"], "reader-token") {
		t.Fatal("credential exported")
	}
	doc, err := Parse([]File{{"export.toml", exported["toml"]}})
	if err != nil {
		t.Fatalf("export does not parse: %v\n%s", err, exported["toml"])
	}
	if len(doc.Repositories) != 2 || doc.Repositories[0].Account != "work" || len(doc.Stacks) != 1 {
		t.Fatalf("unexpected export:\n%s", exported["toml"])
	}
}
