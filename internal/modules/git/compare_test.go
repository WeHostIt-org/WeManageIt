package git

import (
	"context"
	"encoding/pem"
	"net/http"
	"net/http/cgi"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestCompareAndBranchHas: a review shows the IaC files a merge request's
// commit changes against the branch and lists the rest; a commit off the
// branch is not on it; and a fetch past its size limit stops.
func TestCompareAndBranchHas(t *testing.T) {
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
	write := func(name, body string) {
		_ = os.MkdirAll(filepath.Join(source, filepath.Dir(name)), 0700)
		_ = os.WriteFile(filepath.Join(source, name), []byte(body), 0600)
	}
	run("init", "-b", "main")
	run("config", "user.name", "Test")
	run("config", "user.email", "test@example.invalid")
	write("infra/main.tf", "resource \"x\" \"a\" {}\n")
	write("README.md", "one\n")
	run("add", ".")
	run("commit", "-m", "base")
	first := run("rev-parse", "HEAD")
	run("checkout", "-b", "feature")
	write("infra/main.tf", "resource \"x\" \"b\" {}\n")
	write("README.md", "two\n")
	run("commit", "-am", "change")
	proposed := run("rev-parse", "HEAD")
	run("checkout", "main")
	run("clone", "--bare", source, filepath.Join(root, "project.git"))
	handler := &cgi.Handler{Path: git, Args: []string{"http-backend"}, Dir: root, Env: []string{"GIT_PROJECT_ROOT=" + root, "GIT_HTTP_EXPORT_ALL=1", "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=" + filepath.Join(root, "empty"),
		"GIT_CONFIG_COUNT=2", "GIT_CONFIG_KEY_0=uploadpack.allowFilter", "GIT_CONFIG_VALUE_0=true", "GIT_CONFIG_KEY_1=uploadpack.allowReachableSHA1InWant", "GIT_CONFIG_VALUE_1=true"}}
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if u, p, ok := r.BasicAuth(); !ok || u != "reader" || p != "private-token" {
			w.Header().Set("WWW-Authenticate", `Basic realm="git"`)
			w.WriteHeader(401)
			return
		}
		handler.ServeHTTP(w, r)
	}))
	defer server.Close()
	ca := string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: server.TLS.Certificates[0].Certificate[0]}))
	repo := repository("")
	repo.URL, repo.Branch = server.URL+"/project.git", "main"
	cred := Credential{Username: "reader", Token: "private-token", CA: ca}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()

	if err := BranchHas(ctx, repo, cred, "main", first); err != nil {
		t.Fatalf("branch head refused: %v", err)
	}
	if err := BranchHas(ctx, repo, cred, "main", proposed); err == nil {
		t.Fatal("a merge request's commit counted as on the branch")
	}
	cmp, err := Compare(ctx, repo, cred, "main", proposed, func(p string) bool { return strings.HasSuffix(p, ".tf") }, 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	if cmp.Commit != proposed || cmp.Base != first || len(cmp.Files) != 2 {
		t.Fatalf("comparison %+v", cmp)
	}
	if !strings.Contains(cmp.Diff, "\"b\"") || strings.Contains(cmp.Diff, "two") {
		t.Fatalf("diff %q", cmp.Diff)
	}
	if _, err := OpenTreeLimited(ctx, repo, cred, proposed, 1); err == nil {
		t.Fatal("a fetch past its size limit finished")
	}
}
