package git

import (
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"net/http"
	"net/http/cgi"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// TestCommitAndFiles commits definitions to a real HTTPS repository,
// replacing only the owned paths, and reads them back.
func TestCommitAndFiles(t *testing.T) {
	git, err := exec.LookPath("git")
	if err != nil {
		t.Skip("git executable required")
	}
	root := t.TempDir()
	bare := filepath.Join(root, "defs.git")
	run := func(dir string, args ...string) string {
		t.Helper()
		cmd := exec.Command(git, args...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL="+filepath.Join(root, "empty"))
		b, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v %s", args, err, b)
		}
		return strings.TrimSpace(string(b))
	}
	run(root, "init", "--bare", "-b", "main", bare)
	run(bare, "config", "http.receivepack", "true")
	handler := &cgi.Handler{Path: git, Args: []string{"http-backend"}, Dir: root, Env: []string{"GIT_PROJECT_ROOT=" + root, "GIT_HTTP_EXPORT_ALL=1", "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=" + filepath.Join(root, "empty")}}
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if u, p, ok := r.BasicAuth(); !ok || u != "writer" || p != "push-token" {
			w.Header().Set("WWW-Authenticate", `Basic realm="git"`)
			w.WriteHeader(401)
			return
		}
		handler.ServeHTTP(w, r)
	}))
	defer server.Close()
	ca := string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: server.TLS.Certificates[0].Certificate[0]}))
	repo := Repo{URL: server.URL + "/defs.git", Branch: "main"}
	cred := Credential{Username: "writer", Token: "push-token", CA: ca}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()

	// The first commit creates the branch.
	first, changed, err := Commit(ctx, repo, cred, []string{"ws/actions"}, map[string][]byte{"ws/actions/a.yaml": []byte("name: a\n"), "ws/actions/a.ts": []byte("x")}, "first", "ana", "ana@example.com")
	if err != nil || !changed {
		t.Fatal(first, changed, err)
	}
	// Someone adds a README beside the definitions.
	clone := filepath.Join(root, "clone")
	run(root, "-c", "http.sslVerify=false", "clone", "-q", bare, clone)
	run(clone, "-c", "user.name=x", "-c", "user.email=x@x", "commit", "--allow-empty", "-q", "-m", "noop")
	_ = os.WriteFile(filepath.Join(clone, "README.md"), []byte("hi"), 0600)
	run(clone, "add", ".")
	run(clone, "-c", "user.name=x", "-c", "user.email=x@x", "commit", "-q", "-m", "readme")
	run(clone, "push", "-q", "origin", "main")
	// Replacing the owned directory drops a.* and keeps the README.
	second, changed, err := Commit(ctx, repo, cred, []string{"ws/actions"}, map[string][]byte{"ws/actions/b.yaml": []byte("name: b\n")}, "second", "ana", "")
	if err != nil || !changed || second == first {
		t.Fatal(second, changed, err)
	}
	same, changed, err := Commit(ctx, repo, cred, []string{"ws/actions"}, map[string][]byte{"ws/actions/b.yaml": []byte("name: b\n")}, "again", "ana", "")
	if err != nil || changed || same != second {
		t.Fatalf("an unchanged commit: %s %v %v", same, changed, err)
	}
	commit, files, err := Files(ctx, repo, cred, "", "ws")
	if err != nil || commit != second {
		t.Fatal(commit, err)
	}
	if len(files) != 1 || string(files["actions/b.yaml"]) != "name: b\n" {
		t.Fatalf("files %v", files)
	}
	_, all, _ := Files(ctx, repo, cred, "", "")
	if string(all["README.md"]) != "hi" {
		t.Fatalf("the README was lost: %v", all)
	}
	if log := run(bare, "log", "-1", "--format=%an <%ae> %s"); log != "ana <wemanageit@localhost> second" {
		t.Fatal(log)
	}
	if _, _, err := Commit(ctx, repo, Credential{Username: "writer", Token: "wrong", CA: ca}, nil, map[string][]byte{"x": []byte("y")}, "m", "", ""); err == nil {
		t.Fatal("a wrong token pushed")
	}
	// A proposed change: a new branch from main's head, main untouched.
	proposed, err := CommitBranch(ctx, repo, cred, "wmi/patch/1", map[string][]byte{"README.md": []byte("patched")}, "Patch", "", "")
	if err != nil || proposed == second {
		t.Fatal(proposed, err)
	}
	if parent := run(bare, "rev-parse", "wmi/patch/1^"); parent != second {
		t.Fatalf("branched from %s, not %s", parent, second)
	}
	if head := run(bare, "rev-parse", "main"); head != second {
		t.Fatalf("main moved to %s", head)
	}
	_, branchFiles, _ := Files(ctx, Repo{URL: repo.URL, Branch: "wmi/patch/1"}, cred, "", "")
	if string(branchFiles["README.md"]) != "patched" || string(branchFiles["ws/actions/b.yaml"]) != "name: b\n" {
		t.Fatalf("branch files %v", branchFiles)
	}
	if _, err := CommitBranch(ctx, repo, cred, "wmi/patch/1", map[string][]byte{"x": []byte("y")}, "again", "", ""); err == nil || !strings.Contains(err.Error(), "exists already") {
		t.Fatalf("an existing branch: %v", err)
	}
	if _, err := CommitBranch(ctx, repo, cred, "-x", nil, "m", "", ""); err == nil {
		t.Fatal("an option as branch name")
	}
}

// TestOpenRequest opens merge and pull requests through GitLab's, GitHub's
// and Gitea's APIs, and links to opening one by hand elsewhere.
func TestOpenRequest(t *testing.T) {
	var got []string
	api := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		json.NewDecoder(r.Body).Decode(&body)
		got = append(got, r.Method+" "+r.URL.EscapedPath()+" "+r.Header.Get("PRIVATE-TOKEN")+r.Header.Get("Authorization")+" "+body["title"].(string))
		switch {
		case r.URL.Path == "/api/v4/projects/team/infra/merge_requests" && body["source_branch"] == "wmi/patch/1" && body["target_branch"] == "main" && body["remove_source_branch"] == true:
			json.NewEncoder(w).Encode(map[string]any{"web_url": "https://gitlab.example/team/infra/-/merge_requests/7"})
		case strings.HasSuffix(r.URL.Path, "/repos/team/infra/pulls") && body["head"] == "wmi/patch/1" && body["base"] == "main":
			json.NewEncoder(w).Encode(map[string]any{"html_url": "https://example/team/infra/pull/8"})
		default:
			w.WriteHeader(422)
		}
	}))
	defer api.Close()
	ca := string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: api.TLS.Certificates[0].Certificate[0]}))
	ctx := context.Background()
	cases := []struct {
		provider, url, api, want, auth string
	}{
		{"gitlab", "https://gitlab.example/team/infra.git", api.URL + "/api/v4", "https://gitlab.example/team/infra/-/merge_requests/7", "glpat"},
		{"github", "https://github.com/team/infra", api.URL, "https://example/team/infra/pull/8", "Bearer glpat"},
		{"gitea", "https://gitea.example/team/infra.git", api.URL + "/api/v1", "https://example/team/infra/pull/8", "token glpat"},
	}
	for _, c := range cases {
		link, err := OpenRequest(ctx, Repo{Provider: c.provider, URL: c.url, Branch: "main"}, Credential{Token: "glpat", CA: ca, API: c.api}, "wmi/patch/1", "Fix CVE-2023-5363", "body")
		if err != nil || link != c.want || !strings.Contains(got[len(got)-1], " "+c.auth+" Fix CVE-2023-5363") {
			t.Errorf("%s: %q %v %v", c.provider, link, err, got)
		}
	}
	if _, err := OpenRequest(ctx, Repo{Provider: "bitbucket", URL: "https://bitbucket.org/team/infra", Branch: "main"}, Credential{Token: "x"}, "b", "t", ""); err == nil {
		t.Fatal("bitbucket")
	}
	if link := compareURL(Repo{Provider: "gitlab", URL: "https://gitlab.example/team/infra.git", Branch: "main"}, "wmi/patch/1"); link != "https://gitlab.example/team/infra/-/merge_requests/new?merge_request%5Bsource_branch%5D=wmi%2Fpatch%2F1" {
		t.Fatal(link)
	}
	if link := compareURL(Repo{Provider: "github", URL: "https://github.com/team/infra", Branch: "main"}, "wmi/patch/1"); link != "https://github.com/team/infra/compare/main...wmi%2Fpatch%2F1" {
		t.Fatal(link)
	}
}

// TestProviderTokens mints GitHub App installation tokens and creates and
// rotates managed GitLab project access tokens.
func TestProviderTokens(t *testing.T) {
	m, mux, user := fixture(t)
	key, _ := rsa.GenerateKey(rand.Reader, 2048)
	pemKey := string(pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)}))
	var mu sync.Mutex
	minted, created, rotated := 0, 0, 0
	api := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		switch {
		case r.URL.Path == "/app/installations/77/access_tokens":
			jwt := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
			parts := strings.Split(jwt, ".")
			sig, _ := base64.RawURLEncoding.DecodeString(parts[2])
			sum := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
			claims, _ := base64.RawURLEncoding.DecodeString(parts[1])
			if rsa.VerifyPKCS1v15(&key.PublicKey, crypto.SHA256, sum[:], sig) != nil || !strings.Contains(string(claims), `"iss":"1234"`) {
				w.WriteHeader(401)
				return
			}
			minted++
			json.NewEncoder(w).Encode(map[string]any{"token": "ghs_installation", "expires_at": time.Now().Add(time.Hour).UTC().Format(time.RFC3339)})
		case r.URL.Path == "/api/v4/projects/group%2Fapp/access_tokens" || r.URL.RawPath == "/api/v4/projects/group%2Fapp/access_tokens":
			if r.Header.Get("PRIVATE-TOKEN") != "glpat-admin" {
				w.WriteHeader(401)
				return
			}
			created++
			json.NewEncoder(w).Encode(map[string]any{"id": 9, "token": "glpat-project-1", "expires_at": time.Now().AddDate(0, 0, 5).Format("2006-01-02")})
		case strings.HasSuffix(r.URL.Path, "/access_tokens/9/rotate"):
			rotated++
			json.NewEncoder(w).Encode(map[string]any{"id": 10, "token": "glpat-project-2", "expires_at": time.Now().AddDate(0, 0, 30).Format("2006-01-02")})
		default:
			w.WriteHeader(404)
		}
	}))
	defer api.Close()
	ca := string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: api.TLS.Certificates[0].Certificate[0]}))
	ctx := context.Background()

	request(t, mux, user, "POST", "/api/git/accounts", map[string]any{"name": "bad app", "address": "https://github.com/acme", "kind": "github-app", "appId": "1", "installationId": "2", "privateKey": "nope"}, 400)
	app := idFrom(request(t, mux, user, "POST", "/api/git/accounts", map[string]any{"name": "acme app", "address": "https://github.com/acme", "kind": "github-app",
		"appId": "1234", "installationId": "77", "privateKey": pemKey, "api": api.URL, "ca": ca}, 200))
	repo := Repo{AccountID: app, URL: "https://github.com/acme/defs.git"}
	c, err := m.credential(ctx, repo)
	if err != nil || c.Username != "x-access-token" || c.Token != "ghs_installation" {
		t.Fatal(c, err)
	}
	// Cached until it nears expiry.
	if _, err = m.credential(ctx, repo); err != nil || minted != 1 {
		t.Fatal(minted, err)
	}
	var accounts []Account
	json.Unmarshal(request(t, mux, user, "GET", "/api/git/accounts", nil, 200), &accounts)
	if len(accounts) != 1 || accounts[0].Kind != "github-app" || !accounts[0].HasToken {
		t.Fatalf("%+v", accounts)
	}

	lab := idFrom(request(t, mux, user, "POST", "/api/git/accounts", map[string]any{"name": "lab", "address": "https://gitlab.example.com/group", "kind": "gitlab-project",
		"projectId": "group/app", "adminToken": "glpat-admin", "api": api.URL + "/api/v4", "ca": ca}, 200))
	repo = Repo{AccountID: lab, URL: "https://gitlab.example.com/group/app.git"}
	if c, err = m.credential(ctx, repo); err != nil || c.Token != "glpat-project-1" || c.Username != "oauth2" {
		t.Fatal(c, err)
	}
	// It expires within a week, so the next use rotates it, and saves it.
	if c, err = m.credential(ctx, repo); err != nil || c.Token != "glpat-project-2" || rotated != 1 || created != 1 {
		t.Fatal(c, err, rotated, created)
	}
	if c, err = m.credential(ctx, repo); err != nil || c.Token != "glpat-project-2" || rotated != 1 {
		t.Fatal("the rotated token was not kept", c, err, rotated)
	}
}
