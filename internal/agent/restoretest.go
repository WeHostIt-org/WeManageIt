package agent

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"wemanageit/internal/agentprotocol"
	"wemanageit/internal/platform"
)

// problemLimit bounds the problems a restore test lists.
const problemLimit = 20

// restoreTest restores a snapshot, or paths of it, into a private
// temporary directory, has restic verify what it wrote (restore --verify),
// then reads every file back and compares the files and their sizes with
// the snapshot's own listing. The directory is removed whatever happens.
// Only data read back intact passes.
func (c *Client) restoreTest(ctx context.Context, spec agentprotocol.Backup, raw io.Writer) error {
	if len(spec.Destinations) != 1 || spec.Restore == nil {
		return errors.New("Invalid restore test")
	}
	d, r := spec.Destinations[0], spec.Restore
	out := newRedactor(raw, destinationSecrets(d))
	res := agentprotocol.BackupRestoreTestResult{Status: "failed", Snapshot: r.Snapshot, Problems: []string{}}
	start := time.Now()
	problem := func(format string, args ...any) {
		if len(res.Problems) < problemLimit {
			res.Problems = append(res.Problems, fmt.Sprintf(format, args...))
		}
		res.ProblemCount++
	}
	dir, err := os.MkdirTemp(filepath.Dir(c.config.StateFile), "restore-test-")
	finish := func(failed string) error {
		if dir != "" {
			// Restored directories can be read-only.
			_ = filepath.WalkDir(dir, func(p string, _ fs.DirEntry, _ error) error { _ = os.Chmod(p, 0700); return nil })
			if err := os.RemoveAll(dir); err != nil {
				fmt.Fprintf(out, "Could not remove %s: %v\n", dir, err)
			} else {
				res.CleanedUp = true
				fmt.Fprintf(out, "Removed %s.\n", dir)
			}
		}
		if failed != "" {
			res.Status, res.Error = "failed", failed
			fmt.Fprintf(out, "Restore test failed: %s\n", failed)
		}
		res.Seconds = time.Since(start).Seconds()
		out.Flush()
		res.Error = out.redact(res.Error)
		for i := range res.Problems {
			res.Problems[i] = out.redact(res.Problems[i])
		}
		return resultLine(raw, res)
	}
	if err != nil {
		dir = ""
		return finish("Could not make a directory to restore into: " + err.Error())
	}
	res.Target = dir
	if !snapshotPattern.MatchString(r.Snapshot) || r.Snapshot == "latest" {
		return finish("Choose a snapshot by its ID")
	}
	restic, err := c.resticBinary()
	if err != nil {
		return finish(err.Error())
	}
	env, cleanup, err := c.resticEnv(d)
	defer cleanup()
	if err != nil {
		return finish(err.Error())
	}
	paths := r.Paths
	if len(paths) == 0 {
		if paths, err = snapshotPaths(ctx, restic, env, r.Snapshot); err != nil {
			return finish(err.Error())
		}
	}
	fmt.Fprintf(out, "Testing a restore of snapshot %s from %s into %s.\n", r.Snapshot, d.Name, dir)
	for i, p := range paths {
		if !strings.HasPrefix(p, "/") || path.Clean(p) != p || strings.ContainsAny(p, "\x00\r\n") {
			return finish("Choose paths in the snapshot as absolute paths, such as /srv/app")
		}
		// Each path into its own directory: the snapshot's own listing says
		// what must come back, file by file.
		expected, kind, err := snapshotFiles(ctx, restic, env, r.Snapshot, p)
		if err != nil {
			return finish(err.Error())
		}
		target := filepath.Join(dir, strconv.Itoa(i))
		from, include := r.Snapshot+":"+p, []string(nil)
		if kind != "dir" {
			from, include = r.Snapshot+":"+path.Dir(p), []string{"/" + path.Base(p)}
		}
		args := []string{"restore", from, "--json", "--verify", "--target", target}
		for _, inc := range include {
			args = append(args, "--include", inc)
		}
		fmt.Fprintf(out, "Restoring %s and verifying what restic wrote.\n", p)
		plan := &agentprotocol.BackupRestorePlan{}
		files, bytes, _, problems, err := runRestore(ctx, restic, env, args, target, p, plan, sha256.New(), out)
		res.Files += files
		res.Bytes += bytes
		for _, pr := range problems {
			problem("%s", pr)
		}
		if ctx.Err() != nil {
			return finish("The restore test was canceled or timed out")
		}
		if err != nil {
			problem("restic: %v", err)
		}
		// Read every file back, as anything restoring it would.
		fmt.Fprintf(out, "Reading back %d files of %s.\n", len(expected), p)
		for rel, want := range expected {
			f, err := os.Open(filepath.Join(target, filepath.FromSlash(rel)))
			if err != nil {
				problem("%s: missing after the restore", path.Join(p, rel))
				continue
			}
			n, err := io.Copy(sha256.New(), f)
			f.Close()
			switch {
			case err != nil:
				problem("%s: unreadable: %v", path.Join(p, rel), err)
			case n != want:
				problem("%s: %d bytes read back, the snapshot has %d", path.Join(p, rel), n, want)
			default:
				res.Verified++
				res.VerifiedBytes += n
			}
		}
	}
	if res.ProblemCount > 0 {
		return finish(fmt.Sprintf("%d problems, such as %s", res.ProblemCount, res.Problems[0]))
	}
	if res.Verified == 0 {
		return finish("The snapshot holds no files to read back")
	}
	res.Status = "passed"
	fmt.Fprintf(out, "Passed: %d files (%s) restored, verified by restic and read back intact.\n", res.Verified, size(res.VerifiedBytes))
	return finish("")
}

// snapshotPaths are the paths a snapshot was taken of, as restic names
// them in its tree.
func snapshotPaths(ctx context.Context, restic string, env []string, snapshot string) ([]string, error) {
	cmd := exec.CommandContext(ctx, restic, "snapshots", "--json", "--no-lock", snapshot)
	platform.IsolateCommand(cmd)
	cmd.Env, cmd.WaitDelay = env, 5*time.Second
	var stdout bytes.Buffer
	var stderr tail
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		return nil, errors.New(failure(stderr.String(), err))
	}
	var snapshots []struct{ Paths []string }
	if json.Unmarshal(stdout.Bytes(), &snapshots) != nil || len(snapshots) != 1 {
		return nil, errors.New("restic did not find the snapshot")
	}
	out := []string{}
	for _, p := range snapshots[0].Paths {
		out = append(out, treePath(p))
	}
	return out, nil
}

// treePath is a path as restic names it in a snapshot's tree: a Windows
// path C:\x is /C/x.
func treePath(p string) string {
	if driveLetter(p) {
		return "/" + p[:1] + path.Clean("/"+strings.ReplaceAll(p[2:], `\`, "/"))
	}
	return p
}

// snapshotFiles lists the regular files at or below p in a snapshot, by
// their path relative to the directory a restore of p writes, with their
// sizes, and p's own type.
func snapshotFiles(ctx context.Context, restic string, env []string, snapshot, p string) (map[string]int64, string, error) {
	cmd := exec.CommandContext(ctx, restic, "ls", "--json", "--no-lock", "--recursive", snapshot, p)
	platform.IsolateCommand(cmd)
	cmd.Env, cmd.WaitDelay = env, 5*time.Second
	var stderr tail
	cmd.Stderr = &stderr
	stdout, err := cmd.StdoutPipe()
	if err == nil {
		err = cmd.Start()
	}
	if err != nil {
		return nil, "", err
	}
	files, kind := map[string]int64{}, ""
	scanner := bufio.NewScanner(stdout)
	scanner.Buffer(make([]byte, 64<<10), 4<<20)
	for scanner.Scan() {
		var n struct {
			Struct string `json:"struct_type"`
			Type   string `json:"type"`
			Path   string `json:"path"`
			Size   int64  `json:"size"`
		}
		if json.Unmarshal(scanner.Bytes(), &n) != nil || n.Struct != "node" {
			continue
		}
		if n.Path == p {
			kind = n.Type
		}
		if n.Type != "file" {
			continue
		}
		rel := strings.TrimPrefix(strings.TrimPrefix(n.Path, p), "/")
		if n.Path == p {
			rel = path.Base(p)
		}
		files[rel] = n.Size
	}
	if err := cmd.Wait(); err != nil {
		return nil, "", errors.New(failure(stderr.String(), err))
	}
	if kind == "" {
		return nil, "", errors.New("The snapshot has no " + p)
	}
	return files, kind, nil
}
