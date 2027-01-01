package server

import (
	"bytes"
	"context"
	"encoding/json"
	"encoding/pem"
	"fmt"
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

	"wemanageit/internal/agent"
	"wemanageit/internal/platform"
)

// TestCheckouts runs repository checkouts end to end: a private repository
// served over HTTPS, the full server over TLS and a real enrolled agent with
// checkouts enabled. It covers clone and pull with their scripts, files
// removed upstream, kept build outputs, saved and ad-hoc commands, a Procedure
// step, removal, validation and access.
func TestCheckouts(t *testing.T) {
	raw := os.Getenv("TEST_DATABASE_URL")
	if raw == "" {
		t.Skip("TEST_DATABASE_URL required")
	}
	gitBin, err := exec.LookPath("git")
	if err != nil {
		t.Skip("git executable required")
	}
	if _, err = exec.LookPath("sh"); err != nil {
		t.Skip("sh required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()

	// A private repository served by git http-backend.
	root := t.TempDir()
	source, bare := filepath.Join(root, "source"), filepath.Join(root, "tools.git")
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
	git("init", "-b", "main")
	git("config", "user.name", "Test")
	git("config", "user.email", "test@example.invalid")
	os.MkdirAll(filepath.Join(source, "scripts"), 0700)
	os.WriteFile(filepath.Join(source, "scripts", "build.sh"), []byte("echo \"building $1 with $TOKEN\"\nmkdir -p out && echo binary > out/app\n"), 0700)
	os.WriteFile(filepath.Join(source, "old.txt"), []byte("old"), 0600)
	git("add", ".")
	git("commit", "-m", "initial")
	git("clone", "--bare", source, bare)
	first := git("rev-parse", "HEAD")

	// The full server over TLS, so a real agent can enroll and poll.
	rootDB, err := platform.OpenDatabase(ctx, raw)
	if err != nil {
		t.Fatal(err)
	}
	defer rootDB.Close()
	schema := "checkouts_test_" + strings.ReplaceAll(platform.ID(), "-", "")
	if _, err = rootDB.Exec(ctx, "CREATE SCHEMA "+schema); err != nil {
		t.Fatal(err)
	}
	defer rootDB.Exec(context.Background(), "DROP SCHEMA "+schema+" CASCADE")
	u, _ := url.Parse(raw)
	q := u.Query()
	q.Set("search_path", schema)
	u.RawQuery = q.Encode()
	db, err := platform.OpenDatabase(ctx, u.String())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	vault, _ := platform.NewVault(bytes.Repeat([]byte{4}, 32))
	app, err := NewWithOptions(db, vault, "setup", t.TempDir(), false, Options{StartLeaderLater: true})
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	srv := httptest.NewTLSServer(app)
	defer srv.Close()
	app.Jobs.PollInterval = 50 * time.Millisecond
	startLeader(t, app)
	workerCtx, stopWorker := context.WithCancel(context.Background())
	workerDone := make(chan error, 1)
	go func() { workerDone <- app.Jobs.Run(workerCtx) }()
	defer func() { stopWorker(); <-workerDone }()

	client := func() *http.Client {
		jar, _ := cookiejar.New(nil)
		c := *srv.Client()
		c.Jar = jar
		return &c
	}
	admin, viewer := client(), client()
	call := func(c *http.Client, method, path string, body any, want int) []byte {
		t.Helper()
		var reader io.Reader
		if body != nil {
			b, _ := json.Marshal(body)
			reader = bytes.NewReader(b)
		}
		req, _ := http.NewRequestWithContext(ctx, method, srv.URL+path, reader)
		req.Header.Set("X-WMI-Request", "1")
		req.Header.Set("Content-Type", "application/json")
		res, err := c.Do(req)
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
	call(admin, "POST", "/api/auth/setup", map[string]string{"username": "checkout-admin", "password": "checkout-long-password", "setupToken": "setup"}, 200)
	call(admin, "POST", "/api/users", map[string]string{"username": "checkout-viewer", "password": "checkout-viewer-password", "role": "viewer"}, 201)
	call(viewer, "POST", "/api/auth/login", map[string]string{"username": "checkout-viewer", "password": "checkout-viewer-password"}, 200)

	// Enroll a real agent with checkouts enabled.
	var key struct{ Key string }
	json.Unmarshal(call(admin, "POST", "/api/agent-keys", map[string]any{"name": "builders", "days": 1, "maxUses": 1, "autoApprove": true, "tags": []string{"build"}}, 201), &key)
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "key"), []byte(key.Key), 0600)
	os.WriteFile(filepath.Join(dir, "ca.pem"), pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: srv.Certificate().Raw}), 0600)
	checkoutsDir := filepath.Join(dir, "checkouts")
	worker, err := agent.New(agent.Config{Core: srv.URL, Name: "builder-01", KeyFile: filepath.Join(dir, "key"), StateFile: filepath.Join(dir, "identity.json"), Socket: filepath.Join(dir, "docker.sock"), CAFile: filepath.Join(dir, "ca.pem"), Checkouts: checkoutsDir})
	if err != nil {
		t.Fatal(err)
	}
	agentCtx, stopAgent := context.WithCancel(ctx)
	agentDone := make(chan error, 1)
	go func() { agentDone <- worker.Run(agentCtx) }()
	defer func() { stopAgent(); <-agentDone }()
	var server string
	for deadline := time.Now().Add(15 * time.Second); server == "" && time.Now().Before(deadline); time.Sleep(100 * time.Millisecond) {
		var servers []struct {
			ID     string
			Online bool
		}
		json.Unmarshal(call(admin, "GET", "/api/agents", nil, 200), &servers)
		if len(servers) == 1 && servers[0].Online {
			server = servers[0].ID
		}
	}
	if server == "" {
		t.Fatal("agent did not enroll")
	}
	local := id(call(admin, "POST", "/api/environments", map[string]any{"name": "local", "endpoint": "unix:///var/run/docker.sock", "tags": []string{}}, 200))

	ca := string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: gitServer.Certificate().Raw}))
	account := id(call(admin, "POST", "/api/git/accounts", map[string]any{"name": "fixture", "address": gitServer.URL, "username": "reader", "token": "private-token", "ca": ca}, 200))
	repo := id(call(admin, "POST", "/api/git/repositories", map[string]any{"name": "ops-tools", "url": gitServer.URL + "/tools.git", "provider": "generic", "accountId": account, "branch": "main"}, 200))

	// Validation and access.
	input := map[string]any{"name": "tools", "repositoryId": repo, "environmentId": server, "onClone": `echo "cloned $WMI_COMMIT"`, "onPull": `echo "pulled $WMI_COMMIT"; test -f out/app && echo "kept output"`, "command": "sh scripts/build.sh release", "env": map[string]string{"TOKEN": "s3cret"}}
	for _, bad := range []map[string]any{
		{"name": "../tools", "repositoryId": repo, "environmentId": server},
		{"name": "tools", "repositoryId": repo, "environmentId": local},
		{"name": "tools", "repositoryId": platform.ID(), "environmentId": server},
		{"name": "tools", "repositoryId": repo, "environmentId": server, "env": map[string]string{"WMI_COMMIT": "x"}},
	} {
		call(admin, "POST", "/api/checkouts", bad, 400)
	}
	call(viewer, "POST", "/api/checkouts", input, 403)
	call(viewer, "GET", "/api/checkouts", nil, 403)
	checkout := id(call(admin, "POST", "/api/checkouts", input, 200))
	call(admin, "POST", "/api/checkouts", input, 409)
	call(admin, "DELETE", "/api/git/repositories/"+repo, nil, 409)

	wait := func(b []byte) (string, string) {
		t.Helper()
		job := id(b)
		for deadline := time.Now().Add(60 * time.Second); time.Now().Before(deadline); time.Sleep(100 * time.Millisecond) {
			var j struct{ State, Output string }
			json.Unmarshal(call(admin, "GET", "/api/jobs/"+job, nil, 200), &j)
			if j.State == "succeeded" || j.State == "failed" || j.State == "cancelled" {
				return j.State, j.Output
			}
		}
		t.Fatal("job did not finish")
		return "", ""
	}
	expect := func(state, output, wantState string, wants ...string) {
		t.Helper()
		if state != wantState {
			t.Fatalf("state %s, want %s:\n%s", state, wantState, output)
		}
		for _, w := range wants {
			if !strings.Contains(output, w) {
				t.Fatalf("output lacks %q:\n%s", w, output)
			}
		}
	}
	// Commands need a clone first.
	state, output := wait(call(admin, "POST", "/api/checkouts/"+checkout+"/run", nil, 202))
	expect(state, output, "failed", "not cloned on this server yet")

	// Clone: the commit is fetched in Core and the on-clone script runs.
	state, output = wait(call(admin, "POST", "/api/checkouts/"+checkout+"/pull", nil, 202))
	expect(state, output, "succeeded", "Fetching ops-tools (main)", "Cloned ops-tools at "+first[:12], "cloned "+first)
	tree := filepath.Join(checkoutsDir, "tools")
	if _, err := os.Stat(filepath.Join(tree, "old.txt")); err != nil {
		t.Fatal("clone missing files")
	}
	// The saved command builds an output; an ad-hoc command overrides it.
	state, output = wait(call(admin, "POST", "/api/checkouts/"+checkout+"/run", nil, 202))
	expect(state, output, "succeeded", "building release with s3cret")
	state, output = wait(call(admin, "POST", "/api/checkouts/"+checkout+"/run", map[string]string{"command": "cat out/app; exit 4"}, 202))
	expect(state, output, "failed", "binary", "status 4")

	// Pull: deleted files go, outputs stay, the on-pull script runs.
	os.Remove(filepath.Join(source, "old.txt"))
	os.WriteFile(filepath.Join(source, "new.txt"), []byte("new"), 0600)
	git("add", "-A")
	git("commit", "-m", "second")
	git("push", "--force", bare, "main")
	second := git("rev-parse", "HEAD")
	state, output = wait(call(admin, "POST", "/api/checkouts/"+checkout+"/pull", nil, 202))
	expect(state, output, "succeeded", fmt.Sprintf("from %s to %s", first[:12], second[:12]), "1 removed", "pulled "+second, "kept output")
	if _, err := os.Stat(filepath.Join(tree, "old.txt")); err == nil {
		t.Fatal("deleted file kept")
	}
	var listed []struct {
		LastCommit, Server, Repository string
		Env                            map[string]string
		Version                        int
	}
	json.Unmarshal(call(admin, "GET", "/api/checkouts", nil, 200), &listed)
	if len(listed) != 1 || listed[0].LastCommit != second || listed[0].Server != "builder-01" || listed[0].Repository != "ops-tools" || listed[0].Env["TOKEN"] != "s3cret" {
		t.Fatalf("listed %+v", listed)
	}

	// A Procedure pulls the checkout by its server's tag, then runs it.
	procedure := call(admin, "POST", "/api/procedures", map[string]any{"name": "Release tools", "description": "", "stages": []map[string]any{
		{"name": "Update", "steps": []map[string]any{{"action": "checkout.pull", "targets": []string{}, "tags": []string{"build"}}}},
		{"name": "Build", "steps": []map[string]any{{"action": "checkout.run", "targets": []string{checkout}, "tags": []string{}}}},
	}}, 200)
	var p struct {
		ID      string
		Version int
	}
	json.Unmarshal(procedure, &p)
	if p.Version == 0 {
		p.Version = 1
	}
	if targets := call(admin, "GET", "/api/procedures/targets", nil, 200); !bytes.Contains(targets, []byte(`"kind":"checkout"`)) {
		t.Fatalf("targets %s", targets)
	}
	state, output = wait(call(admin, "POST", "/api/procedures/"+p.ID+"/run", map[string]int{"version": p.Version}, 202))
	if state != "succeeded" {
		t.Fatalf("procedure %s: %s", state, output)
	}

	// Resources list checkouts with their server.
	if catalog := call(admin, "GET", "/api/resources?kind=checkout", nil, 200); !bytes.Contains(catalog, []byte(`"context":"builder-01"`)) {
		t.Fatalf("catalog %s", catalog)
	}

	// Editing needs the current version; removal deletes the files.
	input["version"] = listed[0].Version
	input["command"] = "ls"
	var edited struct{ Version int }
	json.Unmarshal(call(admin, "PUT", "/api/checkouts/"+checkout, input, 200), &edited)
	if edited.Version != listed[0].Version+1 {
		t.Fatalf("edited version %d", edited.Version)
	}
	call(admin, "PUT", "/api/checkouts/"+checkout, input, 409)
	state, output = wait(call(admin, "POST", "/api/checkouts/"+checkout+"/remove", nil, 202))
	expect(state, output, "succeeded", "Removed")
	if _, err := os.Stat(tree); err == nil {
		t.Fatal("checkout still on the server")
	}
	call(admin, "POST", "/api/checkouts/"+checkout+"/build", nil, 400)
	call(admin, "DELETE", "/api/checkouts/"+checkout, nil, 200)

	// On a Builder, each run takes a server, clones afresh, runs the command
	// and leaves nothing behind. Pools for checkouts need agents.
	mixed := id(call(admin, "POST", "/api/builders", map[string]any{"name": "mixed", "kind": "servers", "environmentIds": []string{server, local}}, 200))
	pool := id(call(admin, "POST", "/api/builders", map[string]any{"name": "agents", "kind": "servers", "environmentIds": []string{server}}, 200))
	call(viewer, "GET", "/api/builders", nil, 403)
	ci := map[string]any{"name": "tools-ci", "repositoryId": repo, "builderId": mixed, "onClone": `echo "fresh $WMI_COMMIT"`, "command": "sh scripts/build.sh ci", "env": map[string]string{"TOKEN": "s3cret"}}
	call(admin, "POST", "/api/checkouts", ci, 400)
	ci["builderId"], ci["environmentId"] = pool, server
	call(admin, "POST", "/api/checkouts", ci, 400)
	delete(ci, "environmentId")
	onBuilder := id(call(admin, "POST", "/api/checkouts", ci, 200))
	state, output = wait(call(admin, "POST", "/api/checkouts/"+onBuilder+"/run", nil, 202))
	expect(state, output, "succeeded", "Builder agents: running on builder-01", "fresh "+second, "building ci with s3cret")
	if _, err := os.Stat(filepath.Join(checkoutsDir, "tools-ci")); err == nil {
		t.Fatal("builder checkout left its directory")
	}
	state, output = wait(call(admin, "POST", "/api/checkouts/"+onBuilder+"/pull", nil, 202))
	expect(state, output, "succeeded", "fresh "+second)
	call(admin, "POST", "/api/checkouts/"+onBuilder+"/remove", nil, 400)
	var builderList []struct {
		Name    string
		Servers []struct {
			Name   string
			Online *bool
		}
	}
	json.Unmarshal(call(admin, "GET", "/api/builders", nil, 200), &builderList)
	if len(builderList) != 2 || builderList[0].Name != "agents" || len(builderList[0].Servers) != 1 || builderList[0].Servers[0].Online == nil || !*builderList[0].Servers[0].Online {
		t.Fatalf("builders %+v", builderList)
	}
	// A Git webhook pulls the pushed commit on the Builder and runs the
	// saved command.
	hookedRepo := id(call(admin, "POST", "/api/git/repositories", map[string]any{"name": "ops-tools-ci", "url": gitServer.URL + "/tools.git", "provider": "gitlab", "accountId": account, "branch": "main"}, 200))
	hooked := id(call(admin, "POST", "/api/checkouts", map[string]any{"name": "tools-hook", "repositoryId": hookedRepo, "builderId": pool, "command": `echo "built by webhook at $WMI_COMMIT"`}, 200))
	call(admin, "POST", "/api/webhooks", map[string]any{"name": "wrong", "repositoryId": hookedRepo, "action": "checkout.pull", "targetId": onBuilder, "enabled": true}, 400)
	var trigger struct {
		ID      string
		Version int
	}
	json.Unmarshal(call(admin, "POST", "/api/webhooks", map[string]any{"name": "tools-ci", "repositoryId": hookedRepo, "action": "checkout.pull", "targetId": hooked, "enabled": true}, 200), &trigger)
	var secret struct{ Secret string }
	json.Unmarshal(call(admin, "POST", "/api/webhooks/"+trigger.ID+"/secret", map[string]int{"version": trigger.Version}, 200), &secret)
	body, _ := json.Marshal(map[string]any{"ref": "refs/heads/main", "after": second, "project": map[string]string{"git_http_url": gitServer.URL + "/tools.git"}, "repository": map[string]string{"clone_url": gitServer.URL + "/tools.git"}})
	req, _ := http.NewRequestWithContext(ctx, "POST", srv.URL+"/hooks/automation/"+trigger.ID, bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Gitlab-Event", "Push Hook")
	req.Header.Set("X-Gitlab-Event-UUID", "delivery-1")
	req.Header.Set("X-Gitlab-Token", secret.Secret)
	res, err := srv.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	delivered, _ := io.ReadAll(res.Body)
	res.Body.Close()
	if res.StatusCode != 202 {
		t.Fatalf("webhook: %d %s", res.StatusCode, delivered)
	}
	state, output = wait(delivered)
	expect(state, output, "succeeded", "commit "+second[:12], "built by webhook at "+second)

	call(admin, "DELETE", "/api/builders/"+pool, nil, 409)
	call(admin, "DELETE", "/api/checkouts/"+hooked, nil, 200)
	call(admin, "DELETE", "/api/checkouts/"+onBuilder, nil, 200)
	call(admin, "DELETE", "/api/builders/"+pool, nil, 200)
	call(admin, "DELETE", "/api/builders/"+mixed, nil, 200)
	call(admin, "DELETE", "/api/git/repositories/"+repo, nil, 200)
}
