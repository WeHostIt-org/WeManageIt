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
	"hash"
	"io"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"wemanageit/internal/agentprotocol"
	"wemanageit/internal/platform"
)

// snapshotPattern is a restic snapshot ID, short or full, or latest.
var snapshotPattern = regexp.MustCompile(`^([0-9a-f]{8,64}|latest)$`)

// retentionArgs are restic forget's --keep options.
func retentionArgs(r agentprotocol.BackupRetention) []string {
	args := []string{}
	for _, k := range []struct {
		flag string
		n    int
	}{{"--keep-last", r.Last}, {"--keep-hourly", r.Hourly}, {"--keep-daily", r.Daily}, {"--keep-weekly", r.Weekly}, {"--keep-monthly", r.Monthly}, {"--keep-yearly", r.Yearly}} {
		if k.n > 0 {
			args = append(args, k.flag, strconv.Itoa(k.n))
		}
	}
	return args
}

// retain applies the policy's retention in one destination after its
// backup. Nothing is forgotten where a source was not saved, or in storage
// that refuses deletions.
func retain(ctx context.Context, restic string, spec agentprotocol.Backup, r readyDestination, status string, out io.Writer) *agentprotocol.BackupRetentionResult {
	res := &agentprotocol.BackupRetentionResult{Forgotten: []string{}}
	switch {
	case r.dest.Immutability != "":
		res.Status, res.Reason = "skipped", "The repository is "+r.dest.Immutability+": its storage refuses deletions"
	case status != "succeeded":
		res.Status, res.Reason = "skipped", "Not every source was saved, so no snapshot is forgotten"
	case ctx.Err() != nil:
		res.Status, res.Reason = "skipped", "The backup was canceled"
	}
	if res.Status != "" {
		fmt.Fprintf(out, "Retention in %s skipped: %s.\n", r.dest.Name, res.Reason)
		return res
	}
	fmt.Fprintf(out, "Applying retention in %s.\n", r.dest.Name)
	var stderr tail
	if len(spec.Retention.Hold) == 0 {
		keep, remove, err := forget(ctx, restic, r.env, spec.Policy, *spec.Retention, false, io.MultiWriter(&stderr, out))
		if err != nil {
			res.Status, res.Error = "failed", err.Error()
			fmt.Fprintf(out, "  Retention failed: %s\n", res.Error)
			return res
		}
		res.Kept = len(keep)
		for _, s := range remove {
			res.Forgotten = append(res.Forgotten, s.ID)
		}
	} else {
		// Held snapshots are taken out of what retention would forget,
		// and the rest are forgotten by ID.
		keep, remove, err := forget(ctx, restic, r.env, spec.Policy, *spec.Retention, true, io.MultiWriter(&stderr, out))
		if err != nil {
			res.Status, res.Error = "failed", err.Error()
			fmt.Fprintf(out, "  Retention failed: %s\n", res.Error)
			return res
		}
		res.Kept = len(keep)
		ids := []string{}
		for _, s := range remove {
			if s.Held {
				res.Kept++
				fmt.Fprintf(out, "  Keeping held snapshot %s.\n", short(s.ID))
				continue
			}
			ids = append(ids, s.ID)
		}
		if len(ids) > 0 {
			cmd := exec.CommandContext(ctx, restic, append([]string{"forget"}, ids...)...)
			platform.IsolateCommand(cmd)
			cmd.Env, cmd.Stdout, cmd.Stderr, cmd.WaitDelay = r.env, io.Discard, io.MultiWriter(&stderr, out), 10*time.Second
			limitRestic(cmd)
			if err := cmd.Run(); err != nil {
				res.Status, res.Error = "failed", failure(stderr.String(), err)
				fmt.Fprintf(out, "  Retention failed: %s\n", res.Error)
				return res
			}
		}
		res.Forgotten = ids
	}
	fmt.Fprintf(out, "  Kept %d snapshots and forgot %d.\n", res.Kept, len(res.Forgotten))
	res.Status = "applied"
	if spec.Retention.Prune && len(res.Forgotten) > 0 {
		fmt.Fprintf(out, "Pruning %s.\n", r.dest.Name)
		stderr = tail{}
		cmd := exec.CommandContext(ctx, restic, "prune")
		platform.IsolateCommand(cmd)
		cmd.Env, cmd.Stdout, cmd.Stderr, cmd.WaitDelay = r.env, out, io.MultiWriter(&stderr, out), 10*time.Second
		limitRestic(cmd)
		if err := cmd.Run(); err != nil {
			res.Status, res.Error = "failed", fmt.Sprintf("%d snapshots were forgotten, but pruning failed: %s. Their data stays until a prune succeeds", len(res.Forgotten), failure(stderr.String(), err))
			fmt.Fprintf(out, "  %s\n", res.Error)
			return res
		}
		res.Pruned = true
	}
	return res
}

// failure is restic's last error line, or how it exited. With --json,
// restic writes its fatal error as a JSON message.
func failure(stderr string, err error) string {
	line := lastLine(stderr)
	var msg struct {
		Message string `json:"message"`
	}
	if json.Unmarshal([]byte(line), &msg) == nil && msg.Message != "" {
		line = strings.TrimPrefix(strings.TrimSpace(msg.Message), "Fatal: ")
	}
	if line != "" {
		return line
	}
	return err.Error()
}

// destinationSecrets are the values redacted from a destination's output.
func destinationSecrets(d agentprotocol.BackupDestination) []string {
	secrets := []string{d.Password}
	for _, v := range d.Env {
		secrets = append(secrets, v)
	}
	for _, v := range d.Files {
		secrets = append(secrets, v)
	}
	return secrets
}

// resultLine ends a verify's or restore's output.
func resultLine(raw io.Writer, result any) error {
	line, err := json.Marshal(result)
	if err != nil {
		return err
	}
	_, err = fmt.Fprintf(raw, "%s%s\n", agentprotocol.BackupResultMarker, line)
	return err
}

// verify checks a repository's integrity: its structure and metadata.
func (c *Client) verify(ctx context.Context, spec agentprotocol.Backup, raw io.Writer) error {
	if len(spec.Destinations) != 1 {
		return errors.New("Invalid integrity check")
	}
	d := spec.Destinations[0]
	out := newRedactor(raw, destinationSecrets(d))
	res := agentprotocol.BackupVerifyResult{Status: "failed"}
	start := time.Now()
	restic, err := c.resticBinary()
	env, cleanup := []string(nil), func() {}
	if err == nil {
		env, cleanup, err = c.resticEnv(d)
	}
	defer cleanup()
	if err != nil {
		res.Error = err.Error()
	} else {
		args := []string{"check"}
		mode, sample := "metadata", 0
		if spec.Verify != nil && spec.Verify.Mode != "" {
			mode, sample = spec.Verify.Mode, spec.Verify.Sample
		}
		switch mode {
		case "metadata":
			fmt.Fprintf(out, "Checking the structure and metadata of %s.\n", d.Name)
		case "sampled":
			if sample < 1 || sample > 100 {
				return finishVerify(raw, out, res, start, "Sample 1–100% of the data")
			}
			args = append(args, fmt.Sprintf("--read-data-subset=%d%%", sample))
			fmt.Fprintf(out, "Checking %s and reading %d%% of its data.\n", d.Name, sample)
		case "full":
			args = append(args, "--read-data")
			fmt.Fprintf(out, "Checking %s and reading all of its data.\n", d.Name)
		default:
			return finishVerify(raw, out, res, start, "Choose a check mode: metadata, sampled or full")
		}
		var stderr tail
		var stdout tail
		cmd := exec.CommandContext(ctx, restic, args...)
		platform.IsolateCommand(cmd)
		cmd.Env, cmd.Stdout, cmd.Stderr, cmd.WaitDelay = env, io.MultiWriter(&stdout, out), io.MultiWriter(&stderr, out), 10*time.Second
		limitRestic(cmd)
		err := cmd.Run()
		res.Packs = packsIn(stdout.String() + "\n" + stderr.String())
		switch {
		case err == nil:
			res.Status = "ok"
		case ctx.Err() != nil:
			res.Error = "The check was canceled or timed out"
		case strings.Contains(stderr.String(), "repository contains errors"):
			res.Status, res.Error = "damaged", "restic found errors in the repository: "+failure(stderr.String(), err)
		default:
			res.Error = failure(stderr.String(), err)
		}
	}
	return finishVerify(raw, out, res, start, "")
}

// finishVerify ends a verify's output with its result.
func finishVerify(raw io.Writer, out *redactor, res agentprotocol.BackupVerifyResult, start time.Time, failed string) error {
	if failed != "" {
		res.Status, res.Error = "failed", failed
	}
	res.Seconds = time.Since(start).Seconds()
	out.Flush()
	res.Error = out.redact(res.Error)
	return resultLine(raw, res)
}

// packLine and repairPacks find the data packs restic check reports: lines
// starting "pack <ID>" (missing or damaged) and the packs it says to
// repair.
var (
	packLine    = regexp.MustCompile(`(?m)^\s*pack ([0-9a-f]{64})\b`)
	repairPacks = regexp.MustCompile(`restic repair packs((?: [0-9a-f]{64})+)`)
)

// packsIn lists the distinct packs named in restic check's output.
func packsIn(output string) []string {
	out := []string{}
	add := func(id string) {
		if !slices.Contains(out, id) {
			out = append(out, id)
		}
	}
	for _, m := range packLine.FindAllStringSubmatch(output, -1) {
		add(m[1])
	}
	for _, m := range repairPacks.FindAllStringSubmatch(output, -1) {
		for _, id := range strings.Fields(m[1]) {
			add(id)
		}
	}
	return out
}

// restoreStep is one restic restore of a restore: from a snapshot (or a
// directory of it, snapshot:path) into the agent's target directory, the
// host directory Host, limited to Include.
type restoreStep struct {
	from, target, host string
	include            []string
	// path is the host path restored in place, guarded against running
	// containers.
	path string
}

// overwrites are restic's --overwrite choices.
var overwrites = []string{"", "never", "if-changed", "if-newer", "always"}

// planLimit bounds the items a restore plan lists; its digest covers all.
const planLimit = 500

// restore restores a snapshot, or selected paths of it, into an empty or
// new host directory, or in place: each path back where it was backed up
// (through backup mounts), overwriting as Overwrite says. A dry run writes
// nothing and returns the plan: what would be restored, overwritten or
// left unchanged.
func (c *Client) restore(ctx context.Context, spec agentprotocol.Backup, raw io.Writer) error {
	if len(spec.Destinations) != 1 || spec.Restore == nil {
		return errors.New("Invalid restore")
	}
	d, r := spec.Destinations[0], spec.Restore
	out := newRedactor(raw, destinationSecrets(d))
	res := agentprotocol.BackupRestoreResult{Status: "failed", Snapshot: r.Snapshot, Target: r.Target}
	start := time.Now()
	plan := &agentprotocol.BackupRestorePlan{Items: []agentprotocol.BackupPlanItem{}}
	digest := sha256.New()
	finish := func(err string) error {
		res.Seconds = time.Since(start).Seconds()
		if err != "" {
			res.Error = err
			fmt.Fprintf(out, "Not restored: %s\n", err)
		}
		plan.Digest = hex.EncodeToString(digest.Sum(nil))
		res.Plan = plan
		out.Flush()
		res.Error = out.redact(res.Error)
		return resultLine(raw, res)
	}
	clean := func(p string) bool {
		return strings.HasPrefix(p, "/") && path.Clean(p) == p && !strings.ContainsAny(p, "\x00\r\n")
	}
	if !snapshotPattern.MatchString(r.Snapshot) {
		return finish("Choose a snapshot by its ID, or latest")
	}
	if !slices.Contains(overwrites, r.Overwrite) {
		return finish("Choose when to overwrite: never, if-changed, if-newer or always")
	}
	if r.Path != "" && !clean(r.Path) {
		return finish("Choose the directory in the snapshot as an absolute path, such as /srv/app")
	}
	for _, p := range r.Paths {
		if !clean(p) {
			return finish("Choose paths in the snapshot as absolute paths, such as /srv/app")
		}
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
	steps := []restoreStep{}
	if r.InPlace {
		if len(r.Paths) == 0 {
			return finish("Choose the paths to restore in place")
		}
		// Each path goes back where it was: a directory as itself, a file
		// into its directory.
		for _, p := range r.Paths {
			kind, err := snapshotNodeType(ctx, restic, env, r.Snapshot, p)
			if err != nil {
				return finish(err.Error())
			}
			dir, include := p, []string(nil)
			if kind != "dir" {
				dir, include = path.Dir(p), []string{"/" + path.Base(p)}
			}
			place := dir
			if c.windows() {
				place = windowsPath(dir)
			}
			target, m, err := c.translate(place)
			if err != nil {
				return finish(err.Error())
			}
			if reason := writable(dir, target, m); reason != "" {
				return finish(reason)
			}
			steps = append(steps, restoreStep{from: r.Snapshot + ":" + dir, target: target, host: dir, include: include, path: p})
		}
		res.Target = strings.Join(r.Paths, ", ")
	} else {
		if !hostAbsolute(r.Target) {
			return finish("Restore into an absolute directory on the server")
		}
		p, m, err := c.translate(r.Target)
		if err != nil {
			return finish(err.Error())
		}
		res.Path = p
		if reason := writable(r.Target, p, m); reason != "" {
			return finish(reason)
		}
		if entries, err := os.ReadDir(p); err == nil && len(entries) > 0 {
			return finish(r.Target + " is not empty; restore into an empty or new directory")
		}
		from, include := r.Snapshot, append(slices.Clone(r.Include), r.Paths...)
		if r.Path != "" && r.Path != "/" {
			from += ":" + r.Path
		}
		// One selected directory restores its contents into the target,
		// one file the file; several keep their full paths below it.
		if len(r.Paths) == 1 && r.Path == "" && len(r.Include) == 0 {
			kind, err := snapshotNodeType(ctx, restic, env, r.Snapshot, r.Paths[0])
			if err != nil {
				return finish(err.Error())
			}
			if kind == "dir" {
				from, include = r.Snapshot+":"+r.Paths[0], nil
			} else {
				from, include = r.Snapshot+":"+path.Dir(r.Paths[0]), []string{"/" + path.Base(r.Paths[0])}
			}
		}
		steps = append(steps, restoreStep{from: from, target: p, host: r.Target, include: include})
	}
	verb := "Restoring"
	if r.DryRun {
		verb = "Planning to restore"
	}
	problems := []string{}
	res.Sources = []agentprotocol.BackupRestoreSource{}
	for _, s := range steps {
		src := agentprotocol.BackupRestoreSource{Path: s.host, Status: "restored"}
		if r.InPlace {
			// Running containers using the path keep it: it is skipped.
			src.Path = s.path
			names, err := c.inUse(ctx, s.path)
			switch {
			case err != nil:
				src.Status, src.Reason = "skipped", err.Error()
			case len(names) > 0:
				src.Status, src.Reason = "skipped", "In use by running containers: "+strings.Join(names, ", ")+". Stop them, restore, then start them again"
			}
			if src.Status == "skipped" {
				fmt.Fprintf(out, "Skipping %s: %s.\n", s.path, src.Reason)
				fmt.Fprintf(digest, "skipped %s %s\n", s.path, src.Reason)
				res.Sources = append(res.Sources, src)
				continue
			}
		}
		fmt.Fprintf(out, "%s %s from %s into %s.\n", verb, s.from, d.Name, s.host)
		args := []string{"restore", s.from, "--json", "-vv", "--target", s.target}
		if r.Overwrite != "" {
			args = append(args, "--overwrite", r.Overwrite)
		}
		if r.DryRun {
			args = append(args, "--dry-run")
		}
		for _, inc := range s.include {
			args = append(args, "--include", inc)
		}
		files, bytes, summarized, stepProblems, err := runRestore(ctx, restic, env, args, s.target, s.host, plan, digest, out)
		res.Files += files
		res.Bytes += bytes
		src.Files, src.Bytes = files, bytes
		problems = append(problems, stepProblems...)
		switch {
		case ctx.Err() != nil:
			return finish("The restore was canceled or timed out; " + s.host + " may hold part of the snapshot")
		case err != nil && summarized && len(stepProblems) > 0:
			// restic restored what it could and reported the rest.
			src.Status, src.Reason = "incomplete", fmt.Sprintf("%d items were not restored completely, such as %s", len(stepProblems), stepProblems[0])
		case err != nil && !r.InPlace:
			return finish(err.Error())
		case err != nil:
			// In place, the other paths still go back.
			src.Status, src.Reason = "failed", err.Error()
			fmt.Fprintf(out, "  %s not restored: %s\n", src.Path, err)
		case r.DryRun:
			src.Status = "planned"
		}
		res.Sources = append(res.Sources, src)
	}
	done, missed := 0, []agentprotocol.BackupRestoreSource{}
	for _, src := range res.Sources {
		if src.Status == "restored" || src.Status == "planned" {
			done++
		} else {
			missed = append(missed, src)
		}
	}
	switch {
	case r.DryRun:
		res.Status = "planned"
		fmt.Fprintf(out, "Would restore %d, overwrite %d and leave %d unchanged, %s.\n", plan.Restored, plan.Updated, plan.Unchanged, size(plan.Bytes))
		if len(missed) > 0 {
			fmt.Fprintf(out, "%d of %d paths would be skipped.\n", len(missed), len(res.Sources))
		}
	case len(missed) > 0 && done == 0 && !slices.ContainsFunc(missed, func(s agentprotocol.BackupRestoreSource) bool { return s.Status == "incomplete" }):
		res.Status = "failed"
		return finish(fmt.Sprintf("Nothing was restored: %s: %s", missed[0].Path, missed[0].Reason))
	case len(missed) > 0 && r.InPlace:
		res.Status = "partial"
		fmt.Fprintf(out, "Restored %d files, %s; %d of %d paths not completely.\n", res.Files, size(res.Bytes), len(missed), len(res.Sources))
		return finish(fmt.Sprintf("%d of %d paths were not restored completely, such as %s: %s", len(missed), len(res.Sources), missed[0].Path, missed[0].Reason))
	case len(problems) > 0:
		res.Status = "incomplete"
		fmt.Fprintf(out, "Restored %d files, %s, into %s, but %d items not completely.\n", res.Files, size(res.Bytes), res.Target, len(problems))
		return finish(fmt.Sprintf("%d items were not restored completely, such as %s", len(problems), problems[0]))
	default:
		res.Status = "restored"
		fmt.Fprintf(out, "Restored %d files, %s, into %s.\n", res.Files, size(res.Bytes), res.Target)
	}
	return finish("")
}

// snapshotNodeType is the type of a path in a snapshot: dir, file, symlink
// and so on.
func snapshotNodeType(ctx context.Context, restic string, env []string, snapshot, p string) (string, error) {
	cmd := exec.CommandContext(ctx, restic, "ls", "--json", "--no-lock", snapshot, p)
	platform.IsolateCommand(cmd)
	cmd.Env, cmd.WaitDelay = env, 5*time.Second
	limitRestic(cmd)
	var stdout bytes.Buffer
	var stderr tail
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		return "", errors.New(failure(stderr.String(), err))
	}
	for _, line := range strings.Split(stdout.String(), "\n") {
		var n struct {
			Struct string `json:"struct_type"`
			Type   string `json:"type"`
			Path   string `json:"path"`
		}
		if json.Unmarshal([]byte(line), &n) == nil && n.Struct == "node" && n.Path == p {
			return n.Type, nil
		}
	}
	return "", errors.New("The snapshot has no " + p)
}

// runRestore runs one restic restore into target (the host directory
// host), adding what it does, or in a dry run would do, to the plan, and
// reports progress and item errors.
func runRestore(ctx context.Context, restic string, env, args []string, target, host string, plan *agentprotocol.BackupRestorePlan, digest hash.Hash, out io.Writer) (files int, bytes int64, summarized bool, problems []string, err error) {
	cmd := exec.CommandContext(ctx, restic, args...)
	platform.IsolateCommand(cmd)
	cmd.Env, cmd.WaitDelay = env, 10*time.Second
	limitRestic(cmd)
	stderr := &resticErrors{out: out}
	cmd.Stderr = stderr
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return 0, 0, false, nil, err
	}
	if err := cmd.Start(); err != nil {
		return 0, 0, false, nil, errors.New("Could not start restic: " + err.Error())
	}
	lastProgress := time.Now()
	scanner := bufio.NewScanner(stdout)
	scanner.Buffer(make([]byte, 64<<10), 4<<20)
	for scanner.Scan() {
		var msg struct {
			Type    string  `json:"message_type"`
			Action  string  `json:"action"`
			Size    int64   `json:"size"`
			Percent float64 `json:"percent_done"`
			Files   int     `json:"files_restored"`
			Bytes   int64   `json:"bytes_restored"`
			Total   int64   `json:"total_bytes"`
			Item    string  `json:"item"`
			Error   struct {
				Message string `json:"message"`
			} `json:"error"`
		}
		if json.Unmarshal(scanner.Bytes(), &msg) != nil {
			fmt.Fprintf(out, "%s\n", scanner.Bytes())
			continue
		}
		switch msg.Type {
		case "verbose_status":
			item := path.Join(host, filepath.ToSlash(msg.Item))
			// The digest also covers what is at the destination now, so a
			// file changed after planning changes it.
			state := "absent"
			if info, err := os.Lstat(filepath.Join(target, msg.Item)); err == nil {
				state = fmt.Sprintf("%d %d", info.Size(), info.ModTime().UnixNano())
			}
			fmt.Fprintf(digest, "%s %s %d %s\n", msg.Action, item, msg.Size, state)
			switch msg.Action {
			case "restored":
				plan.Restored++
				plan.Bytes += msg.Size
			case "updated":
				plan.Updated++
				plan.Bytes += msg.Size
			case "unchanged":
				plan.Unchanged++
			}
			if msg.Action != "unchanged" && len(plan.Items) < planLimit {
				plan.Items = append(plan.Items, agentprotocol.BackupPlanItem{Action: msg.Action, Path: item, Size: msg.Size})
			} else if msg.Action != "unchanged" {
				plan.Truncated = true
			}
		case "status":
			if time.Since(lastProgress) >= 30*time.Second {
				lastProgress = time.Now()
				fmt.Fprintf(out, "  %.0f%%: %d files, %s of %s\n", msg.Percent*100, msg.Files, size(msg.Bytes), size(msg.Total))
			}
		case "error":
			fmt.Fprintf(out, "  could not restore %s: %s\n", msg.Item, msg.Error.Message)
			problems = append(problems, msg.Item+": "+msg.Error.Message)
		case "summary":
			files, bytes, summarized = msg.Files, msg.Bytes, true
		}
	}
	err = cmd.Wait()
	problems = append(problems, stderr.problems...)
	if err != nil && !(summarized && len(problems) > 0) {
		err = errors.New(failure(stderr.tail.String(), err))
	}
	return files, bytes, summarized, problems, err
}

// resticErrors reads restic's JSON messages on standard error: item errors
// are reported and kept, the fatal error is left to the result, and other
// lines pass through.
type resticErrors struct {
	out      io.Writer
	buf      []byte
	problems []string
	tail     tail
}

func (e *resticErrors) Write(p []byte) (int, error) {
	e.tail.Write(p)
	e.buf = append(e.buf, p...)
	for {
		i := bytes.IndexByte(e.buf, '\n')
		if i < 0 {
			break
		}
		e.line(e.buf[:i])
		e.buf = e.buf[i+1:]
	}
	return len(p), nil
}

func (e *resticErrors) line(b []byte) {
	var msg struct {
		Type  string `json:"message_type"`
		Item  string `json:"item"`
		Error struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	switch {
	case json.Unmarshal(b, &msg) != nil || msg.Type == "":
		fmt.Fprintf(e.out, "%s\n", b)
	case msg.Type == "error":
		fmt.Fprintf(e.out, "  could not restore %s: %s\n", msg.Item, msg.Error.Message)
		e.problems = append(e.problems, msg.Item+": "+msg.Error.Message)
	}
}
