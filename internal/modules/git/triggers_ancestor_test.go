package git

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// localGit runs git in dir with a clean configuration that allows the file
// protocol, for tests only (production runners never allow it).
func localGit(t *testing.T, dir string) func(limit int, args ...string) (string, error) {
	t.Helper()
	return func(limit int, args ...string) (string, error) {
		cmd := exec.Command("git", append([]string{"-c", "protocol.file.allow=always", "-c", "user.name=t", "-c", "user.email=t@example.invalid", "-c", "commit.gpgsign=false"}, args...)...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL="+filepath.Join(dir, "none"))
		out, err := cmd.Output()
		return string(out), err
	}
}

func TestBranchContainsAcceptsOnlyAncestors(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not installed")
	}
	src := t.TempDir()
	g := localGit(t, src)
	must := func(args ...string) string {
		out, err := g(0, args...)
		if err != nil {
			t.Fatalf("git %v: %v", args, err)
		}
		return strings.TrimSpace(out)
	}
	must("init", "-q", "-b", "main", ".")
	must("commit", "-q", "--allow-empty", "-m", "one")
	first := must("rev-parse", "HEAD")
	must("commit", "-q", "--allow-empty", "-m", "two")
	head := must("rev-parse", "HEAD")
	must("checkout", "-q", "-b", "fork", first)
	must("commit", "-q", "--allow-empty", "-m", "unmerged")
	fork := must("rev-parse", "HEAD")
	must("checkout", "-q", "main")

	check := func(commit string) error {
		dst := t.TempDir()
		run := localGit(t, dst)
		if _, err := run(0, "init", "-q", "--bare", "."); err != nil {
			t.Fatal(err)
		}
		path := filepath.ToSlash(src)
		if !strings.HasPrefix(path, "/") {
			path = "/" + path
		}
		return branchContains(run, "file://"+path, "main", commit)
	}
	if err := check(head); err != nil {
		t.Fatalf("head rejected: %v", err)
	}
	if err := check(first); err != nil {
		t.Fatalf("ancestor rejected: %v", err)
	}
	if err := check(fork); !errors.Is(err, ErrCommitNotOnBranch) {
		t.Fatalf("commit from another branch accepted: %v", err)
	}
	if err := check(strings.Repeat("a", 40)); !errors.Is(err, ErrCommitNotOnBranch) {
		t.Fatalf("unknown commit accepted: %v", err)
	}
}
