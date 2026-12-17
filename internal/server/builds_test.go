package server

import (
	"bytes"
	"context"
	"crypto/x509"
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

	"wemanageit/internal/platform"
)

// TestBuildHelperProcess stands in for docker and sh during build tests: it
// logs its arguments, working directory contents and docker environment.
func TestBuildHelperProcess(t *testing.T) {
	args := os.Args
	for len(args) > 0 && args[0] != "--" {
		args = args[1:]
	}
	if len(args) < 3 {
		return
	}
	log, rest := args[1], args[2:]
	f, _ := os.OpenFile(log, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0600)
	cwd, _ := os.Getwd()
	entries, _ := os.ReadDir(cwd)
	names := []string{}
	for _, e := range entries {
		names = append(names, e.Name())
	}
	fmt.Fprintf(f, "CMD %s\nCWD %s [%s]\n", strings.Join(rest, " "), filepath.Base(cwd), strings.Join(names, " "))
	for _, e := range os.Environ() {
		if strings.HasPrefix(e, "WMI_BUILD") || strings.HasPrefix(e, "DOCKER_") {
			fmt.Fprintf(f, "ENV %s\n", e)
		}
		if config, ok := strings.CutPrefix(e, "DOCKER_CONFIG="); ok {
			b, _ := os.ReadFile(filepath.Join(config, "config.json"))
			fmt.Fprintf(f, "CONFIG %s\n", b)
		}
	}
	f.Close()
	fmt.Println("step output")
	// Builds wait while the test holds them.
	for deadline := time.Now().Add(30 * time.Second); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
		if _, err := os.Stat(log + ".hold"); err != nil {
			break
		}
	}
	os.Exit(0)
}

// TestImageBuilds covers image builds through the full server: Git, inline
// and server-side sources, every setting reaching the docker CLI, pushes with
// registry credentials, build numbers and tags, cancellation, a Procedure
// step and webhooks that replace a running build with the newest commit.
func TestImageBuilds(t *testing.T) {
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

	// A repository with an app directory to build.
	root := t.TempDir()
	source, bare := filepath.Join(root, "source"), filepath.Join(root, "app.git")
	os.MkdirAll(filepath.Join(source, "app"), 0700)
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
	gitServer := httptest.NewTLSServer(handler)
	defer gitServer.Close()
	git("init", "-b", "main")
	git("config", "user.name", "Test")
	git("config", "user.email", "test@example.invalid")
	os.WriteFile(filepath.Join(source, "app", "Dockerfile"), []byte("FROM alpine\n"), 0600)
	os.WriteFile(filepath.Join(source, "app", "main.go"), []byte("package main\n"), 0600)
	git("add", ".")
	git("commit", "-m", "initial")
	git("clone", "--bare", source, bare)
	first := git("rev-parse", "HEAD")

	rootDB, err := platform.OpenDatabase(ctx, raw)
	if err != nil {
		t.Fatal(err)
	}
	defer rootDB.Close()
	schema := "builds_test_" + strings.ReplaceAll(platform.ID(), "-", "")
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
	vault, _ := platform.NewVault(bytes.Repeat([]byte{6}, 32))
	app, err := NewWithOptions(db, vault, "setup", t.TempDir(), false, Options{StartLeaderLater: true})
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	log := filepath.Join(t.TempDir(), "docker.log")
	app.Builds.Command = func(ctx context.Context, name string, args ...string) *exec.Cmd {
		return exec.CommandContext(ctx, os.Args[0], append([]string{"-test.run=TestBuildHelperProcess", "--", log, name}, args...)...)
	}
	srv := httptest.NewServer(app)
	defer srv.Close()
	app.Jobs.PollInterval = 50 * time.Millisecond
	startLeader(t, app)
	workerCtx, stopWorker := context.WithCancel(context.Background())
	workerDone := make(chan error, 1)
	go func() { workerDone <- app.Jobs.Run(workerCtx) }()
	defer func() { stopWorker(); <-workerDone }()
	if _, err = db.Exec(ctx, `UPDATE settings SET value=jsonb_set(value,'{concurrency}','4') WHERE key='jobs'`); err != nil {
		t.Fatal(err)
	}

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
	wait := func(job string) (string, string) {
		t.Helper()
		for deadline := time.Now().Add(60 * time.Second); time.Now().Before(deadline); time.Sleep(100 * time.Millisecond) {
			var j struct{ State, Output string }
			json.Unmarshal(call("GET", "/api/jobs/"+job, nil, 200), &j)
			if j.State == "succeeded" || j.State == "failed" || j.State == "cancelled" {
				return j.State, j.Output
			}
		}
		t.Fatal("job did not finish")
		return "", ""
	}
	hold := func(on bool) {
		if on {
			os.WriteFile(log+".hold", nil, 0600)
		} else {
			os.Remove(log + ".hold")
		}
	}
	started := func() {
		t.Helper()
		for deadline := time.Now().Add(20 * time.Second); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
			if b, _ := os.ReadFile(log); strings.Contains(string(b), "CMD ") {
				return
			}
		}
		t.Fatal("build did not start")
	}
	logged := func() string {
		b, _ := os.ReadFile(log)
		os.Remove(log)
		return string(b)
	}
	expect := func(got string, wants ...string) {
		t.Helper()
		for _, w := range wants {
			if !strings.Contains(got, w) {
				t.Fatalf("lacks %q:\n%s", w, got)
			}
		}
	}
	call("POST", "/api/auth/setup", map[string]string{"username": "build-admin", "password": "build-long-password", "setupToken": "setup"}, 200)
	local := id(call("POST", "/api/environments", map[string]any{"name": "local", "endpoint": "unix:///var/run/docker.sock", "tags": []string{"build"}}, 200))
	engine := httptest.NewTLSServer(http.NotFoundHandler())
	defer engine.Close()
	cert := engine.TLS.Certificates[0]
	der, _ := x509.MarshalPKCS8PrivateKey(cert.PrivateKey)
	engineCA := string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: cert.Certificate[0]}))
	remote := id(call("POST", "/api/environments", map[string]any{"name": "remote", "endpoint": engine.URL, "tags": []string{}, "tls": map[string]string{"ca": engineCA, "certificate": engineCA, "key": string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}))}}, 200))
	gitCA := string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: gitServer.Certificate().Raw}))
	account := id(call("POST", "/api/git/accounts", map[string]any{"name": "fixture", "address": gitServer.URL, "username": "reader", "token": "x", "ca": gitCA}, 200))
	repo := id(call("POST", "/api/git/repositories", map[string]any{"name": "app", "url": gitServer.URL + "/app.git", "provider": "gitlab", "accountId": account, "branch": "main"}, 200))
	call("POST", "/api/registries", map[string]any{"name": "Registry", "provider": "custom", "address": "registry.example.org", "username": "robot", "secret": "push-token"}, 200)

	// Validation.
	good := map[string]any{"name": "app", "environmentId": local, "source": "git", "repositoryId": repo, "context": "app", "dockerfile": "Dockerfile",
		"builder": "buildx", "args": map[string]string{"VERSION": "1.0"}, "secrets": map[string]string{"npm": "s3cret-token"}, "labels": map[string]string{"team": "web"},
		"flags": []string{"--platform=linux/amd64"}, "preBuild": "go generate ./...", "image": "registry.example.org/team/app", "tags": []string{"latest", "{number}", "{commit}"}, "push": true}
	with := func(changes map[string]any) map[string]any {
		out := map[string]any{}
		for k, v := range good {
			out[k] = v
		}
		for k, v := range changes {
			out[k] = v
		}
		return out
	}
	for _, bad := range []map[string]any{
		with(map[string]any{"flags": []string{"--push"}}),
		with(map[string]any{"tags": []string{"bad tag"}}),
		with(map[string]any{"commit": "main"}),
		with(map[string]any{"context": "../etc"}),
		with(map[string]any{"image": "Registry/App"}),
		with(map[string]any{"source": "host", "context": "/srv/app", "environmentId": remote}),
		with(map[string]any{"source": "inline", "dockerfileContent": ""}),
		with(map[string]any{"secrets": map[string]string{"npm": ""}}),
	} {
		call("POST", "/api/builds", bad, 400)
	}
	build := id(call("POST", "/api/builds", good, 200))

	// A Git build: every setting reaches the docker CLI; secrets stay out of arguments.
	state, output := wait(id(call("POST", "/api/builds/"+build+"/run", nil, 202)))
	if state != "succeeded" {
		t.Fatalf("build %s:\n%s", state, output)
	}
	expect(output, "Build #1 of app: fetching app (main)", "Pushed registry.example.org/team/app:latest")
	got := logged()
	expect(got,
		"CMD sh -c go generate ./...", "CWD app [Dockerfile main.go]",
		"CMD docker buildx build --progress plain --file ", "--tag registry.example.org/team/app:latest --tag registry.example.org/team/app:1 --tag registry.example.org/team/app:"+first[:12],
		"--build-arg VERSION=1.0", "--label org.opencontainers.image.revision="+first, "--label team=web",
		"--secret id=npm,env=WMI_BUILD_SECRET_0 --push --platform=linux/amd64", "ENV WMI_BUILD_SECRET_0=s3cret-token",
		"ENV DOCKER_HOST=unix:///var/run/docker.sock", `"registry.example.org"`)
	if strings.Contains(output, "s3cret-token") || strings.Count(got, "s3cret-token") != 1 {
		t.Fatalf("secret leaked:\n%s\n%s", output, got)
	}
	var listed []struct {
		Number              int
		Version             int
		LastCommit          string
		LastImages          []string
		SecretNames         []string
		Secrets             map[string]string
		Branch, Environment string
	}
	json.Unmarshal(call("GET", "/api/builds", nil, 200), &listed)
	if len(listed) != 1 || listed[0].Number != 1 || listed[0].LastCommit != first || len(listed[0].LastImages) != 3 || strings.Join(listed[0].SecretNames, ",") != "npm" || listed[0].Secrets != nil {
		t.Fatalf("listed %+v", listed)
	}
	if bytes.Contains(call("GET", "/api/builds", nil, 200), []byte("s3cret-token")) {
		t.Fatal("secret listed")
	}

	// Editing keeps an unchanged secret; the classic builder pushes each tag.
	edit := with(map[string]any{"version": listed[0].Version, "builder": "docker", "secrets": map[string]string{"npm": ""}, "tags": []string{"v{number}"}})
	call("PUT", "/api/builds/"+build, edit, 200)
	state, output = wait(id(call("POST", "/api/builds/"+build+"/run", nil, 202)))
	if state != "succeeded" {
		t.Fatalf("docker build %s:\n%s", state, output)
	}
	got = logged()
	expect(got, "CMD docker build --progress plain", "ENV DOCKER_BUILDKIT=1", "ENV WMI_BUILD_SECRET_0=s3cret-token", "CMD docker push registry.example.org/team/app:v2")

	// An inline Dockerfile, and a context already on Core's host.
	inline := id(call("POST", "/api/builds", map[string]any{"name": "tools", "environmentId": local, "source": "inline", "dockerfileContent": "FROM busybox\nRUN echo hi\n", "image": "tools", "tags": []string{"dev"}}, 200))
	state, output = wait(id(call("POST", "/api/builds/"+inline+"/run", nil, 202)))
	if state != "succeeded" {
		t.Fatalf("inline %s:\n%s", state, output)
	}
	got = logged()
	expect(got, "CMD docker buildx build --progress plain --file ", "--tag tools:dev", "--load", "CWD source []")
	hostDir := t.TempDir()
	os.WriteFile(filepath.Join(hostDir, "Dockerfile"), []byte("FROM alpine\n"), 0600)
	host := id(call("POST", "/api/builds", map[string]any{"name": "host-app", "environmentId": local, "source": "host", "context": hostDir, "image": "host-app", "tags": []string{"latest"}}, 200))
	state, output = wait(id(call("POST", "/api/builds/"+host+"/run", nil, 202)))
	if state != "succeeded" {
		t.Fatalf("host %s:\n%s", state, output)
	}
	expect(logged(), "CMD docker buildx build", " "+hostDir+"\n", "CWD "+filepath.Base(hostDir)+" [Dockerfile]")

	// Cancelling a running build stops it; a second run must wait.
	hold(true)
	running := id(call("POST", "/api/builds/"+build+"/run", nil, 202))
	started()
	call("POST", "/api/builds/"+build+"/run", nil, 409)
	call("POST", "/api/jobs/"+running+"/cancel", nil, 200)
	if state, _ = wait(running); state != "cancelled" {
		t.Fatalf("cancel: %s", state)
	}
	hold(false)
	logged()

	// A Procedure step builds.
	var p struct {
		ID      string
		Version int
	}
	json.Unmarshal(call("POST", "/api/procedures", map[string]any{"name": "Release", "description": "", "stages": []map[string]any{{"name": "Build", "steps": []map[string]any{{"action": "build.run", "targets": []string{inline}, "tags": []string{}}}}}}, 200), &p)
	if p.Version == 0 {
		p.Version = 1
	}
	if targets := call("GET", "/api/procedures/targets", nil, 200); !bytes.Contains(targets, []byte(`"kind":"build"`)) {
		t.Fatalf("targets %s", targets)
	}
	if state, output = wait(id(call("POST", "/api/procedures/"+p.ID+"/run", map[string]int{"version": p.Version}, 202))); state != "succeeded" {
		t.Fatalf("procedure %s: %s", state, output)
	}

	// Webhooks: a push builds that commit; a second push cancels the first.
	trigger := id(call("POST", "/api/webhooks", map[string]any{"name": "app-build", "repositoryId": repo, "action": "build.run", "targetId": build, "enabled": true}, 200))
	call("POST", "/api/webhooks", map[string]any{"name": "wrong", "repositoryId": repo, "action": "build.run", "targetId": inline, "enabled": true}, 400)
	var secret struct{ Secret string }
	json.Unmarshal(call("POST", "/api/webhooks/"+trigger+"/secret", map[string]int{"version": 1}, 200), &secret)
	push := func(commit, delivery string) string {
		t.Helper()
		body, _ := json.Marshal(map[string]any{"ref": "refs/heads/main", "after": commit, "project": map[string]string{"git_http_url": gitServer.URL + "/app.git"}, "repository": map[string]string{"clone_url": gitServer.URL + "/app.git"}})
		req, _ := http.NewRequestWithContext(ctx, "POST", srv.URL+"/hooks/automation/"+trigger, bytes.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Gitlab-Event", "Push Hook")
		req.Header.Set("X-Gitlab-Event-UUID", delivery)
		req.Header.Set("X-Gitlab-Token", secret.Secret)
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		b, _ := io.ReadAll(res.Body)
		if res.StatusCode != 202 {
			t.Fatalf("push: %d %s", res.StatusCode, b)
		}
		return id(b)
	}
	os.WriteFile(filepath.Join(source, "app", "main.go"), []byte("package main // v2\n"), 0600)
	git("commit", "-am", "second")
	git("push", "--force", bare, "main")
	second := git("rev-parse", "HEAD")
	os.WriteFile(filepath.Join(source, "app", "main.go"), []byte("package main // v3\n"), 0600)
	git("commit", "-am", "third")
	git("push", "--force", bare, "main")
	third := git("rev-parse", "HEAD")
	hold(true)
	older := push(second, "delivery-1")
	started()
	newer := push(third, "delivery-2")
	if state, _ = wait(older); state != "cancelled" {
		t.Fatalf("superseded build %s", state)
	}
	hold(false)
	if state, output = wait(newer); state != "succeeded" || !strings.Contains(output, "commit "+third[:12]) {
		t.Fatalf("webhook build %s:\n%s", state, output)
	}
	expect(logged(), "--label org.opencontainers.image.revision="+third)

	// Builders: a pool of both engines runs simultaneous builds on
	// different servers. Builder builds push, and cannot use host contexts.
	pool := id(call("POST", "/api/builders", map[string]any{"name": "pool", "kind": "servers", "environmentIds": []string{local, remote}}, 200))
	poolBuild := func(name string, extra map[string]any) map[string]any {
		in := map[string]any{"name": name, "builderId": pool, "source": "inline", "dockerfileContent": "FROM busybox\n", "image": "registry.example.org/team/" + name, "tags": []string{"latest"}, "push": true}
		for k, v := range extra {
			in[k] = v
		}
		return in
	}
	call("POST", "/api/builds", poolBuild("both", map[string]any{"environmentId": local}), 400)
	call("POST", "/api/builds", poolBuild("unpushed", map[string]any{"push": false}), 400)
	call("POST", "/api/builds", poolBuild("hosted", map[string]any{"source": "host", "context": hostDir}), 400)
	call("POST", "/api/builds", poolBuild("nowhere", map[string]any{"builderId": platform.ID()}), 400)
	poolA := id(call("POST", "/api/builds", poolBuild("pool-a", nil), 200))
	poolB := id(call("POST", "/api/builds", poolBuild("pool-b", nil), 200))
	hold(true)
	runA := id(call("POST", "/api/builds/"+poolA+"/run", nil, 202))
	runB := id(call("POST", "/api/builds/"+poolB+"/run", nil, 202))
	for deadline := time.Now().Add(20 * time.Second); ; time.Sleep(50 * time.Millisecond) {
		if b, _ := os.ReadFile(log); strings.Count(string(b), "CMD docker") >= 2 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("pool builds did not run at the same time")
		}
	}
	hold(false)
	stateA, outA := wait(runA)
	stateB, outB := wait(runB)
	if stateA != "succeeded" || stateB != "succeeded" {
		t.Fatalf("pool builds %s %s:\n%s\n%s", stateA, stateB, outA, outB)
	}
	ran := outA + outB
	expect(ran, "Builder pool: running on local", "Builder pool: running on remote")
	expect(logged(), "DOCKER_HOST=unix:///var/run/docker.sock", "DOCKER_HOST=tcp://", "--tag registry.example.org/team/pool-a:latest", "--push")
	var listedBuilds []struct{ Name, BuilderID, BuilderName, EnvironmentID string }
	json.Unmarshal(call("GET", "/api/builds", nil, 200), &listedBuilds)
	for _, b := range listedBuilds {
		if b.Name == "pool-a" && (b.BuilderID != pool || b.BuilderName != "pool" || b.EnvironmentID != "") {
			t.Fatalf("listed %+v", b)
		}
	}
	call("DELETE", "/api/builders/"+pool, nil, 409)
	if catalog := call("GET", "/api/resources?kind=builder", nil, 200); !bytes.Contains(catalog, []byte(`"context":"Server pool"`)) {
		t.Fatalf("builder catalog %s", catalog)
	}
	call("DELETE", "/api/builds/"+poolA, nil, 200)
	call("DELETE", "/api/builds/"+poolB, nil, 200)
	call("DELETE", "/api/builders/"+pool, nil, 200)

	// Repositories with builds cannot be deleted; builds show in Resources.
	call("DELETE", "/api/git/repositories/"+repo, nil, 409)
	if catalog := call("GET", "/api/resources?kind=build", nil, 200); !bytes.Contains(catalog, []byte(`"name":"host-app"`)) {
		t.Fatalf("catalog %s", catalog)
	}
	call("DELETE", "/api/builds/"+host, nil, 200)
}
