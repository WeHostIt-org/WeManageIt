package agent

import (
	"archive/tar"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"wemanageit/internal/agentprotocol"
	"wemanageit/internal/platform"
)

// manifestFile records a checkout's commit and the files it came with, so a
// pull removes files deleted upstream but keeps build outputs and other files
// the scripts created.
const manifestFile = ".wmi-checkout.json"

type manifest struct {
	Commit string
	Files  []string
}

var checkoutName = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,62}$`)

// Archive limits: total extracted bytes and entries.
const (
	maxCheckoutBytes   = 2 << 30
	maxCheckoutEntries = 200000
)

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
		old, files, err := extract(tree, archive)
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

// extract writes a tar archive into tree, returning the previous manifest and
// the regular files and links written. Paths are checked lexically and every
// operation goes through os.Root, so neither ".." nor symbolic links can
// write outside the checkout.
func extract(tree *os.Root, archive io.Reader) (manifest, []string, error) {
	var old manifest
	if raw, err := tree.ReadFile(manifestFile); err == nil {
		_ = json.Unmarshal(raw, &old)
	}
	files := []string{}
	var total int64
	reader := tar.NewReader(archive)
	for entries := 0; ; entries++ {
		header, err := reader.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return old, nil, fmt.Errorf("Could not read the repository archive: %w", err)
		}
		if entries > maxCheckoutEntries {
			return old, nil, errors.New("The repository has too many files")
		}
		if header.Typeflag == tar.TypeXGlobalHeader {
			continue
		}
		name := path.Clean(strings.TrimPrefix(header.Name, "./"))
		if name == "." || path.IsAbs(header.Name) || name == ".." || strings.HasPrefix(name, "../") || name == manifestFile {
			continue
		}
		switch header.Typeflag {
		case tar.TypeDir:
			if err = tree.MkdirAll(name, 0750); err != nil {
				return old, nil, err
			}
		case tar.TypeReg:
			total += header.Size
			if total > maxCheckoutBytes {
				return old, nil, errors.New("The repository is larger than 2 GiB")
			}
			if err = tree.MkdirAll(path.Dir(name), 0750); err != nil {
				return old, nil, err
			}
			// Replace rather than write through whatever is there now.
			if info, err := tree.Lstat(name); err == nil && !info.Mode().IsRegular() {
				_ = tree.RemoveAll(name)
			}
			mode := fs.FileMode(0640)
			if header.Mode&0111 != 0 {
				mode = 0750
			}
			f, err := tree.OpenFile(name, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, mode)
			if err != nil {
				return old, nil, err
			}
			_, err = io.Copy(f, io.LimitReader(reader, header.Size))
			if closeErr := f.Close(); err == nil {
				err = closeErr
			}
			if err != nil {
				return old, nil, err
			}
			_ = tree.Chmod(name, mode)
			files = append(files, name)
		case tar.TypeSymlink:
			target := header.Linkname
			resolved := path.Clean(path.Join(path.Dir(name), target))
			if path.IsAbs(target) || resolved == ".." || strings.HasPrefix(resolved, "../") {
				return old, nil, fmt.Errorf("The repository links %s outside the checkout", name)
			}
			if err = tree.MkdirAll(path.Dir(name), 0750); err != nil {
				return old, nil, err
			}
			_ = tree.RemoveAll(name)
			if err = tree.Symlink(target, name); err != nil {
				return old, nil, err
			}
			files = append(files, name)
		}
	}
	return old, files, nil
}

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

// download fetches a task's artifact from Core.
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
	return res.Body, nil
}
