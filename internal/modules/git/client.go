package git

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"wemanageit/internal/platform"
)

// Tree is one fetched commit in a temporary bare repository. Close removes it.
type Tree struct {
	commit string
	dir    string
	run    func(limit int, args ...string) (string, error)
	// exec runs git with standard input and extra environment.
	exec func(limit int, stdin []byte, env []string, args ...string) (string, error)
	// stream runs git and writes what it prints to w, however long.
	stream func(w io.Writer, args ...string) error
	// archive writes "git archive" output for the fetched commit.
	archive func(w io.Writer) error
	// stop ends a size watch (OpenTreeLimited).
	stop func()
}

// MaxFile bounds every file read from a repository.
const MaxFile = 256 * 1024

// No checkout: repository hooks, filters, submodules and LFS helpers never run.
// Secrets are only in the child environment; command output from the remote is not logged.
// A non-empty commit overrides the repository's branch and pin.
func OpenTree(ctx context.Context, r Repo, c Credential, commit string) (*Tree, error) {
	return openTreeIn(ctx, r, c, commit, nil)
}

// openTreeIn is OpenTree, telling dirs the temporary folder first.
func openTreeIn(ctx context.Context, r Repo, c Credential, commit string, dirs chan<- string) (*Tree, error) {
	t, err := newTree(ctx, c)
	if err != nil {
		return nil, err
	}
	if dirs != nil {
		dirs <- t.dir
	}
	ok := false
	defer func() {
		if !ok {
			t.Close()
		}
	}()
	if _, err = t.run(4096, "init", "--bare", "."); err != nil {
		return nil, err
	}
	pin := strings.ToLower(r.Commit)
	if commit != "" {
		pin = strings.ToLower(commit)
	}
	ref := "refs/heads/" + r.Branch
	if pin != "" {
		ref = pin
	}
	if _, err = t.run(4096, "fetch", "--no-tags", "--depth=1", "--", r.URL, ref); err != nil {
		return nil, err
	}
	sha, err := t.run(128, "rev-parse", "--verify", "FETCH_HEAD^{commit}")
	if err != nil {
		return nil, err
	}
	t.commit = strings.TrimSpace(sha)
	if pin != "" && !strings.EqualFold(pin, t.commit) {
		return nil, errors.New("Fetched commit did not match the requested pin")
	}
	ok = true
	return t, nil
}

var fullSHA = regexp.MustCompile(`^[0-9a-f]{40}$`)

// RemoteHead returns the commit at the head of the repository's branch without
// fetching any objects, for change polling.
func RemoteHead(ctx context.Context, r Repo, c Credential) (string, error) {
	t, err := newTree(ctx, c)
	if err != nil {
		return "", err
	}
	defer t.Close()
	listing, err := t.run(4096, "ls-remote", "--heads", "--", r.URL, "refs/heads/"+r.Branch)
	if err != nil {
		return "", err
	}
	fields := strings.Fields(listing)
	if len(fields) < 2 || fields[1] != "refs/heads/"+r.Branch || !fullSHA.MatchString(fields[0]) {
		return "", fmt.Errorf("Branch %s was not found in the repository", r.Branch)
	}
	return fields[0], nil
}

// leastSilence is how long a Git server may say nothing before Git gives up.
const leastSilence = 30 * time.Second

// silence is how long a Git server may say nothing: half of the time the
// operation has left, so a busy server that answers late does not fail an
// operation that may wait longer.
func silence(ctx context.Context) time.Duration {
	if end, ok := ctx.Deadline(); ok {
		return max(leastSilence, min(time.Until(end)/2, 10*time.Minute))
	}
	return leastSilence
}

// newTree prepares an empty temporary directory and a Git runner with the
// hardened, credential-only environment shared by every remote operation.
func newTree(ctx context.Context, c Credential) (*Tree, error) {
	dir, err := os.MkdirTemp("", "wmi-git-")
	if err != nil {
		return nil, err
	}
	t := &Tree{dir: dir}
	ok := false
	defer func() {
		if !ok {
			t.Close()
		}
	}()
	env := []string{"PATH=" + os.Getenv("PATH"), "HOME=" + dir, "USERPROFILE=" + dir, "XDG_CONFIG_HOME=" + dir, "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=" + filepath.Join(dir, "empty-config"), "GIT_TERMINAL_PROMPT=0", "GIT_ALLOW_PROTOCOL=https", "GIT_LFS_SKIP_SMUDGE=1"}
	for _, key := range []string{"SystemRoot", "SYSTEMROOT", "TEMP", "TMP"} {
		if value := os.Getenv(key); value != "" {
			env = append(env, key+"="+value)
		}
	}
	config := [][2]string{{"credential.helper", ""}, {"http.followRedirects", "false"}, {"http.sslVerify", "true"}, {"http.lowSpeedLimit", "1"}, {"http.lowSpeedTime", strconv.Itoa(int(silence(ctx).Seconds()))}, {"core.hooksPath", dir}, {"protocol.file.allow", "never"}, {"protocol.ext.allow", "never"}}
	switch {
	case c.Token != "" && c.Bearer:
		config = append(config, [2]string{"http.extraHeader", "Authorization: Bearer " + c.Token})
	case c.Token != "":
		config = append(config, [2]string{"http.extraHeader", "Authorization: Basic " + base64.StdEncoding.EncodeToString([]byte(c.Username+":"+c.Token))})
	}
	if c.Proxy != "" {
		config = append(config, [2]string{"http.proxy", c.Proxy}, [2]string{"http.proxyAuthMethod", "basic"})
	}
	if c.SSHProgram != "" {
		// Only the given program, which passes no options to a real ssh;
		// protocol version 0, which needs no GIT_PROTOCOL on the remote.
		env[slices.Index(env, "GIT_ALLOW_PROTOCOL=https")] = "GIT_ALLOW_PROTOCOL=https:ssh"
		env = append(append(env, "GIT_SSH="+c.SSHProgram, "GIT_SSH_VARIANT=simple"), c.SSHEnv...)
		config = append(config, [2]string{"protocol.version", "0"})
	}
	if c.CA != "" {
		file := filepath.Join(dir, "ca.pem")
		if err = os.WriteFile(file, []byte(c.CA), 0600); err != nil {
			return nil, err
		}
		config = append(config, [2]string{"http.sslCAInfo", file})
	}
	env = append(env, fmt.Sprintf("GIT_CONFIG_COUNT=%d", len(config)))
	for i, kv := range config {
		env = append(env, fmt.Sprintf("GIT_CONFIG_KEY_%d=%s", i, kv[0]), fmt.Sprintf("GIT_CONFIG_VALUE_%d=%s", i, kv[1]))
	}
	t.stream = func(w io.Writer, args ...string) error {
		cmd := exec.CommandContext(ctx, "git", args...)
		platform.IsolateCommand(cmd)
		cmd.Dir = dir
		cmd.Env = env
		cmd.WaitDelay = 5 * time.Second
		cmd.Stdout = w
		cmd.Stderr = io.Discard
		if err := cmd.Run(); err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			return err
		}
		return nil
	}
	t.archive = func(w io.Writer) error {
		err := t.stream(w, "archive", "--format=tar", t.commit)
		if err != nil && ctx.Err() == nil {
			return errors.New("Could not archive the repository: " + err.Error())
		}
		return err
	}
	t.exec = func(limit int, stdin []byte, extra []string, args ...string) (string, error) {
		cmd := exec.CommandContext(ctx, "git", args...)
		platform.IsolateCommand(cmd)
		cmd.Dir = dir
		cmd.Env = append(append([]string(nil), env...), extra...)
		cmd.WaitDelay = 5 * time.Second
		if stdin != nil {
			cmd.Stdin = bytes.NewReader(stdin)
		}
		output := &limitedBuffer{limit: limit}
		cmd.Stdout = output
		cmd.Stderr = io.Discard
		if err := cmd.Run(); err != nil {
			if ctx.Err() != nil {
				return "", ctx.Err()
			}
			return "", errors.New("Git operation failed. Check the direct HTTPS URL, branch/commit, credentials and CA trust")
		}
		if output.overflow {
			return "", errors.New("Repository response exceeds the supported size")
		}
		return output.String(), nil
	}
	t.run = func(limit int, args ...string) (string, error) { return t.exec(limit, nil, nil, args...) }
	ok = true
	return t, nil
}

// Commit is the exact fetched commit SHA.
func (t *Tree) Commit() string { return t.commit }

// ErrTooLarge is returned by Archive for repositories over its limit.
var ErrTooLarge = errors.New("The repository archive exceeds the supported size")

// Archive writes a tar archive of the fetched commit (without .git, honouring
// export-ignore) to w, up to limit bytes. Submodules and Git LFS objects are
// not included.
func (t *Tree) Archive(w io.Writer, limit int64) error {
	capped := &cappedWriter{w: w, left: limit}
	if err := t.archive(capped); err != nil {
		if capped.over {
			return ErrTooLarge
		}
		return err
	}
	return nil
}

type cappedWriter struct {
	w    io.Writer
	left int64
	over bool
}

func (c *cappedWriter) Write(p []byte) (int, error) {
	if int64(len(p)) > c.left {
		c.over = true
		return 0, ErrTooLarge
	}
	c.left -= int64(len(p))
	return c.w.Write(p)
}

// Close removes the temporary repository.
func (t *Tree) Close() {
	if t.stop != nil {
		t.stop()
	}
	_ = os.RemoveAll(t.dir)
}

// Read returns a regular file's content; symlinks, directories and submodules are rejected.
func (t *Tree) Read(file string) (string, error) {
	if !ValidPath(file) {
		return "", errors.New("Use a repository-relative path without traversal")
	}
	mode, err := t.run(1024, "ls-tree", t.commit, "--", file)
	if err != nil {
		return "", err
	}
	if !strings.HasPrefix(mode, "100644 blob ") && !strings.HasPrefix(mode, "100755 blob ") {
		return "", fmt.Errorf("%s must be a regular file, not a symlink, directory or submodule", file)
	}
	return t.run(MaxFile, "show", t.commit+":"+file)
}

// ReadBytes returns a regular file's content, binary or not, up to limit
// bytes; larger files are an error.
func (t *Tree) ReadBytes(file string, limit int) ([]byte, error) {
	if !ValidPath(file) {
		return nil, errors.New("Use a repository-relative path without traversal")
	}
	mode, err := t.run(1024, "ls-tree", t.commit, "--", file)
	if err != nil {
		return nil, err
	}
	if !strings.HasPrefix(mode, "100644 blob ") && !strings.HasPrefix(mode, "100755 blob ") {
		return nil, fmt.Errorf("%s must be a regular file, not a symlink, directory or submodule", file)
	}
	body, err := t.run(limit, "cat-file", "blob", t.commit+":"+file)
	return []byte(body), err
}

// Sizes returns the regular files at or below a repository-relative path
// with their sizes in bytes.
func (t *Tree) Sizes(dir string) (map[string]int64, error) {
	args := []string{"ls-tree", "-r", "-l", "-z", "--full-tree", t.commit}
	if dir != "" && dir != "." {
		if !ValidPath(dir) {
			return nil, errors.New("Use a repository-relative path without traversal")
		}
		args = append(args, "--", dir)
	}
	listing, err := t.run(4<<20, args...)
	if err != nil {
		return nil, err
	}
	out := map[string]int64{}
	for _, entry := range strings.Split(listing, "\x00") {
		meta, name, found := strings.Cut(entry, "\t")
		fields := strings.Fields(meta)
		if !found || len(fields) != 4 || (fields[0] != "100644" && fields[0] != "100755") || fields[1] != "blob" {
			continue
		}
		size, err := strconv.ParseInt(fields[3], 10, 64)
		if err == nil {
			out[name] = size
		}
	}
	return out, nil
}

// List returns regular files at or below a repository-relative path ("" or "." is the root).
func (t *Tree) List(dir string) ([]string, error) {
	args := []string{"ls-tree", "-r", "-z", "--full-tree", t.commit}
	if dir != "" && dir != "." {
		if !ValidPath(dir) {
			return nil, errors.New("Use a repository-relative path without traversal")
		}
		args = append(args, "--", dir)
	}
	listing, err := t.run(MaxFile, args...)
	if err != nil {
		return nil, err
	}
	out := []string{}
	for _, entry := range strings.Split(listing, "\x00") {
		meta, name, found := strings.Cut(entry, "\t")
		if found && (strings.HasPrefix(meta, "100644 blob ") || strings.HasPrefix(meta, "100755 blob ")) {
			out = append(out, name)
		}
	}
	return out, nil
}

func fetchRepository(ctx context.Context, r Repo, c Credential) (string, string, error) {
	t, err := OpenTree(ctx, r, c, "")
	if err != nil {
		return "", "", err
	}
	defer t.Close()
	if r.ComposePath == "" {
		return t.Commit(), "", nil
	}
	content, err := t.Read(r.ComposePath)
	if err != nil {
		return "", "", err
	}
	if strings.TrimSpace(content) == "" {
		return "", "", errors.New("Compose file is empty")
	}
	return t.Commit(), content, nil
}

// limitedBuffer keeps the first limit bytes and notes when more arrived.
// The buffer is a named field, as an embedded one's ReadFrom would let
// io.Copy, which os/exec uses, go around Write and so around the limit.
type limitedBuffer struct {
	buf      bytes.Buffer
	limit    int
	overflow bool
}

func (b *limitedBuffer) String() string { return b.buf.String() }

func (b *limitedBuffer) Write(p []byte) (int, error) {
	n := len(p)
	left := b.limit - b.buf.Len()
	if len(p) > left {
		b.overflow = true
		p = p[:left]
	}
	_, _ = b.buf.Write(p)
	return n, nil
}
