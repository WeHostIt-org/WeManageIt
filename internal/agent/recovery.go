package agent

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path"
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
	args := append([]string{"forget", "--json", "--tag", "wmi:policy:" + spec.Policy, "--group-by", "host,paths"}, retentionArgs(*spec.Retention)...)
	var stdout bytes.Buffer
	var stderr tail
	cmd := exec.CommandContext(ctx, restic, args...)
	platform.IsolateCommand(cmd)
	cmd.Env, cmd.Stdout, cmd.Stderr, cmd.WaitDelay = r.env, &stdout, io.MultiWriter(&stderr, out), 10*time.Second
	if err := cmd.Run(); err != nil {
		res.Status, res.Error = "failed", failure(stderr.String(), err)
		fmt.Fprintf(out, "  Retention failed: %s\n", res.Error)
		return res
	}
	var groups []struct {
		Keep   []struct{ ID string } `json:"keep"`
		Remove []struct{ ID string } `json:"remove"`
	}
	if err := json.Unmarshal(bytes.TrimSpace(stdout.Bytes()), &groups); err != nil {
		res.Status, res.Error = "failed", "restic reported retention in a form the agent does not read"
		return res
	}
	for _, g := range groups {
		res.Kept += len(g.Keep)
		for _, s := range g.Remove {
			res.Forgotten = append(res.Forgotten, s.ID)
		}
	}
	fmt.Fprintf(out, "  Kept %d snapshots and forgot %d.\n", res.Kept, len(res.Forgotten))
	res.Status = "applied"
	if spec.Retention.Prune && len(res.Forgotten) > 0 {
		fmt.Fprintf(out, "Pruning %s.\n", r.dest.Name)
		stderr = tail{}
		cmd := exec.CommandContext(ctx, restic, "prune")
		platform.IsolateCommand(cmd)
		cmd.Env, cmd.Stdout, cmd.Stderr, cmd.WaitDelay = r.env, out, io.MultiWriter(&stderr, out), 10*time.Second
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

// restore restores a snapshot into an empty or new host directory.
func (c *Client) restore(ctx context.Context, spec agentprotocol.Backup, raw io.Writer) error {
	if len(spec.Destinations) != 1 || spec.Restore == nil {
		return errors.New("Invalid restore")
	}
	d, r := spec.Destinations[0], spec.Restore
	out := newRedactor(raw, destinationSecrets(d))
	res := agentprotocol.BackupRestoreResult{Status: "failed", Snapshot: r.Snapshot, Target: r.Target}
	start := time.Now()
	finish := func(err string) error {
		res.Seconds = time.Since(start).Seconds()
		if err != "" {
			res.Error = err
			fmt.Fprintf(out, "Not restored: %s\n", err)
		}
		out.Flush()
		res.Error = out.redact(res.Error)
		return resultLine(raw, res)
	}
	if !snapshotPattern.MatchString(r.Snapshot) {
		return finish("Choose a snapshot by its ID, or latest")
	}
	if !hostAbsolute(r.Target) {
		return finish("Restore into an absolute directory on the server")
	}
	if r.Path != "" && (!strings.HasPrefix(r.Path, "/") || path.Clean(r.Path) != r.Path || strings.ContainsAny(r.Path, "\x00\r\n")) {
		return finish("Choose the directory in the snapshot as an absolute path, such as /srv/app")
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
	restic, err := c.resticBinary()
	if err != nil {
		return finish(err.Error())
	}
	env, cleanup, err := c.resticEnv(d)
	defer cleanup()
	if err != nil {
		return finish(err.Error())
	}
	from := r.Snapshot
	if r.Path != "" && r.Path != "/" {
		from += ":" + r.Path
		fmt.Fprintf(out, "Restoring %s of snapshot %s from %s into %s.\n", r.Path, r.Snapshot, d.Name, r.Target)
	} else {
		fmt.Fprintf(out, "Restoring snapshot %s from %s into %s.\n", r.Snapshot, d.Name, r.Target)
	}
	args := []string{"restore", from, "--json", "--target", p}
	for _, inc := range r.Include {
		args = append(args, "--include", inc)
	}
	cmd := exec.CommandContext(ctx, restic, args...)
	platform.IsolateCommand(cmd)
	cmd.Env, cmd.WaitDelay = env, 10*time.Second
	stderr := &resticErrors{out: out}
	cmd.Stderr = stderr
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return finish(err.Error())
	}
	if err := cmd.Start(); err != nil {
		return finish("Could not start restic: " + err.Error())
	}
	lastProgress := time.Now()
	problems, summarized := []string{}, false
	scanner := bufio.NewScanner(stdout)
	scanner.Buffer(make([]byte, 64<<10), 4<<20)
	for scanner.Scan() {
		var msg struct {
			Type    string  `json:"message_type"`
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
		case "status":
			if time.Since(lastProgress) >= 30*time.Second {
				lastProgress = time.Now()
				fmt.Fprintf(out, "  %.0f%%: %d files, %s of %s\n", msg.Percent*100, msg.Files, size(msg.Bytes), size(msg.Total))
			}
		case "error":
			fmt.Fprintf(out, "  could not restore %s: %s\n", msg.Item, msg.Error.Message)
			problems = append(problems, msg.Item+": "+msg.Error.Message)
		case "summary":
			res.Files, res.Bytes, summarized = msg.Files, msg.Bytes, true
		}
	}
	err = cmd.Wait()
	problems = append(problems, stderr.problems...)
	switch {
	case ctx.Err() != nil:
		return finish("The restore was canceled or timed out; " + r.Target + " may hold part of the snapshot")
	case err != nil && summarized && len(problems) > 0:
		// restic restored what it could and reported the rest.
		res.Status = "incomplete"
		fmt.Fprintf(out, "Restored %d files, %s, into %s, but %d items not completely.\n", res.Files, size(res.Bytes), r.Target, len(problems))
		return finish(fmt.Sprintf("%d items were not restored completely, such as %s", len(problems), problems[0]))
	case err != nil:
		return finish(failure(stderr.tail.String(), err))
	}
	res.Status = "restored"
	fmt.Fprintf(out, "Restored %d files, %s, into %s.\n", res.Files, size(res.Bytes), r.Target)
	return finish("")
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
