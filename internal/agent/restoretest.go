package agent

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"runtime"
	"slices"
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
	res := agentprotocol.BackupRestoreTestResult{Status: "failed", Snapshot: r.Snapshot, Problems: []string{}, Checks: []agentprotocol.BackupCheckRun{}}
	evidence := &agentprotocol.BackupEvidence{}
	manifest := []string{}
	start := time.Now()
	problem := func(format string, args ...any) {
		if len(res.Problems) < problemLimit {
			res.Problems = append(res.Problems, fmt.Sprintf(format, args...))
		}
		res.ProblemCount++
	}
	// Directories earlier tests left (the agent stopped while one ran)
	// go first.
	sweepRestoreTests(filepath.Dir(c.config.StateFile), time.Hour)
	dir, err := os.MkdirTemp(filepath.Dir(c.config.StateFile), restoreTestPrefix)
	finish := func(failed string) error {
		if dir != "" {
			// Restored directories can be read-only; links are never followed.
			if err := removeRestored(dir); err != nil {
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
		evidence.TotalSeconds = res.Seconds
		slices.Sort(manifest)
		sum := sha256.Sum256([]byte(strings.Join(manifest, "\n")))
		evidence.ManifestDigest, evidence.Files, evidence.Bytes = hex.EncodeToString(sum[:]), res.Verified, res.VerifiedBytes
		res.Evidence = evidence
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
	root := filepath.Join(dir, "root")
	for _, p := range paths {
		if !strings.HasPrefix(p, "/") || path.Clean(p) != p || strings.ContainsAny(p, "\x00\r\n") {
			return finish("Choose paths in the snapshot as absolute paths, such as /srv/app")
		}
		// Each path into its own directory: the snapshot's own listing says
		// what must come back, file by file.
		expected, kind, err := snapshotFiles(ctx, restic, env, r.Snapshot, p)
		if err != nil {
			return finish(err.Error())
		}
		// Enough room for what this path restores, with a margin, before
		// anything is written: a full disk on the Server is worse than a
		// test that did not run.
		var need int64
		for _, e := range expected {
			need += e.size
		}
		if _, _, avail, _, _, err := statfsSpace(dir); err == nil && float64(need)*1.1+64<<20 > avail {
			return finish(fmt.Sprintf("Not enough free space to restore %s: it needs about %s and %s is free", p, size(need), size(int64(avail))))
		}
		// Each path lands under root at its own path, so checks find
		// /srv/app at $WMI_RESTORE_DIR/srv/app.
		from, include, at := r.Snapshot+":"+p, []string(nil), p
		if kind != "dir" {
			from, include, at = r.Snapshot+":"+path.Dir(p), []string{"/" + path.Base(p)}, path.Dir(p)
		}
		target := filepath.Join(root, filepath.FromSlash(strings.TrimPrefix(at, "/")))
		if err := os.MkdirAll(target, 0700); err != nil {
			return finish(err.Error())
		}
		args := []string{"restore", from, "--json", "--verify", "--target", target}
		for _, inc := range include {
			args = append(args, "--include", inc)
		}
		fmt.Fprintf(out, "Restoring %s and verifying what restic wrote.\n", p)
		plan := &agentprotocol.BackupRestorePlan{}
		restoring := time.Now()
		files, bytes, _, problems, err := runRestore(ctx, restic, env, args, target, p, plan, sha256.New(), out)
		evidence.RestoreSeconds += time.Since(restoring).Seconds()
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
		reading := time.Now()
		for rel, want := range expected {
			name := path.Join(at, rel)
			if kind != "dir" {
				name = p
			}
			file := filepath.Join(target, filepath.FromSlash(rel))
			// A restored link is never followed out of the directory.
			if li, err := os.Lstat(file); err == nil && !li.Mode().IsRegular() {
				problem("%s: not a regular file after the restore", name)
				continue
			}
			f, err := os.Open(file)
			if err != nil {
				problem("%s: missing after the restore", name)
				continue
			}
			h := sha256.New()
			n, err := io.Copy(h, f)
			f.Close()
			info, statErr := os.Stat(file)
			switch {
			case err != nil:
				problem("%s: unreadable: %v", name, err)
			case n != want.size:
				problem("%s: %d bytes read back, the snapshot has %d", name, n, want.size)
			case statErr == nil && !want.modTime.IsZero() && !info.ModTime().Truncate(time.Second).Equal(want.modTime.Truncate(time.Second)):
				problem("%s: modified %s after the restore, %s in the snapshot", name, info.ModTime().UTC().Format(time.RFC3339), want.modTime.UTC().Format(time.RFC3339))
			case statErr == nil && runtime.GOOS != "windows" && want.mode != "" && info.Mode().String() != want.mode:
				problem("%s: permissions %s after the restore, %s in the snapshot", name, info.Mode(), want.mode)
			default:
				res.Verified++
				res.VerifiedBytes += n
				manifest = append(manifest, fmt.Sprintf("%s\t%d\t%x", name, n, h.Sum(nil)))
			}
		}
		evidence.ReadSeconds += time.Since(reading).Seconds()
	}
	// The policy's recovery checks run on the restored data.
	checking := time.Now()
	for _, h := range spec.Hooks {
		if h.Phase != "check" || ctx.Err() != nil {
			continue
		}
		run := c.runCheck(ctx, spec, h, root, r.Snapshot, out)
		res.Checks = append(res.Checks, run)
		if run.Status != "passed" {
			problem("check %s: %s", h.Name, run.Error)
		}
	}
	// Database integrity probes only read what came back; they need no
	// -backup-commands, since they run no command a policy chose.
	for _, p := range spec.Probes {
		if ctx.Err() != nil {
			break
		}
		run := runProbe(ctx, p, root, out)
		res.Checks = append(res.Checks, run)
		if run.Status != "passed" {
			problem("%s: %s", run.Name, run.Error)
		}
	}
	evidence.CheckSeconds = time.Since(checking).Seconds()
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

// runCheck runs a recovery check on restored data, with the policy's
// variables, WMI_RESTORE_DIR (where the snapshot's paths are, at their own
// paths below it) and WMI_SNAPSHOT. Exiting 0 passes.
func (c *Client) runCheck(ctx context.Context, spec agentprotocol.Backup, h agentprotocol.BackupHook, root, snapshot string, out io.Writer) agentprotocol.BackupCheckRun {
	r := agentprotocol.BackupCheckRun{Name: h.Name, Status: "passed"}
	fmt.Fprintf(out, "Running the recovery check %s.\n", h.Name)
	if !c.config.BackupCommands {
		r.Status, r.Error, r.ExitCode = "failed", "Recovery checks are not enabled on this server. Restart the agent with -backup-commands", -1
		fmt.Fprintf(out, "  %s\n", r.Error)
		return r
	}
	timeout := time.Duration(h.Timeout) * time.Second
	if timeout <= 0 {
		timeout = 5 * time.Minute
	}
	checkCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd := exec.CommandContext(checkCtx, h.Command, h.Args...)
	platform.IsolateCommand(cmd)
	cmd.Env = append(c.commandEnv(spec, "check", ""), "WMI_RESTORE_DIR="+root, "WMI_SNAPSHOT="+snapshot)
	var output tail
	cmd.Stdout, cmd.Stderr = io.MultiWriter(out, &output), io.MultiWriter(out, &output)
	cmd.WaitDelay = 5 * time.Second
	started := time.Now()
	err := cmd.Run()
	r.Seconds = time.Since(started).Seconds()
	r.Output = output.String()
	if len(r.Output) > 4096 {
		r.Output = r.Output[len(r.Output)-4096:]
	}
	var exit *exec.ExitError
	switch {
	case checkCtx.Err() == context.DeadlineExceeded:
		r.Status, r.Error, r.ExitCode = "failed", fmt.Sprintf("Did not finish within %s", timeout), -1
	case errors.As(err, &exit):
		r.Status, r.Error, r.ExitCode = "failed", fmt.Sprintf("Exited with status %d", exit.ExitCode()), exit.ExitCode()
	case err != nil:
		r.Status, r.Error, r.ExitCode = "failed", err.Error(), -1
	}
	fmt.Fprintf(out, "  %s: %s.\n", h.Name, r.Status)
	return r
}

// snapshotPaths are the paths a snapshot was taken of, as restic names
// them in its tree.
func snapshotPaths(ctx context.Context, restic string, env []string, snapshot string) ([]string, error) {
	cmd := exec.CommandContext(ctx, restic, "snapshots", "--json", "--no-lock", snapshot)
	platform.IsolateCommand(cmd)
	cmd.Env, cmd.WaitDelay = env, 5*time.Second
	limitRestic(cmd)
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

// snapshotFile is a regular file in a snapshot, as its listing has it.
type snapshotFile struct {
	size    int64
	mode    string
	modTime time.Time
}

// snapshotFiles lists the regular files at or below p in a snapshot, by
// their path relative to the directory a restore of p writes, with their
// sizes, permissions and modification times, and p's own type.
func snapshotFiles(ctx context.Context, restic string, env []string, snapshot, p string) (map[string]snapshotFile, string, error) {
	cmd := exec.CommandContext(ctx, restic, "ls", "--json", "--no-lock", "--recursive", snapshot, p)
	platform.IsolateCommand(cmd)
	cmd.Env, cmd.WaitDelay = env, 5*time.Second
	limitRestic(cmd)
	var stderr tail
	cmd.Stderr = &stderr
	stdout, err := cmd.StdoutPipe()
	if err == nil {
		err = cmd.Start()
	}
	if err != nil {
		return nil, "", err
	}
	files, kind := map[string]snapshotFile{}, ""
	scanner := bufio.NewScanner(stdout)
	scanner.Buffer(make([]byte, 64<<10), 4<<20)
	for scanner.Scan() {
		var n struct {
			Struct string `json:"struct_type"`
			Type   string `json:"type"`
			Path   string `json:"path"`
			Size   int64  `json:"size"`
			Mode   string `json:"permissions"`
			MTime  string `json:"mtime"`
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
		modTime, _ := time.Parse(time.RFC3339Nano, n.MTime)
		files[rel] = snapshotFile{size: n.Size, mode: n.Mode, modTime: modTime}
	}
	if err := cmd.Wait(); err != nil {
		return nil, "", errors.New(failure(stderr.String(), err))
	}
	if kind == "" {
		return nil, "", errors.New("The snapshot has no " + p)
	}
	return files, kind, nil
}
