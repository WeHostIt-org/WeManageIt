package agent

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"wemanageit/internal/agentprotocol"
	"wemanageit/internal/platform"
	"wemanageit/internal/treesync"
)

// manifestFile records a checkout's commit and the files it came with, so a
// pull removes files deleted upstream but keeps build outputs and other files
// the scripts created.
const manifestFile = ".wmi-checkout.json"

type manifest = treesync.Manifest

var checkoutName = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,62}$`)

// checkout handles checkout tasks inside the -checkouts directory.
func (c *Client) checkout(ctx context.Context, task agentprotocol.Task, out io.Writer) error {
	if c.config.Checkouts == "" {
		return errors.New("Checkouts are not enabled on this server. Restart the agent with -checkouts set to a directory, such as /var/lib/wemanageit-agent/checkouts")
	}
	var spec agentprotocol.Checkout
	if json.Unmarshal(task.Body, &spec) != nil || !checkoutName.MatchString(spec.Name) {
		return errors.New("Invalid checkout")
	}
	if err := os.MkdirAll(c.config.Checkouts, 0750); err != nil {
		return fmt.Errorf("Could not create the checkouts directory: %w", err)
	}
	root, err := os.OpenRoot(c.config.Checkouts)
	if err != nil {
		return err
	}
	defer root.Close()
	dir := filepath.Join(c.config.Checkouts, spec.Name)
	_, statErr := root.Lstat(spec.Name)
	exists := statErr == nil
	switch task.Action {
	case "sync":
		if !task.Artifact {
			return errors.New("Invalid checkout")
		}
		archive, err := c.download(ctx, task.ID)
		if err != nil {
			return err
		}
		defer archive.Close()
		if !exists {
			if err = root.Mkdir(spec.Name, 0750); err != nil {
				return err
			}
		}
		tree, err := root.OpenRoot(spec.Name)
		if err != nil {
			return err
		}
		defer tree.Close()
		old, files, err := treesync.Extract(tree, archive, manifestFile)
		if err != nil {
			return err
		}
		removed := 0
		for _, name := range old.Files {
			if !slices.Contains(files, name) && tree.Remove(name) == nil {
				removed++
			}
		}
		state, _ := json.Marshal(manifest{Commit: spec.Commit, Files: files})
		if err = tree.WriteFile(manifestFile, state, 0640); err != nil {
			return err
		}
		script := spec.OnPull
		if !exists {
			fmt.Fprintf(out, "Cloned %s at %s into %s (%d files).\n", spec.Repository, short(spec.Commit), dir, len(files))
			script = spec.OnClone
		} else if old.Commit == spec.Commit {
			fmt.Fprintf(out, "%s is already at %s; files restored (%d files, %d removed).\n", dir, short(spec.Commit), len(files), removed)
		} else {
			fmt.Fprintf(out, "Updated %s from %s to %s (%d files, %d removed).\n", dir, short(old.Commit), short(spec.Commit), len(files), removed)
		}
		if strings.TrimSpace(script) == "" {
			return nil
		}
		if !exists {
			fmt.Fprintln(out, "Running the on-clone script.")
		} else {
			fmt.Fprintln(out, "Running the on-pull script.")
		}
		return runScript(ctx, dir, script, spec, out)
	case "run":
		if !exists {
			return fmt.Errorf("%s is not cloned on this server yet; pull it first", spec.Name)
		}
		var state manifest
		if raw, err := root.ReadFile(filepath.Join(spec.Name, manifestFile)); err == nil {
			_ = json.Unmarshal(raw, &state)
		}
		spec.Commit = state.Commit
		fmt.Fprintf(out, "Running in %s at %s.\n", dir, short(state.Commit))
		return runScript(ctx, dir, spec.Script, spec, out)
	case "remove":
		if !exists {
			fmt.Fprintf(out, "%s is not on this server.\n", dir)
			return nil
		}
		if err = root.RemoveAll(spec.Name); err != nil {
			return err
		}
		fmt.Fprintf(out, "Removed %s.\n", dir)
		return nil
	}
	return errors.New("Unknown checkout action")
}

func short(commit string) string { return commit[:min(12, len(commit))] }

// runScript runs a script with sh in the checkout directory.
func runScript(ctx context.Context, dir, script string, spec agentprotocol.Checkout, out io.Writer) error {
	shell, err := exec.LookPath("sh")
	if err != nil {
		return errors.New("This server has no sh to run scripts with")
	}
	cmd := exec.CommandContext(ctx, shell, "-c", script)
	platform.IsolateCommand(cmd)
	cmd.Dir = dir
	cmd.Env = os.Environ()
	for k, v := range spec.Env {
		cmd.Env = append(cmd.Env, k+"="+v)
	}
	cmd.Env = append(cmd.Env, "WMI_CHECKOUT="+spec.Name, "WMI_COMMIT="+spec.Commit, "WMI_REPOSITORY="+spec.Repository)
	cmd.Stdout, cmd.Stderr = out, out
	cmd.WaitDelay = 5 * time.Second
	err = cmd.Run()
	var exit *exec.ExitError
	switch {
	case ctx.Err() != nil:
		return ctx.Err()
	case errors.As(err, &exit):
		return fmt.Errorf("The script exited with status %d", exit.ExitCode())
	}
	return err
}

// download fetches a task's artifact from Core. When the signed task
// carries the artifact's digest, the whole artifact is spooled to a
// private temporary file and hashed before anything reads it, so a changed
// archive is refused before a byte of it is extracted or run (Security 18:
// tar readers stop at the end-of-archive marker and never reach EOF, so a
// check at the end of the stream would never run). Closing the returned
// reader removes the file.
func (c *Client) download(ctx context.Context, id string) (io.ReadCloser, error) {
	body, _ := json.Marshal(struct{ ID string }{id})
	req, err := http.NewRequestWithContext(ctx, "POST", c.config.Core+"/agent/v1/artifact", bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	c.mu.RLock()
	identity := c.identity
	c.mu.RUnlock()
	key, err := privateKey(identity)
	if err != nil {
		return nil, err
	}
	agentprotocol.Sign(req, body, identity.Certificate, key)
	// Large archives outlast the client's request timeout; the task's context
	// bounds the download instead.
	client := *c.http
	client.Timeout = 0
	res, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	if res.StatusCode != 200 {
		res.Body.Close()
		return nil, fmt.Errorf("Core refused the repository archive (HTTP %d)", res.StatusCode)
	}
	c.taskMu.Lock()
	want := c.artifacts[id]
	c.taskMu.Unlock()
	if want == "" {
		// Only an agent without a task key (enrolled with a Core from
		// before task signatures) gets here: there is no digest to check.
		return res.Body, nil
	}
	defer res.Body.Close()
	return spoolVerified(res.Body, want)
}

// spoolVerified copies an artifact to a temporary file and returns it,
// rewound, only when its SHA-256 is want.
func spoolVerified(body io.Reader, want string) (io.ReadCloser, error) {
	file, err := os.CreateTemp("", "wmi-artifact-*")
	if err != nil {
		return nil, err
	}
	spooled := &spoolFile{file}
	hash := sha256.New()
	if _, err = io.Copy(io.MultiWriter(file, hash), body); err != nil {
		spooled.Close()
		return nil, fmt.Errorf("download the artifact from Core: %w", err)
	}
	if hex.EncodeToString(hash.Sum(nil)) != want {
		spooled.Close()
		return nil, errArtifactDigest
	}
	if _, err = file.Seek(0, io.SeekStart); err != nil {
		spooled.Close()
		return nil, err
	}
	return spooled, nil
}

var errArtifactDigest = errors.New("the artifact from Core does not match the digest in its signed task")

// spoolFile is a temporary file removed when closed.
type spoolFile struct{ *os.File }

func (f *spoolFile) Close() error {
	err := f.File.Close()
	_ = os.Remove(f.Name())
	return err
}
