package git

import (
	"archive/tar"
	"context"
	"encoding/json"
	"encoding/pem"
	"errors"
	"io"
	"net/http"
	"net/http/cgi"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	"wemanageit/internal/modules/stacks"
	"wemanageit/internal/platform"
)

// gitServer serves a repository over HTTPS with a token, from files
// committed on main; it returns the URL, the server's CA and the commit.
func gitServer(t *testing.T, files map[string]string) (string, string, string) {
	t.Helper()
	address, ca, sha, _ := gitServerPush(t, files)
	return address, ca, sha
}

// gitServerPush is gitServer, with a function that commits more files to
// main and returns the new commit.
func gitServerPush(t *testing.T, files map[string]string) (string, string, string, func(map[string]string, string) string) {
	t.Helper()
	git, err := exec.LookPath("git")
	if err != nil {
		t.Skip("git executable required")
	}
	root := t.TempDir()
	source := filepath.Join(root, "source")
	_ = os.Mkdir(source, 0700)
	run := func(args ...string) string {
		t.Helper()
		cmd := exec.Command(git, args...)
		cmd.Dir = source
		cmd.Env = append(os.Environ(), "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL="+filepath.Join(root, "empty"))
		b, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git fixture: %v %s", err, b)
		}
		return strings.TrimSpace(string(b))
	}
	run("init", "-b", "main")
	run("config", "user.name", "Test")
	run("config", "user.email", "test@example.invalid")
	for name, body := range files {
		_ = os.MkdirAll(filepath.Join(source, filepath.Dir(name)), 0700)
		_ = os.WriteFile(filepath.Join(source, name), []byte(body), 0600)
	}
	run("add", ".")
	run("commit", "-m", "fixture")
	sha := run("rev-parse", "HEAD")
	run("clone", "--bare", source, filepath.Join(root, "project.git"))
	handler := &cgi.Handler{Path: git, Args: []string{"http-backend"}, Dir: root, Env: []string{"GIT_PROJECT_ROOT=" + root, "GIT_HTTP_EXPORT_ALL=1", "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=" + filepath.Join(root, "empty"),
		// Like GitHub and GitLab, serve partial fetches (commits only).
		"GIT_CONFIG_COUNT=1", "GIT_CONFIG_KEY_0=uploadpack.allowFilter", "GIT_CONFIG_VALUE_0=true"}}
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if u, p, ok := r.BasicAuth(); !ok || u != "reader" || p != "private-token" {
			w.Header().Set("WWW-Authenticate", `Basic realm="git"`)
			w.WriteHeader(401)
			return
		}
		handler.ServeHTTP(w, r)
	}))
	t.Cleanup(server.Close)
	ca := string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: server.TLS.Certificates[0].Certificate[0]}))
	push := func(changes map[string]string, message string) string {
		t.Helper()
		for name, body := range changes {
			_ = os.MkdirAll(filepath.Join(source, filepath.Dir(name)), 0700)
			_ = os.WriteFile(filepath.Join(source, name), []byte(body), 0600)
		}
		run("add", ".")
		run("commit", "-m", message)
		run("push", filepath.Join(root, "project.git"), "main")
		return run("rev-parse", "HEAD")
	}
	return server.URL + "/project.git", ca, sha, push
}

func hook(t *testing.T, mux http.Handler, path, token, ref, after string, want int) map[string]any {
	t.Helper()
	body, _ := json.Marshal(map[string]any{"ref": ref, "after": after})
	req := httptest.NewRequest("POST", path, strings.NewReader(string(body)))
	req.Header.Set("X-Gitlab-Token", token)
	req.Header.Set("X-Gitlab-Event", "Push Hook")
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, req)
	if w.Code != want {
		t.Fatalf("%s: got %d want %d: %s", path, w.Code, want, w.Body.String())
	}
	out := map[string]any{}
	_ = json.Unmarshal(w.Body.Bytes(), &out)
	return out
}

// TestGitStacks saves a Git Stack, fetches its commit with its files,
// sets its webhook secret, receives pushes, and converts a repository
// deployment into a Git Stack that keeps the repository's webhook.
func TestGitStacks(t *testing.T) {
	m, mux, user := fixture(t)
	m.Stacks.Register(mux)
	ctx := context.Background()
	files := map[string]string{"deploy/compose.yaml": "services:\n  web:\n    image: nginx\n", "deploy/compose.prod.yaml": "services:\n  web:\n    restart: always\n", "deploy/conf/site.conf": "v1", "README.md": "readme"}
	address, ca, sha := gitServer(t, files)
	account := idFrom(request(t, mux, user, "POST", "/api/git/accounts", map[string]any{"name": "work", "address": strings.TrimSuffix(address, "/project.git"), "username": "reader", "token": "private-token", "ca": ca}, 200))
	repoID := idFrom(request(t, mux, user, "POST", "/api/git/repositories", map[string]any{"name": "blog", "url": address, "provider": "gitlab", "accountId": account, "branch": "main"}, 200))
	envID := platform.ID()
	if _, err := m.DB.Exec(ctx, `INSERT INTO environments(id,name,endpoint,tags,tls_secret) VALUES($1,'lab','unix:///var/run/docker.sock','{}','')`, envID); err != nil {
		t.Fatal(err)
	}
	remote := platform.ID()
	if _, err := m.DB.Exec(ctx, `INSERT INTO environments(id,name,endpoint,tags,tls_secret) VALUES($1,'remote','https://10.0.0.5:2376','{}','')`, remote); err != nil {
		t.Fatal(err)
	}
	git := stacks.GitSource{RepositoryID: repoID, RunDirectory: "deploy", FilePaths: []string{"compose.yaml", "compose.prod.yaml"}}
	config := map[string]any{"source": "git", "git": git, "files": []any{}, "hostFiles": []string{}, "envFile": "TAG=1\n", "bindings": map[string]string{}, "arguments": map[string][]string{}, "ignoredServices": []string{},
		"webhook": map[string]any{"enabled": true, "auth": "", "forceDeploy": false}, "links": []map[string]string{{"label": "Site", "url": "https://blog.example.org"}}}
	// Git Stacks need a project directory: an agent or the local engine.
	request(t, mux, user, "POST", "/api/stacks", map[string]any{"name": "blog", "environmentId": remote, "definition": "", "configuration": config}, 400)
	missing := git
	missing.RepositoryID = platform.ID()
	request(t, mux, user, "POST", "/api/stacks", map[string]any{"name": "blog", "environmentId": envID, "configuration": map[string]any{"source": "git", "git": missing}}, 400)
	stackID := idFrom(request(t, mux, user, "POST", "/api/stacks", map[string]any{"name": "blog", "environmentId": envID, "definition": "ignored", "configuration": config}, 200))
	var definition, linked string
	if err := m.DB.QueryRow(ctx, `SELECT definition,repository_id::text FROM stacks WHERE id=$1`, stackID).Scan(&definition, &linked); err != nil || linked != repoID {
		t.Fatalf("repository link %q %v", linked, err)
	}
	if d, _ := m.Vault.Open(definition); d != "" {
		t.Fatalf("a Git Stack's definition comes from deploys, not saves: %q", d)
	}
	// The repository cannot be deleted while a Stack deploys from it.
	if b := request(t, mux, user, "DELETE", "/api/git/repositories/"+repoID, nil, 409); !strings.Contains(string(b), "Repository is used by 1 Stack") {
		t.Fatalf("delete: %s", b)
	}

	// Core fetches the commit with its files.
	checkout, err := m.FetchStack(ctx, git, nil, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	if checkout.Commit != sha || len(checkout.Files) != 2 || checkout.Files[1] != files["deploy/compose.prod.yaml"] {
		t.Fatalf("checkout %+v", checkout)
	}
	f, _ := os.Open(checkout.Archive)
	names := []string{}
	for r := tar.NewReader(f); ; {
		h, err := r.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		if h.Typeflag == tar.TypeReg {
			names = append(names, h.Name)
		}
	}
	f.Close()
	checkout.Close()
	sort.Strings(names)
	if strings.Join(names, ",") != "README.md,deploy/compose.prod.yaml,deploy/compose.yaml,deploy/conf/site.conf" {
		t.Fatalf("archive %v", names)
	}
	if _, err := os.Stat(checkout.Archive); err == nil {
		t.Fatal("archive kept after Close")
	}
	bad := git
	bad.FilePaths = []string{"absent.yaml"}
	if _, err = m.FetchStack(ctx, bad, nil, io.Discard); err == nil {
		t.Fatal("missing Compose file fetched")
	}
	if head, err := m.StackHead(ctx, git); err != nil || head != sha {
		t.Fatalf("head %q %v", head, err)
	}

	// The webhook needs a secret, set by an administrator.
	if _, err := m.DB.Exec(ctx, `UPDATE users SET status='active'`); err != nil {
		t.Fatal(err)
	}
	hook(t, mux, "/hooks/stack/"+stackID+"/deploy", "", "refs/heads/main", sha, 404)
	var generated struct{ Secret, Deploy string }
	_ = json.Unmarshal(request(t, mux, user, "POST", "/api/stacks/"+stackID+"/webhook/secret", nil, 200), &generated)
	if len(generated.Secret) < 32 || generated.Deploy != "/hooks/stack/"+stackID+"/deploy" {
		t.Fatalf("secret %+v", generated)
	}
	request(t, mux, user, "POST", "/api/stacks/"+stackID+"/webhook/secret", map[string]string{"secret": "short"}, 400)
	custom := "a-custom-secret-from-komodo-0123"
	if b := request(t, mux, user, "POST", "/api/stacks/"+stackID+"/webhook/secret", map[string]string{"secret": custom}, 200); strings.Contains(string(b), custom) {
		t.Fatal("custom secret echoed")
	}
	var outcome string
	_ = m.DB.QueryRow(ctx, `SELECT outcome FROM audit WHERE action='stack.webhook.secret' ORDER BY id DESC LIMIT 1`).Scan(&outcome)
	if outcome != "custom" {
		t.Fatalf("audit outcome %q", outcome)
	}
	hook(t, mux, "/hooks/stack/"+stackID+"/deploy", generated.Secret, "refs/heads/main", sha, 401)
	if r := hook(t, mux, "/hooks/stack/"+stackID+"/deploy", custom, "refs/heads/other", sha, 202); r["status"] != "ignored" {
		t.Fatalf("other branch %v", r)
	}
	pushes := make(chan string, 10)
	m.Pushed = func(_ context.Context, id string) { pushes <- id }
	first := hook(t, mux, "/hooks/stack/"+stackID+"/deploy", custom, "refs/heads/main", sha, 202)
	if r := hook(t, mux, "/hooks/stack/"+stackID+"/deploy", custom, "refs/heads/main", sha, 200); r["status"] != "duplicate" || r["jobId"] != first["id"] {
		t.Fatalf("duplicate %v (first %v)", r, first)
	}
	<-pushes
	select {
	case <-pushes:
		t.Fatal("a repeated delivery counts as another push")
	case <-time.After(200 * time.Millisecond):
	}
	// The deploy is pinned to the pushed commit and skips a deployed commit.
	var kind string
	var payload []byte
	if err := m.DB.QueryRow(ctx, `SELECT kind,payload FROM jobs WHERE id::text=$1`, first["id"]).Scan(&kind, &payload); err != nil {
		t.Fatal(err)
	}
	raw := string(payload)
	if opened, err := m.Vault.Open(raw); err == nil {
		raw = opened
	}
	if kind != "compose.deploy" || !strings.Contains(raw, `"commit":"`+sha+`"`) || !strings.Contains(raw, `"skipUnchanged":true`) {
		t.Fatalf("push job %s %s", kind, raw)
	}
	if r := hook(t, mux, "/hooks/stack/"+stackID+"/refresh", custom, "refs/heads/main", sha, 202); r["kind"] != "git.stack-refresh" {
		t.Fatalf("refresh %v", r)
	}

	// A repository deployment converts into a Git Stack: the saved Stack of
	// its project is adopted, and the repository keeps its webhook.
	legacy := idFrom(request(t, mux, user, "POST", "/api/git/repositories", map[string]any{"name": "shop", "url": address, "provider": "gitlab", "accountId": account, "branch": "main", "composePath": "deploy/compose.yaml", "environmentId": envID, "project": "shop", "webhook": true, "autoDeploy": true}, 200))
	shop := idFrom(request(t, mux, user, "POST", "/api/stacks", map[string]any{"name": "shop", "environmentId": envID, "definition": "services: {}\n", "configuration": map[string]any{"source": "editor", "envFile": "MODE=prod\n", "files": []any{}, "hostFiles": []string{}, "bindings": map[string]string{}, "arguments": map[string][]string{"deploy": {"--wait"}}, "ignoredServices": []string{}}}, 200))
	request(t, mux, user, "POST", "/api/git/repositories/"+repoID+"/convert", nil, 409)
	var converted ConvertResult
	_ = json.Unmarshal(request(t, mux, user, "POST", "/api/git/repositories/"+legacy+"/convert", map[string]int{"version": 1}, 200), &converted)
	if converted.StackID != shop || !converted.Adopted {
		t.Fatalf("convert %+v", converted)
	}
	s, err := m.Stacks.WebhookTarget(ctx, shop)
	if err != nil {
		t.Fatal(err)
	}
	c := s.Configuration
	if c.Source != "git" || c.Git == nil || c.Git.RepositoryID != legacy || c.Git.RunDirectory != "deploy" || strings.Join(c.Git.FilePaths, ",") != "compose.yaml" ||
		c.EnvFile != "MODE=prod\n" || len(c.Arguments["deploy"]) != 1 || c.Webhook == nil || !c.Webhook.Enabled || len(c.Files) != 0 {
		t.Fatalf("converted configuration %+v", c)
	}
	r, _ := m.getRepo(ctx, legacy)
	if r.EnvironmentID != "" || r.Project != "" || r.ComposePath != "" || !r.Webhook {
		t.Fatalf("converted repository %+v", r)
	}
	// A Stack with commands is not converted: they run only for host files,
	// so the Git Stack could not run its actions.
	mailcow := idFrom(request(t, mux, user, "POST", "/api/git/repositories", map[string]any{"name": "mailcow", "url": address, "provider": "gitlab", "accountId": account, "branch": "main", "composePath": "deploy/compose.yaml", "environmentId": envID, "project": "mailcow"}, 200))
	scripted, _ := json.Marshal(stacks.Configuration{Source: "host", HostFiles: []string{"/opt/mailcow/docker-compose.yml"}, WorkingDirectory: "/opt/mailcow",
		Commands: map[string]stacks.StackCommand{"update": {Mode: "script", Command: "./update.sh --force"}}})
	if _, err := m.DB.Exec(ctx, `INSERT INTO stacks(id,environment_id,name,definition,configuration) VALUES($1,$2,'mailcow',$3,$4)`, platform.ID(), envID, m.Vault.Seal(""), m.Vault.Seal(string(scripted))); err != nil {
		t.Fatal(err)
	}
	if body := request(t, mux, user, "POST", "/api/git/repositories/"+mailcow+"/convert", nil, 409); !strings.Contains(string(body), "back to Compose") {
		t.Fatalf("scripted Stack converted: %s", body)
	}
	// Pushes to the repository's webhook deploy its Git Stacks.
	var secret struct{ Secret string }
	_ = json.Unmarshal(request(t, mux, user, "POST", "/api/git/repositories/"+legacy+"/webhook-secret", nil, 200), &secret)
	if out := hook(t, mux, "/hooks/git/"+legacy, secret.Secret, "refs/heads/main", sha, 202); out["status"] != "queued" || len(out["jobIds"].([]any)) != 1 {
		t.Fatalf("fan-out %v", out)
	}
}
