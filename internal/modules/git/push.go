package git

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// ErrMoved is returned by Commit when the branch moved while committing.
var ErrMoved = errors.New("The branch moved while committing; try again")

// Commit writes files as one commit on top of the repository branch's head
// and pushes it. The paths in owned (files or directories) are replaced:
// what is there and not in files is removed, everything else is kept. It
// returns the new commit, or the head and false when nothing changed. A
// branch that does not exist yet is created.
func Commit(ctx context.Context, r Repo, c Credential, owned []string, files map[string][]byte, message, author, email string) (string, bool, error) {
	return commitTo(ctx, r, c, "", "", owned, files, message, author, email)
}

// CommitBranch writes files as one commit on a new branch started from the
// repository branch's head, for a change to propose. It fails when the
// branch exists already.
func CommitBranch(ctx context.Context, r Repo, c Credential, branch string, files map[string][]byte, message, author, email string) (string, error) {
	if !ValidBranch(branch) || branch == r.Branch {
		return "", fmt.Errorf("%q is not a branch name to propose a change on", branch)
	}
	base := r.Branch
	r.Branch = branch
	commit, _, err := commitTo(ctx, r, c, base, "", nil, files, message, author, email)
	return commit, err
}

// ErrBranchTaken is returned by ReplaceBranch when the branch holds a
// commit WeManageIt did not put there.
var ErrBranchTaken = errors.New("The branch has commits WeManageIt did not make, so it was left alone")

// ReplaceBranch is CommitBranch for a branch WeManageIt made before: its
// last commit there was expected, and one new commit from the head of the
// repository branch takes its place. A branch that holds anything else is
// left alone (ErrBranchTaken); one that is gone is made again.
func ReplaceBranch(ctx context.Context, r Repo, c Credential, branch, expected string, files map[string][]byte, message string) (string, error) {
	if !ValidBranch(branch) || branch == r.Branch || !fullSHA.MatchString(expected) {
		return "", fmt.Errorf("%q is not a branch name to propose a change on", branch)
	}
	base := r.Branch
	r.Branch = branch
	commit, _, err := commitTo(ctx, r, c, base, expected, nil, files, message, "", "")
	return commit, err
}

// commitTo commits on r.Branch, starting it from base when base is set.
// With expected, the branch may exist and is replaced when it is at that
// commit.
func commitTo(ctx context.Context, r Repo, c Credential, base, expected string, owned []string, files map[string][]byte, message, author, email string) (string, bool, error) {
	for _, p := range append(append([]string(nil), owned...), keys(files)...) {
		if !ValidPath(p) {
			return "", false, fmt.Errorf("%s is not a repository-relative path", p)
		}
	}
	t, err := newTree(ctx, c)
	if err != nil {
		return "", false, err
	}
	defer t.Close()
	if _, err = t.run(4096, "init", "--bare", "."); err != nil {
		return "", false, err
	}
	ref := "refs/heads/" + r.Branch
	heads, err := t.run(4096, "ls-remote", "--", r.URL, ref)
	if err != nil {
		return "", false, err
	}
	work := filepath.Join(t.dir, "wmi-work")
	if err = os.Mkdir(work, 0700); err != nil {
		return "", false, err
	}
	// A separate index and an empty work tree: nothing is checked out.
	index := []string{"GIT_INDEX_FILE=" + filepath.Join(t.dir, "wmi-index"), "GIT_WORK_TREE=" + work}
	parent := ""
	from := ref
	if base != "" {
		switch at := strings.Fields(heads); {
		case len(at) == 0:
			expected = ""
		case expected == "":
			return "", false, fmt.Errorf("The branch %s exists already", r.Branch)
		case at[0] != expected:
			return "", false, ErrBranchTaken
		}
		from = "refs/heads/" + base
		if heads, err = t.run(4096, "ls-remote", "--", r.URL, from); err != nil {
			return "", false, err
		}
		if strings.TrimSpace(heads) == "" {
			return "", false, fmt.Errorf("The branch %s does not exist", base)
		}
	}
	if strings.TrimSpace(heads) != "" {
		if _, err = t.run(4096, "fetch", "--no-tags", "--depth=1", "--", r.URL, from); err != nil {
			return "", false, err
		}
		if parent, err = t.run(128, "rev-parse", "--verify", "FETCH_HEAD^{commit}"); err != nil {
			return "", false, err
		}
		parent = strings.TrimSpace(parent)
		if _, err = t.exec(4096, nil, index, "read-tree", parent); err != nil {
			return "", false, err
		}
		if len(owned) > 0 {
			if _, err = t.exec(MaxFile, nil, index, append([]string{"rm", "--cached", "-r", "-q", "--ignore-unmatch", "--"}, owned...)...); err != nil {
				return "", false, err
			}
		}
	}
	for _, name := range keys(files) {
		sha, err := t.exec(128, files[name], nil, "hash-object", "-w", "--stdin")
		if err != nil {
			return "", false, err
		}
		if _, err = t.exec(4096, nil, index, "update-index", "--add", "--cacheinfo", "100644,"+strings.TrimSpace(sha)+","+name); err != nil {
			return "", false, err
		}
	}
	tree, err := t.exec(128, nil, index, "write-tree")
	if err != nil {
		return "", false, err
	}
	tree = strings.TrimSpace(tree)
	if parent != "" {
		if old, err := t.run(128, "rev-parse", parent+"^{tree}"); err == nil && strings.TrimSpace(old) == tree {
			return parent, false, nil
		}
	}
	args := []string{"commit-tree", tree, "-m", message}
	if parent != "" {
		args = append(args, "-p", parent)
	}
	if author == "" {
		author = "WeManageIt"
	}
	if email == "" {
		email = "wemanageit@localhost"
	}
	who := []string{"GIT_AUTHOR_NAME=" + author, "GIT_AUTHOR_EMAIL=" + email, "GIT_COMMITTER_NAME=WeManageIt", "GIT_COMMITTER_EMAIL=wemanageit@localhost"}
	commit, err := t.exec(128, nil, who, args...)
	if err != nil {
		return "", false, err
	}
	commit = strings.TrimSpace(commit)
	push := []string{"push"}
	if expected != "" {
		// The lease refuses the push when someone committed meanwhile.
		push = append(push, "--force-with-lease="+ref+":"+expected)
	}
	if _, err = t.run(MaxFile, append(push, "--", r.URL, commit+":"+ref)...); err != nil {
		if ctx.Err() == nil && base == "" {
			if now, e := t.run(4096, "ls-remote", "--", r.URL, ref); e == nil && !strings.HasPrefix(strings.TrimSpace(now), parent) {
				return "", false, ErrMoved
			}
		}
		return "", false, err
	}
	return commit, true, nil
}

func keys(files map[string][]byte) []string {
	out := make([]string, 0, len(files))
	for k := range files {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// Files reads every regular file at or below dir of a commit (the branch
// head when commit is empty), with their paths relative to dir.
func Files(ctx context.Context, r Repo, c Credential, commit, dir string) (string, map[string][]byte, error) {
	return FilesWithin(ctx, r, c, commit, dir, 5000, 0)
}

// FilesWithin is Files for a directory of at most files files and bytes
// bytes in all, checked before any of them is read; 0 bytes is no limit.
func FilesWithin(ctx context.Context, r Repo, c Credential, commit, dir string, files int, bytes int64) (string, map[string][]byte, error) {
	t, err := OpenTree(ctx, r, c, commit)
	if err != nil {
		return "", nil, err
	}
	defer t.Close()
	names, err := t.List(dir)
	if err != nil {
		return "", nil, err
	}
	if len(names) > files {
		return "", nil, fmt.Errorf("The directory has more than %d files", files)
	}
	if bytes > 0 {
		sizes, err := t.Sizes(dir)
		if err != nil {
			return "", nil, err
		}
		var sum int64
		for _, n := range sizes {
			sum += n
		}
		if sum > bytes {
			return "", nil, fmt.Errorf("The directory holds more than %d MiB", bytes>>20)
		}
	}
	out := map[string][]byte{}
	prefix := strings.Trim(dir, "/")
	for _, name := range names {
		body, err := t.Read(name)
		if err != nil {
			return "", nil, err
		}
		rel := name
		if prefix != "" && prefix != "." {
			rel = strings.TrimPrefix(name, prefix+"/")
		}
		out[rel] = []byte(body)
	}
	return t.Commit(), out, nil
}

// Credentials resolves a repository's account credential: a saved token,
// a GitHub App installation token, or a managed GitLab project access
// token.
func (m *Module) Credentials(ctx context.Context, repoID string) (Repo, Credential, error) {
	r, err := m.getRepo(ctx, repoID)
	if err != nil {
		return r, Credential{}, errors.New("Repository not found")
	}
	c, err := m.credential(ctx, r)
	return r, c, err
}
