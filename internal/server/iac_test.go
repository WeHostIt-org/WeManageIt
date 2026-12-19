package server

import (
	"bytes"
	"context"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"net/http"
	"net/http/cgi"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"wemanageit/internal/modules/iac/iactest"
	"wemanageit/internal/platform"
)

// TestInfrastructureCode covers phase IC1 (docs/IAC.md) against a fake
// Docker engine and a fake provider, end to end through Core: a plan runs
// in a hardened container with the source checked and secrets kept out of
// its configuration, output, diff and errors; Credentials follow the rights
// of who starts a plan and never reach an untrusted merge request; webhooks
// are authenticated; runs of a project run one at a time; hidden projects
// look missing; and Reap ends runs a restart interrupted and removes their
// containers. Nothing here reaches a real engine, registry or cloud.
func TestInfrastructureCode(t *testing.T) {
	gitBin, err := exec.LookPath("git")
	if err != nil {
		t.Skip("git executable required")
	}
	const secret, cloudKey = "db-Pa55word-example-7731", "aws-secret-example-0042"

	// A repository with a configuration, its lock file, and a CLI
	// configuration that must never reach the runner.
	root := t.TempDir()
	source, bare := filepath.Join(root, "source"), filepath.Join(root, "infra.git")
	os.MkdirAll(filepath.Join(source, "network"), 0o700)
	gitCmd := func(args ...string) string {
		t.Helper()
		cmd := exec.Command(gitBin, args...)
		cmd.Dir = source
		cmd.Env = append(os.Environ(), "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL="+filepath.Join(root, "empty"))
		b, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v %s", args, err, b)
		}
		return strings.TrimSpace(string(b))
	}
	handler := &cgi.Handler{Path: gitBin, Args: []string{"http-backend"}, Dir: root, Env: []string{"GIT_PROJECT_ROOT=" + root, "GIT_HTTP_EXPORT_ALL=1", "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=" + filepath.Join(root, "empty")}}
	gitServer := httptest.NewTLSServer(handler)
	defer gitServer.Close()
	gitCmd("init", "-b", "main")
	gitCmd("config", "user.name", "Test")
	gitCmd("config", "user.email", "test@example.com")
	os.WriteFile(filepath.Join(source, "network", "main.tf"), []byte("variable \"db_password\" {}\nresource \"fake_database\" \"main\" {}\n"), 0o600)
	os.WriteFile(filepath.Join(source, "network", ".terraform.lock.hcl"), []byte("# lock\n"), 0o600)
	os.WriteFile(filepath.Join(source, "network", ".terraformrc"), []byte("provider_installation { filesystem_mirror { path = \"/\" } }\n"), 0o600)
	gitCmd("add", ".")
	gitCmd("commit", "-m", "network")
	gitCmd("clone", "--bare", source, bare)
	head := gitCmd("rev-parse", "HEAD")
	// A merge request's commit, on a branch of its own.
	gitCmd("checkout", "-b", "feature")
	os.WriteFile(filepath.Join(source, "network", "extra.tf"), []byte("resource \"fake_database\" \"extra\" {}\n"), 0o600)
	gitCmd("add", ".")
	gitCmd("commit", "-m", "feature")
	feature := gitCmd("rev-parse", "HEAD")
	gitCmd("push", bare, "feature")
	gitCmd("checkout", "main")

	engine := iactest.NewTLS()
	defer engine.Close()
	f := newIacFixture(t)
	f.app.Jobs.PollInterval = 50 * time.Millisecond
	if _, err := f.app.Jobs.DB.Exec(f.ctx, `UPDATE settings SET value=jsonb_set(value,'{concurrency}','4') WHERE key='jobs'`); err != nil {
		t.Fatal(err)
	}
	workerCtx, stopWorker := context.WithCancel(context.Background())
	workerDone := make(chan error, 1)
	go func() { workerDone <- f.app.Jobs.Run(workerCtx) }()
	defer func() { stopWorker(); <-workerDone }()
	id := func(b []byte) string {
		var v struct{ ID string }
		f.decode(b, &v)
		return v.ID
	}

	// The runner: a Docker Server over TLS (the fake engine).
	cert := engine.Server.TLS.Certificates[0]
	der, _ := x509.MarshalPKCS8PrivateKey(cert.PrivateKey)
	ca := string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: cert.Certificate[0]}))
	runner := id(f.call(f.admin, "POST", "/api/environments", map[string]any{"name": "runner", "endpoint": engine.Server.URL, "tags": []string{},
		"tls": map[string]string{"ca": ca, "certificate": ca, "key": string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}))}}, 200))
	gitCA := string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: gitServer.Certificate().Raw}))
	account := id(f.call(f.admin, "POST", "/api/git/accounts", map[string]any{"name": "fixture", "address": gitServer.URL, "username": "reader", "token": "x", "ca": gitCA}, 200))
	repo := id(f.call(f.admin, "POST", "/api/git/repositories", map[string]any{"name": "infra", "url": gitServer.URL + "/infra.git", "provider": "gitlab", "accountId": account, "branch": "main"}, 200))

	// Images must be pinned by digest.
	f.call(f.admin, "POST", "/api/iac/runner-images", map[string]any{"name": "Latest", "tool": "tofu", "image": "ghcr.io/opentofu/opentofu:latest"}, 400)
	image := id(f.call(f.admin, "POST", "/api/iac/runner-images", map[string]any{"name": "OpenTofu", "tool": "tofu", "version": "1.9.0", "image": "ghcr.io/opentofu/opentofu:1.9.0@sha256:" + strings.Repeat("a", 64)}, 201))

	// A Credential of Runner Environment Variables; reserved names refused.
	ws := id(f.call(f.admin, "POST", "/api/workspaces", map[string]any{"name": "Infra"}, 200))
	f.call(f.admin, "POST", "/api/connection-resources", map[string]any{"workspaceId": ws, "name": "Bad", "type": "iac_env", "value": map[string]any{"variables": "TF_CLI_ARGS=-target=x"}}, 400)
	cred := id(f.call(f.admin, "POST", "/api/connection-resources", map[string]any{"workspaceId": ws, "name": "Cloud", "type": "iac_env", "value": map[string]any{"variables": "AWS_SECRET_ACCESS_KEY=" + cloudKey}}, 200))

	var project struct {
		ID      string
		Version int
	}
	f.decode(f.call(f.admin, "POST", "/api/iac/projects", map[string]any{"name": "network", "repositoryId": repo, "branch": "main", "path": "network", "imageId": image,
		"workspaceId": ws, "pushPlans": true, "mergeRequestPlans": true}, 201), &project)
	// Core's own Docker socket is never a runner.
	f.call(f.admin, "POST", "/api/iac/projects/"+project.ID+"/environments", map[string]any{"name": "local", "runnerKind": "server", "runnerId": f.env}, 400)
	env := id(f.call(f.admin, "POST", "/api/iac/projects/"+project.ID+"/environments", map[string]any{"name": "staging", "runnerKind": "server", "runnerId": runner, "credentialId": cred, "network": "none"}, 201))
	// Networks: only those an administrator allowed for plans on the
	// Server, never a stack's.
	f.call(f.admin, "POST", "/api/iac/projects/"+project.ID+"/environments", map[string]any{"name": "closed", "runnerKind": "server", "runnerId": runner, "network": "iac-closed"}, 400)
	f.call(f.admin, "POST", "/api/iac/networks", map[string]any{"environmentId": runner, "name": "stack-net"}, 400)
	f.call(f.admin, "POST", "/api/iac/networks", map[string]any{"environmentId": runner, "name": "iac-closed"}, 201)
	f.call(f.admin, "POST", "/api/iac/projects/"+project.ID+"/variables", map[string]any{"name": "TF_CLI_ARGS", "kind": "env", "source": "value", "value": "-target=x"}, 400)
	f.call(f.admin, "POST", "/api/iac/projects/"+project.ID+"/variables", map[string]any{"name": "db_password", "kind": "terraform", "source": "value", "sensitive": true, "value": secret}, 201)
	f.call(f.admin, "POST", "/api/iac/projects/"+project.ID+"/variables", map[string]any{"name": "region", "kind": "terraform", "source": "value", "value": "eu-west-1"}, 201)
	if b := f.call(f.admin, "GET", "/api/iac/projects/"+project.ID, nil, 200); bytes.Contains(b, []byte(secret)) {
		t.Fatal("a sensitive variable was returned")
	}

	type runView struct {
		ID, State, Output, Error, JobID string
		ApprovedBy, ApprovedFrom        string
		Untrusted, CredentialsGiven     bool
		PlanFile                        bool
		Summary                         struct{ Add, Change, Destroy int }
	}
	wait := func(run string) (runView, []byte) {
		t.Helper()
		for deadline := time.Now().Add(90 * time.Second); time.Now().Before(deadline); time.Sleep(100 * time.Millisecond) {
			b := f.call(f.admin, "GET", "/api/iac/runs/"+run, nil, 200)
			var r runView
			f.decode(b, &r)
			if r.State != "queued" && r.State != "running" {
				return r, b
			}
		}
		t.Fatal("the run did not finish")
		return runView{}, nil
	}
	plan := func(c *http.Client, want int) string {
		t.Helper()
		return id(f.call(c, "POST", "/api/iac/environments/"+env+"/plan", map[string]string{}, want))
	}

	// A plan: hardened container, secrets only in the environment file.
	r, raw := wait(plan(f.admin, 202))
	if r.State != "planned" || !r.CredentialsGiven || r.Untrusted || r.Summary.Add != 2 || r.Summary.Destroy != 1 || !r.PlanFile {
		t.Fatalf("run %+v", r)
	}
	for _, s := range []string{secret, cloudKey} {
		if bytes.Contains(raw, []byte(s)) {
			t.Fatalf("the run shows a secret: %s", raw)
		}
	}
	if !strings.Contains(r.Output, "provider debug") {
		t.Fatalf("output %q", r.Output)
	}
	c := engine.Containers()[0]
	if !c.Removed || strings.Contains(string(c.Raw), secret) || strings.Contains(string(c.Raw), cloudKey) {
		t.Fatalf("container removed %v config %s", c.Removed, c.Raw)
	}
	vars := iactest.Env(c.Copied)
	if vars["TF_VAR_db_password"] != secret || vars["AWS_SECRET_ACCESS_KEY"] != cloudKey || vars["TF_VAR_region"] != "eu-west-1" {
		t.Fatalf("the run's variables %v", vars)
	}
	if _, ok := c.Copied["work/network/.terraformrc"]; ok {
		t.Fatal("the repository's CLI configuration reached the runner")
	}
	if _, ok := c.Copied["work/network/main.tf"]; !ok {
		t.Fatalf("the source is missing: %v", c.Copied)
	}
	var sealed string
	if err := f.app.Jobs.DB.QueryRow(f.ctx, `SELECT r.diff || p.plan FROM iac_runs r JOIN iac_plan_files p ON p.run_id=r.id WHERE r.id=$1`, r.ID).Scan(&sealed); err != nil || strings.Contains(sealed, secret) || strings.Contains(sealed, "PLANFILE") {
		t.Fatalf("stored plan not sealed: %v", err)
	}
	if b := f.call(f.admin, "GET", "/api/iac/runs/"+r.ID+"/plan-file", nil, 200); string(b) != "PLANFILE:"+secret {
		t.Fatalf("plan file %q", b)
	}

	// Rights: a person with Read sees runs but no plan file and starts no plan.
	f.call(f.operator, "GET", "/api/iac/projects", nil, 403)
	role := id(f.call(f.admin, "POST", "/api/iam/roles", map[string]any{"name": "IaC readers", "rights": []string{"iac.read"}}, 200))
	f.call(f.admin, "POST", "/api/iam/roles/"+role+"/assignments", map[string]any{"principal": "user:" + f.ids["inc-operator"]}, 200)
	f.call(f.operator, "GET", "/api/iac/runs/"+r.ID, nil, 200)
	f.call(f.operator, "GET", "/api/iac/runs/"+r.ID+"/plan-file", nil, 403)
	plan(f.operator, 403)
	// Planning needs execute rights on the runner's Server as well.
	planner := id(f.call(f.admin, "POST", "/api/iam/roles", map[string]any{"name": "IaC planners", "rights": []string{"iac.read", "iac.plan"}}, 200))
	f.call(f.admin, "POST", "/api/iam/roles/"+planner+"/assignments", map[string]any{"principal": "user:" + f.ids["inc-viewer"]}, 200)
	plan(f.viewer, 403)
	// A manual plan of a commit off the project's branch is untrusted.
	if off, _ := wait(id(f.call(f.admin, "POST", "/api/iac/environments/"+env+"/plan", map[string]string{"commit": feature}, 202))); !off.Untrusted || off.CredentialsGiven {
		t.Fatalf("off-branch plan %+v", off)
	}
	// A project with an access list the person is not on looks missing.
	var adminID string
	f.app.Jobs.DB.QueryRow(f.ctx, `SELECT id::text FROM users WHERE username='inc-admin'`).Scan(&adminID)
	f.call(f.admin, "PUT", "/api/iac/projects/"+project.ID, map[string]any{"name": "network", "repositoryId": repo, "branch": "main", "path": "network", "imageId": image,
		"workspaceId": ws, "pushPlans": true, "mergeRequestPlans": true, "access": []string{"user:" + adminID}, "version": project.Version}, 200)
	f.call(f.operator, "GET", "/api/iac/projects/"+project.ID, nil, 404)
	f.call(f.operator, "GET", "/api/iac/runs/"+r.ID, nil, 404)
	var list []any
	f.decode(f.call(f.operator, "GET", "/api/iac/projects", nil, 200), &list)
	if len(list) != 0 {
		t.Fatalf("a hidden project was listed: %v", list)
	}

	// Runs of one project run one at a time.
	engine.Tool = func(files map[string][]byte) iactest.Outcome {
		o := iactest.FakeProvider(files)
		o.Delay = 400 * time.Millisecond
		return o
	}
	first, second := plan(f.admin, 202), plan(f.admin, 202)
	wait(first)
	wait(second)
	if engine.Most() != 1 {
		t.Fatalf("%d runs of one project ran at once", engine.Most())
	}
	engine.Tool = iactest.FakeProvider

	// Webhooks: unauthenticated deliveries are refused; a merge request
	// from an author who is not trusted runs without Credentials or
	// sensitive variables.
	var hook struct{ Secret, Path string }
	f.decode(f.call(f.admin, "POST", "/api/iac/projects/"+project.ID+"/webhook", map[string]any{}, 200), &hook)
	deliveries := 0
	deliver := func(event, token string, body any, want int) []byte {
		t.Helper()
		b, _ := json.Marshal(body)
		req, _ := http.NewRequestWithContext(f.ctx, "POST", f.srv.URL+hook.Path, bytes.NewReader(b))
		req.Header.Set("X-Gitlab-Event", event)
		req.Header.Set("X-Gitlab-Token", token)
		deliveries++
		req.Header.Set("X-Gitlab-Event-UUID", fmt.Sprintf("delivery-%d", deliveries))
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		var out bytes.Buffer
		out.ReadFrom(res.Body)
		if res.StatusCode != want {
			t.Fatalf("hook %s: %d %s", event, res.StatusCode, out.String())
		}
		return out.Bytes()
	}
	push := map[string]any{"ref": "refs/heads/main", "after": head}
	deliver("Push Hook", "wrong", push, 401)
	var queued struct{ RunIDs []string }
	json.Unmarshal(deliver("Push Hook", hook.Secret, push, 202), &queued)
	if len(queued.RunIDs) != 1 {
		t.Fatalf("push queued %v", queued)
	}
	wait(queued.RunIDs[0])
	// A repeated delivery is ignored.
	deliveries--
	if b := deliver("Push Hook", hook.Secret, push, 202); !bytes.Contains(b, []byte("already received")) {
		t.Fatalf("a repeated delivery was acted on: %s", b)
	}
	// A push plan's commit must be the branch's head at the Git host.
	if b := deliver("Push Hook", hook.Secret, map[string]any{"ref": "refs/heads/main", "after": feature}, 202); !bytes.Contains(b, []byte("not the branch's head")) {
		t.Fatalf("a push of a commit that is not the head was planned: %s", b)
	}
	// Nothing in a delivery decides trust: every merge request plan is
	// untrusted, whoever the payload names, until a person approves it.
	mr := map[string]any{"user": map[string]any{"username": "inc-admin"}, "object_attributes": map[string]any{"iid": 7, "action": "open", "state": "opened",
		"source_project_id": 1, "target_project_id": 1, "source_branch": "feature", "target_branch": "main", "last_commit": map[string]any{"id": feature}}}
	json.Unmarshal(deliver("Merge Request Hook", hook.Secret, mr, 202), &queued)
	before := len(engine.Containers())
	u, _ := wait(queued.RunIDs[0])
	if !u.Untrusted || u.CredentialsGiven || u.State != "planned" {
		t.Fatalf("untrusted run %+v", u)
	}
	vars = iactest.Env(engine.Containers()[before].Copied)
	if _, ok := vars["AWS_SECRET_ACCESS_KEY"]; ok || vars["TF_VAR_db_password"] != "" || vars["TF_VAR_region"] != "eu-west-1" {
		t.Fatalf("an untrusted plan got %v", vars)
	}
	// Review shows the IaC files the commit changes; approving that exact
	// commit plans it with Credentials, as the approver.
	var review struct {
		Commit     string
		Approvable bool
		Diff       string
		Files      []struct{ Path string }
	}
	f.decode(f.call(f.admin, "GET", "/api/iac/runs/"+u.ID+"/review", nil, 200), &review)
	if !review.Approvable || review.Commit != feature || !strings.Contains(review.Diff, "extra") || len(review.Files) != 1 {
		t.Fatalf("review %+v", review)
	}
	f.call(f.operator, "POST", "/api/iac/runs/"+u.ID+"/approve", map[string]string{"commit": feature}, 403)
	f.call(f.admin, "POST", "/api/iac/runs/"+u.ID+"/approve", map[string]string{"commit": head}, 409)
	approved, _ := wait(id(f.call(f.admin, "POST", "/api/iac/runs/"+u.ID+"/approve", map[string]string{"commit": feature}, 202)))
	if approved.Untrusted || !approved.CredentialsGiven || approved.ApprovedBy != "inc-admin" || approved.ApprovedFrom != u.ID || approved.State != "planned" {
		t.Fatalf("approved run %+v", approved)
	}
	// A change to what the project runs pauses the webhook until someone
	// confirms it again.
	var current struct{ Version int }
	f.decode(f.call(f.admin, "GET", "/api/iac/projects/"+project.ID, nil, 200), &current)
	f.call(f.admin, "PUT", "/api/iac/projects/"+project.ID, map[string]any{"name": "network", "repositoryId": repo, "branch": "main", "path": "network", "imageId": image,
		"workspaceId": ws, "pushPlans": true, "mergeRequestPlans": true, "forkPlans": true, "access": []string{"user:" + adminID}, "version": current.Version}, 200)
	deliver("Push Hook", hook.Secret, push, 403)
	f.call(f.admin, "POST", "/api/iac/projects/"+project.ID+"/webhook/confirm", nil, 200)
	json.Unmarshal(deliver("Push Hook", hook.Secret, push, 202), &queued)
	wait(queued.RunIDs[0])
	// Stage 8: an archived tenant's project takes no pushes; the answer is
	// the one for a webhook that does not exist.
	if _, err := f.app.Jobs.DB.Exec(f.ctx, `INSERT INTO tenants(id,slug,name,status) VALUES(91,'iac-archived','Archived','archived') ON CONFLICT DO NOTHING`); err != nil {
		t.Fatal(err)
	}
	if _, err := f.app.Jobs.DB.Exec(f.ctx, `UPDATE iac_projects SET tenant_id=91 WHERE id=$1`, project.ID); err != nil {
		t.Fatal(err)
	}
	if b := deliver("Push Hook", hook.Secret, push, 404); !bytes.Contains(b, []byte("Webhook unavailable")) {
		t.Fatalf("an archived tenant's webhook: %s", b)
	}
	if _, err := f.app.Jobs.DB.Exec(f.ctx, `UPDATE iac_projects SET tenant_id=1 WHERE id=$1`, project.ID); err != nil {
		t.Fatal(err)
	}

	// Reap: a run a restart interrupted ends failed and its container goes.
	leftover := id(must(engine.Client().Call(f.ctx, "POST", "/containers/create?name=left", map[string]any{})))
	// A tenant's container claiming to be a run's is never removed.
	tenantOwned := id(must(engine.Client().Call(f.ctx, "POST", "/containers/create?name=shop-web", map[string]any{"Labels": map[string]string{"wemanageit.iac-run": "anything", "io.wemanageit.tenant": "7"}})))
	if _, err := f.app.Jobs.DB.Exec(f.ctx, `UPDATE iac_runs SET state='running', cleaned=false, container=$2, finished_at=NULL WHERE id=$1`, r.ID, leftover); err != nil {
		t.Fatal(err)
	}
	if _, err := f.app.Jobs.DB.Exec(f.ctx, `UPDATE jobs SET interrupted=true WHERE id::text=$1`, r.JobID); err != nil {
		t.Fatal(err)
	}
	f.app.IaC.Reap(f.ctx)
	reaped, _ := wait(r.ID)
	if reaped.State != "failed" || !strings.Contains(reaped.Error, "Interrupted") {
		t.Fatalf("reaped run %+v", reaped)
	}
	for _, c := range engine.Containers() {
		if c.ID == tenantOwned {
			if c.Removed {
				t.Fatal("a tenant's container was removed as a run's")
			}
		} else if !c.Removed {
			t.Fatalf("container %s was left behind", c.Name)
		}
	}
}

func must(b []byte, err error) []byte {
	if err != nil {
		panic(err)
	}
	return b
}

// newIacFixture is newIncidentFixture with more time: a plan run fetches
// Git and drives a container, and the machine running the tests may be
// busy migrating a fresh schema.
func newIacFixture(t *testing.T) *incidentFixture {
	raw := os.Getenv("TEST_DATABASE_URL")
	if raw == "" {
		t.Skip("TEST_DATABASE_URL required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
	t.Cleanup(cancel)
	root, err := platform.OpenDatabase(ctx, raw)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(root.Close)
	schema := "iac_test_" + strings.ReplaceAll(platform.ID(), "-", "")
	if _, err = root.Exec(ctx, "CREATE SCHEMA "+schema); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { root.Exec(context.Background(), "DROP SCHEMA "+schema+" CASCADE") })
	u, _ := url.Parse(raw)
	q := u.Query()
	q.Set("search_path", schema)
	u.RawQuery = q.Encode()
	db, err := platform.OpenDatabase(ctx, u.String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(db.Close)
	vault, _ := platform.NewVault(bytes.Repeat([]byte{9}, 32))
	app, err := NewWithOptions(db, vault, "setup", t.TempDir(), false, Options{HighAvailability: true})
	if err != nil {
		t.Fatal(err)
	}
	leaderCtx, stopLeader := context.WithCancel(context.Background())
	t.Cleanup(stopLeader)
	if err := app.StartLeader(leaderCtx); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(app.Close)
	srv := httptest.NewServer(app)
	t.Cleanup(srv.Close)
	client := func() *http.Client { jar, _ := cookiejar.New(nil); return &http.Client{Jar: jar} }
	f := &incidentFixture{t: t, ctx: ctx, app: app, srv: srv, admin: client(), operator: client(), viewer: client(), ids: map[string]string{}}
	f.call(f.admin, "POST", "/api/auth/setup", map[string]string{"username": "inc-admin", "password": "inc-admin-password", "setupToken": "setup"}, 200)
	for name, c := range map[string]*http.Client{"inc-operator": f.operator, "inc-viewer": f.viewer} {
		var user struct{ ID string }
		f.decode(f.call(f.admin, "POST", "/api/users", map[string]string{"username": name, "password": name + "-password", "role": strings.TrimPrefix(name, "inc-")}, 201), &user)
		f.ids[name] = user.ID
		f.call(c, "POST", "/api/auth/login", map[string]string{"username": name, "password": name + "-password"}, 200)
	}
	var env struct{ ID string }
	f.decode(f.call(f.admin, "POST", "/api/environments", map[string]any{"name": "local", "endpoint": "unix:///var/run/docker.sock", "tags": []string{}}, 200), &env)
	f.env = env.ID
	return f
}
