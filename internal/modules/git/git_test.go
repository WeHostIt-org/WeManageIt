package git

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"

	"github.com/jackc/pgx/v5/pgxpool"
	"io"
	"net/http"
	"net/http/cgi"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
	"wemanageit/internal/modules/environments"
	"wemanageit/internal/modules/jobs"
	"wemanageit/internal/modules/stacks"
	"wemanageit/internal/platform"
)

func fixture(t *testing.T) (*Module, *http.ServeMux, platform.User) {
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
	schema := "git_test_" + strings.ReplaceAll(platform.ID(), "-", "")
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
	queue.PollInterval = 10 * time.Millisecond
	env := &environments.Module{DB: db, Vault: vault}
	stack := &stacks.Module{DB: db, Vault: vault, Environments: env, Jobs: queue}
	m, err := New(ctx, db, vault, queue, env, stack)
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	m.Register(mux, mux)
	queue.Register(mux)
	user := platform.User{ID: platform.ID(), Username: "git-admin", Role: "admin"}
	if _, err = db.Exec(ctx, `INSERT INTO users(id,username,password_hash,role) VALUES($1,$2,'unused','admin')`, user.ID, user.Username); err != nil {
		t.Fatal(err)
	}
	return m, mux, user
}
func request(t *testing.T, mux http.Handler, u platform.User, method, path string, body any, want int) []byte {
	t.Helper()
	b, _ := json.Marshal(body)
	req := httptest.NewRequest(method, path, bytes.NewReader(b))
	req = req.WithContext(platform.WithUser(req.Context(), u))
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, req)
	if w.Code != want {
		t.Fatalf("%s %s: got %d want %d: %s", method, path, w.Code, want, w.Body.String())
	}
	return w.Body.Bytes()
}
func idFrom(b []byte) string {
	var r map[string]any
	_ = json.Unmarshal(b, &r)
	return r["id"].(string)
}
func repository(account string) Repo {
	return Repo{Name: "services", URL: "https://git.example.org/team/services.git", Provider: "gitlab", AccountID: account, Branch: "main", ComposePath: "compose.yaml"}
}
func TestAccountsRepositoriesAndExecution(t *testing.T) {
	m, mux, user := fixture(t)
	ctx := context.Background()
	a := idFrom(request(t, mux, user, "POST", "/api/git/accounts", map[string]any{"name": "work", "address": "https://git.example.org/team", "username": "reader", "token": "private-token"}, 200))
	other := idFrom(request(t, mux, user, "POST", "/api/git/accounts", map[string]any{"name": "personal", "address": "https://other.example.org", "username": "other", "token": "other-token"}, 200))
	secondIdentity := idFrom(request(t, mux, user, "POST", "/api/git/accounts", map[string]any{"name": "second identity", "address": "https://git.example.org/team", "username": "another-reader", "token": "second-identity-token"}, 200))
	scoped := repository(secondIdentity)
	secondCredential, err := m.credential(ctx, scoped)
	if err != nil || secondCredential.Username != "another-reader" || secondCredential.Token != "second-identity-token" {
		t.Fatal("same-server account identities were mixed", err)
	}
	r := repository(a)
	id := idFrom(request(t, mux, user, "POST", "/api/git/repositories", r, 200))
	r2 := repository(other)
	r2.Name = "other"
	r2.URL = "https://other.example.org/a.git"
	request(t, mux, user, "POST", "/api/git/repositories", r2, 200)
	r2.Name = "wrong-scope"
	r2.URL = r.URL
	request(t, mux, user, "POST", "/api/git/repositories", r2, 400)
	listing := request(t, mux, user, "GET", "/api/git/accounts", nil, 200)
	if bytes.Contains(listing, []byte("private-token")) || bytes.Contains(listing, []byte("other-token")) {
		t.Fatal("token leaked")
	}
	var stored string
	_ = m.DB.QueryRow(ctx, `SELECT secret FROM git_accounts WHERE id=$1`, a).Scan(&stored)
	if strings.Contains(stored, "private-token") {
		t.Fatal("plaintext credential")
	}
	request(t, mux, user, "PUT", "/api/git/accounts/"+a, map[string]any{"name": "work renamed", "address": "https://git.example.org/team", "username": "reader"}, 200)
	saved, _ := m.getRepo(ctx, id)
	c, err := m.credential(ctx, saved)
	if err != nil || c.Token != "private-token" {
		t.Fatal("token retention failed", err)
	}
	request(t, mux, user, "DELETE", "/api/git/accounts/"+a, nil, 409)
	for _, role := range []string{"operator", "viewer"} {
		u := user
		u.Role = role
		for _, path := range []string{"/api/git/accounts", "/api/git/repositories", "/api/git/repositories/" + id + "/snapshot"} {
			request(t, mux, u, "GET", path, nil, 403)
		}
		request(t, mux, u, "POST", "/api/git/repositories/"+id+"/sync", nil, 403)
		request(t, mux, u, "PUT", "/api/git/accounts/"+a, map[string]any{}, 403)
		request(t, mux, u, "POST", "/api/git/repositories/"+id+"/webhook-secret", nil, 403)
	}
	m.fetch = func(_ context.Context, r Repo, c Credential) (string, string, error) {
		if r.AccountID != a || c.Token != "private-token" {
			t.Error("wrong repository credential")
		}
		return strings.Repeat("a", 40), "services:\n  app:\n    image: nginx:alpine\n    environment:\n      SECRET: stored-only-encrypted\n", nil
	}
	j := idFrom(request(t, mux, user, "POST", "/api/git/repositories/"+id+"/sync", nil, 202))
	request(t, mux, user, "POST", "/api/git/repositories/"+id+"/sync", nil, 409)
	run, stop := context.WithCancel(ctx)
	done := make(chan error, 1)
	go func() { done <- m.Jobs.Run(run) }()
	defer func() { stop(); <-done }()
	deadline := time.Now().Add(5 * time.Second)
	for {
		job, err := m.Jobs.Get(ctx, j)
		if err != nil {
			t.Fatal(err)
		}
		if job.State == "succeeded" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("sync incomplete: %+v", job)
		}
		time.Sleep(10 * time.Millisecond)
	}
	_ = m.DB.QueryRow(ctx, `SELECT snapshot FROM git_repositories WHERE id=$1`, id).Scan(&stored)
	if strings.Contains(stored, "stored-only-encrypted") {
		t.Fatal("plaintext snapshot")
	}
	snapshot := request(t, mux, user, "GET", "/api/git/repositories/"+id+"/snapshot", nil, 200)
	if !bytes.Contains(snapshot, []byte("stored-only-encrypted")) {
		t.Fatal("snapshot unavailable")
	}
	request(t, mux, user, "POST", "/api/git/repositories/"+id+"/deploy", nil, 400)
	r.ID = id
	r.Version = 1
	r.Branch = "release"
	request(t, mux, user, "PUT", "/api/git/repositories/"+id, r, 200)
	request(t, mux, user, "PUT", "/api/git/repositories/"+id, r, 409)
	snapshot = request(t, mux, user, "GET", "/api/git/repositories/"+id+"/snapshot", nil, 200)
	if bytes.Contains(snapshot, []byte("stored-only-encrypted")) {
		t.Fatal("stale snapshot retained")
	}
	old := execution{Repo: saved}
	raw, _ := json.Marshal(old)
	if m.execute(ctx, raw, io.Discard) == nil {
		t.Fatal("stale execution accepted")
	}
	request(t, mux, user, "DELETE", "/api/git/repositories/"+id, nil, 200)
	request(t, mux, user, "DELETE", "/api/git/accounts/"+a, nil, 200)
}
func TestWebhookAuthenticationDeduplicationAndOwner(t *testing.T) {
	m, mux, user := fixture(t)
	r := repository("")
	r.Webhook = true
	id := idFrom(request(t, mux, user, "POST", "/api/git/repositories", r, 200))
	b := request(t, mux, user, "POST", "/api/git/repositories/"+id+"/webhook-secret", nil, 200)
	var response map[string]string
	_ = json.Unmarshal(b, &response)
	secret := response["secret"]
	send := func(body, token string) *httptest.ResponseRecorder {
		req := httptest.NewRequest("POST", "/hooks/git/"+id, strings.NewReader(body))
		req.Header.Set("X-Gitlab-Token", token)
		req.Header.Set("X-Gitlab-Event", "Push Hook")
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, req)
		return w
	}
	body := `{"ref":"refs/heads/main","after":"` + strings.Repeat("a", 40) + `"}`
	if send(body, "wrong").Code != 401 {
		t.Fatal("bad webhook token accepted")
	}
	if send(`{"ref":"refs/heads/other"}`, secret).Code != 202 {
		t.Fatal("branch filter failed")
	}
	pushes := make(chan string, 20)
	m.Pushed = func(_ context.Context, id string) { pushes <- id }
	var wg sync.WaitGroup
	results := make(chan *httptest.ResponseRecorder, 12)
	for i := 0; i < 12; i++ {
		wg.Add(1)
		go func() { defer wg.Done(); results <- send(body, secret) }()
	}
	wg.Wait()
	close(results)
	accepted, duplicates := 0, 0
	for result := range results {
		switch result.Code {
		case 202:
			accepted++
		case 200:
			duplicates++
		default:
			t.Fatal(result.Code, result.Body.String())
		}
	}
	if accepted != 1 || duplicates != 11 {
		t.Fatal(accepted, duplicates)
	}
	// A delivery that is sent again does not make Core read the repository
	// again.
	if got := <-pushes; got != id {
		t.Fatal(got)
	}
	select {
	case <-pushes:
		t.Fatal("a repeated delivery counts as another push")
	case <-time.After(200 * time.Millisecond):
	}
	var count int
	_ = m.DB.QueryRow(context.Background(), `SELECT count(*) FROM jobs`).Scan(&count)
	if count != 1 {
		t.Fatal("duplicate queue insertion")
	}
	if send(`{"ref":"refs/heads/main","after":"`+strings.Repeat("b", 40)+`"}`, secret).Code != 409 {
		t.Fatal("overlapping delivery accepted")
	}
	var deliveries int
	_ = m.DB.QueryRow(context.Background(), `SELECT count(*) FROM git_deliveries`).Scan(&deliveries)
	if deliveries != 1 {
		t.Fatal("failed enqueue recorded as delivered")
	}
	request(t, mux, user, "POST", "/api/git/repositories/"+id+"/webhook-secret", nil, 200)
	if send(body, secret).Code != 401 {
		t.Fatal("old secret accepted")
	}
	fresh := request(t, mux, user, "POST", "/api/git/repositories/"+id+"/webhook-secret", nil, 200)
	_ = json.Unmarshal(fresh, &response)
	_, _ = m.DB.Exec(context.Background(), `UPDATE users SET role='viewer' WHERE id=$1`, user.ID)
	if send(`{"ref":"refs/heads/main","after":"`+strings.Repeat("c", 40)+`"}`, response["secret"]).Code != 403 {
		t.Fatal("revoked webhook owner allowed")
	}
}
func TestValidationAndSignatures(t *testing.T) {
	for _, raw := range []string{"http://host/repo", "https://user:secret@host/r", "file:///tmp/repo", "https://host/r?token=x", "https://host/a/../r", "https://host/%2e%2e/r", "https://host/r#x"} {
		if _, err := httpsAddress(raw); err == nil {
			t.Fatal("bad URL allowed", raw)
		}
	}
	for _, branch := range []string{"--upload-pack=evil", "../main", "refs/heads/main", "main.lock", "feature//a"} {
		r := repository("")
		r.Branch = branch
		if validateRepo(r) == nil {
			t.Fatal("bad branch allowed", branch)
		}
	}
	r := repository("")
	r.Commit = "short"
	if validateRepo(r) == nil {
		t.Fatal("short pin accepted")
	}
	r.Commit = ""
	r.ComposePath = "../secret"
	if validateRepo(r) == nil {
		t.Fatal("path traversal accepted")
	}
	body := []byte(`{"ref":"refs/heads/main"}`)
	secret := "test-secret"
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(body)
	sig := hex.EncodeToString(mac.Sum(nil))
	for provider, header := range map[string]string{"github": "X-Hub-Signature-256", "gitea": "X-Gitea-Signature", "forgejo": "X-Forgejo-Signature"} {
		h := http.Header{}
		value := sig
		if provider == "github" {
			value = "sha256=" + sig
		}
		h.Set(header, value)
		if !validSignature(provider, secret, body, h) || validSignature(provider, secret, []byte("tampered"), h) {
			t.Fatal("signature verification", provider)
		}
	}
}
func TestRealGitHTTPSFetch(t *testing.T) {
	git, err := exec.LookPath("git")
	if err != nil {
		t.Skip("git executable required")
	}
	root := t.TempDir()
	source := filepath.Join(root, "source")
	bare := filepath.Join(root, "project.git")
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
	_ = os.WriteFile(filepath.Join(source, "compose.yaml"), []byte("services:\n  app:\n    image: nginx:alpine\n"), 0600)
	run("add", ".")
	run("commit", "-m", "fixture")
	sha := run("rev-parse", "HEAD")
	run("clone", "--bare", source, bare)
	handler := &cgi.Handler{Path: git, Args: []string{"http-backend"}, Dir: root, Env: []string{"GIT_PROJECT_ROOT=" + root, "GIT_HTTP_EXPORT_ALL=1", "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=" + filepath.Join(root, "empty")}}
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u, p, ok := r.BasicAuth()
		if !ok || u != "reader" || p != "private-token" {
			w.Header().Set("WWW-Authenticate", `Basic realm="git"`)
			w.WriteHeader(401)
			return
		}
		handler.ServeHTTP(w, r)
	}))
	defer server.Close()
	ca := string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: server.TLS.Certificates[0].Certificate[0]}))
	repo := repository("")
	repo.URL = server.URL + "/project.git"
	cred := Credential{Username: "reader", Token: "private-token", CA: ca}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	commit, content, err := fetchRepository(ctx, repo, cred)
	if err != nil {
		t.Fatal(err)
	}
	if commit != sha || !strings.Contains(content, "nginx:alpine") {
		t.Fatal("wrong fetch content", commit, content)
	}
	repo.Commit = sha
	commit, _, err = fetchRepository(ctx, repo, cred)
	if err != nil || commit != sha {
		t.Fatal("commit pin failed", err)
	}
	cred.Token = "wrong"
	if _, _, err = fetchRepository(ctx, repo, cred); err == nil || strings.Contains(err.Error(), "wrong") {
		t.Fatal("credential rejection/leak", err)
	}
	repo.Commit = ""
	repo.ComposePath = "missing.yaml"
	cred.Token = "private-token"
	if _, _, err = fetchRepository(ctx, repo, cred); err == nil {
		t.Fatal("missing file accepted")
	}

	// Resource syncs list and read several files, and re-fetch a reviewed commit after the branch moves.
	_ = os.MkdirAll(filepath.Join(source, "resources", "nested"), 0700)
	_ = os.WriteFile(filepath.Join(source, "resources", "a.toml"), []byte("[[stack]]\n"), 0600)
	_ = os.WriteFile(filepath.Join(source, "resources", "nested", "b.toml"), []byte("[[deployment]]\n"), 0600)
	run("add", ".")
	blob := run("hash-object", "-w", "compose.yaml")
	run("update-index", "--add", "--cacheinfo", "120000,"+blob+",resources/link.toml")
	run("commit", "-m", "resources")
	reviewed := run("rev-parse", "HEAD")
	_ = os.WriteFile(filepath.Join(source, "resources", "a.toml"), []byte("[[stack]] # newer\n"), 0600)
	run("commit", "-am", "newer")
	run("push", bare, "main")
	// Polling reads the branch head without fetching objects.
	if head, err := RemoteHead(ctx, repo, cred); err != nil || head != run("rev-parse", "HEAD") {
		t.Fatalf("remote head %q: %v", head, err)
	}
	missing := repo
	missing.Branch = "absent"
	if _, err := RemoteHead(ctx, missing, cred); err == nil || !strings.Contains(err.Error(), "absent was not found") {
		t.Fatalf("missing branch: %v", err)
	}
	if _, err := RemoteHead(ctx, repo, Credential{Username: "reader", Token: "wrong", CA: ca}); err == nil {
		t.Fatal("wrong token accepted")
	}
	tree, err := OpenTree(ctx, repo, cred, reviewed)
	if err != nil {
		t.Fatal("reviewed commit not fetchable after the branch moved: ", err)
	}
	defer tree.Close()
	listed, err := tree.List("resources")
	if err != nil || strings.Join(listed, ",") != "resources/a.toml,resources/nested/b.toml" {
		t.Fatal("tree listing", listed, err)
	}
	if content, err := tree.Read("resources/a.toml"); err != nil || content != "[[stack]]\n" || tree.Commit() != reviewed {
		t.Fatal("reviewed content", content, err)
	}
	if _, err = tree.Read("resources/link.toml"); err == nil {
		t.Fatal("symlink read")
	}
	for _, bad := range []string{"../x", "-x", "/etc/passwd", "a//b"} {
		if _, err = tree.Read(bad); err == nil {
			t.Fatal("unsafe path accepted", bad)
		}
		if _, err = tree.List(bad); err == nil {
			t.Fatal("unsafe directory accepted", bad)
		}
	}
	// A directory over its limits is refused before a file of it is read.
	if _, files, err := FilesWithin(ctx, repo, cred, reviewed, "resources", 2, 1000); err != nil || len(files) != 2 {
		t.Fatal("within the limits", files, err)
	}
	if _, _, err := FilesWithin(ctx, repo, cred, reviewed, "resources", 1, 1000); err == nil || !strings.Contains(err.Error(), "more than 1 files") {
		t.Fatal("too many files", err)
	}
	if _, _, err := FilesWithin(ctx, repo, cred, reviewed, "resources", 2, 5); err == nil || !strings.Contains(err.Error(), "holds more than") {
		t.Fatal("too many bytes", err)
	}
	if root, err := tree.List("."); err != nil || strings.Join(root, ",") != "compose.yaml,resources/a.toml,resources/nested/b.toml" {
		t.Fatal("root listing", root, err)
	}
}
func TestGitCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, _, err := fetchRepository(ctx, repository(""), Credential{}); err == nil {
		t.Fatal("cancelled fetch succeeded")
	}
}
func TestDeploymentUsesFetchedSnapshotAndSharedLock(t *testing.T) {
	m, mux, user := fixture(t)
	ctx := context.Background()
	envID := platform.ID()
	if _, err := m.DB.Exec(ctx, `INSERT INTO environments(id,name,endpoint,tags,tls_secret) VALUES($1,'target','unix:///var/run/docker.sock','{}','')`, envID); err != nil {
		t.Fatal(err)
	}
	r := repository("")
	r.EnvironmentID = envID
	r.Project = "git-project"
	id := idFrom(request(t, mux, user, "POST", "/api/git/repositories", r, 200))
	saved, _ := m.getRepo(ctx, id)
	m.Jobs.Handle("compose.test", func(context.Context, json.RawMessage, io.Writer) error { return nil })
	blocker, err := m.Jobs.Enqueue(ctx, user, "compose.test", "compose:unix:///var/run/docker.sock:git-project", "existing project", nil)
	if err != nil {
		t.Fatal(err)
	}
	request(t, mux, user, "POST", "/api/git/repositories/"+id+"/deploy", nil, 409)
	_, _ = m.Jobs.Cancel(ctx, user, blocker.ID)
	content := "services:\n  app:\n    image: nginx:alpine\n"
	m.fetch = func(context.Context, Repo, Credential) (string, string, error) {
		return strings.Repeat("d", 40), content, nil
	}
	deployed := false
	m.deploy = func(_ context.Context, name, definition string, e environments.Environment, tls *environments.TLSCredentials, _ io.Writer) error {
		if name != "git-project" || definition != content || e.ID != envID || tls != nil {
			t.Error("wrong deployment snapshot")
		}
		deployed = true
		return nil
	}
	in, _, err := m.prepare(ctx, saved, true)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(in)
	if err = m.execute(ctx, raw, io.Discard); err != nil || !deployed {
		t.Fatal("deployment not called", err)
	}
	// Editing during fetch must prevent deployment of the obsolete configuration.
	deployed = false
	m.fetch = func(context.Context, Repo, Credential) (string, string, error) {
		_, err := m.DB.Exec(ctx, `UPDATE git_repositories SET version=version+1 WHERE id=$1`, id)
		return strings.Repeat("e", 40), content, err
	}
	if err = m.execute(ctx, raw, io.Discard); err == nil || deployed {
		t.Fatal("changed configuration was deployed")
	}
}
