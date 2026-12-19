package server

import (
	"bytes"
	"context"
	"encoding/json"
	"encoding/pem"
	"io"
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

	"wemanageit/internal/platform"
)

// TestGitOpsAutomation drives polling, reconciliation, change windows and
// Git-only locks against a real Git server over HTTPS and the full server.
func TestGitOpsAutomation(t *testing.T) {
	raw := os.Getenv("TEST_DATABASE_URL")
	if raw == "" {
		t.Skip("TEST_DATABASE_URL required")
	}
	gitBin, err := exec.LookPath("git")
	if err != nil {
		t.Skip("git executable required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()

	// A real repository served by git http-backend behind Basic authentication.
	root := t.TempDir()
	source, bare := filepath.Join(root, "source"), filepath.Join(root, "project.git")
	os.Mkdir(source, 0700)
	git := func(args ...string) string {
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
	gitServer := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if u, p, ok := r.BasicAuth(); !ok || u != "reader" || p != "private-token" {
			w.Header().Set("WWW-Authenticate", `Basic realm="git"`)
			w.WriteHeader(401)
			return
		}
		handler.ServeHTTP(w, r)
	}))
	defer gitServer.Close()
	repoURL := gitServer.URL + "/project.git"
	commit := func(files map[string]string, message string) string {
		t.Helper()
		for name, content := range files {
			os.MkdirAll(filepath.Dir(filepath.Join(source, name)), 0700)
			os.WriteFile(filepath.Join(source, name), []byte(content), 0600)
		}
		git("add", ".")
		git("commit", "-m", message)
		git("push", "--force", bare, "main")
		return git("rev-parse", "HEAD")
	}
	git("init", "-b", "main")
	git("config", "user.name", "Test")
	git("config", "user.email", "test@example.invalid")
	managed := "[[repository]]\nname = \"managed\"\nurl = \"" + repoURL + "\"\nprovider = \"generic\"\naccount = \"fixture\"\nbranch = \"main\"\n"
	os.WriteFile(filepath.Join(source, "compose.yaml"), []byte("services:\n  web:\n    image: nginx:alpine\n"), 0600)
	os.MkdirAll(filepath.Join(source, "resources"), 0700)
	os.WriteFile(filepath.Join(source, "resources", "infra.toml"), []byte(managed), 0600)
	git("add", ".")
	git("commit", "-m", "initial")
	git("clone", "--bare", source, bare)
	first := git("rev-parse", "HEAD")

	root2, err := platform.OpenDatabase(ctx, raw)
	if err != nil {
		t.Fatal(err)
	}
	defer root2.Close()
	schema := "automation_test_" + strings.ReplaceAll(platform.ID(), "-", "")
	if _, err = root2.Exec(ctx, "CREATE SCHEMA "+schema); err != nil {
		t.Fatal(err)
	}
	defer root2.Exec(context.Background(), "DROP SCHEMA "+schema+" CASCADE")
	u, _ := url.Parse(raw)
	q := u.Query()
	q.Set("search_path", schema)
	u.RawQuery = q.Encode()
	db, err := platform.OpenDatabase(ctx, u.String())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	vault, _ := platform.NewVault(bytes.Repeat([]byte{3}, 32))
	app, err := NewWithOptions(db, vault, "setup", t.TempDir(), false, Options{StartLeaderLater: true})
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	clock := time.Date(2026, 10, 5, 12, 0, 0, 0, time.UTC) // a Monday
	app.Automation.Now = func() time.Time { return clock }
	// The test ticks by hand: a background tick holding the automation
	// lock would make the test's tick skip its evaluation.
	app.Automation.Manual = true
	srv := httptest.NewServer(app)
	defer srv.Close()
	app.Jobs.PollInterval = 50 * time.Millisecond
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
	id := func(b []byte) string {
		var v struct{ ID string }
		json.Unmarshal(b, &v)
		return v.ID
	}
	call("POST", "/api/auth/setup", map[string]string{"username": "gitops-admin", "password": "gitops-long-password", "setupToken": "setup"}, 200)
	env := id(call("POST", "/api/environments", map[string]any{"name": "local", "endpoint": "unix:///var/run/docker.sock", "tags": []string{}}, 200))
	ca := string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: gitServer.Certificate().Raw}))
	account := id(call("POST", "/api/git/accounts", map[string]any{"name": "fixture", "address": gitServer.URL, "username": "reader", "token": "private-token", "ca": ca}, 200))
	repo := id(call("POST", "/api/git/repositories", map[string]any{"name": "source", "url": repoURL, "provider": "generic", "accountId": account, "branch": "main", "composePath": "compose.yaml", "environmentId": env, "project": "web"}, 200))
	sync := id(call("POST", "/api/gitops/syncs", map[string]any{"name": "infra", "repositoryId": repo, "path": "resources"}, 200))

	type automation struct {
		Status, Message, HeadCommit, LastJobID, LastJobState string
		Version                                              int
		Pending, InWindow                                    bool
	}
	read := func(kind, target string) automation {
		t.Helper()
		var list []struct {
			automation
			TargetKind, TargetID string
		}
		json.Unmarshal(call("GET", "/api/gitops/automations", nil, 200), &list)
		for _, a := range list {
			if a.TargetKind == kind && a.TargetID == target {
				return a.automation
			}
		}
		t.Fatalf("no automation for %s %s", kind, target)
		return automation{}
	}
	wait := func(jobID string) map[string]any {
		t.Helper()
		for deadline := time.Now().Add(60 * time.Second); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
			var j map[string]any
			json.Unmarshal(call("GET", "/api/jobs/"+jobID, nil, 200), &j)
			if j["state"] != "pending" && j["state"] != "running" {
				return j
			}
		}
		t.Fatalf("job %s did not finish", jobID)
		return nil
	}
	tick := func(advance time.Duration) {
		clock = clock.Add(advance)
		app.Automation.Tick(ctx)
	}

	// Validation.
	call("PUT", "/api/gitops/automations/repository/"+repo, map[string]any{"enabled": true, "autoApply": true}, 400)
	call("PUT", "/api/gitops/automations/repository/"+repo, map[string]any{"enabled": true, "pollMinutes": 2000}, 400)
	call("PUT", "/api/gitops/automations/repository/"+repo, map[string]any{"enabled": true, "timezone": "Nope/Zone"}, 400)
	call("PUT", "/api/gitops/automations/widget/"+repo, map[string]any{"enabled": true}, 404)
	call("PUT", "/api/gitops/automations/sync/"+repo, map[string]any{"enabled": true}, 404)

	// Polling a deployable repository: a new head queues its deploy.
	call("PUT", "/api/gitops/automations/repository/"+repo, map[string]any{"enabled": true, "pollMinutes": 5, "gitOnly": true}, 200)
	call("PUT", "/api/gitops/automations/repository/"+repo, map[string]any{"enabled": true, "version": 0}, 409)
	tick(0)
	a := read("repository", repo)
	if a.Status != "queued" || a.Message != "New commit "+first[:12] || a.HeadCommit != first || a.LastJobID == "" {
		t.Fatalf("first poll: %+v", a)
	}
	job := wait(a.LastJobID)
	if job["kind"] != "git.deploy" || !strings.Contains(job["label"].(string), "automatic") || !strings.Contains(job["output"].(string), "Resolved commit "+first) {
		t.Fatalf("deploy job: %v", job)
	}
	tick(time.Minute) // not due yet
	if read("repository", repo).LastJobID != a.LastJobID {
		t.Fatal("polled before the interval")
	}
	tick(5 * time.Minute) // no new commit; the failed Docker deploy is not retried by polling
	if a = read("repository", repo); a.Status != "current" || !strings.Contains(a.Message, "Up to date with "+first[:12]) {
		t.Fatalf("unchanged head: %+v", a)
	}

	// Git-only: the deployed Compose project cannot be saved by hand.
	if msg := string(call("POST", "/api/stacks", map[string]any{"environmentId": env, "name": "web", "definition": "services: {}\n"}, 409)); !strings.Contains(msg, "deployed from Git repository source") {
		t.Fatal(msg)
	}
	call("POST", "/api/stacks", map[string]any{"environmentId": env, "name": "other", "definition": "services: {}\n"}, 200)

	// Change windows: a new commit outside the window waits, then runs inside it.
	a = read("repository", repo)
	call("PUT", "/api/gitops/automations/repository/"+repo, map[string]any{"enabled": true, "pollMinutes": 5, "gitOnly": true, "version": a.Version, "timezone": "Europe/London", "windows": []map[string]any{{"days": []string{"mon"}, "start": "20:00", "end": "22:00"}}}, 200)
	second := commit(map[string]string{"compose.yaml": "services:\n  web:\n    image: nginx:1.27\n"}, "second")
	tick(5 * time.Minute)
	if a = read("repository", repo); a.Status != "waiting" || !a.Pending || a.InWindow || !strings.Contains(a.Message, "New commit "+second[:12]+" is waiting") {
		t.Fatalf("outside window: %+v", a)
	}
	queued := a.LastJobID
	clock = time.Date(2026, 10, 5, 19, 30, 0, 0, time.UTC) // 20:30 in London
	tick(0)
	if a = read("repository", repo); a.Status != "queued" || a.Pending || a.LastJobID == queued || !a.InWindow {
		t.Fatalf("inside window: %+v", a)
	}
	if j := wait(a.LastJobID); !strings.Contains(j["output"].(string), "Resolved commit "+second) {
		t.Fatalf("windowed deploy: %v", j["output"])
	}
	// Manual runs ignore windows.
	clock = time.Date(2026, 10, 6, 9, 0, 0, 0, time.UTC)
	wait(id(call("POST", "/api/gitops/automations/repository/"+repo+"/run", nil, 202)))

	// Webhook deploys are held outside the window; fetch-only triggers are not.
	if reason, err := app.Automation.Defer(ctx, "git.deploy", repo, ""); err != nil || !strings.Contains(reason, "Outside the change window") {
		t.Fatalf("deploy deferral: %q %v", reason, err)
	}
	if reason, _ := app.Automation.Defer(ctx, "git.sync", repo, ""); reason != "" {
		t.Fatalf("sync deferred: %q", reason)
	}
	if a = read("repository", repo); !a.Pending || a.Status != "waiting" {
		t.Fatalf("deferred push: %+v", a)
	}

	// Resource Sync with automatic apply: reconcile creates the managed repository.
	call("PUT", "/api/gitops/automations/sync/"+sync, map[string]any{"enabled": true, "pollMinutes": 5, "autoApply": true, "gitOnly": true}, 200)
	tick(0)
	a = read("sync", sync)
	if job = wait(a.LastJobID); job["kind"] != "gitops.reconcile" || job["state"] != "succeeded" || !strings.Contains(job["output"].(string), "Resource sync applied: 1 change(s)") {
		t.Fatalf("reconcile: %v", job)
	}
	var repos []struct{ ID, Name, Branch string }
	json.Unmarshal(call("GET", "/api/git/repositories", nil, 200), &repos)
	managedID := ""
	for _, r := range repos {
		if r.Name == "managed" {
			managedID = r.ID
		}
	}
	if managedID == "" {
		t.Fatal("managed repository not created")
	}
	edit := map[string]any{"name": "managed", "url": repoURL, "provider": "generic", "accountId": account, "branch": "drifted", "version": 1}
	if msg := string(call("PUT", "/api/git/repositories/"+managedID, edit, 409)); !strings.Contains(msg, "Resource Sync infra and is Git-only") {
		t.Fatal(msg)
	}
	call("DELETE", "/api/git/repositories/"+managedID, nil, 409)
	tick(5 * time.Minute)
	if a = read("sync", sync); a.Status != "current" {
		t.Fatalf("applied sync: %+v", a)
	}

	// Reconciliation corrects drift even when Git has not changed.
	call("PUT", "/api/gitops/automations/sync/"+sync, map[string]any{"enabled": true, "reconcileMinutes": 30, "autoApply": true, "gitOnly": false, "version": a.Version}, 200)
	call("PUT", "/api/git/repositories/"+managedID, edit, 200)
	tick(31 * time.Minute)
	a = read("sync", sync)
	if job = wait(a.LastJobID); a.Message != "Scheduled reconciliation" || job["state"] != "succeeded" || !strings.Contains(job["output"].(string), "update") {
		t.Fatalf("drift reconcile: %+v %v", a, job["output"])
	}
	json.Unmarshal(call("GET", "/api/git/repositories", nil, 200), &repos)
	for _, r := range repos {
		if r.Name == "managed" && r.Branch != "main" {
			t.Fatalf("drift not corrected: %s", r.Branch)
		}
	}
	tick(31 * time.Minute)
	if job = wait(read("sync", sync).LastJobID); !strings.Contains(job["output"].(string), "Nothing was changed") {
		t.Fatalf("no-op reconcile: %v", job["output"])
	}

	// Without automatic apply, a new commit only refreshes the plan for review.
	a = read("sync", sync)
	call("PUT", "/api/gitops/automations/sync/"+sync, map[string]any{"enabled": true, "pollMinutes": 5, "version": a.Version}, 200)
	commit(map[string]string{"resources/infra.toml": managed + "webhook = false\n"}, "third")
	tick(6 * time.Minute)
	if job = wait(read("sync", sync).LastJobID); job["kind"] != "gitops.plan" {
		t.Fatalf("plan-only: %v", job)
	}

	// Deleting automation releases the Git-only lock.
	a = read("repository", repo)
	call("DELETE", "/api/gitops/automations/repository/"+repo, map[string]int{"version": a.Version}, 200)
	call("POST", "/api/stacks", map[string]any{"environmentId": env, "name": "web", "definition": "services: {}\n"}, 200)
	var audits int
	db.QueryRow(ctx, `SELECT count(*) FROM audit WHERE action LIKE 'gitops.automation.%'`).Scan(&audits)
	if audits < 7 {
		t.Fatalf("automation audits: %d", audits)
	}
}
