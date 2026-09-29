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
	"strings"
	"time"
	"wemanageit/internal/platform"
)

// No checkout: repository hooks, filters, submodules and LFS helpers never run.
// Secrets are only in the child environment; command output from the remote is not logged.
func fetchRepository(ctx context.Context, r Repo, c Credential) (string, string, error) {
	dir, err := os.MkdirTemp("", "wmi-git-")
	if err != nil {
		return "", "", err
	}
	defer os.RemoveAll(dir)
	env := []string{"PATH=" + os.Getenv("PATH"), "HOME=" + dir, "USERPROFILE=" + dir, "XDG_CONFIG_HOME=" + dir, "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=" + filepath.Join(dir, "empty-config"), "GIT_TERMINAL_PROMPT=0", "GIT_ALLOW_PROTOCOL=https", "GIT_LFS_SKIP_SMUDGE=1"}
	for _, key := range []string{"SystemRoot", "SYSTEMROOT", "TEMP", "TMP"} {
		if value := os.Getenv(key); value != "" {
			env = append(env, key+"="+value)
		}
	}
	config := [][2]string{{"credential.helper", ""}, {"http.followRedirects", "false"}, {"http.sslVerify", "true"}, {"http.lowSpeedLimit", "1"}, {"http.lowSpeedTime", "30"}, {"core.hooksPath", dir}, {"protocol.file.allow", "never"}, {"protocol.ext.allow", "never"}}
	if c.Token != "" {
		config = append(config, [2]string{"http.extraHeader", "Authorization: Basic " + base64.StdEncoding.EncodeToString([]byte(c.Username+":"+c.Token))})
	}
	if c.CA != "" {
		file := filepath.Join(dir, "ca.pem")
		if err = os.WriteFile(file, []byte(c.CA), 0600); err != nil {
			return "", "", err
		}
		config = append(config, [2]string{"http.sslCAInfo", file})
	}
	env = append(env, fmt.Sprintf("GIT_CONFIG_COUNT=%d", len(config)))
	for i, kv := range config {
		env = append(env, fmt.Sprintf("GIT_CONFIG_KEY_%d=%s", i, kv[0]), fmt.Sprintf("GIT_CONFIG_VALUE_%d=%s", i, kv[1]))
	}
	run := func(limit int, args ...string) (string, error) {
		cmd := exec.CommandContext(ctx, "git", args...)
		platform.IsolateCommand(cmd)
		cmd.Dir = dir
		cmd.Env = env
		cmd.WaitDelay = 5 * time.Second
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
	if _, err = run(4096, "init", "--bare", "."); err != nil {
		return "", "", err
	}
	ref := "refs/heads/" + r.Branch
	if r.Commit != "" {
		ref = strings.ToLower(r.Commit)
	}
	if _, err = run(4096, "fetch", "--no-tags", "--depth=1", "--", r.URL, ref); err != nil {
		return "", "", err
	}
	sha, err := run(128, "rev-parse", "--verify", "FETCH_HEAD^{commit}")
	if err != nil {
		return "", "", err
	}
	sha = strings.TrimSpace(sha)
	if r.Commit != "" && !strings.EqualFold(r.Commit, sha) {
		return "", "", errors.New("Fetched commit did not match the requested pin")
	}
	if r.ComposePath == "" {
		return sha, "", nil
	}
	mode, err := run(1024, "ls-tree", sha, "--", r.ComposePath)
	if err != nil {
		return "", "", err
	}
	if !strings.HasPrefix(mode, "100644 blob ") && !strings.HasPrefix(mode, "100755 blob ") {
		return "", "", errors.New("Compose path must reference a regular file, not a symlink, directory or submodule")
	}
	content, err := run(256*1024, "show", sha+":"+r.ComposePath)
	if err != nil {
		return "", "", err
	}
	if strings.TrimSpace(content) == "" {
		return "", "", errors.New("Compose file is empty")
	}
	return sha, content, nil
}

type limitedBuffer struct {
	bytes.Buffer
	limit    int
	overflow bool
}

func (b *limitedBuffer) Write(p []byte) (int, error) {
	n := len(p)
	left := b.limit - b.Len()
	if len(p) > left {
		b.overflow = true
		p = p[:left]
	}
	_, _ = b.Buffer.Write(p)
	return n, nil
}
